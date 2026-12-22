package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func startWebServer(t *testing.T) *webServer {
	t.Helper()
	s, err := newWebServer(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func webToken(t *testing.T, s *webServer) string {
	t.Helper()
	u, err := url.Parse(s.URL())
	if err != nil || u.Fragment == "" {
		t.Fatalf("no token in the fragment of %q: %v", s.URL(), err)
	}
	return u.Fragment
}

// webConnect opens the page's WebSocket as a browser does.
func webConnect(s *webServer, origin, host string, protocols ...string) (*websocket.Conn, int, error) {
	d := websocket.Dialer{Subprotocols: protocols, HandshakeTimeout: 5 * time.Second}
	h := http.Header{}
	if origin != "" {
		h.Set("Origin", origin)
	}
	if host != "" {
		h.Set("Host", host)
	}
	c, resp, err := d.Dial("ws://"+s.addr+"/ws", h)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	return c, status, err
}

func webGet(t *testing.T, s *webServer, method, path, host string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+s.addr+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func TestWebServerIsOnLoopbackOnly(t *testing.T) {
	a, b := startWebServer(t), startWebServer(t)
	if !strings.HasPrefix(a.addr, "127.0.0.1:") || a.addr == b.addr {
		t.Fatalf("addresses %q and %q", a.addr, b.addr)
	}
}

func TestTokenOnlyInFragment(t *testing.T) {
	s, other := startWebServer(t), startWebServer(t)
	u, err := url.Parse(s.URL())
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "http" || u.Host != s.addr || u.Path != "/" || u.RawQuery != "" || u.User != nil {
		t.Fatalf("page address %q", s.URL())
	}
	token := webToken(t, s)
	if len(token) != 64 || token == webToken(t, other) {
		t.Fatalf("token %q", token)
	}
	// Nothing that is served without the token says it.
	for _, path := range []string{"/", "/viewer.js", "/screen.js", "/input.js", "/viewer.css", "/ws", "/favicon.ico", "/web/"} {
		resp, body := webGet(t, s, "GET", path, "")
		if strings.Contains(body, token) {
			t.Fatalf("%s gives the token away", path)
		}
		for name, values := range resp.Header {
			if strings.Contains(strings.Join(values, " "), token) {
				t.Fatalf("%s gives the token away in %s", path, name)
			}
		}
	}
	// In a query, where it would reach logs and history, it opens nothing.
	c, _, err := (&websocket.Dialer{Subprotocols: []string{webProtocol}}).Dial("ws://"+s.addr+"/ws?token="+token, http.Header{"Origin": {s.origin}})
	if err == nil {
		c.Close()
		t.Fatal("a token in the query was taken")
	}
}

func TestWebPagesAreStrict(t *testing.T) {
	s := startWebServer(t)
	for path, kind := range map[string]string{"/": "text/html; charset=utf-8", "/viewer.js": "text/javascript; charset=utf-8", "/screen.js": "text/javascript; charset=utf-8", "/input.js": "text/javascript; charset=utf-8", "/viewer.css": "text/css; charset=utf-8"} {
		resp, body := webGet(t, s, "GET", path, "")
		if resp.StatusCode != 200 || body == "" || resp.Header.Get("Content-Type") != kind {
			t.Fatalf("%s: %s %q, %d bytes", path, resp.Status, resp.Header.Get("Content-Type"), len(body))
		}
		csp := resp.Header.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src ws://" + s.addr + ";", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
			if !strings.Contains(csp+";", want) {
				t.Errorf("%s: policy %q lacks %q", path, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe") || strings.Contains(csp, "*") {
			t.Errorf("%s: weak policy %q", path, csp)
		}
		for name, want := range map[string]string{"Cache-Control": "no-store", "X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cross-Origin-Resource-Policy": "same-origin", "Cross-Origin-Opener-Policy": "same-origin"} {
			if got := resp.Header.Get(name); got != want {
				t.Errorf("%s: %s is %q, want %q", path, name, got, want)
			}
		}
	}
	_, page := webGet(t, s, "GET", "/", "")
	for _, bad := range []string{"<style", "style=", "onclick", "onload", "https://", "http://", "//cdn"} {
		if strings.Contains(page, bad) {
			t.Errorf("the page has %q", bad)
		}
	}
	if strings.Count(page, "<script") != 1 || !strings.Contains(page, `<script type="module" src="viewer.js"></script>`) {
		t.Error("the page has a script of its own in it")
	}
	if resp, _ := webGet(t, s, "POST", "/", ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST: %s", resp.Status)
	}
	for _, path := range []string{"/input.test.mjs", "/web/viewer.js", "/../main.go", "/index.html"} {
		if resp, _ := webGet(t, s, "GET", path, ""); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %s", path, resp.Status)
		}
	}
}

// A name that points at 127.0.0.1 (DNS rebinding) reaches the server with its
// own Host.
func TestOtherHostRefused(t *testing.T) {
	s := startWebServer(t)
	port := s.addr[strings.LastIndex(s.addr, ":"):]
	for _, host := range []string{"evil.example", "evil.example" + port, "localhost" + port, "127.0.0.1", "127.0.0.1:1", "[::1]" + port} {
		if resp, body := webGet(t, s, "GET", "/", host); resp.StatusCode != http.StatusForbidden || strings.Contains(body, "<") {
			t.Errorf("Host %q: %s", host, resp.Status)
		}
		if c, status, err := webConnect(s, s.origin, host, webProtocol, webToken(t, s)); err == nil || status != http.StatusForbidden {
			if c != nil {
				c.Close()
			}
			t.Errorf("Host %q opened the WebSocket: %d", host, status)
		}
	}
}

func TestOtherOriginRefused(t *testing.T) {
	s := startWebServer(t)
	token := webToken(t, s)
	port := s.addr[strings.LastIndex(s.addr, ":"):]
	for _, origin := range []string{"", "null", "http://evil.example", "https://" + s.addr, "http://127.0.0.1", "http://127.0.0.1:1", "http://localhost" + port, s.origin + ".evil.example", s.origin + "/", "file://"} {
		if c, status, err := webConnect(s, origin, "", webProtocol, token); err == nil || status != http.StatusForbidden {
			if c != nil {
				c.Close()
			}
			t.Errorf("origin %q: status %d", origin, status)
		}
	}
	// None of those used the token up.
	c, _, err := webConnect(s, s.origin, "", webProtocol, token)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestWrongTokenRefused(t *testing.T) {
	s := startWebServer(t)
	token := webToken(t, s)
	flipped := "0" + token[1:]
	if flipped == token {
		flipped = "1" + token[1:]
	}
	for _, protocols := range [][]string{nil, {webProtocol}, {token}, {webProtocol, ""}, {webProtocol, flipped}, {webProtocol, token[:63]}, {webProtocol, token + "0"}, {webProtocol, strings.ToUpper(token) + "x"}, {token, webProtocol}, {webProtocol, flipped, token}} {
		if c, status, err := webConnect(s, s.origin, "", protocols...); err == nil || status != http.StatusForbidden {
			if c != nil {
				c.Close()
			}
			t.Errorf("protocols %d: status %d", len(protocols), status)
		}
	}
	c, _, err := webConnect(s, s.origin, "", webProtocol, token)
	if err != nil {
		t.Fatalf("the right token: %v", err)
	}
	defer c.Close()
	if c.Subprotocol() != webProtocol {
		t.Fatalf("the answer names %q", c.Subprotocol())
	}
}

func TestSecondConnectionRefused(t *testing.T) {
	s := startWebServer(t)
	token := webToken(t, s)
	first, _, err := webConnect(s, s.origin, "", webProtocol, token)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(when string) {
		t.Helper()
		if c, status, err := webConnect(s, s.origin, "", webProtocol, token); err == nil || status != http.StatusForbidden {
			if c != nil {
				c.Close()
			}
			t.Fatalf("%s: a used token opened a second connection (%d)", when, status)
		}
	}
	refused("while the first is open")
	got, err := s.wait(context.Background())
	if err != nil || got == nil {
		t.Fatalf("the first connection was not handed over: %v", err)
	}
	first.Close()
	got.Close()
	refused("after the first closed")
}

func TestUnusedTokenExpires(t *testing.T) {
	s, err := newWebServer(50 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.wait(context.Background()); !errors.Is(err, errWebNotOpened) {
		t.Fatalf("wait: %v", err)
	}
	if c, status, err := webConnect(s, s.origin, "", webProtocol, webToken(t, s)); err == nil || status != http.StatusForbidden {
		if c != nil {
			c.Close()
		}
		t.Fatalf("an expired token was taken: %d", status)
	}
}

// The time counts from the start, not from somebody's waiting for it.
func TestTokenExpiresByItself(t *testing.T) {
	s, err := newWebServer(time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	time.Sleep(20 * time.Millisecond)
	if s.take([]string{webProtocol, webToken(t, s)}) {
		t.Fatal("an expired token was taken")
	}
}

func TestWebWaitStopsWhenCanceled(t *testing.T) {
	s := startWebServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait: %v", err)
	}
}
