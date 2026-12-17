// Package cloud is the multi-tenant Venus Guard API, incident engine and
// notification worker.
package cloud

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
)

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.DB.PingContext(r.Context()) != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		reply(w, map[string]bool{"ok": true})
	})

	// Agent protocol.
	m.HandleFunc("POST /v1/agent/enroll", s.enroll)
	m.HandleFunc("POST /v1/agent/heartbeat", s.agentHandler(s.heartbeat))
	m.HandleFunc("POST /v1/agent/events", s.agentHandler(s.events))
	m.HandleFunc("POST /v1/agent/rotate", s.agentHandler(s.rotateToken))
	m.HandleFunc("GET /v1/agent/update", s.agentHandler(s.agentUpdate))

	// Provider callbacks.
	m.HandleFunc("POST /v1/providers/sms/receipt", s.smsReceipt)

	// Session.
	m.HandleFunc("POST /v1/auth/login", s.login)
	m.HandleFunc("POST /v1/auth/logout", s.logout)
	m.HandleFunc("GET /v1/me", s.me)
	m.HandleFunc("POST /v1/auth/switch", s.switchCompany)
	m.HandleFunc("POST /v1/auth/password", s.changePassword)

	// Company scope.
	t := s.tenant
	m.HandleFunc("GET /v1/dashboard", t("dashboard.view", s.dashboard))
	m.HandleFunc("GET /v1/sites", t("sites.view", s.listSites))
	m.HandleFunc("POST /v1/sites", t("sites.manage", s.createSite))
	m.HandleFunc("PATCH /v1/sites/{id}", t("sites.manage", s.updateSite))
	m.HandleFunc("GET /v1/agents", t("agents.view", s.listAgents))
	m.HandleFunc("POST /v1/agents/enrollment", t("agents.manage", s.createEnrollment))
	m.HandleFunc("POST /v1/agents/{id}/revoke", t("agents.manage", s.revokeAgent))
	m.HandleFunc("GET /v1/devices", t("devices.view", s.listDevices))
	m.HandleFunc("GET /v1/incidents", t("incidents.view", s.listIncidents))
	m.HandleFunc("GET /v1/incidents/{id}", t("incidents.view", s.getIncident))
	m.HandleFunc("POST /v1/incidents/{id}/actions", t("incidents.manage", s.incidentAction))
	m.HandleFunc("GET /v1/maintenance", t("maintenance.view", s.listMaintenance))
	m.HandleFunc("POST /v1/maintenance", t("maintenance.manage", s.createMaintenance))
	m.HandleFunc("DELETE /v1/maintenance/{id}", t("maintenance.manage", s.deleteMaintenance))
	m.HandleFunc("GET /v1/recipients", t("notifications.manage", s.listRecipients))
	m.HandleFunc("POST /v1/recipients", t("notifications.manage", s.createRecipient))
	m.HandleFunc("DELETE /v1/recipients/{id}", t("notifications.manage", s.deleteRecipient))
	m.HandleFunc("GET /v1/notifications", t("notifications.view", s.listNotifications))
	m.HandleFunc("GET /v1/inbox", t("dashboard.view", s.listInbox))
	m.HandleFunc("POST /v1/inbox/{id}/read", t("dashboard.view", s.readInbox))
	m.HandleFunc("GET /v1/users", t("users.view", s.listUsers))
	m.HandleFunc("POST /v1/users", t("users.manage", s.inviteUser))
	m.HandleFunc("PATCH /v1/users/{id}", t("users.manage", s.updateUser))
	m.HandleFunc("GET /v1/roles", t("users.view", s.listRoles))
	m.HandleFunc("POST /v1/roles", t("roles.manage", s.createRole))
	m.HandleFunc("PUT /v1/roles/{id}", t("roles.manage", s.updateRole))
	m.HandleFunc("GET /v1/audit", t("audit.view", s.listAudit))
	m.HandleFunc("GET /v1/subscription", t("subscription.view", s.subscription))
	m.HandleFunc("GET /v1/reports/{kind}", t("reports.view", s.report))
	m.HandleFunc("GET /v1/support-grants", t("company.manage", s.listGrants))
	m.HandleFunc("POST /v1/support-grants", t("company.manage", s.createGrant))
	m.HandleFunc("DELETE /v1/support-grants/{id}", t("company.manage", s.revokeGrant))
	m.HandleFunc("PUT /v1/company/branding", t("company.manage", s.updateBranding))
	m.HandleFunc("GET /v1/company/settings", t("company.manage", s.getSettings))
	m.HandleFunc("PUT /v1/company/settings", t("company.manage", s.updateSettings))

	// Platform administration.
	a := s.admin
	m.HandleFunc("GET /v1/admin/overview", a(s.adminOverview))
	m.HandleFunc("GET /v1/admin/companies", a(s.adminCompanies))
	m.HandleFunc("POST /v1/admin/companies", a(s.adminCreateCompany))
	m.HandleFunc("POST /v1/admin/companies/{id}/status", a(s.adminCompanyStatus))
	m.HandleFunc("PUT /v1/admin/companies/{id}/package", a(s.adminCompanyPackage))
	m.HandleFunc("POST /v1/admin/companies/{id}/access", a(s.adminAccess))
	m.HandleFunc("GET /v1/admin/packages", a(s.adminPackages))
	m.HandleFunc("POST /v1/admin/packages", a(s.adminUpsertPackage))
	m.HandleFunc("GET /v1/admin/agents", a(s.adminAgents))
	m.HandleFunc("POST /v1/admin/agents/{id}/revoke", a(s.adminRevokeAgent))
	m.HandleFunc("GET /v1/admin/usage", a(s.adminUsage))
	m.HandleFunc("GET /v1/admin/audit", a(s.adminAudit))
	m.HandleFunc("GET /v1/admin/tickets", a(s.adminTickets))
	m.HandleFunc("POST /v1/admin/tickets", a(s.adminCreateTicket))
	m.HandleFunc("PATCH /v1/admin/tickets/{id}", a(s.adminUpdateTicket))
	m.HandleFunc("GET /v1/admin/metadata/{kind}", a(s.adminMetadata))
	m.HandleFunc("POST /v1/admin/metadata/{kind}", a(s.adminCreateMetadata))
	m.HandleFunc("POST /v1/admin/metadata/{kind}/{version}/activate", a(s.adminActivateMetadata))
	m.HandleFunc("GET /v1/admin/releases", a(s.adminReleases))
	m.HandleFunc("POST /v1/admin/releases", a(s.adminCreateRelease))
	return securityHeaders(m)
}

