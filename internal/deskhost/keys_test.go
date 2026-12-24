package deskhost

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/fingers"
	"fintex.au/mnet/internal/session"
)

func TestKeysAndShortcutsReachTheInjector(t *testing.T) {
	_, vw, log, _ := controlled(t, nil)
	sendJSON(t, vw,
		`{"kind":"key","key":"pagedown"}`,
		`{"kind":"key","key":"s","mods":["ctrl","shift"]}`,
		`{"kind":"key","key":"left","action":"down"}`,
		`{"kind":"key","key":"left","action":"down"}`,
		`{"kind":"key","key":"left","action":"up"}`,
		`{"kind":"key","key":"meta"}`)
	want := row("key pagedown", "key ctrl+shift+s", "key down left", "key down left", "key up left", "key meta")
	if got := log.take(t, vw); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	// Whatever comes past the viewer's own check stops here.
	st := vw.ctl.Snapshot()
	for _, ev := range []session.InputEvent{
		{Kind: "key", Key: "hyper"}, {Kind: "key", Key: "s"}, {Kind: "key", Key: "tab", Action: "down", Mods: session.ModAlt},
		{Kind: "key", Text: "a", Mods: session.ModCtrl}, {Kind: "key", Key: "meta", Action: "down"},
		{Kind: "pointer", Action: "click", Button: "left", Mods: session.ModMeta},
		{Kind: "pointer", Action: "move", X: 5, Y: 5, Mods: session.ModCtrl},
	} {
		ev.ControlSession, ev.ControlRequest = st.Session, st.Request
		sendRaw(t, vw, ev)
	}
	if got := log.take(t, vw); len(got) != 0 {
		t.Fatalf("got %q", got)
	}
}

// A viewer that is alive says nothing of a key whose lift was lost, so each
// key has its own silence. The mouse goes on.
func TestSilentKeyIsLetGoAlone(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	mouseDown := finger("down", 0, 10, 10)
	sendJSON(t, vw, `{"kind":"pointer","action":"move","x":10,"y":10,"fw":1920,"fh":1080}`, mouseDown, `{"kind":"key","key":"left","action":"down"}`, `{"kind":"key","key":"end","action":"down"}`)
	log.take(t, vw)
	for range 2 {
		clock.advance(session.KeySilence - time.Millisecond)
		sendJSON(t, vw, finger("move", 0, 10, 10), `{"kind":"key","key":"left","action":"down"}`, `{"kind":"key","key":"end","action":"down"}`)
		if got, want := log.take(t, vw), row("key down left", "key down end"); !slices.Equal(got, want) {
			t.Fatalf("heard of in time: %q, want %q", got, want)
		}
	}
	clock.advance(session.KeySilence - time.Millisecond)
	sendJSON(t, vw, finger("move", 0, 10, 10), `{"kind":"key","key":"left","action":"down"}`)
	log.take(t, vw)
	clock.advance(time.Millisecond)
	waitFor(t, "the silent key to be let go", func() bool { return slices.Equal(log.got(), row("key up end")) })
	sendJSON(t, vw, `{"kind":"key","key":"end","action":"up"}`, `{"kind":"key","key":"left","action":"up"}`, finger("up", 0, 10, 10))
	if got, want := log.take(t, vw), row("key up end", "key up left", "pointer up left 10,10"); !slices.Equal(got, want) {
		t.Fatalf("afterwards %q, want %q", got, want)
	}
}

