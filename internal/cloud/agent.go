package cloud

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
)

type agentIdentity struct {
	ID, Company, Site, CompanyStatus, Version string
	viaPrevious                               bool
}

// authAgent resolves a bearer agent token. Revoked agents are rejected.
// During rotation the previous token stays valid until the new one is used.
func (s *Server) authAgent(ctx context.Context, r *http.Request) (*agentIdentity, error) {
	t := bearer(r)
	if len(t) < 32 {
		return nil, errors.New("unauthorized")
	}
	h := Hash(t)
	a := &agentIdentity{}
	var current sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT a.id,a.company_id,a.site_id,c.status,a.version,a.token_hash
		FROM agents a JOIN companies c ON c.id=a.company_id
		WHERE (a.token_hash=$1 OR a.prev_token_hash=$1) AND a.status='active'`, h).
		Scan(&a.ID, &a.Company, &a.Site, &a.CompanyStatus, &a.Version, &current)
	if err != nil {
		return nil, errors.New("unauthorized")
	}
	a.viaPrevious = current.String != h
	if !a.viaPrevious {
		// First use of a rotated token retires the previous one.
		s.DB.ExecContext(ctx, "UPDATE agents SET prev_token_hash=NULL WHERE id=$1 AND prev_token_hash IS NOT NULL", a.ID)
	}
	return a, nil
}

func (s *Server) agentHandler(h func(http.ResponseWriter, *http.Request, *agentIdentity) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, err := s.authAgent(r.Context(), r)
		if err != nil {
			fail(w, 401, "unauthorized", "Invalid or revoked agent token")
			return
		}
		if !s.limiter.allow("agent:"+a.ID, 240, 120) {
			fail(w, 429, "rate_limited", "Too many requests")
			return
		}
		run(w, func(w http.ResponseWriter) error { return h(w, r, a) })
	}
}

func (s *Server) enroll(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.allow("enroll:"+clientIP(r), 10, 10) {
		fail(w, 429, "rate_limited", "Too many enrollment attempts")
		return
	}
	var req struct {
		Code     string `json:"code"`
		Hostname string `json:"hostname"`
		Version  string `json:"version"`
	}
	if err := decode(w, r, &req); err != nil {
		failErr(w, err)
		return
	}
	code := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(req.Code), "-", ""))
	token := randomToken(32)
	var agentID, company string
	err := s.platformTx(r.Context(), func(tx *sql.Tx) error {
		err := tx.QueryRowContext(r.Context(), `UPDATE enrollment_codes SET used_at=now()
			WHERE code_hash=$1 AND used_at IS NULL AND expires_at>now() RETURNING agent_id,company_id`, Hash(code)).
			Scan(&agentID, &company)
		if err != nil {
			return &apiError{401, "unauthorized", "Invalid, used or expired enrollment code"}
		}
		res, err := tx.ExecContext(r.Context(), `UPDATE agents SET token_hash=$2,status='active',enrolled_at=now(),
			hostname=$3,version=$4 WHERE id=$1 AND status='pending'`, agentID, Hash(token), limit(req.Hostname, 100), limit(req.Version, 40))
		if n, _ := rowsAffected(res, err); n != 1 {
			return &apiError{409, "conflict", "Agent is not awaiting enrollment"}
		}
		return audit(r.Context(), tx, company, &session{Email: "agent:" + agentID, IP: clientIP(r)}, "agent.enrolled", agentID,
			map[string]string{"hostname": limit(req.Hostname, 100), "version": limit(req.Version, 40)})
	})
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, map[string]string{"agent_id": agentID, "token": token})
}

func limit(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

type heartbeatBody struct {
	Version            string `json:"version"`
	UptimeSeconds      int64  `json:"uptime_seconds"`
	QueueDepth         int64  `json:"queue_depth"`
	Devices            int64  `json:"devices"`
	Checks             int64  `json:"checks"`
	MaxCheckLagSeconds int64  `json:"max_check_lag_seconds"`
	HeapBytes          int64  `json:"heap_bytes"`
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request, a *agentIdentity) error {
	var hb heartbeatBody
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		return errInvalid("Invalid heartbeat")
	}
	if len(strings.TrimSpace(string(body))) > 0 {
		if err = json.Unmarshal(body, &hb); err != nil {
			return errInvalid("Invalid heartbeat")
		}
	}
	raw, _ := json.Marshal(hb)
	var rotate bool
	err = s.tenantTx(r.Context(), a.Company, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(r.Context(), `UPDATE agents SET last_seen=now(),heartbeat=$2,
			version=CASE WHEN $3<>'' THEN $3 ELSE version END WHERE id=$1 RETURNING rotate_requested`,
			a.ID, raw, limit(hb.Version, 40)).Scan(&rotate); err != nil {
			return err
		}
		return s.recoverIncident(r.Context(), tx, a.Company, a.ID, "@agent", "heartbeat", time.Now().UTC(), true)
	})
	if err != nil {
		return err
	}
	if a.CompanyStatus == "suspended" {
		return &apiError{403, "suspended", "Company subscription suspended; keep buffering locally"}
	}
	reply(w, map[string]any{"ok": true, "rotate": rotate, "policy_version": s.Policies().Version})
	return nil
}

func (s *Server) rotateToken(w http.ResponseWriter, r *http.Request, a *agentIdentity) error {
	if a.viaPrevious {
		return errConflict("Rotation already in progress; use the newest token")
	}
	token := randomToken(32)
	err := s.tenantTx(r.Context(), a.Company, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), `UPDATE agents SET prev_token_hash=token_hash,token_hash=$2,rotate_requested=false
			WHERE id=$1`, a.ID, Hash(token)); err != nil {
			return err
		}
		return audit(r.Context(), tx, a.Company, &session{Email: "agent:" + a.ID, IP: clientIP(r)}, "agent.token_rotated", a.ID, nil)
	})
	if err != nil {
		return err
	}
	reply(w, map[string]string{"token": token})
	return nil
}

func (s *Server) agentUpdate(w http.ResponseWriter, r *http.Request, a *agentIdentity) error {
	var version, url, sum, sig string
	err := s.DB.QueryRowContext(r.Context(), "SELECT version,url,sha256,signature FROM agent_releases ORDER BY created_at DESC LIMIT 1").
		Scan(&version, &url, &sum, &sig)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !versionNewer(version, a.Version)) {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if err != nil {
		return err
	}
	reply(w, map[string]string{"version": version, "url": url, "sha256": sum, "signature": sig})
	return nil
}

// versionNewer compares dotted numeric versions (a leading "v" is ignored).
func versionNewer(candidate, current string) bool {
	parse := func(v string) []int {
		v = strings.TrimPrefix(strings.SplitN(v, "-", 2)[0], "v")
		var out []int
		for _, p := range strings.Split(v, ".") {
			n, _ := strconv.Atoi(p)
			out = append(out, n)
		}
		return out
	}
	a, b := parse(candidate), parse(current)
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// VerifyRelease checks an ed25519 signature over "version\nsha256".
func VerifyRelease(pub []byte, version, sha, signature string) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("update signing public key not configured")
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil || !ed25519.Verify(pub, []byte(version+"\n"+sha), sig) {
		return errors.New("invalid release signature")
	}
	return nil
}

func validEvent(ev model.Event) bool {
	return ev.Seq >= 1 && ev.DeviceID != "" && !strings.HasPrefix(ev.DeviceID, "@") && len(ev.DeviceID) <= 128 &&
		ev.CheckID != "" && len(ev.CheckID) <= 64 && len(ev.Name) <= 200 && len(ev.Detail) <= 500 &&
		!ev.At.IsZero() && !ev.At.After(time.Now().Add(5*time.Minute)) && validStatus(ev.Status) &&
		(ev.Kind == "camera" || ev.Kind == "nvr")
}

func validStatus(s string) bool {
	return s == model.Pass || s == model.Fail || s == model.Unknown || s == model.Unsupported
}

func (s *Server) events(w http.ResponseWriter, r *http.Request, a *agentIdentity) error {
	if a.CompanyStatus == "suspended" {
		return &apiError{403, "suspended", "Company subscription suspended; keep buffering locally"}
	}
	var events []model.Event
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&events) != nil || len(events) > 100 || len(events) == 0 || dec.Decode(new(any)) != io.EOF {
		return errInvalid("Invalid events")
	}
	for i, ev := range events {
		if !validEvent(ev) || (i > 0 && ev.Seq <= events[i-1].Seq) {
			return errInvalid("Invalid event or sequence order")
		}
	}
	err := s.tenantTx(r.Context(), a.Company, func(tx *sql.Tx) error {
		var acked int64
		// Serializes ingestion and heartbeat incident changes for this agent.
		if err := tx.QueryRowContext(r.Context(), "SELECT acked_seq FROM agents WHERE id=$1 FOR UPDATE", a.ID).Scan(&acked); err != nil {
			return err
		}
		for _, ev := range events {
			if ev.Seq <= acked {
				continue // replay of an acknowledged event
			}
			if err := s.ingest(r.Context(), tx, a, ev); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(r.Context(), "UPDATE agents SET acked_seq=GREATEST(acked_seq,$2) WHERE id=$1", a.ID, events[len(events)-1].Seq)
		return err
	})
	if err != nil {
		return err
	}
	reply(w, map[string]bool{"ok": true})
	return nil
}

func (s *Server) ingest(ctx context.Context, tx *sql.Tx, a *agentIdentity, ev model.Event) error {
	licensed, err := s.registerDevice(ctx, tx, a, ev)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO device_health(agent_id,device_id,name,kind,parent_id,check_id,status,detail,observed_at,seq,company_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT(agent_id,device_id,check_id) DO UPDATE SET name=excluded.name,kind=excluded.kind,parent_id=excluded.parent_id,
		status=excluded.status,detail=excluded.detail,observed_at=excluded.observed_at,seq=excluded.seq
		WHERE device_health.seq<excluded.seq`,
		a.ID, ev.DeviceID, ev.Name, ev.Kind, ev.ParentID, ev.CheckID, ev.Status, ev.Detail, ev.At, ev.Seq, a.Company)
	if n, err := rowsAffected(res, err); err != nil || n == 0 {
		return err
	}
	if !licensed {
		return nil // over subscription limit: state is visible, incidents are not raised
	}
	switch ev.Status {
	case model.Fail:
		return s.openIncident(ctx, tx, a.Company, a.ID, ev.DeviceID, ev.CheckID, ev.Kind, ev.Name, ev.At, false)
	case model.Pass:
		return s.recoverIncident(ctx, tx, a.Company, a.ID, ev.DeviceID, ev.CheckID, ev.At, false)
	}
	return nil // UNKNOWN / NOT_SUPPORTED never open or resolve incidents
}

