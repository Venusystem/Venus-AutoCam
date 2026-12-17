package cloud

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/meta"
)

// Platform administration runs in platform scope (no RLS) and is limited to
// aggregate and operational data. Customer detail requires a customer-issued
// support grant (adminAccess), which switches into tenant scope read-only.

func (s *Server) adminList(w http.ResponseWriter, r *http.Request, query string, args ...any) error {
	var raw json.RawMessage
	err := s.platformTx(r.Context(), func(tx *sql.Tx) error {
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

func (s *Server) adminOverview(w http.ResponseWriter, r *http.Request, ses *session) error {
	var raw []byte
	err := s.DB.QueryRowContext(r.Context(), `SELECT jsonb_build_object(
		'companies',(SELECT count(*) FROM companies),
		'active_companies',(SELECT count(*) FROM companies WHERE status='active'),
		'suspended_companies',(SELECT count(*) FROM companies WHERE status='suspended'),
		'agents_total',(SELECT count(*) FROM agents WHERE status='active'),
		'agents_reachable',(SELECT count(*) FROM agents WHERE status='active' AND last_seen > now()-interval '3 minutes'),
		'devices_total',(SELECT count(*) FROM devices),
		'open_incidents',(SELECT count(*) FROM incidents WHERE resolved_at IS NULL),
		'notification_queue',(SELECT count(*) FROM notifications WHERE status='pending'),
		'sms_month',(SELECT COALESCE(sum(count),0) FROM usage_counters WHERE channel='sms' AND month=to_char(now() AT TIME ZONE 'UTC','YYYY-MM')),
		'email_month',(SELECT COALESCE(sum(count),0) FROM usage_counters WHERE channel='email' AND month=to_char(now() AT TIME ZONE 'UTC','YYYY-MM')),
		'db_bytes',pg_database_size(current_database()))`).Scan(&raw)
	if err != nil {
		return err
	}
	var out map[string]any
	json.Unmarshal(raw, &out)
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	out["process"] = map[string]any{"goroutines": runtime.NumGoroutine(), "heap_bytes": mem.HeapAlloc,
		"uptime_seconds": int64(time.Since(s.started).Seconds())}
	reply(w, out)
	return nil
}

func (s *Server) adminCompanies(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.adminList(w, r, `SELECT c.id,c.name,c.slug,c.status,c.package_id,c.grace_until,c.created_at,
		(SELECT count(*) FROM sites x WHERE x.company_id=c.id) AS sites,
		(SELECT count(*) FROM agents x WHERE x.company_id=c.id AND x.status='active') AS agents,
		(SELECT count(*) FROM devices x WHERE x.company_id=c.id AND x.kind='camera') AS cameras
		FROM companies c ORDER BY c.name`)
}

var companyIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

func (s *Server) adminCreateCompany(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Slug       string `json:"slug"`
		PackageID  string `json:"package_id"`
		AdminEmail string `json:"admin_email"`
		AdminName  string `json:"admin_name"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	b.AdminEmail = strings.ToLower(strings.TrimSpace(b.AdminEmail))
	if !companyIDPattern.MatchString(b.ID) || strings.TrimSpace(b.Name) == "" || (b.Slug != "" && !slugPattern.MatchString(b.Slug)) {
		return errInvalid("Company id/slug must be lowercase letters, digits and dashes; name required")
	}
	if a, err := mail.ParseAddress(b.AdminEmail); err != nil || a.Address != b.AdminEmail || b.AdminName == "" {
		return errInvalid("Valid administrator email and name are required")
	}
	var slug any
	if b.Slug != "" {
		slug = b.Slug
	}
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		var pkg bool
		tx.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM packages WHERE id=$1)", b.PackageID).Scan(&pkg)
		if !pkg {
			return errInvalid("Unknown package")
		}
		res, err := tx.ExecContext(r.Context(), `INSERT INTO companies(id,name,slug,package_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
			b.ID, limit(b.Name, 120), slug, b.PackageID)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errConflict("Company id or slug already exists")
		}
		var userID, password string
		err = tx.QueryRowContext(r.Context(), "SELECT id FROM users WHERE email=$1", b.AdminEmail).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			password = randomToken(12)
			err = tx.QueryRowContext(r.Context(), "INSERT INTO users(email,name,password_hash) VALUES($1,$2,$3) RETURNING id",
				b.AdminEmail, limit(b.AdminName, 100), HashPassword(password)).Scan(&userID)
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(r.Context(), "INSERT INTO memberships(company_id,user_id,role_id) VALUES($1,$2,'company_admin')", b.ID, userID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(r.Context(), "INSERT INTO recipients(company_id,channel,address,name) VALUES($1,'email',$2,$3) ON CONFLICT DO NOTHING",
			b.ID, b.AdminEmail, limit(b.AdminName, 100)); err != nil {
			return err
		}
		if err = audit(r.Context(), tx, b.ID, ses, "platform.company_created", b.ID, map[string]string{"package": b.PackageID, "admin": b.AdminEmail}); err != nil {
			return err
		}
		out := map[string]string{"company_id": b.ID, "admin_user_id": userID}
		if password != "" {
			out["temporary_password"] = password
		}
		reply(w, out)
		return nil
	})
}

func (s *Server) adminCompanyStatus(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		Status    string `json:"status"`
		Reason    string `json:"reason"`
		GraceDays int    `json:"grace_days"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if (b.Status != "active" && b.Status != "grace" && b.Status != "suspended") || strings.TrimSpace(b.Reason) == "" {
		return errInvalid("Status active, grace or suspended with a reason")
	}
	if b.Status == "grace" && (b.GraceDays < 1 || b.GraceDays > 90) {
		return errInvalid("grace_days must be 1-90")
	}
	id := r.PathValue("id")
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), `UPDATE companies SET status=$2,
			grace_until=CASE WHEN $2='grace' THEN now()+make_interval(days => $3) ELSE NULL END WHERE id=$1`, id, b.Status, b.GraceDays)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		// Customers are always told when monitoring service level changes.
		msg := map[string]string{
			"active":    "Your Venus Guard subscription is active. Cloud monitoring and alerts are fully enabled.",
			"grace":     fmt.Sprintf("Your Venus Guard subscription is in a %d-day grace period. Monitoring continues; please contact ATOVA Technologies to avoid suspension.", b.GraceDays),
			"suspended": "Your Venus Guard subscription is suspended. Cloud alerting is paused; site agents keep buffering locally. Contact ATOVA Technologies to reactivate.",
		}[b.Status]
		if err = s.accountNotice(r.Context(), tx, id, "status:"+b.Status+":"+time.Now().UTC().Format(time.RFC3339), msg); err != nil {
			return err
		}
		if err = audit(r.Context(), tx, id, ses, "platform.company_status", id, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

func (s *Server) adminCompanyPackage(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		PackageID string `json:"package_id"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	id := r.PathValue("id")
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), "UPDATE companies SET package_id=$2 WHERE id=$1 AND EXISTS(SELECT 1 FROM packages WHERE id=$2)", id, b.PackageID)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return err
			}
			return errNotFound
		}
		// Re-license devices up to the new limits (oldest first).
		if _, err = tx.ExecContext(r.Context(), `WITH lim AS (SELECT (limits->>'cameras')::int AS cameras,(limits->>'nvrs')::int AS nvrs FROM packages WHERE id=$2),
			ranked AS (SELECT agent_id,device_id,kind,row_number() OVER (PARTITION BY kind ORDER BY first_seen) AS n FROM devices WHERE company_id=$1)
			UPDATE devices d SET licensed = (r.n <= CASE WHEN r.kind='nvr' THEN lim.nvrs ELSE lim.cameras END)
			FROM ranked r, lim WHERE d.agent_id=r.agent_id AND d.device_id=r.device_id`, id, b.PackageID); err != nil {
			return err
		}
		if err = audit(r.Context(), tx, id, ses, "platform.company_package", id, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

// adminAccess enters a customer company read-only, only under a live grant.
func (s *Server) adminAccess(w http.ResponseWriter, r *http.Request, ses *session) error {
	id := r.PathValue("id")
	var grant int64
	err := s.DB.QueryRowContext(r.Context(), `SELECT id FROM support_grants WHERE company_id=$1 AND revoked_at IS NULL AND expires_at>now()
		ORDER BY expires_at DESC LIMIT 1`, id).Scan(&grant)
	if errors.Is(err, sql.ErrNoRows) {
		return errForbidden("This customer has not granted support access. Ask a company administrator to grant it in Settings.")
	}
	if err != nil {
		return err
	}
	err = s.platformTx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), "UPDATE sessions SET company_id=$2,support_grant_id=$3 WHERE token_hash=$1", ses.TokenHash, id, grant); err != nil {
			return err
		}
		return audit(r.Context(), tx, id, ses, "support.access_started", id, map[string]int64{"grant": grant})
	})
	if err != nil {
		return err
	}
	// Respond with the refreshed Me so the UI can show the support banner.
	ses2, err := s.loadSession(r.Context(), r)
	if err != nil {
		return err
	}
	s.writeMe(w, r, ses2)
	return nil
}

