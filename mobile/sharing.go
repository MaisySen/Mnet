package mobile

import (
	"context"
	"encoding/json"
	"errors"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/sharing"
)

// Sharing is who may use this device, for the app's own screens. It works
// without a running Node, and beside one in the same process, where a change
// counts for the Node at once. Methods that ask the server block: never call
// them on the main thread. Errors are sentences the app can show.
type Sharing struct{ host *sharing.Host }

// NewSharing opens the sharing of the device whose state is in stateDir.
func NewSharing(stateDir string) (*Sharing, error) {
	if stateDir == "" {
		return nil, errors.New("state dir required")
	}
	return &Sharing{host: daemon.OpenSharing(stateDir)}, nil
}

// View is the last answer of the server with this device's own Always allow
// list, as JSON. It never blocks on the network.
func (s *Sharing) View() string { return s.host.View() }

// Refresh asks the server for the latest view.
func (s *Sharing) Refresh() error { return s.host.Refresh(context.Background()) }

// SetGrant gives "mine", "device", "person" or "everyone" the level "see",
// "view" or "control", or takes it away with "none". id is empty for mine and
// everyone. Less access counts here at once, offline too; more needs an
// answer first.
func (s *Sharing) SetGrant(kind, id, level string) error {
	return s.host.SetGrant(context.Background(), kind, id, level)
}

// Rename gives this device another name.
func (s *Sharing) Rename(name string) error { return s.host.Rename(context.Background(), name) }

// SetAlways lets a device or person in without asking, up to level "view" or
// "control". untilMS is when that ends, in Unix milliseconds. 0 means until it
// is turned off, for the owner's own devices only; for a person it has to end
// within 90 days. It covers the devices the person has now. The app must have
// confirmed its user first.
func (s *Sharing) SetAlways(kind, id, level string, untilMS int64) error {
	return s.host.SetAlways(context.Background(), kind, id, level, untilMS)
}

// ClearAlways turns Always allow off for a device or person. It counts at
// once and works offline.
func (s *Sharing) ClearAlways(kind, id string) error { return s.host.ClearAlways(kind, id) }

// ResumeAlways ends the pause that Stop began. The app must have confirmed
// its user first.
func (s *Sharing) ResumeAlways() error { return s.host.ResumeAlways(context.Background()) }

// MarkSeen notes that the owner has seen notices. Both are JSON lists of ids,
// or empty.
func (s *Sharing) MarkSeen(sessionsJSON, joinsJSON string) error {
	ids := func(text string) (list []string, err error) {
		if text != "" && json.Unmarshal([]byte(text), &list) != nil {
			err = errors.New("The list of notices could not be read.")
		}
		return list, err
	}
	sessions, err := ids(sessionsJSON)
	if err != nil {
		return err
	}
	joins, err := ids(joinsJSON)
	if err != nil {
		return err
	}
	return s.host.MarkSeen(context.Background(), sessions, joins)
}

// RemoveDevice removes another device of the same owner that joined after
// this one ("It wasn't me").
func (s *Sharing) RemoveDevice(id string) error {
	return s.host.RemoveDevice(context.Background(), id)
}
