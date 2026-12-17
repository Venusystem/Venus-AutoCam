package edge

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/monitor"
)

func openMem(t *testing.T) *Store {
	t.Helper()
	s, e := OpenStore(context.Background(), ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOutboxTransition(t *testing.T) {
	s := openMem(t)
	o := monitor.Outcome{Task: monitor.Task{Device: model.Device{ID: "d"}, Check: model.Check{ID: "tcp", Failures: 2, Recoveries: 2}}, Result: model.Result{Status: model.Fail}, At: time.Now()}
	for i := 0; i < 3; i++ {
		if _, e := s.SaveResult(context.Background(), o); e != nil {
			t.Fatal(e)
		}
	}
	n, e := s.Depth(context.Background())
	if e != nil || n != 2 {
		t.Fatalf("expected initial unknown and fail; got %d %v", n, e)
	}
	rows, _ := s.States(context.Background())
	if len(rows) != 1 || rows[0].LastCheckedAt == "" || rows[0].LastChangedAt == "" {
		t.Fatalf("timestamps not recorded: %+v", rows)
	}
}

func TestLastChangedOnlyMovesOnTransition(t *testing.T) {
	s := openMem(t)
	ctx := context.Background()
	task := monitor.Task{Device: model.Device{ID: "d"}, Check: model.Check{ID: "c", Failures: 1, Recoveries: 1}}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if _, e := s.SaveResult(ctx, monitor.Outcome{Task: task, Result: model.Result{Status: model.Pass}, At: t0.Add(time.Duration(i) * time.Minute)}); e != nil {
			t.Fatal(e)
		}
	}
	rows, _ := s.States(ctx)
	if dash(rows[0].LastChangedAt) != "2026-01-01T00:00:00Z" || dash(rows[0].LastCheckedAt) != "2026-01-01T00:02:00Z" {
		t.Fatalf("changed=%s checked=%s", rows[0].LastChangedAt, rows[0].LastCheckedAt)
	}
}

// v0.1 databases had no schema_version; migrating must keep their data.
func TestMigrateLegacyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edge.db")
	raw, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	legacy := `PRAGMA journal_mode=WAL;
CREATE TABLE IF NOT EXISTS check_state(device_id TEXT NOT NULL,check_id TEXT NOT NULL,state TEXT NOT NULL,PRIMARY KEY(device_id,check_id));
CREATE TABLE IF NOT EXISTS outbox(seq INTEGER PRIMARY KEY AUTOINCREMENT,payload TEXT NOT NULL);`
	if _, e = raw.Exec(legacy); e != nil {
		t.Fatal(e)
	}
	ev, _ := json.Marshal(model.Event{DeviceID: "cam-1", CheckID: "connectivity", Status: model.Fail, At: time.Now().UTC()})
	if _, e = raw.Exec(`INSERT INTO check_state VALUES('cam-1','connectivity','{"status":"FAIL","failures":3,"recoveries":0}')`); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 3; i++ {
		if _, e = raw.Exec("INSERT INTO outbox(payload) VALUES(?)", string(ev)); e != nil {
			t.Fatal(e)
		}
	}
	// Advance AUTOINCREMENT past deleted rows to prove seq identity survives.
	if _, e = raw.Exec("DELETE FROM outbox WHERE seq=1"); e != nil {
		t.Fatal(e)
	}
	raw.Close()

	ctx := context.Background()
	for round := 0; round < 2; round++ { // second round: idempotent reopen
		s, e := OpenStore(ctx, path)
		if e != nil {
			t.Fatal(e)
		}
		v, _ := s.SchemaVersion(ctx)
		all, _ := migrations()
		if v != len(all) {
			t.Fatalf("schema version %d, want %d", v, len(all))
		}
		rows, e := s.States(ctx)
		if e != nil || len(rows) != round+1 || rows[0].DeviceID != "cam-1" || rows[0].State.Status != model.Fail || rows[0].State.Failures != 3 {
			t.Fatalf("check_state lost: %+v %v", rows, e)
		}
		pending, e := s.Pending(ctx, 10)
		if e != nil || len(pending) != 2 || pending[0].Seq != 2 || pending[1].Seq != 3 {
			t.Fatalf("outbox lost or reordered: %+v %v", pending, e)
		}
		var dev, chk, st string
		if e = s.db.QueryRow("SELECT device_id, check_id, status FROM outbox WHERE seq=2").Scan(&dev, &chk, &st); e != nil || dev != "cam-1" || chk != "connectivity" || st != model.Fail {
			t.Fatalf("backfill failed: %s %s %s %v", dev, chk, st, e)
		}
		if round == 0 {
			// New rows continue the sequence.
			if _, e = s.SaveResult(ctx, monitor.Outcome{Task: monitor.Task{Device: model.Device{ID: "cam-2"}, Check: model.Check{ID: "c", Failures: 1, Recoveries: 1}}, Result: model.Result{Status: model.Pass}, At: time.Now()}); e != nil {
				t.Fatal(e)
			}
			p, _ := s.Pending(ctx, 10)
			if p[len(p)-1].Seq != 4 {
				t.Fatalf("seq did not continue: %d", p[len(p)-1].Seq)
			}
			if e = s.Ack(ctx, 4); e != nil {
				t.Fatal(e)
			}
			// Restore the two legacy rows for the idempotency round.
			for i := 0; i < 2; i++ {
				if _, e = s.db.Exec("INSERT INTO outbox(seq, payload, device_id, check_id, status) VALUES(?, ?, 'cam-1', 'connectivity', 'FAIL')", 2+i, string(ev)); e != nil {
					t.Fatal(e)
				}
			}
		}
		s.Close()
	}
}

