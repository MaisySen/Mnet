package controlclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/relay"
	"github.com/gorilla/websocket"
)

// The read window follows the cadence the relay really uses, with room for
// one lost ping. If the relay's ping interval changes this must follow.
func TestRelayReadWindowCoversTwoRelayPings(t *testing.T) {
	if relayReadWindow < 2*relay.PingInterval || relayReadWindow > 3*relay.PingInterval {
		t.Fatalf("read window %s does not fit the relay ping interval %s", relayReadWindow, relay.PingInterval)
	}
}

// A relay path that stops delivering anything (a stateful middlebox that
// dropped the flow, a frozen server) sends no FIN and no reset. With no
// application deadline the reader waits on TCP keepalive, which can take
// minutes to hours, and the daemon keeps a relay that carries nothing.
func TestRelayThatGoesSilentEndsWithinTheReadWindow(t *testing.T) {
	previous := relayReadWindow
	relayReadWindow = 300 * time.Millisecond
	defer func() { relayReadWindow = previous }()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		// Hold the connection open and send nothing: no data, no ping, no close.
		<-release
	}))
	defer server.Close()
	defer close(release)
	client := &Client{Base: server.URL, NodeID: "fixture-node", Token: "fixture-token"}
	started := time.Now()
	connection, err := client.DialRelay(context.Background(), "", func(string, []byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	select {
	case <-connection.Done():
		if waited := time.Since(started); waited < 250*time.Millisecond {
			t.Fatalf("relay ended after %s, before its read window", waited)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a silent relay connection was never noticed")
	}
}

// Pings and packets are both proof the path is alive: an idle but healthy
// relay, or one carrying only data, must outlive many read windows.
func TestRelayStaysUpWhileThePathIsAlive(t *testing.T) {
	previous := relayReadWindow
	relayReadWindow = 300 * time.Millisecond
	defer func() { relayReadWindow = previous }()
	for _, mode := range []string{"pings", "packets"} {
		t.Run(mode, func(t *testing.T) {
			var pongs atomic.Int64
			stop := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer ws.Close()
				ws.SetPongHandler(func(string) error { pongs.Add(1); return nil })
				go func() {
					for {
						if _, _, err := ws.ReadMessage(); err != nil {
							return
						}
					}
				}()
				tick := time.NewTicker(100 * time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case <-stop:
						return
					case <-tick.C:
						if mode == "pings" {
							err = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second))
						} else {
							err = ws.WriteMessage(websocket.BinaryMessage, make([]byte, relay.KeyLen+8))
						}
						if err != nil {
							return
						}
					}
				}
			}))
			defer server.Close()
			defer close(stop)
			var packets atomic.Int64
			client := &Client{Base: server.URL, NodeID: "fixture-node", Token: "fixture-token"}
			connection, err := client.DialRelay(context.Background(), "", func(string, []byte) { packets.Add(1) })
			if err != nil {
				t.Fatal(err)
			}
			defer connection.Close()
			select {
			case <-connection.Done():
				t.Fatal("a live relay was dropped by the read window")
			case <-time.After(1200 * time.Millisecond):
			}
			// The relay server ends a connection that stops answering pings.
			if mode == "pings" && pongs.Load() < 5 {
				t.Fatalf("pings were not answered: %d pongs", pongs.Load())
			}
			if mode == "packets" && packets.Load() < 5 {
				t.Fatalf("packets were not delivered: %d", packets.Load())
			}
		})
	}
}
