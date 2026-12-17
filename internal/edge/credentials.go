package edge

import (
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/Venusystem/venus-guard/internal/edge/tokenstore"
)

// ErrNotEnrolled means no token is stored and no development fallback was given.
var ErrNotEnrolled = errors.New("agent not enrolled: run `venus-agent enroll -config <file> -code <code>` (or set VENUS_AGENT_TOKEN / -token-file for development)")

// Credentials holds the bearer token in memory and implements rotation:
// a rotated token is persisted as "pending" and used for subsequent
// requests; the first success promotes it to the main store. If the cloud
// rejects the pending token, the agent falls back to the main token.
//
// The token is never logged or included in errors.
type Credentials struct {
	mu           sync.Mutex
	set          tokenstore.Set
	persistent   bool // false for development fallbacks (env / -token-file)
	main         string
	pending      string
	usingPending bool
}

// LoadCredentials loads the stored token. Order: pending (an interrupted
// rotation), main, import (Windows enrollment hand-off, migrated to main),
// then the development fallback.
func LoadCredentials(set tokenstore.Set, fallback string) (*Credentials, error) {
	c := &Credentials{set: set, persistent: true}
	mainTok, e := set.Main.Load()
	if e != nil && !errors.Is(e, tokenstore.ErrNotFound) {
		return nil, fmt.Errorf("load agent token: %w", e)
	}
	if mainTok == "" {
		imported, e := set.Import.Load()
		switch {
		case e == nil:
			if e = set.Main.Save(imported); e != nil {
				return nil, fmt.Errorf("store imported agent token: %w", e)
			}
			if e = set.Import.Delete(); e != nil {
				return nil, fmt.Errorf("remove enrollment hand-off file: %w", e)
			}
			log.Print("enrollment token moved into the service's protected store")
			mainTok = imported
		case !errors.Is(e, tokenstore.ErrNotFound):
			return nil, fmt.Errorf("load enrollment token: %w", e)
		}
	}
	c.main = mainTok
	if p, e := set.Pending.Load(); e == nil {
		c.pending = p
		c.usingPending = true
	} else if !errors.Is(e, tokenstore.ErrNotFound) {
		log.Printf("ignoring unreadable pending token: %v", e)
	}
	if c.main == "" && !c.usingPending {
		if fallback == "" {
			return nil, ErrNotEnrolled
		}
		c.main = fallback
		c.persistent = false
	}
	return c, nil
}

// StaticCredentials wraps a fixed token (tests, development).
func StaticCredentials(token string) *Credentials {
	return &Credentials{main: token}
}

// Token returns the token to use for the next request.
func (c *Credentials) Token() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.usingPending {
		return c.pending
	}
	return c.main
}

// CanRotate reports whether rotated tokens can be persisted.
func (c *Credentials) CanRotate() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.persistent && !c.usingPending
}

// Accepted is called after a 2xx response that used token.
func (c *Credentials) Accepted(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.usingPending || token != c.pending {
		return
	}
	if e := c.set.Main.Save(c.pending); e != nil {
		// Keep using the pending token; promotion is retried on the next success.
		log.Printf("could not store rotated agent token: %v", e)
		return
	}
	if e := c.set.Pending.Delete(); e != nil {
		log.Printf("could not remove pending token file: %v", e)
	}
	c.main, c.pending, c.usingPending = c.pending, "", false
	log.Print("rotated agent token accepted and stored")
}

// Rejected is called after a 401 that used token. It returns true when the
// caller should retry once with the previous (main) token.
func (c *Credentials) Rejected(token string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.usingPending || token != c.pending || c.main == "" {
		return false
	}
	log.Print("rotated agent token rejected; reverting to previous token")
	_ = c.set.Pending.Delete()
	c.pending, c.usingPending = "", false
	return true
}

// BeginRotation persists a newly issued token as pending and starts using it.
func (c *Credentials) BeginRotation(token string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.persistent {
		return errors.New("token comes from a development fallback; rotation not persisted")
	}
	if e := c.set.Pending.Save(token); e != nil {
		return e
	}
	c.pending, c.usingPending = token, true
	return nil
}
