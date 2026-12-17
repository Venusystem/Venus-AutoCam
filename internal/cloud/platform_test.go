package cloud

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/notify"
)

// These tests need a dedicated PostgreSQL database (VENUS_TEST_DATABASE_URL).
// They create uniquely named companies and never delete other data.

type harness struct {
	t   *testing.T
	s   *Server
	h   http.Handler
	sfx string
}

func newHarness(t *testing.T) *harness {
	dsn := os.Getenv("VENUS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("dedicated PostgreSQL test database required")
	}
	s, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	pol := s.Policies()
	pol.ConfirmAfterSeconds = map[string]int{"critical": 0, "major": 0, "minor": 0, "info": 0}
	s.policies = pol
	return &harness{t: t, s: s, h: s.Handler(), sfx: fmt.Sprint(time.Now().UnixNano())}
}

type client struct {
	h      *harness
	cookie string
	bearer string
}

func (c *client) do(method, path string, body any) (int, map[string]any, string) {
	c.h.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = "192.0.2.10:1234"
	if c.cookie != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.cookie})
	}
	if c.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	if method != http.MethodGet {
		r.Header.Set("X-Venus-CSRF", "1")
	}
	w := httptest.NewRecorder()
	c.h.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sessionCookie {
			c.cookie = ck.Value
		}
	}
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w.Body.String()
}

func (c *client) must(method, path string, body any) map[string]any {
	c.h.t.Helper()
	code, out, raw := c.do(method, path, body)
	if code != 200 {
		c.h.t.Fatalf("%s %s: %d %s", method, path, code, raw)
	}
	return out
}

func (h *harness) admin() *client {
	email := "root-" + h.sfx + "@atova.test"
	if err := h.s.BootstrapAdmin(context.Background(), email, "Root", "correct-horse-battery"); err != nil {
		h.t.Fatal(err)
	}
	c := &client{h: h}
	c.must("POST", "/v1/auth/login", map[string]string{"email": email, "password": "correct-horse-battery"})
	return c
}

// company creates a tenant through the platform API and returns a logged-in
// company administrator whose password has been changed.
func (h *harness) company(admin *client, name, pkg string) (*client, string) {
	id := name + "-" + h.sfx
	email := "admin-" + id + "@example.test"
	out := admin.must("POST", "/v1/admin/companies", map[string]string{"id": id, "name": name + " Ltd", "package_id": pkg,
		"admin_email": email, "admin_name": "Admin " + name})
	c := &client{h: h}
	c.must("POST", "/v1/auth/login", map[string]string{"email": email, "password": out["temporary_password"].(string)})
	if code, _, _ := c.do("GET", "/v1/dashboard", nil); code != 403 {
		h.t.Fatal("password change must be enforced", code)
	}
	c.must("POST", "/v1/auth/password", map[string]string{"current_password": out["temporary_password"].(string), "new_password": "a-much-longer-password"})
	return c, id
}

// enrollAgent creates a site and enrolls an agent, returning its token.
func (h *harness) enrollAgent(c *client, site string) (string, *client) {
	c.must("POST", "/v1/sites", map[string]string{"id": site, "name": "Site " + site, "timezone": "Africa/Dar_es_Salaam"})
	out := c.must("POST", "/v1/agents/enrollment", map[string]string{"site_id": site, "name": "PC " + site})
	anon := &client{h: h}
	en := anon.must("POST", "/v1/agent/enroll", map[string]string{"code": strings.ToLower(out["code"].(string)), "hostname": "WIN-1", "version": "0.2.0"})
	if code, _, _ := anon.do("POST", "/v1/agent/enroll", map[string]string{"code": out["code"].(string)}); code != 401 {
		h.t.Fatal("enrollment code reused", code)
	}
	agent := &client{h: h, bearer: en["token"].(string)}
	agent.must("POST", "/v1/agent/heartbeat", map[string]any{"version": "0.2.0", "queue_depth": 3})
	return en["agent_id"].(string), agent
}

func (a *client) send(events ...model.Event) {
	a.h.t.Helper()
	a.must("POST", "/v1/agent/events", events)
}

