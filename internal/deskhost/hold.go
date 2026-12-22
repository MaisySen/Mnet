package deskhost

import (
	"time"

	"fintex.au/mnet/internal/session"
)

const (
	// touchSilence is how long a finger may hold the mouse button without a
	// word from its viewer, which says each second where a still finger is.
	// Phones let go after as long (StrokeEngine.IDLE_MS).
	touchSilence = 2 * time.Second
	// tapSlop is how far a finger may roll and still tap: the picture's long
	// side divided by this. On a phone that is the 4 to 9 points phones allow
	// themselves. Windows takes a press that moves 4 pixels for a drag, which
	// is less than one point of a phone held upright.
	tapSlop = 100
	// doubleTap is how soon a second tap makes a double click: Windows'
	// default. Its clicks must be within 2 pixels, which no finger hits.
	doubleTap = 500 * time.Millisecond
)

// hold is the mouse button that a viewer holds, and the finger that holds
// it. A viewer that saw this host say it takes touch gives every event the
// size of its picture, and is called live here; an older one gives none, and
// its events pass as they always did. Under hands.mu.
type hold struct {
	w, h int // the picture's size, which a session keeps

	on     bool
	live   bool // heard of each second
	id     int
	button string
	x0, y0 int  // where it went down
	x, y   int  // where it is
	moved  bool // it is a drag

	mouse bool // the viewer moved with no button held: its hand is steady
	tapAt time.Duration
	taps  bool // the last press was a tap, which went down at x0, y0 at tapAt
}

// verdict is what to do with a viewer's event.
type verdict int

const (
	drop  verdict = iota
	pass          // inject it
	letGo         // let go of everything, where it is
)

// read says what one event does to the computer: a finger is the left button
// of a mouse, and only the first one down counts.
func (o *hold) read(ev session.InputEvent, now time.Duration) (session.InputEvent, verdict) {
	ends := ev.Kind == "pointer" && (ev.Action == "up" || ev.Action == "cancel")
	sized := ev.FW != 0 || ev.FH != 0
	other := sized && (ev.FW != o.w || ev.FH != o.h) // of a picture not shown now
	live := sized || ev.ID != 0 || ev.Action == "cancel"
	id := ev.ID
	ev.ID, ev.FW, ev.FH = 0, 0, 0
	switch {
	case ev.Kind == "nav", other && !ends:
		return ev, drop // a computer has no Back or Home
	case ev.Kind != "pointer":
		return ev, pass
	case o.on && id != o.id:
		return ev, drop
	case o.on && (ev.Action == "cancel" || ends && other):
		// Windows cannot call a press off. The button comes up where the
		// mouse is, never at a point of another picture.
		return ev, letGo
	case !live:
		return ev, pass
	}
	switch ev.Action {
	case "down":
		if !o.on {
			if !o.mouse && o.taps && now-o.tapAt < doubleTap && o.near(ev) {
				ev.X, ev.Y = o.x0, o.y0
			}
			return ev, pass
		}
		// Down again without an up: the finger is where it says.
		ev.Action = "move"
		return o.move(ev)
	case "move":
		return o.move(ev)
	case "up":
		if !o.on {
			return ev, drop // of a press that was not taken, or let go already
		}
		ev.Button = o.button
		if o.still(ev) {
			ev.X, ev.Y = o.x0, o.y0
		}
	case "click", "cancel":
		if o.on || ev.Action == "cancel" {
			return ev, drop
		}
	}
	return ev, pass
}

func (o *hold) move(ev session.InputEvent) (session.InputEvent, verdict) {
	switch {
	case !o.on && ev.Button != "":
		return ev, drop // a finger whose press was not taken, or let go already
	case !o.on:
		o.mouse = true
	case o.still(ev), ev.X == o.x && ev.Y == o.y:
		return ev, drop // a tap so far, or the word that it is still there
	}
	return ev, pass
}

// still reports whether the press is a tap so far, with the finger at ev.
func (o *hold) still(ev session.InputEvent) bool { return !o.moved && !o.mouse && o.near(ev) }

func (o *hold) near(ev session.InputEvent) bool {
	slop := max(o.w, o.h) / tapSlop
	dx, dy := ev.X-o.x0, ev.Y-o.y0
	return max(dx, -dx) <= slop && max(dy, -dy) <= slop
}

// done notes an event that read let pass and the system took. was is the
// event as the viewer sent it.
func (o *hold) done(was, ev session.InputEvent, now time.Duration) {
	if ev.Kind != "pointer" {
		return
	}
	switch ev.Action {
	case "down":
		if o.on {
			return // another button of an older viewer
		}
		o.on, o.live, o.id, o.button, o.moved = true, was.FW != 0 || was.ID != 0, was.ID, ev.Button, false
		o.x0, o.y0, o.x, o.y, o.tapAt, o.taps = ev.X, ev.Y, ev.X, ev.Y, now, false
	case "move":
		o.x, o.y, o.moved = ev.X, ev.Y, true
	case "up":
		if o.on && ev.Button == o.button {
			o.taps = o.live && !o.moved && ev.X == o.x0 && ev.Y == o.y0
			o.on = false
		}
	}
}
