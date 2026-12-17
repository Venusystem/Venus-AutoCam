package httpdigest

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"strings"
)

// ErrUnsupportedChallenge means the server offered no Digest variant we support.
var ErrUnsupportedChallenge = errors.New("digest: no supported challenge offered")

type algorithm struct {
	name string
	new  func() hash.Hash
	sess bool
}

// Preference order: strongest first.
var algorithms = []algorithm{
	{"SHA-256", sha256.New, false},
	{"SHA-256-sess", sha256.New, true},
	{"MD5", md5.New, false},
	{"MD5-sess", md5.New, true},
}

func lookupAlgorithm(name string) (algorithm, bool) {
	if name == "" {
		name = "MD5" // RFC 7616 §3.3: absent means MD5
	}
	for _, a := range algorithms {
		if strings.EqualFold(a.name, name) {
			return a, true
		}
	}
	return algorithm{}, false
}

func (a algorithm) h(parts ...string) string {
	x := a.new()
	x.Write([]byte(strings.Join(parts, ":")))
	return hex.EncodeToString(x.Sum(nil))
}

// params holds a negotiated digest challenge.
type params struct {
	alg    algorithm
	realm  string
	nonce  string
	opaque string
	qop    string // "auth" or "" (legacy RFC 2069)
}

// selectChallenge picks the strongest supported Digest challenge.
func selectChallenge(chs []Challenge) (params, bool, error) {
	best := -1
	var chosen params
	stale := false
	for _, ch := range chs {
		if !strings.EqualFold(ch.Scheme, "Digest") {
			continue
		}
		alg, ok := lookupAlgorithm(ch.Params["algorithm"])
		if !ok {
			continue
		}
		qop, ok := chooseQop(ch.Params["qop"], ch.Params)
		if !ok || ch.Params["nonce"] == "" {
			continue
		}
		rank := len(algorithms) - indexOf(alg.name)
		if rank > best {
			best = rank
			chosen = params{alg: alg, realm: ch.Params["realm"], nonce: ch.Params["nonce"], opaque: ch.Params["opaque"], qop: qop}
			stale = strings.EqualFold(ch.Params["stale"], "true")
		}
	}
	if best < 0 {
		return params{}, false, ErrUnsupportedChallenge
	}
	return chosen, stale, nil
}

func indexOf(name string) int {
	for i, a := range algorithms {
		if a.name == name {
			return i
		}
	}
	return len(algorithms)
}

// chooseQop returns "auth" when offered, "" for legacy challenges without qop,
// and false when only unsupported qop values (auth-int) are offered.
func chooseQop(offer string, p map[string]string) (string, bool) {
	if _, present := p["qop"]; !present {
		return "", true
	}
	for _, q := range strings.Split(offer, ",") {
		if strings.EqualFold(strings.TrimSpace(q), "auth") {
			return "auth", true
		}
	}
	return "", false
}

// Response computes the request-digest per RFC 7616 §3.4.1.
func response(p params, username, password, method, uri, nc, cnonce string) string {
	ha1 := p.alg.h(username, p.realm, password)
	if p.alg.sess {
		ha1 = p.alg.h(ha1, p.nonce, cnonce)
	}
	ha2 := p.alg.h(method, uri)
	if p.qop == "" {
		return p.alg.h(ha1, p.nonce, ha2)
	}
	return p.alg.h(ha1, p.nonce, nc, cnonce, p.qop, ha2)
}

func newCnonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return hex.EncodeToString(b)
}

// authorization renders the Authorization header value.
func authorization(p params, username, password, method, uri string, nc uint32, cnonce string) string {
	ncs := fmt.Sprintf("%08x", nc)
	resp := response(p, username, password, method, uri, ncs, cnonce)
	var b strings.Builder
	fmt.Fprintf(&b, "Digest username=%s, realm=%s, nonce=%s, uri=%s, algorithm=%s, response=%s",
		quote(username), quote(p.realm), quote(p.nonce), quote(uri), p.alg.name, quote(resp))
	if p.qop != "" {
		fmt.Fprintf(&b, ", qop=%s, nc=%s, cnonce=%s", p.qop, ncs, quote(cnonce))
	}
	if p.opaque != "" {
		fmt.Fprintf(&b, ", opaque=%s", quote(p.opaque))
	}
	return b.String()
}
