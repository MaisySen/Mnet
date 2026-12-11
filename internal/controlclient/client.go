// Package controlclient is the daemon's client for the Mnet control plane:
// join, map long polling, endpoint reporting and the relay socket.
package controlclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/relay"
)

// ErrUnauthorized marks a 401 from the control plane: the server no
// longer knows this node (state wiped, node deleted or token rotated).
// The daemon answers it by re-joining.
var ErrUnauthorized = errors.New("control: unauthorized")

// ErrForbidden is an authenticated request denied by current authorization.
var ErrForbidden = errors.New("control: forbidden")

// Transport errors may include the complete request URL and its credential
// query. Keep the cause available to errors.Is/As without printing it in
// operator-facing status or logs.
type transportError struct{ cause error }

func (e transportError) Error() string {
	return "control: request transport failed (details withheld to protect device credentials)"
}
func (e transportError) Unwrap() error { return e.cause }

type decodeError struct{ cause error }

func (e decodeError) Error() string {
	return "control: invalid response (details withheld to protect device credentials)"
}
func (e decodeError) Unwrap() error { return e.cause }

// Client talks to one control server as one node.
type Client struct {
	Base   string // https://control.example.com
	NodeID string
	Token  string
	HTTP   *http.Client
}

func (c *Client) url(path string) string {
	return strings.TrimRight(c.Base, "/") + path
}

func (c *Client) do(req *http.Request, out any) error {
	if c.NodeID != "" {
		req.Header.Set("X-Node-ID", c.NodeID)
		req.Header.Set("X-Node-Token", c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 70 * time.Second}
	}
	// Control replies may not select a new credential destination. Go's
	// default redirect policy copies custom X-Node-* headers, and 307/308
	// can replay the enrollment body (including an auth key). Clone a
	// caller-supplied client rather than mutating shared configuration.
	requestClient := *hc
	requestClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := requestClient.Do(req)
	if err != nil {
		return transportError{cause: err}
	}
	defer resp.Body.Close()
	// A proxy or control error may echo request credentials. Keep the
	// status and authorization classification, never its arbitrary body.
	// Classify before reading so an oversized/broken 401 still rejoins.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusUnauthorized {
			return ErrUnauthorized
		}
		if resp.StatusCode == http.StatusForbidden {
			return ErrForbidden
		}
		return statusError{code: resp.StatusCode}
	}
	const maxResponseBytes = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return transportError{cause: err}
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("control: response exceeds the 4 MiB limit")
	}

	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return decodeError{cause: err}
		}
	}
	return nil
}

// Join registers this device with a network.
func (c *Client) Join(ctx context.Context, req netmap.JoinRequest) (*netmap.JoinResponse, error) {
	b, _ := json.Marshal(req)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/join"), bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	var out netmap.JoinResponse
	if err := c.do(r, &out); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.NodeID) == "" || strings.TrimSpace(out.NodeToken) == "" {
		return nil, fmt.Errorf("control: join returned an incomplete device credential")
	}
	return &out, nil
}

