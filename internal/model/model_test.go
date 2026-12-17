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
