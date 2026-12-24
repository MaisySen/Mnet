//go:build windows

package localapi

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// Unix mode bits are not a Windows DACL. Dedicated-state ACL protection remains
// with privatefs; bound the read and verify the opened object is still regular.
//
// A person the file's DACL denies is told so by the open, or already by Lstat
// when the folder does not let them list it either, as the private state
// directory does not. Every other failure, a file held with no sharing
// included, is not a denial. One is told as a denial without being one: on
// older Windows, and on some file systems, a file that is being deleted while
// another program still holds it. Then the viewer capability is used too,
// which opens no more than it does anyway.
func readTokenFile(path string, size int) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, errDenied
	}
	if err != nil {
		return nil, errors.New("local API token unavailable")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("local API token must be a regular file")
	}
	f, err := os.Open(path)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, errDenied
	}
	if err != nil {
		return nil, errors.New("local API token unavailable")
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return nil, errors.New("local API token changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(size)+1))
	if err != nil {
		return nil, errors.New("local API token unreadable")
	}
	if len(data) != size {
		return nil, fmt.Errorf("%w: wrong length", errDamaged)
	}
	return data, nil
}
