package session

import (
	"errors"
	"os"
	"strings"
	"sync"
)

// DefaultReceiveQuotaBytes is what one receive directory may hold unless a
// ReceiveQuota says otherwise: four files of the default maximum size.
const DefaultReceiveQuotaBytes int64 = 4 << 30

// DefaultReceiveQuotaFiles bounds directory entries; empty files cost no bytes.
const DefaultReceiveQuotaFiles = 10000

// receiveStagingPrefix names the private partial files of path reception.
const receiveStagingPrefix = ".mnet-transfer-"

// ReceiveQuota bounds what a receive directory may hold. MaxBytes limits one
// file; without a quota a peer can still fill the disk with many files under
// different names. One quota is shared by every receiver that writes to the
// directory, so the limit holds across concurrent transfers and sessions.
//
// The measure is the directory as it is when an offer arrives, plus what
// admitted transfers have yet to write. Removing received files therefore
// makes room again, and a restart does not forget what is already stored.
type ReceiveQuota struct {
	Bytes int64 // <=0 uses DefaultReceiveQuotaBytes
	Files int   // <=0 uses DefaultReceiveQuotaFiles

	mu           sync.Mutex
	pendingBytes int64 // offered bytes admitted transfers have not written yet
	pendingFiles int   // admitted transfers not yet published or abandoned
}

func (q *ReceiveQuota) limits() (int64, int) {
	bytes, files := q.Bytes, q.Files
	if bytes <= 0 {
		bytes = DefaultReceiveQuotaBytes
	}
	if files <= 0 {
		files = DefaultReceiveQuotaFiles
	}
	return bytes, files
}

var errReceiveQuota = errors.New("receiver storage quota reached")

// admit reserves room for one offered file of size bytes in dir, or reports
// errReceiveQuota. Any other error means the directory could not be measured,
// which refuses the offer as well. The caller must release the reservation.
func (q *ReceiveQuota) admit(dir string, size int64) (*receiveReservation, error) {
	maxBytes, maxFiles := q.limits()
	q.mu.Lock()
	defer q.mu.Unlock()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var stored int64
	files := q.pendingFiles
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue // published or cleaned up while listing
		}
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			stored += info.Size()
		}
		// A partial file belongs to a transfer already counted as pending.
		if !strings.HasPrefix(entry.Name(), receiveStagingPrefix) {
			files++
		}
	}
	if files >= maxFiles || size > maxBytes || stored > maxBytes-size || q.pendingBytes > maxBytes-size-stored {
		return nil, errReceiveQuota
	}
	q.pendingBytes += size
	q.pendingFiles++
	return &receiveReservation{quota: q, remaining: size}, nil
}

// receiveReservation is one admitted transfer's claim on its quota.
type receiveReservation struct {
	quota     *ReceiveQuota
	remaining int64
	released  bool
}

// wrote moves n bytes from the reservation to the directory's own contents.
func (r *receiveReservation) wrote(n int64) {
	if r == nil {
		return
	}
	r.quota.mu.Lock()
	defer r.quota.mu.Unlock()
	if r.released {
		return
	}
	if n > r.remaining {
		n = r.remaining
	}
	r.remaining -= n
	r.quota.pendingBytes -= n
}

// release returns whatever the transfer did not write. A published file is
// counted from the directory afterwards; an abandoned one has been removed.
func (r *receiveReservation) release() {
	if r == nil {
		return
	}
	r.quota.mu.Lock()
	defer r.quota.mu.Unlock()
	if r.released {
		return
	}
	r.released = true
	r.quota.pendingBytes -= r.remaining
	r.quota.pendingFiles--
	r.remaining = 0
}
