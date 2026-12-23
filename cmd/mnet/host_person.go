package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"

	"fintex.au/mnet/internal/deskhost"
)

const (
	// boxOK is the dialog's answer for its OK button (IDOK), the only one that
	// allows anything. The dialog has no Yes button: a y typed for another
	// window would press that one.
	boxOK = 1
	// hostReadTime is how long a question has to have been there, with the
	// keyboard and mouse left alone, before an OK can be an answer to it. The
	// dialog comes in front of whatever is being typed, and an arrow key and
	// Enter, or Tab and Space, press its OK button.
	hostReadTime = time.Second
	// maxShownName bounds a device's name in a dialog.
	maxShownName = 100
)

// questionBox shows a question and returns the answer's code, and whether the
// question had been read by then (reading), or was not because a window covered
// it. It returns soon after ctx ends. at is the same for all boxes of one
// question.
type questionBox func(ctx context.Context, title, text string, at *workplace) (code int, read, covered bool)

// workplace is where the person worked before a question, for the box to give
// the keyboard back to. The next box of the same question can open before that
// has happened, and could not find it out again.
type workplace struct {
	window uintptr // 0 for not known
	box    uint32  // the thread of the last box
}

// reading finds out whether a question has been read: whether it was visible,
// with the computer unlocked, for hostReadTime in which nobody touched the
// keyboard or the mouse. Once that has been so it stays so until the computer
// is locked, also when the question has gone: its answer comes a little later.
// The way to the OK button and the click on it are input too, so asking for
// quiet right before the answer would refuse everybody.
//
// A question that another window covers cannot be read, whoever that window
// belongs to, and it may come back right under a click or a key meant for
// something else. So it has to be read anew from then on.
type reading struct {
	quiet time.Time // since when it shows and nothing was touched; zero before it shows
	done  bool
	// covered says that a window lay over the question since it was last read.
	covered bool
}

// look takes in, at now, whether the question shows, whether another window
// covers it, whether this session's own desktop is in front, and how long ago
// the keyboard or the mouse was last used.
func (r *reading) look(shows, covered, unlocked bool, idle time.Duration, now time.Time) {
	if !unlocked || covered {
		*r = reading{covered: covered}
		return
	}
	if !shows {
		return // not yet, or chosen already
	}
	if r.quiet.IsZero() {
		r.quiet = now
	}
	if last := now.Add(-idle); last.After(r.quiet) {
		r.quiet = last
	}
	if now.Sub(r.quiet) >= hostReadTime {
		r.done, r.covered = true, false
	}
}

// hostApprover is deskhost's Approver: dialogs for the questions, lines in
// the console for the rest.
type hostApprover struct {
	box questionBox
	// show says a state and the viewer it is about. It must not block.
	show func(state, viewer string)

	mu      sync.Mutex
	state   string
	viewer  string
	stopped bool
	open    *openQuestion // nil for none
}

type openQuestion struct {
	control bool               // about control, not viewing
	close   context.CancelFunc // closes its dialog
}

func (a *hostApprover) AskView(peer string, timeout time.Duration) bool {
	return a.ask(false, peer, timeout, "Mnet: see this screen?",
		"A device on your network wants to see this computer's screen:",
		"If you allow it, it sees everything on your main screen until you end it. It cannot use the mouse or keyboard: that is a separate question.",
		"Let it see your screen?")
}

func (a *hostApprover) AskControl(peer string, timeout time.Duration) bool {
	return a.ask(true, peer, timeout, "Mnet: allow control?",
		"The device that sees your screen also wants to control this computer:",
		"If you allow it, it can use the whole mouse and keyboard, with nothing held back: it can do almost anything here that you can, until you take control back.\n\nIf you refuse, it goes on seeing your screen, without control.",
		"Let it use your mouse and keyboard?")
}

func (a *hostApprover) ask(control bool, peer string, timeout time.Duration, title, who, what, question string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	name := shownName(peer)
	a.mu.Lock()
	if a.stopped || !counts(control, a.state) {
		a.mu.Unlock()
		return false // over before it could be shown
	}
	q := &openQuestion{control: control, close: cancel}
	a.viewer, a.open = name, q
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.open == q { // not a later one's, when this dialog closed late
			a.open = nil
		}
		a.mu.Unlock()
	}()
	// The name is the other device's choice: it stands alone on a line, in
	// quotes it cannot contain.
	text := fmt.Sprintf("%s\n\n    \"%s\"\n\n%s\n\n%s Choose OK to allow, or Cancel to refuse.\n\nNo answer within %d seconds refuses.", who, name, what, question, int(timeout/time.Second))
	again, at := "", &workplace{}
	for ctx.Err() == nil {
		code, read, covered := a.box(ctx, title, text+again, at)
		if code != boxOK || ctx.Err() != nil {
			return false
		}
		if read {
			return true
		}
		again = "\n\nThat OK came too soon and did not count. "
		if covered {
			again += "If another window lies over this question, move it away first. "
		}
		again += "Leave the keyboard and mouse alone for a second, then choose."
	}
	return false
}

