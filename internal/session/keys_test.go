package session

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/compat0100"
)

func TestKeyWireNames(t *testing.T) {
	want := "enter backspace tab escape insert delete home end pageup pagedown up down left right " +
		"f1 f2 f3 f4 f5 f6 f7 f8 f9 f10 f11 f12 printscreen meta"
	if got := strings.Join(NamedKeys(), " "); got != want {
		t.Errorf("named keys\n got %s\nwant %s", got, want)
	}
	if got := strings.Join(ShortcutKeys(), " "); got != "a b c d e f g h i j k l m n o p q r s t u v w x y z 0 1 2 3 4 5 6 7 8 9 space" {
		t.Errorf("shortcut keys %s", got)
	}
	NamedKeys()[0] = "x" // the caller's own copy
	if NamedKeys()[0] != "enter" {
		t.Error("the list can be changed from outside")
	}
	for _, c := range []struct {
		ev   InputEvent
		wire string
	}{
		{InputEvent{Kind: "key", Key: "left", Action: "down"}, `{"kind":"key","action":"down","key":"left"}`},
		{InputEvent{Kind: "key", Key: "s", Mods: ModShift | ModCtrl}, `{"kind":"key","key":"s","mods":["ctrl","shift"]}`},
		{InputEvent{Kind: "key", Key: "tab", Mods: ModMeta | ModAlt}, `{"kind":"key","key":"tab","mods":["alt","meta"]}`},
	} {
		b, err := json.Marshal(c.ev)
		if err != nil || string(b) != c.wire {
			t.Errorf("%+v is %s (%v), want %s", c.ev, b, err, c.wire)
		}
		var back InputEvent
		if err := json.Unmarshal([]byte(c.wire), &back); err != nil || back != c.ev {
			t.Errorf("%s reads %+v (%v)", c.wire, back, err)
		}
	}
	for _, mods := range []string{`["hyper"]`, `["ctrl","fn"]`, `["Ctrl"]`, `"ctrl"`, `3`, `[1]`} {
		var ev InputEvent
		if err := json.Unmarshal([]byte(`{"kind":"key","key":"s","mods":`+mods+`}`), &ev); err == nil {
			t.Errorf("mods %s read as %+v", mods, ev)
		}
	}
	for _, mods := range []string{`[]`, `null`} {
		ev := InputEvent{Mods: ModAlt} // read into an event that had some
		if err := json.Unmarshal([]byte(`{"mods":`+mods+`}`), &ev); err != nil || ev.Mods != 0 {
			t.Errorf("mods %s: %+v %v", mods, ev, err)
		}
	}
}

func TestLegalKeys(t *testing.T) {
	key := func(k, action string, mods KeyMods) InputEvent {
		return InputEvent{Kind: "key", Key: k, Action: action, Mods: mods}
	}
	var legal, refused []InputEvent
	for _, k := range NamedKeys() {
		legal = append(legal, key(k, "", 0), key(k, "click", 0))
		held := []InputEvent{key(k, "down", 0), key(k, "up", 0)}
		if k == "meta" || k == "printscreen" {
			refused = append(refused, held...)
		} else {
			legal = append(legal, held...)
		}
		if k == "meta" {
			refused = append(refused, key(k, "", ModCtrl), key(k, "", ModMeta))
		} else {
			legal = append(legal, key(k, "", ModShift), key(k, "", ModCtrl|ModAlt|ModShift|ModMeta))
		}
		// A shortcut goes whole, so its modifiers are never left down.
		refused = append(refused, key(k, "down", ModCtrl), key(k, "up", ModShift), key(k, "scroll", 0))
	}
	for _, k := range ShortcutKeys() {
		legal = append(legal, key(k, "", ModCtrl), key(k, "", ModAlt), key(k, "", ModMeta), key(k, "", ModCtrl|ModShift))
		refused = append(refused, key(k, "", 0), key(k, "", ModShift), key(k, "down", 0), key(k, "down", ModCtrl), key(k, "up", ModCtrl))
	}
	for _, k := range []string{"A", "Enter", "esc", "f13", "f0", "capslock", "ctrl", "ab", "\u00e9", " ", "+", "10"} {
		refused = append(refused, key(k, "", 0), key(k, "", ModCtrl))
	}
	legal = append(legal, InputEvent{Kind: "key", Text: "h\u00e9"}, InputEvent{Kind: "key", Text: "a", Action: "down"}, InputEvent{Kind: "key", Text: "a", Action: "up"})
	refused = append(refused,
		InputEvent{Kind: "key"},
		InputEvent{Kind: "key", Key: "enter", Text: "a"},
		InputEvent{Kind: "key", Text: "a", Mods: ModCtrl}, // typed as an a by a host that knows no mods
		InputEvent{Kind: "key", Text: "a", Action: "move"},
		InputEvent{Kind: "key", Key: "s", Mods: 1 << 4},
		InputEvent{Kind: "key", Key: "s", Mods: ModCtrl | 1<<7},
		InputEvent{Kind: "nav", Key: "home"},
		InputEvent{Kind: "pointer", Action: "down"})
	for _, ev := range legal {
		if err := CheckKey(ev); err != nil {
			t.Errorf("%+v: %v", ev, err)
		}
	}
	for _, ev := range refused {
		if err := CheckKey(ev); !errors.Is(err, ErrInputRefused) {
			t.Errorf("%+v: %v, want a refusal", ev, err)
		}
	}
}

