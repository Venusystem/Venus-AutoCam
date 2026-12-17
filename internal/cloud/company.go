package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/meta"
)

// listJSON runs a query whose rows are aggregated to a JSON array in PostgreSQL.
func listJSON(ctx context.Context, tx *sql.Tx, query string, args ...any) (json.RawMessage, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT COALESCE(jsonb_agg(to_jsonb(x)),'[]'::jsonb) FROM ("+query+") x", args...).Scan(&raw)
	return raw, err
}

func (s *Server) replyList(w http.ResponseWriter, r *http.Request, company, query string, args ...any) error {
	var raw json.RawMessage
	err := s.tenantTx(r.Context(), company, func(tx *sql.Tx) error {
		var err error
		raw, err = listJSON(r.Context(), tx, query, args...)
		return err
	})
	if err != nil {
		return err
	}
	reply(w, map[string]any{"items": raw})
	return nil
}

func pathInt(r *http.Request, name string) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || n < 1 {
		return 0, errNotFound
	}
	return n, nil
}

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

// ---- Sites and agents ------------------------------------------------------

const siteQuery = `SELECT st.id,st.name,st.timezone,st.address,
	COALESCE(bool_or(a.last_seen > now()-interval '3 minutes'),false) AS reachable, max(a.last_seen) AS last_seen,
	count(a.id) FILTER (WHERE a.status='active') AS agents
	FROM sites st LEFT JOIN agents a ON a.company_id=st.company_id AND a.site_id=st.id AND a.status='active'
	WHERE st.company_id=$1 GROUP BY st.id,st.name,st.timezone,st.address ORDER BY st.name`

func (s *Server) listSites(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, siteQuery, ses.Company)
}

type siteBody struct {
	ID       string  `json:"id"`
	Name     *string `json:"name"`
	Timezone *string `json:"timezone"`
	Address  *string `json:"address"`
}

func (b *siteBody) validate() error {
	if b.Name != nil && (strings.TrimSpace(*b.Name) == "" || len(*b.Name) > 120) {
		return errInvalid("Site name is required (max 120)")
	}
	if b.Timezone != nil {
		if _, err := time.LoadLocation(*b.Timezone); err != nil || *b.Timezone == "" {
			return errInvalid("Unknown timezone")
		}
	}
	if b.Address != nil && len(*b.Address) > 300 {
		return errInvalid("Address too long")
	}
	return nil
}

func (s *Server) createSite(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b siteBody
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if !meta.ValidID(b.ID) || b.Name == nil {
		return errInvalid("Site id (lowercase letters, digits, - . _) and name are required")
	}
	if err := b.validate(); err != nil {
		return err
	}
	tz, addr := "UTC", ""
	if b.Timezone != nil {
		tz = *b.Timezone
	}
	if b.Address != nil {
		addr = *b.Address
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		lim, err := companyLimits(r.Context(), tx, ses.Company)
		if err != nil {
			return err
		}
		var n int
		if err = tx.QueryRowContext(r.Context(), "SELECT count(*) FROM sites WHERE company_id=$1", ses.Company).Scan(&n); err != nil {
			return err
		}
		if n >= lim.Sites {
			return errLimit(fmt.Sprintf("Your package allows %d sites", lim.Sites))
		}
		res, err := tx.ExecContext(r.Context(), `INSERT INTO sites(company_id,id,name,timezone,address) VALUES($1,$2,$3,$4,$5)
			ON CONFLICT DO NOTHING`, ses.Company, b.ID, strings.TrimSpace(*b.Name), tz, addr)
		if n, _ := rowsAffected(res, err); n == 0 {
			if err != nil {
				return err
			}
			return errConflict("Site id already exists")
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "site.created", b.ID, b); err != nil {
			return err
		}
		reply(w, map[string]string{"id": b.ID})
		return nil
	})
}

