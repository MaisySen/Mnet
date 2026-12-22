//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
)

// scriptedZenity stands in for Zenity. It writes down each question it is
// started with, and does the script's line for that showing, the last one for
// all that follow.
func scriptedZenity(t *testing.T, showings ...string) (zenityUI, func() []string) {
	t.Helper()
	dir := t.TempDir()
	path, asked := filepath.Join(dir, "zenity"), filepath.Join(dir, "asked")
	script := "#!/bin/sh\nn=$(cat " + dir + "/n 2>/dev/null || echo 0); n=$((n+1)); echo $n > " + dir + "/n\n" +
		"printf '%s\\036' \"$*\" >> " + asked + "\ncase $n in\n"
	for i, does := range showings {
		at := string(rune('1' + i))
		if i == len(showings)-1 {
			at = "*"
		}
		script += at + ") " + does + ";;\n"
	}
	if err := os.WriteFile(path, []byte(script+"esac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return zenityUI{path}, func() []string {
		b, err := os.ReadFile(asked)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSuffix(string(b), "\036"), "\036")
	}
}

// A question can take the place of another one under a hand that is about to
// click: a viewer withdraws a small request and asks for everything.
func TestAttendedAllowThatComesTooSoonDoesNotCount(t *testing.T) {
	const tooSoon = "came too soon"
	for _, p := range []attendedPrompt{
		{Kind: "view", Peer: "peer"},
		{Kind: "control", Peer: "peer"}, // also to resume after a pause
		{Kind: "control", Peer: "peer", Scope: session.ControlScopePointer},
	} {
		t.Run(p.Kind+" "+p.Scope, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ui, asked := scriptedZenity(t, "exit 0", "sleep 0.3; exit 0", "sleep 1.2; exit 0")
			began := time.Now()
			if answer, err := ui.Ask(ctx, p); err != nil || answer != "allow" {
				t.Fatalf("%q, %v", answer, err)
			}
			if took := time.Since(began); took < 1500*time.Millisecond {
				t.Errorf("allowed after %v", took)
			}
			questions := asked()
			if len(questions) != 3 {
				t.Fatalf("asked %d times: %q", len(questions), questions)
			}
			for i, q := range questions {
				if strings.Contains(q, tooSoon) != (i > 0) || !strings.Contains(q, "--default-cancel") || !strings.Contains(q, "peer") {
					t.Errorf("question %d: %s", i+1, q)
				}
			}

			// A no counts at once, also the second time.
			ui, asked = scriptedZenity(t, "exit 0", "exit 1")
			began = time.Now()
			if answer, err := ui.Ask(ctx, p); err == nil {
				t.Errorf("declined, and it says %q", answer)
			}
			if took := time.Since(began); took >= time.Second || len(asked()) != 2 {
				t.Errorf("a no took %v and %d questions", took, len(asked()))
			}

			// The time to answer is that of the question, not of each showing.
			ui, asked = scriptedZenity(t, "sleep 0.2; exit 0")
			short, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer stop()
			began = time.Now()
			if answer, err := ui.Ask(short, p); err == nil {
				t.Errorf("allowed without a moment to read: %q", answer)
			}
			if took := time.Since(began); took > 2*time.Second || len(asked()) < 3 {
				t.Errorf("it went on for %v and %d questions", took, len(asked()))
			}
		})
	}
	// The window of a session is no question: its buttons work at once.
	ui, asked := scriptedZenity(t, "printf 'Revoke control'; exit 1")
	if answer, err := ui.Ask(context.Background(), attendedPrompt{Kind: "active", Peer: "peer"}); err != nil || answer != "revoke" || len(asked()) != 1 {
		t.Errorf("%q, %v after %d windows", answer, err, len(asked()))
	}
}
