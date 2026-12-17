package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/meta"
	"github.com/Venusystem/venus-guard/internal/notify"
)

func severityRank(s string) int {
	for i, x := range meta.Severities {
		if x == s {
			return len(meta.Severities) - i
		}
	}
	return 0
}

func companyLimits(ctx context.Context, tx *sql.Tx, company string) (meta.Limits, error) {
	var raw []byte
	var l meta.Limits
	err := tx.QueryRowContext(ctx, `SELECT p.limits FROM companies c JOIN packages p ON p.id=c.package_id WHERE c.id=$1`, company).Scan(&raw)
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal(raw, &l)
}

// escalationSteps returns the company override or the platform policy.
func (s *Server) escalationSteps(ctx context.Context, tx *sql.Tx, company string) []meta.EscalationStep {
	var raw []byte
	if tx.QueryRowContext(ctx, "SELECT settings->'escalation' FROM companies WHERE id=$1", company).Scan(&raw) == nil && len(raw) > 0 && string(raw) != "null" {
		var steps []meta.EscalationStep
		if json.Unmarshal(raw, &steps) == nil && meta.ValidateEscalation(steps) == nil {
			return steps
		}
	}
	return s.Policies().Escalation
}

type incidentInfo struct {
	ID                                int64
	Company, Site, Device, Check, Sev string
	Started                           time.Time
	Resolved                          sql.NullTime
}

func loadIncident(ctx context.Context, tx *sql.Tx, id int64) (incidentInfo, error) {
	var i incidentInfo
	err := tx.QueryRowContext(ctx, `SELECT i.id,i.company_id,COALESCE(st.name,a.site_id),i.name,i.check_id,i.severity,i.started_at,i.resolved_at
		FROM incidents i JOIN agents a ON a.id=i.agent_id LEFT JOIN sites st ON st.company_id=a.company_id AND st.id=a.site_id
		WHERE i.id=$1`, id).Scan(&i.ID, &i.Company, &i.Site, &i.Device, &i.Check, &i.Sev, &i.Started, &i.Resolved)
	return i, err
}

func (i incidentInfo) vars() map[string]string {
	v := map[string]string{"site": i.Site, "device": i.Device, "check": i.Check, "severity": strings.ToUpper(i.Sev),
		"started": i.Started.UTC().Format("2006-01-02 15:04:05 UTC"), "incident": fmt.Sprint(i.ID)}
	if i.Resolved.Valid {
		v["resolved"] = i.Resolved.Time.UTC().Format("2006-01-02 15:04:05 UTC")
		v["downtime"] = i.Resolved.Time.Sub(i.Started).Round(time.Second).String()
	}
	return v
}

func (s *Server) render(kind string, vars map[string]string) (string, string) {
	t := s.Policies().Templates[kind]
	return meta.Render(t.Subject, vars), meta.Render(t.Body, vars)
}

