// Package compat0100 holds the network map and session messages exactly as
// the released apps (version 0.10.0, commit f4e3892) decode them. Tests decode
// what the server and the engine send now with these types. Never change them.
package compat0100

import "time"

// Network is one isolated mesh. Nodes from different networks never see
// each other.
type Network struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	ACL       *ACLPolicy `json:"acl,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	// A network made for a Multies workspace is found by WorkspaceID, never
	// by its name. WorkspaceName is the workspace's name in Multies, a label.
	WorkspaceID   string `json:"workspace_id,omitempty"`
	WorkspaceName string `json:"workspace_name,omitempty"`
}

// ACLPolicy is the network's access list. Nil or empty means allow all
// (the default for new networks). With at least one rule the default is
// deny: a peer pair only connects when a rule allows it.
type ACLPolicy struct {
	Rules []ACLRule `json:"rules"`
}

// ACLRule allows traffic from src to dst. src matches node names (case
// insensitive) or "*". dst additionally accepts CIDRs for subnet routes
// the network's owner approved. No rule enables exit-node internet access.
type ACLRule struct {
	Src     string `json:"src"`
	Dst     string `json:"dst"`
	Comment string `json:"comment,omitempty"`
}

// Node is one device in a network.
type Node struct {
	ID        string     `json:"id"`
	NetworkID string     `json:"network_id"`
	Name      string     `json:"name"`      // hostname, unique inside the network
	PubKey    string     `json:"pubkey"`    // WireGuard public key, base64
	IPv4      string     `json:"ipv4"`      // assigned 100.64.0.0/10 address
	Endpoints []string   `json:"endpoints"` // observed UDP endpoints, host:port
	Approved  bool       `json:"approved"`
	User      string     `json:"user,omitempty"`   // SSO identity that approved the node
	ExitNode  bool       `json:"exit_node"`        // offers to carry others' internet traffic; always false for a peer
	Routes    []string   `json:"routes,omitempty"` // subnet CIDRs: for a peer the ones the owner approved, for the device itself the ones it advertises
	CreatedAt time.Time  `json:"created_at"`
	LastSeen  time.Time  `json:"last_seen"`
	KeyExpiry *time.Time `json:"key_expiry,omitempty"` // node key stops working after this
	// Set for a device enrolled through Multies. EnrollmentID is Multies'
	// record of the enrollment; it is kept from peers. OwnerID is the
	// Multies user, the owner key; the names and platform are labels.
	EnrollmentID string `json:"enrollment_id,omitempty"`
	OwnerID      string `json:"owner_id,omitempty"`
	OwnerName    string `json:"owner_name,omitempty"`
	DeviceName   string `json:"device_name,omitempty"`
	Platform     string `json:"platform,omitempty"`
}

// Map is the network map a client consumes.
type Map struct {
	Version   int64     `json:"version"`
	Network   Network   `json:"network"`
	Self      Node      `json:"self"`
	Peers     []Node    `json:"peers"`
	RelayURL  string    `json:"relay_url"` // WebSocket relay endpoint
	Generated time.Time `json:"generated"`
	// WorkspaceName is set when the network belongs to a Multies workspace.
	WorkspaceName string `json:"workspace_name,omitempty"`
	// ValidForSeconds: how long a workspace device may use this map without
	// a newer one before it drops its peers (contract Addendum 3, item 8).
	ValidForSeconds int `json:"valid_for_s,omitempty"`
}

// Hello opens the control stream. The client sends it first.
type Hello struct {
	RequireAttendedView bool   `json:"require_attended_view,omitempty"`
	Version             int    `json:"version"`
	NodeName            string `json:"nodeName"`
	ControlV1           bool   `json:"control_v1,omitempty"`
	Want                string `json:"want"` // "screen", "shell", ... informational in v1
}

// HelloReply is the host's answer.
type HelloReply struct {
	AttendedView bool   `json:"attended_view,omitempty"`
	Version      int    `json:"version"`
	NodeName     string `json:"nodeName"`
	Accepted     bool   `json:"accepted"`
	Reason       string `json:"reason,omitempty"`
}

// InputEvent is one viewer-to-host input message. Version 0.11.0 has the same.
type InputEvent struct {
	ControlSession string `json:"control_session,omitempty"`
	ControlRequest string `json:"control_request,omitempty"`
	Kind           string `json:"kind"` // "pointer" or "key"
	X              int    `json:"x,omitempty"`
	Y              int    `json:"y,omitempty"`
	Button         string `json:"button,omitempty"` // "left", "right", "middle"
	Action         string `json:"action,omitempty"` // "down", "up", "move", "click", "scroll"
	DX             int    `json:"dx,omitempty"`     // scroll delta
	DY             int    `json:"dy,omitempty"`
	Text           string `json:"text,omitempty"` // for kind=key
}

// ControlMessage is one message of the control channel. Version 0.11.0 has
// Granted besides.
type ControlMessage struct {
	Scope     string `json:"scope,omitempty"`
	PointerV1 bool   `json:"pointer_v1,omitempty"`
	Kind      string `json:"kind"`
	Session   string `json:"session"`
	Request   string `json:"request,omitempty"`
	Revision  uint64 `json:"revision,omitempty"`
	State     string `json:"state,omitempty"`
	Reason    string `json:"reason,omitempty"`
}
