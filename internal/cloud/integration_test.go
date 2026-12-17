package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/Venusystem/venus-guard/internal/model"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresTenantAndDedupe(t *testing.T) {
	dsn := os.Getenv("VENUS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("dedicated PostgreSQL test database required")
	}
	ctx := context.Background()
	s, e := Open(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer s.DB.Close()
	suffix := fmt.Sprint(time.Now().UnixNano())
	a, b := "a"+suffix, "b"+suffix
	ta, tb := "agent-"+strings.Repeat("a", 32)+suffix, "viewer-"+strings.Repeat("b", 32)+suffix
	if e = s.Bootstrap(ctx, a, "site", a, tb, ta, "", ""); e != nil {
		t.Fatal(e)
	}
	other := "viewer-" + strings.Repeat("c", 32) + suffix
	if e = s.Bootstrap(ctx, b, "site", b, other, "agent-"+strings.Repeat("d", 32)+suffix, "", ""); e != nil {
		t.Fatal(e)
	}
	ev := model.Event{Seq: 1, DeviceID: "private-" + suffix, Name: "Private camera", Kind: "camera", CheckID: "connectivity", Status: model.Fail, At: time.Now().UTC()}
	body, _ := json.Marshal([]model.Event{ev})
	h := s.Handler()
	for i := 0; i < 2; i++ {
		r := httptest.NewRequest("POST", "/v1/agent/events", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+ta)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var n int
	if e = s.DB.QueryRow("SELECT count(*) FROM incidents WHERE agent_id=$1", a).Scan(&n); e != nil || n != 1 {
		t.Fatalf("incident dedupe failed %d %v", n, e)
	}
	for _, v := range []struct {
		token string
		want  bool
	}{{tb, true}, {other, false}} {
		r := httptest.NewRequest("GET", "/v1/dashboard", nil)
		r.Header.Set("Authorization", "Bearer "+v.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), ev.DeviceID) != v.want {
			t.Fatal("tenant scope failed")
		}
	}
}