// registerDevice maintains the device inventory and applies subscription limits.
func (s *Server) registerDevice(ctx context.Context, tx *sql.Tx, a *agentIdentity, ev model.Event) (bool, error) {
	var licensed bool
	err := tx.QueryRowContext(ctx, `UPDATE devices SET name=$3,kind=$4,parent_id=$5,last_event_at=now()
		WHERE agent_id=$1 AND device_id=$2 RETURNING licensed`, a.ID, ev.DeviceID, ev.Name, ev.Kind, ev.ParentID).Scan(&licensed)
	if err == nil {
		return licensed, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	limits, err := companyLimits(ctx, tx, a.Company)
	if err != nil {
		return false, err
	}
	max := limits.Cameras
	if ev.Kind == "nvr" {
		max = limits.NVRs
	}
	var used int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM devices WHERE company_id=$1 AND kind=$2 AND licensed",
		a.Company, ev.Kind).Scan(&used); err != nil {
		return false, err
	}
	licensed = used < max
	if _, err = tx.ExecContext(ctx, `INSERT INTO devices(company_id,agent_id,device_id,name,kind,parent_id,licensed)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, a.Company, a.ID, ev.DeviceID, ev.Name, ev.Kind, ev.ParentID, licensed); err != nil {
		return false, err
	}
	if !licensed {
		month := time.Now().UTC().Format("2006-01")
		msg := fmt.Sprintf("Your subscription allows %d %s devices. Device %q at site %s is being reported but is NOT covered by alerts. Upgrade your package or remove devices.",
			max, ev.Kind, ev.Name, a.Site)
		if err = s.accountNotice(ctx, tx, a.Company, "limit:"+ev.Kind+":"+month, msg); err != nil {
			return false, err
		}
	}
	return licensed, nil
}

func (s *Server) recordEvent(ctx context.Context, tx *sql.Tx, company string, incident int64, actor, kind, from, to, note string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO incident_events(company_id,incident_id,actor,kind,from_state,to_state,note)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, company, incident, actor, kind, from, to, note)
	return err
}

// openIncident records a FAIL as a suspected incident; the lifecycle worker
// confirms it after the policy delay unless it is suppressed or clears first.
// A relapse while recovering returns the incident to its active state.
func (s *Server) openIncident(ctx context.Context, tx *sql.Tx, company, agent, device, check, kind, name string, at time.Time, confirmed bool) error {
	var id int64
	var state string
	var ack sql.NullTime
	var assignee sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT id,state,acknowledged_at,assignee_id FROM incidents
		WHERE agent_id=$1 AND device_id=$2 AND check_id=$3 AND resolved_at IS NULL FOR UPDATE`, agent, device, check).
		Scan(&id, &state, &ack, &assignee)
	if err == nil {
		if state != "recovering" {
			return nil
		}
		next := "confirmed"
		if assignee.Valid {
			next = "assigned"
		} else if ack.Valid {
			next = "acknowledged"
		}
		if _, err = tx.ExecContext(ctx, "UPDATE incidents SET state=$2,recovering_at=NULL WHERE id=$1", id, next); err != nil {
			return err
		}
		return s.recordEvent(ctx, tx, company, id, "system", "relapse", state, next, "Fault returned during recovery")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	severity := s.Policies().SeverityFor(kind, check)
	state = "suspected"
	if confirmed {
		state = "confirmed"
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO incidents(company_id,agent_id,device_id,check_id,name,kind,severity,state,started_at,confirmed_at,escalation_level)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,CASE WHEN $8='confirmed' THEN now() END,CASE WHEN $8='confirmed' THEN 1 ELSE 0 END)
		RETURNING id`, company, agent, device, check, name, kind, severity, state, at).Scan(&id)
	if err != nil {
		return err
	}
	if err = s.recordEvent(ctx, tx, company, id, "system", "opened", "", state, ""); err != nil {
		return err
	}
	if confirmed {
		return s.enqueueIncident(ctx, tx, company, id, "opened", 1)
	}
	return nil
}

// recoverIncident handles a PASS. Suspected incidents clear silently; active
// incidents move to recovering and are resolved by the worker after the hold
// period. immediate resolves at once (used for heartbeat recovery).
func (s *Server) recoverIncident(ctx context.Context, tx *sql.Tx, company, agent, device, check string, at time.Time, immediate bool) error {
	var id int64
	var state string
	err := tx.QueryRowContext(ctx, `SELECT id,state FROM incidents WHERE agent_id=$1 AND device_id=$2 AND check_id=$3
		AND resolved_at IS NULL FOR UPDATE`, agent, device, check).Scan(&id, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state == "recovering" {
		return nil
	}
	if state == "suspected" || immediate || s.Policies().RecoveryHoldSeconds == 0 {
		return s.resolveIncident(ctx, tx, company, id, state, at, "system", "Recovered")
	}
	if _, err = tx.ExecContext(ctx, "UPDATE incidents SET state='recovering',recovering_at=$2 WHERE id=$1", id, at); err != nil {
		return err
	}
	return s.recordEvent(ctx, tx, company, id, "system", "recovering", state, "recovering", "")
}

func (s *Server) resolveIncident(ctx context.Context, tx *sql.Tx, company string, id int64, from string, at time.Time, actor, note string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE incidents SET state='resolved',resolved_at=GREATEST(started_at,$2),
		resolution_note=CASE WHEN $3<>'' THEN $3 ELSE resolution_note END WHERE id=$1`, id, at, note); err != nil {
		return err
	}
	if err := s.recordEvent(ctx, tx, company, id, actor, "resolved", from, "resolved", note); err != nil {
		return err
	}
	// Pending alerts for an incident that is over are cancelled, not sent late.
	if _, err := tx.ExecContext(ctx, `UPDATE notifications SET status='cancelled' WHERE incident_id=$1 AND status='pending'
		AND event IN ('opened','escalation')`, id); err != nil {
		return err
	}
	if from == "suspected" {
		return nil
	}
	return s.enqueueRecovered(ctx, tx, company, id)
}