func (s *Server) adminPackages(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.adminList(w, r, "SELECT id,name,limits,version,updated_at FROM packages ORDER BY (limits->>'cameras')::int")
}

func (s *Server) adminUpsertPackage(w http.ResponseWriter, r *http.Request, ses *session) error {
	var p meta.Package
	if err := decode(w, r, &p); err != nil {
		return err
	}
	if err := meta.ValidatePackage(p); err != nil {
		return errInvalid(err.Error())
	}
	limits, _ := json.Marshal(p.Limits)
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO packages(id,name,limits) VALUES($1,$2,$3)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name,limits=excluded.limits,version=packages.version+1,updated_at=now()`,
			p.ID, p.Name, limits); err != nil {
			return err
		}
		if err := audit(r.Context(), tx, "", ses, "platform.package_saved", p.ID, p); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

func (s *Server) adminAgents(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.adminList(w, r, `SELECT id,company_id,site_id,status,version,last_seen,
		COALESCE(last_seen > now()-interval '3 minutes',false) AS reachable,
		COALESCE((heartbeat->>'queue_depth')::bigint,0) AS queue_depth,
		COALESCE((heartbeat->>'max_check_lag_seconds')::bigint,0) AS max_check_lag_seconds
		FROM agents ORDER BY company_id,site_id,id`)
}

func (s *Server) adminRevokeAgent(w http.ResponseWriter, r *http.Request, ses *session) error {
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
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		var company string
		err := tx.QueryRowContext(r.Context(), `UPDATE agents SET status='revoked',revoked_at=now(),revoke_reason=$2,token_hash=NULL,prev_token_hash=NULL
			WHERE id=$1 AND status<>'revoked' RETURNING company_id`, id, limit(b.Reason, 300)).Scan(&company)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if err = audit(r.Context(), tx, company, ses, "platform.agent_revoked", id, b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

func (s *Server) adminUsage(w http.ResponseWriter, r *http.Request, ses *session) error {
	month := r.URL.Query().Get("month")
	if month == "" {
		month = time.Now().UTC().Format("2006-01")
	}
	if _, err := time.Parse("2006-01", month); err != nil {
		return errInvalid("month must be YYYY-MM")
	}
	return s.adminList(w, r, `SELECT c.id AS company_id,c.name AS company_name,
		COALESCE(sum(u.count) FILTER (WHERE u.channel='sms'),0) AS sms,
		COALESCE(sum(u.count) FILTER (WHERE u.channel='email'),0) AS email,
		COALESCE(sum(u.cost_micros),0) AS cost_micros
		FROM companies c LEFT JOIN usage_counters u ON u.company_id=c.id AND u.month=$1
		GROUP BY c.id,c.name ORDER BY c.name`, month)
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.adminList(w, r, "SELECT id,company_id,at,actor,action,target,detail,ip FROM audit_log ORDER BY id DESC LIMIT 500")
}

func (s *Server) adminTickets(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.adminList(w, r, "SELECT id,company_id,subject,body,status,priority,notes,created_by,created_at,updated_at FROM tickets ORDER BY status='closed',updated_at DESC LIMIT 500")
}

func (s *Server) adminCreateTicket(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		CompanyID *string `json:"company_id"`
		Subject   string  `json:"subject"`
		Body      string  `json:"body"`
		Priority  string  `json:"priority"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if b.Priority == "" {
		b.Priority = "normal"
	}
	if strings.TrimSpace(b.Subject) == "" {
		return errInvalid("Subject is required")
	}
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(r.Context(), "INSERT INTO tickets(company_id,subject,body,priority,created_by) VALUES($1,$2,$3,$4,$5) RETURNING id",
			b.CompanyID, limit(b.Subject, 200), limit(b.Body, 5000), b.Priority, ses.Email).Scan(&id)
		if err != nil {
			return errInvalid("Invalid ticket (check company and priority)")
		}
		company := ""
		if b.CompanyID != nil {
			company = *b.CompanyID
		}
		if err = audit(r.Context(), tx, company, ses, "platform.ticket_created", fmt.Sprint(id), nil); err != nil {
			return err
		}
		reply(w, map[string]int64{"id": id})
		return nil
	})
}

