package session

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"math/rand"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// slowPipe is one direction of a link with a send buffer, like a TCP socket's,
// in front of a path that carries rate bytes a second. Writes wait only while
// the buffer is full, so a sender that does not watch the link can queue up to
// the whole buffer.
type slowPipe struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	limit  int
	rate   int // bytes a second; 0 for no limit
	closed bool
}

func newSlowPipe(rate, limit int) *slowPipe {
	p := &slowPipe{rate: rate, limit: limit}
	p.cond = sync.NewCond(&p.mu)
	return p
}

func (p *slowPipe) write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	written := 0
	for len(b) > 0 {
		for !p.closed && len(p.buf) >= p.limit {
			p.cond.Wait()
		}
		if p.closed {
			return written, io.ErrClosedPipe
		}
		n := min(len(b), p.limit-len(p.buf))
		p.buf = append(p.buf, b[:n]...)
		b, written = b[n:], written+n
		p.cond.Broadcast()
	}
	return written, nil
}

func (p *slowPipe) read(b []byte) (int, error) {
	p.mu.Lock()
	for !p.closed && len(p.buf) == 0 {
		p.cond.Wait()
	}
	if len(p.buf) == 0 {
		p.mu.Unlock()
		return 0, io.EOF
	}
	n := len(b)
	if n > len(p.buf) {
		n = len(p.buf)
	}
	if p.rate > 0 && n > 4096 {
		n = 4096
	}
	copy(b, p.buf[:n])
	p.buf = p.buf[n:]
	p.cond.Broadcast()
	rate := p.rate
	p.mu.Unlock()
	if rate > 0 {
		time.Sleep(time.Duration(n) * time.Second / time.Duration(rate))
	}
	return n, nil
}

func (p *slowPipe) close() {
	p.mu.Lock()
	p.closed = true
	p.cond.Broadcast()
	p.mu.Unlock()
}

type slowConn struct {
	in, out *slowPipe
	local   net.Addr
	remote  net.Addr
}

func (c *slowConn) Read(b []byte) (int, error)       { return c.in.read(b) }
func (c *slowConn) Write(b []byte) (int, error)      { return c.out.write(b) }
func (c *slowConn) Close() error                     { c.in.close(); c.out.close(); return nil }
func (c *slowConn) LocalAddr() net.Addr              { return c.local }
func (c *slowConn) RemoteAddr() net.Addr             { return c.remote }
func (c *slowConn) SetDeadline(time.Time) error      { return nil }
func (c *slowConn) SetReadDeadline(time.Time) error  { return nil }
func (c *slowConn) SetWriteDeadline(time.Time) error { return nil }

// slowLink joins a host and a viewer. Host to viewer is slow and buffered;
// viewer to host is quick.
func slowLink(rate, buffer int) (host, viewer net.Conn) {
	down := newSlowPipe(rate, buffer)
	up := newSlowPipe(0, 1<<20)
	h := &net.TCPAddr{IP: net.IPv4(100, 64, 0, 1), Port: 5909}
	v := &net.TCPAddr{IP: net.IPv4(100, 64, 0, 2), Port: 40000}
	return &slowConn{in: up, out: down, local: h, remote: v}, &slowConn{in: down, out: up, local: v, remote: h}
}

// noisyJPEG makes a picture that does not compress well, about the size of a
// phone screen's JPEG at a small scale.
func noisyJPEG(t *testing.T, seed int64) []byte {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	for i := range img.Pix {
		img.Pix[i] = byte(r.Intn(256))
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// timedCapturer hands out a new picture on every call and notes when it did,
// by the sequence number the host will give it.
type timedCapturer struct {
	mu     sync.Mutex
	images [][]byte
	n      int
	at     map[uint32]time.Time
}

func (c *timedCapturer) Capture() ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	c.at[uint32(c.n)] = time.Now()
	return c.images[c.n%len(c.images)], true, nil
}
func (c *timedCapturer) Geometry() (int, int) { return 160, 160 }

func (c *timedCapturer) capturedAt(seq uint32) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, ok := c.at[seq]
	return at, ok
}

