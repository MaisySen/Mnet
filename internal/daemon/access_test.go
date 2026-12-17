package daemon

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/meshfilter"
	"fintex.au/mnet/internal/multies"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

func keyOf(n byte) string {
	b := make([]byte, 32)
	b[0] = n
	return base64.StdEncoding.EncodeToString(b)
}

// workspaceDaemon is a running node with a workspace map, without a tunnel.
func workspaceDaemon(t *testing.T, m *netmap.Map) *Daemon {
	t.Helper()
	d, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close(); d.sharing.Close() })
	d.state.Enrollment, d.state.NodeID, d.state.Server = EnrollmentMulties, "node-1", "https://control.test"
	d.status, d.lastMap = "up", m
	return d
}

func workspaceMap() *netmap.Map {
	return &netmap.Map{Access: 1, WorkspaceName: "Fixture",
		Self: netmap.Node{Approved: true, IPv4: "100.64.0.1", DeviceID: "enr_me", OwnerID: "usr_bidur", Platform: "android",
			Sharing: &netmap.Sharing{Rev: 3, AlwaysAllowed: true, Grants: []access.Grant{{Kind: "mine", Level: "control"}, {Kind: "person", ID: "usr_sam", Level: "view"}}}},
		Peers: []netmap.Node{
			{Name: "tablet", Approved: true, IPv4: "100.64.0.2", PubKey: keyOf(2), DeviceID: "enr_tab", OwnerID: "usr_bidur", OwnerName: "Bidur", DeviceName: "Tablet", YourAccess: "control", TheirAccess: "control", AlwaysForMe: "view"},
			{Name: "sams", Approved: true, IPv4: "100.64.0.3", PubKey: keyOf(3), DeviceID: "enr_sam", OwnerID: "usr_sam", OwnerName: "Sam", DeviceName: "Sam's phone", YourAccess: "none", TheirAccess: "view", AlwaysForMe: "none"},
		},
		Seen: []netmap.SeenDevice{{ID: "enr_maya", Name: "Maya's PC", OwnerID: "usr_maya", OwnerName: "Maya", Platform: "windows", Online: true, LastSeen: time.UnixMilli(5), YourAccess: "see"}},
	}
}

func accessOf(d *Daemon) map[string]string {
	out := map[string]string{}
	for _, p := range d.SessionPeers() {
		out[p.Name] = p.YourAccess + "/" + p.TheirAccess
	}
	return out
}

func TestStatusShowsAccessAndHidesWhoMayOnlyView(t *testing.T) {
	d := workspaceDaemon(t, workspaceMap())
	st := d.Status()
	if len(st.Peers) != 1 || st.Peers[0].Name != "tablet" || st.Peers[0].DeviceID != "enr_tab" || st.Peers[0].YourAccess != "control" || st.Peers[0].TheirAccess != "control" || st.Peers[0].AlwaysForMe != "view" {
		t.Fatalf("peers %+v", st.Peers)
	}
	if want := (SeenStatus{DeviceID: "enr_maya", DeviceName: "Maya's PC", OwnerID: "usr_maya", OwnerName: "Maya", Platform: "windows", Online: true, LastSeenMS: 5, YourAccess: "see"}); len(st.Seen) != 1 || st.Seen[0] != want {
		t.Fatalf("seen %+v", st.Seen)
	}
	// The engine itself still knows Sam's phone: its packets have to work.
	if len(d.PeerStatuses()) != 2 {
		t.Fatal("the hidden peer is gone from the engine too")
	}
	if got := accessOf(d); got["sams"] != "none/view" || got["tablet"] != "control/control" {
		t.Fatalf("session peers %v", got)
	}
}

