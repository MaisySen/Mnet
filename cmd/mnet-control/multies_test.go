package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureMultiesSecret = "fixture-multies-secret-0123456789"

// startWithEnv runs this test binary as mnet-control with extra environment
// and returns its base URL and its log once it answers.
func startWithEnv(t *testing.T, env []string, args ...string) (string, *lockedBuffer) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command(os.Args[0], append([]string{"-listen", addr, "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture"}, args...)...)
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
			return base, logs
		}
		if time.Now().After(deadline) {
			t.Fatalf("control did not start: %v\n%s", err, logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Multies is switched on by an address and a secret together. The secret
// is a credential: start-up, usage and logs never show it.
func TestMultiesSettingsAtStartupNeverShowTheSecret(t *testing.T) {
	base, logs := startWithEnv(t, []string{"MNET_MULTIES_URL=http://127.0.0.1:9", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret})
	resp, err := http.Get(base + "/api/multies/config")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), `"enabled":true`) || strings.Contains(string(body), fixtureMultiesSecret) {
		t.Fatalf("config %s", body)
	}
	out := logs.String()
	if !strings.Contains(out, "multies: ON") || strings.Contains(out, fixtureMultiesSecret) {
		t.Fatalf("start-up log: %s", out)
	}

	// Half a configuration leaves the feature off and says so.
	base, logs = startWithEnv(t, []string{"MNET_MULTIES_URL=https://multies.example"})
	resp, err = http.Get(base + "/api/multies/config")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.TrimSpace(string(body)) != `{"enabled":false}` || !strings.Contains(logs.String(), "multies: OFF") {
		t.Fatalf("half configuration: %s / %s", body, logs.String())
	}
}

func TestUsageDoesNotPrintTheMultiesSecret(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, args := range [][]string{{"-h"}, {"-no-such-flag"}} {
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}
		out, _ := cmd.CombinedOutput()
		if !strings.Contains(string(out), "-multies-secret") || strings.Contains(string(out), fixtureMultiesSecret) {
			t.Fatalf("%v usage: %s", args, out)
		}
	}
}

func TestABadMultiesAddressStopsStartup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-listen", "127.0.0.1:0", "-data", filepath.Join(t.TempDir(), "state.json"), "-admin-password", "fixture")
	cmd.Env = []string{"MNET_CONTROL_TEST_RUN_MAIN=1", "MNET_MULTIES_URL=http://multies.example", "MNET_MULTIES_SECRET=" + fixtureMultiesSecret}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "https") || strings.Contains(string(out), fixtureMultiesSecret) {
		t.Fatalf("plain http Multies accepted or secret shown: %v %s", err, out)
	}
}
