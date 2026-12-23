package mobile

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/session"
)

// A host that cannot reach its server does not hear that someone was shut
// out. These tests cut both devices off, take the viewer's access away in
// Multies, and look at what still opens without anyone being asked. (Security
// review, December 2026.)

type cutProxy struct {
	*httptest.Server
	mu   sync.Mutex
	gone chan struct{} // closed while the way is cut
	cut  bool
}

func newCutProxy(t *testing.T, target string) *cutProxy {
	u, _ := url.Parse(target)
	rp := httputil.NewSingleHostReverseProxy(u)
	p := &cutProxy{gone: make(chan struct{})}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		cut, gone := p.cut, p.gone
		p.mu.Unlock()
		if cut {
			if hj, ok := w.(http.Hijacker); ok {
				if c, _, err := hj.Hijack(); err == nil {
					c.Close()
					return
				}
			}
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			select {
			case <-gone:
				cancel()
			case <-ctx.Done():
			}
		}()
		rp.ServeHTTP(w, r.WithContext(ctx))
	}))
	t.Cleanup(func() { p.sever(); p.Close() })
	return p
}

func (p *cutProxy) sever() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.cut {
		p.cut = true
		close(p.gone)
	}
}

func (p *cutProxy) restore() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cut {
		p.cut, p.gone = false, make(chan struct{})
	}
}

// newCutRig is a rig of two devices with a direct path between them and a
// server that can be taken away.
func newCutRig(t *testing.T) (*workspaceRig, *cutProxy) {
	var proxy *cutProxy
	r := newRig(t, true, func(target string) string {
		proxy = newCutProxy(t, target)
		return proxy.URL
	})
	return r, proxy
}

func (r *workspaceRig) waitDirect() {
	r.t.Helper()
	for end := time.Now().Add(40 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if p := r.host.d.PeerStatuses(); len(p) == 1 && p[0].Online && p[0].Endpoint != "" && !p[0].Relay {
			return
		}
		if time.Now().After(end) {
			r.t.Skip("this computer has no address the two engines can reach each other at")
		}
	}
}

func (r *workspaceRig) cutAndRevoke(p *cutProxy) {
	r.t.Helper()
	p.sever()
	r.multies.change(rigHost, func(d *rigDevice) { d.Grants = d.Grants[:1] })
	node := r.viewer.d.State().NodeID
	r.eventually("control did not take the access away", 5*time.Second, func() bool {
		m, err := r.store.Map(node)
		return err == nil && len(m.Peers) == 0
	})
}

