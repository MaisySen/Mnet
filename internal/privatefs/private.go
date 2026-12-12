// Package privatefs creates private output and protects dedicated state.
package privatefs

import (
	"fmt"
	"os"
	"path/filepath"
)

// EnsureDir protects the dedicated directory before any secret bytes are
// created. It must not be used on a shared parent or arbitrary user folder.
func EnsureDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("private state directory must be a real directory")
	}
	return protect(dir, true)
}

// ProtectFile rejects links and restricts an existing private regular file.
func ProtectFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("private state file must be regular")
	}
	return protect(path, false)
}

// WriteFile publishes a synced private file atomically in the protected dir.
func WriteFile(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("private state destination must be regular")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp, err := writeTemp(path, data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, path)
}

// WriteNewFile publishes a synced private file under a name that does not
// exist yet. The name appears complete or not at all, so an interrupted
// creation cannot leave an empty or partial file behind. An existing name,
// of any kind, is left alone and reported as os.ErrExist.
func WriteNewFile(path string, data []byte) error {
	tmp, err := writeTemp(path, data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	// A hard link never replaces: of two creators exactly one publishes.
	err = os.Link(tmp, path)
	if err == nil || os.IsExist(err) {
		return err
	}
	if _, statErr := os.Lstat(path); statErr == nil {
		return &os.PathError{Op: "create", Path: path, Err: os.ErrExist}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	// No hard links on this filesystem. Rename is still all-or-nothing; only
	// the tie between two simultaneous creators is lost.
	return os.Rename(tmp, path)
}

// writeTemp leaves the complete private content beside its destination.
func writeTemp(path string, data []byte) (string, error) {
	if err := EnsureDir(filepath.Dir(path)); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".mnet-private-*")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	done := false
	defer func() {
		f.Close()
		if !done {
			os.Remove(tmp)
		}
	}()
	if err = protect(tmp, false); err != nil {
		return "", err
	}
	if _, err = f.Write(data); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	done = true
	return tmp, nil
}
