// Package ifacectl gives the TUN device its address and route with the
// operating system's own tools.
package ifacectl

import (
	"fmt"
	"net/netip"
	"os/exec"
	"runtime"
	"slices"
)

// PacketSizeError is an interface that has its address, but on which Windows
// goes on sending packets that Mnet cannot carry. The mesh works for all that
// is small.
type PacketSizeError struct {
	Ifname string
	MTU    int
	Err    error
}

func (e *PacketSizeError) Error() string {
	return fmt.Sprintf("Windows did not take Mnet's packet size (MTU %d) for %s, so large transfers may stall: %v", e.MTU, e.Ifname, e.Err)
}

func (e *PacketSizeError) Unwrap() error { return e.Err }

// runner runs a command of the operating system. Tests replace it.
type runner func(c ...string) error

func run(c ...string) error {
	out, err := exec.Command(c[0], c[1:]...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %v: %s", c, err, out)
	}
	return nil
}

// Configure sets addr (for example 100.64.0.5) on the interface and routes
// the whole 100.64.0.0/10 mesh range to it. A *PacketSizeError says that this
// is done and only the packet size is not.
func Configure(ifname, addr string, mtu int) error {
	return configure(runtime.GOOS, run, ifname, addr, mtu)
}

func configure(goos string, run runner, ifname, addr string, mtu int) error {
	if addr == "" {
		return fmt.Errorf("no address assigned yet")
	}
	var cmds [][]string
	last := func() error { return nil }
	switch goos {
	case "linux":
		cmds = [][]string{
			{"ip", "link", "set", "dev", ifname, "mtu", fmt.Sprint(mtu)},
			{"ip", "addr", "replace", addr + "/10", "dev", ifname},
			{"ip", "link", "set", "dev", ifname, "up"},
			{"ip", "route", "replace", "100.64.0.0/10", "dev", ifname},
		}
	case "darwin":
		cmds = [][]string{
			{"ifconfig", ifname, "mtu", fmt.Sprint(mtu)},
			{"ifconfig", ifname, "inet", addr, addr, "netmask", "255.192.0.0", "up"},
			{"route", "-n", "add", "-net", "100.64.0.0/10", "-interface", ifname},
		}
	case "windows":
		// A new Wintun adapter takes packets of up to 65535 bytes. Before the
		// address, so that no connection begins with that. For IPv4 alone:
		// Mnet carries no IPv6, and where that is off the command would fail.
		// Not kept by Windows, since each start makes a new adapter.
		//
		// Without dadtransmits=0 Windows asks the network for some seconds
		// whether another has the address, and lets no program listen on it
		// until then. Nobody could answer: the control plane gives each address
		// once, and only Mnet's own packets pass the adapter.
		set := []string{"netsh", "interface", "ipv4", "set", "interface", "interface=" + ifname, fmt.Sprintf("mtu=%d", mtu)}
		if err := run(append(slices.Clone(set), "dadtransmits=0", "store=active")...); err != nil {
			// Which of the two was refused is not known. Without the second the
			// address only takes longer, so the size is what is worth a warning.
			last = func() error {
				if err := run(append(set, "store=active")...); err != nil {
					return &PacketSizeError{ifname, mtu, err}
				}
				return nil
			}
		}
		cmds = [][]string{
			{"netsh", "interface", "ip", "set", "address", "name=" + ifname, "static", addr, "255.192.0.0"},
		}
	default:
		return fmt.Errorf("unsupported platform %s", goos)
	}
	for _, c := range cmds {
		if err := run(c...); err != nil {
			return err
		}
	}
	return last()
}

// Readdress moves a configured interface from one mesh address to another and
// keeps the routes already installed on it. Its *PacketSizeError is
// Configure's.
func Readdress(ifname, old, addr string, mtu int) error {
	return readdress(runtime.GOOS, run, ifname, old, addr, mtu)
}

func readdress(goos string, run runner, ifname, old, addr string, mtu int) error {
	for _, a := range []string{old, addr} {
		if ip, err := netip.ParseAddr(a); err != nil || !ip.Is4() {
			return fmt.Errorf("invalid mesh address %q", a)
		}
	}
	switch goos {
	case "linux":
		// The kernel drops every route of an interface that loses its last
		// address, and drops a same-subnet secondary address together with its
		// primary. Hold the new address as a host address while the old one
		// goes. Flushing an address that is already gone succeeds, so a failed
		// move can be retried.
		if err := run("ip", "addr", "replace", addr+"/32", "dev", ifname); err != nil {
			return err
		}
		if err := run("ip", "-4", "addr", "flush", "dev", ifname, "to", old+"/32"); err != nil {
			return err
		}
		if err := configure(goos, run, ifname, addr, mtu); err != nil {
			return err
		}
		return run("ip", "addr", "del", addr+"/32", "dev", ifname)
	case "darwin":
		// Either removal may find nothing left to remove after an earlier
		// partial move; Configure reports what is actually wrong.
		_ = run("ifconfig", ifname, "inet", old, "-alias")
		_ = run("route", "-n", "delete", "-net", "100.64.0.0/10", "-interface", ifname)
	}
	return configure(goos, run, ifname, addr, mtu)
}