// enqueueIncident queues an alert for recipients at the given escalation
// level whose minimum severity is met. Dedupe keys make this idempotent.
func (s *Server) enqueueIncident(ctx context.Context, tx *sql.Tx, company string, id int64, event string, level int) error {
	inc, err := loadIncident(ctx, tx, id)
	if err != nil {
		return err
	}
	vars := inc.vars()
	vars["level"] = fmt.Sprint(level)
	subject, body := s.render(event, vars)
	rows, err := tx.QueryContext(ctx, "SELECT id,channel,address,min_severity FROM recipients WHERE company_id=$1 AND level=$2", company, level)
	if err != nil {
		return err
	}
	type rcpt struct {
		id                   int64
		channel, addr, minSv string
	}
	var list []rcpt
	for rows.Next() {
		var r rcpt
		if err = rows.Scan(&r.id, &r.channel, &r.addr, &r.minSv); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	rows.Close()
	for _, r := range list {
		if severityRank(inc.Sev) < severityRank(r.minSv) {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO notifications(company_id,incident_id,event,channel,address,subject,body,dedupe_key)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
			company, id, event, r.channel, r.addr, subject, body, fmt.Sprintf("inc:%d:%s:%d", id, event, r.id)); err != nil {
			return err
		}
	}
	return nil
}

// enqueueRecovered notifies everyone who was told about the incident.
func (s *Server) enqueueRecovered(ctx context.Context, tx *sql.Tx, company string, id int64) error {
	inc, err := loadIncident(ctx, tx, id)
	if err != nil {
		return err
	}
	subject, body := s.render("recovered", inc.vars())
	_, err = tx.ExecContext(ctx, `INSERT INTO notifications(company_id,incident_id,event,channel,address,subject,body,dedupe_key)
		SELECT DISTINCT company_id,incident_id,'recovered',channel,address,$2,$3,'inc:'||incident_id||':recovered:'||channel||':'||address
		FROM notifications WHERE incident_id=$1 AND event IN ('opened','escalation') AND status IN ('sent','delivered')
		ON CONFLICT DO NOTHING`, id, subject, body)
	return err
}

// accountNotice sends a once-per-key message to level-1 recipients (all
// channels) and to company administrators' in-app inbox.
func (s *Server) accountNotice(ctx context.Context, tx *sql.Tx, company, key, message string) error {
	subject, body := s.render("account", map[string]string{"summary": message})
	if _, err := tx.ExecContext(ctx, `INSERT INTO notifications(company_id,event,channel,address,subject,body,dedupe_key)
		SELECT company_id,'account',channel,address,$2,$3,$4||':'||id FROM recipients WHERE company_id=$1 AND level=1
		ON CONFLICT DO NOTHING`, company, subject, body, key); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO inbox_items(company_id,user_id,title,body)
		SELECT m.company_id,m.user_id,$2,$3 FROM memberships m WHERE m.company_id=$1 AND m.status='active' AND m.role_id='company_admin'
		AND NOT EXISTS(SELECT 1 FROM inbox_items x WHERE x.company_id=m.company_id AND x.user_id=m.user_id AND x.title=$2 AND x.body=$3)`,
		company, subject, body)
	return err
}

// Sweep advances incident lifecycles: stale heartbeats, confirmation with
// suppression, maintenance, recovery hold, escalation and grace expiry.
func (s *Server) Sweep(ctx context.Context) error {
	pol := s.Policies()
	stale := fmt.Sprintf("%d seconds", pol.HeartbeatStaleSeconds)
	return s.platformTx(ctx, func(tx *sql.Tx) error {
		// 1. Site unreachable: agents that stopped sending heartbeats.
		rows, err := tx.QueryContext(ctx, `SELECT a.id,a.company_id,COALESCE(st.name,a.site_id) FROM agents a
			JOIN companies c ON c.id=a.company_id LEFT JOIN sites st ON st.company_id=a.company_id AND st.id=a.site_id
			WHERE a.status='active' AND c.status<>'suspended' AND a.last_seen < now()-$1::interval
			AND NOT EXISTS(SELECT 1 FROM incidents i WHERE i.agent_id=a.id AND i.device_id='@agent' AND i.resolved_at IS NULL)
			FOR UPDATE OF a`, stale)
		if err != nil {
			return err
		}
		type staleAgent struct{ id, company, site string }
		var agents []staleAgent
		for rows.Next() {
			var a staleAgent
			if err = rows.Scan(&a.id, &a.company, &a.site); err != nil {
				rows.Close()
				return err
			}
			agents = append(agents, a)
		}
		rows.Close()
		for _, a := range agents {
			if err = s.openIncident(ctx, tx, a.company, a.id, "@agent", "heartbeat", "", "Site "+a.site+" unreachable (no heartbeat)", time.Now().UTC(), true); err != nil {
				return err
			}
		}
		// 2. Confirm, suppress or park suspected incidents.
		if err = s.confirmSuspected(ctx, tx, stale); err != nil {
			return err
		}
		// 3. Leave maintenance automatically when the window that caused it ends.
		if err = s.endMaintenance(ctx, tx); err != nil {
			return err
		}
		// 4. Recovery hold elapsed.
		if err = s.finishRecovery(ctx, tx); err != nil {
			return err
		}
		// 5. Escalate unacknowledged incidents.
		if err = s.escalate(ctx, tx); err != nil {
			return err
		}
		// 6. Grace periods that ran out.
		return s.expireGrace(ctx, tx)
	})
}

func (s *Server) confirmSuspected(ctx context.Context, tx *sql.Tx, stale string) error {
	pol := s.Policies()
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.company_id,i.severity,i.device_id,
		(a.last_seen < now()-$1::interval) AS agent_stale,
		EXISTS(SELECT 1 FROM devices d JOIN device_health p ON p.agent_id=d.agent_id AND p.device_id=d.parent_id
			AND p.check_id='connectivity' AND p.status='FAIL' WHERE d.agent_id=i.agent_id AND d.device_id=i.device_id AND d.parent_id<>'')
		OR (i.check_id<>'connectivity' AND EXISTS(SELECT 1 FROM devices d JOIN device_health h ON h.agent_id=d.agent_id AND h.device_id=d.device_id
			AND h.check_id='connectivity' AND h.status='FAIL' WHERE d.agent_id=i.agent_id AND d.device_id=i.device_id AND d.parent_id='')) AS parent_down,
		EXISTS(SELECT 1 FROM maintenance_windows m WHERE m.company_id=i.company_id AND now() BETWEEN m.starts_at AND m.ends_at
			AND (m.device_id IS NULL OR m.device_id=i.device_id) AND (m.site_id IS NULL OR m.site_id=a.site_id)) AS in_maintenance,
		EXTRACT(EPOCH FROM now()-i.started_at)::bigint
		FROM incidents i JOIN agents a ON a.id=i.agent_id WHERE i.state='suspected' FOR UPDATE OF i SKIP LOCKED`, stale)
	if err != nil {
		return err
	}
	type cand struct {
		id                          int64
		company, sev, device        string
		agentStale, parentDown, mnt bool
		age                         int64
	}
	var list []cand
	for rows.Next() {
		var c cand
		if err = rows.Scan(&c.id, &c.company, &c.sev, &c.device, &c.agentStale, &c.parentDown, &c.mnt, &c.age); err != nil {
			rows.Close()
			return err
		}
		list = append(list, c)
	}
	rows.Close()
	for _, c := range list {
		switch {
		case c.mnt:
			if _, err = tx.ExecContext(ctx, "UPDATE incidents SET state='maintenance',suppressed=false WHERE id=$1", c.id); err != nil {
				return err
			}
			err = s.recordEvent(ctx, tx, c.company, c.id, "system", "maintenance", "suspected", "maintenance", "Scheduled maintenance window")
		case c.device != "@agent" && (c.agentStale || c.parentDown):
			// Dependent alert: hold it while the site, the parent NVR or the
			// device's own connectivity is down; that outage has its own incident.
			_, err = tx.ExecContext(ctx, "UPDATE incidents SET suppressed=true WHERE id=$1 AND NOT suppressed", c.id)
		case c.age >= int64(pol.ConfirmAfterSeconds[c.sev]):
			if _, err = tx.ExecContext(ctx, "UPDATE incidents SET state='confirmed',confirmed_at=now(),suppressed=false,escalation_level=1 WHERE id=$1", c.id); err != nil {
				return err
			}
			if err = s.recordEvent(ctx, tx, c.company, c.id, "system", "confirmed", "suspected", "confirmed", ""); err != nil {
				return err
			}
			err = s.enqueueIncident(ctx, tx, c.company, c.id, "opened", 1)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) endMaintenance(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.company_id FROM incidents i JOIN agents a ON a.id=i.agent_id
		WHERE i.state='maintenance'
		AND NOT EXISTS(SELECT 1 FROM incident_events e WHERE e.incident_id=i.id AND e.to_state='maintenance' AND e.actor<>'system')
		AND NOT EXISTS(SELECT 1 FROM maintenance_windows m WHERE m.company_id=i.company_id AND now() BETWEEN m.starts_at AND m.ends_at
			AND (m.device_id IS NULL OR m.device_id=i.device_id) AND (m.site_id IS NULL OR m.site_id=a.site_id))
		FOR UPDATE OF i SKIP LOCKED`)
	if err != nil {
		return err
	}
	ids, companies, err := scanIDCompany(rows)
	if err != nil {
		return err
	}
	for k, id := range ids {
		// Still failing after maintenance: treat as a fresh suspected fault.
		if _, err = tx.ExecContext(ctx, "UPDATE incidents SET state='suspected',started_at=now() WHERE id=$1", id); err != nil {
			return err
		}
		if err = s.recordEvent(ctx, tx, companies[k], id, "system", "maintenance_ended", "maintenance", "suspected", ""); err != nil {
			return err
		}
	}
	return nil
}

func scanIDCompany(rows *sql.Rows) ([]int64, []string, error) {
	defer rows.Close()
	var ids []int64
	var companies []string
	for rows.Next() {
		var id int64
		var c string
		if err := rows.Scan(&id, &c); err != nil {
			return nil, nil, err
		}
		ids, companies = append(ids, id), append(companies, c)
	}
	return ids, companies, rows.Err()
}

func (s *Server) finishRecovery(ctx context.Context, tx *sql.Tx) error {
	hold := fmt.Sprintf("%d seconds", s.Policies().RecoveryHoldSeconds)
	rows, err := tx.QueryContext(ctx, `SELECT id,company_id FROM incidents WHERE state='recovering'
		AND recovering_at < now()-$1::interval FOR UPDATE SKIP LOCKED`, hold)
	if err != nil {
		return err
	}
	ids, companies, err := scanIDCompany(rows)
	if err != nil {
		return err
	}
	for k, id := range ids {
		var at time.Time
		if err = tx.QueryRowContext(ctx, "SELECT recovering_at FROM incidents WHERE id=$1", id).Scan(&at); err != nil {
			return err
		}
		if err = s.resolveIncident(ctx, tx, companies[k], id, "recovering", at, "system", "Recovered"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) escalate(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,company_id,escalation_level,EXTRACT(EPOCH FROM now()-confirmed_at)::bigint
		FROM incidents WHERE state='confirmed' AND confirmed_at IS NOT NULL FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return err
	}
	type cand struct {
		id      int64
		company string
		level   int
		age     int64
	}
	var list []cand
	for rows.Next() {
		var c cand
		if err = rows.Scan(&c.id, &c.company, &c.level, &c.age); err != nil {
			rows.Close()
			return err
		}
		list = append(list, c)
	}
	rows.Close()
	for _, c := range list {
		for _, step := range s.escalationSteps(ctx, tx, c.company) {
			if step.Level <= c.level || c.age < int64(step.AfterMinutes*60) {
				continue
			}
			if _, err = tx.ExecContext(ctx, "UPDATE incidents SET escalation_level=$2 WHERE id=$1", c.id, step.Level); err != nil {
				return err
			}
			if err = s.recordEvent(ctx, tx, c.company, c.id, "system", "escalated", "confirmed", "confirmed", fmt.Sprintf("Escalated to level %d", step.Level)); err != nil {
				return err
			}
			if err = s.enqueueIncident(ctx, tx, c.company, c.id, "escalation", step.Level); err != nil {
				return err
			}
			c.level = step.Level
		}
	}
	return nil
}

func (s *Server) expireGrace(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `UPDATE companies SET status='suspended' WHERE status='grace' AND grace_until < now() RETURNING id`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		msg := "Your Venus Guard subscription grace period has ended and the account is suspended. Cloud alerting for your sites is paused; local agents keep buffering. Contact ATOVA Technologies to reactivate."
		if err = s.accountNotice(ctx, tx, id, "suspended:"+time.Now().UTC().Format("2006-01-02"), msg); err != nil {
			return err
		}
		if err = audit(ctx, tx, id, &session{Email: "system"}, "company.suspended", id, map[string]string{"reason": "grace expired"}); err != nil {
			return err
		}
	}
	return nil
}

// Dispatch delivers up to max due notifications, one transaction each.
func (s *Server) Dispatch(ctx context.Context, senders map[string]notify.Sender, max int) error {
	for i := 0; i < max; i++ {
		done, err := s.dispatchOne(ctx, senders)
		if err != nil || done {
			return err
		}
	}
	return nil
}

func (s *Server) dispatchOne(ctx context.Context, senders map[string]notify.Sender) (bool, error) {
	pol := s.Policies()
	var finished bool
	err := s.platformTx(ctx, func(tx *sql.Tx) error {
		var id int64
		var incident sql.NullInt64
		var company, event, channel, addr, subject, body string
		var attempts int
		err := tx.QueryRowContext(ctx, `SELECT id,company_id,incident_id,event,channel,address,subject,body,attempts FROM notifications
			WHERE status='pending' AND available_at<=now() ORDER BY available_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).
			Scan(&id, &company, &incident, &event, &channel, &addr, &subject, &body, &attempts)
		if errors.Is(err, sql.ErrNoRows) {
			finished = true
			return nil
		}
		if err != nil {
			return err
		}
		final := func(status, reason string) error {
			_, err := tx.ExecContext(ctx, "UPDATE notifications SET status=$2,last_error=$3 WHERE id=$1", id, status, reason)
			return err
		}
		if incident.Valid && (event == "opened" || event == "escalation") {
			var open bool
			if err = tx.QueryRowContext(ctx, "SELECT resolved_at IS NULL FROM incidents WHERE id=$1", incident.Int64).Scan(&open); err != nil {
				return err
			}
			if !open {
				return final("cancelled", "incident resolved before delivery")
			}
		}
		if body == "" { // legacy v0.1 rows were rendered at send time
			if incident.Valid {
				inc, err := loadIncident(ctx, tx, incident.Int64)
				if err != nil {
					return err
				}
				subject, body = s.render(event, inc.vars())
			} else {
				return final("failed", "empty message")
			}
		}
		month := time.Now().UTC().Format("2006-01")
		if channel == "in_app" {
			if _, err = tx.ExecContext(ctx, `INSERT INTO inbox_items(company_id,user_id,incident_id,title,body)
				SELECT $1,m.user_id,$2,$3,$4 FROM memberships m WHERE m.company_id=$1 AND m.user_id::text=$5 AND m.status='active'`,
				company, incident, subject, body, addr); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "UPDATE notifications SET status='delivered',sent_at=now(),delivered_at=now(),attempts=attempts+1 WHERE id=$1", id)
			return err
		}
		var sentLastHour int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE company_id=$1 AND channel=$2
			AND sent_at > now()-interval '1 hour'`, company, channel).Scan(&sentLastHour); err != nil {
			return err
		}
		if lim := pol.RateLimits[channel+"_per_hour"]; lim > 0 && sentLastHour >= lim {
			return final("rate_limited", fmt.Sprintf("company %s hourly limit %d reached", channel, lim))
		}
		if channel == "sms" {
			limits, err := companyLimits(ctx, tx, company)
			if err != nil {
				return err
			}
			var used int
			tx.QueryRowContext(ctx, "SELECT COALESCE(sum(count),0) FROM usage_counters WHERE company_id=$1 AND month=$2 AND channel='sms'", company, month).Scan(&used)
			if used >= limits.SMSMonthly {
				if err = s.accountNotice(ctx, tx, company, "sms-quota:"+month,
					fmt.Sprintf("Monthly SMS allowance (%d) is used up; SMS alerts are not being sent until next month. Email and in-app alerts continue.", limits.SMSMonthly)); err != nil {
					return err
				}
				return final("quota_exceeded", "monthly SMS allowance used")
			}
		}
		sender := senders[channel]
		if sender == nil {
			return final("not_configured", channel+" provider not configured")
		}
		sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		rec, sendErr := sender.Send(sendCtx, notify.Message{To: addr, Subject: subject, Body: body})
		cancel()
		if sendErr != nil {
			if attempts >= 4 {
				_, err = tx.ExecContext(ctx, "UPDATE notifications SET status='failed',attempts=attempts+1,last_error=$2 WHERE id=$1", id, limit(sendErr.Error(), 300))
				return err
			}
			// Exponential backoff: 1, 2, 4, 8 minutes. Ambiguous timeouts make delivery at-least-once.
			_, err = tx.ExecContext(ctx, `UPDATE notifications SET attempts=attempts+1,last_error=$2,
				available_at=now()+make_interval(mins => power(2,attempts)::int) WHERE id=$1`, id, limit(sendErr.Error(), 300))
			return err
		}
		cost := rec.CostMicros
		units := 1
		if channel == "sms" {
			units = notify.SMSSegments(body)
			if cost == 0 {
				cost = s.Config.SMSCostMicros * int64(units)
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE notifications SET status='sent',sent_at=now(),attempts=attempts+1,
			provider_message_id=NULLIF($2,''),cost_micros=$3,last_error='' WHERE id=$1`, id, rec.ProviderID, cost); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO usage_counters(company_id,month,channel,count,cost_micros) VALUES($1,$2,$3,$4,$5)
			ON CONFLICT(company_id,month,channel) DO UPDATE SET count=usage_counters.count+excluded.count,cost_micros=usage_counters.cost_micros+excluded.cost_micros`,
			company, month, channel, units, cost)
		return err
	})
	return finished, err
}

// Digest queues the daily (or weekly, on Mondays) health summary after 06:00 UTC.
func (s *Server) Digest(ctx context.Context, now time.Time) error {
	if now.UTC().Hour() < 6 {
		return nil
	}
	day := now.UTC().Format("2006-01-02")
	return s.platformTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id,name,COALESCE(settings->>'digest','daily') FROM companies WHERE status<>'suspended'`)
		if err != nil {
			return err
		}
		type co struct{ id, name, mode string }
		var list []co
		for rows.Next() {
			var c co
			if err = rows.Scan(&c.id, &c.name, &c.mode); err != nil {
				rows.Close()
				return err
			}
			list = append(list, c)
		}
		rows.Close()
		for _, c := range list {
			if c.mode == "off" || (c.mode == "weekly" && now.UTC().Weekday() != time.Monday) {
				continue
			}
			period, window := "daily", "1 day"
			if c.mode == "weekly" {
				period, window = "weekly", "7 days"
			}
			var cams, healthy, faults, openInc, opened, resolved, sites, reachable int
			err = tx.QueryRowContext(ctx, `SELECT
				(SELECT count(*) FROM devices WHERE company_id=$1 AND kind='camera'),
				(SELECT count(*) FROM devices d WHERE d.company_id=$1 AND d.kind='camera' AND NOT EXISTS(SELECT 1 FROM device_health h WHERE h.agent_id=d.agent_id AND h.device_id=d.device_id AND h.status<>'PASS')),
				(SELECT count(DISTINCT (agent_id,device_id)) FROM device_health WHERE company_id=$1 AND status='FAIL'),
				(SELECT count(*) FROM incidents WHERE company_id=$1 AND resolved_at IS NULL),
				(SELECT count(*) FROM incidents WHERE company_id=$1 AND started_at>now()-$2::interval),
				(SELECT count(*) FROM incidents WHERE company_id=$1 AND resolved_at>now()-$2::interval),
				(SELECT count(*) FROM agents WHERE company_id=$1 AND status='active'),
				(SELECT count(*) FROM agents WHERE company_id=$1 AND status='active' AND last_seen>now()-interval '3 minutes')`,
				c.id, window).Scan(&cams, &healthy, &faults, &openInc, &opened, &resolved, &sites, &reachable)
			if err != nil {
				return err
			}
			summary := fmt.Sprintf("%s – %s summary for %s\nSites reachable: %d of %d\nCameras fully healthy: %d of %d\nDevices with faults: %d\nOpen incidents: %d\nIncidents opened: %d, resolved: %d",
				c.name, period, day, reachable, sites, healthy, cams, faults, openInc, opened, resolved)
			subject, body := s.render("digest", map[string]string{"period": period, "summary": summary})
			if _, err = tx.ExecContext(ctx, `INSERT INTO notifications(company_id,event,channel,address,subject,body,dedupe_key)
				SELECT company_id,'digest',channel,address,$2,$3,'digest:'||$4||':'||id FROM recipients
				WHERE company_id=$1 AND level=1 AND channel IN ('email','in_app') ON CONFLICT DO NOTHING`, c.id, subject, body, day); err != nil {
				return err
			}
		}
		return nil
	})
}

