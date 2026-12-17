package cloud

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	sessionCookie   = "vg_session"
	sessionLifetime = 12 * time.Hour
	maxFailedLogins = 5
	lockoutDuration = 15 * time.Minute
)

func Hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Argon2id parameters follow the OWASP minimum (19 MiB, t=2, p=1) to keep
// the cloud host light while remaining memory-hard.
const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
)

func HashPassword(password string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m > 256*1024 || t > 10 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

var dummyHash = HashPassword(randomToken(16))

func validPassword(p string) error {
	if len(p) < 12 || len(p) > 128 {
		return errInvalid("Password must be 12 to 128 characters")
	}
	return nil
}

// session is the authenticated caller of a browser request.
type session struct {
	TokenHash     string
	UserID        string
	Email         string
	Name          string
	PlatformAdmin bool
	MustChange    bool
	Company       string
	SupportGrant  sql.NullInt64
	Permissions   map[string]bool
	IP            string
	legacyViewer  bool
}

func (s *session) Actor() string {
	if s.legacyViewer {
		return "viewer-token"
	}
	if s.SupportGrant.Valid {
		return "ATOVA support: " + s.Email
	}
	return s.Email
}

func (s *session) can(p string) bool { return s.Permissions[p] }

func (s *Server) loadSession(ctx context.Context, r *http.Request) (*session, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) < 32 {
		return nil, errors.New("no session")
	}
	return s.sessionByToken(ctx, c.Value, clientIP(r))
}

func (s *Server) sessionByToken(ctx context.Context, token, ip string) (*session, error) {
	ses := &session{TokenHash: Hash(token), IP: ip, Permissions: map[string]bool{}}
	var company sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT u.id,u.email,u.name,u.platform_admin,u.must_change_password,s.company_id,s.support_grant_id
		FROM sessions s JOIN users u ON u.id=s.user_id
		WHERE s.token_hash=$1 AND s.expires_at>now() AND u.status='active'`, ses.TokenHash).
		Scan(&ses.UserID, &ses.Email, &ses.Name, &ses.PlatformAdmin, &ses.MustChange, &company, &ses.SupportGrant)
	if err != nil {
		return nil, errors.New("invalid session")
	}
	if !company.Valid {
		return ses, nil
	}
	if ses.SupportGrant.Valid {
		// Platform support access: read-only, only while the customer's grant is live.
		var ok bool
		err = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM support_grants WHERE id=$1 AND company_id=$2
			AND revoked_at IS NULL AND expires_at>now())`, ses.SupportGrant.Int64, company.String).Scan(&ok)
		if err != nil || !ok || !ses.PlatformAdmin {
			return ses, nil
		}
		ses.Company = company.String
		for _, p := range s.Permissions().Permissions {
			if strings.HasSuffix(p.ID, ".view") {
				ses.Permissions[p.ID] = true
			}
		}
		return ses, nil
	}
	var perms string
	err = s.DB.QueryRowContext(ctx, `SELECT r.permissions::text FROM memberships m JOIN roles r ON r.id=m.role_id
		WHERE m.company_id=$1 AND m.user_id=$2 AND m.status='active'`, company.String, ses.UserID).Scan(&perms)
	if err != nil {
		return ses, nil // membership removed: session stays valid but without company scope
	}
	ses.Company = company.String
	for _, p := range s.Permissions().Expand(parsePgArray(perms)) {
		ses.Permissions[p] = true
	}
	return ses, nil
}

// legacyViewer supports the v0.1 read-only company viewer token for the dashboard.
func (s *Server) legacyViewer(ctx context.Context, r *http.Request) (*session, error) {
	t := bearer(r)
	if len(t) < 32 {
		return nil, errors.New("unauthorized")
	}
	var id string
	if err := s.DB.QueryRowContext(ctx, "SELECT id FROM companies WHERE viewer_hash=$1", Hash(t)).Scan(&id); err != nil {
		return nil, err
	}
	return &session{Company: id, IP: clientIP(r), legacyViewer: true,
		Permissions: map[string]bool{"dashboard.view": true}}, nil
}

type handlerFunc func(http.ResponseWriter, *http.Request, *session) error