func ev(seq int64, device, kind, parent, check, status string) model.Event {
	return model.Event{Seq: seq, DeviceID: device, Name: "Dev " + device, Kind: kind, ParentID: parent, CheckID: check,
		Status: status, Detail: status, At: time.Now().UTC()}
}

func (h *harness) incident(agent, device, check string) (state string, suppressed bool) {
	err := h.s.DB.QueryRow(`SELECT state,suppressed FROM incidents WHERE agent_id=$1 AND device_id=$2 AND check_id=$3 ORDER BY id DESC LIMIT 1`,
		agent, device, check).Scan(&state, &suppressed)
	if err == sql.ErrNoRows {
		return "none", false
	}
	if err != nil {
		h.t.Fatal(err)
	}
	return
}

func TestTenantIsolationEveryRoute(t *testing.T) {
	h := newHarness(t)
	root := h.admin()
	a, aID := h.company(root, "alpha", "professional")
	b, bID := h.company(root, "bravo", "professional")
	_, agentA := h.enrollAgent(a, "hq")
	_, agentB := h.enrollAgent(b, "secret-site")
	agentA.send(ev(1, "cam-alpha", "camera", "", "connectivity", "PASS"))
	agentB.send(ev(1, "cam-bravo-private", "camera", "", "connectivity", "FAIL"))
	if err := h.s.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.must("POST", "/v1/recipients", map[string]any{"channel": "email", "address": "bravo-secret@example.test", "level": 1})
	b.must("POST", "/v1/maintenance", map[string]any{"site_id": "secret-site", "starts_at": time.Now(), "ends_at": time.Now().Add(time.Hour), "reason": "bravo-maint-reason"})
	b.must("POST", "/v1/support-grants", map[string]any{"hours": 1, "reason": "bravo-grant-reason"})
	b.must("POST", "/v1/roles", map[string]any{"name": "bravo-custom-role", "permissions": []string{"dashboard.view"}})

	markers := []string{bID, "secret-site", "cam-bravo-private", "bravo-secret@example.test", "bravo-maint-reason", "bravo-grant-reason", "bravo-custom-role"}
	gets := []string{"/v1/dashboard", "/v1/sites", "/v1/agents", "/v1/devices", "/v1/incidents", "/v1/maintenance", "/v1/recipients",
		"/v1/notifications", "/v1/inbox", "/v1/users", "/v1/roles", "/v1/audit", "/v1/subscription", "/v1/support-grants", "/v1/company/settings", "/v1/me"}
	for kind := range reports {
		gets = append(gets, "/v1/reports/"+kind)
	}
	for _, p := range gets {
		code, _, raw := a.do("GET", p, nil)
		if code != 200 {
			t.Fatalf("%s: %d %s", p, code, raw)
		}
		for _, m := range markers {
			if strings.Contains(raw, m) {
				t.Fatalf("tenant leak: %s exposes %q", p, m)
			}
		}
	}
	// Mutations against another tenant's objects must not succeed.
	var bInc, bMaint, bRcpt, bGrant int64
	var bAgent, bUser, bRole string
	h.s.DB.QueryRow("SELECT id FROM incidents WHERE company_id=$1 LIMIT 1", bID).Scan(&bInc)
	h.s.DB.QueryRow("SELECT id FROM maintenance_windows WHERE company_id=$1 LIMIT 1", bID).Scan(&bMaint)
	h.s.DB.QueryRow("SELECT id FROM recipients WHERE company_id=$1 LIMIT 1", bID).Scan(&bRcpt)
	h.s.DB.QueryRow("SELECT id FROM support_grants WHERE company_id=$1 LIMIT 1", bID).Scan(&bGrant)
	h.s.DB.QueryRow("SELECT id FROM agents WHERE company_id=$1 LIMIT 1", bID).Scan(&bAgent)
	h.s.DB.QueryRow("SELECT user_id::text FROM memberships WHERE company_id=$1 LIMIT 1", bID).Scan(&bUser)
	h.s.DB.QueryRow("SELECT id FROM roles WHERE company_id=$1 LIMIT 1", bID).Scan(&bRole)
	if bInc == 0 || bAgent == "" || bUser == "" || bRole == "" {
		t.Fatal("fixture missing")
	}
	muts := []struct {
		m, p string
		b    any
	}{
		{"GET", fmt.Sprintf("/v1/incidents/%d", bInc), nil},
		{"POST", fmt.Sprintf("/v1/incidents/%d/actions", bInc), map[string]string{"action": "note", "note": "x"}},
		{"DELETE", fmt.Sprintf("/v1/maintenance/%d", bMaint), nil},
		{"DELETE", fmt.Sprintf("/v1/recipients/%d", bRcpt), nil},
		{"DELETE", fmt.Sprintf("/v1/support-grants/%d", bGrant), nil},
		{"POST", "/v1/agents/" + bAgent + "/revoke", map[string]string{"reason": "x"}},
		{"PATCH", "/v1/users/" + bUser, map[string]string{"status": "disabled"}},
		{"PUT", "/v1/roles/" + bRole, map[string]any{"name": "hijack", "permissions": []string{}}},
		{"PATCH", "/v1/sites/secret-site", map[string]string{"name": "hijack"}},
		{"POST", "/v1/agents/enrollment", map[string]string{"site_id": "secret-site", "name": "x"}},
		{"POST", "/v1/auth/switch", map[string]string{"company_id": bID}},
	}
	for _, m := range muts {
		code, _, raw := a.do(m.m, m.p, m.b)
		if code == 200 {
			t.Fatalf("cross-tenant %s %s succeeded: %s", m.m, m.p, raw)
		}
	}
	var revoked string
	h.s.DB.QueryRow("SELECT status FROM agents WHERE id=$1", bAgent).Scan(&revoked)
	if revoked != "active" {
		t.Fatal("cross-tenant revoke changed state")
	}
	// Non-admins cannot reach the platform portal; company users cannot see other companies.
	if code, _, _ := a.do("GET", "/v1/admin/companies", nil); code != 403 {
		t.Fatal("company admin reached platform API")
	}
	_ = aID
}

