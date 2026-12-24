package main

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strconv"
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

// The page writes the names of keys itself: every one it can send is known, and
// every key is on the keyboard or in the page's menu.
func TestPageKnowsTheNamesOfKeys(t *testing.T) {
	read := func(name string) string {
		b, err := webFiles.ReadFile("web/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	sent := map[string]bool{}
	_, table, _ := strings.Cut(read("input.js"), "export const KEYS = {")
	table, _, found := strings.Cut(table, "};")
	if !found {
		t.Fatal("input.js has no KEYS")
	}
	for _, m := range regexp.MustCompile(`: '([a-z]+)'`).FindAllStringSubmatch(table, -1) {
		if err := session.CheckKey(session.InputEvent{Kind: "key", Key: m[1], Action: "down"}); err != nil {
			t.Errorf("KEYS: %q: %v", m[1], err)
		}
		sent[m[1]] = true
	}
	for i := 1; i <= 12; i++ { // KEYS makes these with a loop
		sent["f"+strconv.Itoa(i)] = true
	}
	// The signs of shortcuts, each by its own name.
	_, table, _ = strings.Cut(read("input.js"), "const SIGNS = {")
	table, _, _ = strings.Cut(table, "};")
	signs := map[string]rune{}
	for _, m := range regexp.MustCompile(`'(\\?.)': '([a-z]+)'`).FindAllStringSubmatch(table, -1) {
		signs[m[2]] = rune(m[1][len(m[1])-1])
	}
	for _, name := range session.ShortcutKeys() {
		if signs[name] != session.KeySign(name) {
			t.Errorf("SIGNS: %s is %q, want %q", name, signs[name], session.KeySign(name))
		}
	}
	menu := regexp.MustCompile(`data-key="([^"]*)"(?: data-mods="([^"]*)")?>([^<]+)<`).FindAllStringSubmatch(read("index.html"), -1)
	var labels []string
	for _, m := range menu {
		names, _ := json.Marshal(strings.Fields(m[2]))
		var mods session.KeyMods
		if err := json.Unmarshal(names, &mods); err != nil {
			t.Errorf("menu: %q: %v", m[3], err)
		}
		if err := session.CheckKey(session.InputEvent{Kind: "key", Key: m[1], Mods: mods}); err != nil {
			t.Errorf("menu: %q: %v", m[3], err)
		}
		sent[m[1]] = true
		labels = append(labels, m[3])
	}
	if want := []string{"Esc", "Tab", "Alt+Tab", "Windows key", "Ctrl+W", "Ctrl+T", "Ctrl+N", "Alt+F4", "Print Screen"}; !slices.Equal(labels, want) {
		t.Errorf("the menu has %q, want %q", labels, want)
	}
	for _, name := range session.NamedKeys() {
		if !sent[name] {
			t.Errorf("no way to press %q from the page", name)
		}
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
		{"computer with a whole keyboard", webAllowed("", "touch", "text", "keys"), webAbilities{Press: "live", Cancel: true, Right: true, Hover: true, Size: true, Wheel: 1, WheelAt: true, Steps: 10, Text: true, Keys: true, Tab: true, Shortcuts: true}},
		{"computer with keys but no typing", webAllowed("", "touch", "keys"), webAbilities{Press: "live", Cancel: true, Right: true, Hover: true, Size: true, Wheel: 1, WheelAt: true, Steps: 10, Keys: true, Shortcuts: true}},
		{"pointer permission on it", webAllowed(session.ControlScopePointer, "touch", "text", "keys"), webAbilities{Press: "only", Right: true, Hover: true, Wheel: 1, Steps: 1}},
		{"computer with a mouse only", webAllowed("", "touch"), webAbilities{Press: "live", Cancel: true, Right: true, Hover: true, Size: true, Wheel: 1, WheelAt: true, Steps: 10}},
		{"phone of 0.11, which says nothing", webAllowed(""), webAbilities{Press: "click", Wheel: -1, WheelAt: true, Steps: 1, Every: 320}},
		{"attended Linux computer of 0.11, which says nothing either", session.ControlStatus{State: "allowed", PointerV1: true}, webAbilities{Press: "only", Right: true, Hover: true, Wheel: 1, Steps: 1}},
		{"attended Linux computer", session.ControlStatus{State: "allowed", PointerV1: true, Inputs: []string{"touch", "text", "keys"}}, webAbilities{Press: "live", Cancel: true, Right: true, Hover: true, Size: true, Wheel: 1, WheelAt: true, Steps: 10, Text: true, Keys: true, Tab: true, Shortcuts: true}},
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
	whole := webAbilitiesFor(webAllowed("", "touch", "text", "keys"))
	bare := webAbilitiesFor(webAllowed("", "touch", "keys"))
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
		{whole, `{"kind":"key","key":"left","action":"down","repeat":true}`, session.InputEvent{Kind: "key", Key: "left", Action: "down"}},
		{whole, `{"kind":"key","key":"left","action":"up"}`, session.InputEvent{Kind: "key", Key: "left", Action: "up"}},
		{whole, `{"kind":"key","key":"s","mods":["ctrl","shift"]}`, session.InputEvent{Kind: "key", Key: "s", Mods: session.ModCtrl | session.ModShift}},
		{whole, `{"kind":"key","text":"a"}`, session.InputEvent{Kind: "key", Text: "a"}},
		{whole, `{"kind":"key","key":"plus","mods":["ctrl"]}`, session.InputEvent{Kind: "key", Key: "plus", Mods: session.ModCtrl}},
		{whole, `{"kind":"pointer","action":"down","x":1,"y":2,"button":"left","mods":["ctrl"],"fw":10,"fh":20}`, session.InputEvent{Kind: "pointer", Action: "down", X: 1, Y: 2, Button: "left", FW: 10, FH: 20, Mods: session.ModCtrl}},
		{whole, `{"kind":"pointer","action":"scroll","x":1,"y":2,"dy":-1,"mods":["ctrl","alt","shift"],"fw":10,"fh":20}`, session.InputEvent{Kind: "pointer", Action: "scroll", X: 1, Y: 2, DY: -1, FW: 10, FH: 20, Mods: session.ModCtrl | session.ModAlt | session.ModShift}},
		{bare, `{"kind":"key","key":"enter"}`, session.InputEvent{Kind: "key", Key: "enter"}},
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
		{phone, `{"kind":"key","key":"enter","mods":["ctrl"]}`}, // would be a plain Enter there
		{phone, `{"kind":"key","key":"enter","action":"down"}`},
		{computer, `{"kind":"key","key":"left"}`},
		{whole, `{"kind":"key","key":"s"}`},
		{whole, `{"kind":"key","key":"hyper"}`},
		{whole, `{"kind":"key","key":"tab","action":"down","mods":["alt"]}`},
		{whole, `{"kind":"key","text":"a","mods":["ctrl"]}`},
		{whole, `{"kind":"key","text":"a","action":"down"}`},
		{whole, `{"kind":"key","text":"a","key":"enter"}`},
		{whole, `{"kind":"pointer","action":"move","x":1,"y":2,"mods":["ctrl"],"fw":10,"fh":20}`},
		{whole, `{"kind":"pointer","action":"up","x":1,"y":2,"button":"left","mods":["ctrl"],"fw":10,"fh":20}`},
		{whole, `{"kind":"pointer","action":"down","x":1,"y":2,"button":"left","mods":["meta"],"fw":10,"fh":20}`},
		// A plain click there would not be what the person did.
		{computer, `{"kind":"pointer","action":"down","x":1,"y":2,"button":"left","mods":["ctrl"],"fw":10,"fh":20}`},
		{phone, `{"kind":"pointer","action":"scroll","x":1,"y":2,"dy":1,"mods":["shift"],"fw":10,"fh":20}`},
		{scoped, `{"kind":"pointer","action":"click","x":1,"y":2,"button":"left","mods":["shift"]}`},
		{bare, `{"kind":"key","text":"a"}`},
		{scoped, `{"kind":"key","key":"left"}`},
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
	whole := webAbilitiesFor(webAllowed("", "touch", "text", "keys"))
	ctrl, ctrlRight := down, right
	ctrl.Mods, ctrlRight.Mods = session.ModCtrl, session.ModCtrl
	for _, c := range []struct {
		can  *webAbilities
		held session.InputEvent
		want string
	}{{phone, down, "cancel"}, {computer, down, "cancel"}, {computer, right, "up"}, {plain, down, "up"}, {whole, ctrl, "cancel"}, {whole, ctrlRight, "up"}} {
		got := c.can.release(c.held)
		want := c.held
		want.Action, want.Mods = c.want, 0
		if !reflect.DeepEqual(got, want) {
			t.Errorf("held %+v: %+v, want %s", c.held, got, c.want)
		}
	}
}
