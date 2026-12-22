// Package fingers turns what a viewer does with its fingers, or with its
// mouse, into what one mouse does on a computer. It holds no device and no
// clock: the host gives it each event that passed its gate, with the time,
// and injects what comes back, in order.
//
// A finger waits before it is anything, since only then can it be told what
// it is:
//   - lifted soon where it landed: a left click, two of them on one spot when
//     a second tap comes soon and close;
//   - moved away: the left button goes down where it landed and drags, once
//     no second finger has come for a moment;
//   - lifted where it landed after half a second or more: a right click;
//   - joined by a second finger: the two turn the wheel, and the content
//     follows them. Nothing is clicked until both are up.
//
// A viewer with a mouse says so by moving with no button held. Its buttons go
// down and up at once, and so do those of an older viewer, which says neither
// a finger nor the size of its picture.
package fingers

import (
	"time"

	"fintex.au/mnet/internal/session"
)

const (
	// Silence is how long a finger may be down without a word from its
	// viewer, which says each second where a still finger is. Phones that
	// share their screen let go after as long (StrokeEngine.IDLE_MS).
	Silence = 2 * time.Second
	// Hold is how long a finger rests for a right click.
	Hold = 500 * time.Millisecond
	// secondFinger is how long after a finger landed it does not drag yet: two
	// that scroll never land at once, and the first may be on its way before
	// the second lands. What it did follows with its next event, which comes at
	// the latest when its viewer says again where it is, or lifts it.
	secondFinger = 80 * time.Millisecond
	// keptMoves is how many moves wait for that, more than a phone sends in it.
	keptMoves = 16
	// doubleTap is how soon after a tap another makes a double click: Windows'
	// default. Its clicks must be within 2 pixels, which no finger hits.
	doubleTap = 500 * time.Millisecond
	// tapSlop is how far a finger may roll and still rest: the picture's long
	// side divided by this. On a phone that is the 4 to 9 points phones allow
	// themselves.
	tapSlop = 100
	// Notch is one step of a wheel in the units of a fine scroll
	// (session.InputEvent.Fine, and Windows' WHEEL_DELTA).
	Notch = 120
	// swipeNotches is how far two fingers turn the wheel when they go over the
	// picture's whole height. A notch is three lines, or about 100 pixels in a
	// browser, so this is about a screenful.
	swipeNotches = 12
)

type state int

const (
	idle state = iota
	waiting
	pressed
	scrolling
)

type point struct{ x, y int }

// moment is when an event was.
type moment struct {
	arrived time.Duration      // by the host's clock
	clock   session.ViewerTime // by the viewer's, in ms; 0 if it did not say
}

// since is how long after from the person did this. The viewer's times say it,
// since the network may have held up one of the two events. They are not
// believed when no network could have done that: when they run backwards, or
// are further from the times of arrival than a finger may be silent.
func (m moment) since(from moment) time.Duration {
	gap := m.arrived - from.arrived
	if m.clock <= 0 || from.clock <= 0 {
		return gap
	}
	said := int64(m.clock - from.clock)
	if said < 0 || said > (gap+Silence).Milliseconds() || gap-time.Duration(said)*time.Millisecond > Silence {
		return gap
	}
	return time.Duration(said) * time.Millisecond
}

type finger struct {
	id int
	at point
}

// Reader reads the events of one viewer. It is not safe for concurrent use.
type Reader struct {
	w, h int  // the picture's size, which a session keeps
	fine bool // the wheel turns by parts of a notch

	state state
	heard time.Duration
	mouse bool // the viewer has moved with no button held

	// The finger that landed first, or the button that is down.
	first  finger
	landed point
	since  moment
	moves  []point // since it moved away, while it waits
	button string
	mods   session.KeyMods // held when it landed
	live   bool            // it is heard of each second, or has to be

	// The last tap, for a second one on its spot.
	tapped bool
	tapAt  moment
	tap    point

	// The fingers that scroll, two at most.
	pair   []finger
	from   point // the sum of their points when they became two
	sent   int   // the wheel turned since then, in notches or parts of one
	across bool  // sideways
	turned bool  // the way is chosen
	placed bool  // the mouse was brought to them
	half   bool  // only one move was told since the wheel last turned
}

// New is a reader for a picture of w by h pixels. fine is for an injector
// that is a session.FineScroller.
func New(w, h int, fine bool) Reader { return Reader{w: w, h: h, fine: fine} }

// Forget drops what the viewer is doing: for when its input was let go, or
// refused. What a finger still does then is nothing, until it lands again.
func (r *Reader) Forget() { r.state, r.tapped, r.pair = idle, false, nil }