// A host is viewed only as far as both the map and its own sharing say.
func TestTheLowerOfMapAndOwnSharingCounts(t *testing.T) {
	for name, c := range map[string]struct {
		change       func(m *netmap.Map)
		tablet, sams string
	}{
		"as it is":               {func(m *netmap.Map) {}, "control/control", "none/view"},
		"a map that says more":   {func(m *netmap.Map) { m.Peers[1].TheirAccess = "control" }, "control/control", "none/view"},
		"a map that says less":   {func(m *netmap.Map) { m.Peers[1].TheirAccess = "see" }, "control/control", "none/see"},
		"no field":               {func(m *netmap.Map) { m.Peers[0].TheirAccess, m.Peers[0].YourAccess = "", "" }, "none/none", "none/view"},
		"an unknown level":       {func(m *netmap.Map) { m.Peers[0].TheirAccess, m.Peers[0].YourAccess = "root", "root" }, "none/none", "none/view"},
		"no sharing":             {func(m *netmap.Map) { m.Self.Sharing = nil }, "control/none", "none/none"},
		"malformed sharing":      {func(m *netmap.Map) { m.Self.Sharing = &netmap.Sharing{Malformed: true} }, "control/none", "none/none"},
		"an iPhone":              {func(m *netmap.Map) { m.Self.Platform = "ios" }, "control/see", "none/see"},
		"a server from before":   {func(m *netmap.Map) { m.Access = 0 }, "control/control", "none/none"},
		"from before, no owners": {func(m *netmap.Map) { m.Access, m.Self.OwnerID, m.Peers[0].OwnerID = 0, "", "" }, "none/none", "none/none"},
	} {
		m := workspaceMap()
		c.change(m)
		d := workspaceDaemon(t, m)
		if got := accessOf(d); got["tablet"] != c.tablet || got["sams"] != c.sams {
			t.Errorf("%s: %v", name, got)
		}
	}
	// A network that is not a workspace's has no access to speak of.
	m := &netmap.Map{Self: netmap.Node{Approved: true}, Peers: []netmap.Node{{Name: "pc", Approved: true, PubKey: keyOf(4), IPv4: "100.64.0.4"}}}
	d := workspaceDaemon(t, m)
	d.state.Enrollment = ""
	peers := d.SessionPeers()
	if len(peers) != 1 || peers[0] != (SessionPeer{Name: "pc", IPv4: "100.64.0.4", PublicKey: keyOf(4)}) || peers[0].Theirs() != access.Control || peers[0].Yours() != access.Control {
		t.Fatalf("invite network: %+v", peers)
	}
	if raw, _ := json.Marshal(peers); string(raw) != `[{"Name":"pc","IPv4":"100.64.0.4","PublicKey":"`+keyOf(4)+`"}]` {
		t.Fatalf("invite network: %s", raw)
	}
	if raw, _ := json.Marshal(d.Status().Peers); strings.Contains(string(raw), "access") {
		t.Fatalf("invite network: %s", raw)
	}
}

func TestSessionViewers(t *testing.T) {
	peers := []SessionPeer{{Name: "invite"}, {Name: "view", Workspace: true, TheirAccess: "view"}, {Name: "see", Workspace: true, TheirAccess: "see"}, {Name: "missing", Workspace: true}}
	names := func(asks bool) (out []string) {
		for _, p := range SessionViewers(peers, asks) {
			out = append(out, p.Name)
		}
		return
	}
	if got := strings.Join(names(true), ","); got != "invite,view" {
		t.Fatalf("asking host: %s", got)
	}
	if got := strings.Join(names(false), ","); got != "invite" {
		t.Fatalf("a host that cannot ask: %s", got)
	}
}

// meshPair is a real control server with two real engines on it whose only
// path is the relay. The tunnels are channels of raw packets.
type meshPair struct {
	t            *testing.T
	store        *control.Store
	hub          *relay.Hub
	host, viewer *Daemon
	hostTUN      *wire
	viewerTUN    *wire
	hostIP       netip.Addr
	viewerIP     netip.Addr
	rev          int64
}

// wire is the operating system's side of a tunnel. What arrives is always
// taken, as a system does: a tunnel nobody reads would hold up WireGuard.
type wire struct {
	Outbound chan []byte
	Inbound  chan []byte
}

func newWire(t *testing.T) (*wire, *tuntest.ChannelTUN) {
	tun := tuntest.NewChannelTUN()
	w := &wire{Outbound: tun.Outbound, Inbound: make(chan []byte, 256)}
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case <-done:
				return
			case pkt := <-tun.Inbound:
				select {
				case w.Inbound <- pkt:
				default:
				}
			}
		}
	}()
	return w, tun
}

const hostEnrollment, viewerEnrollment = "enr_host", "enr_viewer"

