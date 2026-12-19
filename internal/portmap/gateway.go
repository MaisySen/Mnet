package portmap

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// DefaultGateways is the system's IPv4 default gateways where a program may
// read them: Linux's /proc/net/route. Android refuses an app that file on
// recent versions, and other systems keep it elsewhere; there the result is
// empty, and LikelyGateways and UPnP discovery stand in.
func DefaultGateways() []netip.Addr {
	raw, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return nil
	}
	return parseProcRoute(raw)
}

// maxGateways bounds the gateways one round asks.
const maxGateways = 4

// parseProcRoute reads the default routes' gateways from /proc/net/route:
// a destination of 0, the gateway flag (RTF_GATEWAY, 0x2) set, the gateway
// in host byte order, which is little-endian on every system Mnet runs on.
func parseProcRoute(raw []byte) []netip.Addr {
	var out []netip.Addr
	s := bufio.NewScanner(bytes.NewReader(raw))
	for s.Scan() && len(out) < maxGateways {
		f := strings.Fields(s.Text())
		if len(f) < 4 || f[1] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&0x2 == 0 {
			continue
		}
		b, err := hex.DecodeString(f[2])
		if err != nil || len(b) != 4 {
			continue
		}
		var a [4]byte
		binary.LittleEndian.PutUint32(a[:], binary.BigEndian.Uint32(b))
		if gw := netip.AddrFrom4(a); gw.IsPrivate() && !slices.Contains(out, gw) {
			out = append(out, gw)
		}
	}
	return out
}

// LikelyGateways is where a home router most likely is for each private
// IPv4 address of this device: the first address of its /24, such as
// 192.168.1.1 or 10.0.0.1. Asking a host there that is not a router costs
// one unanswered datagram.
func LikelyGateways(local []netip.Addr) []netip.Addr {
	var out []netip.Addr
	for _, a := range local {
		a = a.Unmap()
		if !a.Is4() || !a.IsPrivate() {
			continue
		}
		b := a.As4()
		b[3] = 1
		if gw := netip.AddrFrom4(b); gw != a && !slices.Contains(out, gw) && len(out) < maxGateways {
			out = append(out, gw)
		}
	}
	return out
}