// Silent reports whether a finger is down and its viewer has said nothing for
// too long. The host then lets go and calls Forget. An older viewer says
// nothing while its button is held still, and is never silent. It has no
// modifiers either: a press with some is heard of like any other.
func (r *Reader) Silent(now time.Duration) bool {
	return r.state != idle && r.live && now-r.heard >= Silence
}

// Take reads one event, and returns what the mouse and the keyboard do for
// it. letGo asks the host to let go of everything instead, where the mouse
// is: Windows cannot call a press off, so that may click.
//
// How long a finger rested, and how soon it tapped again, is told by the
// viewer's times of its events when they have one. Everything else goes by
// now, since a viewer can write any time.
func (r *Reader) Take(ev session.InputEvent, now time.Duration) (out []session.InputEvent, letGo bool) {
	r.heard = now
	sized := ev.FW != 0 || ev.FH != 0
	other := sized && (ev.FW != r.w || ev.FH != r.h) // of a picture not shown now
	lifts := ev.Kind == "pointer" && (ev.Action == "up" || ev.Action == "cancel")
	live := sized || ev.ID != 0
	id := ev.ID
	at := moment{now, ev.Clock}
	ev.ID, ev.FW, ev.FH, ev.Clock = 0, 0, 0, 0
	switch {
	case ev.Kind == "nav", other && !lifts:
		return nil, false // a computer has no Back or Home
	case ev.Kind != "pointer":
		return pass(ev), false
	}
	// A lift that is no lift at a point: the press never was.
	gone := ev.Action == "cancel" || lifts && other
	switch r.state {
	case waiting:
		return r.wait(ev, id, gone, at), false
	case pressed:
		return r.press(ev, id, gone)
	case scrolling:
		return r.scroll(ev, id, gone), false
	}
	return r.begin(ev, id, live, at), false
}

func pass(ev session.InputEvent) []session.InputEvent { return []session.InputEvent{ev} }

func mouse(action, button string, at point) session.InputEvent {
	return session.InputEvent{Kind: "pointer", Action: action, Button: button, X: at.x, Y: at.y}
}

// with adds the modifiers of the finger that landed first to what it presses.
func (r *Reader) with(ev session.InputEvent) session.InputEvent {
	ev.Mods = r.mods
	return ev
}

// begin reads an event while nothing is down.
func (r *Reader) begin(ev session.InputEvent, id int, live bool, now moment) []session.InputEvent {
	switch at := (point{ev.X, ev.Y}); ev.Action {
	case "down":
		r.first, r.landed, r.since, r.button, r.live = finger{id, at}, at, now, ev.Button, live || ev.Mods != 0
		r.moves, r.mods = nil, ev.Mods
		if ev.Button != "left" && ev.Button != "" {
			r.mouse = r.mouse || live
		}
		if live && !r.mouse {
			r.state = waiting
			return nil
		}
		r.state, r.tapped = pressed, false
	case "move":
		if live && (ev.Button != "" || id != 0) {
			return nil // a finger that does not count, or was let go
		}
		r.mouse = r.mouse || live
	case "up":
		if live {
			return nil
		}
	case "cancel":
		return nil
	}
	return pass(ev)
}

// wait reads an event while one finger rests.
func (r *Reader) wait(ev session.InputEvent, id int, gone bool, now moment) []session.InputEvent {
	at := point{ev.X, ev.Y}
	switch {
	case id != r.first.id:
		if ev.Action == "down" {
			r.state, r.tapped, r.pair = scrolling, false, []finger{r.first, {id, at}}
			r.start()
		}
		return nil
	case gone:
		r.Forget()
		return nil
	}
	switch ev.Action {
	case "down", "move": // down again without an up: the finger is where it says
		r.first.at = at
		if len(r.moves) == 0 && r.near(at, r.landed) {
			return nil
		}
		r.keep(at)
		if now.arrived-r.since.arrived < secondFinger {
			return nil
		}
		return r.drag(now)
	case "up":
		if len(r.moves) > 0 || !r.near(at, r.landed) { // moves can be dropped on the way
			out := r.drag(now)
			r.state = idle
			return append(out, mouse("up", "left", at))
		}
		spot := r.spot(now)
		r.state = idle
		if now.since(r.since) >= Hold {
			return pass(r.with(mouse("click", "right", r.landed)))
		}
		r.tapped, r.tapAt, r.tap = true, now, spot
		return pass(r.with(mouse("click", "left", spot)))
	}
	return nil
}

// keep keeps a move until it is known to be a drag's.
func (r *Reader) keep(at point) {
	switch n := len(r.moves); {
	case n > 0 && r.moves[n-1] == at: // the word that it is still there
	case n == keptMoves:
		r.moves[n-1] = at
	default:
		r.moves = append(r.moves, at)
	}
}

