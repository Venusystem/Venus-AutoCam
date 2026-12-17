package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSMSHTTPReceipt(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(401)
			return
		}
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		if in["to"] != "+255700000000" || in["message"] == "" {
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"message_id":"abc","cost_micros":25000}`))
	}))
	defer srv.Close()
	s := SMSHTTP{URL: srv.URL, Token: "secret", DefaultCostMicros: 1, Client: srv.Client()}
	rec, err := s.Send(context.Background(), Message{To: "+255700000000", Body: "hello"})
	if err != nil || rec.ProviderID != "abc" || rec.CostMicros != 25000 {
		t.Fatalf("%+v %v", rec, err)
	}
	s.Token = "wrong"
	if _, err = s.Send(context.Background(), Message{To: "+255700000000", Body: "x"}); err == nil {
		t.Fatal("expected provider rejection")
	}
	if _, err = (SMSHTTP{URL: "http://insecure"}).Send(context.Background(), Message{}); err == nil {
		t.Fatal("plain HTTP gateway accepted")
	}
}

func TestSegments(t *testing.T) {
	if SMSSegments("hi") != 1 || SMSSegments(strings.Repeat("a", 161)) != 2 || SMSSegments(strings.Repeat("é", 71)) != 2 {
		t.Fatal("segment estimate")
	}
}
