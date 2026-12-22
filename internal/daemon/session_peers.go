package daemon

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"fintex.au/mnet/internal/access"
)

// SessionPeer is private identity evidence for session admission, available
// in-process and through the capability-protected local daemon API only.
// It is not part of Status, public peer-map responses or a display-name login.
// Callers must bind the source address and recheck the full key after consent.
type SessionPeer struct {
	Name, IPv4, PublicKey string
	// Workspace is set for a device of a workspace network. Only then do the
	// fields below mean anything, and a missing access means none. In any
	// other network every peer may view and control, once it is accepted.
	Workspace   bool   `json:",omitempty"`
	DeviceID    string `json:",omitempty"`
	OwnerID     string `json:",omitempty"`
	OwnerName   string `json:",omitempty"`
	DeviceName  string `json:",omitempty"`
	YourAccess  string `json:",omitempty"` // what this device may do with the peer
	TheirAccess string `json:",omitempty"` // what the peer may do with this device
}

// Theirs is what the peer may do with this device.
func (p SessionPeer) Theirs() access.Level {
	if !p.Workspace {
		return access.Control
	}
	return access.Parse(p.TheirAccess)
}

// Yours is what this device may do with the peer.
func (p SessionPeer) Yours() access.Level {
	if !p.Workspace {
		return access.Control
	}
	return access.Parse(p.YourAccess)
}

// SessionViewers keeps the peers whose sessions a host here may admit. asks
// says whether the host asks someone at the device each time. A workspace
// device that cannot ask admits nobody this way: only Always allow may let a
// viewer in without asking.
func SessionViewers(peers []SessionPeer, asks bool) []SessionPeer {
	var out []SessionPeer
	for _, p := range peers {
		if !p.Workspace || asks && p.Theirs() >= access.View {
			out = append(out, p)
		}
	}
	return out
}

func (d *Daemon) SessionPeers() []SessionPeer {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.status != "up" || d.lastMap == nil {
		return nil
	}
	now := time.Now()
	if !d.lastMap.Self.Approved || expiredAt(d.lastMap.Self, now) {
		return nil
	}
	var peers []SessionPeer
	workspace := d.workspaceLocked(d.lastMap)
	for i := range d.lastMap.Peers {
		peer := &d.lastMap.Peers[i]
		if !peer.Approved || expiredAt(*peer, now) {
			continue
		}
		p := SessionPeer{Name: peer.Name, IPv4: peer.IPv4, PublicKey: peer.PubKey}
		if workspace {
			yours, theirs := d.accessIn(d.lastMap, peer)
			p.Workspace, p.DeviceID, p.OwnerID, p.OwnerName, p.DeviceName = true, peer.DeviceID, peer.OwnerID, peer.OwnerName, peer.DeviceName
			p.YourAccess, p.TheirAccess = yours.String(), theirs.String()
		}
		peers = append(peers, p)
	}
	return peers
}

// MatchSessionPeer resolves one current approved peer by canonical full key,
// unique case-insensitive name and unique TCP source address. The supplied
// snapshot must come from SessionPeers, not display-only Status peers.
func MatchSessionPeer(peers []SessionPeer, claim string, from net.Addr) (string, string, bool) {
	tcp, ok := from.(*net.TCPAddr)
	if !ok || tcp == nil {
		return "", "", false
	}
	source, ok := netip.AddrFromSlice(tcp.IP)
	if !ok {
		return "", "", false
	}
	source = source.Unmap()
	if claim == "" || strings.TrimSpace(claim) != claim {
		return "", "", false
	}
	result := ""
	key := ""
	sourceMatches, nameMatches := 0, 0
	for _, peer := range peers {
		ip, err := netip.ParseAddr(peer.IPv4)
		sameSource := err == nil && ip.Unmap() == source
		sameName := strings.EqualFold(peer.Name, claim)
		if sameSource {
			sourceMatches++
		}
		if sameName {
			nameMatches++
		}
		if sameSource && sameName {
			result = peer.Name
			key = peer.PublicKey
		}
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	validKey := err == nil && len(raw) == 32 && base64.StdEncoding.EncodeToString(raw) == key
	return result, key, result != "" && sourceMatches == 1 && nameMatches == 1 && validKey
}

// ConfirmedForHeader carries, with the session evidence, how long ago the
// control server last answered (ConfirmedFor), in whole seconds, rounded up.
// It is left out when the server has answered nothing since the daemon
// started; a reader must take that, and an older daemon that never sends it,
// as silence without end. A host outside the daemon needs it to hold a
// workspace session to AttendedConfirmLimit as Trusted does.
const ConfirmedForHeader = "X-Mnet-Confirmed-For"

// serveSessionPeers is registered only behind the local daemon capability.
// Full peer keys remain outside ordinary display Status and public control APIs.
func (d *Daemon) serveSessionPeers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if age := d.ConfirmedFor(); age < math.MaxInt64 {
		w.Header().Set(ConfirmedForHeader, strconv.FormatInt(int64((max(age, 0)+time.Second-1)/time.Second), 10))
	}
	_ = json.NewEncoder(w).Encode(d.SessionPeers())
}
