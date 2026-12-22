package session

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("condition not met in time")
}

func TestHostInputsReachViewerSnapshot(t *testing.T) {
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	hc := NewHostControl(nil)
	// Set before the channel starts.
	hc.SetInputs([]string{"touch", "nav"})
	vc := NewViewerControl(nil)
	ConnectViewerWithOptions(client, ViewerOptions{Control: vc})
	h := ServeHostWithOptions(host, &authorizationCapturer{}, &authorizationInjector{}, 8, HostOptions{Control: hc, NegotiateControl: true})
	defer h.Stop()
	got := waitControl(t, vc, "available")
	if !reflect.DeepEqual(got.Inputs, []string{"touch", "nav"}) {
		t.Fatalf("viewer heard %v", got.Inputs)
	}
	// Changed after the viewer is connected: it hears the new set.
	hc.SetInputs([]string{"touch", "nav", "text"})
	waitFor(t, func() bool { return reflect.DeepEqual(vc.Snapshot().Inputs, []string{"touch", "nav", "text"}) })
	if hc.Snapshot().Inputs == nil || len(hc.Snapshot().Inputs) != 3 {
		t.Fatal("host lost its inputs", hc.Snapshot().Inputs)
	}
}

func TestHostWithoutInputsSendsNoField(t *testing.T) {
	b, _ := json.Marshal(controlMessage{Kind: controlKind, Session: "s"})
	if containsKey(b, "inputs") {
		t.Fatal("inputs field present", string(b))
	}
	hc := NewHostControl(nil)
	if hc.Snapshot().Inputs != nil {
		t.Fatal("inputs set by default")
	}
}

func containsKey(b []byte, k string) bool {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	_, ok := m[k]
	return ok
}

func TestUnknownInputsDropped(t *testing.T) {
	hc := NewHostControl(nil)
	hc.SetInputs([]string{"bogus", "nav", "nav", "touch", "", "TOUCH", "text", "nav"})
	if got := hc.Snapshot().Inputs; !reflect.DeepEqual(got, []string{"nav", "touch", "text"}) {
		t.Fatalf("host kept %v", got)
	}
	hc.SetInputs([]string{"nope"})
	if hc.Snapshot().Inputs != nil {
		t.Fatal("only unknown names left something behind")
	}

	// A host that sends junk to a viewer.
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	vc := NewViewerControl(nil)
	ConnectViewerWithOptions(client, ViewerOptions{Control: vc})
	hc2 := NewHostControl(nil)
	h := ServeHostWithOptions(host, &authorizationCapturer{}, &authorizationInjector{}, 8, HostOptions{Control: hc2, NegotiateControl: true})
	defer h.Stop()
	waitControl(t, vc, "available")
	hc2.mu.Lock()
	hc2.status.Inputs = []string{"touch", "evil", "touch", "text"}
	err := hc2.emitLocked()
	hc2.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(vc.Snapshot().Inputs) == 2 })
	if got := vc.Snapshot().Inputs; !reflect.DeepEqual(got, []string{"touch", "text"}) {
		t.Fatalf("viewer kept %v", got)
	}
}

func TestPointerScopeRejectsNewKinds(t *testing.T) {
	for _, ev := range []InputEvent{
		{Kind: "nav", Key: "back"},
		{Kind: "key", Key: "enter"},
		{Kind: "key", Text: "a"},
		{Kind: "pointer", Action: "down", ID: 1, X: 1, Y: 1},
		{Kind: "pointer", Action: "move", ID: 1, X: 1, Y: 1},
		{Kind: "pointer", Action: "up", ID: 1, X: 1, Y: 1},
		{Kind: "pointer", Action: "cancel", ID: 1},
		{Kind: "pointer", Action: "click", Button: "left", X: 1, Y: 1, Key: "x"},
		{Kind: "pointer", Action: "click", Button: "left", X: 1, Y: 1, ID: 2},
		{Kind: "pointer", Action: "click", Button: "left", X: 1, Y: 1, FW: 100, FH: 200},
	} {
		if pointerScopeInput(ev) {
			t.Fatalf("pointer scope accepted %+v", ev)
		}
	}
	// The legacy empty scope allows them.
	client, host := pipe(t)
	defer client.Close()
	defer host.Close()
	vc := NewViewerControl(nil)
	ConnectViewerWithOptions(client, ViewerOptions{Control: vc})
	hc := NewHostControl(nil)
	h := ServeHostWithOptions(host, &authorizationCapturer{}, &authorizationInjector{}, 8, HostOptions{Control: hc, NegotiateControl: true})
	defer h.Stop()
	waitControl(t, vc, "available")
	if err := vc.Request(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return hc.Snapshot().State == "pending" })
	st := hc.Snapshot()
	if err := hc.Decide(st.Session, st.Request, true); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []InputEvent{
		{Kind: "nav", Key: "home"},
		{Kind: "key", Key: "enter"},
		{Kind: "pointer", Action: "down", ID: 3, X: 1, Y: 1, FW: 10, FH: 20},
	} {
		ev.ControlSession, ev.ControlRequest = st.Session, st.Request
		if !hc.InputAllowed(ev) {
			t.Fatalf("legacy scope refused %+v", ev)
		}
	}
}

func TestInputEventJSONOmitsNewFieldsWhenZero(t *testing.T) {
	b, err := json.Marshal(InputEvent{ControlSession: "s", ControlRequest: "r", Kind: "pointer", X: 1, Y: 2, Button: "left", Action: "click", DX: 3, DY: 4, Text: "t"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"control_session":"s","control_request":"r","kind":"pointer","x":1,"y":2,"button":"left","action":"click","dx":3,"dy":4,"text":"t"}`
	if string(b) != want {
		t.Fatalf("got %s", b)
	}
	b, _ = json.Marshal(InputEvent{Kind: "nav", Key: "back", ID: 2, FW: 10, FH: 20})
	if string(b) != `{"kind":"nav","id":2,"key":"back","fw":10,"fh":20}` {
		t.Fatalf("new fields missing: %s", b)
	}
}
