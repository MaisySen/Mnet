package control

import (
	"sync"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// Coordinated hole punching. The relay sees which devices talk through it.
// When two of them carry real traffic (screen video, a file) it asks both,
// at the same moment, to probe each other's direct addresses: it ends their
// map long polls with a Punch for the other. Most NATs and carrier firewalls
// let a path through only for a device that has itself just sent to the
// other side, so one side probing alone is refused where both together get
// through.
//
// Everything here is in memory and costs no save and no map version: a
// punch wakes the two devices, not their network. A pair that stays on the
// relay (two NATs no punch gets through) is asked again, less and less
// often.
const (
	// punchBytes in punchWindow is real traffic. Keepalives (32 bytes every
	// 25 seconds), handshakes and the odd ping stay far below it.
	punchBytes  = 16 << 10
	punchWindow = 10 * time.Second
	// punchFirstBackoff is the wait after a punch before the pair is asked
	// again; each punch that leaves the pair on the relay doubles it, up to
	// punchMaxBackoff.
	punchFirstBackoff = 30 * time.Second
	punchMaxBackoff   = 10 * time.Minute
	// punchRecheck is the wait for a pair whose devices could not both take
	// a punch when it was due.
	punchRecheck = 30 * time.Second
	// punchPairIdle forgets a pair the relay has carried nothing for: it went
	// direct, or the session ended. Its backoff starts again.
	punchPairIdle = 2 * time.Minute
	// punchHintFor is how long a request waits for its device's poll. The
	// peer probes for about five seconds, so a later one is of no use.
	punchHintFor = 10 * time.Second
	// punchCapableFor is how long a poll that said PunchParam counts. A
	// device polls again within 50 seconds of each answer.
	punchCapableFor = 2 * time.Minute
	// punchPairs and punchDevices bound the memory; past them a new pair is
	// not followed until old ones are forgotten.
	punchPairs   = 4096
	punchDevices = 8192
	// punchHints bounds the requests waiting for one device.
	punchHints = 8
)

// punchKey is one device as the relay knows it: identical public keys in
// two networks are two devices.
type punchKey struct{ network, key string }

// pairKey is two devices of one network, the smaller key first.
type pairKey struct{ network, lo, hi string }

type pairUse struct {
	since  time.Time // start of the current window
	bytes  int       // relayed in the current window
	seen   time.Time // last relayed packet
	next   time.Time // no punch before this
	backed time.Duration
}

type punchDevice struct {
	polled time.Time // last poll that could take a punch
	wakes  map[*int]func()
	hints  []netmap.Punch
	at     []time.Time // when each hint was made
}

// punchBook decides when to punch and holds each request until its device's
// map poll takes it. Its mu is a leaf.
type punchBook struct {
	mu      sync.Mutex
	now     func() time.Time
	pairs   map[pairKey]*pairUse
	devices map[punchKey]*punchDevice
	seq     int64
}

func newPunchBook() *punchBook {
	return &punchBook{pairs: map[pairKey]*pairUse{}, devices: map[punchKey]*punchDevice{}}
}

func (p *punchBook) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// poll records a map request from a device that can take a punch. wake, if
// the request waits, ends that wait; it is called at once when a request is
// already waiting for the device. The returned function forgets the wait.
func (p *punchBook) poll(network, key string, wake func()) (done func()) {
	now := p.clock()
	k := punchKey{network, key}
	p.mu.Lock()
	defer p.mu.Unlock()
	dev := p.devices[k]
	if dev == nil {
		if len(p.devices) >= punchDevices {
			p.sweepDevicesLocked(now)
		}
		if len(p.devices) >= punchDevices {
			return func() {}
		}
		dev = &punchDevice{}
		p.devices[k] = dev
	}
	dev.polled = now
	p.dropStaleLocked(dev, now)
	if len(dev.hints) > 0 {
		wake()
		return func() {}
	}
	if dev.wakes == nil {
		dev.wakes = map[*int]func(){}
	}
	id := new(int)
	dev.wakes[id] = wake
	return func() {
		p.mu.Lock()
		delete(dev.wakes, id)
		p.mu.Unlock()
	}
}

// polling reports whether a poll of the device is waiting (tests).
func (p *punchBook) polling(network, key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	dev := p.devices[punchKey{network, key}]
	return dev != nil && len(dev.wakes) > 0
}

// take returns and forgets the requests waiting for the device.
func (p *punchBook) take(network, key string) []netmap.Punch {
	now := p.clock()
	p.mu.Lock()
	defer p.mu.Unlock()
	dev := p.devices[punchKey{network, key}]
	if dev == nil {
		return nil
	}
	p.dropStaleLocked(dev, now)
	hints := dev.hints
	dev.hints, dev.at = nil, nil
	return hints
}

func (p *punchBook) dropStaleLocked(dev *punchDevice, now time.Time) {
	kept := 0
	for i := range dev.hints {
		if now.Sub(dev.at[i]) < punchHintFor {
			dev.hints[kept], dev.at[kept] = dev.hints[i], dev.at[i]
			kept++
		}
	}
	dev.hints, dev.at = dev.hints[:kept], dev.at[:kept]
}

func (p *punchBook) capableLocked(k punchKey, now time.Time) bool {
	dev := p.devices[k]
	return dev != nil && now.Sub(dev.polled) < punchCapableFor
}

// relayed counts one packet of n bytes the relay passed from src to dst and,
// when the pair is due, asks both devices to punch.
func (p *punchBook) relayed(network, src, dst string, n int) {
	if src == dst {
		return
	}
	now := p.clock()
	k := pairKey{network, src, dst}
	if dst < src {
		k.lo, k.hi = dst, src
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	use := p.pairs[k]
	if use == nil {
		if len(p.pairs) >= punchPairs {
			p.sweepPairsLocked(now)
		}
		if len(p.pairs) >= punchPairs {
			return
		}
		use = &pairUse{since: now, backed: punchFirstBackoff}
		p.pairs[k] = use
	}
	if now.Sub(use.seen) >= punchPairIdle {
		*use = pairUse{since: now, backed: punchFirstBackoff} // a new session
	}
	if now.Sub(use.since) >= punchWindow {
		use.since, use.bytes = now, 0
	}
	use.bytes += n
	use.seen = now
	if use.bytes < punchBytes || now.Before(use.next) {
		return
	}
	use.bytes = 0
	a, b := punchKey{network, k.lo}, punchKey{network, k.hi}
	if !p.capableLocked(a, now) || !p.capableLocked(b, now) {
		use.next = now.Add(punchRecheck)
		return
	}
	use.next = now.Add(use.backed)
	use.backed = min(2*use.backed, punchMaxBackoff)
	p.seq++
	p.askLocked(a, k.hi, now)
	p.askLocked(b, k.lo, now)
}

func (p *punchBook) askLocked(k punchKey, peer string, now time.Time) {
	dev := p.devices[k]
	p.dropStaleLocked(dev, now)
	if len(dev.hints) >= punchHints {
		dev.hints, dev.at = dev.hints[1:], dev.at[1:]
	}
	dev.hints = append(dev.hints, netmap.Punch{Peer: peer, ID: p.seq})
	dev.at = append(dev.at, now)
	for _, wake := range dev.wakes {
		wake()
	}
}

func (p *punchBook) sweepPairsLocked(now time.Time) {
	for k, use := range p.pairs {
		if now.Sub(use.seen) >= punchPairIdle {
			delete(p.pairs, k)
		}
	}
}

func (p *punchBook) sweepDevicesLocked(now time.Time) {
	for k, dev := range p.devices {
		if len(dev.wakes) == 0 && now.Sub(dev.polled) >= punchCapableFor {
			delete(p.devices, k)
		}
	}
}
