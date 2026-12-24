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
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// pool carries the requests of every Client that brings no HTTP client of
// its own. It is a copy of the default transport, so proxy settings apply,
// and ResetConnections replaces it.
var pool atomic.Pointer[http.Transport]

func pooled() *http.Transport {
	for {
		if t := pool.Load(); t != nil {
			return t
		}
		pool.CompareAndSwap(nil, newTransport())
	}
}

func newTransport() *http.Transport {
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		return base.Clone()
	}
	return &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
}

// ResetConnections makes every later request dial a new connection. A kept
// connection belongs to the network address the device had when it was
// opened; after the device moves it can stay silent until a timeout.
//
// Idle connections are closed now. A request still in flight keeps its
// connection until it ends, and closing idle ones alone would let the next
// request share that connection over HTTP/2, so the pool itself is replaced.
// A caller-supplied HTTP client is not replaced: its idle connections are
// closed.
func (c *Client) ResetConnections() {
	if c.HTTP != nil {
		c.HTTP.CloseIdleConnections()
		return
	}
	if old := pool.Swap(newTransport()); old != nil {
		old.CloseIdleConnections()
	}
}

func (c *Client) do(req *http.Request, out any) error {
	return c.exchange(req, out, false)
}

// explained is do for the enrollment routes, whose refusals tell the user
// what to do next. secrets are the credentials this request carried.
func (c *Client) explained(req *http.Request, out any, secrets ...string) error {
	return c.exchange(req, out, true, secrets...)
}

func (c *Client) exchange(req *http.Request, out any, explain bool, secrets ...string) error {
	if c.NodeID != "" {
		req.Header.Set("X-Node-ID", c.NodeID)
		req.Header.Set("X-Node-Token", c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 70 * time.Second, Transport: pooled()}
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
	// An enrollment refusal adds only the control plane's own bounded reason;
	// the status alone still classifies an oversized or broken reply.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		reason := ""
		if explain {
			reason = refusalReason(resp.Body, append(secrets, c.Token))
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return refused(ErrUnauthorized, reason)
		}
		if resp.StatusCode == http.StatusForbidden {
			return refused(ErrForbidden, reason)
		}
		return statusError{code: resp.StatusCode, reason: reason, retryAfter: retryAfter(resp.Header)}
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
	r.Header.Set(netmap.CapsHeader, netmap.CapAccess1)
	var out netmap.JoinResponse
	if err := c.explained(r, &out, req.AuthKey, req.NodeToken); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.NodeID) == "" || strings.TrimSpace(out.NodeToken) == "" {
		return nil, fmt.Errorf("control: join returned an incomplete device credential")
	}
	return &out, nil
}

// JoinStatus polls approval state. The device's credential goes in the
// X-Node-ID and X-Node-Token headers, as for /api/map, never in the address,
// where proxies and server logs keep it.
func (c *Client) JoinStatus(ctx context.Context, nodeID, token string) (*netmap.JoinStatus, error) {
	return c.joinStatus(ctx, nodeID, token, false)
}

// InviteJoinStatus is JoinStatus for a device joined with an invite or typed
// details. A control server from before the header form sees no credential
// there and answers 401; it is asked once more the old way, with the
// credential in the address. A Multies device never does this: its 401
// means removed.
func (c *Client) InviteJoinStatus(ctx context.Context, nodeID, token string) (*netmap.JoinStatus, error) {
	st, err := c.joinStatus(ctx, nodeID, token, false)
	if errors.Is(err, ErrUnauthorized) {
		return c.joinStatus(ctx, nodeID, token, true)
	}
	return st, err
}

func (c *Client) joinStatus(ctx context.Context, nodeID, token string, inAddress bool) (*netmap.JoinStatus, error) {
	path := "/api/join/status"
	if inAddress {
		path += "?" + url.Values{"node_id": {nodeID}, "token": {token}}.Encode()
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(path), nil)
	if err != nil {
		return nil, err
	}
	if !inAddress {
		r.Header.Set("X-Node-ID", nodeID)
		r.Header.Set("X-Node-Token", token)
	}
	var out netmap.JoinStatus
	if err := c.explained(r, &out, token); err != nil {
		return nil, err
	}
	return &out, nil
}

// WaitMap long polls for the network map newer than since.
func (c *Client) WaitMap(ctx context.Context, since int64) (*netmap.Map, error) {
	q := url.Values{"since": {fmt.Sprint(since)}, "wait": {"1"}}
	return c.networkMap(ctx, "/api/map?"+q.Encode())
}

