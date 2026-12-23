package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"time"

	"fintex.au/mnet/internal/bootclock"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/deskhost"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/session"
)

const (
	// hostPeersWait bounds a question for the session peers. deskhost asks
	// every 125 ms, and a session outlives missed answers for a second: this
	// leaves time to ask again.
	hostPeersWait = 400 * time.Millisecond
	// hostStatusWait bounds a question for the status.
	hostStatusWait = time.Second
	// hostDialWait bounds a connection on this computer. Windows takes two
	// seconds to say that nothing listens.
	hostDialWait = 300 * time.Millisecond
	// maxLocalAnswer bounds an answer of the local API.
	maxLocalAnswer = 4 << 20
)

// getLocal reads one answer of the local API whole, so that the next request
// can use the same connection.
func getLocal(ctx context.Context, hc *http.Client, path string) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase()+path, nil)
	if err != nil {
		return nil, nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if err := responseError(resp); err != nil {
		return nil, nil, err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxLocalAnswer+1))
	if err != nil {
		return nil, nil, err
	}
	if len(b) > maxLocalAnswer {
		return nil, nil, errors.New("the local daemon's answer is too long")
	}
	return b, resp.Header, nil
}

// hostAPI asks the daemon for the session evidence and the status, over one
// connection that it keeps. Every connection is checked before anything, the
// local capability above all, is sent on it.
type hostAPI struct {
	hc  *http.Client
	now func() time.Duration // counts sleep where it can

	mu        sync.Mutex
	confirmed time.Duration // how old the control server's last answer was, negative if not known...
	at        time.Duration // ...when the evidence was asked for
}

func newHostAPI(dir string, dial func(context.Context) (net.Conn, error), verify func(net.Conn) error) *hostAPI {
	hc := client(dir)
	t := hc.Transport.(localapi.Transport)
	// Its own transport: no proxy, whatever the environment says.
	t.Base = &http.Transport{
		DisableCompression: true, MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Minute,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, hostDialWait)
			defer cancel()
			c, err := dial(ctx)
			if err != nil {
				return nil, errNotReached
			}
			if verify != nil {
				if err := verify(c); err != nil {
					c.Close()
					return nil, err
				}
			}
			return c, nil
		},
	}
	hc.Transport = t
	return &hostAPI{hc: hc, now: bootclock.Running, confirmed: -1}
}

// dialDaemon connects to the local API as the CLI's other commands do.
func dialDaemon(dir string) func(context.Context) (net.Conn, error) {
	network, addr := daemon.SocketPath(dir)
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
}

func (a *hostAPI) status(ctx context.Context) (*daemon.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, hostStatusWait)
	defer cancel()
	b, _, err := getLocal(ctx, a.hc, "/localapi/status")
	if err != nil {
		return nil, hostRequestError(err)
	}
	var st daemon.Status
	if json.Unmarshal(b, &st) != nil {
		return nil, errors.New("the local daemon's status cannot be read")
	}
	return &st, nil
}

// peers is deskhost's Peers.
func (a *hostAPI) peers() ([]daemon.SessionPeer, error) {
	asked := a.now()
	a.setConfirmed(-1, asked)
	ctx, cancel := context.WithTimeout(context.Background(), hostPeersWait)
	defer cancel()
	b, header, err := getLocal(ctx, a.hc, "/localapi/session-peers")
	switch {
	case err != nil && unanswered(err):
		return nil, fmt.Errorf("%w: %w", deskhost.ErrNoAnswer, hostRequestError(err))
	case err != nil:
		return nil, hostRequestError(err)
	}
	var peers []daemon.SessionPeer
	if json.Unmarshal(b, &peers) != nil {
		return nil, errors.New("the local daemon's session evidence cannot be read")
	}
	a.setConfirmed(confirmedHeader(header), asked)
	return peers, nil
}

// setConfirmed notes what evidence asked for at asked says. Its age counts
// from the question, as in the daemon: the computer may sleep before the
// answer is read.
func (a *hostAPI) setConfirmed(d, asked time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.confirmed, a.at = d, asked
}

// confirmedHeader is what the evidence says of the control server's last
// answer, negative when it says nothing that can be read.
func confirmedHeader(h http.Header) time.Duration {
	secs, err := strconv.ParseUint(h.Get(daemon.ConfirmedForHeader), 10, 31)
	if err != nil {
		return -1
	}
	return time.Duration(secs) * time.Second
}

// confirmedFor is deskhost's ConfirmedFor: of the evidence peers gave last.
func (a *hostAPI) confirmedFor() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.confirmed < 0 {
		return -1
	}
	return a.confirmed + max(a.now()-a.at, 0)
}