// The session of a viewer that controls a host which takes inputs.
func controlledKeys(t *testing.T, inputs ...string) (*Viewer, *Mux, ControlStatus, *HostControl, chan InputEvent) {
	t.Helper()
	client, host := pipe(t)
	t.Cleanup(func() { client.Close(); host.Close() })
	hc, vc := NewHostControl(nil), NewViewerControl(nil)
	hc.SetInputs(inputs)
	v := ConnectViewerWithOptions(client, ViewerOptions{Control: vc})
	got := make(chan InputEvent, 64)
	h := ServeHostWithOptions(host, &authorizationCapturer{}, injectorFunc(func(ev InputEvent) error { got <- ev; return nil }), 8, HostOptions{Control: hc, NegotiateControl: true})
	t.Cleanup(h.Stop)
	waitControl(t, vc, "available")
	if err := vc.Request(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return hc.Snapshot().State == "pending" })
	st := hc.Snapshot()
	if err := hc.Decide(st.Session, st.Request, true); err != nil {
		t.Fatal(err)
	}
	return v, client, waitControl(t, vc, "allowed"), hc, got
}

type injectorFunc func(InputEvent) error

func (f injectorFunc) Inject(ev InputEvent) error { return f(ev) }

func bare(ev InputEvent) InputEvent {
	ev.ControlSession, ev.ControlRequest, ev.Clock = "", "", 0
	return ev
}

var newKeyEvents = []InputEvent{
	{Kind: "key", Key: "left", Action: "down"},
	{Kind: "key", Key: "left", Action: "up"},
	{Kind: "key", Key: "delete"},
	{Kind: "key", Key: "s", Mods: ModCtrl},
	{Kind: "key", Key: "enter", Mods: ModAlt},
}

