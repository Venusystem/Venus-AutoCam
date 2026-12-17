package tokenstore

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRoundTripAndDelete(t *testing.T) {
	dir := t.TempDir()
	set := Open(filepath.Join(dir, "agent-token"))
	if _, e := set.Main.Load(); !errors.Is(e, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", e)
	}
	if e := set.Main.Save("tok-123"); e != nil {
		t.Fatal(e)
	}
	got, e := set.Main.Load()
	if e != nil || got != "tok-123" {
		t.Fatalf("got %q %v", got, e)
	}
	if runtime.GOOS != "windows" {
		st, e := os.Stat(set.Main.Path())
		if e != nil {
			t.Fatal(e)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("token file mode %v, want 0600", st.Mode().Perm())
		}
	}
	if e := set.Main.Save("tok-456"); e != nil {
		t.Fatal(e)
	}
	if got, _ := set.Main.Load(); got != "tok-456" {
		t.Fatalf("overwrite failed: %q", got)
	}
	if e := set.Main.Delete(); e != nil {
		t.Fatal(e)
	}
	if e := set.Main.Delete(); e != nil {
		t.Fatal("delete must be idempotent")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestRejectsBadTokens(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "t")).Main
	for _, bad := range []string{"", "  ", "a\nb"} {
		if s.Save(bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
