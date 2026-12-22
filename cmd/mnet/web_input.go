package main

import (
	"unicode/utf16"
	"unicode/utf8"

	"fintex.au/mnet/internal/session"
)

// webAbilities is what the page may send under the present grant. The server
// works it out from what the device declared, tells the page, and checks every
// event against it.
type webAbilities struct {
	// Press is how a button goes: "live" as it goes down, moves and lifts;
	// "click" as whole clicks, and live once it drags; "only" as clicks.
	Press string `json:"press"`
	// Cancel: the device can let go of a press without a click.
	Cancel bool `json:"cancel,omitempty"`
	Right  bool `json:"right,omitempty"` // the right and middle buttons too
	Hover  bool `json:"hover,omitempty"` // moves with no button held
	Size   bool `json:"size,omitempty"`  // events say the size of the picture
	// Wheel is the scroll direction of a wheel turned towards the person: 1
	// on a computer, where it scrolls down, and -1 on a phone, whose fixed
	// swipe moves the content the other way. WheelAt: scrolls say where.
	Wheel   int  `json:"wheel,omitempty"`
	WheelAt bool `json:"wheelAt,omitempty"`
	Steps   int  `json:"steps,omitempty"` // most notches in one scroll
	Every   int  `json:"every,omitempty"` // least time between scrolls, ms
	Text    bool `json:"text,omitempty"`  // typing
	Keys    bool `json:"keys,omitempty"`  // Enter and Backspace by name, not as characters
	Tab     bool `json:"tab,omitempty"`
	Nav     bool `json:"nav,omitempty"` // Back, Home, Recents and Notifications
	// Shortcuts: the whole keyboard, and modifiers with the mouse
	// (session.ControlInputKeys).
	Shortcuts bool `json:"shortcuts,omitempty"`
}

// webSwipe is a little longer than a phone takes over one scroll, which the
// next one would cut short.
const webSwipe = 320

// webTextMost is the most text one event types, in UTF-16 units, as phones
// count it.
const webTextMost = 1000

// webAbilitiesFor is nil unless control is allowed.
func webAbilitiesFor(st session.ControlStatus) *webAbilities {
	if st.State != "allowed" {
		return nil
	}
	if st.Scope == session.ControlScopePointer || st.PointerV1 && len(st.Inputs) == 0 {
		// The pointer alone. The second is an attended Linux computer of Mnet
		// 0.11 or older, which allows everything and says nothing of what it
		// takes. An event it cannot do ends the session there: a character that
		// its keyboard layout lacks, or the release of a button that it let go
		// of itself. So it gets nothing that can stay held, and only one thing
		// that can still end the session: a click or a wheel step while the
		// person there holds that same button down.
		return &webAbilities{Press: "only", Right: true, Hover: true, Wheel: 1, Steps: 1}
	}
	var touch, nav, text, keys bool
	for _, in := range st.Inputs {
		touch = touch || in == session.ControlInputTouch
		nav = nav || in == session.ControlInputNav
		text = text || in == session.ControlInputText
		keys = keys || in == session.ControlInputKeys
	}
	can := &webAbilities{Press: "click", WheelAt: true, Text: text, Keys: text || keys, Nav: nav, Shortcuts: keys}
	if touch {
		can.Press, can.Cancel, can.Size = "live", true, true
	}
	if nav || len(st.Inputs) == 0 {
		// A phone. One that declares nothing is Mnet 0.11 or older, which takes
		// whole clicks and scrolls; a press that is held or dragged goes as it
		// is, for any other host that knows it.
		can.Wheel, can.Steps, can.Every = -1, 1, webSwipe
		return can
	}
	// Only a phone has those four buttons: this is a computer, with a mouse.
	can.Right, can.Hover, can.Size, can.Wheel, can.Steps, can.Tab = true, true, true, 1, 10, text
	return can
}

// webInput is one event as the page says it. Only these fields are read: the
// page never names a grant.
type webInput struct {
	Kind   string `json:"kind"`
	Action string `json:"action"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Button string `json:"button"`
	DX     int    `json:"dx"`
	DY     int    `json:"dy"`
	Text   string `json:"text"`
	Key    string `json:"key"`
	// Mods are for keys and for a pointer's down, click and scroll. Repeat is for
	// keys: a repeat may be dropped, as a move may.
	Mods   session.KeyMods `json:"mods"`
	Repeat bool            `json:"repeat"`
	FW     int             `json:"fw"`
	FH     int             `json:"fh"`
}

// late reports whether the event is worth nothing once it is late: the next
// one says as much.
func (in webInput) late() bool { return in.Action == "move" || in.Repeat }

// event is the input to send, if can allows it.
func (in webInput) event(can *webAbilities) (session.InputEvent, bool) {
	none := session.InputEvent{}
	if can == nil {
		return none, false
	}
	switch in.Kind {
	case "nav":
		switch in.Key {
		case "back", "home", "recents", "notifications":
			return session.InputEvent{Kind: "nav", Key: in.Key}, can.Nav
		}
	case "key":
		ev := session.InputEvent{Kind: "key", Key: in.Key, Text: in.Text, Action: in.Action, Mods: in.Mods}
		whole := in.Action == "" && in.Mods == 0
		switch {
		case session.CheckKey(ev) != nil:
			return none, false
		case in.Text != "":
			return ev, can.Text && whole && utf8.ValidString(in.Text) && len(utf16.Encode([]rune(in.Text))) <= webTextMost
		}
		return ev, can.Shortcuts || can.Keys && whole && (in.Key == "enter" || in.Key == "backspace")
	case "pointer":
		return in.pointer(can)
	}
	return none, false
}

func (in webInput) pointer(can *webAbilities) (session.InputEvent, bool) {
	ev := session.InputEvent{Kind: "pointer", Action: in.Action, X: in.X, Y: in.Y, Button: in.Button, Mods: in.Mods}
	if in.Mods != 0 && !can.Shortcuts || session.CheckMods(ev) != nil {
		return ev, false
	}
	if can.Size {
		ev.FW, ev.FH = in.FW, in.FH
		if in.FW < 1 || in.FH < 1 || in.X >= in.FW || in.Y >= in.FH {
			return ev, false
		}
	}
	if in.X < 0 || in.Y < 0 {
		return ev, false
	}
	switch in.Button {
	case "left":
	case "right", "middle":
		if !can.Right {
			return ev, false
		}
	case "":
		if in.Action != "move" && in.Action != "scroll" {
			return ev, false
		}
	default:
		return ev, false
	}
	switch in.Action {
	case "click":
		return ev, can.Press != "live"
	case "down", "up":
		return ev, can.Press != "only"
	case "cancel":
		return ev, can.Cancel
	case "move":
		if in.Button == "" {
			return ev, can.Hover
		}
		return ev, can.Press != "only"
	case "scroll":
		ev.Button, ev.DX, ev.DY = "", in.DX, in.DY
		if !can.WheelAt {
			ev.X, ev.Y = 0, 0
		}
		steps := func(n int) bool { return n >= -can.Steps && n <= can.Steps }
		return ev, can.Wheel != 0 && (in.DX != 0 || in.DY != 0) && steps(in.DX) && steps(in.DY) && (in.DX == 0 || can.Steps > 1)
	}
	return ev, false
}

// release is the event that lets go of what down pressed, a button or a key.
// A button's modifiers go with it, without being named.
func (can *webAbilities) release(down session.InputEvent) session.InputEvent {
	down.Action, down.Mods = "up", 0
	if can.Cancel && down.Button == "left" {
		down.Action = "cancel"
	}
	return down
}
