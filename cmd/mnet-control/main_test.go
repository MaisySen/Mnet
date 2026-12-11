package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Without -base-url the server advertises a local origin derived from
// -listen. That origin is the relay URL sent to devices and the only Origin
// the admin and account routes accept, so it must be a real URL for every
// listen form net.Listen takes, not only the bare ":port" default.
func TestDefaultPublicBaseFollowsListenAddress(t *testing.T) {
	for listen, want := range map[string]string{
		":8080":                 "http://localhost:8080",
		"0.0.0.0:8080":          "http://localhost:8080",
		"[::]:8080":             "http://localhost:8080",
		"127.0.0.1:9000":        "http://127.0.0.1:9000",
		"192.0.2.10:8080":       "http://192.0.2.10:8080",
		"[::1]:8080":            "http://[::1]:8080",
		"control.internal:8443": "http://control.internal:8443",
	} {
		if got, err := defaultPublicBase(listen); err != nil || got != want {
			t.Errorf("-listen %q: public base %q (%v), want %q", listen, got, err, want)
		}
	}
	for _, listen := range []string{"", "8080", "localhost", "[::1]"} {
		if got, err := defaultPublicBase(listen); err == nil {
			t.Errorf("-listen %q without a port produced %q", listen, got)
		}
	}
}

// The test binary doubles as the server so start-up behaviour can be
// observed without a separate build.
func TestMain(m *testing.M) {
	if os.Getenv("MNET_CONTROL_TEST_RUN_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

// SSO is switched on by the issuer alone. Client or admission settings
// supplied without it leave the server on manual approval; the operator who
// set them must be told, not left to discover it from a device's join.
func TestOIDCSettingsWithoutIssuerAreReportedAtStartup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-listen", "127.0.0.1:0", "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture", "-oidc-client-id", "client", "-oidc-allowed-email-domains", "example.com")
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1"}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	var log strings.Builder
	lines := bufio.NewScanner(stderr)
	for lines.Scan() {
		log.WriteString(lines.Text() + "\n")
		if strings.Contains(lines.Text(), "listening on") {
			break
		}
	}
	out := log.String()
	if !strings.Contains(out, "listening on") {
		t.Fatalf("server did not start: %s", out)
	}
	if !strings.Contains(out, "-oidc-client-id") || !strings.Contains(out, "-oidc-allowed-email-domains") || !strings.Contains(out, "-oidc-issuer") || strings.Contains(out, "-oidc-client-secret") {
		t.Fatalf("ignored SSO settings not reported at start-up: %s", out)
	}
}
