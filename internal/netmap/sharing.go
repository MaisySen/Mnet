package netmap

import (
	"encoding/json"
	"time"

	"fintex.au/mnet/internal/access"
)

// CapsHeader is the request header a device says what it can do with on
// /api/map and /api/join. CapAccess1 means: this device checks every
// incoming connection against the permissions in its map and refuses the
// rest itself, so it may be paired with a device that may not open it.
const (
	CapsHeader = "X-Mnet-Caps"
	CapAccess1 = "access1"
)

// SessionPort is the mesh port screen sessions live on, the only port of a
// workspace device another device may open.
const SessionPort = 5909

// Sharing is what one device shares and with whom, as Multies decided it.
// Rev goes up with every change.
type Sharing struct {
	Rev           int64          `json:"rev"`
	Grants        []access.Grant `json:"grants"`
	AlwaysAllowed bool           `json:"always_allowed"` // the workspace permits Always allow
	AlwaysStop    int64          `json:"always_stop"`    // goes up when the owner stops Always allow from Multies
	// Malformed is set when the received value was not well formed. It then
	// carries nothing else: no grant, and no reason to change anything.
	Malformed bool `json:"-"`
}

// UnmarshalJSON never fails: a value with a field missing or of another kind
// is Malformed, so that it cannot be read as "nothing is allowed any more",
// and cannot make the whole map unreadable either.
func (s *Sharing) UnmarshalJSON(b []byte) error {
	var raw struct {
		Rev           *int64          `json:"rev"`
		Grants        *[]access.Grant `json:"grants"`
		AlwaysAllowed *bool           `json:"always_allowed"`
		AlwaysStop    *int64          `json:"always_stop"`
	}
	*s = Sharing{Malformed: true}
	if json.Unmarshal(b, &raw) != nil || raw.Rev == nil || raw.Grants == nil || raw.AlwaysAllowed == nil || raw.AlwaysStop == nil {
		return nil
	}
	if *raw.Rev < 1 || *raw.AlwaysStop < 0 || !access.ValidGrants(*raw.Grants) {
		return nil
	}
	*s = Sharing{Rev: *raw.Rev, Grants: *raw.Grants, AlwaysAllowed: *raw.AlwaysAllowed, AlwaysStop: *raw.AlwaysStop}
	return nil
}

// Clone returns a detached copy; nil stays nil.
func (s *Sharing) Clone() *Sharing {
	if s == nil {
		return nil
	}
	c := *s
	c.Grants = append([]access.Grant{}, s.Grants...)
	return &c
}

// SeenDevice is a device this one may know about but not open: no key, no
// address and no endpoint.
type SeenDevice struct {
	ID         string    `json:"id"` // its enrollment
	Name       string    `json:"name"`
	OwnerID    string    `json:"owner_id"`
	OwnerName  string    `json:"owner_name"`
	Platform   string    `json:"platform"`
	Online     bool      `json:"online"`
	LastSeen   time.Time `json:"last_seen"`
	YourAccess string    `json:"your_access"`
	// NodeID lets the server fill in Online; it is not sent.
	NodeID string `json:"-"`
}

// DeviceView is what GET and POST /api/sharing answer: what this device
// shares, with whom it could, and what happened. History and Notices are
// left out (not empty) while a new device still waits to be seen by an older
// one of its owner.
type DeviceView struct {
	Device     ViewDevice       `json:"device" mnet:"required"`
	Grants     []ViewGrant      `json:"grants" mnet:"required"`
	People     []ViewPerson     `json:"people" mnet:"required"`
	Devices    []ViewDevice     `json:"devices" mnet:"required"`
	Policy     ViewPolicy       `json:"policy" mnet:"required"`
	AlwaysStop int64            `json:"always_stop" mnet:"required"`
	History    *[]SessionRecord `json:"history,omitempty"`
	Notices    *[]Notice        `json:"notices,omitempty"`
}

// ViewDevice is one device of the view. PubKey is its WireGuard key, filled
// in by the control server; Multies does not hold it.
type ViewDevice struct {
	ID       string `json:"id" mnet:"required"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	PubKey   string `json:"pubkey,omitempty"`
}

// ViewGrant is a grant with the target's name.
type ViewGrant struct {
	Kind  string `json:"kind" mnet:"required"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level string `json:"level" mnet:"required"`
}

// ViewPerson is someone a grant can be given to.
type ViewPerson struct {
	ID   string `json:"id" mnet:"required"`
	Name string `json:"name"`
}

// ViewPolicy is the workspace's policy as the device sees it.
type ViewPolicy struct {
	AlwaysAllowed bool `json:"always_allowed" mnet:"required"`
}

// SessionRecord is one past or running session. EndedMS is 0 while it runs.
type SessionRecord struct {
	ID           string `json:"id" mnet:"required"`
	Viewer       string `json:"viewer"`
	ViewerDevice string `json:"viewer_device"`
	Level        string `json:"level"`
	Unattended   bool   `json:"unattended"`
	StartedMS    int64  `json:"started_ms"`
	EndedMS      *int64 `json:"ended_ms"`
	EndedBy      string `json:"ended_by"`
}

// Notice is something the owner should know: a session that opened without
// asking ("opened") or a device that joined ("joined").
type Notice struct {
	Kind    string         `json:"kind" mnet:"required"`
	Session *SessionRecord `json:"session,omitempty"`
	Device  string         `json:"device,omitempty"`
	ID      string         `json:"id,omitempty"`
	Name    string         `json:"name,omitempty"`
	AtMS    *int64         `json:"at_ms,omitempty"`
}

// Tidy replaces what Multies may send as null with what the apps expect.
func (v *DeviceView) Tidy() {
	zero := func(r *SessionRecord) {
		if r.EndedMS == nil {
			r.EndedMS = new(int64)
		}
	}
	if v.Grants == nil {
		v.Grants = []ViewGrant{}
	}
	if v.People == nil {
		v.People = []ViewPerson{}
	}
	if v.Devices == nil {
		v.Devices = []ViewDevice{}
	}
	if v.History != nil {
		for i := range *v.History {
			zero(&(*v.History)[i])
		}
	}
	if v.Notices != nil {
		for i := range *v.Notices {
			if s := (*v.Notices)[i].Session; s != nil {
				zero(s)
			}
		}
	}
}

// SharingOp is the body of POST /api/sharing. Op says which of the other
// fields count. A device can only ever act for itself.
type SharingOp struct {
	Op           string        `json:"op"`
	Kind         string        `json:"kind,omitempty"`
	TargetID     string        `json:"target_id,omitempty"`
	Level        string        `json:"level,omitempty"`
	DeviceName   string        `json:"device_name,omitempty"`
	Always       *[]AlwaysCopy `json:"always,omitempty"`
	Paused       *bool         `json:"paused,omitempty"`
	StopSeen     *int64        `json:"stop_seen,omitempty"`
	SessionID    string        `json:"session_id,omitempty"`
	ViewerPubKey string        `json:"viewer_pubkey,omitempty"`
	Unattended   *bool         `json:"unattended,omitempty"`
	EndedBy      string        `json:"ended_by,omitempty"`
	Sessions     []string      `json:"sessions,omitempty"`
	Joins        []string      `json:"joins,omitempty"`
	EnrollmentID string        `json:"enrollment_id2,omitempty"` // op remove
}

// AlwaysCopy is one Always allow entry as the host tells the others about
// it, for display. Until is Unix milliseconds, nil for no end.
type AlwaysCopy struct {
	Kind     string `json:"kind"`
	TargetID string `json:"target_id"`
	Level    string `json:"level"`
	Until    *int64 `json:"until"`
}
