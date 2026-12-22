package daemon

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"fintex.au/mnet/internal/dns"
	"fintex.au/mnet/internal/ifacectl"
	"fintex.au/mnet/internal/netmap"
)

// Tests replace these: they have no kernel interface and no port 53.
var (
	readdressInterface = ifacectl.Readdress
	listenMeshDNS      = func(addr string) (*dns.Server, error) {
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
)

const meshAddressError = "move to new mesh address: "

// followMeshAddressLocked moves a managed interface and its DNS listener when
// the control plane gives this running node a different mesh address, as it
// does when a deleted node enrolls again. Peers send only to the address in
// their map. A failed move is retried with the next applied map. A tunnel the
// daemon was handed keeps the address its owner gave it. Caller holds applyMu.
func (d *Daemon) followMeshAddressLocked(m *netmap.Map) {
	addr := m.Self.IPv4
	if !d.cfg.ManagedIface || d.meshAddr == "" || addr == "" || addr == d.meshAddr {
		return
	}
	var sizeErr *ifacectl.PacketSizeError // the address is moved all the same
	if err := readdressInterface(d.actualInterfaceName(), d.meshAddr, addr, MTU); err != nil && !errors.As(err, &sizeErr) {
		d.setErr(fmt.Errorf(meshAddressError+"%w", err))
		return
	}
	d.meshAddr = addr
	d.mu.Lock()
	if strings.HasPrefix(d.lastErr, meshAddressError) {
		d.lastErr = ""
	}
	d.mu.Unlock()
	d.warnSize(sizeErr)
	log.Printf("mnetd: control plane assigned a new mesh address; interface moved")
	if d.localDNS != nil {
		return // the tunnel-local resolver address does not depend on it
	}
	if d.dns != nil {
		d.dns.Close()
		d.dns = nil
	}
	srv, err := listenMeshDNS(addr)
	d.mu.Lock()
	d.dnsErr = ""
	if err != nil {
		d.dnsErr = err.Error()
	}
	d.mu.Unlock()
	if err != nil {
		log.Printf("mnetd: private DNS listener unavailable; details stay in local status")
		return
	}
	d.dns = srv
}