func newMeshPair(t *testing.T, workspace bool) *meshPair {
	t.Helper()
	noPublicStun(t)
	p := &meshPair{t: t, hub: relay.NewHub()}
	var err error
	if p.store, err = control.Open(t.TempDir() + "/control.json"); err != nil {
		t.Fatal(err)
	}
	server, _, err := control.NewServer(p.store, p.hub, "http://fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(server.Handler().ServeHTTP))
	t.Cleanup(ts.Close)
	join := func(enrollment, owner string) (*Daemon, *wire, netip.Addr) {
		dir := t.TempDir()
		st := &State{Server: ts.URL, NodeName: "node"}
		if err := st.EnsureKey(dir); err != nil {
			t.Fatal(err)
		}
		if workspace {
			done, err := p.store.EnrollMulties(control.MultiesEnrollment{WorkspaceID: "ws_1", WorkspaceName: "W", EnrollmentID: enrollment, OwnerID: owner, OwnerName: owner, DeviceName: enrollment, Platform: "android", PubKey: st.PublicKey})
			if err != nil {
				t.Fatal(err)
			}
			st.Network, st.NodeID, st.NodeToken, st.Enrollment = done.Network.ID, done.Response.NodeID, done.Response.NodeToken, EnrollmentMulties
		} else {
			network := p.store.Network("home")
			if network == nil {
				if network, err = p.store.CreateNetwork("home"); err != nil {
					t.Fatal(err)
				}
			}
			key, err := p.store.CreateAuthKey(network.ID, "", false, 0)
			if err != nil {
				t.Fatal(err)
			}
			got, err := p.store.Join(netmap.JoinRequest{Network: "home", Name: "node", PubKey: st.PublicKey, AuthKey: key.Key})
			if err != nil {
				t.Fatal(err)
			}
			st.Network, st.NodeID, st.NodeToken = network.ID, got.NodeID, got.NodeToken
		}
		if err := st.Save(dir); err != nil {
			t.Fatal(err)
		}
		outside, channel := newWire(t)
		d, err := New(Config{StateDir: dir, TUN: channel.TUN(), LocalDNS: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close(); d.sharing.Close() })
		d.SetLocalAddresses(nil) // nothing to reach it at but the relay
		if err := d.Up("", "", "", ""); err != nil {
			t.Fatal(err)
		}
		return d, outside, netip.MustParseAddr(d.Status().IPv4)
	}
	p.host, p.hostTUN, p.hostIP = join(hostEnrollment, "usr_bidur")
	p.viewer, p.viewerTUN, p.viewerIP = join(viewerEnrollment, "usr_sam")
	return p
}

// share sets what the host gives Sam. The viewer gives nothing.
func (p *meshPair) share(level string) {
	p.rev++
	grants := []access.Grant{}
	if level != "none" {
		grants = append(grants, access.Grant{Kind: "person", ID: "usr_sam", Level: level})
	}
	p.store.ApplySharing(map[string]*multies.Sharing{
		hostEnrollment:   {DeviceName: "Host", Sharing: netmap.Sharing{Rev: p.rev, Grants: grants, AlwaysAllowed: true}},
		viewerEnrollment: {DeviceName: "Viewer", Sharing: netmap.Sharing{Rev: 1, Grants: []access.Grant{}, AlwaysAllowed: true}},
	})
}

func rawIPv4(proto byte, src, dst netip.Addr, frag uint16, payload []byte) []byte {
	b := make([]byte, 20, 20+len(payload))
	b[0], b[8], b[9] = 0x45, 64, proto
	binary.BigEndian.PutUint16(b[2:], uint16(20+len(payload)))
	binary.BigEndian.PutUint16(b[6:], frag)
	copy(b[12:], src.AsSlice())
	copy(b[16:], dst.AsSlice())
	return append(b, payload...)
}

// rawTCP and rawUDP carry mark, by which the receiver knows them.
func rawTCP(src, dst netip.Addr, sport, dport uint16, flags, mark byte) []byte {
	b := make([]byte, 24)
	binary.BigEndian.PutUint16(b, sport)
	binary.BigEndian.PutUint16(b[2:], dport)
	b[12], b[13], b[20] = 5<<4, flags, mark
	return rawIPv4(6, src, dst, 0, b)
}

func rawUDP(src, dst netip.Addr, sport, dport uint16, mark byte) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint16(b, sport)
	binary.BigEndian.PutUint16(b[2:], dport)
	binary.BigEndian.PutUint16(b[4:], 12)
	b[8] = mark
	return rawIPv4(17, src, dst, 0, b)
}