func TestKeysReachAHostThatTakesThem(t *testing.T) {
	v, client, grant, hc, got := controlledKeys(t, "touch", "text", "keys")
	if want := []string{"touch", "text", "keys"}; !reflect.DeepEqual(grant.Inputs, want) {
		t.Fatalf("the viewer hears of %v", grant.Inputs)
	}
	next := func() InputEvent {
		t.Helper()
		select {
		case ev := <-got:
			return bare(ev)
		case <-time.After(2 * time.Second):
			t.Fatal("nothing arrived")
			return InputEvent{}
		}
	}
	for _, ev := range newKeyEvents {
		if err := v.SendInputFor(grant, ev); err != nil {
			t.Fatalf("%+v: %v", ev, err)
		}
		if in := next(); in != ev {
			t.Fatalf("sent %+v, got %+v", ev, in)
		}
	}
	// What no viewer of ours sends is refused by the viewer, and by the host
	// when it comes all the same.
	last := InputEvent{Kind: "key", Text: "last"}
	for _, ev := range []InputEvent{
		{Kind: "key", Key: "hyper"},
		{Kind: "key", Key: "s"},
		{Kind: "key", Key: "tab", Action: "down", Mods: ModAlt},
		{Kind: "key", Text: "a", Mods: ModCtrl},
		{Kind: "pointer", Action: "click", Button: "left", Mods: ModCtrl},
		{Kind: "nav", Key: "home", Mods: ModAlt},
	} {
		if v.SendInputFor(grant, ev) == nil || v.SendInput(ev) == nil {
			t.Errorf("the viewer sent %+v", ev)
		}
		ev.ControlSession, ev.ControlRequest = grant.Session, grant.Request
		if err := client.SendJSON(StreamInput, PriInteractive, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.SendJSON(StreamInput, PriInteractive, json.RawMessage(`{"kind":"key","key":"s","mods":["ctrl","fn"],"control_session":"`+grant.Session+`","control_request":"`+grant.Request+`"}`)); err != nil {
		t.Fatal(err)
	}
	if err := v.SendInputFor(grant, last); err != nil {
		t.Fatal(err)
	}
	if in := next(); in != last {
		t.Fatalf("a refused key arrived: %+v", in)
	}
	// And without a grant none does.
	if err := hc.Revoke(grant.Session, grant.Request); err != nil {
		t.Fatal(err)
	}
	ev := newKeyEvents[3]
	ev.ControlSession, ev.ControlRequest = grant.Session, grant.Request
	if hc.InputAllowed(ev) {
		t.Fatal("the host took a shortcut without control")
	}
	waitControl(t, v.control, "revoked")
	if v.SendInputFor(grant, ev) == nil {
		t.Fatal("the viewer sent a shortcut without control")
	}
}

// Phones, and every host so far, do not declare keys: a plain Enter for
// Ctrl+Enter, or a key they do not know, never reaches them.
func TestHostWithoutKeysGetsNone(t *testing.T) {
	for _, inputs := range [][]string{nil, {"touch", "nav", "text"}, {"touch", "text"}} {
		v, _, grant, hc, _ := controlledKeys(t, inputs...)
		for _, ev := range newKeyEvents {
			if v.SendInputFor(grant, ev) == nil {
				t.Errorf("%v: the viewer sent %+v", inputs, ev)
			}
			ev.ControlSession, ev.ControlRequest = grant.Session, grant.Request
			if hc.InputAllowed(ev) {
				t.Errorf("%v: the host took %+v", inputs, ev)
			}
		}
		for _, ev := range []InputEvent{
			{Kind: "key", Key: "enter"}, {Kind: "key", Key: "backspace"}, {Kind: "key", Key: "enter", Action: "down"},
			{Kind: "key", Text: "a"}, {Kind: "key", Text: "a", Action: "down"}, {Kind: "nav", Key: "home"},
			{Kind: "pointer", Action: "down", Button: "left", X: 1, Y: 1, ID: 2, FW: 10, FH: 10},
		} {
			if err := v.SendInputFor(grant, ev); err != nil {
				t.Errorf("%v: %+v: %v", inputs, ev, err)
			}
			ev.ControlSession, ev.ControlRequest = grant.Session, grant.Request
			if !hc.InputAllowed(ev) {
				t.Errorf("%v: the host refused %+v, which it took before", inputs, ev)
			}
		}
	}
}

func TestPointerScopeRefusesEveryKey(t *testing.T) {
	for _, ev := range append(slices.Clone(newKeyEvents), InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 1, Y: 1, Mods: ModCtrl}) {
		if pointerScopeInput(ev) {
			t.Errorf("accepted %+v", ev)
		}
	}
}

// Viewers and hosts of 0.10.0 and 0.11.0 read what is sent now as they read
// it then. Both have the same InputEvent.
func TestReleasedVersionsReadTheNewEvents(t *testing.T) {
	b, _ := json.Marshal(controlMessage{Kind: controlKind, Session: "s", State: "allowed", Inputs: []string{"touch", "text", "keys"}})
	var status compat0100.ControlMessage
	if err := json.Unmarshal(b, &status); err != nil || status != (compat0100.ControlMessage{Kind: controlKind, Session: "s", State: "allowed"}) {
		t.Errorf("a status reads %+v: %v", status, err)
	}
	for _, c := range []struct {
		ev   InputEvent
		want compat0100.InputEvent
	}{
		{InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 3, Y: 4, Clock: 12345}, compat0100.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: 3, Y: 4}},
		{InputEvent{Kind: "pointer", Action: "scroll", DY: -1, Clock: 1}, compat0100.InputEvent{Kind: "pointer", Action: "scroll", DY: -1}},
		{InputEvent{Kind: "key", Text: "a", Clock: 9}, compat0100.InputEvent{Kind: "key", Text: "a"}},
		// Not sent to them, and nothing they would type.
		{InputEvent{Kind: "key", Key: "s", Mods: ModCtrl}, compat0100.InputEvent{Kind: "key"}},
	} {
		b, err := json.Marshal(c.ev)
		if err != nil {
			t.Fatal(err)
		}
		var old compat0100.InputEvent
		if err := json.Unmarshal(b, &old); err != nil || old != c.want {
			t.Errorf("%s reads %+v (%v), want %+v", b, old, err, c.want)
		}
	}
}

