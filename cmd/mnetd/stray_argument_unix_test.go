//go:build !windows

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStrayArgumentProcess(t *testing.T) {
	if os.Getenv("MNETD_STRAY_TEST_PROCESS") != "1" {
		return
	}
	os.Args = append([]string{"mnetd"}, strings.Fields(os.Getenv("MNETD_STRAY_TEST_ARGS"))...)
	main()
	os.Exit(0)
}

// Flag parsing stops at the first non-flag word. `mnetd up -state DIR` (the
// CLI's verb typed at the daemon) therefore ignored -state and started a
// daemon on the default state directory without joining. A stray word must
// refuse before any state directory, lock or local API exists.
func TestStrayArgumentRefusesBeforeStartingDaemon(t *testing.T) {
	home := t.TempDir()
	requested := filepath.Join(t.TempDir(), "requested-state")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStrayArgumentProcess$")
	command.Env = append(os.Environ(), "MNETD_STRAY_TEST_PROCESS=1", "MNETD_STRAY_TEST_ARGS=up -state "+requested,
		"HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "config"))
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	if ctx.Err() != nil {
		t.Fatalf("daemon started despite a stray argument: %s", output.String())
	}
	if err == nil || !strings.Contains(output.String(), `unexpected argument "up"`) {
		t.Fatalf("stray argument was not refused: err=%v output=%s", err, output.String())
	}
	for _, dir := range []string{requested, filepath.Join(home, "config", "mnet")} {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatalf("refused invocation created state directory %s", dir)
		}
	}
}
