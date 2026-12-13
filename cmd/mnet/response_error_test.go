package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func fixtureResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

// The daemon refuses a request with one fixed explanatory line, for example
// when --reset-routing is combined with a routing role. Printing only the
// status code left the user with "HTTP 400" and no way to tell what to change.
func TestDaemonRefusalIncludesItsReason(t *testing.T) {
	if err := responseError(fixtureResponse(http.StatusOK, `{"status":"starting"}`)); err != nil {
		t.Fatalf("successful response reported %v", err)
	}
	err := responseError(fixtureResponse(http.StatusBadRequest, "reset_routing cannot be combined with routing roles\n"))
	if err == nil || err.Error() != "daemon request failed: HTTP 400: reset_routing cannot be combined with routing roles" {
		t.Fatalf("refusal reason lost: %v", err)
	}
	if err := responseError(fixtureResponse(http.StatusMethodNotAllowed, "")); err == nil || err.Error() != "daemon request failed: HTTP 405" {
		t.Fatalf("empty refusal body: %v", err)
	}
}

// The reason is one bounded printable line: a different local listener on the
// Windows loopback port, or a long body, cannot flood or restyle the terminal.
func TestDaemonRefusalReasonIsBoundedPlainText(t *testing.T) {
	err := responseError(fixtureResponse(http.StatusBadGateway, "first \x1b[31mline\r\nsecond line\n"))
	if err == nil || err.Error() != "daemon request failed: HTTP 502: first [31mline" {
		t.Fatalf("unsafe reason: %q", err)
	}
	err = responseError(fixtureResponse(http.StatusBadRequest, strings.Repeat("x", 4096)))
	if err == nil || len(err.Error()) > 300 || !strings.HasPrefix(err.Error(), "daemon request failed: HTTP 400: xxx") {
		t.Fatalf("unbounded reason: %d bytes", len(err.Error()))
	}
}
