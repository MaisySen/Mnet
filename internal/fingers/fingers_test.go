package fingers

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
)

// What each gesture does is tested through a real session in
// internal/deskhost. These tests are about any stream at all.

// Whatever fingers do, in whatever order, a button that is down is let go by
// the time they are all up, and no other goes down before that.
func TestNothingStaysPressed(t *testing.T) {
	const w, h = 1920, 1080
	for seed := range int64(3000) {
		rnd := rand.New(rand.NewSource(seed))
		r := New(w, h, seed%2 == 0)
		var now time.Duration
		var story []string
		held := ""
		send := func(ev session.InputEvent) {
			t.Helper()
			story = append(story, fmt.Sprintf("%v: %d %s %d,%d of %d", now, ev.ID, ev.Action, ev.X, ev.Y, ev.FW))
			if r.Silent(now) {
				held = ""
				r.Forget()
			}
			out, letGo := r.Take(ev, now)
			if letGo {
				held = ""
			}
			for _, o := range out {
				story = append(story, fmt.Sprintf("    %s %s %d,%d by %d,%d", o.Action, o.Button, o.X, o.Y, o.DX, o.DY))
				switch {
				case o.Action == "down" && held == "":
					held = o.Button
				case o.Action == "up" && held == o.Button && held != "":
					held = ""
				case o.Action == "down", o.Action == "up", held != "" && (o.Action == "click" || o.Action == "scroll"), o.ID != 0, o.FW != 0, o.FH != 0:
					t.Fatalf("seed %d: %+v while %q is held\n%v", seed, o, held, story)
				}
			}
		}
		event := func(action string, id int) session.InputEvent {
			ev := session.InputEvent{Kind: "pointer", Action: action, Button: "left", ID: id, X: rnd.Intn(w), Y: rnd.Intn(h), FW: w, FH: h}
			if rnd.Intn(4) > 0 { // close to one another, so that some rest
				ev.X, ev.Y = 500+rnd.Intn(25), 500+rnd.Intn(25)
			}
			if rnd.Intn(12) == 0 {
				ev.FW, ev.FH = h, w
			}
			return ev
		}
		for range 5 + rnd.Intn(40) {
			now += time.Duration(rnd.Intn(300)) * time.Millisecond
			if rnd.Intn(40) == 0 {
				now += Silence
			}
			send(event([]string{"down", "down", "move", "move", "move", "up", "cancel"}[rnd.Intn(7)], rnd.Intn(3)))
		}
		for id := range 3 {
			send(event("up", id))
		}
		if held != "" || r.state != idle {
			t.Fatalf("seed %d: %q is held in state %d\n%v", seed, held, r.state, story)
		}
		out, _ := r.Take(session.InputEvent{Kind: "pointer", Action: "down", Button: "left", X: 5, Y: 6, FW: w, FH: h}, now+time.Hour)
		tap, _ := r.Take(session.InputEvent{Kind: "pointer", Action: "up", Button: "left", X: 5, Y: 6, FW: w, FH: h}, now+time.Hour)
		if len(out) != 0 || len(tap) != 1 || tap[0].Action != "click" || tap[0].X != 5 || tap[0].Y != 6 {
			t.Fatalf("seed %d: the next tap is %+v %+v", seed, out, tap)
		}
	}
}

// The viewer chooses the numbers, and a host may have no picture yet.
func TestStrangeNumbers(t *testing.T) {
	for _, size := range [][2]int{{0, 0}, {1, 1}, {1920, 1080}} {
		r := New(size[0], size[1], true)
		for _, n := range []int{math.MinInt, -1, 0, math.MaxInt} {
			for _, action := range []string{"down", "move", "move", "up", "cancel", "scroll", "", "twist"} {
				for id := -1; id < 3; id++ {
					r.Take(session.InputEvent{Kind: "pointer", Action: action, ID: id, X: n, Y: -n, FW: size[0], FH: size[1]}, 0)
				}
			}
		}
	}
}
