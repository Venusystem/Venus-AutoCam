package hikvision

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

// TLSPolicy configures HTTPS verification for one device. Certificate chain
// and hostname verification are ALWAYS performed (InsecureSkipVerify is never
// set). Typical deployments:
//
//   - Device certificate issued by a site CA: set CAFile to that CA.
//   - Self-signed device certificate: set CAFile to the device certificate
//     itself and optionally PinSHA256. The certificate must carry a SAN that
//     matches the configured address (IP SAN for IP addresses); Go ignores the
//     legacy Common Name, and some factory Hikvision certificates lack SANs, in
//     which case a proper certificate must be installed on the device.
//
// PinSHA256, when set, additionally requires the leaf certificate's DER SHA-256
// to match (hex, colons/spaces ignored, case-insensitive).
type TLSPolicy struct {
	CAFile    string `json:"ca_file,omitempty"`
	PinSHA256 string `json:"pin_sha256,omitempty"`
}

// ErrPinMismatch is returned when the device certificate does not match the pin.
var ErrPinMismatch = errors.New("hikvision: certificate fingerprint does not match pin")

// NormalizePin canonicalises a hex SHA-256 fingerprint.
func NormalizePin(pin string) (string, error) {
	p := strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(pin))
	if b, err := hex.DecodeString(p); err != nil || len(b) != sha256.Size {
		return "", errors.New("hikvision: pin must be a hex SHA-256 fingerprint")
	}
	return p, nil
}

// Fingerprint returns the hex SHA-256 of a certificate's DER encoding.
func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

// TLSConfig builds a verifying tls.Config for the policy.
func (p TLSPolicy) TLSConfig() (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if p.CAFile != "" {
		pem, err := os.ReadFile(p.CAFile)
		if err != nil {
			return nil, fmt.Errorf("hikvision: read CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("hikvision: CA file contains no PEM certificates")
		}
		cfg.RootCAs = pool
	}
	if p.PinSHA256 != "" {
		pin, err := NormalizePin(p.PinSHA256)
		if err != nil {
			return nil, err
		}
		// VerifyConnection runs after normal chain + hostname verification.
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || Fingerprint(cs.PeerCertificates[0]) != pin {
				return ErrPinMismatch
			}
			return nil
		}
	}
	return cfg, nil
}
