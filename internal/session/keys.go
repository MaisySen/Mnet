package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ControlInputKeys is a computer's whole keyboard: every key of NamedKeys,
// held as well as pressed, shortcuts, and modifiers held while the mouse does
// something. CheckKey and CheckMods say which events that is. A host that does
// not declare it gets text, Enter and Backspace, and no modifiers.
const ControlInputKeys = "keys"

// KeyMods are the modifiers of a shortcut. They travel as a list of names,
// and a name that is not known makes the whole event unreadable.
type KeyMods uint8

const (
	ModCtrl KeyMods = 1 << iota
	ModAlt
	ModShift
	ModMeta // the Windows, Super or Cmd key
)

// modNames is in the order in which they are pressed.
var modNames = [...]string{"ctrl", "alt", "shift", "meta"}

// All lists the modifiers one by one, in the order in which a host presses
// them. It lets them go in the opposite one.
func (m KeyMods) All() []KeyMods {
	var out []KeyMods
	for i := range modNames {
		if one := KeyMods(1 << i); m&one != 0 {
			out = append(out, one)
		}
	}
	return out
}

func (m KeyMods) names() []string {
	out := []string{}
	for i, name := range modNames {
		if m&(1<<i) != 0 {
			out = append(out, name)
		}
	}
	return out
}

func (m KeyMods) String() string { return strings.Join(m.names(), "+") }

func (m KeyMods) MarshalJSON() ([]byte, error) { return json.Marshal(m.names()) }

func (m *KeyMods) UnmarshalJSON(b []byte) error {
	var names []string
	if err := json.Unmarshal(b, &names); err != nil {
		return err
	}
	*m = 0
	for _, name := range names {
		i := slices.Index(modNames[:], name)
		if i < 0 {
			return fmt.Errorf("session: unknown modifier %q", name)
		}
		*m |= 1 << i
	}
	return nil
}

// The keys an event may name. This is the only place that lists them: hosts
// map these names, and their tests go over NamedKeys and ShortcutKeys.
var (
	namedKeys = strings.Fields("enter backspace tab escape insert delete home end pageup pagedown up down left right " +
		"f1 f2 f3 f4 f5 f6 f7 f8 f9 f10 f11 f12 printscreen meta")
	shortcutKeys = strings.Fields("a b c d e f g h i j k l m n o p q r s t u v w x y z 0 1 2 3 4 5 6 7 8 9 space " +
		"plus minus equals comma period slash backslash semicolon quote bracketleft bracketright backquote")
	keySigns = map[string]rune{
		"plus": '+', "minus": '-', "equals": '=', "comma": ',', "period": '.', "slash": '/', "backslash": '\\',
		"semicolon": ';', "quote": '\'', "bracketleft": '[', "bracketright": ']', "backquote": '`',
	}
)

// NamedKeys are the keys that go by name whether or not modifiers are down.
// "meta" is the Windows, Super or Cmd key pressed by itself.
func NamedKeys() []string { return slices.Clone(namedKeys) }

// ShortcutKeys are the keys that go by name only with Ctrl, Alt or Meta.
// Without one of them they are text.
func ShortcutKeys() []string { return slices.Clone(shortcutKeys) }

// KeySign is the sign that a key of ShortcutKeys is named after, or 0 for a
// letter, a digit, space and every other key. Where that sign is, and whether
// it takes Shift, depends on the keyboard: the host presses the key that has
// it in the layout of its own computer, with Shift when the layout needs it,
// and refuses a sign that the layout has not. The viewer sends Shift only when
// the person held it on top of what their own keyboard needs.
func KeySign(name string) rune { return keySigns[name] }

// ErrInputRefused is an event that no host applies, or that this one does not.
// Nothing of it was pressed, so there is nothing to let go.
var ErrInputRefused = errors.New("input refused")

func refused(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInputRefused, fmt.Sprintf(format, a...))
}

// CheckKey reports whether an event of kind "key" is one a host that declares
// ControlInputKeys applies:
//   - It has a Text or a Key, never both and never neither. Text has no Mods.
//   - Action "" presses and lets go again, with the modifiers around it.
//     ("click" is the same, for older viewers.)
//   - Action "down" holds a key and "up" lets it go. Only a key without
//     modifiers can be held, and neither meta nor printscreen. A "down" of a
//     named key that is held already is its repeat: the viewer decides when
//     keys repeat, not the host.
//   - A key of ShortcutKeys needs Ctrl, Alt or Meta. Meta itself goes alone.
//   - It has no field of a pointer event: no point, button, finger or size of
//     a picture.
//
// Anything else is refused with ErrInputRefused, never guessed.
func CheckKey(ev InputEvent) error {
	held := ev.Action == "down" || ev.Action == "up"
	named := slices.Contains(namedKeys, ev.Key)
	switch {
	case ev.Kind != "key":
		return refused("a %q event is no key", ev.Kind)
	case ev.X != 0 || ev.Y != 0 || ev.Button != "" || ev.DX != 0 || ev.DY != 0 || ev.ID != 0 || ev.FW != 0 || ev.FH != 0:
		return refused("a key event has no pointer")
	case !held && ev.Action != "" && ev.Action != "click":
		return refused("unknown key action %q", ev.Action)
	case (ev.Text == "") == (ev.Key == ""):
		return refused("a key event has either text or a key")
	case ev.Mods>>len(modNames) != 0:
		return refused("unknown modifiers")
	case ev.Key == "":
		if ev.Mods != 0 {
			return refused("text with modifiers")
		}
	case !named && !slices.Contains(shortcutKeys, ev.Key):
		return refused("unknown key %q", ev.Key)
	case !named && ev.Mods&(ModCtrl|ModAlt|ModMeta) == 0:
		return refused("%q without Ctrl, Alt or Meta is text", ev.Key)
	case held && (ev.Mods != 0 || ev.Key == "meta" || ev.Key == "printscreen"):
		return refused("%q cannot be held", ev.Key)
	case ev.Key == "meta" && ev.Mods != 0:
		return refused("meta goes alone")
	}
	return nil
}

