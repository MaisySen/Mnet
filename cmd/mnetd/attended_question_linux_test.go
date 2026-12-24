//go:build linux

package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb/xproto"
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
	return zenityUI{path: path}, func() []string {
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
	if answer, err := ui.Ask(context.Background(), attendedPrompt{Kind: "active", Peer: "peer", Stop: "Ctrl+Fixture"}); err != nil || answer != "revoke" || len(asked()) != 1 {
		t.Errorf("%q, %v after %d windows", answer, err, len(asked()))
	}
}

// everyQuestion are the ones that Zenity asks for this program, each as a
// function that says whether the answer was yes.
func everyQuestion(t *testing.T) map[string]func(context.Context) bool {
	t.Helper()
	ui, err := newAttendedUI()
	if err != nil {
		t.Fatal(err)
	}
	review, err := newDeskReviewUI()
	if err != nil {
		t.Fatal(err)
	}
	ask := func(p attendedPrompt) func(context.Context) bool {
		return func(ctx context.Context) bool {
			answer, err := ui.Ask(ctx, p)
			if (answer == "") != (err != nil) {
				t.Errorf("%q with error %v", answer, err)
			}
			return answer != ""
		}
	}
	return map[string]func(context.Context) bool{
		"view":    ask(attendedPrompt{Kind: "view", Peer: "peer"}),
		"control": ask(attendedPrompt{Kind: "control", Peer: "peer"}),
		"pointer": ask(attendedPrompt{Kind: "control", Peer: "peer", Scope: session.ControlScopePointer}),
		"active":  ask(attendedPrompt{Kind: "active", Peer: "peer", Stop: "Ctrl+Fixture"}),
		"refused": ask(attendedPrompt{Kind: "refused", Peer: "peer", Reason: "a fixture"}),
		"desk":    func(ctx context.Context) bool { return review.Review(ctx, "Mnet Shared Desk", "text") == nil },
	}
}

// The person who looks at the shared screen is the one who decides. GTK would
// rather open its windows on a Wayland desktop, which it finds without being
// told, so each question says where it has to be.
func TestQuestionsAreForTheSharedScreen(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "zenity"), []byte("#!/bin/sh\nenv > "+dir+"/env\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("DISPLAY", ":77.0")
	t.Setenv("WAYLAND_DISPLAY", "")
	for name, ask := range everyQuestion(t) {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DISPLAY", ":88") // it was :77.0 when hosting began
			t.Setenv("GDK_BACKEND", "wayland")
			t.Setenv("WAYLAND_DISPLAY", "wayland-0")
			t.Setenv("WAYLAND_SOCKET", "5")
			t.Setenv("MNET_FIXTURE", "kept")
			if ask(t.Context()) {
				t.Error("a no was taken for a yes")
			}
			b, err := os.ReadFile(filepath.Join(dir, "env"))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, line := range strings.Split(string(b), "\n") {
				if name, _, _ := strings.Cut(line, "="); slices.Contains([]string{"GDK_BACKEND", "DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "MNET_FIXTURE"}, name) {
					got = append(got, line)
				}
			}
			slices.Sort(got)
			if want := []string{"DISPLAY=:77.0", "GDK_BACKEND=x11", "MNET_FIXTURE=kept"}; !slices.Equal(got, want) {
				t.Errorf("asked with %q, want %q", got, want)
			}
		})
	}
}

// The same with the real Zenity, beside a Wayland socket. The socket is the
// test's own, with nobody behind it: what counts is that Zenity leaves it be.
func TestX11QuestionsOpenOnTheSharedScreen(t *testing.T) {
	if _, err := exec.LookPath("zenity"); err != nil {
		t.Skip("needs zenity on the PATH")
	}
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("NO_AT_BRIDGE", "1")
	socket, err := net.Listen("unix", filepath.Join(runtime, "wayland-0"))
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	var elsewhere atomic.Bool
	go func() {
		for {
			conn, err := socket.Accept()
			if err != nil {
				return
			}
			elsewhere.Store(true)
			conn.Close()
		}
	}()
	c := startXvfb(t, 1024, 768)
	for _, name := range []string{"WAYLAND_DISPLAY", "GDK_BACKEND"} {
		t.Setenv(name, "") // so that it comes back
		os.Unsetenv(name)  // empty is not the same to GTK
	}
	root := xproto.Setup(c).DefaultScreen(c).Root
	windows := func() (n int) {
		tree, err := xproto.QueryTree(c, root).Reply()
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range tree.Children {
			if name, err := xproto.GetProperty(c, false, w, xproto.AtomWmName, xproto.AtomAny, 0, 64).Reply(); err == nil && strings.HasPrefix(string(name.Value), "Mnet") {
				n++
			}
		}
		return n
	}
	for name, ask := range everyQuestion(t) {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			answer := make(chan bool, 1)
			go func() { answer <- ask(ctx) }()
			eventuallyIn(t, 20*time.Second, "the question on the shared screen", func() bool { return windows() == 1 })
			cancel()
			if <-answer {
				t.Error("a question that was taken back is a yes")
			}
			eventually(t, "the end of the question", func() bool { return windows() == 0 })
		})
	}
	// Without its screen there is nobody to answer, and so no yes. There is no
	// other place to ask either.
	t.Setenv("DISPLAY", ":63999")
	for name, ask := range everyQuestion(t) {
		if ask(t.Context()) {
			t.Errorf("%s: allowed without a screen", name)
		}
	}
	if elsewhere.Load() {
		t.Error("a question went to the Wayland desktop")
	}
}
