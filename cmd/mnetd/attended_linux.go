//go:build linux

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"fintex.au/mnet/internal/session"
)

type zenityUI struct{ path, display string }

// zenityOn starts Zenity's window on the X screen named display, which is the
// one that is shared: who looks there decides. GTK takes a Wayland desktop
// first, and finds one without WAYLAND_DISPLAY too, so it is told to use X11
// alone. Where it cannot, it ends with an error, and that is no yes.
func zenityOn(ctx context.Context, path, display string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "WAYLAND_DISPLAY" || name == "WAYLAND_SOCKET"
	})
	cmd.Env = append(cmd.Env, "DISPLAY="+display, "GDK_BACKEND=x11")
	cmd.WaitDelay = time.Second
	cmd.Stderr = io.Discard
	return cmd
}

func newAttendedUI() (attendedUI, error) {
	if onWayland() || os.Getenv("DISPLAY") == "" {
		return nil, errors.New("attended host currently requires a local X11 desktop")
	}
	path, err := exec.LookPath("zenity")
	if err != nil {
		return nil, errors.New("attended host requires Zenity; no automatic fallback")
	}
	return zenityUI{path, os.Getenv("DISPLAY")}, nil
}
func attendedDialogArgs(p attendedPrompt) ([]string, error) {
	var text string
	args := []string{"--question", "--no-markup", "--default-cancel", "--width=480"}
	switch p.Kind {
	case "view":
		text = p.Peer + " wants to view this desktop.\n\nAllow viewing only? Control needs another local approval.\nFiles and recording are unavailable.\n\nEngineering mesh session, not Multies sign-in."
		args = append(args, "--title=Mnet: allow viewing?", "--ok-label=Allow viewing", "--cancel-label=Decline")
	case "control":
		if p.Scope == session.ControlScopePointer {
			text = p.Peer + " requests pointer-only control.\n\nAllow pointer movement, atomic clicks and single wheel steps?\nKeyboard input and button holds/dragging are refused by this host.\nViewing alone grants no input. Pause/revoke/end remain available."
			args = append(args, "--title=Mnet: allow pointer only?", "--ok-label=Allow pointer", "--cancel-label=View only")
			break
		}
		if p.Scope != "" {
			return nil, errors.New("unsupported local control scope")
		}
		text = p.Peer + " requests keyboard and pointer control.\n\nAllow it to use the pointer and the whole keyboard here, live, with shortcuts?\nAllow only if you trust this peer.\nViewing alone does not grant control.\nUse the session window to pause, revoke or end."
		args = append(args, "--title=Mnet: allow control?", "--ok-label=Allow control", "--cancel-label=View only")
	case "refused":
		args = []string{"--warning", "--no-markup", "--width=480", "--title=Mnet: viewing refused", "--ok-label=Close"}
		text = p.Peer + " wanted to view this desktop and was refused, since nobody here could stop the session with the keyboard.\n\nWhy: " + p.Reason + "."
	case "active":
		if p.Stop == "" {
			return nil, errors.New("no local stop shortcut to name")
		}
		args = []string{"--info", "--no-markup", "--width=480"}
		text = p.Peer + " can view this desktop.\n\nControl needs a separate local approval.\nPause stops control before asking to resume.\nRevoke returns to view only.\nClosing this window ends sharing.\nLocal stop shortcut: " + p.Stop + ".\nRequires this app and the X server to be responsive.\n\nFiles and recording are unavailable."
		args = append(args, "--title=Mnet: desktop sharing", "--ok-label=End session", "--extra-button=Pause control", "--extra-button=Revoke control")
	default:
		return nil, errors.New("unknown local prompt")
	}
	if p.TooSoon {
		args = append(args, "--text="+text+"\n\nThat Allow came too soon and did not count. Read the question, then answer.")
	} else {
		args = append(args, "--text="+text)
	}
	return args, nil
}

type dialogResult struct{ text string }

func (r *dialogResult) Write(p []byte) (int, error) {
	if len(r.text)+len(p) > 128 {
		return 0, errors.New("unexpected dialog output")
	}
	r.text += string(p)
	return len(p), nil
}

// attendedReadTime is how long a question has to be there before an Allow
// counts. A peer can withdraw a small request and ask for more, which puts
// another question under a hand that is about to click.
const attendedReadTime = time.Second

// Ask asks until there is an answer that counts, for as long as ctx lasts. A
// no counts at once, and so do the buttons of a window that asks nothing. Zenity
// does not say when its window shows, so the time runs from its start.
func (z zenityUI) Ask(ctx context.Context, p attendedPrompt) (string, error) {
	for {
		began := time.Now()
		answer, err := z.show(ctx, p)
		if err != nil || p.Kind == "active" || p.Kind == "refused" || time.Since(began) >= attendedReadTime {
			return answer, err
		}
		p.TooSoon = true
	}
}

// show opens one window and waits for its end.
func (z zenityUI) show(ctx context.Context, p attendedPrompt) (string, error) {
	args, err := attendedDialogArgs(p)
	if err != nil {
		return "", err
	}
	cmd := zenityOn(ctx, z.path, z.display, args...)
	var result dialogResult
	cmd.Stdout = &result
	err = cmd.Run()
	// Zenity returns status 1 for extra buttons, the same as Cancel. Only the
	// exact fixed active-window label plus that exit status can select an action.
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if p.Kind != "active" || !ok || exit.ExitCode() != 1 || (strings.TrimSpace(result.text) != "Pause control" && strings.TrimSpace(result.text) != "Revoke control") {
			return "", errors.New("local dialog closed or unavailable")
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	text := strings.TrimSpace(result.text)
	if p.Kind != "active" {
		if text != "" {
			return "", errors.New("unexpected dialog result")
		}
		if p.Kind == "refused" {
			return "", nil // nothing was asked, so nothing is allowed
		}
		return "allow", nil
	}
	switch text {
	case "Pause control":
		return "pause", nil
	case "Revoke control":
		return "revoke", nil
	case "":
		return "end", nil
	default:
		return "", errors.New("unexpected dialog result")
	}
}

// Attended control never changes clipboard contents through an environment
// override. The dedicated local X11 injector owns its grant-lifetime ledger.
func newAttendedInjector() (session.Injector, error) { return startAttendedProcessInjector() }
