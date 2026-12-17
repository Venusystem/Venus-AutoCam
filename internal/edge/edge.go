package edge

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Venusystem/venus-guard/internal/checks"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/monitor"
	"log"
	_ "modernc.org/sqlite"
	"net/http"
	"net/url"
	"strings"
	"time"
)

//go:embed 001.sql
var migration string

func Run(ctx context.Context, c model.Config, profiles []model.Profile, token string) error {
	if token == "" {
		return errors.New("VENUS_AGENT_TOKEN required")
	}
	u, e := url.Parse(c.CloudURL)
	if e != nil || u.Host == "" || (u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "127.0.0.1")) {
		return errors.New("cloud must be HTTPS except loopback development")
	}
	db, e := sql.Open("sqlite", c.Database)
	if e != nil {
		return e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.ExecContext(ctx, migration); e != nil {
		return e
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		var last time.Time
		for {
			if time.Since(last) >= 30*time.Second {
				if e := post(ctx, client, c.CloudURL+"/v1/agent/heartbeat", token, struct{}{}); e != nil {
					log.Print("heartbeat failed")
				} else {
					last = time.Now()
				}
			}
			if e := flush(ctx, db, client, c.CloudURL, token); e != nil && ctx.Err() == nil {
				log.Print("outbox delivery pending")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	var tasks []monitor.Task
	for _, d := range c.Devices {
		for _, p := range profiles {
			if p.ID == d.Profile {
				for _, ch := range p.Checks {
					if ch.Enabled {
						tasks = append(tasks, monitor.Task{Device: d, Check: ch})
					}
				}
			}
		}
	}
	return monitor.Run(ctx, tasks, checks.Adapter{FFprobe: c.FFprobe}, func(o monitor.Outcome) error { return save(ctx, db, o) })
}
func save(ctx context.Context, db *sql.DB, o monitor.Outcome) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var raw string
	d, c := o.Task.Device, o.Task.Check
	e = tx.QueryRowContext(ctx, "SELECT state FROM check_state WHERE device_id=? AND check_id=?", d.ID, c.ID).Scan(&raw)
	var old model.State
	if e == nil {
		if e = json.Unmarshal([]byte(raw), &old); e != nil {
			return e
		}
	} else if !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	next := old.Apply(o.Result, c)
	b, _ := json.Marshal(next)
	if _, e = tx.ExecContext(ctx, "INSERT INTO check_state VALUES(?,?,?) ON CONFLICT(device_id,check_id) DO UPDATE SET state=excluded.state", d.ID, c.ID, string(b)); e != nil {
		return e
	}
	if next.Status != old.Status {
		// Store only status changes, including initial UNKNOWN; atomic with state.
		ev := model.Event{DeviceID: d.ID, Name: d.Name, Kind: d.Kind, ParentID: d.ParentID, CheckID: c.ID, Status: next.Status, Detail: o.Result.Detail, At: o.At}
		b, _ = json.Marshal(ev)
		if _, e = tx.ExecContext(ctx, "INSERT INTO outbox(payload) VALUES(?)", string(b)); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func flush(ctx context.Context, db *sql.DB, client *http.Client, base, token string) error {
	rows, e := db.QueryContext(ctx, "SELECT seq,payload FROM outbox ORDER BY seq LIMIT 100")
	if e != nil {
		return e
	}
	var events []model.Event
	for rows.Next() {
		var id int64
		var raw string
		var ev model.Event
		if e = rows.Scan(&id, &raw); e != nil {
			rows.Close()
			return e
		}
		if e = json.Unmarshal([]byte(raw), &ev); e != nil {
			rows.Close()
			return e
		}
		ev.Seq = id
		events = append(events, ev)
	}
	e = rows.Err()
	rows.Close()
	if e != nil || len(events) == 0 {
		return e
	}
	if e = post(ctx, client, base+"/v1/agent/events", token, events); e != nil {
		return e
	}
	_, e = db.ExecContext(ctx, "DELETE FROM outbox WHERE seq<=?", events[len(events)-1].Seq)
	return e
}
func post(ctx context.Context, client *http.Client, endpoint, token string, body any) error {
	b, e := json.Marshal(body)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(endpoint), bytes.NewReader(b))
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, e := client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}
