package daemon

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"fintex.au/mnet/internal/ifacectl"
	"fintex.au/mnet/internal/netmap"
)

// Tests replace it: they have no kernel interface.
var readdressInterface = ifacectl.Readdress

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
	if err := d.listenDNSLocked(addr); err != nil {
		log.Printf("mnetd: private DNS listener not started; trying again, details stay in local status")
	}
}
