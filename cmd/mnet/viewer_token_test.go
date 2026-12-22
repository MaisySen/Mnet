package main

import (
	"context"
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

// runCLI runs the real command on a state directory and gives what it
// printed.
func runCLI(t *testing.T, dir, args string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIViewerTokenProcess$")
	command.Env = append(os.Environ(), "MNET_VIEWER_TEST_PROCESS=1", "MNET_VIEWER_TEST_STATE="+dir, "MNET_VIEWER_TEST_ARGS="+args)
	output, err := command.CombinedOutput()
	return string(output), err
}

// cliFailsClosed checks that no command makes up for a full capability it
// cannot use with the read-only one, which is there and valid.
func cliFailsClosed(t *testing.T, dir string) {
	t.Helper()
	if _, err := localapi.ReadViewerToken(dir); err != nil {
		t.Fatal("the viewer capability cannot be read: the check proves nothing", err)
	}
	for _, args := range []string{"status --json", "status", "down"} {
		output, err := runCLI(t, dir, args)
		if err == nil || !strings.HasPrefix(output, "mnet: cannot read the local daemon capability; ") || strings.Contains(output, "administrator") {
			t.Fatalf("mnet %s: %v %q", args, err, output)
		}
	}
}

func TestCLIFailsClosedWithoutTheFullToken(t *testing.T) {
	dir := t.TempDir()
	if _, err := localapi.EnsureToken(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "local-api-token")); err != nil {
		t.Fatal(err)
	}
	cliFailsClosed(t, dir)
}

// Status read with the read-only capability leaves the approval link out;
// the person is told where to see it instead of being left to wonder.
func TestStatusSaysWhereToSeeAHiddenApprovalLink(t *testing.T) {
	var out strings.Builder
	writeHumanStatus(&out, &daemon.Status{Status: "waiting-approval", ApprovalHidden: true})
	if !strings.Contains(out.String(), "\nRun mnet status as an administrator to see the approval link.\n") {
		t.Fatalf("hidden approval link not explained: %q", out.String())
	}
	out.Reset()
	writeHumanStatus(&out, &daemon.Status{Status: "waiting-approval", ApprovalURL: "https://control.example/approve"})
	if strings.Contains(out.String(), "administrator") || !strings.Contains(out.String(), "https://control.example/approve") {
		t.Fatalf("status with the link: %q", out.String())
	}
}

// A full capability that is there but damaged is a broken setup, not a lack
// of rights: it is said so, and the read-only capability is not tried.
func TestCLIReportsADamagedFullTokenAsDamaged(t *testing.T) {
	dir := t.TempDir()
	if _, err := localapi.EnsureToken(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "local-api-token"), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{"down", "status"} {
		text, err := runCLI(t, dir, args)
		if err == nil || !strings.Contains(text, "local-api-token") || !strings.Contains(text, "damaged") || strings.Contains(text, "administrator") {
			t.Fatalf("mnet %s with a damaged full capability: %v %q", args, err, text)
		}
	}
}