// Nothing was pressed of what the system keeps for itself, so a drag goes on.
func TestRefusedShortcutLetsGoOfNothing(t *testing.T) {
	_, vw, log, _ := controlled(t, nil)
	sendJSON(t, vw, `{"kind":"pointer","action":"down","x":9,"y":9,"button":"left"}`,
		`{"kind":"key","key":"delete","mods":["ctrl","alt"]}`)
	log.arrived(t, vw)
	time.Sleep(2 * releaseAgain)
	sendJSON(t, vw, `{"kind":"pointer","action":"up","x":9,"y":9,"button":"left"}`)
	if got, want := log.take(t, vw), row("pointer down left 9,9", "pointer up left 9,9"); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A key whose lift, or whose press by a shortcut, did not reach the injector
// is down still. Silence lets go of it.
func TestKeyThatWasNotLiftedFallsSilent(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	raw := func(e string) {
		t.Helper()
		var ev session.InputEvent
		if err := json.Unmarshal([]byte(e), &ev); err != nil {
			t.Fatal(err)
		}
		st := vw.ctl.Snapshot()
		ev.ControlSession, ev.ControlRequest = st.Session, st.Request
		sendRaw(t, vw, ev)
	}
	for _, c := range []struct {
		name, down, then string
		want             []string
	}{
		{"the same key in a refused shortcut", `{"kind":"key","key":"delete","action":"down"}`, `{"kind":"key","key":"delete","mods":["ctrl","alt"]}`, row("key down delete", "key up delete")},
		{"a lift against another picture", `{"kind":"key","key":"left","action":"down"}`, `{"kind":"key","key":"left","action":"up","fw":1080,"fh":1920}`, row("key down left", "key up left")},
		{"one of text", `{"kind":"key","text":"a","action":"down"}`, `{"kind":"key","text":"a","action":"up","fw":1080,"fh":1920}`, row(`key down "a"`, `key up "a"`)},
	} {
		raw(c.down)
		raw(c.then)
		log.arrived(t, vw)
		if got := log.got(); !slices.Equal(got, c.want[:1]) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want[:1])
		}
		clock.advance(session.KeySilence)
		waitFor(t, c.name+": the key to be let go", func() bool { return slices.Equal(log.got(), c.want) })
		log.take(t, vw)
	}
	// One that was lifted is not lifted again: the person here may hold it now.
	for _, lift := range []string{`{"kind":"key","key":"left","action":"up"}`, `{"kind":"key","key":"left","mods":["ctrl"]}`} {
		raw(`{"kind":"key","key":"left","action":"down"}`)
		raw(lift)
		log.take(t, vw)
		clock.advance(session.KeySilence)
		time.Sleep(3 * releaseAgain)
		if got := log.got(); len(got) != 0 {
			t.Errorf("after %s: %q", lift, got)
		}
	}
}