// CheckMods reports whether the modifiers of an event that is no key are ones
// a host that declares ControlInputKeys applies. They go with a pointer's
// "click" and "scroll", which the host presses them around, and with its
// "down": they stay down until that button is let go, in whatever way. A
// "move" and an "up" have none, and Meta never goes with the mouse.
func CheckMods(ev InputEvent) error {
	switch {
	case ev.Mods == 0:
		return nil
	case ev.Kind != "pointer" || ev.Action != "down" && ev.Action != "click" && ev.Action != "scroll":
		return refused("%s %s with modifiers", ev.Kind, ev.Action)
	case ev.Mods&^(ModCtrl|ModAlt|ModShift) != 0:
		return refused("a pointer goes with Ctrl, Alt and Shift alone")
	}
	return nil
}

// takesInput reports whether a host with a full grant takes ev, given the
// inputs it declares. Hosts that do not declare keys get what they got before
// there were any.
func takesInput(inputs []string, ev InputEvent) bool {
	keys := slices.Contains(inputs, ControlInputKeys)
	switch {
	case ev.Kind != "key":
		return ev.Mods == 0 || keys && CheckMods(ev) == nil
	case ev.Mods == 0 && (ev.Key == "" || ev.Key == "enter" || ev.Key == "backspace"):
		return true
	}
	return keys && CheckKey(ev) == nil
}

const (
	// KeySilence is how long a key may be held without a word of it. A viewer
	// says it again as it repeats. Fingers have as long (fingers.Silence).
	KeySilence = 2 * time.Second
	// MaxHeldKeys is the most keys one viewer may hold down at once.
	MaxHeldKeys = 32
)

// HeldKeys knows which keys one viewer holds down, for a host to let go of
// those that fall silent. The host calls Note, then injects the event, then
// Done if that worked. It holds no clock, and is not safe for concurrent use.
// The zero value is ready.
type HeldKeys struct {
	heard map[InputEvent]time.Duration // by the event that lets go
}

// Note takes in a key event that passed the host's gate, before it is
// applied. After an error, do not apply it: too many keys are held already, or
// the event lets go of one that this viewer does not hold. Someone else may.
// A key counts as held from here on even if pressing it fails, since a part of
// it may be down. So Silent may name a key that is not down, and the injector
// must lift only what it pressed itself.
func (h *HeldKeys) Note(ev InputEvent, now time.Duration) error {
	if ev.Kind != "key" {
		return nil
	}
	up := InputEvent{Kind: "key", Key: ev.Key, Text: ev.Text, Action: "up"}
	_, held := h.heard[up]
	switch {
	case ev.Action != "down":
		if ev.Action == "up" && !held {
			return refused("a key that is not held")
		}
		return nil
	case !held && len(h.heard) >= MaxHeldKeys:
		return refused("more than %d keys held", MaxHeldKeys)
	}
	if h.heard == nil {
		h.heard = map[InputEvent]time.Duration{}
	}
	h.heard[up] = now
	return nil
}

// Done takes in that an event which passed Note was injected without an error.
// Only then is a key that it lifts no longer held: one whose lift was dropped
// or refused on the way is down still, and must fall silent. A whole press
// lifts its key too.
func (h *HeldKeys) Done(ev InputEvent) {
	if ev.Kind == "key" && ev.Action != "down" {
		delete(h.heard, InputEvent{Kind: "key", Key: ev.Key, Text: ev.Text, Action: "up"})
	}
}

// Silent returns the events that let go of the keys of which nothing was
// heard for KeySilence, and forgets those.
func (h *HeldKeys) Silent(now time.Duration) []InputEvent {
	var out []InputEvent
	for up, heard := range h.heard {
		if now-heard >= KeySilence {
			out = append(out, up)
			delete(h.heard, up)
		}
	}
	return out
}

// Forget is for when everything was let go.
func (h *HeldKeys) Forget() { h.heard = nil }
