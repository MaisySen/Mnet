package ifacectl

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// recorder keeps the commands, and fails those that have a word.
func recorder(failing string) (runner, *[]string) {
	var said []string
	return func(c ...string) error {
		line := strings.Join(c, " ")
		said = append(said, line)
		if failing != "" && strings.Contains(line, failing) {
			return errors.New("refused")
		}
		return nil
	}, &said
}

const (
	windowsSize    = "netsh interface ipv4 set interface interface=mnet0 mtu=1280 dadtransmits=0 store=active"
	windowsRetry   = "netsh interface ipv4 set interface interface=mnet0 mtu=1280 store=active"
	windowsAddress = "netsh interface ip set address name=mnet0 static 100.64.0.5 255.192.0.0"
)

func TestWindowsGetsThePacketSizeBeforeTheAddress(t *testing.T) {
	for name, set := range map[string]func(runner) error{
		"first":   func(r runner) error { return configure("windows", r, "mnet0", "100.64.0.5", 1280) },
		"another": func(r runner) error { return readdress("windows", r, "mnet0", "100.64.0.2", "100.64.0.5", 1280) },
	} {
		run, said := recorder("")
		if err := set(run); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if want := []string{windowsSize, windowsAddress}; !slices.Equal(*said, want) {
			t.Errorf("%s address: ran %q, want %q", name, *said, want)
		}

		// Without the size the address is set all the same, and it is said.
		run, said = recorder("mtu=")
		err := set(run)
		var size *PacketSizeError
		if !errors.As(err, &size) || !strings.Contains(err.Error(), "MTU 1280") || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: %v", name, err)
		}
		if want := []string{windowsSize, windowsAddress, windowsRetry}; !slices.Equal(*said, want) {
			t.Errorf("%s: without the size ran %q, want %q", name, *said, want)
		}

		// When it is the other setting that Windows refuses, the size is set and
		// nothing is wrong with it.
		run, said = recorder("dadtransmits")
		if err := set(run); err != nil {
			t.Errorf("%s: the size is said to be wrong, and only the other setting is: %v", name, err)
		}
		if want := []string{windowsSize, windowsAddress, windowsRetry}; !slices.Equal(*said, want) {
			t.Errorf("%s: without the other setting ran %q, want %q", name, *said, want)
		}

		// Without the address there is no mesh, whatever became of the size.
		run, _ = recorder("netsh")
		if err := set(run); err == nil || errors.As(err, &size) {
			t.Errorf("%s: no address gives %v", name, err)
		}
	}
}

func TestLinuxAndMacCommands(t *testing.T) {
	for _, c := range []struct {
		goos string
		want []string
	}{
		{"linux", []string{"ip link set dev mnet0 mtu 1280", "ip addr replace 100.64.0.5/10 dev mnet0", "ip link set dev mnet0 up", "ip route replace 100.64.0.0/10 dev mnet0"}},
		{"darwin", []string{"ifconfig mnet0 mtu 1280", "ifconfig mnet0 inet 100.64.0.5 100.64.0.5 netmask 255.192.0.0 up", "route -n add -net 100.64.0.0/10 -interface mnet0"}},
	} {
		run, said := recorder("")
		if err := configure(c.goos, run, "mnet0", "100.64.0.5", 1280); err != nil || !slices.Equal(*said, c.want) {
			t.Errorf("%s: ran %q (%v), want %q", c.goos, *said, err, c.want)
		}
	}
	run, _ := recorder("")
	if err := configure("plan9", run, "mnet0", "100.64.0.5", 1280); err == nil {
		t.Error("an unknown system is configured")
	}
}
