// Package onvif implements the small ONVIF subset Venus Guard needs:
// WS-Discovery probing (used only by cmd/discover) and Device service calls
// (GetSystemDateAndTime, GetDeviceInformation, GetServices, GetCapabilities)
// authenticated with WS-Security UsernameToken PasswordDigest.
//
// Tested only against an in-process SOAP server; no real ONVIF device has been
// exercised yet.
package onvif

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

const createdLayout = "2006-01-02T15:04:05.000Z"

// PasswordDigest computes Base64(SHA1(nonce + created + password)) as defined by
// the WS-Security UsernameToken Profile 1.0 (§3.1), where nonce is the raw
// (decoded) nonce bytes.
func PasswordDigest(nonce []byte, created, password string) string {
	h := sha1.New()
	h.Write(nonce)
	h.Write([]byte(created))
	h.Write([]byte(password))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// securityHeader renders a wsse:Security header with a fresh nonce. created is
// the device's notion of now (local clock corrected by the measured offset).
func securityHeader(username, password string, created time.Time) string {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	c := created.UTC().Format(createdLayout)
	return fmt.Sprintf(`<wsse:Security s:mustUnderstand="1" xmlns:wsse="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-secext-1.0.xsd" xmlns:wsu="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-wssecurity-utility-1.0.xsd">`+
		`<wsse:UsernameToken><wsse:Username>%s</wsse:Username>`+
		`<wsse:Password Type="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-username-token-profile-1.0#PasswordDigest">%s</wsse:Password>`+
		`<wsse:Nonce EncodingType="http://docs.oasis-open.org/wss/2004/01/oasis-200401-wss-soap-message-security-1.0#Base64Binary">%s</wsse:Nonce>`+
		`<wsu:Created>%s</wsu:Created></wsse:UsernameToken></wsse:Security>`,
		escape(username), PasswordDigest(nonce, c, password), base64.StdEncoding.EncodeToString(nonce), c)
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}