func insertEvent(t *testing.T, s *Store, device, check, status string) {
	t.Helper()
	b, _ := json.Marshal(model.Event{DeviceID: device, CheckID: check, Status: status})
	if _, e := s.db.Exec("INSERT INTO outbox(payload, device_id, check_id, status) VALUES(?,?,?,?)", string(b), device, check, status); e != nil {
		t.Fatal(e)
	}
}

func TestCompactDropsOnlySupersededUnknownPass(t *testing.T) {
	s := openMem(t)
	ctx := context.Background()
	insertEvent(t, s, "a", "c", model.Unknown) // 1 superseded -> drop
	insertEvent(t, s, "a", "c", model.Pass)    // 2 superseded -> drop
	insertEvent(t, s, "a", "c", model.Fail)    // 3 FAIL -> keep
	insertEvent(t, s, "a", "c", model.Pass)    // 4 superseded -> drop
	insertEvent(t, s, "a", "c", model.Unknown) // 5 latest for a/c -> keep
	insertEvent(t, s, "b", "c", model.Pass)    // 6 latest for b/c -> keep
	insertEvent(t, s, "a", "d", model.Pass)    // 7 latest for a/d -> keep

	if n, e := s.Compact(ctx, 100); e != nil || n != 0 {
		t.Fatalf("under cap must be a no-op: %d %v", n, e)
	}
	n, e := s.Compact(ctx, 4)
	if e != nil || n != 3 {
		t.Fatalf("deleted %d %v, want 3", n, e)
	}
	pending, _ := s.Pending(ctx, 100)
	var seqs []int64
	for _, ev := range pending {
		seqs = append(seqs, ev.Seq)
	}
	want := []int64{3, 5, 6, 7}
	if len(seqs) != len(want) {
		t.Fatalf("remaining %v want %v", seqs, want)
	}
	for i := range want {
		if seqs[i] != want[i] {
			t.Fatalf("remaining %v want %v", seqs, want)
		}
	}
	// Still over a cap of 1, but nothing else is droppable.
	if n, e = s.Compact(ctx, 1); e != nil || n != 0 {
		t.Fatalf("must never drop FAIL or latest events: %d %v", n, e)
	}
	if v, _ := s.Get(ctx, kvCompacted); v != "3" {
		t.Fatalf("compacted total %q", v)
	}
}

func TestCompactOldestFirstAtScale(t *testing.T) {
	s := openMem(t)
	ctx := context.Background()
	// 64 devices flapping PASS/UNKNOWN: 20000 rows, cap 5000.
	tx, _ := s.db.Begin()
	for i := 0; i < 20000; i++ {
		dev := string(rune('A' + i%64))
		st := model.Pass
		if i%2 == 1 {
			st = model.Unknown
		}
		if _, e := tx.Exec("INSERT INTO outbox(payload, device_id, check_id, status) VALUES('{}',?,?,?)", dev, "c", st); e != nil {
			t.Fatal(e)
		}
	}
	tx.Commit()
	start := time.Now()
	n, e := s.Compact(ctx, 5000)
	if e != nil || n != 15000 {
		t.Fatalf("deleted %d %v", n, e)
	}
	t.Logf("compacted 15000 of 20000 rows in %v", time.Since(start))
	var minSeq int64
	s.db.QueryRow("SELECT MIN(seq) FROM outbox").Scan(&minSeq)
	if minSeq != 15001 {
		t.Fatalf("oldest rows should be dropped first; min seq %d", minSeq)
	}
}

func TestBackoffCappedWithJitter(t *testing.T) {
	b := backoff{Base: time.Second, Max: 8 * time.Second}
	prevMax := time.Duration(0)
	for i := 0; i < 10; i++ {
		d := b.Next()
		step := time.Second << i
		if step > 8*time.Second {
			step = 8 * time.Second
		}
		if d < step/2 || d > step {
			t.Fatalf("attempt %d: %v outside [%v,%v]", i, d, step/2, step)
		}
		prevMax = step
	}
	if prevMax != 8*time.Second {
		t.Fatal("cap not reached")
	}
	b.Reset()
	if d := b.Next(); d > time.Second {
		t.Fatalf("reset failed: %v", d)
	}
	var def backoff
	def.Base = time.Minute
	for i := 0; i < 20; i++ {
		if d := def.Next(); d > MaxBackoff {
			t.Fatalf("exceeds 5 minute cap: %v", d)
		}
	}
}

func TestValidateCloudURL(t *testing.T) {
	ok := []string{"https://cloud.example.com", "http://127.0.0.1:8080", "http://[::1]:8080"}
	bad := []string{"http://cloud.example.com", "ftp://x", "not a url", "http://10.0.0.1"}
	for _, u := range ok {
		if e := ValidateCloudURL(u); e != nil {
			t.Errorf("%s rejected: %v", u, e)
		}
	}
	for _, u := range bad {
		if ValidateCloudURL(u) == nil {
			t.Errorf("%s accepted", u)
		}
	}
}
