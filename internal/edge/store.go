package edge

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/monitor"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// DefaultOutboxMaxRows is the default cap on buffered events.
const DefaultOutboxMaxRows = 200000

// Batch is the maximum events per POST /v1/agent/events.
const Batch = 100

// KV keys. Values are never secrets.
const (
	kvAgentID       = "agent_id"
	kvEnrolledAt    = "enrolled_at"
	kvEnrolledCloud = "enrolled_cloud_url"
	kvHeartbeatAt   = "last_heartbeat_at"
	kvHeartbeatRes  = "last_heartbeat_result"
	kvHeartbeatOKAt = "last_heartbeat_ok_at"
	kvFlushAt       = "last_flush_at"
	kvFlushRes      = "last_flush_result"
	kvTokenRotated  = "token_rotated_at"
	kvCompacted     = "outbox_compacted_total"
	kvStagedUpdate  = "staged_update_version"
)

// Store is the agent's local SQLite database: check state, ordered
// outbox and key/value metadata.
type Store struct {
	db *sql.DB
}

// OpenStore opens (creating if needed) and migrates the database. Opening
// is retried briefly when another process holds the lock (for example the
// service switching a new file to WAL while `status` runs), because SQLite
// can report SQLITE_BUSY for journal-mode changes without waiting.
func OpenStore(ctx context.Context, path string) (*Store, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		s, e := openStore(ctx, path)
		if e == nil || !isBusy(e) || time.Now().After(deadline) {
			return s, e
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func isBusy(e error) bool {
	msg := e.Error()
	return strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(msg, "database is locked")
}

func openStore(ctx context.Context, path string) (*Store, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, e := sql.Open("sqlite", dsn)
	if e != nil {
		return nil, e
	}
	// One connection serialises writers and keeps in-memory test databases
	// on a single handle.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if e = s.migrate(ctx); e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

type migrationFile struct {
	version int
	name    string
}

func migrations() ([]migrationFile, error) {
	entries, e := fs.ReadDir(migrationFS, "migrations")
	if e != nil {
		return nil, e
	}
	var out []migrationFile
	for _, en := range entries {
		prefix, _, ok := strings.Cut(en.Name(), "_")
		v, err := strconv.Atoi(prefix)
		if !ok || err != nil || v < 1 {
			return nil, fmt.Errorf("bad migration name %q", en.Name())
		}
		out = append(out, migrationFile{v, en.Name()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("migrations must be numbered 1..n without gaps; found %d at position %d", m.version, i+1)
		}
	}
	return out, nil
}

// SchemaVersion returns the applied schema version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v sql.NullInt64
	e := s.db.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_version").Scan(&v)
	return int(v.Int64), e
}

// migrate applies each pending migration in its own IMMEDIATE transaction
// together with its schema_version row, so a failure leaves the previous
// version and two processes opening the database at once (service and
// `status`) cannot both apply the same migration.
func (s *Store) migrate(ctx context.Context) error {
	if _, e := s.db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_version(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)"); e != nil {
		return e
	}
	all, e := migrations()
	if e != nil {
		return e
	}
	for {
		applied, e := s.applyNext(ctx, all)
		if e != nil || !applied {
			return e
		}
	}
}

func (s *Store) applyNext(ctx context.Context, all []migrationFile) (applied bool, err error) {
	conn, e := s.db.Conn(ctx)
	if e != nil {
		return false, e
	}
	defer conn.Close()
	if _, e = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); e != nil {
		return false, e
	}
	defer func() {
		if err != nil {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		}
	}()
	var current sql.NullInt64
	if e = conn.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_version").Scan(&current); e != nil {
		return false, e
	}
	v := int(current.Int64)
	if v > len(all) {
		return false, fmt.Errorf("database schema version %d is newer than this agent supports (%d)", v, len(all))
	}
	if v == len(all) {
		_, e = conn.ExecContext(ctx, "COMMIT")
		return false, e
	}
	m := all[v]
	body, e := migrationFS.ReadFile("migrations/" + m.name)
	if e != nil {
		return false, e
	}
	if _, e = conn.ExecContext(ctx, string(body)); e != nil {
		return false, fmt.Errorf("migration %s: %w", m.name, e)
	}
	if _, e = conn.ExecContext(ctx, "INSERT INTO schema_version(version, applied_at) VALUES(?, ?)", m.version, now()); e != nil {
		return false, e
	}
	if _, e = conn.ExecContext(ctx, "COMMIT"); e != nil {
		return false, e
	}
	return true, nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// SaveResult records an outcome: updates check_state (thresholds applied)
// and, when the status changes, appends an event to the outbox in the same
// transaction. It returns the new state.
func (s *Store) SaveResult(ctx context.Context, o monitor.Outcome) (model.State, error) {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return model.State{}, e
	}
	defer tx.Rollback()
	d, c := o.Task.Device, o.Task.Check
	var raw string
	var old model.State
	e = tx.QueryRowContext(ctx, "SELECT state FROM check_state WHERE device_id=? AND check_id=?", d.ID, c.ID).Scan(&raw)
	switch {
	case e == nil:
		if e = json.Unmarshal([]byte(raw), &old); e != nil {
			return model.State{}, e
		}
	case !errors.Is(e, sql.ErrNoRows):
		return model.State{}, e
	}
	next := old.Apply(o.Result, c)
	b, _ := json.Marshal(next)
	at := o.At.UTC().Format(time.RFC3339Nano)
	changed := next.Status != old.Status
	_, e = tx.ExecContext(ctx, `INSERT INTO check_state(device_id, check_id, state, last_checked_at, last_changed_at, detail)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id, check_id) DO UPDATE SET
			state = excluded.state,
			last_checked_at = excluded.last_checked_at,
			last_changed_at = CASE WHEN ? THEN excluded.last_changed_at ELSE check_state.last_changed_at END,
			detail = excluded.detail`,
		d.ID, c.ID, string(b), at, at, o.Result.Detail, changed)
	if e != nil {
		return model.State{}, e
	}
	if changed {
		// Only status changes (including the initial UNKNOWN) are events.
		ev := model.Event{DeviceID: d.ID, Name: d.Name, Kind: d.Kind, ParentID: d.ParentID, CheckID: c.ID, Status: next.Status, Detail: o.Result.Detail, At: o.At}
		pb, _ := json.Marshal(ev)
		if _, e = tx.ExecContext(ctx, "INSERT INTO outbox(payload, device_id, check_id, status) VALUES(?, ?, ?, ?)", string(pb), d.ID, c.ID, next.Status); e != nil {
			return model.State{}, e
		}
	}
	return next, tx.Commit()
}

