package daemon

import (
	"context"
	"net"
	"testing"
	"time"

	"fintex.au/mnet/internal/bind"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/stun"
)

// Down cancels and then joins the endpoint loop. A resolver that never answers
// (DNS dropped by the current network) must not hold that loop, and so Down or
// a service stop, for the system resolver's whole retry budget.
func TestEndpointDiscoveryStopsDuringStalledStunLookup(t *testing.T) {
	previousResolver, previousServers := net.DefaultResolver, stun.DefaultServers
	t.Cleanup(func() { net.DefaultResolver, stun.DefaultServers = previousResolver, previousServers })
	dialed := make(chan struct{}, 16)
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		select {
		case dialed <- struct{}{}:
		default:
		}
		<-ctx.Done() // a silent resolver: no answer before the caller gives up
		return nil, ctx.Err()
	}}
	stun.DefaultServers = []string{"stalled-stun.test:3478"}
	b := bind.New()
	if _, _, err := b.Open(0); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	d := &Daemon{bind: b, cc: &controlclient.Client{Base: "http://127.0.0.1:1"}, state: &State{}, stunTx: map[stun.TxID]time.Time{}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); d.discoverEndpoints(ctx) }()
	select {
	case <-dialed:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture resolver was not consulted for the STUN server name")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(900 * time.Millisecond):
		t.Fatal("canceled endpoint discovery stayed blocked in STUN name resolution")
	}
}

// Name resolution moved out of the socket write: a literal server address must
// still receive the probe from the WireGuard socket, with no resolver involved.
func TestStunProbeReachesLiteralServerWithoutResolver(t *testing.T) {
	previousResolver, previousServers := net.DefaultResolver, stun.DefaultServers
	t.Cleanup(func() { net.DefaultResolver, stun.DefaultServers = previousResolver, previousServers })
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		t.Error("literal STUN server consulted the resolver")
		return nil, context.Canceled
	}}
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	stun.DefaultServers = []string{server.LocalAddr().String()}
	b := bind.New()
	if _, _, err := b.Open(0); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	d := &Daemon{bind: b, state: &State{}, stunTx: map[stun.TxID]time.Time{}}
	request, _ := stun.NewRequest()
	d.sendStunProbes(context.Background(), request, nil)
	_ = server.SetReadDeadline(time.Now().Add(2 * time.Second))
	packet := make([]byte, 64)
	n, _, err := server.ReadFromUDP(packet)
	if err != nil || n != len(request) || !bind.IsStunMessage(packet[:n]) {
		t.Fatalf("literal STUN server did not receive the probe: n=%d err=%v", n, err)
	}
}