// screenLag runs a host at 60 pictures a second over a link that carries
// about 300 KB a second behind a 512 KB buffer, and returns the age of the
// pictures the viewer received in the last second of the run.
func screenLag(t *testing.T, legacy bool, run time.Duration) []time.Duration {
	t.Helper()
	capturer := &timedCapturer{at: map[uint32]time.Time{}}
	for i := 0; i < 4; i++ {
		capturer.images = append(capturer.images, noisyJPEG(t, int64(i)))
	}
	hostConn, viewerConn := slowLink(300_000, 512<<10)
	hosted := make(chan *Host, 1)
	go func() {
		m, err := Accept(hostConn, "phone", func(Hello, net.Addr) (bool, string) { return true, "" })
		if err != nil {
			hosted <- nil
			return
		}
		hosted <- ServeHostWithOptions(m, capturer, nil, 60, HostOptions{LegacyScreen: legacy})
	}()
	m, err := Dial(viewerConn, "iphone")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var ages []time.Duration
	var lastFrom time.Time
	start := time.Now()
	lastFrom = start.Add(run - time.Second)
	ConnectViewerWithOptions(m, ViewerOptions{OnFrame: func(fr ScreenFrame) {
		now := time.Now()
		at, ok := capturer.capturedAt(fr.Seq)
		if !ok || now.Before(lastFrom) {
			return
		}
		mu.Lock()
		ages = append(ages, now.Sub(at))
		mu.Unlock()
	}})
	h := <-hosted
	if h == nil {
		t.Fatal("host did not start")
	}
	time.Sleep(run)
	h.Stop()
	m.Close()
	mu.Lock()
	defer mu.Unlock()
	return append([]time.Duration(nil), ages...)
}

func maxAge(ages []time.Duration) time.Duration {
	var top time.Duration
	for _, a := range ages {
		top = max(top, a)
	}
	return top
}

// A slow link must not turn into a growing delay. Before acknowledgements,
// the host filled the link's buffer and the viewer saw pictures seconds old.
func TestScreenDoesNotQueueOnASlowLink(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for several seconds")
	}
	ages := screenLag(t, false, 4*time.Second)
	t.Logf("version 2: %d pictures in the last second, oldest %v", len(ages), maxAge(ages))
	if len(ages) < 5 {
		t.Fatalf("only %d pictures in the last second over a link that carries about 15", len(ages))
	}
	if top := maxAge(ages); top > 600*time.Millisecond {
		t.Fatalf("pictures up to %v old reached the viewer; the host ran ahead of the link", top)
	}
}

// The same link without version 2 shows what the acknowledgements prevent.
// It stays as evidence that the measurement can see a queue.
func TestScreenLegacyQueuesOnASlowLink(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for several seconds")
	}
	ages := screenLag(t, true, 4*time.Second)
	t.Logf("legacy: %d pictures in the last second, oldest %v", len(ages), maxAge(ages))
	if top := maxAge(ages); top < time.Second {
		t.Fatalf("legacy pictures at most %v old: the slow link fixture no longer builds a queue", top)
	}
}

