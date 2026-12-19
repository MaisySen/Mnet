package daemon

import (
	"context"
	"net/netip"
	"slices"
	"testing"
	"time"

	"fintex.au/mnet/internal/portmap"
)

// A router's port mapping. At home, behind a router that offers PCP,
// NAT-PMP or UPnP, the device asks it to forward the WireGuard port, and
// offers the forwarded port to its peers beside what STUN found: a peer can
// then reach it directly even where no hole punch gets through. On mobile
// data, and on most networks away from home, nothing answers, and the
// device asks again only after a change of network or half an hour.

const (
	// mappingLifetime is what the router is asked to keep a mapping for;
	// it is renewed when half of what the router granted has passed.
	mappingLifetime = 2 * time.Hour
	// mappingRetry is the wait after no router offered a mapping.
	mappingRetry = 30 * time.Minute
	// mappingRelease bounds the release when the device stops or moves.
	mappingRelease = time.Second
)

// portmapper is how this device asks its router: the stand-in a test gave,
// or, outside tests, the system's gateways and the likely ones. A test that
// gave none never asks a real router.
func (d *Daemon) portmapper() *portmap.Client {
	if d.portmap != nil {
		return d.portmap
	}
	if testing.Testing() {
		return nil
	}
	return &portmap.Client{Gateways: d.gateways}
}

// gateways are the system's default gateways and, where the system does not
// say (phones, most computers), the likely router of each private network.
func (d *Daemon) gateways() []netip.Addr {
	out := portmap.DefaultGateways()
	meshIP := ""
	if m := d.currentMap(); m != nil {
		meshIP = m.Self.IPv4
	}
	for _, gw := range portmap.LikelyGateways(d.localAddresses(meshIP)) {
		if !slices.Contains(out, gw) {
			out = append(out, gw)
		}
	}
	return out
}

// mappedEndpoint is the router's forwarded address and port, "" for none.
func (d *Daemon) mappedEndpoint() string {
	if ap := d.mapped.Load(); ap != nil {
		return ap.String()
	}
	return ""
}

func (d *Daemon) setMapped(m *portmap.Mapping) {
	var next *netip.AddrPort
	if m != nil {
		ext := m.External
		next = &ext
	}
	before := d.mappedEndpoint()
	d.mapped.Store(next)
	if d.mappedEndpoint() != before {
		// Tell peers now, not at the next 45-second round.
		select {
		case d.rediscover <- struct{}{}:
		default:
		}
	}
}

// publicMapping is the mapping worth offering: only one whose external
// address is the public IPv4 address STUN saw. Behind a second NAT (a
// router behind the carrier's) the router's external address is not the
// internet's view of the device, and its forwarded port leads nowhere.
func publicMapping(external netip.AddrPort, stun4 string) string {
	seen, err := netip.ParseAddrPort(stun4)
	if err != nil || !external.IsValid() || external.Addr().Unmap() != seen.Addr().Unmap() {
		return ""
	}
	return external.String()
}

// renewAfter is when to renew a mapping the router granted for lifetime.
func renewAfter(lifetime time.Duration) time.Duration {
	return min(max(lifetime/2, time.Minute), time.Hour)
}

// portmapLoop holds a mapping for the WireGuard port while the device runs,
// and releases it when the device stops or leaves the network it was made
// on.
func (d *Daemon) portmapLoop(ctx context.Context) {
	client := d.portmapper()
	if client == nil || d.bind == nil {
		return
	}
	changes := d.networkChanges()
	var held *portmap.Mapping
	release := func() {
		if held != nil {
			stop, cancel := context.WithTimeout(context.Background(), mappingRelease)
			_ = held.Release(stop)
			cancel()
			held = nil
		}
		d.setMapped(nil)
	}
	defer release()
	for {
		var m *portmap.Mapping
		var err error
		if held != nil {
			m, err = held.Renew(ctx, mappingLifetime)
		} else {
			m, err = client.Map(ctx, d.bind.Port(), mappingLifetime)
		}
		wait := mappingRetry
		if err == nil {
			held = m
			wait = renewAfter(m.Lifetime)
			d.setMapped(m)
		} else {
			held = nil
			d.setMapped(nil)
		}
		if ctx.Err() != nil {
			return
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-changes:
			// The router the mapping was made on may be gone. Release it
			// while it may still be reached, and ask on the new network.
			t.Stop()
			release()
		case <-t.C:
		}
	}
}
