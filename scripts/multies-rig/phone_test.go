//go:build multiesrig

package multiesrig

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/mobile"
)

// flow is an in-memory tunnel: what the phone's apps would send goes in,
// what the mesh delivers comes out. It is the mobile.PacketFlow the iOS
// app gives the node; the Android app gives a file descriptor instead, and
// the node code behind both is the same.
type flow struct {
	in   chan []byte
	out  chan []byte
	once sync.Once
	done chan struct{}
}

func newFlow() *flow {
	return &flow{in: make(chan []byte, 64), out: make(chan []byte, 256), done: make(chan struct{})}
}

func (f *flow) ReadPacket() ([]byte, error) {
	select {
	case p := <-f.in:
		return p, nil
	case <-f.done:
		return nil, errors.New("flow cancelled")
	}
}

func (f *flow) WritePacket(p []byte) error {
	select {
	case <-f.done:
		return errors.New("flow cancelled")
	default:
	}
	select {
	case f.out <- append([]byte(nil), p...):
	default:
	}
	return nil
}

func (f *flow) Cancel() { f.once.Do(func() { close(f.done) }) }

// phone is one device running the app's Go layer.
type phone struct {
	r      *rig
	label  string
	dir    string
	node   *mobile.Node
	flow   *flow
	joined map[string]string // what the enrollment returned
}

func (r *rig) newPhone(label string) *phone {
	dir := filepath.Join(r.dir, "phones", label)
	os.MkdirAll(dir, 0o700)
	return &phone{r: r, label: label, dir: dir}
}

// controlURL is the control server as the phone knows it.
func (r *rig) phoneControl() string { return r.app.url() }

// approval is the browser part of path A, timed.
type approval struct {
	Info        map[string]any
	Prepared    map[string]any
	Decision    map[string]any
	RedirectTo  string
	AllowedAt   time.Time
	LaunchQuery string
}

// begin is the phone's first step of path A: ask control whether sign-in
// is on, then make the Multies page link.
func (ph *phone) begin(deviceName string) (string, error) {
	cfg, err := mobile.MultiesConfig(ph.r.phoneControl())
	if err != nil {
		return "", err
	}
	var c struct {
		Enabled    bool   `json:"enabled"`
		MultiesURL string `json:"multies_url"`
	}
	json.Unmarshal([]byte(cfg), &c)
	if !c.Enabled {
		return "", errors.New("control says Multies is not enabled: " + cfg)
	}
	return mobile.MultiesBeginSignIn(ph.dir, ph.r.phoneControl(), c.MultiesURL, deviceName)
}

// allow is the Multies Allow page: read the launch, prepare, allow.
func (p *person) allow(link, workspaceID, editedName string) (*approval, int, []byte) {
	u, err := url.Parse(link)
	if err != nil {
		p.r.t.Fatalf("app link: %v", err)
	}
	a := &approval{LaunchQuery: u.RawQuery}
	st, b := p.call("GET", "/api/mnet/authorize?"+u.RawQuery, nil)
	if st != 200 {
		return a, st, b
	}
	a.Info = getJSON(b)
	req, _ := a.Info["request"].(map[string]any)
	body := map[string]any{}
	for k, v := range req {
		body[k] = v
	}
	body["capability"] = "enroll"
	body["workspaceId"] = workspaceID
	if editedName != "" {
		body["deviceName"] = editedName
	}
	st, b = p.call("POST", "/api/mnet/authorizations", body)
	if st != 201 {
		return a, st, b
	}
	a.Prepared = getJSON(b)
	id, _ := a.Prepared["id"].(string)
	a.AllowedAt = time.Now()
	st, b = p.call("POST", "/api/mnet/authorizations/"+url.PathEscape(id)+"/decision", map[string]string{"decision": "allow"})
	if st != 200 {
		return a, st, b
	}
	a.Decision = getJSON(b)
	a.RedirectTo, _ = a.Decision["redirectTo"].(string)
	return a, 200, b
}

// signInA runs all of path A for this phone and returns the approval.
func (ph *phone) signInA(p *person, workspaceID, deviceName, editedName string) *approval {
	t := ph.r.t
	t.Helper()
	link, err := ph.begin(deviceName)
	if err != nil {
		t.Fatalf("%s: begin sign-in: %v", ph.label, err)
	}
	a, st, b := p.allow(link, workspaceID, editedName)
	if st != 200 {
		t.Fatalf("%s: Allow page: %d %s", ph.label, st, trimBody(b))
	}
	out, err := mobile.MultiesCompleteSignIn(ph.dir, a.RedirectTo)
	if err != nil {
		t.Fatalf("%s: complete sign-in: %v", ph.label, err)
	}
	ph.joined = map[string]string{}
	json.Unmarshal([]byte(out), &ph.joined)
	return a
}

