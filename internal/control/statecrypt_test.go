package control

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// newStateKeyText is a fresh random key in the MNET_STATE_KEY form.
func newStateKeyText(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func mustStateKey(t *testing.T, text string) *stateKey {
	t.Helper()
	k, err := parseStateKey(text)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestStateKeyFormIsStrictAndNeverEchoed(t *testing.T) {
	good := newStateKeyText(t)
	if _, err := parseStateKey(good); err != nil {
		t.Fatalf("valid key refused: %v", err)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(good)
	for _, bad := range []string{
		"",
		good[:42],
		good + "A",
		base64.URLEncoding.EncodeToString(raw), // padded
		base64.StdEncoding.EncodeToString(raw), // may hold + or /
		strings.Repeat("*", 43),
		base64.RawURLEncoding.EncodeToString(raw[:16]),
	} {
		_, err := parseStateKey(bad)
		if err == nil && bad != good {
			if b, e := base64.RawURLEncoding.Strict().DecodeString(bad); e == nil && len(b) == 32 && len(bad) == 43 {
				continue // the standard form happened to need no + or /
			}
			t.Errorf("%q accepted", bad)
		}
		if err != nil && bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("error repeats the key: %v", err)
		}
	}
	k := mustStateKey(t, good)
	if strings.Contains(k.String()+k.GoString(), good) {
		t.Fatal("key formatting shows the key")
	}
}

func TestStateBlobRoundTripAndRefusals(t *testing.T) {
	current := mustStateKey(t, newStateKeyText(t))
	other := mustStateKey(t, newStateKeyText(t))
	data := json.RawMessage(`{"networks":{},"nodes":{},"auth_keys":{},"node_tokens":{"node-1":"fixture-token"},"next_ip":{},"pending_since":{}}`)
	env := stateEnvelope{Generation: 7, SavedAt: 1700000000000, Usage: stateUsage{Month: "2026-12", AwakeS: 3600}, Data: data}
	blob, err := sealState(current, "control.example.test", env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(blob, "TU5T") || strings.ContainsAny(blob, "+/=") || strings.Contains(blob, "fixture-token") {
		t.Fatalf("blob form: %.40s", blob)
	}
	got, previous, err := openState(stateKeys{current: current}, "control.example.test", blob, 7)
	if err != nil || previous || got.Generation != 7 || got.Usage.AwakeS != 3600 || got.Scope != "control.example.test" || got.V != 1 {
		t.Fatalf("round trip: %+v %v %v", got, previous, err)
	}
	if string(got.Data) != string(data) {
		t.Fatalf("data changed: %s", got.Data)
	}

	// The wrong key is named as such; a flipped byte anywhere, or another
	// scope, is unreadable.
	if _, _, err := openState(stateKeys{current: other}, "control.example.test", blob, 7); !errors.Is(err, errStateKeyMismatch) {
		t.Fatalf("wrong key: %v", err)
	}
	if _, _, err := openState(stateKeys{current: current}, "other.example.test", blob, 7); !errors.Is(err, errStateUnreadable) {
		t.Fatalf("wrong scope: %v", err)
	}
	// Sealed for generation 7, it opens as no other generation: stored again
	// as a newer one it is unreadable.
	for _, gen := range []int64{6, 8, 70} {
		if _, _, err := openState(stateKeys{current: current}, "control.example.test", blob, gen); !errors.Is(err, errStateUnreadable) {
			t.Fatalf("opened as generation %d: %v", gen, err)
		}
	}
	raw, _ := base64.RawURLEncoding.DecodeString(blob)
	for _, at := range []int{0, 3, 13, 20, 30, len(raw) / 2, len(raw) - 1} {
		flipped := append([]byte(nil), raw...)
		flipped[at] ^= 0x01
		_, _, err := openState(stateKeys{current: current}, "control.example.test", base64.RawURLEncoding.EncodeToString(flipped), 7)
		if err == nil {
			t.Errorf("byte %d flipped and still opened", at)
		}
	}
	for _, garbage := range []string{"", "TU5T", "not base64 at all!", blob + "=", blob[:len(blob)-4]} {
		if _, _, err := openState(stateKeys{current: current}, "control.example.test", garbage, 7); err == nil {
			t.Errorf("garbage %.20q opened", garbage)
		}
	}

	// During a rotation the previous key still reads; writes use the current.
	rotated, err := parseStateKey(newStateKeyText(t))
	if err != nil {
		t.Fatal(err)
	}
	got, previous, err = openState(stateKeys{current: rotated, previous: current}, "control.example.test", blob, 7)
	if err != nil || !previous || got.Generation != 7 {
		t.Fatalf("previous key: %v %v", previous, err)
	}
	next, err := sealState(rotated, "control.example.test", got)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := openState(stateKeys{current: current}, "control.example.test", next, 7); !errors.Is(err, errStateKeyMismatch) {
		t.Fatalf("a write after rotation was not sealed with the current key: %v", err)
	}
}

func TestStateIDsAndScopes(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		id := newStateID()
		if len(id) != 22 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") != "" || seen[id] {
			t.Fatalf("state id %q", id)
		}
		seen[id] = true
	}
	for _, scope := range []string{"mnet-control.onrender.com", "localhost", "a", "control.example.test"} {
		if !ValidStateScope(scope) {
			t.Errorf("%q refused", scope)
		}
	}
	for _, scope := range []string{"", "-a", ".a", "Control.example", "a_b", strings.Repeat("a", 64), "a b"} {
		if ValidStateScope(scope) {
			t.Errorf("%q accepted", scope)
		}
	}
}
