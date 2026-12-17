// Command signmanifest produces and verifies the signed agent update manifest
// served by GET /v1/agent/update (see docs/API_CONTRACT.md).
//
// The signed message is exactly:
//
//	<version> "\n" <sha256-lowercase-hex>
//
// with no trailing newline. The signature is ed25519, encoded as standard
// base64. The public key (UPDATE_SIGNING_PUBLIC_KEY on the cloud) is the
// 32-byte ed25519 public key encoded as standard base64.
//
// Usage:
//
//	signmanifest -genkey -private-out update-signing.key
//	UPDATE_SIGNING_PRIVATE_KEY=... signmanifest -version 1.2.3 -file venus-agent.exe \
//	    -url https://downloads.example.com/venus-agent-1.2.3.exe -out update-manifest.json
//	signmanifest -verify update-manifest.json -file venus-agent.exe -public-key <base64>
//
// The private key is read only from the environment variable named by
// -key-env (default UPDATE_SIGNING_PRIVATE_KEY) and may be either the 32-byte
// seed or the 64-byte expanded private key, standard base64. It is never
// accepted on the command line so it cannot leak into process listings or
// CI logs.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// Manifest is the JSON body returned by GET /v1/agent/update.
type Manifest struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

var versionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.\-+]+)?$`)

// Message returns the exact bytes that are signed for a version and digest.
func Message(version, sha256Hex string) []byte {
	return []byte(version + "\n" + sha256Hex)
}

// ParsePrivateKey accepts a base64 32-byte seed or 64-byte private key.
func ParsePrivateKey(b64 string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("private key is not valid base64: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		k := ed25519.PrivateKey(raw)
		// Reject a corrupted 64-byte key whose public half does not match its seed.
		if !ed25519.NewKeyFromSeed(k.Seed()).Equal(k) {
			return nil, errors.New("64-byte private key is inconsistent")
		}
		return k, nil
	default:
		return nil, fmt.Errorf("private key must decode to %d or %d bytes, got %d", ed25519.SeedSize, ed25519.PrivateKeySize, len(raw))
	}
}

// ParsePublicKey accepts a base64 32-byte ed25519 public key.
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("public key is not valid base64: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key must decode to %d bytes, got %d", ed25519.PublicKeySize, len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

// FileSHA256 returns the lowercase hex sha256 of a file.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Sign builds a signed manifest.
func Sign(key ed25519.PrivateKey, version, url, sha256Hex string) (Manifest, error) {
	if !versionRE.MatchString(version) {
		return Manifest{}, fmt.Errorf("version %q is not semver without a leading v (e.g. 1.2.3)", version)
	}
	if len(sha256Hex) != 64 || strings.ToLower(sha256Hex) != sha256Hex {
		return Manifest{}, errors.New("sha256 must be 64 lowercase hex characters")
	}
	if _, err := hex.DecodeString(sha256Hex); err != nil {
		return Manifest{}, fmt.Errorf("sha256 is not hex: %w", err)
	}
	if !strings.HasPrefix(url, "https://") {
		return Manifest{}, errors.New("url must be https://")
	}
	sig := ed25519.Sign(key, Message(version, sha256Hex))
	return Manifest{Version: version, URL: url, SHA256: sha256Hex, Signature: base64.StdEncoding.EncodeToString(sig)}, nil
}

// Verify checks a manifest signature against a public key.
func Verify(pub ed25519.PublicKey, m Manifest) error {
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		return fmt.Errorf("signature is not valid base64: %w", err)
	}
	if !ed25519.Verify(pub, Message(m.Version, m.SHA256), sig) {
		return errors.New("signature verification FAILED")
	}
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "signmanifest:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("signmanifest", flag.ContinueOnError)
	genkey := fs.Bool("genkey", false, "generate a new key pair; writes the private key to -private-out and prints the public key")
	privateOut := fs.String("private-out", "", "file to write the generated base64 private key seed to (mode 0600, must not exist)")
	version := fs.String("version", "", "release version without leading v, e.g. 1.2.3")
	file := fs.String("file", "", "agent binary to hash")
	url := fs.String("url", "", "https download URL of the agent binary")
	out := fs.String("out", "", "manifest output path (default stdout)")
	keyEnv := fs.String("key-env", "UPDATE_SIGNING_PRIVATE_KEY", "environment variable holding the base64 private key")
	verify := fs.String("verify", "", "manifest JSON file to verify")
	publicKey := fs.String("public-key", "", "base64 ed25519 public key for -verify (default $UPDATE_SIGNING_PUBLIC_KEY)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	switch {
	case *genkey:
		if *privateOut == "" {
			return errors.New("-genkey requires -private-out")
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(*privateOut, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(priv.Seed())); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "UPDATE_SIGNING_PUBLIC_KEY=%s\n", base64.StdEncoding.EncodeToString(pub))
		return nil

	case *verify != "":
		pk := *publicKey
		if pk == "" {
			pk = os.Getenv("UPDATE_SIGNING_PUBLIC_KEY")
		}
		pub, err := ParsePublicKey(pk)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(*verify)
		if err != nil {
			return err
		}
		var m Manifest
		if err := json.Unmarshal(b, &m); err != nil {
			return fmt.Errorf("manifest JSON: %w", err)
		}
		if err := Verify(pub, m); err != nil {
			return err
		}
		if *file != "" {
			got, err := FileSHA256(*file)
			if err != nil {
				return err
			}
			if got != m.SHA256 {
				return fmt.Errorf("file sha256 %s does not match manifest %s", got, m.SHA256)
			}
		}
		fmt.Fprintf(stdout, "OK: version %s sha256 %s signature valid\n", m.Version, m.SHA256)
		return nil

	default:
		if *version == "" || *file == "" || *url == "" {
			return errors.New("signing requires -version, -file and -url (or use -genkey / -verify)")
		}
		secret := os.Getenv(*keyEnv)
		if secret == "" {
			return fmt.Errorf("environment variable %s is empty; refusing to produce an unsigned manifest", *keyEnv)
		}
		key, err := ParsePrivateKey(secret)
		if err != nil {
			return err
		}
		sum, err := FileSHA256(*file)
		if err != nil {
			return err
		}
		m, err := Sign(key, *version, *url, sum)
		if err != nil {
			return err
		}
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		b = append(b, '\n')
		if *out == "" {
			_, err = stdout.Write(b)
			return err
		}
		return os.WriteFile(*out, b, 0o644)
	}
}
