// Package access holds the one rule that says what a device may do with
// another device of the same workspace. The control server uses it to decide
// who is paired with whom, and every device uses it again for itself, so the
// two can never disagree about what a grant means.
//
// Everything here denies when unsure: an unknown level, kind or owner gives
// no access.
package access

import "strings"

// Level is what one device may do with another, from nothing to control.
type Level uint8

const (
	None    Level = iota
	See           // it is in the other's list, with online or offline
	View          // watch its screen
	Control       // watch, tap and type
)

// Parse reads a level. Anything but the four names is None.
func Parse(s string) Level {
	switch s {
	case "see":
		return See
	case "view":
		return View
	case "control":
		return Control
	}
	return None
}

func (l Level) String() string {
	switch l {
	case See:
		return "see"
	case View:
		return "view"
	case Control:
		return "control"
	}
	return "none"
}

// Kinds of target a grant can name.
const (
	KindMine     = "mine"     // every device of the host's owner
	KindDevice   = "device"   // one enrollment of the host's owner
	KindPerson   = "person"   // one other person in the workspace
	KindEveryone = "everyone" // everyone in the workspace
)

// Grant is what a host gives to a target. ID is empty for mine and everyone.
type Grant struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Level string `json:"level"`
}

// MaxGrants is the most grants one device has.
const MaxGrants = 50

// ValidGrant reports whether g is a grant as the contract defines it.
func ValidGrant(g Grant) bool {
	if Parse(g.Level) == None {
		return false
	}
	switch g.Kind {
	case KindMine, KindEveryone:
		return g.ID == ""
	case KindDevice, KindPerson:
		return ValidID(g.ID)
	}
	return false
}

// ValidGrants reports whether gs is a well-formed list: each grant valid,
// no target twice, at most MaxGrants.
func ValidGrants(gs []Grant) bool {
	if len(gs) > MaxGrants {
		return false
	}
	seen := make(map[[2]string]bool, len(gs))
	for _, g := range gs {
		key := [2]string{g.Kind, g.ID}
		if !ValidGrant(g) || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

// ValidID is the form of the identifiers Multies gives out.
func ValidID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !letter && (i == 0 || c != '-' && c != '_') {
			return false
		}
	}
	return true
}

// Device is one enrollment as the rule sees it.
type Device struct {
	ID       string // the enrollment
	OwnerID  string // the person
	Platform string
}

// Granted is the highest level of the host's grants that cover viewer, before
// the host's platform is considered. Both must be active enrollments of the
// same workspace; that is the caller's to know.
func Granted(viewer, host Device, grants []Grant) Level {
	if viewer.ID == "" || host.ID == "" || viewer.OwnerID == "" || host.OwnerID == "" || viewer.ID == host.ID {
		return None
	}
	same := viewer.OwnerID == host.OwnerID
	best := None
	for _, g := range grants {
		covers := false
		switch g.Kind {
		case KindMine:
			covers = same
		case KindDevice:
			covers = same && g.ID == viewer.ID
		case KindPerson:
			covers = !same && g.ID == viewer.OwnerID
		case KindEveryone:
			covers = true
		}
		if l := Parse(g.Level); covers && l > best {
			best = l
		}
	}
	return best
}

// Cap is the most any viewer can do with a host of this platform. Apple
// allows neither control of an iPhone nor starting its screen from outside.
func Cap(platform string) Level {
	if strings.EqualFold(platform, "ios") || strings.EqualFold(platform, "ipados") {
		return See
	}
	return Control
}

// Of is access(viewer, host): what viewer may do with host.
func Of(viewer, host Device, grants []Grant) Level {
	return min(Granted(viewer, host, grants), Cap(host.Platform))
}
