// Package httpdigest implements the client side of HTTP Digest access
// authentication (RFC 7616) for device APIs, plus a small server-side verifier
// used by tests and the local simulator.
//
// Supported: algorithms MD5, MD5-sess, SHA-256, SHA-256-sess; qop "auth" and the
// legacy RFC 2069 form without qop; nonce reuse with an incrementing nc counter;
// stale=true renegotiation. Not supported: qop "auth-int", userhash, SHA-512-256,
// and Basic authentication (never sent, so passwords are not exposed in clear).
package httpdigest

import (
	"strings"
)

// Challenge is one parsed WWW-Authenticate challenge.
type Challenge struct {
	Scheme string
	Params map[string]string // lower-case keys
}

// ParseChallenges parses all challenges from one or more WWW-Authenticate
// header values. Malformed input yields the challenges parsed so far.
func ParseChallenges(headers []string) []Challenge {
	var out []Challenge
	for _, h := range headers {
		out = append(out, parseHeader(h)...)
	}
	return out
}

type lexer struct {
	s string
	i int
}

func (l *lexer) skipSpace() {
	for l.i < len(l.s) && (l.s[l.i] == ' ' || l.s[l.i] == '\t') {
		l.i++
	}
}

func (l *lexer) skipSeparators() {
	for l.i < len(l.s) && (l.s[l.i] == ' ' || l.s[l.i] == '\t' || l.s[l.i] == ',') {
		l.i++
	}
}

func isTokenChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~/", c) >= 0
}

func (l *lexer) token() string {
	start := l.i
	for l.i < len(l.s) && isTokenChar(l.s[l.i]) {
		l.i++
	}
	return l.s[start:l.i]
}

// value reads a token or quoted-string (with backslash escapes).
func (l *lexer) value() string {
	if l.i >= len(l.s) || l.s[l.i] != '"' {
		return l.token()
	}
	l.i++
	var b strings.Builder
	for l.i < len(l.s) {
		c := l.s[l.i]
		l.i++
		switch {
		case c == '\\' && l.i < len(l.s):
			b.WriteByte(l.s[l.i])
			l.i++
		case c == '"':
			return b.String()
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// peekParam reports whether the next token is followed by '=' (an auth-param)
// rather than being a new auth-scheme.
func (l *lexer) peekParam() bool {
	j := l.i
	for j < len(l.s) && isTokenChar(l.s[j]) {
		j++
	}
	for j < len(l.s) && (l.s[j] == ' ' || l.s[j] == '\t') {
		j++
	}
	return j < len(l.s) && l.s[j] == '='
}

func parseHeader(h string) []Challenge {
	l := &lexer{s: h}
	var out []Challenge
	for {
		l.skipSeparators()
		if l.i >= len(l.s) {
			return out
		}
		scheme := l.token()
		if scheme == "" {
			return out
		}
		ch := Challenge{Scheme: scheme, Params: map[string]string{}}
		for {
			l.skipSeparators()
			if l.i >= len(l.s) || !l.peekParam() {
				break
			}
			key := strings.ToLower(l.token())
			l.skipSpace()
			l.i++ // '='
			l.skipSpace()
			ch.Params[key] = l.value()
		}
		out = append(out, ch)
	}
}

// quote renders a quoted-string, escaping '"' and '\'.
func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}