func TestRowLevelSecurityBlocksUnfilteredQueries(t *testing.T) {
	h := newHarness(t)
	root := h.admin()
	_, aID := h.company(root, "rlsa", "starter")
	_, bID := h.company(root, "rlsb", "starter")
	var n int
	var insertErr error
	err := h.s.tenantTx(context.Background(), aID, func(tx *sql.Tx) error {
		// Deliberately unfiltered: RLS must still hide the other tenant.
		if err := tx.QueryRow("SELECT count(*) FROM companies WHERE id=$1", bID).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("company visible across tenants")
		}
		if err := tx.QueryRow("SELECT count(*) FROM memberships WHERE company_id=$1", bID).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("memberships visible across tenants")
		}
		_, insertErr = tx.Exec("INSERT INTO sites(company_id,id,name) VALUES($1,'injected','x')", bID)
		return insertErr
	})
	if insertErr == nil || !strings.Contains(insertErr.Error(), "row-level security") {
		t.Fatalf("cross-tenant insert must be rejected by RLS, got %v / %v", insertErr, err)
	}
}

// fakeSender records deliveries. Sweep and Dispatch are platform-wide and the
// test database is not reset between runs, so a sender with only set ignores
// (but acknowledges) messages for other tests' recipients.
type fakeSender struct {
	mu   sync.Mutex
	sent []notify.Message
	fail bool
	only string
}

func (f *fakeSender) Send(_ context.Context, m notify.Message) (notify.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return notify.Receipt{}, fmt.Errorf("provider down")
	}
	if f.only != "" && m.To != f.only {
		return notify.Receipt{ProviderID: "other-test"}, nil
	}
	f.sent = append(f.sent, m)
	return notify.Receipt{ProviderID: fmt.Sprint("msg-", len(f.sent)), CostMicros: 30000}, nil
}

// uniquePhone returns an E.164-style number unique to this harness.
func uniquePhone(h *harness) string { return "+2557" + h.sfx[len(h.sfx)-8:] }

func (f *fakeSender) count(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, m := range f.sent {
		if strings.Contains(m.Subject+m.Body, substr) {
			n++
		}
	}
	return n
}