func TestAlwaysAllowNeedsAServerThatAnswers(t *testing.T) {
	r, proxy := newCutRig(t)
	pass := aheadBy(t)
	r.share("view")
	if err := r.sharing.SetAlways("person", "usr_sam", "view", time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	r.waitDirect()
	verified := session.Hello{UserVerified: true}

	// A phone that slept for an hour asks when it is needed, and lets Sam in.
	pass(30 * time.Minute)
	v, _, err := r.from(r.viewer, verified)
	if err != nil || r.app.count(&r.app.asked) != 0 {
		t.Fatalf("after a sleep: %v, asked %d times", err, r.app.count(&r.app.asked))
	}
	v.Close()
	r.told("end")
	// A server away for as long as a restart or a cold start takes.
	r.cutAndRevoke(proxy)
	pass(110 * time.Second)
	if v, _, err = r.from(r.viewer, verified); err != nil || r.app.count(&r.app.asked) != 0 {
		t.Fatalf("a short outage: %v, asked %d times", err, r.app.count(&r.app.asked))
	}
	v.Close()
	r.told("end end")

	pass(daemon.ConfirmLimit - 100*time.Second)
	r.app.with(func() { r.app.answer = false })
	began := time.Now()
	if _, _, err := r.from(r.viewer, verified); err == nil {
		t.Fatal("let in")
	}
	if took := time.Since(began); took > 15*time.Second {
		t.Fatalf("decided after %s", took)
	}
	if n := r.app.count(&r.app.asked); n != 1 || len(r.app.unattended) != 2 {
		t.Fatalf("asked %d times, let in unasked %d times", n, len(r.app.unattended))
	}
	r.eventually("the app is not told that Always allow is suspended", 8*time.Second, func() bool { return strings.Contains(r.sharing.View(), `"suspended":true`) })
	// A person there may still say yes.
	r.app.with(func() { r.app.answer = true })
	if _, _, err := r.from(r.viewer, verified); err != nil {
		t.Fatalf("nobody can be asked any more: %v", err)
	}
	// The server is back: Sam is out.
	proxy.restore()
	r.eventually("Sam is still there", 15*time.Second, func() bool { return r.app.count(&r.app.ends) == 3 })
}

func TestReturnNeedsAServerThatAnswers(t *testing.T) {
	for _, revoked := range []bool{true, false} {
		t.Run(map[bool]string{true: "revoked meanwhile", false: "still allowed"}[revoked], func(t *testing.T) {
			r, proxy := newCutRig(t)
			pass := aheadBy(t)
			v, _ := r.admitted(false)
			r.waitDirect()
			r.lose(v)
			if revoked {
				r.cutAndRevoke(proxy)
			} else {
				proxy.sever()
			}
			pass(daemon.ConfirmLimit)
			ticket := v.ResumeTicket()
			if _, _, err := r.back(ticket); !errors.Is(err, errHostNotConfirmed) || err.Error() != "That device can't check who may view it right now. Try again." {
				t.Fatalf("a return without a server: %v", err)
			}
			if r.app.kinds() != "away" || r.app.count(&r.app.asked) != 1 {
				t.Fatalf("told %q, asked %d times", r.app.kinds(), r.app.count(&r.app.asked))
			}
			r.refused("a wrong ticket is still just wrong", newTicket())
			proxy.restore()
			_, _, err := r.back(ticket)
			if revoked {
				// Refused, or shut out before the refusal could be sent.
				if err == nil {
					t.Fatal("back after the access was taken away")
				}
				r.told("away gone end")
				if n := r.app.count(&r.app.asked); n != 1 {
					t.Fatalf("asked %d times", n)
				}
			}
			if !revoked && err != nil {
				t.Fatalf("the ticket was lost: %v", err)
			}
		})
	}
}

// A running session ends when the server has been silent for too long: soon
// when nobody was asked about it, later when a person allowed it.
func TestRunningSessionNeedsAServerThatAnswers(t *testing.T) {
	for _, always := range []bool{true, false} {
		t.Run(map[bool]string{true: "always allowed", false: "allowed by a person"}[always], func(t *testing.T) {
			r, proxy := newCutRig(t)
			pass := aheadBy(t)
			r.share("control")
			r.app.with(func() { r.app.autoDecide = true })
			if always {
				if err := r.sharing.SetAlways("person", "usr_sam", "control", time.Now().Add(time.Hour).UnixMilli()); err != nil {
					t.Fatal(err)
				}
			}
			r.waitDirect()
			v, app, err := r.from(r.viewer, session.Hello{UserVerified: always})
			if err != nil {
				t.Fatal(err)
			}
			r.eventually("control", 5*time.Second, func() bool {
				if app.control() != "allowed" {
					_ = v.RequestControl()
				}
				return app.control() == "allowed"
			})
			runs := func(step string) {
				t.Helper()
				time.Sleep(400 * time.Millisecond)
				select {
				case <-app.closed:
					t.Fatalf("%s: the session ended", step)
				default:
				}
				r.taps(v)
			}
			// The phone slept: the answer is old, but there is a server.
			pass(45 * time.Minute)
			runs("after a sleep")
			r.eventually("the server is not asked", 5*time.Second, func() bool { return r.host.d.ConfirmedFor() < time.Minute })

			r.cutAndRevoke(proxy)
			limit := daemon.ConfirmLimit
			if !always {
				pass(daemon.ConfirmLimit + daemon.ConfirmWait)
				runs("a person allowed it, 3 minutes")
				limit = daemon.AttendedConfirmLimit - daemon.ConfirmLimit
			}
			pass(limit)
			time.Sleep(300 * time.Millisecond)
			pass(daemon.ConfirmWait)
			select {
			case <-app.closed:
			case <-time.After(2 * time.Second):
				t.Fatal("the session goes on")
			}
			r.told("end")
			taps := r.app.count(&r.app.taps)
			_ = v.SendInputJSON(tap)
			time.Sleep(100 * time.Millisecond)
			if r.app.count(&r.app.taps) != taps {
				t.Fatal("a tap still counts")
			}
			r.refused("after it ended", v.ResumeTicket())
		})
	}
}

// Connections that say nothing, from others and from the viewer's own device,
// do not keep the viewer out.
func TestSilentConnectionsDoNotKeepAViewerOut(t *testing.T) {
	r := newWorkspaceRig(t)
	maya := r.third()
	v, _ := r.admitted(false)
	r.lose(v)
	for _, n := range []*rigNode{maya, r.viewer} {
		for i := 0; i < 20; i++ {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			conn, err := n.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(r.host.ip, SessionPort))
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
		}
	}
	began := time.Now()
	if _, _, err := r.back(v.ResumeTicket()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Fatalf("took %s", took)
	}
}

// deafConn takes a hello and cannot answer.
type deafConn struct {
	net.Conn
	from net.Addr
}

