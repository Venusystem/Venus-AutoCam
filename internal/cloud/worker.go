package cloud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/Venusystem/venus-guard/internal/notify"
	"log"
	"strings"
	"time"
)

func (s *Server) Sweep(ctx context.Context) error {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := tx.QueryContext(ctx, "SELECT id FROM agents WHERE last_seen<now()-interval '3 minutes' FOR UPDATE")
	if e != nil {
		return e
	}
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, id := range ids {
		if e = openIncident(ctx, tx, id, "@agent", "heartbeat", "Site agent unreachable", time.Now().UTC()); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Server) Work(ctx context.Context, senders map[string]notify.Sender) error {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var id, incident int64
	var event, ch, addr, name, check, site, device, agent string
	var attempts int
	var started time.Time
	var resolved sql.NullTime
	// Lock the incident, so recovery cannot race an opened notification. Single worker recommended.
	e = tx.QueryRowContext(ctx, `SELECT n.id,i.id,n.event,n.channel,n.address,i.name,i.check_id,a.site_id,i.device_id,i.agent_id,n.attempts,i.started_at,i.resolved_at
 FROM notifications n JOIN incidents i ON i.id=n.incident_id JOIN agents a ON a.id=i.agent_id
 WHERE n.status='pending' AND n.available_at<=now() ORDER BY n.available_at,n.id LIMIT 1 FOR UPDATE OF i,n SKIP LOCKED`).Scan(&id, &incident, &event, &ch, &addr, &name, &check, &site, &device, &agent, &attempts, &started, &resolved)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	update := func(status string) error {
		_, e := tx.ExecContext(ctx, "UPDATE notifications SET status=$2,attempts=attempts+1 WHERE id=$1", id, status)
		if e != nil {
			return e
		}
		return tx.Commit()
	}
	if event == "opened" && resolved.Valid {
		return update("cancelled")
	}
	if event == "opened" && device != "@agent" {
		var blocked bool
		e = tx.QueryRowContext(ctx, `SELECT (a.last_seen<=now()-interval '3 minutes') OR EXISTS(
 SELECT 1 FROM device_health child JOIN device_health parent ON parent.agent_id=child.agent_id AND parent.device_id=child.parent_id
 WHERE child.agent_id=a.id AND child.device_id=$2 AND parent.check_id='connectivity' AND parent.status='FAIL')
 FROM agents a WHERE a.id=$1`, agent, device).Scan(&blocked)
		if e != nil {
			return e
		}
		if blocked {
			// Recheck after recovery; do not permanently discard a potentially independent fault.
			_, e = tx.ExecContext(ctx, "UPDATE notifications SET available_at=now()+interval '60 seconds' WHERE id=$1", id)
			if e != nil {
				return e
			}
			return tx.Commit()
		}
	}
	sender := senders[ch]
	if sender == nil {
		return update("not_configured")
	}
	body := fmt.Sprintf("Venus Guard: %s\nSite: %s\nDevice: %s\nCheck: %s\nStarted: %s", event, site, name, check, started.UTC().Format(time.RFC3339))
	if resolved.Valid {
		body += fmt.Sprintf("\nResolved: %s\nDuration: %s", resolved.Time.UTC().Format(time.RFC3339), resolved.Time.Sub(started).Round(time.Second))
	}
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	e = sender.Send(sendCtx, notify.Message{To: addr, Subject: "Venus Guard " + strings.ToUpper(event), Body: body})
	cancel()
	if e == nil {
		return update("sent")
	}
	if attempts >= 4 {
		return update("failed")
	}
	// Provider acceptance may be ambiguous after timeout; retries are at-least-once.
	_, e = tx.ExecContext(ctx, "UPDATE notifications SET attempts=attempts+1,available_at=now()+interval '2 minutes' WHERE id=$1", id)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Server) Background(ctx context.Context, senders map[string]notify.Sender) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if time.Since(last) > 30*time.Second {
				if e := s.Sweep(ctx); e != nil {
					log.Print("heartbeat sweep failed")
				}
				last = time.Now()
			}
			if e := s.Work(ctx, senders); e != nil && ctx.Err() == nil {
				log.Print("notification worker failed")
			}
		}
	}
}
