package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A refused hello records the name the remote socket claimed before any
// identity check. Displaying it raw lets that peer rewrite the operator's
// terminal or forge extra audit lines in `mnet session log`.
func TestSessionLogDisplayCannotBeForgedByRecordedPeerText(t *testing.T) {
	dir := t.TempDir()
	hostile := "evil\x1b[2J\x1b]0;owned\x07\r\n2026-01-02 03:04:05  accept  trusted-laptop       100.64.0.9\u009b31m‮"
	var lines []byte
	for _, ev := range []map[string]any{
		{"at": time.Unix(1700000000, 0).UTC(), "event": "refuse", "viewer": hostile, "source_ip": "100.64.0.7", "reason": "identity\x1b[0m check\nfailed"},
		{"at": time.Unix(1700000100, 0).UTC(), "event": "accept", "viewer": "laptop", "source_ip": "100.64.0.8"},
		{"at": time.Unix(1700000200, 0).UTC(), "event": "end", "viewer": strings.Repeat("n", 20000), "source_ip": "100.64.0.8", "duration": "5s"},
	} {
		b, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, append(b, '\n')...)
	}
	if err := os.WriteFile(filepath.Join(dir, "sessions.jsonl"), lines, 0o600); err != nil {
		t.Fatal(err)
	}
	previousDir, previousOut := stateDir, os.Stdout
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stateDir, os.Stdout = dir, write
	output := make(chan []byte, 1)
	go func() { b, _ := io.ReadAll(read); output <- b }()
	sessionLog()
	write.Close()
	stateDir, os.Stdout = previousDir, previousOut
	got := string(<-output)
	read.Close()

	rows := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(rows) != 3 {
		t.Fatalf("3 audit records displayed as %d lines: %q", len(rows), got)
	}
	for _, r := range got {
		if r == '\n' {
			continue
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x202e {
			t.Fatalf("terminal control character %U reached the audit display: %q", r, got)
		}
	}
	if !strings.Contains(rows[0], "refuse") || !strings.Contains(rows[0], "evil") || !strings.Contains(rows[0], "100.64.0.7") {
		t.Fatalf("refusal record lost its evidence: %q", rows[0])
	}
	if !strings.Contains(rows[1], "accept") || !strings.Contains(rows[1], "laptop") {
		t.Fatalf("ordinary record changed: %q", rows[1])
	}
	if len(rows[2]) > 400 {
		t.Fatalf("one audit record displayed %d bytes of peer-supplied text", len(rows[2]))
	}
}
