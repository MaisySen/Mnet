package mobile

import (
	"encoding/json"
	"errors"

	"fintex.au/mnet/internal/daemon"
)

// Handing a joined identity from the app to the process that runs the engine.
// On iOS the two have separate private folders. The app joins the workspace,
// where it can show what went wrong, and passes the result to the packet
// tunnel extension in the start request, which the system delivers privately.
// The text holds the device's private key and credential: never log or show it.

// ExportIdentity returns the joined identity saved in stateDir, or "" when
// this device has not joined a network.
func ExportIdentity(stateDir string) (string, error) {
	st, err := daemon.LoadState(stateDir)
	if err != nil {
		return "", errors.New("saved identity cannot be read")
	}
	if st.NodeID == "" || st.NodeToken == "" {
		return "", nil
	}
	b, err := json.Marshal(st)
	if err != nil {
		return "", errors.New("saved identity cannot be read")
	}
	return string(b), nil
}

// ImportIdentity makes an exported identity the one saved in stateDir. The
// app is the owner of the identity, so it replaces a different one there; the
// same one is left as it is. Call it only while no node uses stateDir.
func ImportIdentity(stateDir, identity string) error {
	next, err := daemon.ParseState([]byte(identity))
	if err != nil || next.NodeID == "" || next.NodeToken == "" {
		return errors.New("not a joined identity")
	}
	if now, err := daemon.LoadState(stateDir); err == nil && now.NodeID == next.NodeID && now.NodeToken == next.NodeToken {
		return nil
	}
	if next.Save(stateDir) != nil {
		return errors.New("identity cannot be saved")
	}
	return nil
}

// SavedServer, SavedNetwork and SavedName describe the identity in stateDir,
// for a start the system makes by itself, or "" without one.
func SavedServer(stateDir string) string  { return saved(stateDir).Server }
func SavedNetwork(stateDir string) string { return saved(stateDir).Network }
func SavedName(stateDir string) string    { return saved(stateDir).NodeName }

func saved(stateDir string) *daemon.State {
	st, err := daemon.LoadState(stateDir)
	if err != nil || st.NodeID == "" {
		return &daemon.State{}
	}
	return st
}