func (s *Server) adminUpdateTicket(w http.ResponseWriter, r *http.Request, ses *session) error {
	id, err := pathInt(r, "id")
	if err != nil {
		return err
	}
	var b struct {
		Status   *string `json:"status"`
		Priority *string `json:"priority"`
		Note     string  `json:"note"`
	}
	if err = decode(w, r, &b); err != nil {
		return err
	}
	note, _ := json.Marshal([]map[string]string{})
	if strings.TrimSpace(b.Note) != "" {
		note, _ = json.Marshal([]map[string]string{{"at": time.Now().UTC().Format(time.RFC3339), "by": ses.Email, "note": limit(b.Note, 2000)}})
	}
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), `UPDATE tickets SET status=COALESCE($2,status),priority=COALESCE($3,priority),
			notes=notes||$4::jsonb,updated_at=now() WHERE id=$1`, id, b.Status, b.Priority, note)
		if n, err := rowsAffected(res, err); err != nil || n == 0 {
			if err != nil {
				return errInvalid("Invalid status or priority")
			}
			return errNotFound
		}
		if err = audit(r.Context(), tx, "", ses, "platform.ticket_updated", fmt.Sprint(id), b); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}

func validKind(k string) bool {
	return k == meta.KindPermissions || k == meta.KindPolicies || k == meta.KindProfiles
}

