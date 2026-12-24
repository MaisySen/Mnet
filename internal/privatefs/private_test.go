package privatefs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAtomicPrivateStateReplacement(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	target := filepath.Join(dir, "identity.json")
	for _, value := range []string{"first identity", "updated identity"} {
		if err := WriteFile(target, []byte(value)); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(got, []byte(value)) {
			t.Fatalf("readback: %v", err)
		}
		if runtime.GOOS != "windows" {
			info, _ := os.Stat(target)
			if info.Mode().Perm() != 0600 {
				t.Fatal("not private")
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files leaked: %v %v", entries, err)
	}
}

func TestRejectSymlinkStateDestination(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "state")
	if err := EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "identity")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink creation not available: %v", err)
	}
	if err := WriteFile(link, []byte("overwrite")); err == nil {
		t.Fatal("followed state symlink")
	}
	if err := ProtectFile(link); err == nil {
		t.Fatal("protected symlink target")
	}
	got, _ := os.ReadFile(outside)
	if string(got) != "keep" {
		t.Fatal("outside file modified")
	}
}

func TestNewPrivateFileIsPublishedOnceAndNeverReplaced(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	target := filepath.Join(dir, "capability")
	if err := WriteNewFile(target, []byte("first")); err != nil {
		t.Fatal(err)
	}
	err := WriteNewFile(target, []byte("second"))
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing file: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "first" {
		t.Fatalf("existing file was replaced: %q %v", got, err)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(target)
		if info.Mode().Perm() != 0600 {
			t.Fatal("not private")
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files leaked: %v %v", entries, err)
	}
	// A link or directory under the name is not a file to adopt or replace.
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked")
	if err := os.Symlink(outside, link); err == nil {
		if err := WriteNewFile(link, []byte("overwrite")); !errors.Is(err, os.ErrExist) {
			t.Fatalf("symlink destination: %v", err)
		}
		if got, _ := os.ReadFile(outside); string(got) != "keep" {
			t.Fatal("outside file modified")
		}
	}
	folder := filepath.Join(dir, "folder")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := WriteNewFile(folder, []byte("overwrite")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("directory destination: %v", err)
	}
}

func TestNewPrivateFileHasOneWinnerAmongConcurrentCreators(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	target := filepath.Join(dir, "capability")
	const creators = 16
	results := make(chan error, creators)
	for i := range creators {
		go func() { results <- WriteNewFile(target, []byte{byte('a' + i)}) }()
	}
	won := 0
	for range creators {
		err := <-results
		switch {
		case err == nil:
			won++
		case !errors.Is(err, os.ErrExist):
			t.Fatal(err)
		}
	}
	if won != 1 {
		t.Fatalf("%d creators published", won)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files leaked: %v %v", entries, err)
	}
}

// A file readable by the person's session is written like a private one:
// complete or not at all, never through a link, and on Unix owner-only.
func TestInteractiveReadableWritesLikePrivateState(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "state")
	target := filepath.Join(dir, "shared")
	if err := WriteNewInteractiveReadable(target, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := WriteNewInteractiveReadable(target, []byte("second")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("exclusive write over an existing file: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "first" {
		t.Fatalf("exclusive write changed the file: %q %v", got, err)
	}
	if err := WriteInteractiveReadable(target, []byte("replaced")); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "replaced" {
		t.Fatalf("replacement: %q %v", got, err)
	}
	if err := ProtectInteractiveReadable(target); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("not owner-only on Unix", err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files leaked: %v %v", entries, err)
	}
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink creation not available: %v", err)
	}
	if err := WriteInteractiveReadable(link, []byte("overwrite")); err == nil {
		t.Fatal("followed a link")
	}
	if err := ProtectInteractiveReadable(link); err == nil {
		t.Fatal("protected a link target")
	}
	if got, _ := os.ReadFile(outside); string(got) != "keep" {
		t.Fatal("outside file modified")
	}
}
