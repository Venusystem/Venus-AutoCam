// Package update implements signed agent self-updates.
//
// Protocol: GET /v1/agent/update returns 204 (nothing to do) or
// {version, url, sha256, signature}. signature is base64 ed25519 over the
// bytes "version\nsha256" (sha256 as lowercase hex). The public key is
// compiled into the binary with
//
//	-ldflags "-X github.com/Venusystem/venus-guard/internal/update.BuildPublicKey=<base64>"
//
// or, only when no key was compiled in, taken from config update_public_key.
//
// Flow: Check -> Verify manifest signature -> reject downgrade/same version
// -> download over HTTPS only (size capped) -> verify sha256 -> write
// "<exe>.new" plus "<exe>.new.json" (the signed manifest) next to the
// binary. The agent then exits with ExitCodeUpdateStaged.
//
// Applying: this package never executes the downloaded file. ApplyStaged
// (exposed as `venus-agent apply-update`, intended to be run by the
// installer-provided updater or an administrator with the service stopped)
// re-verifies the staged file against the signed manifest and then renames
// "<exe>" to "<exe>.old" and "<exe>.new" to "<exe>". After that, the
// service manager starts the new, verified binary as usual.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// BuildPublicKey is set at link time (base64 ed25519 public key).
var BuildPublicKey string

// ExitCodeUpdateStaged is the process / service-specific exit code used when
// a verified update has been staged and the process stops so that the
// updater can swap binaries.
const ExitCodeUpdateStaged = 75

// MaxDownloadBytes caps the downloaded binary size.
const MaxDownloadBytes = 200 << 20

// Info is the update manifest returned by the cloud.
type Info struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

// ErrStaged is returned (wrapped) when an update was staged and the agent
// should exit with ExitCodeUpdateStaged.
var ErrStaged = errors.New("verified update staged; restart required")

// ResolvePublicKey picks the compiled-in key, else the configured key.
// It returns nil (updates disabled) if neither is set.
func ResolvePublicKey(configured string) (ed25519.PublicKey, error) {
	src := strings.TrimSpace(BuildPublicKey)
	if src == "" {
		src = strings.TrimSpace(configured)
	}
	if src == "" {
		return nil, nil
	}
	b, e := base64.StdEncoding.DecodeString(src)
	if e != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("update public key must be base64 of 32 bytes")
	}
	return ed25519.PublicKey(b), nil
}

// SignedMessage is the exact byte string covered by the signature.
func SignedMessage(version, sha string) []byte {
	return []byte(version + "\n" + strings.ToLower(sha))
}

// Verify checks the manifest's signature and fields. It does not look at
// the binary.
func Verify(info Info, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("no update public key configured")
	}
	if strings.HasPrefix(info.Version, "v") {
		return errors.New("update version must not have a leading \"v\"")
	}
	if _, e := ParseVersion(info.Version); e != nil {
		return e
	}
	sum, e := hex.DecodeString(info.SHA256)
	if e != nil || len(sum) != sha256.Size {
		return errors.New("sha256 must be 64 hex characters")
	}
	sig, e := base64.StdEncoding.DecodeString(info.Signature)
	if e != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("signature must be base64 ed25519")
	}
	if !ed25519.Verify(pub, SignedMessage(info.Version, info.SHA256), sig) {
		return errors.New("update signature invalid")
	}
	return nil
}

// IsNewer reports whether candidate is strictly newer than current.
func IsNewer(current, candidate string) (bool, error) {
	c, e := CompareStrings(candidate, current)
	if e != nil {
		return false, e
	}
	return c > 0, nil
}

// Updater checks for, downloads and stages updates.
type Updater struct {
	// Check performs GET /v1/agent/update; nil Info means no update (204).
	Fetch func(ctx context.Context) (*Info, error)
	// HTTP downloads the binary. Redirects are allowed only to HTTPS.
	HTTP           *http.Client
	PublicKey      ed25519.PublicKey
	CurrentVersion string
	// ExePath is the running binary; staging writes ExePath+".new".
	ExePath string
	// AllowHTTPForTest permits http:// download URLs. Tests only.
	AllowHTTPForTest bool
}

// StagedPath and ManifestPath are the staging file names.
func StagedPath(exe string) string   { return exe + ".new" }
func ManifestPath(exe string) string { return exe + ".new.json" }

