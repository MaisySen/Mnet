package controlclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"fintex.au/mnet/internal/netmap"
)

// MultiesConfig is the control server's public answer to whether devices can
// join through a Multies workspace, and where that Multies is.
type MultiesConfig struct {
	Enabled    bool   `json:"enabled"`
	MultiesURL string `json:"multies_url"`
}

// MultiesBegin is the challenge the control server sets before an enrollment:
// the device proves it holds the private half of the key it enrolls by
// combining it with ServerKey and signing Nonce.
type MultiesBegin struct {
	Nonce     string `json:"nonce"`      // base64url of 32 random bytes
	ServerKey string `json:"server_key"` // base64url of a 32-byte X25519 public key
}

// MultiesHandoff is what the Multies approval page returned to the app
// (path A), together with the values the app chose when it opened the page.
type MultiesHandoff struct {
	Code        string `json:"code"`
	Verifier    string `json:"verifier"`
	WorkspaceID string `json:"workspace_id"`
	State       string `json:"state"`
	Challenge   string `json:"challenge"`
	RedirectURI string `json:"redirect_uri"`
}

// MultiesEnroll registers a device through Multies. Exactly one of Handoff
// (sign-in from the phone) and AddCode (a one-time code from Multies) is set.
type MultiesEnroll struct {
	PubKey     string          `json:"pubkey"`
	Name       string          `json:"name"`
	DeviceName string          `json:"device_name"`
	Platform   string          `json:"platform"`
	Nonce      string          `json:"nonce"`
	Proof      string          `json:"proof"`
	Handoff    *MultiesHandoff `json:"handoff,omitempty"`
	AddCode    string          `json:"add_code,omitempty"`
}

// MultiesEnrolled is the control server's answer to an enrollment: the
// ordinary approved join answer plus who and where the device now belongs.
type MultiesEnrolled struct {
	netmap.JoinResponse
	WorkspaceName string `json:"workspace_name"`
	OwnerName     string `json:"owner_name"`
}

// ErrMultiesOff is a control server that does not offer Multies enrollment:
// it answered the configuration route with 404 (a server older than the
// feature) or with enabled set to false.
var ErrMultiesOff = errors.New("control: Multies enrollment is not offered by this server")

// MultiesConfig asks the control server whether Multies enrollment is on.
// A server without the route is a server without the feature, not a fault.
func (c *Client) MultiesConfig(ctx context.Context) (*MultiesConfig, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/api/multies/config"), nil)
	if err != nil {
		return nil, err
	}
	var out MultiesConfig
	if err := c.do(r, &out); err != nil {
		var status statusError
		if errors.As(err, &status) && status.code == http.StatusNotFound {
			return &MultiesConfig{}, nil
		}
		return nil, err
	}
	if !out.Enabled {
		out.MultiesURL = ""
	}
	return &out, nil
}

// MultiesEnrollBegin asks for a proof challenge for the device's public key
// (standard base64, as in netmap.JoinRequest).
func (c *Client) MultiesEnrollBegin(ctx context.Context, pubKey string) (*MultiesBegin, error) {
	body, _ := json.Marshal(struct {
		PubKey string `json:"pubkey"`
	}{pubKey})
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/multies/enroll/begin"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	var out MultiesBegin
	if err := c.explained(r, &out); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.Nonce) == "" || strings.TrimSpace(out.ServerKey) == "" {
		return nil, fmt.Errorf("control: enrollment challenge is incomplete")
	}
	return &out, nil
}

// MultiesEnroll sends the enrollment. Its one-time code, verifier, proof and
// add code are passed as secrets: a refusal that repeats one is not shown.
func (c *Client) MultiesEnroll(ctx context.Context, req MultiesEnroll) (*MultiesEnrolled, error) {
	if (req.Handoff == nil) == (req.AddCode == "") {
		return nil, fmt.Errorf("control: an enrollment carries exactly one of a handoff and an add code")
	}
	body, _ := json.Marshal(req)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/multies/enroll"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	secrets := []string{req.Proof, req.AddCode}
	if req.Handoff != nil {
		secrets = append(secrets, req.Handoff.Code, req.Handoff.Verifier, req.Handoff.State)
	}
	var out MultiesEnrolled
	if err := c.explained(r, &out, secrets...); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.NodeID) == "" || strings.TrimSpace(out.NodeToken) == "" {
		return nil, fmt.Errorf("control: enrollment returned an incomplete device credential")
	}
	if !out.Approved {
		return nil, fmt.Errorf("control: enrollment returned a device that is not approved")
	}
	return &out, nil
}

// StatusCode is the HTTP status of a control reply that refused or failed
// the request that produced err, or 0 when err is not such a reply. 401 and
// 403 come back as ErrUnauthorized and ErrForbidden and report those codes.
func StatusCode(err error) int {
	var status statusError
	switch {
	case errors.As(err, &status):
		return status.code
	case errors.Is(err, ErrUnauthorized):
		return http.StatusUnauthorized
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	}
	return 0
}

// Reason is the control plane's own one-line explanation carried by a
// refusal, already cleaned by refusalReason, or "" when it gave none.
func Reason(err error) string {
	var refusedErr refusal
	if errors.As(err, &refusedErr) {
		return refusedErr.reason
	}
	var status statusError
	if errors.As(err, &status) {
		return status.reason
	}
	return ""
}

// Transport reports whether err means no reply came back at all: no
// connection, a dropped connection or a timeout on the way.
func Transport(err error) bool {
	var transport transportError
	return errors.As(err, &transport)
}
