package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingFileCapsSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "logs", "agent.log")
	r, e := OpenRotatingFile(path, 100, 2)
	if e != nil {
		t.Fatal(e)
	}
	line := strings.Repeat("x", 39) + "\n" // 40 bytes
	for i := 0; i < 50; i++ {
		if _, e := r.Write([]byte(line)); e != nil {
			t.Fatal(e)
		}
	}
	r.Close()
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 3 {
		t.Fatalf("want agent.log + 2 backups, got %d", len(entries))
	}
	for _, name := range []string{path, path + ".1", path + ".2"} {
		st, e := os.Stat(name)
		if e != nil || st.Size() > 100 {
			t.Fatalf("%s: %v size %d", name, e, st.Size())
		}
	}
	if _, e := os.Stat(fmt.Sprintf("%s.3", path)); !os.IsNotExist(e) {
		t.Fatal("too many backups kept")
	}
}

func TestExitErrorUnwraps(t *testing.T) {
	inner := fmt.Errorf("x")
	e := &ExitError{Code: 75, Err: inner}
	if e.Unwrap() != inner || !strings.Contains(e.Error(), "75") {
		t.Fatal(e)
	}
}
