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

// ProtectInteractiveReadable is ProtectFile for a file that programs in the
// signed-in person's session may read but not change. On Windows the DACL
// adds FILE_GENERIC_READ for INTERACTIVE (S-1-5-4) to the private grants; the
// directory stays private, since opening a file by its full path needs only
// traverse, which Windows grants everyone by default. Unix keeps it
// owner-only like any private file.
func ProtectInteractiveReadable(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("private state file must be regular")
	}
	return protectReadable(path)
}

// WriteFile publishes a synced private file atomically in the protected dir.
func WriteFile(path string, data []byte) error {
	return writeFile(path, data, protectPrivateFile)
}

// WriteInteractiveReadable is WriteFile with the DACL of
// ProtectInteractiveReadable, applied before the name appears.
func WriteInteractiveReadable(path string, data []byte) error {
	return writeFile(path, data, protectReadable)
}

func protectPrivateFile(path string) error { return protect(path, false) }

func writeFile(path string, data []byte, protectTemp func(string) error) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("private state destination must be regular")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp, err := writeTemp(path, data, protectTemp)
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
	return writeNewFile(path, data, protectPrivateFile)
}

// WriteNewInteractiveReadable is WriteNewFile with the DACL of
// ProtectInteractiveReadable, applied before the name appears.
func WriteNewInteractiveReadable(path string, data []byte) error {
	return writeNewFile(path, data, protectReadable)
}

func writeNewFile(path string, data []byte, protectTemp func(string) error) error {
	tmp, err := writeTemp(path, data, protectTemp)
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

// writeTemp leaves the complete content beside its destination, protected
// by protectTemp before any byte is written.
func writeTemp(path string, data []byte, protectTemp func(string) error) (string, error) {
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
	if err = protectTemp(tmp); err != nil {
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