// Bootstrap provisions a development company, site and already-enrolled
// agent from the environment (v0.1 compatibility). Production onboarding uses
// the platform admin API and enrollment codes.
func (s *Server) Bootstrap(ctx context.Context, company, site, agent, viewer, token, email, phone string) error {
	if len(viewer) < 32 || len(token) < 32 || viewer == token || company == "" || site == "" || agent == "" {
		return errors.New("bootstrap requires IDs and distinct tokens >=32 chars")
	}
	return s.platformTx(ctx, func(tx *sql.Tx) error {
		qs := []struct {
			q string
			a []any
		}{
			{"INSERT INTO companies(id,name,viewer_hash) VALUES($1,$1,$2) ON CONFLICT(id) DO NOTHING", []any{company, Hash(viewer)}},
			{"INSERT INTO sites(company_id,id,name) VALUES($1,$2,$2) ON CONFLICT DO NOTHING", []any{company, site}},
			{"INSERT INTO agents(id,company_id,site_id,token_hash,status,last_seen) VALUES($1,$2,$3,$4,'active',now()) ON CONFLICT(id) DO NOTHING", []any{agent, company, site, Hash(token)}},
		}
		for _, x := range qs {
			if _, err := tx.ExecContext(ctx, x.q, x.a...); err != nil {
				return err
			}
		}
		var companyOK, agentOK bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM companies WHERE id=$1 AND viewer_hash=$2),
			EXISTS(SELECT 1 FROM agents WHERE id=$3 AND company_id=$1 AND site_id=$4 AND token_hash=$5)`,
			company, Hash(viewer), agent, site, Hash(token)).Scan(&companyOK, &agentOK); err != nil {
			return err
		}
		if !companyOK || !agentOK {
			return errors.New("bootstrap existing identity mismatch")
		}
		for ch, addr := range map[string]string{"email": email, "sms": phone} {
			if addr != "" {
				if _, err := tx.ExecContext(ctx, "INSERT INTO recipients(company_id,channel,address) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", company, ch, addr); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
