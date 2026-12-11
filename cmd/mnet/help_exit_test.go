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