// through sends a packet again and again until it comes out of the other
// tunnel or the time is up.
func through(from, to *wire, pkt []byte, limit time.Duration) bool {
	deadline := time.After(limit)
	for {
		select {
		case from.Outbound <- pkt:
		case <-deadline:
			return false
		}
		again := time.After(100 * time.Millisecond)
	wait:
		for {
			select {
			case got := <-to.Inbound:
				if bytes.Equal(got, pkt) {
					return true
				}
			case <-again:
				break wait
			case <-deadline:
				return false
			}
		}
	}
}

const longEnough, quick = 30 * time.Second, 700 * time.Millisecond

// Real packets between two engines: only sessions of who may view get in, and
// answers to what a device started itself.
func TestOnlyPermittedPacketsCrossBetweenEngines(t *testing.T) {
	p := newMeshPair(t, true)
	p.share("view")
	session := rawTCP(p.viewerIP, p.hostIP, 40000, 5909, 2, 1)
	if !through(p.viewerTUN, p.hostTUN, session, longEnough) {
		t.Fatal("a viewer cannot open a session")
	}
	for name, pkt := range map[string][]byte{
		"file sharing":           rawTCP(p.viewerIP, p.hostIP, 40000, 445, 2, 2),
		"udp to the port":        rawUDP(p.viewerIP, p.hostIP, 40000, 5909, 3),
		"udp elsewhere":          rawUDP(p.viewerIP, p.hostIP, 40000, 53, 4),
		"ping":                   tuntest.Ping(p.hostIP, p.viewerIP),
		"first fragment":         rawIPv4(6, p.viewerIP, p.hostIP, 0x2000, session[20:]),
		"later fragment":         rawIPv4(6, p.viewerIP, p.hostIP, 3, session[20:]),
		"another source":         rawTCP(netip.MustParseAddr("100.64.0.77"), p.hostIP, 40000, 5909, 2, 5),
		"the host as the source": rawTCP(p.hostIP, p.hostIP, 40000, 5909, 2, 6),
	} {
		if through(p.viewerTUN, p.hostTUN, pkt, quick) {
			t.Errorf("%s gets in", name)
		}
	}
	// The host may do nothing with the viewer, though they are paired.
	if through(p.hostTUN, p.viewerTUN, rawTCP(p.hostIP, p.viewerIP, 41000, 5909, 2, 7), quick) {
		t.Error("the other direction is open too")
	}
	// But it answers what the viewer asked, and the viewer answers nothing
	// the host asks.
	if !through(p.hostTUN, p.viewerTUN, rawTCP(p.hostIP, p.viewerIP, 5909, 40000, 0x12, 8), longEnough) {
		t.Error("an answer does not reach the viewer")
	}
	if through(p.hostTUN, p.viewerTUN, rawTCP(p.hostIP, p.viewerIP, 5909, 40001, 0x12, 9), quick) {
		t.Error("an answer nobody asked for reaches the viewer")
	}

	// Taken away: the open connection gets no further packet in, at most two
	// seconds later, over the relay.
	began := time.Now()
	p.share("see")
	for through(p.viewerTUN, p.hostTUN, rawTCP(p.viewerIP, p.hostIP, 40000, 5909, 16, 10), 50*time.Millisecond) {
		if time.Since(began) > 2*time.Second {
			t.Fatal("packets still get in two seconds after access was taken away")
		}
	}
	if st := p.viewer.Status(); len(st.Peers) != 0 {
		waitStatus(t, p.viewer, "the host only to be seen", func(st *Status) bool { return len(st.Peers) == 0 && len(st.Seen) == 1 })
	}
}

