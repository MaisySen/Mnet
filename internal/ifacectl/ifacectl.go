// Package ifacectl gives the TUN device its address and route with the
// operating system's own tools.
package ifacectl

import (
	"fmt"
	"net/netip"
	"os/exec"
	"runtime"
)

// Configure sets addr (for example 100.64.0.5) on the interface and routes
// the whole 100.64.0.0/10 mesh range to it.
func Configure(ifname, addr string, mtu int) error {
	if addr == "" {
		return fmt.Errorf("no address assigned yet")
	}
	var cmds [][]string
	switch runtime.GOOS {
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
		cmds = [][]string{
			{"netsh", "interface", "ip", "set", "address", "name=" + ifname, "static", addr, "255.192.0.0"},
		}
	default:
		return fmt.Errorf("unsupported platform %s", runtime.GOOS)
	}
	for _, c := range cmds {
		out, err := exec.Command(c[0], c[1:]...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %v: %s", c, err, out)
		}
	}
	return nil
}

// Readdress moves a configured interface from one mesh address to another and
// keeps the routes already installed on it.
func Readdress(ifname, old, addr string, mtu int) error {
	for _, a := range []string{old, addr} {
		if ip, err := netip.ParseAddr(a); err != nil || !ip.Is4() {
			return fmt.Errorf("invalid mesh address %q", a)
		}
	}
	run := func(c ...string) error {
		out, err := exec.Command(c[0], c[1:]...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %v: %s", c, err, out)
		}
		return nil
	}
	switch runtime.GOOS {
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
		if err := Configure(ifname, addr, mtu); err != nil {
			return err
		}
		return run("ip", "addr", "del", addr+"/32", "dev", ifname)
	case "darwin":
		// Either removal may find nothing left to remove after an earlier
		// partial move; Configure reports what is actually wrong.
		_ = run("ifconfig", ifname, "inet", old, "-alias")
		_ = run("route", "-n", "delete", "-net", "100.64.0.0/10", "-interface", ifname)
	}
	return Configure(ifname, addr, mtu)
}
