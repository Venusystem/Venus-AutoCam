package cloud

import (
	"github.com/Venusystem/venus-guard/internal/model"
	"testing"
)

func TestStatusWhitelist(t *testing.T) {
	for _, s := range []string{model.Pass, model.Fail, model.Unknown, model.Unsupported} {
		if !validStatus(s) {
			t.Fatal(s)
		}
	}
	if validStatus("ONLINE") {
		t.Fatal("invalid status accepted")
	}
}
func TestHash(t *testing.T) {
	if len(Hash("token")) != 64 || Hash("token") == Hash("other") {
		t.Fatal("invalid hash")
	}
}