// addWithCode runs path B for this phone with an mnet://multies/add link.
func (ph *phone) addWithCode(link, deviceName string) error {
	out, err := mobile.MultiesAddDevice(ph.dir, ph.r.phoneControl(), link, deviceName)
	if err != nil {
		return err
	}
	ph.joined = map[string]string{}
	json.Unmarshal([]byte(out), &ph.joined)
	return nil
}

// start brings the node up the way the VPN service does after enrolling.
func (ph *phone) start() error {
	if ph.node == nil {
		n, err := mobile.NewNode(ph.dir)
		if err != nil {
			return err
		}
		ph.node = n
	}
	ph.flow = newFlow()
	return ph.node.StartFlow(ph.flow, ph.joined["server"], ph.joined["network"], ph.joined["name"], "")
}

func (ph *phone) stop() {
	if ph.node != nil {
		ph.node.Stop()
	}
}

func (ph *phone) status() daemon.Status {
	var st daemon.Status
	if ph.node != nil {
		json.Unmarshal([]byte(ph.node.Status()), &st)
	}
	return st
}

// creds is the saved credential.
func (ph *phone) creds() (nodeID, token string) {
	st, err := daemon.LoadState(ph.dir)
	if err != nil {
		return "", ""
	}
	return st.NodeID, st.NodeToken
}

// mapNow asks control for this phone's map directly with its credential.
func (ph *phone) mapNow() (int, error) {
	id, tok := ph.creds()
	c := &controlclient.Client{Base: ph.r.phoneControl(), NodeID: id, Token: tok}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.WaitMap(ctx, 0)
	if err == nil {
		return 200, nil
	}
	return controlclient.StatusCode(err), err
}

// peerNames lists the device names in this phone's current map.
func (ph *phone) peerNames() []string {
	var out []string
	for _, p := range ph.status().Peers {
		name := p.DeviceName
		if name == "" {
			name = p.Name
		}
		out = append(out, name)
	}
	sortStrings(out)
	return out
}

func (ph *phone) hasPeer(deviceName string) bool {
	for _, n := range ph.peerNames() {
		if n == deviceName {
			return true
		}
	}
	return false
}

// ping sends ICMP echo requests from this phone to another's mesh address
// until one arrives there, and says by which path.
func (ph *phone) ping(to *phone, limit time.Duration) (time.Duration, bool) {
	src, _ := netip.ParseAddr(ph.status().IPv4)
	dst, _ := netip.ParseAddr(to.status().IPv4)
	if !src.IsValid() || !dst.IsValid() {
		return 0, false
	}
	start := time.Now()
	for seq := uint16(1); time.Since(start) < limit; seq++ {
		select {
		case ph.flow.in <- icmpEcho(src, dst, seq):
		default:
		}
		wait := time.After(700 * time.Millisecond)
	recv:
		for {
			select {
			case p := <-to.flow.out:
				if len(p) >= 20 && p[0]>>4 == 4 && p[9] == 1 && netip.AddrFrom4([4]byte(p[12:16])) == src {
					return time.Since(start), true
				}
			case <-wait:
				break recv
			}
		}
	}
	return time.Since(start), false
}

// icmpEcho is an IPv4 ICMP echo request.
func icmpEcho(src, dst netip.Addr, seq uint16) []byte {
	payload := []byte("mnet-rig")
	icmp := make([]byte, 8+len(payload))
	icmp[0] = 8
	binary.BigEndian.PutUint16(icmp[4:], 0x4d4e)
	binary.BigEndian.PutUint16(icmp[6:], seq)
	copy(icmp[8:], payload)
	binary.BigEndian.PutUint16(icmp[2:], checksum(icmp))
	ip := make([]byte, 20+len(icmp))
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:], uint16(len(ip)))
	ip[8] = 64
	ip[9] = 1
	s, d := src.As4(), dst.As4()
	copy(ip[12:], s[:])
	copy(ip[16:], d[:])
	binary.BigEndian.PutUint16(ip[10:], checksum(ip[:20]))
	copy(ip[20:], icmp)
	return ip
}

func checksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + sum>>16
	}
	return ^uint16(sum)
}

// pathTo says how this phone reaches a peer: direct, relay or unknown.
func (ph *phone) pathTo(deviceName string) string {
	for _, p := range ph.status().Peers {
		if p.DeviceName == deviceName {
			switch {
			case p.Relay:
				return "relay"
			case p.Endpoint != "":
				return "direct " + p.Endpoint
			}
		}
	}
	return "unknown"
}

// kind is the Multies error kind an app call failed with, and its sentence.
func kind(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	k := mobile.MultiesErrorKind(err)
	_, sentence, _ := strings.Cut(err.Error(), ": ")
	return k, sentence
}