func TestIncidentLifecycleSuppressionAndNotifications(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	root := h.admin()
	c, cid := h.company(root, "life", "professional")
	agentID, agent := h.enrollAgent(c, "main")
	smsTo, emailTo := uniquePhone(h), "boss-"+h.sfx+"@example.test"
	c.must("POST", "/v1/recipients", map[string]any{"channel": "sms", "address": smsTo, "level": 1, "min_severity": "minor"})
	c.must("POST", "/v1/recipients", map[string]any{"channel": "email", "address": emailTo, "level": 2})
	email, sms := &fakeSender{only: emailTo}, &fakeSender{only: smsTo}
	senders := map[string]notify.Sender{"email": email, "sms": sms}
	step := func() {
		t.Helper()
		if err := h.s.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if err := h.s.Dispatch(ctx, senders, 5000); err != nil {
			t.Fatal(err)
		}
	}
	agent.send(ev(1, "nvr", "nvr", "", "connectivity", "PASS"),
		ev(2, "cam1", "camera", "nvr", "connectivity", "PASS"),
		ev(3, "cam2", "camera", "nvr", "connectivity", "PASS"))

	// NVR down plus dependent cameras: one NVR alert, cameras suppressed.
	agent.send(ev(4, "nvr", "nvr", "", "connectivity", "FAIL"), ev(5, "cam1", "camera", "nvr", "connectivity", "FAIL"))
	if st, _ := h.incident(agentID, "cam1", "connectivity"); st != "suspected" {
		t.Fatal("expected suspected before sweep, got", st)
	}
	step()
	if st, _ := h.incident(agentID, "nvr", "connectivity"); st != "confirmed" {
		t.Fatal("NVR incident not confirmed:", st)
	}
	if st, sup := h.incident(agentID, "cam1", "connectivity"); st != "suspected" || !sup {
		t.Fatal("camera behind failed NVR must be suppressed:", st, sup)
	}
	if sms.count("Dev nvr") != 1 || sms.count("Dev cam1") != 0 {
		t.Fatalf("notification flood control failed: %+v", sms.sent)
	}
	// NVR recovers, camera still down: camera alert is released.
	agent.send(ev(6, "nvr", "nvr", "", "connectivity", "PASS"))
	step()
	if st, _ := h.incident(agentID, "cam1", "connectivity"); st != "confirmed" {
		t.Fatal("independent camera fault must confirm after parent recovery:", st)
	}
	if sms.count("Dev cam1") != 1 {
		t.Fatal("camera alert not sent")
	}
	// Recovery hold then resolution with a recovery notification.
	agent.send(ev(7, "cam1", "camera", "nvr", "connectivity", "PASS"))
	if st, _ := h.incident(agentID, "cam1", "connectivity"); st != "recovering" {
		t.Fatal("expected recovering:", st)
	}
	h.s.DB.Exec("UPDATE incidents SET recovering_at=now()-interval '1 hour' WHERE agent_id=$1 AND state='recovering'", agentID)
	step()
	if st, _ := h.incident(agentID, "cam1", "connectivity"); st != "resolved" {
		t.Fatal("expected resolved:", st)
	}
	if sms.count("RECOVERED") < 1 {
		t.Fatal("recovery notification missing")
	}
	// Transient fault that clears before confirmation never alerts.
	h.s.policies.ConfirmAfterSeconds["major"] = 3600
	before := len(sms.sent)
	agent.send(ev(8, "cam2", "camera", "nvr", "connectivity", "FAIL"))
	step()
	agent.send(ev(9, "cam2", "camera", "nvr", "connectivity", "PASS"))
	step()
	if st, _ := h.incident(agentID, "cam2", "connectivity"); st != "resolved" || len(sms.sent) != before {
		t.Fatal("transient fault should resolve silently", st)
	}
	h.s.policies.ConfirmAfterSeconds["major"] = 0
	// Replayed (already acknowledged) events are ignored.
	agent.send(ev(4, "nvr", "nvr", "", "connectivity", "FAIL"))
	if st, _ := h.incident(agentID, "nvr", "connectivity"); st != "resolved" && st != "recovering" {
		t.Fatal("replayed event reopened incident:", st)
	}
	// Escalation: unacknowledged incident reaches level 2 (email).
	agent.send(ev(10, "cam2", "camera", "nvr", "connectivity", "FAIL"))
	step()
	h.s.DB.Exec("UPDATE incidents SET confirmed_at=now()-interval '20 minutes' WHERE agent_id=$1 AND device_id='cam2' AND resolved_at IS NULL", agentID)
	step()
	if email.count("ESCALATION L2") != 1 {
		t.Fatalf("escalation email missing: %+v", email.sent)
	}
	// Acknowledge and assign through the API.
	var incID int64
	h.s.DB.QueryRow("SELECT id FROM incidents WHERE agent_id=$1 AND device_id='cam2' AND resolved_at IS NULL", agentID).Scan(&incID)
	users := c.must("GET", "/v1/users", nil)["items"].([]any)
	uid := users[0].(map[string]any)["id"].(string)
	c.must("POST", fmt.Sprintf("/v1/incidents/%d/actions", incID), map[string]string{"action": "assign", "assignee_id": uid})
	c.must("POST", fmt.Sprintf("/v1/incidents/%d/actions", incID), map[string]string{"action": "resolve", "note": "Replaced PoE switch"})
	detail := c.must("GET", fmt.Sprintf("/v1/incidents/%d", incID), nil)
	if detail["state"] != "resolved" || len(detail["events"].([]any)) < 4 {
		t.Fatalf("incident history incomplete: %+v", detail)
	}
	// Site unreachable after heartbeat loss, resolved by the next heartbeat.
	h.s.DB.Exec("UPDATE agents SET last_seen=now()-interval '10 minutes' WHERE id=$1", agentID)
	step()
	if st, _ := h.incident(agentID, "@agent", "heartbeat"); st != "confirmed" {
		t.Fatal("site unreachable incident missing:", st)
	}
	agent.must("POST", "/v1/agent/heartbeat", nil)
	if st, _ := h.incident(agentID, "@agent", "heartbeat"); st != "resolved" {
		t.Fatal("heartbeat recovery not resolved:", st)
	}
	// Usage and cost tracking.
	sub := c.must("GET", "/v1/subscription", nil)
	if sub["usage"].(map[string]any)["sms_this_month"].(float64) < 2 {
		t.Fatalf("sms usage not tracked: %+v", sub)
	}
	dash := c.must("GET", "/v1/dashboard", nil)
	if dash["summary"].(map[string]any)["cameras_total"].(float64) != 2 || len(dash["trend"].([]any)) != 30 {
		t.Fatalf("dashboard summary: %+v", dash["summary"])
	}
	for _, f := range []string{"csv", "xlsx", "pdf"} {
		code, _, raw := c.do("GET", "/v1/reports/downtime?format="+f, nil)
		if code != 200 || len(raw) < 50 {
			t.Fatalf("report %s: %d", f, code)
		}
	}
	_ = cid
}