func (s *Server) adminMetadata(w http.ResponseWriter, r *http.Request, ses *session) error {
	kind := r.PathValue("kind")
	if !validKind(kind) {
		return errNotFound
	}
	return s.adminList(w, r, `SELECT kind,version,body,checksum,status,created_by,created_at,activated_at
		FROM metadata_documents WHERE kind=$1 ORDER BY version DESC LIMIT 50`, kind)
}

func (s *Server) adminCreateMetadata(w http.ResponseWriter, r *http.Request, ses *session) error {
	kind := r.PathValue("kind")
	if !validKind(kind) {
		return errNotFound
	}
	var b struct {
		Body json.RawMessage `json:"body"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if err := meta.Validate(kind, b.Body); err != nil {
		return errInvalid(err.Error())
	}
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRowContext(r.Context(), `INSERT INTO metadata_documents(kind,version,body,checksum,created_by)
			SELECT $1,COALESCE(max(version),0)+1,$2,$3,$4 FROM metadata_documents WHERE kind=$1 RETURNING version`,
			kind, []byte(b.Body), meta.Checksum(b.Body), ses.Email).Scan(&version); err != nil {
			return err
		}
		if err := audit(r.Context(), tx, "", ses, "platform.metadata_drafted", kind+"@"+strconv.Itoa(version), nil); err != nil {
			return err
		}
		reply(w, map[string]int{"version": version})
		return nil
	})
}

func (s *Server) adminActivateMetadata(w http.ResponseWriter, r *http.Request, ses *session) error {
	kind := r.PathValue("kind")
	version, err := strconv.Atoi(r.PathValue("version"))
	if !validKind(kind) || err != nil {
		return errNotFound
	}
	err = s.platformTx(r.Context(), func(tx *sql.Tx) error {
		var body []byte
		if err := tx.QueryRowContext(r.Context(), "SELECT body FROM metadata_documents WHERE kind=$1 AND version=$2 FOR UPDATE", kind, version).Scan(&body); err != nil {
			return errNotFound
		}
		// Re-validate against current code before it becomes live.
		if err := meta.Validate(kind, body); err != nil {
			return errInvalid(err.Error())
		}
		if _, err := tx.ExecContext(r.Context(), "UPDATE metadata_documents SET status='retired' WHERE kind=$1 AND status='active'", kind); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), "UPDATE metadata_documents SET status='active',activated_at=now() WHERE kind=$1 AND version=$2", kind, version); err != nil {
			return err
		}
		if kind == meta.KindPermissions {
			var p meta.Permissions
			if err := meta.ParsePermissions(body, &p); err != nil {
				return errInvalid(err.Error())
			}
			if err := syncSystemRoles(r.Context(), tx, p); err != nil {
				return err
			}
		}
		return audit(r.Context(), tx, "", ses, "platform.metadata_activated", kind+"@"+strconv.Itoa(version), nil)
	})
	if err != nil {
		return err
	}
	if err = s.ReloadMetadata(r.Context()); err != nil {
		return err
	}
	reply(w, map[string]bool{"ok": true})
	return nil
}

func (s *Server) adminReleases(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.adminList(w, r, "SELECT version,url,sha256,created_at FROM agent_releases ORDER BY created_at DESC LIMIT 50")
}

var shaPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Server) adminCreateRelease(w http.ResponseWriter, r *http.Request, ses *session) error {
	var b struct {
		Version   string `json:"version"`
		URL       string `json:"url"`
		SHA256    string `json:"sha256"`
		Signature string `json:"signature"`
	}
	if err := decode(w, r, &b); err != nil {
		return err
	}
	if !strings.HasPrefix(b.URL, "https://") || !shaPattern.MatchString(b.SHA256) || b.Version == "" {
		return errInvalid("HTTPS url, lowercase hex sha256 and version are required")
	}
	if err := VerifyRelease(s.Config.UpdatePublicKey, b.Version, b.SHA256, b.Signature); err != nil {
		return errInvalid(err.Error())
	}
	return s.platformTx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), "INSERT INTO agent_releases(version,url,sha256,signature) VALUES($1,$2,$3,$4)",
			b.Version, b.URL, b.SHA256, b.Signature); err != nil {
			return errConflict("Release version already exists")
		}
		if err := audit(r.Context(), tx, "", ses, "platform.release_published", b.Version, map[string]string{"sha256": b.SHA256}); err != nil {
			return err
		}
		reply(w, map[string]bool{"ok": true})
		return nil
	})
}
