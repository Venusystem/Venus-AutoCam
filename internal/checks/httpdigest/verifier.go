package httpdigest

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Verifier is a minimal server-side Digest verifier for tests and the local
// simulator. It is not hardened for production use.
type Verifier struct {
	Realm    string
	Username string
	Password string
	// Algorithms offered, strongest first; default SHA-256 then MD5.
	Algorithms []string
	// NonceTTL bounds nonce lifetime; expired nonces get stale=true.
	NonceTTL time.Duration

	mu     sync.Mutex
	nonces map[string]*nonceState
}

type nonceState struct {
	issued time.Time
	lastNC uint64
}

func (v *Verifier) ttl() time.Duration {
	if v.NonceTTL == 0 {
		return 5 * time.Minute
	}
	return v.NonceTTL
}

func (v *Verifier) algorithms() []string {
	if len(v.Algorithms) == 0 {
		return []string{"SHA-256", "MD5"}
	}
	return v.Algorithms
}

// Challenge writes a 401 with one challenge per offered algorithm.
func (v *Verifier) Challenge(w http.ResponseWriter, stale bool) {
	b := make([]byte, 16)
	rand.Read(b)
	nonce := hex.EncodeToString(b)
	v.mu.Lock()
	if v.nonces == nil {
		v.nonces = map[string]*nonceState{}
	}
	v.nonces[nonce] = &nonceState{issued: time.Now()}
	v.mu.Unlock()
	for _, a := range v.algorithms() {
		h := "Digest realm=" + quote(v.Realm) + ", qop=\"auth\", algorithm=" + a + ", nonce=" + quote(nonce) + ", opaque=\"venus-sim\""
		if stale {
			h += ", stale=true"
		}
		w.Header().Add("WWW-Authenticate", h)
	}
	w.WriteHeader(http.StatusUnauthorized)
}

// Verify checks the request's Authorization header. It returns ok when the
// digest is valid, and stale when the digest was valid for an expired nonce.
func (v *Verifier) Verify(r *http.Request) (ok, stale bool) {
	chs := ParseChallenges([]string{r.Header.Get("Authorization")})
	if len(chs) != 1 || !strings.EqualFold(chs[0].Scheme, "Digest") {
		return false, false
	}
	a := chs[0].Params
	alg, known := lookupAlgorithm(a["algorithm"])
	if !known || !v.offers(alg.name) || a["username"] != v.Username || a["realm"] != v.Realm {
		return false, false
	}
	if a["uri"] != r.URL.RequestURI() || a["qop"] != "auth" {
		return false, false
	}
	nc, err := strconv.ParseUint(a["nc"], 16, 32)
	if err != nil || a["cnonce"] == "" {
		return false, false
	}
	p := params{alg: alg, realm: v.Realm, nonce: a["nonce"], qop: "auth"}
	want := response(p, v.Username, v.Password, r.Method, a["uri"], a["nc"], a["cnonce"])
	if subtle.ConstantTimeCompare([]byte(want), []byte(a["response"])) != 1 {
		return false, false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.nonces[a["nonce"]]
	if st == nil || time.Since(st.issued) > v.ttl() {
		return false, true
	}
	if nc <= st.lastNC { // replayed or out-of-order nc
		return false, false
	}
	st.lastNC = nc
	return true, false
}

func (v *Verifier) offers(name string) bool {
	for _, a := range v.algorithms() {
		if strings.EqualFold(a, name) {
			return true
		}
	}
	return false
}

// Wrap protects next with Digest authentication.
func (v *Verifier) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, stale := v.Verify(r)
		if !ok {
			v.Challenge(w, stale)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ExpireNonces marks all outstanding nonces as expired (tests use this to
// exercise stale=true handling).
func (v *Verifier) ExpireNonces() {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, st := range v.nonces {
		st.issued = time.Time{}
	}
}