func (s *Server) updateSite(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b siteBody
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if err := b.validate(); err != nil {
		return err
	}
	id := r.PathValue("id")
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), `UPDATE sites SET name=COALESCE($3,name),timezone=COALESCE($4,timezone),
			address=COALESCE($5,address) WHERE company_id=$1 AND id=$2`, ses.Company, id, b.Name, b.Timezone, b.Address)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "site.updated", id, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, `SELECT id,site_id,name,status,version,last_seen,
		COALESCE(last_seen > now()-interval '3 minutes',false) AS reachable,
		COALESCE((heartbeat->>'queue_depth')::bigint,0) AS queue_depth
		FROM agents WHERE company_id=$1 ORDER BY site_id,id`, ses.Company)
}

// enrollmentCode is human-typeable: 16 chars from an unambiguous alphabet.
func enrollmentCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := []byte(randomToken(24))
	out := make([]byte, 0, 19)
	for i := 0; i < 16; i++ {
		if i > 0 && i%4 == 0 {
			out = append(out, '-')
		}
		out = append(out, alphabet[int(raw[i])%len(alphabet)])
	}
	return string(out)
}

func (s *Server) createEnrollment(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		SiteID string `json:"site_id"`
		Name   string `json:"name"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if b.Name == "" || len(b.Name) > 100 {
		return errInvalid("Agent name is required")
	}
	code := enrollmentCode()
	agentID := "agt-" + strings.ToLower(randomToken(9))
	expires := time.Now().UTC().Add(24 * time.Hour)
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM sites WHERE company_id=$1 AND id=$2)", ses.Company, b.SiteID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errInvalid("Unknown site")
		}
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO agents(id,company_id,site_id,name,status) VALUES($1,$2,$3,$4,'pending')`,
			agentID, ses.Company, b.SiteID, b.Name); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO enrollment_codes(code_hash,company_id,site_id,agent_id,created_by,expires_at)
			VALUES($1,$2,$3,$4,$5,$6)`, Hash(strings.ReplaceAll(code, "-", "")), ses.Company, b.SiteID, agentID, nullUUID(ses.UserID), expires); err != nil {
			return err
		}
		if err := audit(r.Context(), tx, ses.Company, ses, "agent.enrollment_created", agentID, map[string]string{"site": b.SiteID}); err != nil {
			return err
		}
		reply(w, map[string]any{"agent_id": agentID, "code": code, "expires_at": expires})
		return nil
	})
}

func nullUUID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func (s *Server) revokeAgent(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		Reason string `json:"reason"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if strings.TrimSpace(b.Reason) == "" {
		return errInvalid("A reason is required")
	}
	id := r.PathValue("id")
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), `UPDATE agents SET status='revoked',revoked_at=now(),revoke_reason=$3,
			token_hash=NULL,prev_token_hash=NULL WHERE company_id=$1 AND id=$2 AND status<>'revoked'`, ses.Company, id, limit(b.Reason, 300))
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		// A revoked agent must not leave a site-unreachable incident open forever.
		if _, err = tx.ExecContext(r.Context(), `UPDATE enrollment_codes SET used_at=COALESCE(used_at,now()) WHERE agent_id=$1`, id); err != nil {
			return err
		}
		var inc int64
		var state string
		if tx.QueryRowContext(r.Context(), "SELECT id,state FROM incidents WHERE agent_id=$1 AND device_id='@agent' AND resolved_at IS NULL", id).Scan(&inc, &state) == nil {
			if err = s.resolveIncident(r.Context(), tx, ses.Company, inc, state, time.Now(), ses.Actor(), "Agent revoked"); err != nil {
				return err
			}
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "agent.revoked", id, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

// ---- Devices ---------------------------------------------------------------

// deviceQuery derives per-device health from latest check states.
// healthy: no FAIL or UNKNOWN, and at least one check other than connectivity
// PASSed (reachability alone never proves recording); NOT_SUPPORTED checks are
// listed per check but do not by themselves prevent healthy. offline:
// connectivity FAIL; degraded: another check FAIL; parent_unavailable: parent
// NVR connectivity FAIL; unverified: UNKNOWN checks, only connectivity
// verified, or stale site; unlicensed: over package limit.
const deviceQuery = `SELECT d.agent_id, a.site_id, d.device_id, d.name, d.kind, d.parent_id, d.licensed,
	CASE
	  WHEN NOT d.licensed THEN 'unlicensed'
	  WHEN a.last_seen IS NULL OR a.last_seen <= now()-interval '3 minutes' THEN 'unverified'
	  WHEN EXISTS(SELECT 1 FROM device_health p WHERE p.agent_id=d.agent_id AND p.device_id=d.parent_id AND p.check_id='connectivity' AND p.status='FAIL')
	       AND d.parent_id<>'' THEN 'parent_unavailable'
	  WHEN bool_or(h.check_id='connectivity' AND h.status='FAIL') THEN 'offline'
	  WHEN bool_or(h.status='FAIL') THEN 'degraded'
	  WHEN bool_and(h.status IN ('PASS','NOT_SUPPORTED')) AND bool_or(h.status='PASS' AND h.check_id<>'connectivity') THEN 'healthy'
	  ELSE 'unverified' END AS health,
	COALESCE(jsonb_agg(jsonb_build_object('check_id',h.check_id,
	  'status',CASE WHEN a.last_seen IS NULL OR a.last_seen <= now()-interval '3 minutes' THEN 'UNKNOWN' ELSE h.status END,
	  'detail',h.detail,'at',h.observed_at) ORDER BY h.check_id) FILTER (WHERE h.check_id IS NOT NULL),'[]') AS checks
	FROM devices d JOIN agents a ON a.id=d.agent_id
	LEFT JOIN device_health h ON h.agent_id=d.agent_id AND h.device_id=d.device_id
	WHERE d.company_id=$1 AND a.status<>'revoked'
	GROUP BY d.agent_id,a.site_id,d.device_id,d.name,d.kind,d.parent_id,d.licensed,a.last_seen
	ORDER BY a.site_id,d.kind DESC,d.name`

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, deviceQuery, ses.Company)
}