func TestAgentRotationRevocationAndSuspension(t *testing.T) {
	h := newHarness(t)
	root := h.admin()
	c, cid := h.company(root, "agents", "starter")
	agentID, agent := h.enrollAgent(c, "s1")
	old := agent.bearer
	h.s.DB.Exec("UPDATE agents SET rotate_requested=true WHERE id=$1", agentID)
	if hb := agent.must("POST", "/v1/agent/heartbeat", nil); hb["rotate"] != true {
		t.Fatal("rotation not requested")
	}
	newTok := agent.must("POST", "/v1/agent/rotate", nil)["token"].(string)
	agent.must("POST", "/v1/agent/heartbeat", nil) // old token still valid before new is used
	agent.bearer = newTok
	agent.must("POST", "/v1/agent/heartbeat", nil)
	if code, _, _ := (&client{h: h, bearer: old}).do("POST", "/v1/agent/heartbeat", nil); code != 401 {
		t.Fatal("old token valid after new token used")
	}
	// Suspension: customer is notified; agent is told to buffer locally.
	root.must("POST", "/v1/admin/companies/"+cid+"/status", map[string]string{"status": "suspended", "reason": "unpaid"})
	if code, out, _ := agent.do("POST", "/v1/agent/events", []model.Event{ev(1, "c", "camera", "", "connectivity", "PASS")}); code != 403 || out["error"] != "suspended" {
		t.Fatal("suspended company accepted events", code)
	}
	var notices int
	h.s.DB.QueryRow("SELECT count(*) FROM notifications WHERE company_id=$1 AND event='account'", cid).Scan(&notices)
	if notices == 0 {
		t.Fatal("customer not notified of suspension")
	}
	root.must("POST", "/v1/admin/companies/"+cid+"/status", map[string]string{"status": "active", "reason": "paid"})
	c.must("POST", "/v1/agents/"+agentID+"/revoke", map[string]string{"reason": "PC replaced"})
	if code, _, _ := agent.do("POST", "/v1/agent/heartbeat", nil); code != 401 {
		t.Fatal("revoked agent accepted")
	}
}

