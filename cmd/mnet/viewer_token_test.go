package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/localapi"
)

func TestCLIViewerTokenProcess(t *testing.T) {
	if os.Getenv("MNET_VIEWER_TEST_PROCESS") != "1" {
		return
	}
	os.Args = append([]string{"mnet", "--state", os.Getenv("MNET_VIEWER_TEST_STATE")}, strings.Fields(os.Getenv("MNET_VIEWER_TEST_ARGS"))...)
	main()
	os.Exit(0)
}

// On Windows the daemon is a LocalSystem service and a person's own mnet
// cannot open the full capability. It reads status and the session peers
// with the viewer capability, and a command that would change the device
// says plainly that it needs an administrator, without asking the daemon.
func TestCLIFallsBackToViewerToken(t *testing.T) {
	dir := t.TempDir()
	tokens, err := localapi.EnsureTokens(dir)
	if err != nil {
		t.Fatal(err)
	}
	// As the person: the full capability is not readable.
	if err := os.Remove(filepath.Join(dir, "local-api-token")); err != nil {
		t.Fatal(err)
	}
	hc := client(dir)
	transport, ok := hc.Transport.(localapi.Transport)
	if !ok || transport.StateDir != dir {
		t.Fatalf("CLI client transport %T does not carry the local capability for %s", hc.Transport, dir)
	}
	var sent []string
	transport.Base = roundTrip(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.Header.Get(localapi.TokenHeader))
		body := "[]"
		if r.URL.Path == "/localapi/status" {
			b, _ := json.Marshal(daemon.Status{Status: "up", IPv4: "100.64.0.7"})
			body = string(b)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	hc.Transport = transport
	if st := status(hc); st.Status != "up" || st.IPv4 != "100.64.0.7" {
		t.Fatalf("status with the viewer capability: %+v", st)
	}
	if _, err := readCLISessionPeers(hc); err != nil {
		t.Fatal("session peers with the viewer capability:", err)
	}
	if len(sent) != 2 || sent[0] != tokens.Viewer || sent[1] != tokens.Viewer {
		t.Fatal("reads did not send the viewer capability")
	}
	for _, path := range []string{"/localapi/down", "/localapi/leave", "/localapi/up"} {
		_, err := hc.Post(apiBase()+path, "application/json", strings.NewReader("{}"))
		if err == nil || daemonRequestError(err).Error() != "this needs an administrator: run the command elevated" {
			t.Fatalf("POST %s with only the viewer capability: %v", path, err)
		}
	}
	if len(sent) != 2 {
		t.Fatal("a command the viewer capability cannot run was sent to the daemon")
	}

	// The real commands, which make no request at all here.
	for _, args := range []string{"down", "leave"} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIViewerTokenProcess$")
		command.Env = append(os.Environ(), "MNET_VIEWER_TEST_PROCESS=1", "MNET_VIEWER_TEST_STATE="+dir, "MNET_VIEWER_TEST_ARGS="+args)
		output, err := command.CombinedOutput()
		cancel()
		if err == nil || strings.TrimSpace(string(output)) != "mnet: this needs an administrator: run the command elevated" {
			t.Fatalf("mnet %s with only the viewer capability: %v %q", args, err, output)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