// An invite network is untouched: everything goes through, both ways.
func TestInviteNetworkIsNotFiltered(t *testing.T) {
	p := newMeshPair(t, false)
	if !through(p.viewerTUN, p.hostTUN, rawTCP(p.viewerIP, p.hostIP, 40000, 445, 2, 1), longEnough) {
		t.Fatal("no path")
	}
	for name, pkt := range map[string][]byte{"udp": rawUDP(p.viewerIP, p.hostIP, 1, 53, 2), "ping": tuntest.Ping(p.hostIP, p.viewerIP), "fragment": rawIPv4(17, p.viewerIP, p.hostIP, 0x2000, make([]byte, 16))} {
		if !through(p.viewerTUN, p.hostTUN, pkt, longEnough) {
			t.Errorf("%s is dropped", name)
		}
	}
	if !through(p.hostTUN, p.viewerTUN, rawTCP(p.hostIP, p.viewerIP, 40000, 22, 2, 3), longEnough) {
		t.Error("the other direction is closed")
	}
	if p.host.filter.Load().Enforcing() || p.viewer.filter.Load().Enforcing() {
		t.Error("the filter is on")
	}
}

// Sam lowers his access at the device, with the server out of reach: the next
// packet is judged by it.
func TestLoweringAtTheDeviceClosesItAtOnce(t *testing.T) {
	p := newMeshPair(t, true)
	p.share("control")
	if !through(p.viewerTUN, p.hostTUN, rawTCP(p.viewerIP, p.hostIP, 40000, 5909, 2, 1), longEnough) {
		t.Fatal("no session")
	}
	// The fixture server has no Multies: /api/sharing answers 404 there.
	if err := p.host.Sharing().SetGrant(t.Context(), "person", "usr_sam", "none"); err != nil {
		t.Fatal(err)
	}
	if through(p.viewerTUN, p.hostTUN, rawTCP(p.viewerIP, p.hostIP, 40000, 5909, 16, 2), quick) {
		t.Fatal("still open")
	}
	if got := accessOf(p.host); len(got) != 1 || !strings.HasSuffix(got["enr-viewer"], "/none") {
		t.Fatalf("session peers %v", got)
	}
}

// Before the first map, with no map, and after the workspace withdrew, a
// workspace device is closed and not merely unfiltered.
func TestWorkspaceDeviceIsClosedWithoutAMap(t *testing.T) {
	p := newMeshPair(t, true)
	p.share("control")
	if !through(p.viewerTUN, p.hostTUN, rawTCP(p.viewerIP, p.hostIP, 40000, 5909, 2, 1), longEnough) {
		t.Fatal("no session")
	}
	p.host.denyMap(&netmap.Map{})
	f := p.host.filter.Load()
	if !f.Enforcing() {
		t.Fatal("an empty map switched the filter off")
	}
	// Written as WireGuard would: the filter alone has to stop it.
	late := rawTCP(p.viewerIP, p.hostIP, 40000, 5909, 2, 3)
	if n, err := f.Write([][]byte{append(make([]byte, 16), late...)}, 16); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	for end := time.After(200 * time.Millisecond); ; {
		select {
		case got := <-p.hostTUN.Inbound:
			if bytes.Equal(got, late) {
				t.Fatal("let in without a map")
			}
		case <-end:
			return
		}
	}
}

func TestLeaveForgetsSharing(t *testing.T) {
	p := newMeshPair(t, true)
	p.share("control")
	waitStatus(t, p.viewer, "the host", func(st *Status) bool { return len(st.Peers) == 1 })
	if err := p.host.Sharing().SetGrant(t.Context(), "person", "usr_sam", "view"); err != nil {
		t.Fatal(err)
	}
	grants := []access.Grant{{Kind: "person", ID: "usr_sam", Level: "control"}}
	if got := p.host.Sharing().Limit(grants); got[0].Level != "view" {
		t.Fatal("fixture")
	}
	if _, err := p.host.Leave(); err != nil {
		t.Fatal(err)
	}
	if got := p.host.Sharing().Limit(grants); got[0].Level != "control" {
		t.Fatal("a lowered grant outlived the membership")
	}
	if p.host.workspace {
		t.Fatal("still a workspace device")
	}
}

// written is the tunnel's far side for a filter tested alone.
type written struct {
	tun.Device
	got [][]byte
}

func (w *written) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		w.got = append(w.got, append([]byte(nil), b[offset:]...))
	}
	return len(bufs), nil
}