// unanswered reports whether err, of a question to the local API, only says
// that no answer came, or not all of one: a timeout, a connection that failed,
// one that closed. Everything else is an answer and so a no: a credential that
// is refused or cannot be read, a program that is not the daemon, an error of
// the daemon's own, and a reply that is not HTTP.
//
// io.ErrUnexpectedEOF is a reply that was in order as far as it came. A daemon
// that is stopped while it answers leaves that, and what came says nothing
// about the viewer. A reply cut inside a line of its head is taken for a
// malformed one by net/http, and so here: too rare to tell apart.
func unanswered(err error) bool {
	var request *url.Error
	if errors.As(err, &request) {
		err = request.Err // a net.Error itself, whatever it holds
	}
	var timeout net.Error
	var network *net.OpError
	return errors.As(err, &timeout) && timeout.Timeout() ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.As(err, &network) || errors.Is(err, errNotReached) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		err != nil && err.Error() == serverClosedIdle
}

// serverClosedIdle is all of the error net/http gives when it sees that a
// connection has closed before it wrote the question. It exports no value.
const serverClosedIdle = "http: server closed idle connection"

// hostRequestError keeps the reasons this command adds to daemonRequestError.
func hostRequestError(err error) error {
	var request *url.Error
	if errors.As(err, &request) {
		err = request.Err // without the internal address
	}
	var transport net.Error
	switch {
	case errors.Is(err, errNotReached), errors.Is(err, errOtherDaemon), errors.Is(err, errNoDaemonService):
		return err
	case errors.As(err, &transport) || errors.Is(err, localapi.ErrCredential) || errors.Is(err, localapi.ErrDamagedCredential) || errors.Is(err, localapi.ErrNeedsAdministrator):
		return daemonRequestError(err)
	}
	return err // the daemon's own refusal
}

var (
	errNotReached      = daemonRequestError(errors.New("no connection"))
	errOtherDaemon     = errors.New("the program that answers as Mnet's local API is not the mnetd service: not sharing, since it could name anybody as an approved device. Stop that program and start the service (sc.exe start mnetd, as Administrator)")
	errNoDaemonService = errors.New("the mnetd service is not running on this computer, so nothing shows that its local API is really Mnet's: not sharing. Install or start the service (sc.exe start mnetd, as Administrator). For engineering runs of mnetd outside the service there is --allow-unverified-daemon")
)

type addrPort = netip.AddrPort

func addrPortOf(a net.Addr) addrPort {
	if tcp, ok := a.(*net.TCPAddr); ok && tcp != nil {
		ap := tcp.AddrPort()
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	return addrPort{}
}

// tcpRow is one line of the system's table of TCP sockets.
type tcpRow struct {
	local, remote addrPort
	listening     bool
	pid           uint32
}

// checkDaemonConn reports whether the program at the other end of the
// connection from client to server is the process service: it alone listens
// there, and it holds that end of this very connection, so a listener that
// was swapped since is noticed too. Anything not known is a no.
func checkDaemonConn(client, server addrPort, rows []tcpRow, service uint32) error {
	if service == 0 || !client.IsValid() || !server.IsValid() {
		return errOtherDaemon
	}
	listens, holds := false, false
	for _, r := range rows {
		if r.local != server {
			continue
		}
		switch {
		case r.listening:
			if r.pid != service {
				return errOtherDaemon
			}
			listens = true
		case r.remote == client:
			if r.pid != service {
				return errOtherDaemon
			}
			holds = true
		}
	}
	if !listens || !holds {
		return errOtherDaemon
	}
	return nil
}

// hostPaths knows, from the last status, which viewers are reached directly.
// Everyone else is held to the relay's allowance, as on phones.
type hostPaths struct {
	mu     sync.Mutex
	direct map[netip.Addr]bool
	last   *daemon.Status // the last good one
	missed int            // questions in a row without an answer since
}

// take takes in an answer to a question for the status.
func (p *hostPaths) take(st *daemon.Status, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.direct = nil
	if err != nil || st == nil {
		p.missed++
		return
	}
	p.last, p.missed, p.direct = st, 0, map[netip.Addr]bool{}
	for _, peer := range st.Peers {
		if ip, err := netip.ParseAddr(peer.IPv4); err == nil && peer.Endpoint != "" && !peer.Relay {
			p.direct[ip.Unmap()] = true
		}
	}
}

// moved reports whether this computer is no longer on the mesh as name at ip:
// the daemon says so, or has not answered three times in a row.
func (p *hostPaths) moved(ip, name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.missed >= 3 || p.last != nil && (p.last.Status != "up" || p.last.IPv4 != ip || p.last.NodeName != name)
}

// rate is deskhost's ScreenRate. The function it returns only reads.
func (p *hostPaths) rate(viewer net.Addr) func() int {
	ip := addrPortOf(viewer).Addr()
	return func() int {
		p.mu.Lock()
		defer p.mu.Unlock()
		if ip.IsValid() && p.direct[ip] {
			return 0
		}
		return session.RelayedScreenBytesPerSecond
	}
}
