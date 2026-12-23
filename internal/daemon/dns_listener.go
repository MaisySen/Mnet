package daemon

import (
	"context"
	"log"
	"time"

	"fintex.au/mnet/internal/dns"
)

// Tests replace these: they have no port 53, and no time.
var (
	listenMeshDNS = func(addr string) (*dns.Server, error) {
		s, err := dns.New(addr)
		if err != nil {
			return nil, err
		}
		if err := s.Start(); err != nil {
			s.Close()
			return nil, err
		}
		return s, nil
	}
	// dnsRetryFirst is the wait after a listener that did not start, doubled
	// up to dnsRetryMost.
	dnsRetryFirst = 250 * time.Millisecond
	dnsRetryMost  = time.Minute
)

// listenDNSLocked starts the DNS listener on the mesh address of a managed
// interface. When that fails dnsLoop tries again: the system may not have the
// address ready, or another program may hold the port. Caller holds applyMu.
func (d *Daemon) listenDNSLocked(addr string) error {
	err := d.tryDNSLocked(addr)
	if err != nil {
		select {
		case d.dnsAgain <- struct{}{}:
		default:
		}
	}
	return err
}

func (d *Daemon) tryDNSLocked(addr string) error {
	srv, err := listenMeshDNS(addr)
	d.mu.Lock()
	d.dnsErr = ""
	if err != nil {
		d.dnsErr = err.Error()
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	d.dns = srv
	return nil
}

// dnsLoop starts the DNS listener that did not start when it should have. The
// waits begin anew when that happens again meanwhile: the address is another.
func (d *Daemon) dnsLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.dnsAgain:
		}
		wait := time.NewTimer(dnsRetryFirst)
		for next, done := 2*dnsRetryFirst, false; !done; {
			select {
			case <-ctx.Done():
				wait.Stop()
				return
			case <-d.dnsAgain:
				wait.Reset(dnsRetryFirst)
				next = 2 * dnsRetryFirst
			case <-wait.C:
				if done = d.retryDNS(ctx); !done {
					wait.Reset(min(next, dnsRetryMost))
					next = min(2*next, dnsRetryMost)
				}
			}
		}
	}
}

// retryDNS reports whether there is nothing left to try.
func (d *Daemon) retryDNS(ctx context.Context) bool {
	d.applyMu.Lock()
	defer d.applyMu.Unlock()
	if ctx.Err() != nil || d.dns != nil || d.localDNS != nil || !d.cfg.ManagedIface || d.meshAddr == "" {
		return true
	}
	if d.tryDNSLocked(d.meshAddr) != nil {
		return false
	}
	if m := d.currentMap(); m != nil {
		d.applyMapLocked(m) // it knows no names yet
	}
	log.Printf("mnetd: private DNS listener ready")
	return true
}
