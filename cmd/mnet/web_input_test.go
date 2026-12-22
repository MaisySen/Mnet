package main

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"fintex.au/mnet/internal/session"
)

// The page's own rules for the pointer, the wheel and keys, in Node.
func TestWebPageInput(t *testing.T) { webNodeTest(t, "web/input.test.mjs") }

// What the page does with units, stills and a decoder that fails.
func TestWebPageScreen(t *testing.T) { webNodeTest(t, "web/screen.test.mjs") }

func webNodeTest(t *testing.T, file string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is not installed")
	}
	if out, err := exec.Command(node, "--test", file).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func webAllowed(scope string, inputs ...string) session.ControlStatus {
	return session.ControlStatus{State: "allowed", Scope: scope, Inputs: inputs}
}

func TestWebAbilitiesFollowTheHost(t *testing.T) {
	phone := webAllowed("", "touch", "nav", "text")
	computer := webAllowed("", "touch", "text")
	for _, c := range []struct {
		name string
		st   session.ControlStatus
		want webAbilities
	}{
		{"phone", phone, webAbilities{Press: "live", Cancel: true, Size: true, Wheel: -1, WheelAt: true, Steps: 1, Every: 320, Text: true, Keys: true, Nav: true}},
		{"phone without typing", webAllowed("", "touch", "nav"), webAbilities{Press: "live", Cancel: true, Size: true, Wheel: -1, WheelAt: true, Steps: 1, Every: 320, Nav: true}},
		{"computer that says what it takes", computer, webAbilities{Press: "live", Cancel: true, Right: true, Hover: true, Size: true, Wheel: 1, WheelAt: true, Steps: 10, Text: true, Keys: true, Tab: true}},
		{"computer with a mouse only", webAllowed("", "touch"), webAbilities{Press: "live", Cancel: true, Right: true, Hover: true, Size: true, Wheel: 1, WheelAt: true, Steps: 10}},
		{"phone of 0.11, which says nothing", webAllowed(""), webAbilities{Press: "click", Wheel: -1, WheelAt: true, Steps: 1, Every: 320}},
		{"pointer permission", webAllowed(session.ControlScopePointer), webAbilities{Press: "only", Right: true, Hover: true, Wheel: 1, Steps: 1}},
	} {
		if got := webAbilitiesFor(c.st); got == nil || *got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
	for _, state := range []string{"unavailable", "available", "pending", "paused", "declined", "revoked", ""} {
		st := phone
		st.State = state
		if got := webAbilitiesFor(st); got != nil {
			t.Errorf("%q offers %+v", state, got)
		}
	}
}

// Only what the device said it takes goes on, whatever the page sends.
func TestWebInputIsCheckedAgainstTheHost(t *testing.T) {
	phone := webAbilitiesFor(webAllowed("", "touch", "nav", "text"))
	computer := webAbilitiesFor(webAllowed("", "touch", "text"))
	scoped := webAbilitiesFor(webAllowed(session.ControlScopePointer))
	read := func(raw string) webInput {
		var in webInput
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			t.Fatal(err)
		}
		return in
	}
	for _, c := range []struct {
		can  *webAbilities
		raw  string
		want session.InputEvent
	}{
		{phone, `{"kind":"pointer","action":"down","x":3,"y":4,"button":"left","fw":10,"fh":20}`, session.InputEvent{Kind: "pointer", Action: "down", X: 3, Y: 4, Button: "left", FW: 10, FH: 20}},
		{phone, `{"kind":"pointer","action":"cancel","x":3,"y":4,"button":"left","fw":10,"fh":20}`, session.InputEvent{Kind: "pointer", Action: "cancel", X: 3, Y: 4, Button: "left", FW: 10, FH: 20}},
		{phone, `{"kind":"nav","key":"recents"}`, session.InputEvent{Kind: "nav", Key: "recents"}},
		{phone, `{"kind":"key","key":"enter"}`, session.InputEvent{Kind: "key", Key: "enter"}},
		{computer, `{"kind":"key","text":"h\u00e9 \ud83d\ude00\t"}`, session.InputEvent{Kind: "key", Text: "h\u00e9 \U0001F600\t"}},
		{computer, `{"kind":"pointer","action":"scroll","x":1,"y":2,"dy":-3,"dx":1,"fw":10,"fh":20}`, session.InputEvent{Kind: "pointer", Action: "scroll", X: 1, Y: 2, DX: 1, DY: -3, FW: 10, FH: 20}},
		{scoped, `{"kind":"pointer","action":"click","x":1,"y":2,"button":"right"}`, session.InputEvent{Kind: "pointer", Action: "click", X: 1, Y: 2, Button: "right"}},
	} {
		got, ok := read(c.raw).event(c.can)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v, want %+v", c.raw, got, ok, c.want)
		}
	}
	// The page cannot name a grant: the server binds each event itself.
	got, ok := read(`{"kind":"key","text":"a","control_session":"x","control_request":"y","id":7}`).event(computer)
	if !ok || got.ControlSession != "" || got.ControlRequest != "" || got.ID != 0 {
		t.Errorf("the page chose more than it may: %+v", got)
	}
	for _, c := range []struct {
		can *webAbilities
		raw string
	}{
		{nil, `{"kind":"key","text":"a"}`},
		{phone, `{"kind":"pointer","action":"down","button":"right","fw":10,"fh":20}`},
		{phone, `{"kind":"pointer","action":"down","button":"thumb","fw":10,"fh":20}`},
		{phone, `{"kind":"pointer","action":"down","x":-1,"button":"left","fw":10,"fh":20}`},
		{phone, `{"kind":"pointer","action":"down","x":10,"button":"left","fw":10,"fh":20}`},
		{phone, `{"kind":"pointer","action":"fly","button":"left"}`},
		{phone, `{"kind":"nav","key":"power"}`},
		{phone, `{"kind":"key","key":"escape"}`},
		{phone, `{"kind":"key"}`},
		{phone, `{"kind":"key","text":"a","key":"enter"}`},
		{phone, `{"kind":"key","text":"` + strings.Repeat("a", 1001) + `"}`},
		{phone, `{"kind":"shell","text":"a"}`},
		{computer, `{"kind":"nav","key":"back"}`},
		{computer, `{"kind":"pointer","action":"scroll","dy":11}`},
		{computer, `{"kind":"pointer","action":"scroll"}`},
		{scoped, `{"kind":"key","text":"a"}`},
		{scoped, `{"kind":"pointer","action":"down","button":"left"}`},
	} {
		if got, ok := read(c.raw).event(c.can); ok {
			t.Errorf("%s went on as %+v", c.raw, got)
		}
	}
}

func TestWebReleaseLetsGoOfWhatIsHeld(t *testing.T) {
	phone := webAbilitiesFor(webAllowed("", "touch", "nav", "text"))
	computer := webAbilitiesFor(webAllowed("", "touch", "text"))
	plain := webAbilitiesFor(webAllowed(""))
	down := session.InputEvent{Kind: "pointer", Action: "down", X: 5, Y: 6, Button: "left", FW: 10, FH: 20}
	right := down
	right.Button = "right"
	for _, c := range []struct {
		can  *webAbilities
		held session.InputEvent
		want string
	}{{phone, down, "cancel"}, {computer, down, "cancel"}, {computer, right, "up"}, {plain, down, "up"}} {
		got := c.can.release(c.held)
		want := c.held
		want.Action = c.want
		if !reflect.DeepEqual(got, want) {
			t.Errorf("held %+v: %+v, want %s", c.held, got, c.want)
		}
	}
}
