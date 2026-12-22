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
	// hostReadTime is how long a question has to have been there to be read
	// before an OK can be an answer to it. The dialog comes in front of
	// whatever is being typed, and Tab and Space reach its OK button.
	hostReadTime = time.Second
	// maxShownName bounds a device's name in a dialog.
	maxShownName = 100
)

// questionBox shows a question and returns the answer's code, and how long the
// question had been there to be read when the answer came: visible, with the
// computer unlocked. It returns soon after ctx ends.
type questionBox func(ctx context.Context, title, text string) (code int, seen time.Duration)

// seenSince is since when a question can be read.
type seenSince struct{ at time.Time }

// look takes in whether it can be read now.
func (s *seenSince) look(readable bool, now time.Time) {
	switch {
	case !readable:
		s.at = time.Time{}
	case s.at.IsZero():
		s.at = now
	}
}

func (s *seenSince) seen(now time.Time) time.Duration {
	if s.at.IsZero() {
		return 0
	}
	return now.Sub(s.at)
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
	for ctx.Err() == nil {
		code, seen := a.box(ctx, title, text)
		if code != boxOK || ctx.Err() != nil {
			return false
		}
		if seen >= hostReadTime {
			return true
		}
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
