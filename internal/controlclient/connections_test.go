package controlclient

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// connectionLog records which client connection carried each request and
// which connections the server has seen close.
type connectionLog struct {
	mu     sync.Mutex
	used   []string
	closed map[string]bool
}

func (l *connectionLog) server(handler http.HandlerFunc) *httptest.Server {
	l.closed = map[string]bool{}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.used = append(l.used, r.RemoteAddr)
		l.mu.Unlock()
		handler(w, r)
	}))
	ts.Config.ConnState = func(c net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			l.mu.Lock()
			l.closed[c.RemoteAddr().String()] = true
			l.mu.Unlock()
		}
	}
	ts.Start()
	return ts
}

func (l *connectionLog) connection(i int) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.used[i]
}

func (l *connectionLog) closedSoon(connection string) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		closed := l.closed[connection]
		l.mu.Unlock()
		if closed {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// A kept-alive connection belongs to the address the device had when it was
// opened. After the device moves, the next request must not wait on it.
func TestResetConnectionsMakesTheNextRequestDialAgain(t *testing.T) {
	for _, own := range []bool{false, true} {
		name := map[bool]string{false: "shared pool", true: "caller's client"}[own]
		t.Run(name, func(t *testing.T) {
			var log connectionLog
			ts := log.server(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) })
			defer ts.Close()
			c := &Client{Base: ts.URL, NodeID: "fixture-id", Token: "fixture-token"}
			if own {
				c.HTTP = &http.Client{Transport: &http.Transport{}}
			}
			defer c.ResetConnections()
			for i := 0; i < 2; i++ {
				if err := c.ReportEndpoints(context.Background(), nil); err != nil {
					t.Fatal(err)
				}
			}
			if log.connection(0) != log.connection(1) {
				t.Fatal("two requests in a row did not share a connection; the test proves nothing")
			}
			c.ResetConnections()
			if !log.closedSoon(log.connection(0)) {
				t.Fatal("the idle connection was not closed")
			}
			if err := c.ReportEndpoints(context.Background(), nil); err != nil {
				t.Fatal(err)
			}
			if log.connection(2) == log.connection(0) {
				t.Fatal("the request after the reset used the old connection")
			}
		})
	}
}

// A request that is still in flight keeps its connection; everything that
// starts after the reset dials its own.
func TestResetConnectionsLeavesARequestInFlightAlone(t *testing.T) {
	var log connectionLog
	release := make(chan struct{})
	held := make(chan struct{}, 1)
	ts := log.server(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/map" {
			held <- struct{}{}
			<-release
		}
		w.Write([]byte(`{}`))
	})
	defer ts.Close()
	c := &Client{Base: ts.URL, NodeID: "fixture-id", Token: "fixture-token"}
	defer c.ResetConnections()
	polled := make(chan error, 1)
	go func() { _, err := c.WaitMap(context.Background(), 1); polled <- err }()
	<-held
	c.ResetConnections()
	if err := c.ReportEndpoints(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if log.connection(1) == log.connection(0) {
		t.Fatal("a request after the reset shared the connection of the one in flight")
	}
	close(release)
	if err := <-polled; err != nil {
		t.Fatalf("the request in flight during the reset failed: %v", err)
	}
}