// Map asks for the network map as it is now, without waiting for a change.
func (c *Client) Map(ctx context.Context) (*netmap.Map, error) { return c.networkMap(ctx, "/api/map") }

// WaitMapPunching is WaitMap for a caller that acts on the map's Punch
// requests. The request says so (netmap.PunchParam), and the control plane
// may end the wait early with one; the map's version is then unchanged.
func (c *Client) WaitMapPunching(ctx context.Context, since int64) (*netmap.Map, error) {
	q := url.Values{"since": {fmt.Sprint(since)}, "wait": {"1"}, netmap.PunchParam: {"1"}}
	return c.networkMap(ctx, "/api/map?"+q.Encode())
}

// MapPunching is Map for a caller that acts on the map's Punch requests.
func (c *Client) MapPunching(ctx context.Context) (*netmap.Map, error) {
	return c.networkMap(ctx, "/api/map?"+netmap.PunchParam+"=1")
}

func (c *Client) networkMap(ctx context.Context, path string) (*netmap.Map, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(path), nil)
	if err != nil {
		return nil, err
	}
	// This build refuses every connection its map does not allow
	// (internal/meshfilter and the session host), so it may say so.
	r.Header.Set(netmap.CapsHeader, netmap.CapAccess1)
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

// Leave asks the control server to remove this device from its network. It
// carries the node credential and no body.
func (c *Client) Leave(ctx context.Context) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url("/api/leave"), nil)
	if err != nil {
		return err
	}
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
type statusError struct {
	code       int
	reason     string
	retryAfter time.Duration
}

func (e statusError) Error() string {
	if e.reason != "" {
		return fmt.Sprintf("control: http %d: %s", e.code, e.reason)
	}
	return fmt.Sprintf("control: http %d", e.code)
}

// refusal is an authorization answer together with the control plane's reason.
type refusal struct {
	class  error
	reason string
}

func (e refusal) Error() string { return e.class.Error() + ": " + e.reason }
func (e refusal) Unwrap() error { return e.class }

func refused(class error, reason string) error {
	if reason == "" {
		return class
	}
	return refusal{class: class, reason: reason}
}

const (
	maxRefusalBody   = 1024
	maxRefusalReason = 256
	// maxRetryAfter keeps a broken or hostile header from parking a caller.
	maxRetryAfter = time.Hour
)

var refusalLink = regexp.MustCompile(`\S*://\S*`)

// refusalReason returns the control plane's one-line explanation of a
// refused enrollment, or "" when the reply is not its error document. The
// text reaches status output and logs: it is the first line only, printable
// ASCII, at most maxRefusalReason bytes, without links, and dropped whole
// when it repeats a credential the request carried.
func refusalReason(body io.Reader, secrets []string) string {
	raw, _ := io.ReadAll(io.LimitReader(body, maxRefusalBody))
	var reply netmap.APIError
	if json.Unmarshal(raw, &reply) != nil {
		return ""
	}
	line, _, _ := strings.Cut(reply.Error, "\n")
	reason := strings.TrimSpace(strings.Map(func(c rune) rune {
		if c < 0x20 || c > 0x7e {
			return -1
		}
		return c
	}, line))
	for _, secret := range secrets {
		if secret != "" && strings.Contains(reason, secret) {
			return ""
		}
	}
	reason = refusalLink.ReplaceAllString(reason, "[link removed]")
	if len(reason) > maxRefusalReason {
		reason = reason[:maxRefusalReason]
	}
	return reason
}

// retryAfter reads a Retry-After given in seconds. The date form is ignored:
// this device's clock is not the server's.
func retryAfter(h http.Header) time.Duration {
	seconds, err := strconv.ParseInt(strings.TrimSpace(h.Get("Retry-After")), 10, 64)
	if err != nil || seconds <= 0 {
		return 0
	}
	if seconds > int64(maxRetryAfter/time.Second) {
		return maxRetryAfter
	}
	return time.Duration(seconds) * time.Second
}

// RetryAfter is the wait the control plane asked for with the reply that
// produced err, or zero when it asked for none.
func RetryAfter(err error) time.Duration {
	var status statusError
	if errors.As(err, &status) {
		return status.retryAfter
	}
	return 0
}

// RateLimited reports whether the control plane answered that this caller
// asks too often. The request was understood and nothing is wrong with the
// device or its authorization.
func RateLimited(err error) bool {
	var status statusError
	return errors.As(err, &status) && status.code == http.StatusTooManyRequests
}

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