// Ctrl, Alt and Shift go with a click, a turn of the wheel and the press that
// begins a drag. The injector lets go of them with the button, so the lift
// says nothing of them.
func TestModifiersGoWithTheMouse(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	with := func(event, mods string) string { return strings.Replace(event, "{", `{"mods":[`+mods+`],`, 1) }
	ctrl, shift := `"ctrl"`, `"shift"`
	scroll := `{"kind":"pointer","action":"scroll","x":1,"y":2,"dy":-1,"fw":1920,"fh":1080}`
	hover := `{"kind":"pointer","action":"move","x":3,"y":3,"fw":1920,"fh":1080}`
	for _, c := range []struct {
		name   string
		events []string
		want   []string
	}{
		{"a tap", row(with(finger("down", 0, 50, 60), ctrl), finger("up", 0, 50, 60), finger("down", 0, 500, 60), finger("up", 0, 500, 60)),
			row("pointer click left ctrl 50,60", "pointer click left 500,60")},
		{"a finger that drags", row(with(finger("down", 0, 50, 60), shift), landed, finger("move", 0, 150, 60), finger("up", 0, 160, 60)),
			row("pointer down left shift 50,60", "pointer move left 150,60", "pointer up left 160,60")},
		{"a long press", row(with(finger("down", 0, 50, 60), shift), after(fingers.Hold), finger("up", 0, 50, 60)), row("pointer click right shift 50,60")},
		{"the wheel", row(with(scroll, ctrl)), row("pointer scroll ctrl 1,2 by 0,-1")},
		{"a whole click", row(`{"kind":"pointer","action":"click","x":7,"y":8,"button":"left","mods":["ctrl","shift"]}`), row("pointer click left ctrl+shift 7,8")},
		{"a mouse", row(hover, with(finger("down", 0, 3, 3), `"alt","ctrl"`), finger("move", 0, 9, 9), finger("up", 0, 9, 9), right(with(finger("down", 0, 9, 9), shift)), right(finger("up", 0, 9, 9))),
			row("pointer move 3,3", "pointer down left ctrl+alt 3,3", "pointer move left 9,9", "pointer up left 9,9", "pointer down right shift 9,9", "pointer up right 9,9")},
	} {
		clock.advance(time.Second)
		play(t, vw, log, clock, c.events)
		if got := log.take(t, vw); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	// What Windows takes in part may leave a modifier down.
	for _, c := range []struct{ refuse, event string }{{"down", with(finger("down", 0, 3, 3), ctrl)}, {"scroll", with(scroll, ctrl)}} {
		log.mu.Lock()
		log.refuse, log.half = c.refuse, true
		log.mu.Unlock()
		sendJSON(t, vw, c.event)
		waitFor(t, c.refuse+" to be let go", func() bool { return slices.Equal(log.got(), row("let go")) })
		log.mu.Lock()
		log.refuse, log.half, log.lines = "", false, nil
		log.mu.Unlock()
	}
	// A drag that falls silent. Older viewers say nothing while a button is held
	// still, but no such viewer sends modifiers, so theirs is no excuse.
	plain := func(action, button string, x, y int) string {
		return fmt.Sprintf(`{"kind":"pointer","x":%d,"y":%d,"button":"%s","action":"%s"}`, x, y, button, action)
	}
	for _, c := range []struct {
		name string
		down []string
		want []string
	}{
		{"with a picture's size", row(with(finger("down", 0, 3, 3), ctrl)), row("pointer down left ctrl 3,3")},
		{"without one", row(with(plain("down", "left", 3, 3), ctrl)), row("pointer down left ctrl 3,3")},
		{"the right button without one", row(with(plain("down", "right", 3, 3), shift)), row("pointer down right shift 3,3")},
	} {
		play(t, vw, log, clock, c.down)
		if got := log.take(t, vw); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
		clock.advance(fingers.Silence - time.Millisecond)
		time.Sleep(3 * releaseAgain)
		if got := log.got(); len(got) != 0 {
			t.Errorf("%s: %q before its time", c.name, got)
		}
		clock.advance(time.Millisecond)
		waitFor(t, "the drag "+c.name+" to be let go", func() bool { return slices.Equal(log.got(), row("let go")) })
		log.take(t, vw)
	}
	// Under an older viewer's button nothing would let go of a modifier, so a
	// second press with one does nothing.
	for _, button := range []string{"left", "right"} {
		play(t, vw, log, clock, row(plain("down", "left", 3, 3), with(plain("down", button, 4, 4), ctrl), plain("up", "left", 5, 5)))
		if got, want := log.take(t, vw), row("pointer down left 3,3", "pointer up left 5,5"); !slices.Equal(got, want) {
			t.Errorf("%s with a modifier under a held button:\n got %q\nwant %q", button, got, want)
		}
	}
}

// An injector that cannot let go of all at once gets a lift like any other.
func TestPlainInjectorIsToldALiftWithoutModifiers(t *testing.T) {
	log := &mouseLog{}
	h := &hands{inj: struct{ session.Injector }{log}, now: newClock().now}
	in := allowedInput(t, h, func() bool { return true })
	in.send(t, `{"kind":"pointer","action":"down","x":3,"y":3,"button":"left","mods":["ctrl"]}`)
	in.release()
	if got, want := log.got(), row("pointer down left ctrl 3,3", "pointer up left 3,3"); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// One that Windows took in part is owed, like a click.
func TestShortcutThatFailsIsLetGo(t *testing.T) {
	_, vw, log, _ := controlled(t, nil)
	log.mu.Lock()
	log.refuse, log.half = "key", true
	log.mu.Unlock()
	sendJSON(t, vw, `{"kind":"key","key":"tab","mods":["alt"]}`)
	waitFor(t, "it to be let go", func() bool { return slices.Contains(log.got(), "let go") })
}

// A silent key that the system will not let go of is tried again.
func TestSilentKeyIsLetGoUntilItWorks(t *testing.T) {
	_, vw, log, clock := controlled(t, nil)
	sendJSON(t, vw, `{"kind":"key","key":"left","action":"down"}`)
	log.take(t, vw)
	log.mu.Lock()
	log.refuse = "key up"
	log.mu.Unlock()
	clock.advance(session.KeySilence)
	waitFor(t, "the key to be let go", func() bool { return slices.Equal(log.got(), row("let go")) })
}

// Whatever ends the session lets go of a key too.
func TestHeldKeyEndsWithTheSession(t *testing.T) {
	for name, end := range map[string]func(*rig, *viewer){
		"the viewer leaves":    func(_ *rig, vw *viewer) { vw.m.Close() },
		"the person ends it":   func(r *rig, _ *viewer) { r.session.Load().End() },
		"the host stops":       func(r *rig, _ *viewer) { r.cancel() },
		"the access is lost":   func(r *rig, _ *viewer) { r.session.Load().deny() },
		"control is taken off": func(r *rig, _ *viewer) { r.session.Load().RevokeControl() },
	} {
		t.Run(name, func(t *testing.T) {
			r, vw, log, _ := controlled(t, nil)
			sendJSON(t, vw, `{"kind":"key","key":"left","action":"down"}`)
			log.take(t, vw)
			end(r, vw)
			waitFor(t, "the key to be let go", func() bool { return slices.Equal(log.got(), row("let go")) })
		})
	}
}
