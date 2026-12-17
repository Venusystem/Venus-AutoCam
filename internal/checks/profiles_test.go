package checks

import (
	"context"
	"testing"

	"github.com/Venusystem/venus-guard/internal/model"
)

// The shipped metadata must load, validate, and only use check types this
// adapter implements; production Hikvision profiles keep new checks disabled.
func TestShippedProfiles(t *testing.T) {
	var profiles []model.Profile
	if err := model.Load("../../metadata/profiles.json", &profiles); err != nil {
		t.Fatal(err)
	}
	cfg := model.Config{Database: "x", CloudURL: "https://x"}
	if err := model.Validate(cfg, profiles); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{
		model.CheckTCP: true, model.CheckISAPI: true, model.CheckHikChannel: true, model.CheckHikDisk: true,
		model.CheckRecording: true, model.CheckVideoLoss: true, model.CheckRTSP: true, model.CheckFrozenVideo: true, model.CheckONVIF: true,
	}
	seen := map[string]bool{}
	for _, p := range profiles {
		seen[p.ID] = true
		hasConnectivity := false
		for _, c := range p.Checks {
			if !known[c.Type] {
				t.Errorf("%s/%s: unknown type %q", p.ID, c.ID, c.Type)
			}
			if c.ID == "connectivity" && c.Type == model.CheckTCP {
				hasConnectivity = true
			}
			if (p.ID == "hikvision-nvr" || p.ID == "hikvision-camera") && c.Type != model.CheckTCP && c.Enabled {
				t.Errorf("%s/%s must stay disabled until hardware UAT", p.ID, c.ID)
			}
		}
		if !hasConnectivity {
			t.Errorf("%s lacks the tcp connectivity check", p.ID)
		}
	}
	for _, id := range []string{"hikvision-nvr", "hikvision-camera", "simulator", "simulator-hikvision", "simulator-hikvision-camera"} {
		if !seen[id] {
			t.Errorf("missing profile %s", id)
		}
	}
	r := Adapter{}.Probe(context.Background(), model.Device{}, model.Check{Type: "no-such-type"})
	if r.Status != model.Unsupported {
		t.Fatal(r)
	}
}
