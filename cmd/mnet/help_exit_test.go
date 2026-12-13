package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestCLIHelpProcess(t *testing.T) {
	if os.Getenv("MNET_HELP_TEST_PROCESS") != "1" {
		return
	}
	os.Args = append([]string{"mnet", "--state", os.Getenv("MNET_HELP_TEST_STATE")}, strings.Fields(os.Getenv("MNET_HELP_TEST_ARGS"))...)
	main()
	os.Exit(0)
}

// An explicit help request is not a usage error: it exits successfully, as
// running mnet with no arguments already does. A mistyped command still exits
// 2 and now says which word was not understood.
func TestCLIHelpExitStatus(t *testing.T) {
	run := func(args string) (string, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIHelpProcess$")
		command.Env = append(os.Environ(), "MNET_HELP_TEST_PROCESS=1", "MNET_HELP_TEST_STATE="+t.TempDir(), "MNET_HELP_TEST_ARGS="+args)
		output, err := command.CombinedOutput()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return string(output), command.ProcessState.ExitCode()
	}
	for _, args := range []string{"", "help", "--help", "-h"} {
		output, code := run(args)
		if code != 0 || !strings.Contains(output, "mnet up --server") {
			t.Errorf("mnet %q: exit %d, usage shown=%v", args, code, strings.Contains(output, "mnet up --server"))
		}
	}
	output, code := run("staus")
	if code != 2 || !strings.Contains(output, `unknown command "staus"`) || !strings.Contains(output, "mnet up --server") {
		t.Errorf("mistyped command: exit %d output %q", code, output)
	}
}

// Joining with an invite is the form most people need, so it is the first
// thing the usage text shows; the flags follow on the next line. The link
// holds '#' and '&', which a shell acts on unless the link is quoted.
func TestUsageLeadsWithTheInviteForm(t *testing.T) {
	for _, args := range []string{"", "help"} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIHelpProcess$")
		command.Env = append(os.Environ(), "MNET_HELP_TEST_PROCESS=1", "MNET_HELP_TEST_STATE="+t.TempDir(), "MNET_HELP_TEST_ARGS="+args)
		output, err := command.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("mnet %q: %v", args, err)
		}
		lines := strings.Split(string(output), "\n")
		if len(lines) < 4 || lines[0] != "mnet - the Mnet command line" || lines[1] != "" {
			t.Fatalf("mnet %q: unexpected start of usage: %q", args, lines)
		}
		if !strings.HasPrefix(lines[2], `  mnet up "INVITE-LINK" [--name NAME]`) || !strings.Contains(lines[2], "quotes") {
			t.Errorf("mnet %q: first usage line is not the quoted invite form: %q", args, lines[2])
		}
		if !strings.HasPrefix(lines[3], "  mnet up --server https://control.example.com --network mynet [--auth-key KEY] [--name NAME]") {
			t.Errorf("mnet %q: second usage line is not the flag form: %q", args, lines[3])
		}
	}
}
