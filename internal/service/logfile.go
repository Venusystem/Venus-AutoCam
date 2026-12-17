package service

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// DefaultLogMaxBytes is the default size of one log file.
const DefaultLogMaxBytes = 10 << 20

// RotatingFile is an io.Writer that keeps at most Backups old files of at
// most MaxBytes each (path, path.1 ... path.N). Total disk use is bounded by
// (Backups+1) * MaxBytes. Safe for concurrent use.
type RotatingFile struct {
	path     string
	maxBytes int64
	backups  int

	mu   sync.Mutex
	f    *os.File
	size int64
}

// OpenRotatingFile opens (appending to) path, creating its directory.
func OpenRotatingFile(path string, maxBytes int64, backups int) (*RotatingFile, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultLogMaxBytes
	}
	if backups < 1 {
		backups = 1
	}
	if e := os.MkdirAll(filepath.Dir(path), 0o750); e != nil {
		return nil, e
	}
	r := &RotatingFile{path: path, maxBytes: maxBytes, backups: backups}
	if e := r.open(); e != nil {
		return nil, e
	}
	return r, nil
}

func (r *RotatingFile) open() error {
	f, e := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if e != nil {
		return e
	}
	st, e := f.Stat()
	if e != nil {
		f.Close()
		return e
	}
	r.f, r.size = f, st.Size()
	return nil
}

func (r *RotatingFile) rotate() error {
	if e := r.f.Close(); e != nil {
		return e
	}
	_ = os.Remove(fmt.Sprintf("%s.%d", r.path, r.backups))
	for i := r.backups - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", r.path, i), fmt.Sprintf("%s.%d", r.path, i+1))
	}
	if e := os.Rename(r.path, r.path+".1"); e != nil {
		return e
	}
	return r.open()
}

// Write appends p, rotating first if p would exceed the size cap.
func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return 0, os.ErrClosed
	}
	if r.size > 0 && r.size+int64(len(p)) > r.maxBytes {
		if e := r.rotate(); e != nil {
			return 0, e
		}
	}
	n, e := r.f.Write(p)
	r.size += int64(n)
	return n, e
}

// Close closes the current file.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	e := r.f.Close()
	r.f = nil
	return e
}
