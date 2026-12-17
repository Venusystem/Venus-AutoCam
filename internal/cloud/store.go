package cloud

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Venusystem/venus-guard/internal/meta"
	_ "github.com/jackc/pgx/v5/stdlib"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Config carries deployment settings; secrets come from the environment.
type Config struct {
	CookieSecure     bool
	PublicBaseURL    string
	SMSCostMicros    int64
	SMSWebhookSecret string
	UpdatePublicKey  []byte // ed25519 public key for agent release manifests
}

type Server struct {
	DB      *sql.DB
	Config  Config
	started time.Time
	limiter *rateLimiter

	metaMu      sync.RWMutex
	permissions meta.Permissions
	policies    meta.Policies
}

// Open connects, applies versioned migrations under an advisory lock, seeds
// default metadata and loads the active metadata versions.
func Open(ctx context.Context, dsn string) (*Server, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxIdleTime(5 * time.Minute)
	s := &Server{DB: db, started: time.Now(), limiter: newRateLimiter(),
		permissions: meta.DefaultPermissions(), policies: meta.DefaultPolicies()}
	if err = s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err = s.seed(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("seed: %w", err)
	}
	if err = s.ReloadMetadata(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Server) migrate(ctx context.Context) error {
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Serialize concurrent cloud replicas starting at once.
	if _, err = conn.ExecContext(ctx, "SELECT pg_advisory_lock(7413001)"); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock(7413001)")
	if _, err = conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations(
		version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		version := strings.TrimSuffix(strings.TrimPrefix(name, "migrations/"), ".sql")
		var done bool
		if err = conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)", version).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		// Simple protocol: a migration file may contain several statements.
		if _, err = tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", version, err)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version) VALUES($1)", version); err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) seed(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range meta.DefaultPackages() {
		limits, _ := json.Marshal(p.Limits)
		if _, err = tx.ExecContext(ctx, `INSERT INTO packages(id,name,limits) VALUES($1,$2,$3)
			ON CONFLICT(id) DO NOTHING`, p.ID, p.Name, limits); err != nil {
			return err
		}
	}
	defaults := map[string][]byte{}
	perm, _ := json.Marshal(meta.DefaultPermissions())
	pol, _ := json.Marshal(meta.DefaultPolicies())
	defaults[meta.KindPermissions], defaults[meta.KindPolicies] = perm, pol
	for kind, body := range defaults {
		if _, err = tx.ExecContext(ctx, `INSERT INTO metadata_documents(kind,version,body,checksum,status,created_by,activated_at)
			SELECT $1,1,$2,$3,'active','system',now()
			WHERE NOT EXISTS(SELECT 1 FROM metadata_documents WHERE kind=$1)`, kind, body, meta.Checksum(body)); err != nil {
			return err
		}
	}
	if err = syncSystemRoles(ctx, tx, meta.DefaultPermissions()); err != nil {
		return err
	}
	return tx.Commit()
}

// syncSystemRoles keeps the built-in roles in step with the active permission metadata.
func syncSystemRoles(ctx context.Context, tx *sql.Tx, p meta.Permissions) error {
	for _, r := range p.Roles {
		if _, err := tx.ExecContext(ctx, `INSERT INTO roles(id,company_id,name,permissions,system) VALUES($1,NULL,$2,$3,true)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name, permissions=excluded.permissions WHERE roles.system`,
			r.ID, r.Name, pgArray(r.Permissions)); err != nil {
			return err
		}
	}
	return nil
}

// ReloadMetadata loads the active permission and policy documents.
func (s *Server) ReloadMetadata(ctx context.Context) error {
	var permBody, polBody []byte
	err := s.DB.QueryRowContext(ctx, `SELECT
		(SELECT body FROM metadata_documents WHERE kind='permissions' AND status='active'),
		(SELECT body FROM metadata_documents WHERE kind='policies' AND status='active')`).Scan(&permBody, &polBody)
	if err != nil {
		return err
	}
	var perm meta.Permissions
	var pol meta.Policies
	if err = meta.ParsePermissions(permBody, &perm); err != nil {
		return err
	}
	if err = meta.ParsePolicies(polBody, &pol); err != nil {
		return err
	}
	s.metaMu.Lock()
	s.permissions, s.policies = perm, pol
	s.metaMu.Unlock()
	return nil
}

func (s *Server) Permissions() meta.Permissions {
	s.metaMu.RLock()
	defer s.metaMu.RUnlock()
	return s.permissions
}

func (s *Server) Policies() meta.Policies {
	s.metaMu.RLock()
	defer s.metaMu.RUnlock()
	return s.policies
}

// errNotFound maps to HTTP 404.
var errNotFound = errors.New("not found")

// tenantTx runs fn in a transaction restricted by PostgreSQL row-level
// security to one company. It is the default for all customer-facing reads
// and writes; Go code must still filter by company explicitly.
func (s *Server) tenantTx(ctx context.Context, company string, fn func(*sql.Tx) error) error {
	if company == "" {
		return errors.New("tenant scope required")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET LOCAL ROLE venus_tenant"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "SELECT set_config('venus.tenant', $1, true)", company); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// platformTx runs without row-level security. Use only for authentication
// lookups, background workers and audited platform administration.
func (s *Server) platformTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// pgArray encodes a text[] literal for database/sql.
func pgArray(items []string) string {
	quoted := make([]string, len(items))
	for i, x := range items {
		quoted[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(x) + `"`
	}
	return "{" + strings.Join(quoted, ",") + "}"
}

// parsePgArray decodes a simple text[] value (no NULLs, no nesting).
func parsePgArray(s string) []string {
	s = strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")
	if s == "" {
		return []string{}
	}
	var out []string
	var cur strings.Builder
	quoted, escaped := false, false
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	return append(out, cur.String())
}