func csrfOK(r *http.Request) bool {
	return r.Method == http.MethodGet || r.Method == http.MethodHead || r.Header.Get("X-Venus-CSRF") == "1"
}

// tenant wraps a company-scoped handler: session, CSRF, active company,
// permission, rate limit and support-access auditing.
func (s *Server) tenant(perm string, h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ses, err := s.loadSession(r.Context(), r)
		if err != nil && perm == "dashboard.view" && r.Method == http.MethodGet && bearer(r) != "" {
			ses, err = s.legacyViewer(r.Context(), r)
		}
		if err != nil {
			fail(w, 401, "unauthorized", "Sign in required")
			return
		}
		if !csrfOK(r) {
			fail(w, 403, "forbidden", "Missing CSRF header")
			return
		}
		if ses.MustChange {
			fail(w, 403, "password_change_required", "Change your password to continue")
			return
		}
		if ses.Company == "" {
			fail(w, 403, "forbidden", "No active company")
			return
		}
		if !ses.can(perm) {
			fail(w, 403, "forbidden", "You do not have permission for this action")
			return
		}
		if ses.SupportGrant.Valid && r.Method != http.MethodGet {
			fail(w, 403, "forbidden", "Support access is read-only")
			return
		}
		if !s.limiter.allow("u:"+ses.UserID+ses.Company, 300, 120) {
			fail(w, 429, "rate_limited", "Too many requests")
			return
		}
		if ses.SupportGrant.Valid {
			s.platformAudit(r.Context(), ses.Company, ses, "support.view", r.URL.Path, map[string]any{"grant": ses.SupportGrant.Int64})
		}
		run(w, func(w http.ResponseWriter) error { return h(w, r, ses) })
	}
}

// admin wraps platform-administration handlers. Every call is audited.
func (s *Server) admin(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ses, err := s.loadSession(r.Context(), r)
		if err != nil || !ses.PlatformAdmin {
			fail(w, 403, "forbidden", "Platform administrator required")
			return
		}
		if !csrfOK(r) {
			fail(w, 403, "forbidden", "Missing CSRF header")
			return
		}
		if ses.MustChange {
			fail(w, 403, "password_change_required", "Change your password to continue")
			return
		}
		if !s.limiter.allow("a:"+ses.UserID, 300, 120) {
			fail(w, 429, "rate_limited", "Too many requests")
			return
		}
		if r.Method == http.MethodGet {
			s.platformAudit(r.Context(), "", ses, "admin.view", r.URL.Path, nil)
		}
		run(w, func(w http.ResponseWriter) error { return h(w, r, ses) })
	}
}

// audit appends to the tenant's audit log inside the caller's transaction.
func audit(ctx context.Context, tx *sql.Tx, company string, ses *session, action, target string, detail any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	b, _ := json.Marshal(detail)
	var actorID any
	if ses.UserID != "" {
		actorID = ses.UserID
	}
	var companyID any
	if company != "" {
		companyID = company
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_log(company_id,actor_id,actor,action,target,detail,ip)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, companyID, actorID, ses.Actor(), action, target, b, ses.IP)
	return err
}

