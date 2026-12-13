package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/session"
)

// The attended host opens its control stream only for a hello that advertises
// control_v1 (mnetd: negotiateControl = h.ControlV1). The pointer entry must
// therefore advertise it, or Ask Pointer can never become available against a
// real host. The view-only entry must keep not advertising it.
func TestPointerEntryNegotiatesControlWithAttendedHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires disposable Unix socket")
	}
	dir, err := os.MkdirTemp("/tmp", "mnet-point-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	token, err := localapi.EnsureToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	network, addr := daemon.SocketPath(dir)
	if network != "unix" {
		t.Skip("requires disposable Unix socket")
	}
	api, err := net.Listen(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	// The product dial always targets port 5909 on the pinned peer address, so
	// own that port on a private loopback address like the native fixtures do.
	var ln net.Listener
	var address string
	for attempt := 0; attempt < 8 && ln == nil; attempt++ {
		var suffix [3]byte
		if _, err = rand.Read(suffix[:]); err != nil {
			t.Fatal(err)
		}
		address = fmt.Sprintf("127.%d.%d.%d", suffix[0], suffix[1], int(suffix[2])%254+1)
		ln, err = net.Listen("tcp", net.JoinHostPort(address, "5909"))
	}
	if ln == nil {
		t.Skip("no owned loopback session port available:", err)
	}
	defer ln.Close()
	peer := daemon.SessionPeer{Name: "fixture-host", IPv4: address, PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	server := &http.Server{Handler: localapi.RequireToken(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/localapi/status":
			json.NewEncoder(w).Encode(&daemon.Status{Status: "up", NodeName: "fixture-viewer", Peers: []daemon.PeerStatus{{Name: peer.Name, IPv4: peer.IPv4}}})
		case "/localapi/session-peers":
			json.NewEncoder(w).Encode([]daemon.SessionPeer{peer})
		default:
			http.NotFound(w, r)
		}
	}))}
	go server.Serve(api)
	defer server.Close()
	previous := stateDir
	stateDir = dir
	defer func() { stateDir = previous }()

	for _, pointer := range []bool{true, false} {
		t.Run(fmt.Sprintf("pointer=%v", pointer), func(t *testing.T) {
			hellos := make(chan session.Hello, 1)
			hosts := make(chan *session.Host, 1)
			go func() {
				var hello session.Hello
				m, err := session.ListenAttended(ln, peer.Name, func(h session.Hello, _ net.Addr) (bool, string) {
					hello = h
					return true, ""
				})
				hellos <- hello
				if err != nil {
					hosts <- nil
					return
				}
				// Same rule as the attended mnetd host loop.
				gate := session.NewHostControlWithPointerScope(nil)
				hosts <- session.ServeHostWithOptions(m, &onceScreenCapture{data: []byte{1}}, nil, 8, session.HostOptions{Control: gate, NegotiateControl: hello.ControlV1})
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			mux, err := dialDesktopEntry(ctx, pointer, func(ctx context.Context) (*cliSessionAuthorization, string, error) {
				return prepareDesktopView(ctx, peer.Name)
			})
			hello := <-hellos
			host := <-hosts
			if host != nil {
				defer host.Stop()
			}
			if err != nil {
				t.Fatal(err)
			}
			defer mux.Close()
			if !hello.RequireAttendedView {
				t.Fatal("native entry no longer requires an attended host")
			}
			if hello.ControlV1 != pointer {
				t.Fatalf("hello control_v1=%v for pointer=%v: the attended host negotiates the control stream only from this capability", hello.ControlV1, pointer)
			}
			control := session.NewViewerControl(nil)
			defer control.End()
			session.ConnectViewerWithOptions(mux, session.ViewerOptions{Control: control})
			deadline := time.Now().Add(2 * time.Second)
			if !pointer {
				deadline = time.Now().Add(200 * time.Millisecond)
			}
			var got session.ControlStatus
			for time.Now().Before(deadline) {
				if got = control.Snapshot(); got.State == "available" {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if pointer && (got.State != "available" || !got.PointerV1) {
				t.Fatalf("pointer entry never saw an available pointer tier from the attended host: %+v", got)
			}
			if !pointer && got.State != "unavailable" {
				t.Fatalf("view-only entry negotiated control: %+v", got)
			}
		})
	}
}
