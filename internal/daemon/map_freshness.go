package daemon

import (
	"time"

	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/netmap"
)

// A workspace device must not keep the peers of an old map for ever while
// its control server cannot be reached: a person removed from the workspace
// would keep their direct connections. Past the map's valid_for_s without a
// newer one, the device drops all its peers and shows the waiting state; the
// next map brings them back (contract Addendum 3, items 8 and 13).
//
// The age is measured on clocks a person cannot set. While the daemon runs it
// is the longest of the monotonic clock, the boot clock (which also counts
// time the phone slept) and the wall clock, so setting the clock back never
// makes a map look younger, and setting it forward only makes it run out
// sooner. A start never installs an old map: Up needs a fresh map from
// control before the device has any peer, so nothing older than the run can
// be in use after a restart.

// defaultMapValidity is the validity of a workspace map that names none.
const defaultMapValidity = 24 * time.Hour

// mapValidity is how long the device may go on using m without a newer map.
// Zero means for ever: networks joined with an invite keep their map while
// control is away, as before.
func mapValidity(m *netmap.Map, enrollment string) time.Duration {
	if m == nil {
		return 0
	}
	workspace := m.WorkspaceName != "" || m.Network.WorkspaceName != "" || enrollment == EnrollmentMulties
	if !workspace {
		return 0
	}
	if m.ValidForSeconds > 0 {
		return time.Duration(m.ValidForSeconds) * time.Second
	}
	return defaultMapValidity
}

// mapReceipt is when this run last received a map from control.
type mapReceipt struct {
	at   time.Time     // with Go's monotonic reading
	boot time.Duration // bootclock.Elapsed at the same moment; 0 where there is none
}

func receiptNow() mapReceipt { return mapReceipt{at: time.Now(), boot: bootclock.Elapsed()} }

// mapAge is the longest of the three elapsed readings. A negative one (the
// wall clock set back, or no boot clock) never shortens it.
func mapAge(mono, wall, boot time.Duration) time.Duration {
	age := mono
	if wall > age {
		age = wall
	}
	if boot > age {
		age = boot
	}
	return age
}

func (r mapReceipt) age(now time.Time) time.Duration {
	if r.at.IsZero() {
		return 0
	}
	var boot time.Duration
	if r.boot > 0 {
		if b := bootclock.Elapsed(); b > 0 {
			boot = b - r.boot
		}
	}
	return mapAge(now.Sub(r.at), now.Round(0).Sub(r.at.Round(0)), boot)
}

// noteMap records a map just received from control: its validity starts
// again and a run-out map is no longer reported.
func (d *Daemon) noteMap(m *netmap.Map) {
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.mapReceived = receiptNow()
	d.mapValid = mapValidity(m, d.state.Enrollment)
	d.stale = false
}

// isStale reports whether the last map ran out and its peers were dropped.
func (d *Daemon) isStale() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stale
}

// freshnessLocked drops the peers of a map that has run out, with applyMu
// held, and says when to look again (zero: no deadline).
func (d *Daemon) freshnessLocked(now time.Time) time.Time {
	if d.mapValid <= 0 || d.mapReceived.at.IsZero() {
		return time.Time{}
	}
	age := d.mapReceived.age(now)
	if age < d.mapValid {
		return now.Add(d.mapValid - age)
	}
	m := d.currentMap()
	if m == nil || d.isStale() {
		return time.Time{}
	}
	d.mu.Lock()
	d.stale = true
	d.mu.Unlock()
	withdrawn := *m
	withdrawn.Peers, withdrawn.Seen = nil, nil
	d.sharing.Suspend()
	d.applyMapLocked(&withdrawn)
	return time.Time{}
}
