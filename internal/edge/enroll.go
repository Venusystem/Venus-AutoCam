package edge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/Venusystem/venus-guard/internal/edge/tokenstore"
	"github.com/Venusystem/venus-guard/internal/model"
)

// EnrollOptions configures Enroll.
type EnrollOptions struct {
	Version    string
	Hostname   string // default os.Hostname()
	Force      bool   // re-enroll even if an agent_id is stored
	HTTPClient *http.Client
}

// Enroll exchanges a single-use enrollment code for an agent identity and
// token. The agent_id is stored in the local database; the token goes to
// the protected token store (on Windows, a machine-scope DPAPI hand-off
// file that the service converts to its own user-scope store on start).
func Enroll(ctx context.Context, c model.Config, code string, opts EnrollOptions) (string, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return "", errors.New("enrollment code required")
	}
	if e := ValidateCloudURL(c.CloudURL); e != nil {
		return "", e
	}
	store, e := OpenStore(ctx, c.Database)
	if e != nil {
		return "", fmt.Errorf("open local database: %w", e)
	}
	defer store.Close()
	existing, e := store.Get(ctx, kvAgentID)
	if e != nil {
		return "", e
	}
	if existing != "" && !opts.Force {
		return "", fmt.Errorf("already enrolled as agent %s; use -force to replace the identity", existing)
	}
	host := opts.Hostname
	if host == "" {
		host, _ = os.Hostname()
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = newHTTPClient()
	}
	resp, e := enroll(ctx, hc, c.CloudURL, code, host, opts.Version)
	if e != nil {
		return "", fmt.Errorf("enroll: %s: %w", outcomeClass(e), e)
	}
	set := tokenstore.Open(TokenPath(c))
	if e = set.EnrollmentStore().Save(resp.Token); e != nil {
		return "", fmt.Errorf("store agent token: %w", e)
	}
	// A new identity invalidates any token left from a previous enrollment.
	_ = set.Pending.Delete()
	if set.EnrollmentStore() != set.Main {
		_ = set.Main.Delete()
	}
	if e = store.Set(ctx, kvAgentID, resp.AgentID, kvEnrolledAt, now(), kvEnrolledCloud, c.CloudURL); e != nil {
		return "", e
	}
	return resp.AgentID, nil
}