func TestSubscriptionLimitsAndSupportAccess(t *testing.T) {
	h := newHarness(t)
	root := h.admin()
	c, cid := h.company(root, "limits", "starter") // starter: 1 site, 64 cameras, no reports
	_, agent := h.enrollAgent(c, "only")
	if code, out, _ := c.do("POST", "/v1/sites", map[string]string{"id": "second", "name": "Second"}); code != 409 || out["error"] != "limit_exceeded" {
		t.Fatal("site limit not enforced", code)
	}
	if code, _, _ := c.do("GET", "/v1/reports/downtime", nil); code != 409 {
		t.Fatal("report entitlement not enforced")
	}
	var evs []model.Event
	for i := 1; i <= 66; i++ {
		evs = append(evs, ev(int64(i), fmt.Sprintf("cam%02d", i), "camera", "", "connectivity", "FAIL"))
		if len(evs) == 33 || i == 66 {
			agent.send(evs...)
			evs = nil
		}
	}
	var unlicensed, incidents int
	h.s.DB.QueryRow("SELECT count(*) FROM devices WHERE company_id=$1 AND NOT licensed", cid).Scan(&unlicensed)
	h.s.DB.QueryRow("SELECT count(*) FROM incidents WHERE company_id=$1", cid).Scan(&incidents)
	if unlicensed != 2 || incidents != 64 {
		t.Fatalf("camera limit: unlicensed=%d incidents=%d", unlicensed, incidents)
	}
	// Support access requires a customer grant, is read-only and audited.
	if code, _, _ := root.do("POST", "/v1/admin/companies/"+cid+"/access", nil); code != 403 {
		t.Fatal("support access without grant")
	}
	c.must("POST", "/v1/support-grants", map[string]any{"hours": 2, "reason": "ticket 42"})
	root.must("POST", "/v1/admin/companies/"+cid+"/access", nil)
	root.must("GET", "/v1/devices", nil)
	if code, _, _ := root.do("POST", "/v1/maintenance", map[string]any{"starts_at": time.Now(), "ends_at": time.Now().Add(time.Hour), "reason": "x"}); code != 403 {
		t.Fatal("support access must be read-only")
	}
	var audited int
	h.s.DB.QueryRow("SELECT count(*) FROM audit_log WHERE company_id=$1 AND action='support.view'", cid).Scan(&audited)
	if audited == 0 {
		t.Fatal("support access not audited")
	}
	if _, err := h.s.DB.Exec("UPDATE audit_log SET action='tampered' WHERE company_id=$1", cid); err == nil {
		t.Fatal("audit log must be append-only")
	}
}

func TestMetadataValidationAndActivation(t *testing.T) {
	h := newHarness(t)
	root := h.admin()
	if code, _, _ := root.do("POST", "/v1/admin/metadata/policies", map[string]any{"body": map[string]any{"version": 2}}); code != 400 {
		t.Fatal("invalid policy accepted")
	}
	pol := h.s.Policies()
	pol.Version = 99
	pol.RecoveryHoldSeconds = 61
	out := root.must("POST", "/v1/admin/metadata/policies", map[string]any{"body": pol})
	v := int(out["version"].(float64))
	root.must("POST", fmt.Sprintf("/v1/admin/metadata/policies/%d/activate", v), nil)
	if h.s.Policies().RecoveryHoldSeconds != 61 {
		t.Fatal("activated policy not loaded")
	}
	// Restore the default so other tests keep their expectations.
	def := h.s.Policies()
	def.RecoveryHoldSeconds = 60
	out = root.must("POST", "/v1/admin/metadata/policies", map[string]any{"body": def})
	root.must("POST", fmt.Sprintf("/v1/admin/metadata/policies/%d/activate", int(out["version"].(float64))), nil)
}

