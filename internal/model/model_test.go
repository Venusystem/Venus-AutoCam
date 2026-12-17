package model

import "testing"

func TestThresholds(t *testing.T) {
	c := Check{Failures: 3, Recoveries: 2}
	s := State{}
	for i := 0; i < 2; i++ {
		s = s.Apply(Result{Status: Fail}, c)
		if s.Status == Fail {
			t.Fatal("premature incident")
		}
	}
	s = s.Apply(Result{Status: Fail}, c)
	if s.Status != Fail {
		t.Fatal("expected fail")
	}
	s = s.Apply(Result{Status: Pass}, c)
	if s.Status != Fail {
		t.Fatal("premature recovery")
	}
	s = s.Apply(Result{Status: Pass}, c)
	if s.Status != Pass {
		t.Fatal("expected recovery")
	}
}
func TestUnsupportedIsNotHealthy(t *testing.T) {
	s := State{Status: Pass}
	s = s.Apply(Result{Status: Unsupported}, Check{Failures: 3, Recoveries: 2})
	if s.Status != Unsupported {
		t.Fatal(s)
	}
}

func TestRoutesViaParent(t *testing.T) {
	cases := []struct {
		check Check
		want  bool
	}{
		{Check{Type: "tcp"}, false},
		{Check{Type: "rtsp"}, false},
		{Check{Type: "onvif"}, false},
		{Check{Type: "hikvision-channel-status"}, true},
		{Check{Type: "recording-search"}, true},
		{Check{Type: "video-loss"}, true},
		{Check{Type: "custom", ViaParent: true}, true},
	}
	for _, c := range cases {
		if got := c.check.RoutesViaParent(); got != c.want {
			t.Errorf("%s: got %v want %v", c.check.Type, got, c.want)
		}
	}
}

func TestValidateRejectsNegativeLanes(t *testing.T) {
	c := Config{CloudURL: "https://x", Database: "x.db", Lanes: Lanes{TCP: -1}}
	if Validate(c, nil) == nil {
		t.Fatal("expected error")
	}
}