// drag presses where the finger landed, and follows it to where it is.
func (r *Reader) drag(now moment) []session.InputEvent {
	out := pass(r.with(mouse("down", "left", r.spot(now))))
	for _, at := range r.moves {
		out = append(out, mouse("move", "left", at))
	}
	r.state, r.button, r.tapped, r.moves = pressed, "left", false, nil
	return out
}

// spot is where the first finger presses: where it landed, or where the tap
// just before it was.
func (r *Reader) spot(now moment) point {
	if r.tapped && now.since(r.tapAt) < doubleTap && r.near(r.landed, r.tap) {
		return r.tap
	}
	return r.landed
}

func (r *Reader) near(a, b point) bool {
	slop := max(r.w, r.h) / tapSlop
	return abs(a.x-b.x) <= slop && abs(a.y-b.y) <= slop
}

func abs(n int) int { return max(n, -n) }

// press reads an event while a button is down.
func (r *Reader) press(ev session.InputEvent, id int, gone bool) ([]session.InputEvent, bool) {
	switch {
	case id != r.first.id:
		return nil, false
	case gone:
		r.Forget()
		return nil, true
	case !r.live:
		if ev.Action == "down" && ev.Mods != 0 {
			return nil, false // silence would not let go of them
		}
		if ev.Action == "up" && ev.Button == r.button {
			r.state = idle
		}
		return pass(ev), false
	}
	switch at := (point{ev.X, ev.Y}); ev.Action {
	case "down", "move":
		if at == r.first.at {
			return nil, false // the word that it is still there
		}
		r.first.at = at
		return pass(mouse("move", r.button, at)), false
	case "up":
		r.state = idle
		return pass(mouse("up", r.button, at)), false
	case "click":
		return nil, false
	}
	return pass(ev), false
}

// scroll reads an event while two fingers turn the wheel, or one of them is
// still down.
func (r *Reader) scroll(ev session.InputEvent, id int, gone bool) []session.InputEvent {
	n := -1
	for i, f := range r.pair {
		if f.id == id {
			n = i
		}
	}
	at := point{ev.X, ev.Y}
	switch {
	case n < 0:
		if ev.Action == "down" && len(r.pair) == 1 {
			r.pair = append(r.pair, finger{id, at})
			r.start()
		}
		return nil
	case ev.Action == "down", ev.Action == "move":
		r.pair[n].at = at
		// Each finger tells its own moves. The wheel turns once both have, so
		// that a pinch does not rock it; one that moves twice moves alone.
		if len(r.pair) < 2 || !r.half {
			r.half = true
			return nil
		}
		return r.turn()
	case ev.Action != "up" && ev.Action != "cancel":
		return nil
	}
	var out []session.InputEvent
	if len(r.pair) == 2 && !gone {
		r.pair[n].at = at
		out = r.turn()
	}
	if r.pair = append(r.pair[:n:n], r.pair[n+1:]...); len(r.pair) == 0 {
		r.state = idle
	}
	return out
}

func (r *Reader) sum() point {
	a, b := r.pair[0].at, r.pair[1].at
	return point{a.x + b.x, a.y + b.y}
}

// start is for when there are two fingers.
func (r *Reader) start() {
	r.from, r.sent, r.turned, r.placed, r.half = r.sum(), 0, false, false, false
}

// turn turns the wheel by as much as the middle between the fingers has moved
// since they became two, less what was turned already. It goes one way, up
// and down or sideways: the way they set out in.
func (r *Reader) turn() []session.InputEvent {
	r.half = false
	sum := r.sum()
	dx, dy := sum.x-r.from.x, sum.y-r.from.y // twice the middle's way
	if !r.turned {
		if max(abs(dx), abs(dy)) <= 2*max(r.w, r.h)/tapSlop {
			return nil
		}
		r.turned, r.across = true, abs(dx) > abs(dy)
	}
	way, whole := dy, swipeNotches
	if r.across {
		way = dx
	}
	if r.fine {
		whole *= Notch
	}
	// The content follows the fingers: down shows what is above.
	turned := -way * whole / (2 * max(r.h, 1))
	by := turned - r.sent
	if by == 0 {
		return nil
	}
	r.sent = turned
	// The wheel turns what is under the mouse.
	middle := point{r.from.x / 2, r.from.y / 2}
	var out []session.InputEvent
	if !r.placed {
		r.placed = true
		out = append(out, mouse("move", "", middle))
	}
	wheel := mouse("scroll", "", middle)
	wheel.Fine = r.fine
	if r.across {
		wheel.DX = by
	} else {
		wheel.DY = by
	}
	return append(out, wheel)
}