// Pending returns up to limit oldest events, in sequence order.
func (s *Store) Pending(ctx context.Context, limit int) ([]model.Event, error) {
	rows, e := s.db.QueryContext(ctx, "SELECT seq, payload FROM outbox ORDER BY seq LIMIT ?", limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var events []model.Event
	for rows.Next() {
		var seq int64
		var raw string
		if e = rows.Scan(&seq, &raw); e != nil {
			return nil, e
		}
		var ev model.Event
		if e = json.Unmarshal([]byte(raw), &ev); e != nil {
			return nil, e
		}
		ev.Seq = seq
		events = append(events, ev)
	}
	return events, rows.Err()
}

// Ack deletes events up to and including seq after the cloud accepted them.
func (s *Store) Ack(ctx context.Context, seq int64) error {
	_, e := s.db.ExecContext(ctx, "DELETE FROM outbox WHERE seq <= ?", seq)
	return e
}

// Depth returns the number of buffered events.
func (s *Store) Depth(ctx context.Context) (int, error) {
	var n int
	e := s.db.QueryRowContext(ctx, "SELECT count(*) FROM outbox").Scan(&n)
	return n, e
}

// Compact enforces maxRows: if the outbox is larger, it deletes the oldest
// UNKNOWN/PASS transitions that are superseded by a newer event for the same
// device/check. FAIL/NOT_SUPPORTED events and the latest event per
// device/check are never dropped, so the outbox may stay above the cap.
// It returns the number of deleted rows.
func (s *Store) Compact(ctx context.Context, maxRows int) (int, error) {
	if maxRows <= 0 {
		maxRows = DefaultOutboxMaxRows
	}
	depth, e := s.Depth(ctx)
	if e != nil || depth <= maxRows {
		return 0, e
	}
	res, e := s.db.ExecContext(ctx, `DELETE FROM outbox WHERE seq IN (
		SELECT o.seq FROM outbox o
		WHERE o.status IN ('UNKNOWN', 'PASS')
		  AND EXISTS (SELECT 1 FROM outbox n
		              WHERE n.device_id = o.device_id AND n.check_id = o.check_id AND n.seq > o.seq)
		ORDER BY o.seq
		LIMIT ?)`, depth-maxRows)
	if e != nil {
		return 0, e
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		_, e = s.db.ExecContext(ctx, `INSERT INTO kv(key, value) VALUES(?, ?)
			ON CONFLICT(key) DO UPDATE SET value = CAST(kv.value AS INTEGER) + CAST(excluded.value AS INTEGER)`, kvCompacted, strconv.FormatInt(n, 10))
	}
	return int(n), e
}

// Get returns a kv value or "" if absent.
func (s *Store) Get(ctx context.Context, key string) (string, error) {
	var v string
	e := s.db.QueryRowContext(ctx, "SELECT value FROM kv WHERE key=?", key).Scan(&v)
	if errors.Is(e, sql.ErrNoRows) {
		return "", nil
	}
	return v, e
}

// Set stores kv pairs atomically (key, value, key, value, ...).
func (s *Store) Set(ctx context.Context, kv ...string) error {
	if len(kv)%2 != 0 {
		return errors.New("Set needs key/value pairs")
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for i := 0; i < len(kv); i += 2 {
		if _, e = tx.ExecContext(ctx, "INSERT INTO kv(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", kv[i], kv[i+1]); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// CheckRow is one row of check_state for status output.
type CheckRow struct {
	DeviceID      string
	CheckID       string
	State         model.State
	Detail        string
	LastCheckedAt string
	LastChangedAt string
}

// States returns all check states ordered by device and check.
func (s *Store) States(ctx context.Context) ([]CheckRow, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT device_id, check_id, state, detail,
		COALESCE(last_checked_at, ''), COALESCE(last_changed_at, '')
		FROM check_state ORDER BY device_id, check_id`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []CheckRow
	for rows.Next() {
		var r CheckRow
		var raw string
		if e = rows.Scan(&r.DeviceID, &r.CheckID, &raw, &r.Detail, &r.LastCheckedAt, &r.LastChangedAt); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(raw), &r.State); e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// OldestPending returns the "at" time of the oldest buffered event.
func (s *Store) OldestPending(ctx context.Context) (time.Time, bool, error) {
	ev, e := s.Pending(ctx, 1)
	if e != nil || len(ev) == 0 {
		return time.Time{}, false, e
	}
	return ev[0].At, true, nil
}
