// Package mobile exposes the Mnet node engine to phone apps through
// gomobile bind. The app establishes the OS tunnel itself, then hands it
// to the node: as a file descriptor on Android (Start), or as a
// PacketFlow on iOS (StartFlow).
//
// Build for Android:
//
//	gomobile bind -target android -androidapi 24 -o mnet.aar fintex.au/mnet/mobile
package mobile

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"

	"fintex.au/mnet/internal/cooldown"
	"fintex.au/mnet/internal/daemon"
)

// Node is one Mnet node on a phone. All methods are safe to call from
// the UI thread; blocking work happens on daemon goroutines.
type Node struct {
	d               *daemon.Daemon
	diagMu          sync.Mutex
	packetDiag      interface{ packetDiagnostics() string }
	failure         string                       // last Prepare/Start failure code, guarded by diagMu
	sessionClosed   bool                         // guarded by sessMu
	sessionConnects map[*SessionConnect]struct{} // pending dial/hello handles, guarded by sessMu
	viewers         map[net.Conn]struct{}        // pending and active, guarded by sessMu
	// meshView is set only on the node inside a MeshViewer, which has no
	// engine of its own (d is nil) and is told about the network instead.
	meshView *meshView
	// How long viewers have to wait after a no before anyone here is asked
	// about them again. They outlast one stretch of sharing.
	viewRest, controlRest cooldown.Cooldown
}

// NewNode makes a node that stores keys and join state in stateDir.
// The directory must be private to the app.
func NewNode(stateDir string) (*Node, error) {
	if stateDir == "" {
		return nil, fmt.Errorf("state dir required")
	}
	d, err := daemon.New(daemon.Config{StateDir: stateDir, ManagedIface: false, LocalDNS: true})
	if err != nil {
		return nil, err
	}
	return &Node{d: d}, nil
}

// Prepare joins the network and returns the assigned mesh IPv4 address,
// without touching the OS VPN interface. The app uses the address to
// configure the tunnel builder, establishes it, then calls Start (or
// StartFlow). server, network and authKey are only needed on first join.
// If the node needs admin approval, Prepare blocks until it arrives.
func (n *Node) Prepare(server, network, name, authKey string) (string, error) {
	ip, err := n.d.Prepare(server, network, name, authKey)
	n.recordFailure(err, authKey != "")
	return ip, err
}

// SetUseExitNode updates the saved exit-node setting. Exit routing is
// unsupported, so Prepare and Start reject a nonempty setting. Pass an
// empty string while down to clear it and use mesh-only mode.
func (n *Node) SetUseExitNode(peer string) error {
	return n.d.SetRouting(false, nil, peer)
}

// Status returns the daemon status as JSON: state, mesh IP, peers with
// paths and handshake times. Never blocks on the network.
func (n *Node) Status() string {
	b, err := json.Marshal(n.d.Status())
	if err != nil {
		return `{"status":"error"}`
	}
	return string(b)
}

// Stop tears the mesh down and closes the tunnel handed to Start.
func (n *Node) Stop() {
	n.stopViewers(false)
	n.StopSessionHost()
	n.d.Down()
}

// Leave takes this device out of its network for good: it stops the mesh
// and closes the tunnel if this node is running, asks the control server to
// remove the device, and removes the saved identity, so the next Prepare may
// name any server and network. It works on a node that was never started,
// such as one made only to leave after the VPN service has stopped, and
// does nothing when the device is on no network.
//
// The server is asked with a short timeout and the device leaves whether or
// not it answers; when it does not, the device stays listed in the dashboard
// until its owner removes it there. The error is only for a saved identity
// that could not be removed: the device is then still enrolled.
func (n *Node) Leave() error {
	n.stopViewers(false)
	n.StopSessionHost()
	if _, err := n.d.Leave(); err != nil {
		return err
	}
	// The last failure was about the network this device has now left.
	n.recordFailure(nil, false)
	return nil
}

// NetworkChanged tells the node that the phone's network changed: Wi-Fi to
// cellular, a new Wi-Fi, airplane mode ending. Call it from the platform's
// network callback (ConnectivityManager.NetworkCallback on Android,
// NWPathMonitor on iOS). The node then replaces its connections to the
// server at once, where it would otherwise wait up to 100 seconds for the
// old ones to time out.
//
// It returns immediately, may be called from any thread and as often as the
// platform reports, and does nothing while the node is not running. Calls
// within two seconds of each other, and the node's own detection of the
// same change, cause one recovery.
func (n *Node) NetworkChanged() {
	n.d.NetworkChanged()
}

// SetLocalAddresses gives the node this phone's own addresses on the networks
// it is connected to, one literal address per line, so that a device on the
// same Wi-Fi can reach it directly instead of through the relay. Android
// refuses an app the system's interface list, so the app reads them from its
// own network information (LinkProperties on Android): call it before Start
// and again whenever they change, before NetworkChanged. Leave out VPN
// networks, Mnet's own included.
//
// Once called, the list replaces the interface list, even when it is empty.
// The node keeps only IPv4 addresses a peer could use, at most 8, and sends
// them with its public address to the control server, which gives them only
// to the devices of this phone's own network.
func (n *Node) SetLocalAddresses(addresses string) {
	n.d.SetLocalAddresses(strings.Fields(addresses))
}

// MeshIPv4 returns the assigned mesh address after a successful Start,
// or an empty string.
func (n *Node) MeshIPv4() string {
	return n.d.Status().IPv4
}

// Close permanently disposes this node and cancels current startup. Later
// Prepare/Start/StartFlow cannot revive it; create a new Node for reconnect.
func (n *Node) Close() {
	n.stopViewers(true)
	n.StopSessionHost()
	n.d.Close()
}

// PacketDiagnostics returns only packet-seen/error booleans for a native fd tunnel.
// It contains no addresses, identities, traffic contents or keys.
func (n *Node) PacketDiagnostics() string {
	n.diagMu.Lock()
	defer n.diagMu.Unlock()
	if n.packetDiag == nil {
		return "{}"
	}
	result := n.packetDiag.packetDiagnostics()
	if endpoints, ok := n.packetDiag.(interface {
		packetEndpoints() (netip.Addr, netip.Addr)
	}); ok && n.d != nil {
		var flags map[string]bool
		if json.Unmarshal([]byte(result), &flags) == nil {
			src, dst := endpoints.packetEndpoints()
			state := n.d.Status()
			flags["read_source_self"] = src.String() == state.IPv4
			flags["read_destination_peer"] = false
			for _, peer := range n.d.PeerStatuses() {
				if dst.String() == peer.IPv4 {
					flags["read_destination_peer"] = true
				}
			}
			data, _ := json.Marshal(flags)
			return string(data)
		}
	}
	return result
}
