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
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	f, err := createTempExclusive(dir, filepath.Base(path), perm)
	if err != nil {
		return err
	}
	tmp := f.Name()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if info, err := os.Stat(path); err == nil {
		if err := f.Chmod(info.Mode().Perm()); err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}

	d, err := os.Open(dir)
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