// A viewer of an older host gets JSON frames and opens no acknowledgement
// channel, which such a host would take for a file offer.
func TestScreenV2ViewerOfLegacyHostOpensNoAckChannel(t *testing.T) {
	c1, c2 := net.Pipe()
	img := fixtureJPEG(t, 0)
	hosted := make(chan *Host, 1)
	go func() {
		m, err := Accept(c2, "old-host", func(Hello, net.Addr) (bool, string) { return true, "" })
		if err != nil {
			hosted <- nil
			return
		}
		hosted <- ServeHostWithOptions(m, fakeCapturer{img: img}, nil, 20, HostOptions{LegacyScreen: true})
	}()
	m, err := Dial(c1, "viewer")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	frames := make(chan ScreenFrame, 4)
	v := ConnectViewerWithOptions(m, ViewerOptions{OnFrame: func(fr ScreenFrame) {
		select {
		case frames <- fr:
		default:
		}
	}})
	h := <-hosted
	if h == nil {
		t.Fatal("host did not start")
	}
	defer h.Stop()
	select {
	case fr := <-frames:
		if !bytes.Equal(fr.Image, img) {
			t.Fatal("picture changed on the way")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no picture from a legacy host")
	}
	if g := v.Geometry(); g == nil || g.V2 {
		t.Fatalf("legacy host geometry %+v", g)
	}
	m.streamMu.Lock()
	defer m.streamMu.Unlock()
	for id, st := range m.streams {
		if strings.Contains(string(st.open), screenAckKind) {
			t.Fatalf("viewer opened acknowledgement stream %d to a legacy host", id)
		}
	}
}

// An older viewer, whose hello has no ScreenV2, gets the JSON frames it reads.
func TestScreenOlderViewerGetsJSONFrames(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	img := fixtureJPEG(t, 0)
	go func() {
		m, err := Accept(c2, "host", func(Hello, net.Addr) (bool, string) { return true, "" })
		if err == nil {
			h := ServeHost(m, fakeCapturer{img: img}, nil, 20)
			<-m.Closed()
			h.Stop()
		}
	}()
	// The hello of a 0.11.0 viewer, written by hand.
	if err := writeFrame(c1, Frame{StreamID: StreamControl, Type: msgOpen, Payload: []byte(`{"version":1,"nodeName":"old","want":"screen"}`)}); err != nil {
		t.Fatal(err)
	}
	c1.SetDeadline(time.Now().Add(5 * time.Second))
	var open ScreenOpen
	for {
		f, err := readFrame(c1)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case f.StreamID == StreamScreen && f.Type == msgOpen:
			if err := json.Unmarshal(f.Payload, &open); err != nil || open.V2 || open.Codec != "jpeg" {
				t.Fatalf("screen open %s", f.Payload)
			}
		case f.StreamID == StreamScreen && f.Type == msgData:
			var fr ScreenFrame
			if err := json.Unmarshal(f.Payload, &fr); err != nil {
				t.Fatalf("an older viewer cannot read the frame: %v", err)
			}
			if !fr.Full || !bytes.Equal(fr.Image, img) {
				t.Fatal("JSON frame lost its picture")
			}
			return
		}
	}
}

// A version 2 viewer of a phone host, which sends no deltas, does not decode
// pictures itself: the application does.
func TestScreenV2PassesPicturesThroughUndecoded(t *testing.T) {
	c1, c2 := net.Pipe()
	img := fixtureJPEG(t, 0)
	hosted := make(chan *Host, 1)
	go func() {
		m, err := Accept(c2, "phone", func(Hello, net.Addr) (bool, string) { return true, "" })
		if err != nil {
			hosted <- nil
			return
		}
		hosted <- ServeHost(m, fakeCapturer{img: img}, nil, 20)
	}()
	m, err := Dial(c1, "viewer")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	frames := make(chan ScreenFrame, 1)
	v := ConnectViewerWithOptions(m, ViewerOptions{OnFrame: func(fr ScreenFrame) {
		select {
		case frames <- fr:
		default:
		}
	}})
	h := <-hosted
	if h == nil {
		t.Fatal("host did not start")
	}
	defer h.Stop()
	select {
	case fr := <-frames:
		if !bytes.Equal(fr.Image, img) {
			t.Fatal("picture changed on the way")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no picture")
	}
	if g := v.Geometry(); g == nil || !g.V2 || g.Deltas {
		t.Fatalf("geometry %+v, want version 2 without deltas", g)
	}
	v.frameMu.Lock()
	defer v.frameMu.Unlock()
	if v.base != nil {
		t.Fatal("the viewer decoded a picture it only passes on")
	}
}
