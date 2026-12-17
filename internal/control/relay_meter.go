package control

import (
	"log"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// relayUse is how much the relay has sent in one UTC month. It is kept in the
// registry beside the devices, where a server without this field ignores it,
// so an older build can still read the stored state.
type relayUse struct {
	Month string `json:"month"`
	Bytes int64  `json:"bytes"`
}

const (
	// relayWarnPercent and relaySavePercent are shares of the monthly
	// allowance: the first is logged, at the second every device is held to
	// relaySaveRate so the rest lasts for joining and reconnecting.
	relayWarnPercent = 80
	relaySavePercent = 90
	relaySaveRate    = 8 << 10  // bytes a second for each sending device
	relaySaveBurst   = 64 << 10 // a handshake, a map and a few small pages
	// relayFrameCost is the WebSocket and TLS framing around one packet.
	relayFrameCost = 30
	// relayMarkEvery is how much traffic makes the count worth storing.
	relayMarkEvery = 1 << 20
	// relaySavers bounds the limiters kept while saving.
	relaySavers = 4096
)

// relayMeter counts what the relay sends and, near the end of the monthly
// allowance, slows it down. Hosts with a free plan stop every service of the
// account when the allowance runs out. Its mu is a leaf.
type relayMeter struct {
	mu       sync.Mutex
	now      func() time.Time
	limit    int64 // bytes a month; 0 for no limit
	use      relayUse
	unmarked int64
	warned   int // highest share already logged this month
	savers   map[string]*rate.Limiter
}

func relayMonth(t time.Time) string { return t.UTC().Format("2006-01") }

func (m *relayMeter) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *relayMeter) rollLocked(now time.Time) {
	if month := relayMonth(now); month != m.use.Month {
		m.use, m.warned, m.savers = relayUse{Month: month}, 0, nil
	}
}

func (m *relayMeter) savingLocked() bool {
	return m.limit > 0 && m.use.Bytes >= m.limit/100*relaySavePercent
}

// charge counts one packet of n bytes from a device and reports whether it
// may be relayed. mark is true when enough has been counted to store it.
func (m *relayMeter) charge(source string, n int) (ok, mark bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock()
	m.rollLocked(now)
	if m.savingLocked() {
		saver := m.savers[source]
		if saver == nil {
			if m.savers == nil || len(m.savers) >= relaySavers {
				m.savers = map[string]*rate.Limiter{}
			}
			saver = rate.NewLimiter(relaySaveRate, relaySaveBurst)
			m.savers[source] = saver
		}
		if !saver.AllowN(now, n) {
			return false, false
		}
	}
	m.use.Bytes += int64(n + relayFrameCost)
	m.unmarked += int64(n + relayFrameCost)
	if m.limit > 0 {
		for _, share := range []int{relaySavePercent, relayWarnPercent} {
			if m.warned < share && m.use.Bytes >= m.limit/100*int64(share) {
				m.warned = share
				log.Printf("relay: %d%% of this month's relay allowance is used", share)
				if share == relaySavePercent {
					log.Printf("relay: devices without a direct connection are slowed down until next month")
				}
				break
			}
		}
	}
	if m.unmarked >= relayMarkEvery {
		m.unmarked, mark = 0, true
	}
	return true, mark
}

// adopt takes a stored count for this month when it is larger.
func (m *relayMeter) adopt(saved *relayUse) {
	if saved == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rollLocked(m.clock())
	if saved.Month == m.use.Month && saved.Bytes > m.use.Bytes {
		m.use.Bytes = saved.Bytes
	}
}

func (m *relayMeter) status() (use relayUse, limit int64, saving bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rollLocked(m.clock())
	return m.use, m.limit, m.savingLocked()
}

// SetRelayAllowance sets how many bytes a month the relay may send; 0 is no
// limit. Call it before serving.
func (s *Store) SetRelayAllowance(bytes int64) {
	s.relay.mu.Lock()
	defer s.relay.mu.Unlock()
	s.relay.limit = bytes
}

// ChargeRelay counts a packet that a device sends through the relay and
// reports whether it may pass.
func (s *Store) ChargeRelay(sourceID string, n int) bool {
	ok, mark := s.relay.charge(sourceID, n)
	if mark {
		// Stored with the next save or flush, like a last-seen time.
		s.mu.Lock()
		s.volatileSeq++
		s.mu.Unlock()
	}
	return ok
}
