//go:build linux

package localapi

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// The capability was created empty under its final name and filled in
// afterwards. A daemon killed between those two steps left an empty token
// that every later start refused, so the local API never came back without
// manual repair. The final name must only ever appear complete.
func TestTokenAppearsUnderItsNameOnlyWhenComplete(t *testing.T) {
	dir := t.TempDir()
	watch, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Skipf("inotify unavailable: %v", err)
	}
	defer unix.Close(watch)
	if _, err := unix.InotifyAddWatch(watch, dir, unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_MODIFY); err != nil {
		t.Skipf("inotify watch unavailable: %v", err)
	}
	token, err := EnsureToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(tokenPath(dir))
	buf := make([]byte, 64<<10)
	var published, written int
	for {
		n, err := unix.Read(watch, buf)
		if n <= 0 || err != nil {
			break
		}
		for offset := 0; offset+unix.SizeofInotifyEvent <= n; {
			mask := binary.NativeEndian.Uint32(buf[offset+4:])
			length := int(binary.NativeEndian.Uint32(buf[offset+12:]))
			entry := string(bytes.TrimRight(buf[offset+unix.SizeofInotifyEvent:offset+unix.SizeofInotifyEvent+length], "\x00"))
			offset += unix.SizeofInotifyEvent + length
			if entry != name {
				continue
			}
			if mask&unix.IN_MODIFY != 0 {
				written++
			}
			if mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
				published++
			}
		}
	}
	if published != 1 || written != 0 {
		t.Fatalf("token name appeared %d times and was written in place %d times; it must appear once, already complete", published, written)
	}
	if read, err := ReadToken(dir); err != nil || read != token {
		t.Fatal("published token is not the returned one", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("creation left other files behind: %v %v", entries, err)
	}
}