// counts reports whether a question is still open in state. The secure
// desktop may come and go while control is asked about.
func counts(control bool, state string) bool {
	switch state {
	case deskhost.StateAskingView:
		return !control
	case deskhost.StateAskingControl, deskhost.StateSecureDesktop, deskhost.StateSharing:
		return control
	}
	return false
}

// Tell is the Approver's. It closes a dialog whose question is over.
func (a *hostApprover) Tell(state string) {
	a.mu.Lock()
	a.state = state
	if a.open != nil && !counts(a.open.control, state) {
		a.open.close()
	}
	viewer := a.viewer
	if state == deskhost.StateEnded || state == deskhost.StateAskingView {
		a.viewer = ""
	}
	a.mu.Unlock()
	a.show(state, viewer)
}

// idle reports whether no viewer is connected or being asked about.
func (a *hostApprover) idle() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state == "" || a.state == deskhost.StateEnded
}

// close ends the question there is, and every later one.
func (a *hostApprover) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopped = true
	if a.open != nil {
		a.open.close()
	}
}

// shownName is a device's name as one short piece of text without quotes,
// line breaks, long gaps or characters that do not show, so that it cannot
// pass for the dialog's own words. deskhost has cleaned it once already.
func shownName(s string) string {
	var out []rune
	gap := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r), unicode.In(r, unicode.Z), blankRune(r):
			gap = len(out) > 0
			continue
		case !unicode.IsGraphic(r) || r == unicode.ReplacementChar:
			continue
		case r == '"' || unicode.In(r, unicode.Pi, unicode.Pf) || r == '\u201e' || r == '\u201a' || r == '\u2033' || r == '\uff02':
			r = '\''
		}
		if gap {
			out, gap = append(out, ' '), false
		}
		if out = append(out, r); len(out) >= maxShownName {
			return string(out[:maxShownName-3]) + "..."
		}
	}
	if len(out) == 0 {
		return "a device without a name"
	}
	return string(out)
}

// blankRune reports a letter or symbol that shows as nothing: the Hangul
// fillers and the empty Braille pattern.
func blankRune(r rune) bool {
	return r == '\u115f' || r == '\u1160' || r == '\u3164' || r == '\uffa0' || r == '\u2800'
}

// hostControls are the lines typed in the console: r, e and q.
type hostControls struct {
	say func(string)
	mu  sync.Mutex
	cur deskhost.Session // nil while nobody is connected
}

// started is deskhost's Started. The keys are read, and act, elsewhere.
func (c *hostControls) started(s deskhost.Session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cur = s
}

func (c *hostControls) ended() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cur = nil
}

func (c *hostControls) key(line string, quit func()) {
	c.mu.Lock()
	s := c.cur
	c.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(line))
	switch key {
	case "":
	case "q":
		quit()
	case "r", "e":
		if s == nil {
			c.say("Nobody is connected.")
			return
		}
		if key == "e" {
			c.say("Ending the session.")
			s.End()
			return
		}
		s.RevokeControl()
		c.say("The mouse and keyboard are yours alone.")
	default:
		c.say("Type r (take control back), e (end the viewer's session) or q (stop sharing), then Enter.")
	}
}

// hostOutput writes to the console from a goroutine of its own. Windows holds
// every write to a console in which text is being selected, and neither the
// session nor its checks may wait for that: what does not fit is left out.
type hostOutput struct {
	lines          chan hostLine
	stdout, stderr io.Writer
}

type hostLine struct {
	to      io.Writer
	text    string
	written chan<- struct{} // closed when everything before it is out
}

func newHostOutput(stdout, stderr io.Writer) *hostOutput {
	o := &hostOutput{lines: make(chan hostLine, 256), stdout: stdout, stderr: stderr}
	go func() {
		for l := range o.lines {
			if l.written != nil {
				close(l.written)
				continue
			}
			io.WriteString(l.to, l.text)
		}
	}()
	return o
}

func (o *hostOutput) put(l hostLine) {
	select {
	case o.lines <- l:
	default:
	}
}

func (o *hostOutput) line(s string) { o.put(hostLine{to: o.stdout, text: s + "\n"}) }

type hostLog struct{ o *hostOutput }

func (l hostLog) Write(p []byte) (int, error) {
	l.o.put(hostLine{to: l.o.stderr, text: string(p)})
	return len(p), nil
}

// log is deskhost's Log.
func (o *hostOutput) log() io.Writer { return hostLog{o} }

// flush waits, no longer than wait, until what was said is written.
func (o *hostOutput) flush(wait time.Duration) {
	limit := time.NewTimer(wait)
	defer limit.Stop()
	written := make(chan struct{})
	select {
	case o.lines <- hostLine{written: written}:
	case <-limit.C:
		return
	}
	select {
	case <-written:
	case <-limit.C:
	}
}
