//go:build linux

package main

import (
	"errors"
	"math/rand"
	"testing"

	"github.com/jezek/xgb/xproto"
)

var textPlanLayout = map[xproto.Keysym]textStroke{
	'a': {code: 38},
	'b': {code: 56},
	'A': {code: 38, shifted: true},
}

// replayTextPlan types a plan the way the injector does and reads it the way
// a late client does: every key of a wave is translated with the bindings in
// force when the wave ends.
func replayTextPlan(t *testing.T, waves []textWave, held []xproto.Keysym) []xproto.Keysym {
	t.Helper()
	held = append([]xproto.Keysym(nil), held...)
	byCode := map[byte][2]xproto.Keysym{}
	for sym, stroke := range textPlanLayout {
		levels := byCode[stroke.code]
		if stroke.shifted {
			levels[1] = sym
		} else {
			levels[0] = sym
		}
		byCode[stroke.code] = levels
	}
	var got []xproto.Keysym
	for number, wave := range waves {
		bound := map[int]bool{}
		for _, bind := range wave.binds {
			if bind.key < 0 || bind.key >= len(held) {
				t.Fatalf("wave %d binds spare key %d of %d", number, bind.key, len(held))
			}
			if bound[bind.key] {
				t.Fatalf("wave %d binds spare key %d twice", number, bind.key)
			}
			bound[bind.key] = true
			held[bind.key] = bind.sym
		}
		for _, stroke := range wave.strokes {
			if stroke.key >= 0 {
				got = append(got, held[stroke.key])
				continue
			}
			level := 0
			if stroke.shifted {
				level = 1
			}
			got = append(got, byCode[stroke.code][level])
		}
	}
	return got
}

func requireTextPlan(t *testing.T, got, want []xproto.Keysym) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("plan types %d symbols %#x, want %d %#x", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("symbol %d reads as %#x, want %#x (all: %#x)", i, got[i], want[i], got)
		}
	}
}

// Distinct characters outside the layout each get their own spare keycode, so
// no keycode changes meaning while a key typed from it may still be unread.
func TestTextPlanGivesEachDistinctCharacterItsOwnKeycode(t *testing.T) {
	text := x11TextSymbols("aé雪ßAb")
	held := make([]xproto.Keysym, 3)
	waves, err := planText(text, textPlanLayout, held, []int{0, 1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(waves) != 1 || len(waves[0].binds) != 3 {
		t.Fatalf("three out-of-layout characters and three spare keys planned as %d wave(s): %+v", len(waves), waves)
	}
	requireTextPlan(t, replayTextPlan(t, waves, held), text)
}

// A binding the session already holds is typed from as it is, and a repeated
// character does not take a second keycode.
func TestTextPlanReusesBindingsAlreadyHeld(t *testing.T) {
	text := x11TextSymbols("雪é雪é雪")
	held := []xproto.Keysym{keysymForRune('é'), keysymForRune('雪')}
	waves, err := planText(text, textPlanLayout, held, []int{0, 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(waves) != 1 || len(waves[0].binds) != 0 {
		t.Fatalf("held bindings were rebound: %+v", waves)
	}
	requireTextPlan(t, replayTextPlan(t, waves, held), text)
}

// With fewer spare keycodes than distinct characters the text is split into
// waves. Whatever the text, a client that translates each wave only after
// all of it was typed still reads every character.
func TestTextPlanSplitsIntoWavesAClientCanStillRead(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	alphabet := []rune("abAé雪ß→ж語ñ€ü一二三")
	for round := 0; round < 500; round++ {
		keys := 1 + random.Intn(4)
		runes := make([]rune, random.Intn(40))
		for i := range runes {
			runes[i] = alphabet[random.Intn(len(alphabet))]
		}
		text := x11TextSymbols(string(runes))
		held := make([]xproto.Keysym, keys)
		order := random.Perm(keys)
		for key := range held {
			if random.Intn(2) == 0 {
				held[key] = keysymForRune(alphabet[3+key]) // distinct per key
			}
		}
		waves, err := planText(text, textPlanLayout, held, order)
		if err != nil {
			t.Fatalf("%q with %d spare keys: %v", string(runes), keys, err)
		}
		requireTextPlan(t, replayTextPlan(t, waves, held), text)
	}
}

// One event cannot ask for unbounded rebinding: each wave after the first can
// wait for clients, and the injector holds the session's input for that long.
func TestTextPlanBoundsRebindingRounds(t *testing.T) {
	distinct := func(n int) []xproto.Keysym {
		syms := make([]xproto.Keysym, n)
		for i := range syms {
			syms[i] = keysymForRune(rune(0x4e00 + i))
		}
		return syms
	}
	held := make([]xproto.Keysym, 2)
	waves, err := planText(distinct(2*maxTextWaves), textPlanLayout, held, []int{0, 1})
	if err != nil || len(waves) != maxTextWaves {
		t.Fatalf("text at the limit planned as %d waves, error %v", len(waves), err)
	}
	if waves, err = planText(distinct(2*maxTextWaves+1), textPlanLayout, held, []int{0, 1}); !errors.Is(err, errTextTooVaried) || waves != nil {
		t.Fatalf("text past the limit planned as %d waves, error %v", len(waves), err)
	}
	if _, err = planText(distinct(1), textPlanLayout, nil, nil); err == nil {
		t.Fatal("out-of-layout text was planned with no spare keycode")
	}
	if waves, err = planText(x11TextSymbols("abA"), textPlanLayout, nil, nil); err != nil || len(waves) != 1 {
		t.Fatalf("layout text without spare keycodes: %d waves, error %v", len(waves), err)
	}
}
