package session

import (
	"encoding/json"
	"testing"
)

// A viewer cannot make its notches count as parts of one, or the other way
// round: Fine is the host's own.
func TestFineNeverTravels(t *testing.T) {
	b, err := json.Marshal(InputEvent{Kind: "pointer", Action: "scroll", DY: 1, Fine: true})
	if err != nil || string(b) != `{"kind":"pointer","action":"scroll","dy":1}` {
		t.Fatalf("%s %v", b, err)
	}
	var ev InputEvent
	if err := json.Unmarshal([]byte(`{"kind":"pointer","action":"scroll","dy":1,"Fine":true,"fine":true}`), &ev); err != nil || ev.Fine {
		t.Fatalf("%+v %v", ev, err)
	}
}
