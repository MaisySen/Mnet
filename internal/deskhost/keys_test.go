package deskhost

import (
	"slices"
	"testing"
	"time"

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
		{Kind: "pointer", Action: "click", Button: "left", Mods: session.ModCtrl},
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