// ---- Incidents -------------------------------------------------------------

const incidentColumns = `i.id,a.site_id,i.agent_id,i.device_id,i.check_id,i.name,i.state,i.severity,i.assignee_id,
	u.name AS assignee_name,i.started_at,i.confirmed_at,i.resolved_at,i.suppressed,i.resolution_note,
	EXTRACT(EPOCH FROM COALESCE(i.resolved_at,now())-i.started_at)::bigint AS downtime_seconds`

const incidentFrom = ` FROM incidents i JOIN agents a ON a.id=i.agent_id LEFT JOIN users u ON u.id=i.assignee_id `

func (s *Server) listIncidents(w http.ResponseWriter, r *http.Request, ses *session) error {
	q := "SELECT " + incidentColumns + incidentFrom + "WHERE i.company_id=$1"
	args := []any{ses.Company}
	if r.URL.Query().Get("state") == "open" {
		q += " AND i.resolved_at IS NULL"
	}
	if site := r.URL.Query().Get("site"); site != "" {
		args = append(args, site)
		q += fmt.Sprintf(" AND a.site_id=$%d", len(args))
	}
	return s.replyList(w, r, ses.Company, q+" ORDER BY i.id DESC LIMIT 500", args...)
}

func (s *Server) getIncident(w http.ResponseWriter, r *http.Request, ses *session) error {
	id, err := pathInt(r, "id")
	if err != nil {
		return err
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		var raw []byte
		err := tx.QueryRowContext(r.Context(), `SELECT to_jsonb(x) || jsonb_build_object('events',
			(SELECT COALESCE(jsonb_agg(jsonb_build_object('at',e.at,'actor',e.actor,'kind',e.kind,'from_state',e.from_state,
			'to_state',e.to_state,'note',e.note) ORDER BY e.id),'[]') FROM incident_events e WHERE e.incident_id=x.id))
			FROM (SELECT `+incidentColumns+incidentFrom+`WHERE i.company_id=$1 AND i.id=$2) x`, ses.Company, id).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		replyRaw(w, raw)
		return nil
	})
}