// An NVR outage must raise one incident, not one per ISAPI check: a suspected
// disk/channel incident on a device whose own connectivity is FAIL is held
// suppressed, and resolves silently when the device returns healthy.
func TestOwnConnectivityOutageSuppressesSameDeviceChecks(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	root := h.admin()
	c, _ := h.company(root, "selfdown", "professional")
	agentID, agent := h.enrollAgent(c, "main")
	smsTo := uniquePhone(h)
	c.must("POST", "/v1/recipients", map[string]any{"channel": "sms", "address": smsTo, "level": 1, "min_severity": "info"})
	sms := &fakeSender{only: smsTo}
	senders := map[string]notify.Sender{"sms": sms, "email": &fakeSender{only: "none"}}
	step := func() {
		t.Helper()
		if err := h.s.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if err := h.s.Dispatch(ctx, senders, 5000); err != nil {
			t.Fatal(err)
		}
	}
	agent.send(ev(1, "nvr", "nvr", "", "connectivity", "PASS"), ev(2, "nvr", "nvr", "", "disk-health", "PASS"))
	// ISAPI raced ahead of the TCP check: disk FAIL arrives, then connectivity FAIL.
	agent.send(ev(3, "nvr", "nvr", "", "disk-health", "FAIL"), ev(4, "nvr", "nvr", "", "connectivity", "FAIL"))
	step()
	if st, _ := h.incident(agentID, "nvr", "connectivity"); st != "confirmed" {
		t.Fatal("connectivity incident not confirmed:", st)
	}
	if st, sup := h.incident(agentID, "nvr", "disk-health"); st != "suspected" || !sup {
		t.Fatal("disk incident during own outage must stay suppressed:", st, sup)
	}
	if sms.count("disk") != 0 || sms.count("Dev nvr") != 1 {
		t.Fatalf("one outage must send one alert: %+v", sms.sent)
	}
	// Device returns and the disk is fine: the held incident resolves silently.
	agent.send(ev(5, "nvr", "nvr", "", "connectivity", "PASS"), ev(6, "nvr", "nvr", "", "disk-health", "PASS"))
	step()
	if st, _ := h.incident(agentID, "nvr", "disk-health"); st != "resolved" {
		t.Fatal("suppressed disk incident must resolve:", st)
	}
	// A disk FAIL while the NVR is reachable is a genuine fault and confirms.
	agent.send(ev(7, "nvr", "nvr", "", "disk-health", "FAIL"))
	step()
	if st, sup := h.incident(agentID, "nvr", "disk-health"); st != "confirmed" || sup {
		t.Fatal("genuine disk fault must confirm:", st, sup)
	}
}

// Health must never be claimed from reachability alone, but a capability the
// device lacks (NOT_SUPPORTED) must not keep a verified device out of healthy.
func TestDeviceHealthNeedsMoreThanConnectivity(t *testing.T) {
	h := newHarness(t)
	root := h.admin()
	c, _ := h.company(root, "health", "professional")
	_, agent := h.enrollAgent(c, "main")
	agent.send(
		// Verified by channel status and recording search; video-loss unsupported.
		ev(1, "cam-ok", "camera", "", "connectivity", "PASS"),
		ev(2, "cam-ok", "camera", "", "recording", "PASS"),
		ev(3, "cam-ok", "camera", "", "video-loss", "NOT_SUPPORTED"),
		// Only reachable: recording cannot be checked on this device.
		ev(4, "cam-tcp", "camera", "", "connectivity", "PASS"),
		ev(5, "cam-tcp", "camera", "", "recording", "NOT_SUPPORTED"),
		// Authentication problem: UNKNOWN is never healthy.
		ev(6, "cam-auth", "camera", "", "connectivity", "PASS"),
		ev(7, "cam-auth", "camera", "", "recording", "UNKNOWN"),
	)
	got := map[string]string{}
	for _, it := range c.must("GET", "/v1/devices", nil)["items"].([]any) {
		m := it.(map[string]any)
		got[m["device_id"].(string)] = m["health"].(string)
	}
	want := map[string]string{"cam-ok": "healthy", "cam-tcp": "unverified", "cam-auth": "unverified"}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: health %q, want %q", id, got[id], w)
		}
	}
}