// The viewer says when it sent each event, by its own clock, whatever the
// application put there.
func TestViewerStampsInput(t *testing.T) {
	v, client, grant, _, got := controlledKeys(t, "touch", "text")
	at := func() int64 {
		t.Helper()
		select {
		case ev := <-got:
			return ev.Clock
		case <-time.After(2 * time.Second):
			t.Fatal("nothing arrived")
			return 0
		}
	}
	ev := InputEvent{Kind: "pointer", Action: "move", X: 1, Y: 1, Clock: 1 << 60}
	if err := v.SendInput(ev); err != nil {
		t.Fatal(err)
	}
	first := at()
	time.Sleep(60 * time.Millisecond)
	if err := v.SendInputFor(grant, ev); err != nil {
		t.Fatal(err)
	}
	second := at()
	if first < 1 || first > 5000 || second-first < 50 || second-first > 5000 {
		t.Errorf("sent 60 ms apart, stamped %d and %d", first, second)
	}
	// One without a time is an older viewer's, and is taken as before.
	ev.Clock, ev.ControlSession, ev.ControlRequest = 0, grant.Session, grant.Request
	if err := client.SendJSON(StreamInput, PriInteractive, ev); err != nil {
		t.Fatal(err)
	}
	if n := at(); n != 0 {
		t.Errorf("stamped %d on the way", n)
	}
	for _, ev := range []InputEvent{{Kind: "pointer", Action: "move", X: 1, Y: 1}, {Kind: "pointer", Action: "click", Button: "left"}, {Kind: "pointer", Action: "scroll", DY: 1}} {
		if ev.Clock = 77; !pointerScopeInput(ev) {
			t.Errorf("pointer permission refuses %+v for its time", ev)
		}
	}
}

func TestHeldKeys(t *testing.T) {
	var h HeldKeys
	down := func(k string) InputEvent { return InputEvent{Kind: "key", Key: k, Action: "down"} }
	up := func(k string) InputEvent { return InputEvent{Kind: "key", Key: k, Action: "up"} }
	silent := func(now time.Duration, want ...InputEvent) {
		t.Helper()
		if got := h.Silent(now); !slices.Equal(got, want) {
			t.Errorf("at %v silent: %+v, want %+v", now, got, want)
		}
	}
	note := func(ev InputEvent, now time.Duration) {
		t.Helper()
		if err := h.Note(ev, now); err != nil {
			t.Fatal(err)
		}
	}
	silent(time.Hour)
	note(down("left"), time.Second)
	note(InputEvent{Kind: "pointer", Action: "down"}, 0) // none of its business
	silent(time.Second + KeySilence - 1)
	note(down("left"), 2*time.Second) // it repeats
	silent(time.Second + KeySilence)
	silent(2*time.Second+KeySilence, up("left"))
	silent(time.Hour) // told once

	note(down("left"), 0)
	note(up("left"), 1)
	if err := h.Note(up("left"), 2); !errors.Is(err, ErrInputRefused) {
		t.Errorf("a key that this viewer does not hold is let go: %v", err)
	}
	note(down("up"), 0)
	note(InputEvent{Kind: "key", Key: "up", Mods: ModCtrl}, 1) // a press lifts it too
	note(down("end"), 0)
	h.Forget()
	silent(time.Hour)

	// Each by itself, text as well as names.
	note(down("left"), 0)
	note(InputEvent{Kind: "key", Text: "a", Action: "down", Clock: 5, ControlSession: "s"}, time.Second)
	silent(KeySilence, up("left"))
	silent(time.Hour, InputEvent{Kind: "key", Text: "a", Action: "up"})

	// A viewer cannot make a host keep more than so many.
	for i := range MaxHeldKeys {
		note(InputEvent{Kind: "key", Text: strings.Repeat("x", i+1), Action: "down"}, 0)
	}
	if err := h.Note(down("left"), 0); !errors.Is(err, ErrInputRefused) {
		t.Errorf("one key too many: %v", err)
	}
	note(InputEvent{Kind: "key", Text: "x", Action: "down"}, 0) // it is held already
	if n := len(h.Silent(time.Hour)); n != MaxHeldKeys {
		t.Errorf("%d keys held, want %d", n, MaxHeldKeys)
	}
}
