//go:build multiesrig

package multiesrig

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"

	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/mobile"
)

// TestDesktopDevice joins this computer to the workspace TestServeForPhones
// runs, as platform windows, the way a desktop app would: it listens on a
// loopback callback, writes the Multies Allow link for a person to open in a
// desktop browser (MNET_RIG_DESKTOP + ".link"), takes the answer, proves its
// key to control and enrolls with the handoff, then runs a userspace node
// (no driver, no service) that answers pings and pings the addresses listed
// in MNET_RIG_DESKTOP + ".ping" every few seconds, logging what comes back.
// It runs until MNET_RIG_DESKTOP + ".stop" appears.
func TestDesktopDevice(t *testing.T) {
	base := os.Getenv("MNET_RIG_DESKTOP")
	if base == "" {
		t.Skip("set MNET_RIG_DESKTOP to a file name prefix for the link, ping list and stop file")
	}
	control, multiesURL := "http://127.0.0.1:18080", "http://127.0.0.1:18090"
	name := os.Getenv("MNET_RIG_DESKTOP_NAME")
	if name == "" {
		name = "Office laptop"
	}
	dir, err := os.MkdirTemp("", "mnet-desktop-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	st, err := daemon.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureKey(dir); err != nil {
		t.Fatal(err)
	}
	pub, _ := base64.StdEncoding.DecodeString(st.PublicKey)
	sum := sha256.Sum256(pub)
	deviceKey := base64.RawURLEncoding.EncodeToString(sum[:])
	verifier, state := randomText(), randomText()
	vs := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(vs[:])

	// The desktop app's own return address: a loopback listener.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d/mnet/callback", ln.Addr().(*net.TCPAddr).Port)
	answer := make(chan url.Values, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mnet/callback" {
			http.NotFound(w, r)
			return
		}
		select {
		case answer <- r.URL.Query():
		default:
		}
		fmt.Fprint(w, "<!doctype html><title>Mnet</title><p>Back to Mnet. You can close this tab.</p>")
	})}
	go srv.Serve(ln)
	defer srv.Close()
	q := url.Values{"redirectUri": {redirect}, "deviceKey": {deviceKey}, "challenge": {challenge}, "state": {state},
		"platform": {"windows"}, "capability": {"enroll"}, "deviceName": {name}}
	link := multiesURL + "/mnet/authorize?" + q.Encode()
	if err := os.WriteFile(base+".link", []byte(link), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("waiting for the Allow page at %s.link", base)
	var got url.Values
	select {
	case got = <-answer:
	case <-time.After(20 * time.Minute):
		t.Fatal("nobody allowed the desktop device")
	}
	allowedAt := time.Now()
	if got.Get("state") != state || got.Get("code") == "" {
		t.Fatalf("callback without the expected state or a code: error=%q", got.Get("error"))
	}

	// Enroll with the real control client.
	cc := &controlclient.Client{Base: control}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := cc.MultiesConfig(ctx); err != nil {
		t.Fatalf("config: %v", err)
	}
	begun, err := cc.MultiesEnrollBegin(ctx, st.PublicKey)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	priv, _ := base64.StdEncoding.DecodeString(st.PrivateKey)
	serverKey, _ := base64.RawURLEncoding.DecodeString(strings.TrimRight(begun.ServerKey, "="))
	nonce, _ := base64.RawURLEncoding.DecodeString(strings.TrimRight(begun.Nonce, "="))
	shared, err := curve25519.X25519(priv, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, shared)
	mac.Write(nonce)
	nodeName := "office-laptop"
	enrolled, err := cc.MultiesEnroll(ctx, controlclient.MultiesEnroll{PubKey: st.PublicKey, Name: nodeName, DeviceName: name, Platform: "windows",
		Nonce: begun.Nonce, Proof: base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),
		Handoff: &controlclient.MultiesHandoff{Code: got.Get("code"), Verifier: verifier, WorkspaceID: got.Get("workspaceId"),
			State: state, Challenge: challenge, RedirectURI: redirect}})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	member := &controlclient.Client{Base: control, NodeID: enrolled.NodeID, Token: enrolled.NodeToken}
	m, err := member.WaitMap(ctx, 0)
	if err != nil {
		t.Fatalf("first map: %v", err)
	}
	t.Logf("enrolled as %q of %q in %q, network %s; Allow to first map %s", name, enrolled.OwnerName, enrolled.WorkspaceName, m.Network.Name, time.Since(allowedAt).Round(time.Millisecond))
	st.Server, st.Network, st.NodeName = control, m.Network.ID, nodeName
	st.NodeID, st.NodeToken, st.Enrollment = enrolled.NodeID, enrolled.NodeToken, daemon.EnrollmentMulties
	if err := st.Save(dir); err != nil {
		t.Fatal(err)
	}

	// The node itself, userspace.
	node, err := mobile.NewNode(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	f := newFlow()
	if err := node.StartFlow(f, control, m.Network.ID, nodeName, ""); err != nil {
		t.Fatalf("start: %v", err)
	}
	status := func() daemon.Status {
		var s daemon.Status
		json.Unmarshal([]byte(node.Status()), &s)
		return s
	}
	self, _ := netip.ParseAddr(status().IPv4)
	t.Logf("up at %s", self)

	// Answer pings; remember which pings of ours came back.
	var mu sync.Mutex
	replies := map[string]time.Time{}
	go func() {
		for p := range f.out {
			if len(p) < 28 || p[0]>>4 != 4 || p[9] != 1 {
				continue
			}
			ihl := int(p[0]&0x0f) * 4
			src := netip.AddrFrom4([4]byte(p[12:16]))
			switch p[ihl] {
			case 8: // echo request: answer it
				reply := append([]byte(nil), p...)
				copy(reply[12:16], p[16:20])
				copy(reply[16:20], p[12:16])
				reply[ihl] = 0
				binary.BigEndian.PutUint16(reply[ihl+2:], 0)
				binary.BigEndian.PutUint16(reply[ihl+2:], checksum(reply[ihl:]))
				binary.BigEndian.PutUint16(reply[10:], 0)
				binary.BigEndian.PutUint16(reply[10:], checksum(reply[:ihl]))
				t.Logf("ping from %s answered", src)
				select {
				case f.in <- reply:
				default:
				}
			case 0: // echo reply to one of ours
				mu.Lock()
				replies[src.String()] = time.Now()
				mu.Unlock()
			}
		}
	}()

	var seq uint16
	lastState := ""
	for {
		if _, err := os.Stat(base + ".stop"); err == nil {
			break
		}
		s := status()
		var peers []string
		for _, p := range s.Peers {
			path := "relay"
			if !p.Relay && p.Endpoint != "" {
				path = "direct " + p.Endpoint
			}
			peers = append(peers, fmt.Sprintf("%s of %s at %s (%s)", p.DeviceName, p.OwnerName, p.IPv4, path))
		}
		now := fmt.Sprintf("status=%s removed=%v paused=%v peers=%v", s.Status, s.Removed, s.Paused, peers)
		if now != lastState {
			t.Logf("%s", now)
			lastState = now
		}
		if b, err := os.ReadFile(base + ".ping"); err == nil {
			for _, target := range strings.Fields(string(b)) {
				dst, err := netip.ParseAddr(target)
				if err != nil {
					continue
				}
				seq++
				sent := time.Now()
				select {
				case f.in <- icmpEcho(self, dst, seq):
				default:
				}
				time.Sleep(1500 * time.Millisecond)
				mu.Lock()
				back := replies[dst.String()]
				mu.Unlock()
				t.Logf("ping %s: %v", dst, back.After(sent))
			}
		}
		time.Sleep(3 * time.Second)
	}
	os.Remove(base + ".stop")
	os.Remove(base + ".link")

}
