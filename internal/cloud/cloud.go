package cloud

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Venusystem/venus-guard/internal/model"
	_ "github.com/jackc/pgx/v5/stdlib"
	"io"
	"net/http"
	"strings"
	"time"
)

//go:embed 001.sql
var migration string

type Server struct{ DB *sql.DB }

func Hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func Open(ctx context.Context, dsn string) (*Server, error) {
	db, e := sql.Open("pgx", dsn)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(12)
	// Execute each DDL statement separately for pgx extended protocol.
	for _, q := range strings.Split(migration, ";") {
		if strings.TrimSpace(q) != "" {
			if _, e = db.ExecContext(ctx, q); e != nil {
				db.Close()
				return nil, e
			}
		}
	}
	return &Server{db}, nil
}
func (s *Server) Bootstrap(ctx context.Context, company, site, agent, viewer, token, email, phone string) error {
	if len(viewer) < 32 || len(token) < 32 || viewer == token || company == "" || site == "" || agent == "" {
		return errors.New("bootstrap requires IDs and distinct tokens >=32 chars")
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	qs := []struct {
		q string
		a []any
	}{
		{"INSERT INTO companies VALUES($1,$1,$2) ON CONFLICT(id) DO NOTHING", []any{company, Hash(viewer)}},
		{"INSERT INTO sites VALUES($1,$2,$2) ON CONFLICT DO NOTHING", []any{company, site}},
		{"INSERT INTO agents(id,company_id,site_id,token_hash) VALUES($1,$2,$3,$4) ON CONFLICT(id) DO NOTHING", []any{agent, company, site, Hash(token)}},
	}
	for _, x := range qs {
		if _, e = tx.ExecContext(ctx, x.q, x.a...); e != nil {
			return e
		}
	}
	var companyOK, agentOK bool
	if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM companies WHERE id=$1 AND viewer_hash=$2), EXISTS(SELECT 1 FROM agents WHERE id=$3 AND company_id=$1 AND site_id=$4 AND token_hash=$5)", company, Hash(viewer), agent, site, Hash(token)).Scan(&companyOK, &agentOK); e != nil {
		return e
	}
	if !companyOK || !agentOK {
		return errors.New("bootstrap existing identity mismatch")
	}
	for ch, addr := range map[string]string{"email": email, "sms": phone} {
		if addr != "" {
			if _, e = tx.ExecContext(ctx, "INSERT INTO recipients VALUES($1,$2,$3) ON CONFLICT DO NOTHING", company, ch, addr); e != nil {
				return e
			}
		}
	}
	return tx.Commit()
}
func bearer(r *http.Request) string {
	v := r.Header.Get("Authorization")
	if !strings.HasPrefix(v, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(v, "Bearer ")
}
func (s *Server) agent(r *http.Request) (string, error) {
	var id string
	t := bearer(r)
	if len(t) < 32 {
		return "", errors.New("unauthorized")
	}
	e := s.DB.QueryRowContext(r.Context(), "SELECT id FROM agents WHERE token_hash=$1", Hash(t)).Scan(&id)
	return id, e
}
func (s *Server) company(r *http.Request) (string, error) {
	var id string
	t := bearer(r)
	if len(t) < 32 {
		return "", errors.New("unauthorized")
	}
	e := s.DB.QueryRowContext(r.Context(), "SELECT id FROM companies WHERE viewer_hash=$1", Hash(t)).Scan(&id)
	return id, e
}
func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.DB.PingContext(r.Context()) != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		reply(w, map[string]bool{"ok": true})
	})
	m.HandleFunc("POST /v1/agent/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		id, e := s.agent(r)
		if e != nil {
			http.Error(w, "unauthorized", 401)
			return
		}
		tx, e := s.DB.BeginTx(r.Context(), nil)
		if e != nil {
			http.Error(w, "database error", 500)
			return
		}
		defer tx.Rollback()
		if _, e = tx.ExecContext(r.Context(), "UPDATE agents SET last_seen=now() WHERE id=$1", id); e == nil {
			e = resolve(r.Context(), tx, id, "@agent", "heartbeat", time.Now().UTC())
		}
		if e == nil {
			e = tx.Commit()
		}
		if e != nil {
			http.Error(w, "database error", 500)
			return
		}
		reply(w, map[string]bool{"ok": true})
	})
	m.HandleFunc("POST /v1/agent/events", s.events)
	m.HandleFunc("GET /v1/dashboard", s.dashboard)
	return m
}
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	id, e := s.agent(r)
	if e != nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	var events []model.Event
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&events) != nil || len(events) > 100 || len(events) == 0 || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid events", 400)
		return
	}
	for _, ev := range events {
		if ev.Seq < 1 || ev.DeviceID == "" || strings.HasPrefix(ev.DeviceID, "@") || ev.CheckID == "" || ev.At.IsZero() || ev.At.After(time.Now().Add(5*time.Minute)) || !validStatus(ev.Status) || (ev.Kind != "camera" && ev.Kind != "nvr") {
			http.Error(w, "invalid event", 400)
			return
		}
	}
	tx, e := s.DB.BeginTx(r.Context(), nil)
	if e != nil {
		http.Error(w, "database error", 500)
		return
	}
	defer tx.Rollback()
	// Serialize ingestion and heartbeat incident changes for this agent.
	if _, e = tx.ExecContext(r.Context(), "SELECT id FROM agents WHERE id=$1 FOR UPDATE", id); e == nil {
		for _, ev := range events {
			if e = ingest(r.Context(), tx, id, ev); e != nil {
				break
			}
		}
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		http.Error(w, "database error", 500)
		return
	}
	reply(w, map[string]bool{"ok": true})
}
func validStatus(s string) bool {
	return s == model.Pass || s == model.Fail || s == model.Unknown || s == model.Unsupported
}
func ingest(ctx context.Context, tx *sql.Tx, id string, ev model.Event) error {
	r, e := tx.ExecContext(ctx, "INSERT INTO inbox VALUES($1,$2) ON CONFLICT DO NOTHING", id, ev.Seq)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil || n == 0 {
		return e
	}
	r, e = tx.ExecContext(ctx, `INSERT INTO device_health VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(agent_id,device_id,check_id) DO UPDATE SET name=excluded.name,kind=excluded.kind,parent_id=excluded.parent_id,status=excluded.status,detail=excluded.detail,observed_at=excluded.observed_at,seq=excluded.seq WHERE device_health.seq<excluded.seq`, id, ev.DeviceID, ev.Name, ev.Kind, ev.ParentID, ev.CheckID, ev.Status, ev.Detail, ev.At, ev.Seq)
	if e != nil {
		return e
	}
	n, e = r.RowsAffected()
	if e != nil || n == 0 {
		return e
	}
	if ev.Status == model.Fail {
		return openIncident(ctx, tx, id, ev.DeviceID, ev.CheckID, ev.Name, ev.At)
	}
	if ev.Status == model.Pass {
		return resolve(ctx, tx, id, ev.DeviceID, ev.CheckID, ev.At)
	}
	return nil
}
func openIncident(ctx context.Context, tx *sql.Tx, agent, device, check, name string, at time.Time) error {
	var id int64
	e := tx.QueryRowContext(ctx, "INSERT INTO incidents(agent_id,device_id,check_id,name,started_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING RETURNING id", agent, device, check, name, at).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO notifications(incident_id,event,channel,address,available_at)
 SELECT $1,'opened',r.channel,r.address,now()+interval '60 seconds' FROM recipients r JOIN agents a ON a.company_id=r.company_id WHERE a.id=$2`, id, agent)
	return e
}
func resolve(ctx context.Context, tx *sql.Tx, agent, device, check string, at time.Time) error {
	var id int64
	e := tx.QueryRowContext(ctx, "UPDATE incidents SET resolved_at=GREATEST(started_at,$4) WHERE agent_id=$1 AND device_id=$2 AND check_id=$3 AND resolved_at IS NULL RETURNING id", agent, device, check, at).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO notifications(incident_id,event,channel,address)
 SELECT incident_id,'recovered',channel,address FROM notifications WHERE incident_id=$1 AND event='opened' AND status='sent' ON CONFLICT DO NOTHING`, id)
	return e
}
