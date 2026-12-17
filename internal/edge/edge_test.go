package edge

import (
	"context"
	"database/sql"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/monitor"
	"testing"
	"time"
)

func TestOutboxTransition(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(migration); e != nil {
		t.Fatal(e)
	}
	o := monitor.Outcome{Task: monitor.Task{Device: model.Device{ID: "d"}, Check: model.Check{ID: "tcp", Failures: 2, Recoveries: 2}}, Result: model.Result{Status: model.Fail}, At: time.Now()}
	for i := 0; i < 3; i++ {
		if e = save(context.Background(), db, o); e != nil {
			t.Fatal(e)
		}
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM outbox").Scan(&n); e != nil || n != 2 {
		t.Fatalf("expected initial unknown and fail; got %d %v", n, e)
	}
}
