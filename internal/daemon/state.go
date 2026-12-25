package daemon

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"fintex.au/mnet/internal/privatefs"
	"golang.org/x/crypto/curve25519"
)

// State is everything the daemon persists between runs.
type State struct {
	PrivateKey string `json:"private_key"` // WireGuard private key, base64
	PublicKey  string `json:"public_key"`
	Server     string `json:"server"`  // control plane base URL
	Network    string `json:"network"` // network name or ID
	NodeID     string `json:"node_id"`
	NodeToken  string `json:"node_token"`
	NodeName   string `json:"node_name"`
	// AuthKey is the pre-auth key used at join, kept so the node can
	// re-join by itself when the control plane forgets it (state wipe
	// on the server). Same sensitivity as the private key beside it.
	AuthKey string `json:"auth_key,omitempty"`
	// Enrollment says how the credential was issued. EnrollmentMulties: the
	// device joined through a Multies workspace and can only rejoin there.
	Enrollment string `json:"enrollment,omitempty"`

	ExitNode        bool     `json:"exit_node,omitempty"`        // offer to carry others' internet traffic
	AdvertiseRoutes []string `json:"advertise_routes,omitempty"` // subnet CIDRs this node serves
	UseExitNode     string   `json:"use_exit_node,omitempty"`    // peer name or mesh IP to send internet traffic via
}

// EnrollmentMulties marks a credential issued by the control plane's Multies
// enrollment. The device never asks to join again by itself: an unknown
// credential means it was removed, and only a new Multies enrollment brings
// it back.
const EnrollmentMulties = "multies"

func statePath(dir string) string { return filepath.Join(dir, "state.json") }

// LoadState reads the state file, or returns an empty state.
func LoadState(dir string) (*State, error) {
	if _, err := os.Lstat(statePath(dir)); err == nil {
		if err = privatefs.EnsureDir(dir); err != nil {
			return nil, err
		}
		if err = privatefs.ProtectFile(statePath(dir)); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	b, err := os.ReadFile(statePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return &State{}, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseState(b)
}

// ParseState reads and checks the contents of a state file.
func ParseState(b []byte) (*State, error) {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("identity state must be an object; file was not changed")
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	if err := s.validateIdentity(); err != nil {
		return nil, err
	}
	s.Server = CurrentServer(s.Server)
	return &s, nil
}

// Save writes the state file, owner readable only.
func (s *State) Save(dir string) error {
	if err := privatefs.EnsureDir(dir); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return privatefs.WriteFile(statePath(dir), b)
}

// EnsureKey generates and saves a WireGuard identity if we have none.
func (s *State) EnsureKey(dir string) error {
	if err := s.validateIdentity(); err != nil {
		return err
	}
	if s.PrivateKey != "" {
		return nil
	}
	var priv [32]byte
	if _, err := rand.Read(priv[:]); err != nil {
		return err
	}
	priv[0] &= 248
	priv[31] = (priv[31] & 127) | 64
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		return err
	}
	s.PrivateKey = base64.StdEncoding.EncodeToString(priv[:])
	s.PublicKey = base64.StdEncoding.EncodeToString(pub)
	if err := s.Save(dir); err != nil {
		// A retry must not mistake an unpublished in-memory identity for a
		// durable saved pair and skip the write after disk failure.
		s.PrivateKey = ""
		s.PublicKey = ""
		return err
	}
	return nil
}

// Validate existing key material instead of treating a broken identity as a
// fresh install. Metadata-only legacy state is allowed when no credential or
// half-key pair exists; this never repairs or rotates an existing identity.
func (s *State) validateIdentity() error {
	if s.NodeID != "" || s.NodeToken != "" {
		if strings.TrimSpace(s.NodeID) == "" || strings.TrimSpace(s.NodeToken) == "" || strings.TrimSpace(s.Server) == "" || strings.TrimSpace(s.Network) == "" {
			return fmt.Errorf("incomplete saved enrollment; identity file was not changed")
		}
	}
	if s.PrivateKey == "" && s.PublicKey == "" {
		if s.NodeID != "" || s.NodeToken != "" {
			return fmt.Errorf("saved device credential has no key pair; identity file was not changed")
		}
		return nil
	}
	private, err := base64.StdEncoding.DecodeString(s.PrivateKey)
	if err != nil || len(private) != 32 {
		return fmt.Errorf("invalid saved private key; identity file was not changed")
	}
	public, err := base64.StdEncoding.DecodeString(s.PublicKey)
	if err != nil || len(public) != 32 {
		return fmt.Errorf("invalid saved public key; identity file was not changed")
	}
	expected, err := curve25519.X25519(private, curve25519.Basepoint)
	if err != nil || !bytes.Equal(expected, public) {
		return fmt.Errorf("saved key pair does not match; identity file was not changed")
	}
	return nil
}

// A saved node credential belongs to its enrolled control target. Passing new
// startup flags must not disclose it to a different server or silently move a
// device between networks. Leave removes the identity; a separate state
// directory is a separate identity.
func (s *State) validateJoinTarget(server, network string) error {
	if s.NodeID == "" && s.NodeToken == "" {
		return nil
	}
	if (server != "" && !sameServer(server, s.Server)) || (network != "" && network != s.Network) {
		// The person may hold only an invite link: say where the device
		// belongs, not that some "target" differs.
		if s.Server == "" || s.Network == "" {
			return fmt.Errorf("this device is already enrolled with a different server or network; run `mnet leave` first to join another one")
		}
		return fmt.Errorf("this device is already enrolled in network %q on %s, and was asked to join a different one; reconnect to %q with a plain `mnet up`, or run `mnet leave` first to move this device to the other network", s.Network, serverHost(s.Server), s.Network)
	}
	return nil
}

// sameServer reports whether two control server addresses name the same
// place. A trailing slash and the letter case of the scheme and host do not
// matter: an invite always writes the host in lower case, a person typing
// --server may not have. Everything else must match exactly. A server that
// moved is the same at its old and its new address.
func sameServer(a, b string) bool { return sameAddress(CurrentServer(a), CurrentServer(b)) }

func sameAddress(a, b string) bool {
	a, b = strings.TrimRight(a, "/"), strings.TrimRight(b, "/")
	if a == b {
		return true
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host) &&
		ua.User.String() == ub.User.String() && ua.Path == ub.Path && ua.RawQuery == ub.RawQuery && ua.Fragment == ub.Fragment
}

// serverHost is the part of a control server address a person recognises.
func serverHost(server string) string {
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		return u.Host
	}
	return strings.TrimRight(server, "/")
}