// JoinStatus polls approval state.
func (c *Client) JoinStatus(ctx context.Context, nodeID, token string) (*netmap.JoinStatus, error) {
	q := url.Values{"node_id": {nodeID}, "token": {token}}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/api/join/status?"+q.Encode()), nil)
	if err != nil {
		return nil, err
	}
	var out netmap.JoinStatus
	if err := c.do(r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WaitMap long polls for the network map newer than since.
func (c *Client) WaitMap(ctx context.Context, since int64) (*netmap.Map, error) {
	q := url.Values{"since": {fmt.Sprint(since)}, "wait": {"1"}}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/api/map?"+q.Encode()), nil)
	if err != nil {
		return nil, err
	}
	var out netmap.Map
	if err := c.do(r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReportEndpoints tells the control server our current candidate endpoints.
func (c *Client) ReportEndpoints(ctx context.Context, eps []string) error {
	b, _ := json.Marshal(netmap.EndpointsUpdate{Endpoints: eps})
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/endpoints"), bytes.NewReader(b))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	return c.do(r, nil)
}

// relayReadWindow is how long the relay reader waits for any frame. The hub
// pings every relay.PingInterval, so this allows one lost ping plus the
// hub's own write deadline before the connection is treated as dead.
var relayReadWindow = 2*relay.PingInterval + 10*time.Second

// Relay is one live relay connection.
type Relay struct {
	ws   *websocket.Conn
	mu   sync.Mutex
	done chan struct{}
}

// DialRelay connects to the relay for this node. onPacket gets the source
// pubkey and the raw WireGuard packet for every inbound datagram.
func (c *Client) DialRelay(ctx context.Context, selfPubkey string, onPacket func(src string, pkt []byte)) (*Relay, error) {
	q := url.Values{"node_id": {c.NodeID}, "token": {c.Token}}
	u := strings.Replace(c.url("/api/relay/ws?"+q.Encode()), "http", "ws", 1)
	ws, resp, err := websocket.DefaultDialer.DialContext(ctx, u, nil)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return nil, ErrUnauthorized
		}
		if resp != nil && resp.StatusCode == http.StatusForbidden {
			return nil, ErrForbidden
		}
		return nil, transportError{cause: err}
	}
	r := &Relay{ws: ws, done: make(chan struct{})}
	window := relayReadWindow
	go func() {
		defer close(r.done)
		// ReadMessage errors do not close TCP. Release this reader's socket
		// before Done allows the daemon to reconnect. Repeated Close is safe.
		defer ws.Close()
		ws.SetReadLimit(relay.MaxPacket + relay.KeyLen + 16)
		// TCP alone can take minutes to hours to report a path that went
		// silent. Any frame from the hub, a ping included, renews the wait.
		ws.SetReadDeadline(time.Now().Add(window))
		ws.SetPingHandler(func(data string) error {
			ws.SetReadDeadline(time.Now().Add(window))
			// The reply gorilla's default handler sends. A failed write
			// is left for the next read or Send to report.
			ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(10*time.Second))
			return nil
		})
		for {
			mt, msg, err := ws.ReadMessage()
			if err != nil {
				return
			}
			ws.SetReadDeadline(time.Now().Add(window))
			if mt != websocket.BinaryMessage || len(msg) < relay.KeyLen+1 {
				continue
			}
			onPacket(relay.EncodeKey(msg[:relay.KeyLen]), msg[relay.KeyLen:])
		}
	}()
	return r, nil
}

// Send ships one packet to dstPubkey. Safe for concurrent use.
func (r *Relay) Send(dstPubkey string, pkt []byte) error {
	raw, err := relay.DecodeKey(dstPubkey)
	if err != nil {
		return err
	}
	frame := make([]byte, 0, relay.KeyLen+len(pkt))
	frame = append(frame, raw...)
	frame = append(frame, pkt...)
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.done:
		return fmt.Errorf("relay closed")
	default:
	}
	r.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return r.ws.WriteMessage(websocket.BinaryMessage, frame)
}

// Done closes when the relay connection dies.
func (r *Relay) Done() <-chan struct{} { return r.done }

// Close ends the relay connection.
func (r *Relay) Close() error { return r.ws.Close() }

// statusError is a non-success reply other than the two authorization answers.
type statusError struct{ code int }

func (e statusError) Error() string { return fmt.Sprintf("control: http %d", e.code) }

// Unreachable reports whether err means the control plane was not reached or
// could not answer: no connection, a server or gateway failure, a rate
// limit, or a reply that was not the control plane's. It is false for every
// decision made about this device or request, and for a request its caller
// canceled, so an unattended retry never repeats a refusal.
func Unreachable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var transport transportError
	var decode decodeError
	if errors.As(err, &transport) || errors.As(err, &decode) {
		return true
	}
	var status statusError
	if errors.As(err, &status) {
		return status.code >= 500 || status.code == http.StatusTooManyRequests || status.code == http.StatusRequestTimeout
	}
	return false
}
