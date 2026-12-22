package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web/index.html web/viewer.css web/viewer.js web/screen.js web/input.js
var webFiles embed.FS

// webPages is all the server gives out. The kinds are named here because
// http's own table follows the Windows registry, which some programs spoil,
// and a browser runs no script of another kind.
var webPages = map[string]struct{ file, kind string }{
	"/":           {"web/index.html", "text/html; charset=utf-8"},
	"/viewer.css": {"web/viewer.css", "text/css; charset=utf-8"},
	"/viewer.js":  {"web/viewer.js", "text/javascript; charset=utf-8"},
	"/screen.js":  {"web/screen.js", "text/javascript; charset=utf-8"},
	"/input.js":   {"web/input.js", "text/javascript; charset=utf-8"},
}

// webProtocol is the subprotocol the server answers with. The page offers it
// and the token: a browser drops a connection whose answer names none of what
// it offered, and the answer must not repeat the token.
const webProtocol = "mnet-web-v1"

// webMessageMost bounds one message from the page. The largest is typed text.
const webMessageMost = 16 << 10

var errWebNotOpened = errors.New("the page was not opened in time; run the command again")

// webServer serves the viewer's page on this computer only, and hands over
// the one WebSocket it accepts.
//
// What keeps others out: it listens on 127.0.0.1; it answers only requests
// made to that address and port, so a web site cannot reach it by pointing
// its own name here; it takes a WebSocket only from its own page (Origin) and
// only with the token. The token is in the part of the address after "#",
// which browsers send to no one, and the page removes it from the address
// bar at once.
//
// The token stays off command lines that other accounts can read, see
// webOpener. What remains is a program of the same person, or an
// administrator, who can read the browser's memory and files anyway. The
// token works once and for a short time, so what is read afterwards is
// worthless, and when somebody comes with it a second time the session ends:
// one of the two pages is not the person's.
type webServer struct {
	addr, origin string
	token        string
	ln           net.Listener
	srv          *http.Server
	page         chan *websocket.Conn
	timeUp       time.Time

	again chan struct{} // closed when the token was used and somebody tries it again

	mu    sync.Mutex
	used  bool // or no longer good
	given bool // to a page
	twice sync.Once
}

// newWebServer starts serving. The token is worth something for openWait.
func newWebServer(openWait time.Duration) (*webServer, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &webServer{addr: ln.Addr().String(), origin: "http://" + ln.Addr().String(), token: hex.EncodeToString(b[:]),
		ln: ln, page: make(chan *websocket.Conn, 1), again: make(chan struct{}), timeUp: time.Now().Add(openWait)}
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(io.Discard, "", 0)}
	go s.srv.Serve(ln)
	return s, nil
}

// URL is the page's address with the token in it.
func (s *webServer) URL() string { return s.origin + "/#" + s.token }

func (s *webServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src ws://"+s.addr+"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	if r.Host != s.addr {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/ws" {
		s.connect(w, r)
		return
	}
	page, ok := webPages[r.URL.Path]
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	b, err := webFiles.ReadFile(page.file)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	h.Set("Content-Type", page.kind)
	_, _ = w.Write(b)
}

// connect takes the page's WebSocket. Every refusal looks the same: what was
// wrong is nobody's business, and a browser does not tell its page anyway.
func (s *webServer) connect(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != s.origin || !s.take(websocket.Subprotocols(r)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, WriteBufferSize: 64 << 10, Subprotocols: []string{webProtocol},
		CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == s.origin }}
	c, err := up.Upgrade(w, r, nil)
	if err != nil {
		return // the token is used up all the same
	}
	c.SetReadLimit(webMessageMost)
	s.page <- c // room for one, and there is only ever one
}

// take uses the token up. It says yes once at most.
func (s *webServer) take(offered []string) bool {
	if len(offered) != 2 || offered[0] != webProtocol || subtle.ConstantTimeCompare([]byte(offered[1]), []byte(s.token)) != 1 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.given {
		s.twice.Do(func() { close(s.again) })
	}
	if s.used || !time.Now().Before(s.timeUp) {
		return false
	}
	s.used, s.given = true, true
	return true
}

// wait is the page's connection, or errWebNotOpened when none came while the
// token was good.
func (s *webServer) wait(ctx context.Context) (*websocket.Conn, error) {
	late := time.NewTimer(time.Until(s.timeUp))
	defer late.Stop()
	select {
	case c := <-s.page:
		return c, nil
	case <-ctx.Done():
	case <-late.C:
	}
	s.mu.Lock()
	taken := s.used
	s.used = true
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !taken {
		return nil, errWebNotOpened
	}
	// The page came in the last moment: its connection is being set up.
	select {
	case c := <-s.page:
		return c, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Second):
		return nil, errWebNotOpened
	}
}

// Close stops serving. A connection that was handed over is its owner's.
func (s *webServer) Close() {
	s.mu.Lock()
	s.used = true
	s.mu.Unlock()
	_ = s.srv.Close()
	select {
	case c := <-s.page:
		c.Close()
	default:
	}
}
