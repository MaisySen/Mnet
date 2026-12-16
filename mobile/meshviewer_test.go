package mobile

import (
	"strings"
	"testing"
	"time"
)

type noViewer struct{}

func (noViewer) OnFrame([]byte) {}
func (noViewer) OnChat(string)  {}
func (noViewer) OnClosed()      {}

const oneMap = `{"up":true,"self":{"Name":"phone","IPv4":"100.64.0.1","PublicKey":"a"},"peers":[{"Name":"desk","IPv4":"100.64.0.2","PublicKey":"b"}]}`

func TestMeshViewerKnowsOnlyAFreshMap(t *testing.T) {
	v := NewMeshViewer()
	clock := time.Now()
	v.node.meshView.now = func() time.Time { return clock }
	known := func() bool {
		_, up := v.node.sessionSelf()
		return up && len(v.node.sessionPeers()) == 1
	}
	if known() {
		t.Fatal("knows a network before any update")
	}
	v.Update(oneMap)
	if !known() {
		t.Fatal("an update is not used")
	}
	clock = clock.Add(meshViewFresh + time.Second)
	if known() {
		t.Fatal("a stale map is still trusted")
	}
	v.Update(oneMap)
	clock = clock.Add(-time.Minute)
	if known() {
		t.Fatal("a map from the future is trusted")
	}
	for _, bad := range []string{"", "{", "[]", `{"up":false}`, strings.Replace(oneMap, `"up":true`, `"up":false`, 1)} {
		v.Update(oneMap)
		v.Update(bad)
		if known() {
			t.Fatalf("%q still leaves a network", bad)
		}
	}
}

func TestMeshViewerRefusesADeviceThatIsNotOnTheMap(t *testing.T) {
	v := NewMeshViewer()
	try := func(ip string) string {
		c, err := v.NewSessionConnect()
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.ConnectWithControl(ip, noViewer{}, nil)
		if err == nil {
			t.Fatal("connected")
		}
		return err.Error()
	}
	if got := try("100.64.0.2"); got != "mesh is not up" {
		t.Fatal(got)
	}
	v.Update(oneMap)
	if got := try("100.64.0.9"); got != "session destination is not an authorized peer" {
		t.Fatal(got)
	}
	v.Close()
	if _, err := v.NewSessionConnect(); err == nil {
		t.Fatal("a closed viewer starts again")
	}
}

func TestViewerMapOfAStoppedNodeHasNoNetwork(t *testing.T) {
	n, err := NewNode(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	v := NewMeshViewer()
	v.Update(n.ViewerMap())
	if _, up := v.node.sessionSelf(); up {
		t.Fatal("a stopped node is a network")
	}
}
