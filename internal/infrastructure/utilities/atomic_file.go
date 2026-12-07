package utilities

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

// WriteFileAtomic writes data to path so that a reader sees either the old file or the
// whole new one, never a partial file. It writes a temp file in the same directory,
// syncs it, and renames it over path. Each call uses its own temp file, so concurrent
// writers of one path do not interleave. A new file is created with perm, to which the
// umask and the directory's default ACL apply, as with os.WriteFile; an existing file
// keeps its mode.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	a, err := CreateAtomic(path, perm)
	if err != nil {
		return err
	}
	if _, err := a.Write(data); err != nil {
		a.Abort()
		return err
	}
	return a.Commit()
}

// AtomicFile is a file being written beside its target. Nothing is visible at the
// target path until Commit; Abort leaves the target as it was.
type AtomicFile struct {
	f    *os.File
	path string
	dir  string
}

// CreateAtomic starts an atomic write of path, with WriteFileAtomic's rules, for a
// caller that streams the content or must do other work between writing and replacing.
func CreateAtomic(path string, perm os.FileMode) (*AtomicFile, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := createTempExclusive(dir, filepath.Base(path), perm)
	if err != nil {
		return nil, err
	}
	return &AtomicFile{f: f, path: path, dir: dir}, nil
}

// Write appends to the pending content.
func (a *AtomicFile) Write(p []byte) (int, error) {
	return a.f.Write(p)
}

// Abort discards the pending content.
func (a *AtomicFile) Abort() {
	_ = a.f.Close()
	_ = os.Remove(a.f.Name())
}

// Commit syncs the pending content and renames it over the target, then syncs the
// directory. On any failure the temp file is removed and the target is untouched.
func (a *AtomicFile) Commit() error {
	return a.replace(true)
}

// Replace renames the pending content over the target without syncing. A reader still
// never sees a partial file; a power loss may lose the new file. For bulk writers that
// place many files in one request.
func (a *AtomicFile) Replace() error {
	return a.replace(false)
}

func (a *AtomicFile) replace(durable bool) error {
	tmp := a.f.Name()
	if info, err := os.Stat(a.path); err == nil {
		if err := a.f.Chmod(info.Mode().Perm()); err != nil {
			a.Abort()
			return err
		}
	}
	if durable {
		if err := a.f.Sync(); err != nil {
			a.Abort()
			return err
		}
	}
	if err := a.f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, a.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if !durable {
		return nil
	}

	d, err := os.Open(a.dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return err
	}
	return d.Close()
}

// createTempExclusive creates a new file named .<base>.<random>.tmp in dir with perm.
// Unlike os.CreateTemp, which always uses 0600, the requested perm goes to the kernel.
func createTempExclusive(dir, base string, perm os.FileMode) (*os.File, error) {
	for range 10 {
		buf := make([]byte, 8)
		if _, err := rand.Read(buf); err != nil {
			return nil, err
		}
		name := filepath.Join(dir, "."+base+"."+hex.EncodeToString(buf)+".tmp")
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, errors.New("could not create a unique temp file in " + dir)
}
