package meta

import (
	"strings"
	"testing"
)

func TestDefaultsValid(t *testing.T) {
	p := DefaultPermissions()
	if len(p.Expand([]string{"*"})) != len(p.Permissions) {
		t.Fatal("wildcard expansion")
	}
	pol := DefaultPolicies()
	if pol.SeverityFor("nvr", "connectivity") != "critical" || pol.SeverityFor("camera", "connectivity") != "major" {
		t.Fatal("severity specificity")
	}
	if pol.SeverityFor("camera", "unknown-check") != pol.Severity.Default {
		t.Fatal("default severity")
	}
	if len(DefaultPackages()) < 1 {
		t.Fatal("packages")
	}
}

func TestValidationRejects(t *testing.T) {
	cases := map[string]string{
		KindPermissions: `{"version":1,"permissions":[{"id":"a.b","label":"x"}],"roles":[{"id":"company_admin","name":"x","permissions":["missing"]}],"menu":[]}`,
		KindPolicies:    `{"version":1,"unknown":true}`,
		KindProfiles:    `[{"id":"p","checks":[{"id":"c","type":"tcp","interval_seconds":0,"timeout_seconds":1,"failure_threshold":1,"recovery_threshold":1}]}]`,
	}
	for kind, body := range cases {
		if Validate(kind, []byte(body)) == nil {
			t.Fatalf("%s accepted invalid document", kind)
		}
	}
	if Validate("other", []byte("{}")) == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestEscalationOrder(t *testing.T) {
	if ValidateEscalation([]EscalationStep{{2, 15}, {3, 10}}) == nil {
		t.Fatal("decreasing after_minutes accepted")
	}
	if ValidateEscalation([]EscalationStep{{3, 15}}) == nil {
		t.Fatal("level gap accepted")
	}
	if ValidateEscalation(nil) != nil {
		t.Fatal("empty escalation rejected")
	}
}

func TestRender(t *testing.T) {
	got := Render("{{device}} at {{site}} {{missing}}", map[string]string{"device": "Cam", "site": "HQ"})
	if got != "Cam at HQ {{missing}}" {
		t.Fatal(got)
	}
	if Checksum([]byte(`{"a": 1}`)) != Checksum([]byte(`{"a":1}`)) || !strings.HasPrefix(Checksum([]byte("x")), "") {
		t.Fatal("checksum must ignore whitespace")
	}
}
