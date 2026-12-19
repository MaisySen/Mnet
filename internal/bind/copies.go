package bind

import (
	"encoding/binary"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/device"
)

// Copies of one handshake initiation. Mnet probes a peer by sending one
// initiation to every address it has, so several copies can reach one
// device at once: over IPv4 and IPv6, or at two addresses of one socket.
// wireguard-go checks an initiation for a replay and records it in two
// separate steps, on as many goroutines as there are CPUs, so two copies
// handled together can both be taken. The device then answers twice and
// keeps the keys of its second answer, while the sender took the first:
// what the sender sends is refused until a new handshake, which can be two
// minutes away while traffic still flows the other way. The bind passes on
// only the first copy. WireGuard itself never sends one initiation twice:
// a retry is a new one, with a new ephemeral key, and passes.

const (
	// copyWindow is how long an initiation counts as seen. A probe's copies
	// leave within a second of each other.
	copyWindow = 5 * time.Second
	// maxSeen bounds the memory: past it, expired entries are dropped, and if
	// a flood of made-up initiations keeps it full, it starts over.
	maxSeen = 256
)

type initiationKey [36]byte // the sender index and the ephemeral key

type seenInitiations struct {
	mu   sync.Mutex
	seen map[initiationKey]time.Time
}

// first reports whether msg should reach WireGuard: anything that is not a
// handshake initiation, and the first copy of each initiation.
func (s *seenInitiations) first(msg []byte, now time.Time) bool {
	if len(msg) != device.MessageInitiationSize || binary.LittleEndian.Uint32(msg) != device.MessageInitiationType {
		return true
	}
	var k initiationKey
	copy(k[:], msg[4:40])
	s.mu.Lock()
	defer s.mu.Unlock()
	if at, ok := s.seen[k]; ok && now.Sub(at) < copyWindow {
		return false
	}
	if len(s.seen) >= maxSeen {
		for key, at := range s.seen {
			if now.Sub(at) >= copyWindow {
				delete(s.seen, key)
			}
		}
		if len(s.seen) >= maxSeen {
			s.seen = nil
		}
	}
	if s.seen == nil {
		s.seen = map[initiationKey]time.Time{}
	}
	s.seen[k] = now
	return true
}
