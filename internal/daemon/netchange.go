package daemon

// Recovery when the machine moves to another network: Wi-Fi to cellular, a
// cable pulled, a laptop waking somewhere else. A connection opened on the
// old network does not fail, it goes silent, and its owner only notices at
// a timeout: 70 seconds for the control long poll, 100 for the relay.
// Instead every loop that holds such a connection is told about the change
// and replaces it at once.
//
// Signs of a change come from the kernel (Linux), from a poll of the
// interface addresses (other systems) and from the phone apps' own network
// callbacks (NetworkChanged). They all feed one netChanges, which turns a
// burst of signs into one change.

import (
	"context"
	"net"
	"slices"
	"sync"
	"time"
)

// networkSettle is how long the daemon waits after the first sign of a
// change. A move between networks shows as a burst: links go down and come
// up, addresses are removed and assigned, and several sources report the
// same move. All of it inside the window is one change.
const networkSettle = 2 * time.Second

// addressPollInterval is how often a system without a kernel feed compares
// its interface addresses.
const addressPollInterval = 5 * time.Second

// netChanges tells every subscriber once per settled network change.
type netChanges struct {
	settle time.Duration
	// before runs once per change, ahead of every subscriber.
	before func()
	raw    chan struct{} // a sign of change that has not been settled yet

	mu   sync.Mutex
	subs []chan struct{}
}

func newNetChanges(settle time.Duration) *netChanges {
	return &netChanges{settle: settle, raw: make(chan struct{}, 1)}
}

// signal reports one sign of a change. It never blocks and may be called
// from any goroutine, any number of times.
func (n *netChanges) signal() {
	select {
	case n.raw <- struct{}{}:
	default:
	}
}

// subscribe returns a channel that receives once per settled change. A
// subscriber that is busy finds the change waiting when it next looks;
// changes it did not look at in between count as that one.
func (n *netChanges) subscribe() <-chan struct{} {
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	n.subs = append(n.subs, ch)
	n.mu.Unlock()
	return ch
}

// run settles signs into changes until ctx ends.
func (n *netChanges) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.raw:
		}
		waitContext(ctx, n.settle)
		if ctx.Err() != nil {
			return
		}
		// Signs that arrived inside the window belong to this change.
		select {
		case <-n.raw:
		default:
		}
		if n.before != nil {
			n.before()
		}
		n.mu.Lock()
		for _, ch := range n.subs {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
		n.mu.Unlock()
	}
}

// NetworkChanged tells a running daemon that the machine's network changed.
// Phone apps call it from their own network callback. It is cheap, never
// blocks, may be called from any thread and does nothing while the daemon
// is not running. Calls close together, and the daemon's own detection of
// the same move, count as one change.
func (d *Daemon) NetworkChanged() {
	if n := d.net.Load(); n != nil {
		n.signal()
	}
}

// networkChanges subscribes the calling loop to this start's changes. The
// channel never fires for a loop that runs without a start.
func (d *Daemon) networkChanges() <-chan struct{} {
	if n := d.net.Load(); n != nil {
		return n.subscribe()
	}
	return nil
}

// untilChange runs call and, if the network changes before it returns,
// cancels it and waits for it to return. It reports whether that happened.
// call may still have finished its work: the caller looks at its result.
func untilChange(ctx context.Context, changes <-chan struct{}, call func(context.Context)) (changed bool) {
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call(callCtx)
	}()
	select {
	case <-done:
		return false
	case <-changes:
		cancel()
		<-done
		return true
	}
}

// pause waits for d, unless ctx ends or the network changes first.
func pause(ctx context.Context, changes <-chan struct{}, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-changes:
	case <-t.C:
	}
}

// addressWatch remembers the set of addresses the machine had when it was
// last looked at, and tells when a new look differs.
type addressWatch struct {
	read func() ([]string, error)

	mu    sync.Mutex
	last  []string
	known bool
}

// changed looks at the addresses and reports whether the set differs from
// the one seen before. The first look has nothing to differ from, and a
// look that fails reports nothing and is forgotten.
func (w *addressWatch) changed() bool { return w.look(true) }

// rebase looks at the addresses without reporting: what they are now is
// what the daemon has just recovered onto.
func (w *addressWatch) rebase() { w.look(false) }

func (w *addressWatch) look(report bool) bool {
	set, err := w.read()
	if err != nil {
		return false
	}
	set = slices.Clone(set)
	slices.Sort(set)
	set = slices.Compact(set)
	w.mu.Lock()
	defer w.mu.Unlock()
	differs := w.known && !slices.Equal(set, w.last)
	w.last, w.known = set, true
	return report && differs
}

// listed reports whether any look has succeeded.
func (w *addressWatch) listed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.known
}

// pollAddresses compares the addresses every interval until ctx ends and
// calls changed for each difference. It gives up on a system that never
// lists its addresses.
func pollAddresses(ctx context.Context, interval time.Duration, w *addressWatch, changed func()) {
	// A list that cannot be read at the start is not coming: an app sandbox
	// that refuses it refuses it every time. The phone app's own callback
	// is the source there.
	const patience = 3
	w.rebase()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for looks := 1; ; looks++ {
		if !w.listed() && looks >= patience {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if w.changed() {
			changed()
		}
	}
}

// underlayAddresses lists the addresses this machine could reach its LAN or
// the internet from, one "interface address" entry each. Interfaces that
// are down or have no carrier, loopback and link-local addresses, and the
// mesh address itself do not count.
func underlayAddresses(meshIP string) ([]string, error) {
	mesh := net.ParseIP(meshIP)
	usable := func(name string, addrs []net.Addr) []string {
		var out []string
		for _, a := range addrs {
			ip, _, err := net.ParseCIDR(a.String())
			if err != nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() || ip.Equal(mesh) {
				continue
			}
			out = append(out, name+" "+ip.String())
		}
		return out
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		// Some systems refuse the interface list to an app and still give
		// the addresses.
		addrs, addrErr := net.InterfaceAddrs()
		if addrErr != nil {
			return nil, err
		}
		return usable("", addrs), nil
	}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagRunning == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		out = append(out, usable(iface.Name, addrs)...)
	}
	slices.Sort(out)
	return out, nil
}