// CheckAndStage fetches the manifest and, if it is a valid, signed, newer
// version that is not already staged, downloads and stages it. It returns
// the staged version, or "" if nothing was staged.
func (u *Updater) CheckAndStage(ctx context.Context) (string, error) {
	info, e := u.Fetch(ctx)
	if e != nil || info == nil {
		return "", e
	}
	if e = Verify(*info, u.PublicKey); e != nil {
		return "", e
	}
	newer, e := IsNewer(u.CurrentVersion, info.Version)
	if e != nil {
		return "", fmt.Errorf("compare versions: %w", e)
	}
	if !newer {
		return "", fmt.Errorf("refusing update %s: not newer than %s", info.Version, u.CurrentVersion)
	}
	if staged, e := readManifest(u.ExePath); e == nil && staged.Version == info.Version && staged.SHA256 == strings.ToLower(info.SHA256) {
		if verifyFile(StagedPath(u.ExePath), staged.SHA256) == nil {
			return "", nil // already staged; avoid an exit/restart loop
		}
	}
	if e = u.download(ctx, *info); e != nil {
		return "", e
	}
	return info.Version, nil
}

func (u *Updater) download(ctx context.Context, info Info) error {
	parsed, e := url.Parse(info.URL)
	if e != nil || parsed.Host == "" {
		return errors.New("invalid update URL")
	}
	if parsed.Scheme != "https" && !(u.AllowHTTPForTest && parsed.Scheme == "http") {
		return errors.New("update URL must be HTTPS")
	}
	client := u.HTTP
	if client == nil {
		client = &http.Client{}
	}
	c := *client
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" && !u.AllowHTTPForTest {
			return errors.New("redirect to non-HTTPS update URL refused")
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if e != nil {
		return e
	}
	resp, e := c.Do(req)
	if e != nil {
		return fmt.Errorf("download update: %w", e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download update: HTTP %d", resp.StatusCode)
	}

	staged := StagedPath(u.ExePath)
	tmp := staged + ".part"
	f, e := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if e != nil {
		return e
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, MaxDownloadBytes+1))
	if e == nil && n > MaxDownloadBytes {
		e = errors.New("update exceeds size limit")
	}
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e == nil && hex.EncodeToString(h.Sum(nil)) != strings.ToLower(info.SHA256) {
		e = errors.New("update sha256 mismatch")
	}
	if e != nil {
		_ = os.Remove(tmp)
		return e
	}
	if e = os.Rename(tmp, staged); e != nil {
		_ = os.Remove(tmp)
		return e
	}
	info.SHA256 = strings.ToLower(info.SHA256)
	m, _ := json.MarshalIndent(info, "", "  ")
	return os.WriteFile(ManifestPath(u.ExePath), m, 0o600)
}

func readManifest(exe string) (Info, error) {
	var info Info
	b, e := os.ReadFile(ManifestPath(exe))
	if e != nil {
		return info, e
	}
	e = json.Unmarshal(b, &info)
	return info, e
}

func verifyFile(path, sha string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return e
	}
	if hex.EncodeToString(h.Sum(nil)) != strings.ToLower(sha) {
		return errors.New("staged update sha256 mismatch")
	}
	return nil
}

// ApplyStaged re-verifies the staged binary next to exe (signature, hash and
// version) and swaps it into place, keeping the previous binary as
// exe+".old". It never runs the staged file.
func ApplyStaged(exe string, pub ed25519.PublicKey, currentVersion string) (string, error) {
	info, e := readManifest(exe)
	if e != nil {
		return "", fmt.Errorf("no staged update: %w", e)
	}
	if e = Verify(info, pub); e != nil {
		return "", e
	}
	newer, e := IsNewer(currentVersion, info.Version)
	if e != nil {
		return "", e
	}
	if !newer {
		return "", fmt.Errorf("refusing staged %s: not newer than %s", info.Version, currentVersion)
	}
	staged := StagedPath(exe)
	if e = verifyFile(staged, info.SHA256); e != nil {
		return "", e
	}
	old := exe + ".old"
	_ = os.Remove(old)
	// Renaming a running executable is permitted on Windows and Unix.
	if e = os.Rename(exe, old); e != nil {
		return "", fmt.Errorf("move current binary aside: %w", e)
	}
	if e = os.Rename(staged, exe); e != nil {
		_ = os.Rename(old, exe)
		return "", fmt.Errorf("install staged binary: %w", e)
	}
	_ = os.Remove(ManifestPath(exe))
	return info.Version, nil
}