func (s *Server) incidentAction(w http.ResponseWriter, r *http.Request, ses *session) error {
	id, err := pathInt(r, "id")
	if err != nil {
		return err
	}
	var b struct {
		Action     string `json:"action"`
		AssigneeID string `json:"assignee_id"`
		Note       string `json:"note"`
	}
	if err = decode(w, r, &b); err != nil {
		return err
	}
	b.Note = limit(b.Note, 2000)
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		var state string
		err := tx.QueryRowContext(r.Context(), "SELECT state FROM incidents WHERE company_id=$1 AND id=$2 FOR UPDATE", ses.Company, id).Scan(&state)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if state == "resolved" && b.Action != "note" {
			return errConflict("Incident is already resolved")
		}
		next := state
		switch b.Action {
		case "acknowledge":
			if state == "suspected" || state == "confirmed" {
				next = "acknowledged"
			}
			_, err = tx.ExecContext(r.Context(), "UPDATE incidents SET acknowledged_at=COALESCE(acknowledged_at,now()),state=$2 WHERE id=$1", id, next)
		case "assign":
			var ok bool
			if err = tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM memberships WHERE company_id=$1 AND user_id::text=$2 AND status='active')",
				ses.Company, b.AssigneeID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return errInvalid("Assignee must be an active member of this company")
			}
			if state != "recovering" && state != "maintenance" {
				next = "assigned"
			}
			_, err = tx.ExecContext(r.Context(), `UPDATE incidents SET assignee_id=$2,state=$3,acknowledged_at=COALESCE(acknowledged_at,now())
				WHERE id=$1`, id, b.AssigneeID, next)
		case "maintenance":
			next = "maintenance"
			_, err = tx.ExecContext(r.Context(), "UPDATE incidents SET state='maintenance',acknowledged_at=COALESCE(acknowledged_at,now()) WHERE id=$1", id)
		case "resolve":
			if strings.TrimSpace(b.Note) == "" {
				return errInvalid("A resolution note is required")
			}
			if err = s.resolveIncident(r.Context(), tx, ses.Company, id, state, time.Now().UTC(), ses.Actor(), b.Note); err != nil {
				return err
			}
			return s.finishAction(w, r, tx, ses, id, b.Action, b)
		case "note":
			if strings.TrimSpace(b.Note) == "" {
				return errInvalid("Note is empty")
			}
		default:
			return errInvalid("Unknown action")
		}
		if err != nil {
			return err
		}
		if err = s.recordEvent(r.Context(), tx, ses.Company, id, ses.Actor(), b.Action, state, next, b.Note); err != nil {
			return err
		}
		return s.finishAction(w, r, tx, ses, id, b.Action, b)
	})
}

func (s *Server) finishAction(w http.ResponseWriter, r *http.Request, tx *sql.Tx, ses *session, id int64, action string, detail any) error {
	if err := audit(r.Context(), tx, ses.Company, ses, "incident."+action, fmt.Sprint(id), detail); err != nil {
		return err
	}
	reply(w, map[string]bool{"ok": true})
	return nil
}

// ---- Maintenance -----------------------------------------------------------

func (s *Server) listMaintenance(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, `SELECT id,site_id,device_id,starts_at,ends_at,reason,created_by FROM maintenance_windows
		WHERE company_id=$1 AND ends_at > now()-interval '30 days' ORDER BY starts_at DESC`, ses.Company)
}

func (s *Server) createMaintenance(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		SiteID   *string   `json:"site_id"`
		DeviceID *string   `json:"device_id"`
		StartsAt time.Time `json:"starts_at"`
		EndsAt   time.Time `json:"ends_at"`
		Reason   string    `json:"reason"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if !b.EndsAt.After(b.StartsAt) || b.EndsAt.Sub(b.StartsAt) > 31*24*time.Hour || strings.TrimSpace(b.Reason) == "" {
		return errInvalid("Provide a reason and an end after the start (max 31 days)")
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		if b.SiteID != nil {
			var ok bool
			tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM sites WHERE company_id=$1 AND id=$2)", ses.Company, *b.SiteID).Scan(&ok)
			if !ok {
				return errInvalid("Unknown site")
			}
		}
		var id int64
		if err := tx.QueryRowContext(r.Context(), `INSERT INTO maintenance_windows(company_id,site_id,device_id,starts_at,ends_at,reason,created_by)
			VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, ses.Company, b.SiteID, b.DeviceID, b.StartsAt, b.EndsAt, limit(b.Reason, 300), ses.Actor()).Scan(&id); err != nil {
			return err
		}
		if err := audit(r.Context(), tx, ses.Company, ses, "maintenance.created", fmt.Sprint(id), b); err != nil {
			return err
		}
		reply(w, map[string]int64{"id": id})
		return nil
	})
}

