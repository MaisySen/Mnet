package mobile

import (
	"net"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
)

func TestParseAppUnit(t *testing.T) {
	u, err := parseAppUnit([]byte{1, 1, 0, 0, 0, 1, 0x65})
	if err != nil || !u.Key || len(u.Data) != 5 || u.Still != nil {
		t.Fatalf("key video: %+v %v", u, err)
	}
	u, err = parseAppUnit([]byte{1, 0, 9})
	if err != nil || u.Key || len(u.Data) != 1 {
		t.Fatalf("delta video: %+v %v", u, err)
	}
	u, err = parseAppUnit([]byte{2, 0, 0xff, 0xd8})
	if err != nil || len(u.Still) != 2 || u.Data != nil {
		t.Fatalf("still: %+v %v", u, err)
	}
	for _, empty := range [][]byte{nil, {}} {
		u, err = parseAppUnit(empty)
		if err != nil || u.Data != nil || u.Still != nil || u.Key {
			t.Fatalf("empty: %+v %v", u, err)
		}
	}
	for _, bad := range [][]byte{{3, 0, 1}, {1}, {1, 0}, {2, 0}, {0, 0, 1}} {
		if _, err := parseAppUnit(bad); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}

type videoHostFake struct {
	ownerCallbacks
	start  string
	unit   []byte
	waitMs int
}

func (f *videoHostFake) StartVideo(codec string, bitrate int) string { return f.start }
func (f *videoHostFake) NextVideo(waitMs int) []byte                 { f.waitMs = waitMs; return f.unit }

func TestAppCapturerStartVideoParsesSize(t *testing.T) {
	ok := func(s string) (int, int, error) {
		return (&appCapturer{cb: &videoHostFake{start: s}}).StartVideo("h264", 1000)
	}
	if w, h, err := ok("720x1600"); err != nil || w != 720 || h != 1600 {
		t.Fatalf("720x1600: %d %d %v", w, h, err)
	}
	for _, bad := range []string{"", "x", "0x10", "abcx1", "10x0", " 10x10", "+10x10", "10x-1", "10x10x1", "9000x10", "8192x8192"} {
		if _, _, err := ok(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	f := &videoHostFake{unit: []byte{1, 1, 7}}
	u, err := (&appCapturer{cb: f}).NextVideo(250 * time.Millisecond)
	if err != nil || !u.Key || f.waitMs != 250 {
		t.Fatalf("NextVideo: %+v %v wait %d", u, err, f.waitMs)
	}
	f.unit = []byte{9}
	if _, err := (&appCapturer{cb: f}).NextVideo(time.Millisecond); err == nil {
		t.Fatal("malformed unit accepted")
	}
	var _ session.VideoSource = &appCapturer{}
}

type codecViewer struct {
	viewerChecks
	codecs string
}

func (c *codecViewer) VideoCodecs() string  { return c.codecs }
func (c *codecViewer) OnVideo([]byte, bool) {}

func TestViewerHelloListsAppCodecs(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{{"h264", []string{"h264"}}, {" H264, ,vp9 ", []string{"h264", "vp9"}}, {"", nil}} {
		a, b := net.Pipe()
		var mu sync.Mutex
		var got []string
		done := make(chan struct{})
		go func() {
			defer close(done)
			m, err := session.Accept(b, "host", func(h session.Hello, _ net.Addr) (bool, string) {
				mu.Lock()
				got = h.Codecs
				mu.Unlock()
				return true, ""
			})
			if err == nil {
				defer m.Close()
				time.Sleep(50 * time.Millisecond)
			}
		}()
		n := &Node{}
		v, err := n.connectVerifiedSession(a, "viewer", &codecViewer{codecs: tc.in}, 5*time.Second,
			func(session.HelloReply, net.Addr) error { return nil }, nil, session.Hello{})
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		<-done
		v.Close()
		mu.Lock()
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%q: codecs %v, want %v", tc.in, got, tc.want)
		}
		mu.Unlock()
	}
}

type videoCountViewer struct {
	codecViewer
	n int
}

func (c *videoCountViewer) OnVideo([]byte, bool) { c.n++ }

func TestAuthorizedViewerVideoNeedsAccess(t *testing.T) {
	var current atomic.Bool
	current.Store(true)
	access := &activeSessionAccess{current: current.Load}
	cb := &videoCountViewer{}
	g := &authorizedViewerCallbacks{ViewerCallbacks: cb, access: access}
	g.OnVideo([]byte{1}, true)
	if cb.n != 1 {
		t.Fatalf("allowed video dropped: %d", cb.n)
	}
	current.Store(false)
	g.OnVideo([]byte{1}, true)
	if cb.n != 1 {
		t.Fatal("video forwarded after access denied")
	}
}