// Retention removes resolved history beyond each package's retention period.
func (s *Server) Retention(ctx context.Context) error {
	pol := s.Policies()
	return s.platformTx(ctx, func(tx *sql.Tx) error {
		steps := []string{
			`DELETE FROM incident_events e USING incidents i, companies c, packages p WHERE e.incident_id=i.id AND c.id=i.company_id AND p.id=c.package_id
			 AND i.resolved_at < now()-make_interval(days => GREATEST((p.limits->>'retention_days')::int,$1))`,
			`DELETE FROM inbox_items x USING companies c, packages p WHERE c.id=x.company_id AND p.id=c.package_id
			 AND x.created_at < now()-make_interval(days => GREATEST((p.limits->>'retention_days')::int,$1))`,
			`DELETE FROM notifications n USING companies c, packages p WHERE c.id=n.company_id AND p.id=c.package_id
			 AND n.status<>'pending' AND n.created_at < now()-make_interval(days => GREATEST((p.limits->>'retention_days')::int,$1))
			 AND (n.incident_id IS NULL OR EXISTS(SELECT 1 FROM incidents i WHERE i.id=n.incident_id AND i.resolved_at IS NOT NULL))`,
			`DELETE FROM incidents i USING companies c, packages p WHERE c.id=i.company_id AND p.id=c.package_id
			 AND i.resolved_at < now()-make_interval(days => GREATEST((p.limits->>'retention_days')::int,$1))
			 AND NOT EXISTS(SELECT 1 FROM notifications n WHERE n.incident_id=i.id) AND NOT EXISTS(SELECT 1 FROM incident_events e WHERE e.incident_id=i.id)
			 AND NOT EXISTS(SELECT 1 FROM inbox_items x WHERE x.incident_id=i.id)`,
		}
		for _, q := range steps {
			if _, err := tx.ExecContext(ctx, q, pol.Retention["minimum_days"]); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at < now()"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "SELECT set_config('venus.retention','on',true)"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM audit_log WHERE at < now()-make_interval(days => $1)", pol.Retention["audit_days"])
		return err
	})
}