func (s *Server) deleteMaintenance(w http.ResponseWriter, r *http.Request, ses *session) error {
	id, err := pathInt(r, "id")
	if err != nil {
		return err
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), "DELETE FROM maintenance_windows WHERE company_id=$1 AND id=$2", ses.Company, id)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "maintenance.deleted", fmt.Sprint(id), nil); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

// ---- Notifications ---------------------------------------------------------

func (s *Server) listRecipients(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, `SELECT id,channel,address,name,level,min_severity FROM recipients
		WHERE company_id=$1 ORDER BY level,channel,address`, ses.Company)
}

var phonePattern = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)

func (s *Server) createRecipient(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		Channel     string `json:"channel"`
		Address     string `json:"address"`
		Name        string `json:"name"`
		Level       int    `json:"level"`
		MinSeverity string `json:"min_severity"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if b.Level == 0 {
		b.Level = 1
	}
	if b.MinSeverity == "" {
		b.MinSeverity = "minor"
	}
	b.Address = strings.TrimSpace(b.Address)
	switch b.Channel {
	case "email":
		if a, err := mail.ParseAddress(b.Address); err != nil || a.Address != b.Address {
			return errInvalid("Invalid email address")
		}
	case "sms":
		if !phonePattern.MatchString(b.Address) {
			return errInvalid("Phone numbers must be in E.164 format, e.g. +255712345678")
		}
	case "in_app":
	default:
		return errInvalid("Channel must be email, sms or in_app")
	}
	if b.Level < 1 || b.Level > 5 || severityRank(b.MinSeverity) == 0 {
		return errInvalid("Level must be 1-5 and min_severity one of critical, major, minor, info")
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		if b.Channel == "in_app" {
			var ok bool
			tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM memberships WHERE company_id=$1 AND user_id::text=$2)", ses.Company, b.Address).Scan(&ok)
			if !ok {
				return errInvalid("In-app recipients must be a user ID of this company")
			}
		}
		var id int64
		err := tx.QueryRowContext(r.Context(), `INSERT INTO recipients(company_id,channel,address,name,level,min_severity)
			VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id`, ses.Company, b.Channel, b.Address, limit(b.Name, 100), b.Level, b.MinSeverity).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return errConflict("Recipient already exists")
		}
		if err != nil {
			return err
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "recipient.created", fmt.Sprint(id), map[string]any{"channel": b.Channel, "level": b.Level}); err != nil {
			return err
		}
		reply(w, map[string]int64{"id": id})
		return nil
	})
}

func (s *Server) deleteRecipient(w http.ResponseWriter, r *http.Request, ses *session) error {
	id, err := pathInt(r, "id")
	if err != nil {
		return err
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), "DELETE FROM recipients WHERE company_id=$1 AND id=$2", ses.Company, id)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "recipient.deleted", fmt.Sprint(id), nil); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

const notificationQuery = `SELECT id,incident_id,event,channel,address,status,attempts,created_at,sent_at,delivered_at,cost_micros
	FROM notifications WHERE company_id=$1 ORDER BY id DESC`

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, notificationQuery+" LIMIT 500", ses.Company)
}

func (s *Server) listInbox(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, `SELECT id,incident_id,title,body,created_at,read_at FROM inbox_items
		WHERE company_id=$1 AND user_id::text=$2 ORDER BY id DESC LIMIT 100`, ses.Company, ses.UserID)
}

func (s *Server) readInbox(w http.ResponseWriter, r *http.Request, ses *session) error {
	id, err := pathInt(r, "id")
	if err != nil {
		return err
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), "UPDATE inbox_items SET read_at=COALESCE(read_at,now()) WHERE company_id=$1 AND id=$2 AND user_id::text=$3",
			ses.Company, id, ses.UserID)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

// smsReceipt records provider delivery receipts (shared-secret webhook).
func (s *Server) smsReceipt(w http.ResponseWriter, r *http.Request) {
	secret := r.Header.Get("X-Venus-Webhook-Secret")
	if s.Config.SMSWebhookSecret == "" || len(secret) != len(s.Config.SMSWebhookSecret) || Hash(secret) != Hash(s.Config.SMSWebhookSecret) {
		fail(w, 401, "unauthorized", "Invalid webhook secret")
		return
	}
	var b struct {
		MessageID  string `json:"message_id"`
		Status     string `json:"status"`
		CostMicros int64  `json:"cost_micros"`
	}
	if err := decode(w, r, &b); err != nil || b.MessageID == "" {
		fail(w, 400, "invalid", "message_id and status required")
		return
	}
	status := map[string]string{"delivered": "delivered", "failed": "undelivered", "undelivered": "undelivered", "expired": "undelivered"}[strings.ToLower(b.Status)]
	if status == "" {
		reply(w, map[string]bool{"ok": true}) // intermediate states are ignored
		return
	}
	_, err := s.DB.ExecContext(r.Context(), `UPDATE notifications SET status=$2,
		delivered_at=CASE WHEN $2='delivered' THEN now() ELSE delivered_at END,
		cost_micros=CASE WHEN $3>0 THEN $3 ELSE cost_micros END
		WHERE provider_message_id=$1 AND channel='sms' AND status IN ('sent','delivered','undelivered')`, b.MessageID, status, b.CostMicros)
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

// ---- Users and roles -------------------------------------------------------

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, `SELECT u.id,u.email,u.name,m.role_id,r.name AS role_name,m.status,u.last_login
		FROM memberships m JOIN users u ON u.id=m.user_id JOIN roles r ON r.id=m.role_id
		WHERE m.company_id=$1 ORDER BY u.name`, ses.Company)
}

func roleUsable(ctx context.Context, tx *sql.Tx, company, role string) bool {
	var ok bool
	tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM roles WHERE id=$2 AND (company_id IS NULL OR company_id=$1))", company, role).Scan(&ok)
	return ok
}

// inviteUser runs in platform scope because user identities are global
// (one person may belong to several companies); every statement is
// company-filtered and audited.
func (s *Server) inviteUser(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		Email  string `json:"email"`
		Name   string `json:"name"`
		RoleID string `json:"role_id"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	b.Email = strings.ToLower(strings.TrimSpace(b.Email))
	if a, err := mail.ParseAddress(b.Email); err != nil || a.Address != b.Email || strings.TrimSpace(b.Name) == "" {
		return errInvalid("Valid email and name are required")
	}
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		if !roleUsable(r.Context(), tx, ses.Company, b.RoleID) {
			return errInvalid("Unknown role")
		}
		lim, err := companyLimits(r.Context(), tx, ses.Company)
		if err != nil {
			return err
		}
		var n int
		tx.QueryRowContext(r.Context(), "SELECT count(*) FROM memberships WHERE company_id=$1 AND status='active'", ses.Company).Scan(&n)
		if n >= lim.Users {
			return errLimit(fmt.Sprintf("Your package allows %d users", lim.Users))
		}
		var userID string
		password := ""
		err = tx.QueryRowContext(r.Context(), "SELECT id FROM users WHERE email=$1", b.Email).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			password = randomToken(12)
			err = tx.QueryRowContext(r.Context(), `INSERT INTO users(email,name,password_hash,must_change_password) VALUES($1,$2,$3,true) RETURNING id`,
				b.Email, limit(b.Name, 100), HashPassword(password)).Scan(&userID)
		}
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(r.Context(), `INSERT INTO memberships(company_id,user_id,role_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`,
			ses.Company, userID, b.RoleID)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errConflict("User is already a member")
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "user.invited", b.Email, map[string]string{"role": b.RoleID}); err != nil {
			return err
		}
		out := map[string]string{"user_id": userID}
		if password != "" {
			out["temporary_password"] = password
		}
		reply(w, out)
		return nil
	})
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		RoleID *string `json:"role_id"`
		Status *string `json:"status"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	id := r.PathValue("id")
	if id == ses.UserID {
		return errForbidden("You cannot change your own role or status")
	}
	if b.Status != nil && *b.Status != "active" && *b.Status != "disabled" {
		return errInvalid("Status must be active or disabled")
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		if b.RoleID != nil && !roleUsable(r.Context(), tx, ses.Company, *b.RoleID) {
			return errInvalid("Unknown role")
		}
		res, err := tx.ExecContext(r.Context(), `UPDATE memberships SET role_id=COALESCE($3,role_id),status=COALESCE($4,status)
			WHERE company_id=$1 AND user_id::text=$2`, ses.Company, id, b.RoleID, b.Status)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		var admins int
		tx.QueryRowContext(r.Context(), "SELECT count(*) FROM memberships WHERE company_id=$1 AND role_id='company_admin' AND status='active'", ses.Company).Scan(&admins)
		if admins == 0 {
			return errConflict("A company must keep at least one active administrator")
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "user.updated", id, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

func (s *Server) listRoles(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, `SELECT id,name,system,permissions FROM roles
		WHERE company_id IS NULL OR company_id=$1 ORDER BY system DESC,name`, ses.Company)
}

type roleBody struct {
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

func (s *Server) validRole(b roleBody, ses *session) error {
	if strings.TrimSpace(b.Name) == "" || len(b.Name) > 80 {
		return errInvalid("Role name is required")
	}
	pm := s.Permissions()
	for _, p := range b.Permissions {
		if !pm.Known(p) {
			return errInvalid("Unknown permission " + p)
		}
		if !ses.can(p) {
			return errForbidden("You cannot grant a permission you do not hold: " + p)
		}
	}
	return nil
}

func (s *Server) createRole(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b roleBody
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if err := s.validRole(b, ses); err != nil {
		return err
	}
	id := "role-" + strings.ToLower(randomToken(9))
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), "INSERT INTO roles(id,company_id,name,permissions) VALUES($1,$2,$3,$4)",
			id, ses.Company, b.Name, pgArray(b.Permissions)); err != nil {
			return err
		}
		if err := audit(r.Context(), tx, ses.Company, ses, "role.created", id, b); err != nil {
			return err
		}
		reply(w, map[string]string{"id": id})
		return nil
	})
}

func (s *Server) updateRole(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b roleBody
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if err := s.validRole(b, ses); err != nil {
		return err
	}
	id := r.PathValue("id")
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), "UPDATE roles SET name=$3,permissions=$4 WHERE company_id=$1 AND id=$2 AND NOT system",
			ses.Company, id, b.Name, pgArray(b.Permissions))
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "role.updated", id, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, `SELECT id,at,actor,action,target,detail,ip FROM audit_log
		WHERE company_id=$1 ORDER BY id DESC LIMIT 500`, ses.Company)
}

// ---- Subscription, support access, settings --------------------------------

func (s *Server) subscription(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		var raw []byte
		err := tx.QueryRowContext(r.Context(), `SELECT jsonb_build_object(
			'package', jsonb_build_object('id',p.id,'name',p.name,'limits',p.limits),
			'status', c.status, 'grace_until', c.grace_until,
			'usage', jsonb_build_object(
				'cameras',(SELECT count(*) FROM devices WHERE company_id=c.id AND kind='camera' AND licensed),
				'nvrs',(SELECT count(*) FROM devices WHERE company_id=c.id AND kind='nvr' AND licensed),
				'unlicensed_devices',(SELECT count(*) FROM devices WHERE company_id=c.id AND NOT licensed),
				'sites',(SELECT count(*) FROM sites WHERE company_id=c.id),
				'users',(SELECT count(*) FROM memberships WHERE company_id=c.id AND status='active'),
				'sms_this_month',(SELECT COALESCE(sum(count),0) FROM usage_counters WHERE company_id=c.id AND channel='sms' AND month=to_char(now() AT TIME ZONE 'UTC','YYYY-MM'))))
			FROM companies c JOIN packages p ON p.id=c.package_id WHERE c.id=$1`, ses.Company).Scan(&raw)
		if err != nil {
			return err
		}
		replyRaw(w, raw)
		return nil
	})
}

func (s *Server) listGrants(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.replyList(w, r, ses.Company, `SELECT g.id,u.email AS granted_by,g.reason,g.created_at,g.expires_at,g.revoked_at
		FROM support_grants g JOIN users u ON u.id=g.granted_by WHERE g.company_id=$1 ORDER BY g.id DESC LIMIT 100`, ses.Company)
}

func (s *Server) createGrant(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		Hours  int    `json:"hours"`
		Reason string `json:"reason"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if b.Hours < 1 || b.Hours > 72 || strings.TrimSpace(b.Reason) == "" {
		return errInvalid("Grant 1-72 hours with a reason")
	}
	if ses.UserID == "" {
		return errForbidden("Sign in as a company user")
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRowContext(r.Context(), `INSERT INTO support_grants(company_id,granted_by,reason,expires_at)
			VALUES($1,$2,$3,now()+make_interval(hours => $4)) RETURNING id`, ses.Company, ses.UserID, limit(b.Reason, 300), b.Hours).Scan(&id); err != nil {
			return err
		}
		if err := audit(r.Context(), tx, ses.Company, ses, "support.grant_created", fmt.Sprint(id), b); err != nil {
			return err
		}
		reply(w, map[string]int64{"id": id})
		return nil
	})
}

