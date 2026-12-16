package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	fixtureAdminPassword = "fixture-admin-password-from-env-4821"
	fixtureOIDCSecret    = "fixture-oidc-client-secret-from-env-9137"
)

// startPlain runs this test binary as mnet-control with exactly args and env
// (no admin password flag added) and returns its base URL and log.
func startPlain(t *testing.T, env []string, args ...string) (string, *lockedBuffer) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command(os.Args[0], append([]string{"-listen", addr, "-data", filepath.Join(t.TempDir(), "state.json")}, args...)...)
	cmd.Env = append([]string{"MNET_CONTROL_TEST_RUN_MAIN=1"}, env...)
	logs := &lockedBuffer{}
	cmd.Stderr = logs
	cmd.Stdout = logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	base := "http://" + addr
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("control did not start: %v\n%s", err, logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Wait for the last start-up line so the log is complete.
	for !strings.Contains(logs.String(), "listening on") {
		if time.Now().After(deadline) {
			t.Fatalf("no listening line: %s", logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return base, logs
}

func adminLogin(t *testing.T, base, password string) int {
	t.Helper()
	resp, err := http.Post(base+"/admin/api/login", "application/json", strings.NewReader(`{"password":"`+password+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// Usage output prints every flag's default. A secret read from the
// environment must not be a default, or -h and every mistyped flag print it.
func TestUsageDoesNotPrintSecretsFromTheEnvironment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, args := range [][]string{{"-h"}, {"-no-such-flag"}} {
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1", "MNET_ADMIN_PASSWORD=" + fixtureAdminPassword, "MNET_OIDC_CLIENT_SECRET=" + fixtureOIDCSecret, "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}
		out, _ := cmd.CombinedOutput()
		usage := string(out)
		for _, flag := range []string{"-admin-password", "-oidc-client-secret", "-multies-secret"} {
			if !strings.Contains(usage, flag) {
				t.Fatalf("%v: usage does not describe %s:\n%s", args, flag, usage)
			}
		}
		for _, secret := range []string{fixtureAdminPassword, fixtureOIDCSecret, fixtureMultiesSecret} {
			if strings.Contains(usage, secret) {
				t.Fatalf("%v: usage prints a secret from the environment:\n%s", args, usage)
			}
		}
	}
}

// The environment still supplies both secrets exactly as before; only the
// usage text changed. Neither is ever printed at start-up.
func TestSecretsFromTheEnvironmentStillApplyAndAreNotPrinted(t *testing.T) {
	env := []string{"MNET_ADMIN_PASSWORD=" + fixtureAdminPassword, "MNET_OIDC_CLIENT_ID=fixture-client", "MNET_OIDC_CLIENT_SECRET=" + fixtureOIDCSecret}
	base, logs := startPlain(t, env)
	if code := adminLogin(t, base, fixtureAdminPassword); code != http.StatusOK {
		t.Fatalf("password from MNET_ADMIN_PASSWORD refused: %d\n%s", code, logs.String())
	}
	out := logs.String()
	if strings.Contains(out, fixtureAdminPassword) || strings.Contains(out, fixtureOIDCSecret) || strings.Contains(out, "admin password (set") {
		t.Fatalf("start-up printed a secret or generated a password:\n%s", out)
	}
	// A client secret from the environment still counts as set without an
	// issuer, and the operator is told by name.
	if !strings.Contains(out, "-oidc-client-secret") || !strings.Contains(out, "-oidc-client-id") {
		t.Fatalf("ignored SSO settings from the environment not reported:\n%s", out)
	}

	// A flag still wins over the environment.
	base, _ = startPlain(t, []string{"MNET_ADMIN_PASSWORD=" + fixtureAdminPassword}, "-admin-password", "fixture-flag-password")
	if code := adminLogin(t, base, "fixture-flag-password"); code != http.StatusOK {
		t.Fatalf("-admin-password did not win over the environment: %d", code)
	}
	if code := adminLogin(t, base, fixtureAdminPassword); code != http.StatusUnauthorized {
		t.Fatalf("environment password accepted although the flag was set: %d", code)
	}

	// Neither set: a password is generated and printed once, as before.
	_, logs = startPlain(t, nil)
	if !strings.Contains(logs.String(), "admin password (set MNET_ADMIN_PASSWORD") {
		t.Fatalf("no generated password announced:\n%s", logs.String())
	}
}