// Background runs the lifecycle sweep, dispatch, digest and retention loops.
// One worker replica is supported; row locks make a second replica safe but
// not faster.
func (s *Server) Background(ctx context.Context, senders map[string]notify.Sender) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var lastSweep, lastDigest, lastRetention, lastReload time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if now.Sub(lastReload) > time.Minute {
				if err := s.ReloadMetadata(ctx); err != nil && ctx.Err() == nil {
					log.Printf("metadata reload failed: %v", err)
				}
				lastReload = now
			}
			if now.Sub(lastSweep) >= 10*time.Second {
				if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
					log.Printf("lifecycle sweep failed: %v", err)
				}
				lastSweep = now
			}
			if err := s.Dispatch(ctx, senders, 20); err != nil && ctx.Err() == nil {
				log.Printf("notification dispatch failed: %v", err)
			}
			if now.Sub(lastDigest) >= 15*time.Minute {
				if err := s.Digest(ctx, now); err != nil && ctx.Err() == nil {
					log.Printf("digest failed: %v", err)
				}
				lastDigest = now
			}
			if now.Sub(lastRetention) >= 6*time.Hour {
				if err := s.Retention(ctx); err != nil && ctx.Err() == nil {
					log.Printf("retention failed: %v", err)
				}
				lastRetention = now
			}
		}
	}
}
