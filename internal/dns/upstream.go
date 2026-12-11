package dns

import (
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

const defaultUpstream = "1.1.1.1:53"

// upstreamRecheck is the shortest time between two looks at the resolver
// file, so forwarding costs at most one stat per interval.
const upstreamRecheck = 2 * time.Second

// upstreamSource is the forwarding target taken from a resolver file. The
// file is rewritten when the machine moves to another network, so the choice
// follows it rather than staying with the first network's resolver.
type upstreamSource struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	fixed   bool        // tests: server is set and the file is never read
	checked time.Time   // last look at the file; zero before the first
	seen    os.FileInfo // file the current choice was read from; nil when absent
	fresh   bool        // seen was modified within one interval of being read
	server  string
	reads   int // file reads, for tests
}

// systemUpstream follows the host resolver configuration.
var systemUpstream = &upstreamSource{path: "/etc/resolv.conf", now: time.Now}

// upstreamServer picks the first nameserver from /etc/resolv.conf,
// defaulting to Cloudflare when there is none (Windows, containers).
func upstreamServer() string { return systemUpstream.current() }

func (u *upstreamSource) current() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.fixed {
		return u.server
	}
	now := u.now()
	if since := now.Sub(u.checked); !u.checked.IsZero() && since >= 0 && since < upstreamRecheck {
		return u.server
	}
	u.checked = now
	info, err := os.Stat(u.path)
	if err != nil {
		u.seen, u.server = nil, defaultUpstream
		return u.server
	}
	// Resolver managers replace the file by rename or rewrite it in place.
	// A file read while it was still fresh may have been rewritten within one
	// timestamp step at the same size, so that read is not trusted twice.
	if u.seen != nil && !u.fresh && os.SameFile(u.seen, info) && u.seen.ModTime().Equal(info.ModTime()) && u.seen.Size() == info.Size() {
		return u.server
	}
	u.reads++
	b, err := os.ReadFile(u.path)
	if err != nil {
		u.seen, u.server = nil, defaultUpstream
		return u.server
	}
	u.seen, u.server = info, chooseUpstream(string(b))
	age := now.Sub(info.ModTime())
	u.fresh = age < upstreamRecheck && age > -upstreamRecheck
	return u.server
}

// Never forward a request back into either Mnet resolver address range.
func chooseUpstream(config string) string {
	mesh := netip.MustParsePrefix("100.64.0.0/10")
	for _, line := range strings.Split(config, "\n") {
		f := strings.Fields(line)

		if len(f) < 2 || f[0] != "nameserver" {
			continue
		}
		ip, err := netip.ParseAddr(f[1])
		if err != nil || ip.Unmap().String() == LocalIPv4 || mesh.Contains(ip.Unmap()) {
			continue
		}
		return net.JoinHostPort(ip.String(), "53")
	}
	return defaultUpstream
}
