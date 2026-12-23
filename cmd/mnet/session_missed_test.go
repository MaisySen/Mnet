package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/deskhost"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/session"
)

// An answer of the local daemon that does not come is not a no: the viewer's
// session goes on while the daemon is asked again, for as long as one question
// may take. A no ends it at the next question, as before.
func TestCLIMissedAnswerIsNoRefusal(t *testing.T) {
	peer := daemon.SessionPeer{Name: "host", IPv4: "100.64.0.1", PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	yes := func() ([]daemon.SessionPeer, error) { return []daemon.SessionPeer{peer}, nil }
	gone := func() ([]daemon.SessionPeer, error) { return nil, nil }
	missed := func() ([]daemon.SessionPeer, error) { return nil, fmt.Errorf("%w: down", deskhost.ErrNoAnswer) }
	hangs := func() ([]daemon.SessionPeer, error) { time.Sleep(2 * time.Second); return missed() }
	type answer = func() ([]daemon.SessionPeer, error)
	const never = time.Duration(0)
	for _, c := range []struct {
		name string
		says func(at time.Duration) answer // by the time since the session began
		min  time.Duration
		max  time.Duration // never: the session goes on
	}{
		{"one is missed", func(at time.Duration) answer {
			if at > 4500*time.Millisecond && at < 5200*time.Millisecond {
				return missed
			}
			return yes
		}, 0, never},
		{"one hangs", func(at time.Duration) answer {
			if at > 4500*time.Millisecond && at < 5500*time.Millisecond {
				return hangs
			}
			return yes
		}, 0, never},
		{"the daemon starts again", func(at time.Duration) answer {
			if at > 4500*time.Millisecond && at < 6500*time.Millisecond {
				return missed
			}
			return yes
		}, 0, never},
		// The last answer is of 4 s: nothing is seen on one older than 3 s.
		{"none comes", func(at time.Duration) answer {
			if at > 4500*time.Millisecond {
				return missed
			}
			return yes
		}, 6 * time.Second, 7100 * time.Millisecond},
		{"all hang", func(at time.Duration) answer {
			if at > 4500*time.Millisecond {
				return hangs
			}
			return yes
		}, 6 * time.Second, 7100 * time.Millisecond},
		{"a no", func(at time.Duration) answer {
			if at > 4500*time.Millisecond {
				return gone
			}
			return yes
		}, 0, 5100 * time.Millisecond},
		{"a no after a missed one", func(at time.Duration) answer {
			switch {
			case at > 5200*time.Millisecond:
				return gone
			case at > 4500*time.Millisecond:
				return missed
			}
			return yes
		}, 0, 5500 * time.Millisecond},
		{"an error that is an answer", func(at time.Duration) answer {
			if at > 4500*time.Millisecond {
				return func() ([]daemon.SessionPeer, error) { return nil, errors.New("refused") }
			}
			return yes
		}, 0, 5100 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				viewer, host := net.Pipe()
				go func() {
					m, err := session.Accept(host, "host", func(session.Hello, net.Addr) (bool, string) { return true, "" })
					if err == nil {
						<-m.Closed()
						m.Close()
					}
				}()
				m, err := session.Dial(viewer, "viewer")
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					m.Close()
					time.Sleep(3 * time.Second) // questions that hang end by themselves
				}()
				began := time.Now()
				a := &cliSessionAuthorization{peer: peer, lookup: func() ([]daemon.SessionPeer, error) { return c.says(time.Since(began))() }}
				if !a.check() {
					t.Fatal("refused at the start")
				}
				go a.watch(m)
				select {
				case <-m.Closed():
					if took := time.Since(began); c.max == never || took < c.min || took > c.max {
						t.Errorf("ended after %v, want between %v and %v", took, c.min, c.max)
					}
					if !a.denied.Load() {
						t.Error("ended, but not as denied")
					}
				case <-time.After(20 * time.Second):
					if c.max != never {
						t.Error("the session went on")
					}
				}
			})
		})
	}
}

// What counts as no answer: only that none came, or not all of one.
func TestCLIMissedPeersAreToldFromARefusal(t *testing.T) {
	reply := func(code int, body io.Reader) cliEvidenceTransport {
		return func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: code, Body: io.NopCloser(body), Header: make(http.Header)}, nil
		}
	}
	fails := func(err error) cliEvidenceTransport {
		return func(*http.Request) (*http.Response, error) { return nil, err }
	}
	for _, c := range []struct {
		name   string
		via    cliEvidenceTransport
		missed bool
	}{
		{"not listening", fails(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}), true},
		{"late", func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() }, true},
		{"cut off", reply(200, io.MultiReader(strings.NewReader("[{"), failingReader{io.ErrUnexpectedEOF})), true},
		{"credential refused", fails(localapi.ErrCredential), false},
		{"credential damaged", fails(localapi.ErrDamagedCredential), false},
		{"no rights to the credential", fails(localapi.ErrNeedsAdministrator), false},
		{"unauthorized", reply(401, strings.NewReader("no")), false},
		{"an error of the daemon", reply(503, strings.NewReader("no")), false},
		{"not readable", reply(200, strings.NewReader("hello")), false},
		{"too long", reply(200, strings.NewReader(strings.Repeat(" ", (4<<20)+1))), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := readCLISessionPeers(&http.Client{Transport: c.via})
			if err == nil || errors.Is(err, deskhost.ErrNoAnswer) != c.missed {
				t.Errorf("%v: missed %v, want %v", err, !c.missed, c.missed)
			}
			var internal *url.Error
			if errors.As(err, &internal) || err != nil && strings.Contains(err.Error(), "/localapi/") {
				t.Errorf("%v shows the internal address", err)
			}
		})
	}
}

// The same for replies that are not HTTP, or not all of it.
func TestCLIUnreadableReplyIsARefusal(t *testing.T) {
	for _, r := range rawReplies {
		t.Run(r.name, func(t *testing.T) {
			dial := answerRaw(t, r.reply)
			_, err := readCLISessionPeers(&http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }}})
			if err == nil || errors.Is(err, deskhost.ErrNoAnswer) != r.missed {
				t.Errorf("%v: missed %v, want %v", err, !r.missed, r.missed)
			}
		})
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// The person at the host has said yes by then: an answer missed there must not
// throw that away.
func TestCLIMissedAnswerAfterTheYes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	peer := daemon.SessionPeer{Name: "host", IPv4: "127.0.0.1", PublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	go func() {
		if m, _ := session.Listen(ln, "host", func(session.Hello, net.Addr) (bool, string) { return true, "" }); m != nil {
			<-m.Closed()
			m.Close()
		}
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	a := &cliSessionAuthorization{peer: peer, lookup: func() ([]daemon.SessionPeer, error) {
		if asked++; asked == 2 {
			return nil, deskhost.ErrNoAnswer
		}
		return []daemon.SessionPeer{peer}, nil
	}}
	m, err := dialAuthorizedCLI(conn, "viewer", 10*time.Second, peer, a.answer)
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	if asked != 3 {
		t.Errorf("asked %d times, want 3", asked)
	}
}