func (c deafConn) RemoteAddr() net.Addr      { return c.from }
func (c deafConn) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// Someone allows a viewer that is gone by then: no session, nobody is shown
// as away, and the history has no end without a start.
func TestAnswerThatCannotBeSentLeavesNothing(t *testing.T) {
	r := newWorkspaceRig(t)
	r.share("control")
	a, z := net.Pipe()
	defer a.Close()
	r.arrivals <- deafConn{z, net.TCPAddrFromAddrPort(netip.AddrPortFrom(r.viewer.ip, 40000))}
	go func() {
		_, _, _ = session.DialHello(a, r.viewer.d.Status().NodeName, nil, session.Hello{ResumeV1: true})
	}()
	r.told("end")
	sessMu.Lock()
	left := hosting.session
	sessMu.Unlock()
	if left != nil {
		t.Fatal("a session without a viewer")
	}
	v, _, err := r.from(r.viewer, session.Hello{})
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
	r.told("end end")
	r.history(1, 1, "viewer")
}

// The wait for the server is longer than a hello may take. The viewer still
// hears why it is refused, or gets in when the server answers in time.
func TestReturnWhileTheServerIsSlow(t *testing.T) {
	for _, answers := range []bool{false, true} {
		t.Run(map[bool]string{false: "stays away", true: "answers after 7 seconds"}[answers], func(t *testing.T) {
			r, proxy := newCutRig(t) // at helloWait, like the app
			pass := aheadBy(t)
			v, _ := r.admitted(false)
			r.waitDirect()
			r.lose(v)
			proxy.sever()
			pass(daemon.ConfirmLimit)
			if answers {
				later := time.AfterFunc(helloWait+time.Second, proxy.restore)
				defer later.Stop()
			}
			back, _, err := r.back(v.ResumeTicket())
			if answers && err != nil {
				t.Fatalf("the server answered in time: %v", err)
			}
			if !answers && !errors.Is(err, errHostNotConfirmed) {
				t.Fatalf("the viewer hears %v", err)
			}
			if back != nil {
				back.Close()
			}
		})
	}
}

// A viewer nobody always allows is asked about at once, server or not.
func TestNobodyWaitsForTheServerToBeAsked(t *testing.T) {
	r, proxy := newCutRig(t)
	pass := aheadBy(t)
	r.share("view")
	r.waitDirect()
	proxy.sever()
	pass(daemon.ConfirmLimit)
	began := time.Now()
	v, _, err := r.from(r.viewer, session.Hello{UserVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if took := time.Since(began); took > 3*time.Second || r.app.count(&r.app.asked) != 1 {
		t.Fatalf("took %s, asked %d times", took, r.app.count(&r.app.asked))
	}
}

// A phone wakes a moment before its network does: the first poll of the doubt
// fails, and the server is there a second later. The session goes on. Not named
// TestSession...: CI repeats those 30 times, and this one takes 8 seconds.
func TestRunningSessionOutlivesAPollThatFailed(t *testing.T) {
	r, proxy := newCutRig(t)
	pass := aheadBy(t)
	r.share("control")
	if err := r.sharing.SetAlways("person", "usr_sam", "control", time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	r.waitDirect()
	v, app, err := r.from(r.viewer, session.Hello{UserVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	proxy.sever()
	pass(daemon.ConfirmLimit)
	time.Sleep(time.Second)
	proxy.restore()
	r.eventually("the server is not asked again", daemon.ConfirmWait-2*time.Second, func() bool { return r.host.d.ConfirmedFor() < time.Minute })
	select {
	case <-app.closed:
		t.Fatal("the session ended")
	default:
	}
	r.taps(v)
}

// While a session doubts and its viewer taps all the time, a server that
// cannot be reached is asked now and then, not with every tap.
func TestDoubtDoesNotFloodTheServer(t *testing.T) {
	var polls atomic.Int64
	var proxy *cutProxy
	r := newRig(t, true, func(target string) string {
		proxy = newCutProxy(t, target)
		u, _ := url.Parse(proxy.URL)
		rp := httputil.NewSingleHostReverseProxy(u)
		front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/api/map") {
				polls.Add(1)
			}
			rp.ServeHTTP(w, req)
		}))
		t.Cleanup(front.Close)
		return front.URL
	})
	pass := aheadBy(t)
	r.share("control")
	if err := r.sharing.SetAlways("person", "usr_sam", "control", time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	r.waitDirect()
	v, app, err := r.from(r.viewer, session.Hello{UserVerified: true})
	if err != nil {
		t.Fatal(err)
	}
	proxy.sever()
	time.Sleep(3 * time.Second)
	before, began := polls.Load(), time.Now()
	pass(daemon.ConfirmLimit)
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		_ = v.SendInputJSON(tap)
		select {
		case <-app.closed:
		default:
			if time.Now().After(end) {
				t.Fatal("the session goes on")
			}
			continue
		}
		break
	}
	// The server had its time to answer, whatever the taps were doing when the
	// clock moved.
	if took := time.Since(began); took < daemon.ConfirmWait-time.Second {
		t.Fatalf("the session ended after %s", took)
	}
	// Both devices poll: each every 2 to 3.5 seconds, and once for the doubt.
	if n := polls.Load() - before; n < 2 || n > 16 {
		t.Fatalf("%d polls of two devices in the doubt", n)
	}
}