// A computer that serves a subnet: only routes it offers and the owner
// approved, only for devices that may view it, never its own addresses there.
func TestServedSubnetIsForViewersOnly(t *testing.T) {
	m := workspaceMap()
	m.Peers[1].TheirAccess, m.Self.Sharing.Grants = "none", m.Self.Sharing.Grants[:1]
	m.Self.ApprovedRoutes = []string{"192.168.7.0/24", "10.9.0.0/16"}
	d := workspaceDaemon(t, m)
	d.state.AdvertiseRoutes = []string{"192.168.7.0/24", "10.8.0.0/16"}
	own := net.IPNet{IP: net.IPv4(192, 168, 7, 1), Mask: net.CIDRMask(24, 32)}
	d.ownPrefixes = func() ([]net.Addr, error) { return []net.Addr{&own}, nil }
	far := &written{}
	f := meshfilter.New(far)
	d.filter.Store(f)
	defer d.filter.Store(nil)
	tablet, sam := netip.MustParseAddr("100.64.0.2"), netip.MustParseAddr("100.64.0.3")
	arrives := func(src netip.Addr, dst string) bool {
		before := len(far.got)
		_, _ = f.Write([][]byte{rawTCP(src, netip.MustParseAddr(dst), 1, 445, 2, 1)}, 0)
		return len(far.got) > before
	}
	d.reguard()
	for _, c := range []struct {
		name string
		src  netip.Addr
		dst  string
		want bool
	}{
		{"a viewer to the subnet", tablet, "192.168.7.50", true},
		{"a device that may not view", sam, "192.168.7.50", false},
		{"its own address there", tablet, "192.168.7.1", false},
		{"everyone there", tablet, "192.168.7.255", false},
		{"offered, not approved", tablet, "10.8.0.1", false},
		{"approved, not offered", tablet, "10.9.0.1", false},
	} {
		if got := arrives(c.src, c.dst); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	d.ownPrefixes = func() ([]net.Addr, error) { return nil, errors.New("refused") }
	d.reguard()
	if arrives(tablet, "192.168.7.50") {
		t.Error("carries without knowing which addresses are its own")
	}
}

// The server's answer has to be in force before it counts, and a silent
// server is asked at once when somebody needs to know.
func TestConfirmAsksTheServerNow(t *testing.T) {
	p := newMeshPair(t, true)
	p.share("control")
	if !p.host.Confirm() || p.host.ConfirmedFor() > time.Minute {
		t.Fatal("a running device is not confirmed")
	}
	// An answer may arrive by itself at any moment, so time is moved until the
	// last one is too old.
	var skipped time.Duration
	defer func() { bootclock.Skip(-skipped) }()
	outOfTouch := func() {
		for p.host.ConfirmedFor() < ConfirmLimit {
			bootclock.Skip(time.Hour)
			skipped += time.Hour
		}
	}
	outOfTouch()
	p.host.checkTrust()
	if !strings.Contains(p.host.Sharing().View(), `"suspended":true`) {
		t.Fatal("Always allow counts without a server")
	}
	// Changed meanwhile, and the poll is waiting for a change it will hear of
	// only now, as after a sleep.
	p.share("none")
	// From here only a poll sent after the change can confirm.
	outOfTouch()
	began := time.Now()
	if !p.host.Confirm() {
		t.Fatal("no answer")
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("took %s", took)
	}
	if got := accessOf(p.host); len(got) != 0 {
		t.Fatalf("confirmed by a map that is not in force yet: %v", got)
	}
	if strings.Contains(p.host.Sharing().View(), `"suspended":true`) {
		t.Fatal("still suspended")
	}
}

// A map with an older sharing of this device does not widen what others may
// do, here as everywhere.
func TestAnOlderMapDoesNotWidenAccess(t *testing.T) {
	m := workspaceMap()
	d := workspaceDaemon(t, m)
	newer := workspaceMap()
	newer.Self.Sharing.Rev, newer.Self.Sharing.Grants = 9, []access.Grant{{Kind: "mine", Level: "view"}}
	d.observe(newer)
	if got := accessOf(d); got["tablet"] != "control/view" || got["sams"] != "none/none" {
		t.Fatalf("by an older map: %v", got)
	}
}
