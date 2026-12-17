package controlclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"fintex.au/mnet/internal/netmap"
)

// ErrNoSharing is a control server from before device permissions, or one
// this device did not join through Multies.
var ErrNoSharing = errors.New("control: device permissions are not offered by this server")

// Sharing asks for this device's view of what it shares, or with op changes
// or reports something first. Every answer is the whole view as it is after.
func (c *Client) Sharing(ctx context.Context, op *netmap.SharingOp) (*netmap.DeviceView, error) {
	method, body := http.MethodGet, []byte(nil)
	if op != nil {
		method = http.MethodPost
		body, _ = json.Marshal(op)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.url("/api/sharing"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if op != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	var view netmap.DeviceView
	if err := c.do(r, &view); err != nil {
		if StatusCode(err) == http.StatusNotFound {
			return nil, ErrNoSharing
		}
		return nil, err
	}
	if view.Device.ID == "" {
		return nil, decodeError{cause: fmt.Errorf("a device view without a device")}
	}
	view.Tidy()
	return &view, nil
}