func (s *Server) revokeGrant(w http.ResponseWriter, r *http.Request, ses *session) error {
	id, err := pathInt(r, "id")
	if err != nil {
		return err
	}
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), "UPDATE support_grants SET revoked_at=now() WHERE company_id=$1 AND id=$2 AND revoked_at IS NULL", ses.Company, id)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		if err = audit(r.Context(), tx, ses.Company, ses, "support.grant_revoked", fmt.Sprint(id), nil); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *Server) updateBranding(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		DisplayName  string `json:"display_name,omitempty"`
		PrimaryColor string `json:"primary_color,omitempty"`
		LogoURL      string `json:"logo_url,omitempty"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if len(b.DisplayName) > 80 || (b.PrimaryColor != "" && !colorPattern.MatchString(b.PrimaryColor)) ||
		(b.LogoURL != "" && (!strings.HasPrefix(b.LogoURL, "https://") || len(b.LogoURL) > 500)) {
		return errInvalid("Display name max 80, color #RRGGBB, logo must be an https URL")
	}
	raw, _ := json.Marshal(b)
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), "UPDATE companies SET branding=$2 WHERE id=$1", ses.Company, raw); err != nil {
			return err
		}
		if err := audit(r.Context(), tx, ses.Company, ses, "company.branding_updated", ses.Company, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

type companySettings struct {
	Digest     string                `json:"digest"`
	Escalation []meta.EscalationStep `json:"escalation"`
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		out := companySettings{Digest: "daily", Escalation: s.escalationSteps(r.Context(), tx, ses.Company)}
		var digest sql.NullString
		tx.QueryRowContext(r.Context(), "SELECT settings->>'digest' FROM companies WHERE id=$1", ses.Company).Scan(&digest)
		if digest.Valid {
			out.Digest = digest.String
		}
		reply(w, out)
		return nil
	})
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b companySettings
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if b.Digest != "off" && b.Digest != "daily" && b.Digest != "weekly" {
		return errInvalid("digest must be off, daily or weekly")
	}
	if err := meta.ValidateEscalation(b.Escalation); err != nil {
		return errInvalid(err.Error())
	}
	raw, _ := json.Marshal(b)
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), "UPDATE companies SET settings=settings||$2::jsonb WHERE id=$1", ses.Company, raw); err != nil {
			return err
		}
		if err := audit(r.Context(), tx, ses.Company, ses, "company.settings_updated", ses.Company, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}