func (s *Server) platformAudit(ctx context.Context, company string, ses *session, action, target string, detail any) {
	_ = s.platformTx(ctx, func(tx *sql.Tx) error { return audit(ctx, tx, company, ses, action, target, detail) })
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true,
		Secure: s.Config.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decode(w, r, &req); err != nil {
		failErr(w, err)
		return
	}
	if !csrfOK(r) {
		fail(w, 403, "forbidden", "Missing CSRF header")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	ip := clientIP(r)
	if !s.limiter.allow("login-ip:"+ip, 10, 10) || !s.limiter.allow("login-user:"+email, 10, 5) {
		fail(w, 429, "rate_limited", "Too many sign-in attempts; wait a minute")
		return
	}
	var id, hash string
	var locked sql.NullTime
	var status string
	err := s.DB.QueryRowContext(r.Context(), "SELECT id,password_hash,locked_until,status FROM users WHERE email=$1", email).
		Scan(&id, &hash, &locked, &status)
	if err != nil {
		VerifyPassword(dummyHash, req.Password) // equalize timing for unknown accounts
		fail(w, 401, "unauthorized", "Invalid email or password")
		return
	}
	if locked.Valid && locked.Time.After(time.Now()) {
		fail(w, 429, "rate_limited", "Account temporarily locked after failed sign-ins")
		return
	}
	if status != "active" || !VerifyPassword(hash, req.Password) {
		s.DB.ExecContext(r.Context(), `UPDATE users SET failed_logins=failed_logins+1,
			locked_until=CASE WHEN failed_logins+1>=$2 THEN now()+$3::interval END WHERE id=$1`,
			id, maxFailedLogins, fmt.Sprintf("%d seconds", int(lockoutDuration.Seconds())))
		s.platformAudit(r.Context(), "", &session{UserID: id, Email: email, IP: ip}, "auth.login_failed", email, nil)
		fail(w, 401, "unauthorized", "Invalid email or password")
		return
	}
	token := randomToken(32)
	err = s.platformTx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), "UPDATE users SET failed_logins=0,locked_until=NULL,last_login=now() WHERE id=$1", id); err != nil {
			return err
		}
		// Default to the first active membership in an active company.
		_, err := tx.ExecContext(r.Context(), `INSERT INTO sessions(token_hash,user_id,company_id,ip,expires_at)
			VALUES($1,$2,(SELECT m.company_id FROM memberships m JOIN companies c ON c.id=m.company_id
			WHERE m.user_id=$2 AND m.status='active' ORDER BY c.name LIMIT 1),$3,now()+$4::interval)`,
			Hash(token), id, ip, fmt.Sprintf("%d seconds", int(sessionLifetime.Seconds())))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(r.Context(), "DELETE FROM sessions WHERE user_id=$1 AND expires_at<now()", id)
		return err
	})
	if err != nil {
		failErr(w, err)
		return
	}
	s.setSessionCookie(w, token, int(sessionLifetime.Seconds()))
	ses, err := s.sessionByToken(r.Context(), token, ip)
	if err != nil {
		failErr(w, err)
		return
	}
	s.platformAudit(r.Context(), ses.Company, ses, "auth.login", email, nil)
	s.writeMe(w, r, ses)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !csrfOK(r) {
		fail(w, 403, "forbidden", "Missing CSRF header")
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.DB.ExecContext(r.Context(), "DELETE FROM sessions WHERE token_hash=$1", Hash(c.Value))
	}
	s.setSessionCookie(w, "", -1)
	reply(w, map[string]bool{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	ses, err := s.loadSession(r.Context(), r)
	if err != nil {
		fail(w, 401, "unauthorized", "Sign in required")
		return
	}
	s.writeMe(w, r, ses)
}

func (s *Server) writeMe(w http.ResponseWriter, r *http.Request, ses *session) {
	type membership struct {
		CompanyID   string `json:"company_id"`
		CompanyName string `json:"company_name"`
		RoleID      string `json:"role_id"`
		RoleName    string `json:"role_name"`
	}
	out := map[string]any{
		"user": map[string]any{"id": ses.UserID, "email": ses.Email, "name": ses.Name,
			"platform_admin": ses.PlatformAdmin, "must_change_password": ses.MustChange},
		"active_company": nil,
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT c.id,c.name,r.id,r.name FROM memberships m
		JOIN companies c ON c.id=m.company_id JOIN roles r ON r.id=m.role_id
		WHERE m.user_id=$1 AND m.status='active' ORDER BY c.name`, ses.UserID)
	if err != nil {
		failErr(w, err)
		return
	}
	memberships := []membership{}
	for rows.Next() {
		var m membership
		if err = rows.Scan(&m.CompanyID, &m.CompanyName, &m.RoleID, &m.RoleName); err != nil {
			rows.Close()
			failErr(w, err)
			return
		}
		memberships = append(memberships, m)
	}
	rows.Close()
	out["memberships"] = memberships
	perms := []string{}
	menu := []map[string]string{}
	if ses.Company != "" {
		var name, status string
		var branding []byte
		if err = s.DB.QueryRowContext(r.Context(), "SELECT name,status,branding FROM companies WHERE id=$1", ses.Company).
			Scan(&name, &status, &branding); err != nil {
			failErr(w, err)
			return
		}
		out["active_company"] = map[string]any{"id": ses.Company, "name": name, "status": status,
			"branding": json.RawMessage(branding), "support_access": ses.SupportGrant.Valid}
		pm := s.Permissions()
		for _, p := range pm.Permissions {
			if ses.can(p.ID) {
				perms = append(perms, p.ID)
			}
		}
		for _, m := range pm.Menu {
			if ses.can(m.Permission) {
				menu = append(menu, map[string]string{"id": m.ID, "label": m.Label, "icon": m.Icon})
			}
		}
	}
	out["permissions"], out["menu"] = perms, menu
	reply(w, out)
}

func (s *Server) switchCompany(w http.ResponseWriter, r *http.Request) {
	ses, err := s.loadSession(r.Context(), r)
	if err != nil {
		fail(w, 401, "unauthorized", "Sign in required")
		return
	}
	if !csrfOK(r) {
		fail(w, 403, "forbidden", "Missing CSRF header")
		return
	}
	var req struct {
		CompanyID string `json:"company_id"`
	}
	if err = decode(w, r, &req); err != nil {
		failErr(w, err)
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE sessions SET company_id=$2, support_grant_id=NULL
		WHERE token_hash=$1 AND EXISTS(SELECT 1 FROM memberships WHERE user_id=$3 AND company_id=$2 AND status='active')`,
		ses.TokenHash, req.CompanyID, ses.UserID)
	if n, _ := rowsAffected(res, err); n == 0 {
		fail(w, 403, "forbidden", "Not a member of that company")
		return
	}
	ses, err = s.loadSession(r.Context(), r)
	if err != nil {
		failErr(w, err)
		return
	}
	s.writeMe(w, r, ses)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	ses, err := s.loadSession(r.Context(), r)
	if err != nil {
		fail(w, 401, "unauthorized", "Sign in required")
		return
	}
	if !csrfOK(r) {
		fail(w, 403, "forbidden", "Missing CSRF header")
		return
	}
	var req struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err = decode(w, r, &req); err != nil {
		failErr(w, err)
		return
	}
	if err = validPassword(req.New); err != nil {
		failErr(w, err)
		return
	}
	var hash string
	if err = s.DB.QueryRowContext(r.Context(), "SELECT password_hash FROM users WHERE id=$1", ses.UserID).Scan(&hash); err != nil || !VerifyPassword(hash, req.Current) {
		fail(w, 403, "forbidden", "Current password is incorrect")
		return
	}
	if req.Current == req.New {
		fail(w, 400, "invalid", "New password must differ")
		return
	}
	err = s.platformTx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), "UPDATE users SET password_hash=$2,must_change_password=false WHERE id=$1", ses.UserID, HashPassword(req.New)); err != nil {
			return err
		}
		// Invalidate every other session of this user.
		if _, err := tx.ExecContext(r.Context(), "DELETE FROM sessions WHERE user_id=$1 AND token_hash<>$2", ses.UserID, ses.TokenHash); err != nil {
			return err
		}
		return audit(r.Context(), tx, ses.Company, ses, "auth.password_changed", ses.Email, nil)
	})
	if err != nil {
		failErr(w, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func rowsAffected(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// BootstrapAdmin creates or resets the ATOVA platform administrator.
func (s *Server) BootstrapAdmin(ctx context.Context, email, name, password string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(email, "@") || len(password) < 14 {
		return errors.New("PLATFORM_ADMIN_EMAIL and a PLATFORM_ADMIN_PASSWORD of at least 14 characters are required")
	}
	if name == "" {
		name = "ATOVA Administrator"
	}
	return s.platformTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO users(email,name,password_hash,platform_admin,must_change_password)
			VALUES($1,$2,$3,true,false) ON CONFLICT(email) DO UPDATE SET platform_admin=true,password_hash=excluded.password_hash,status='active'`,
			email, name, HashPassword(password))
		if err != nil {
			return err
		}
		return audit(ctx, tx, "", &session{Email: "bootstrap-cli"}, "platform.admin_bootstrapped", email, nil)
	})
}
