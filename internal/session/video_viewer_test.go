package session

import (
	"bytes"
	"fmt"
	"image/color"
	"image/jpeg"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/h264"
)

// videoRig drives a viewer screen loop with hand-made version 2 frames and
// collects what the host side of the mux receives on the acknowledgement stream.
type videoRig struct {
	t     *testing.T
	in    chan Frame
	acks  chan uint32
	keys  chan struct{} // the viewer's requests for a keyframe
	video chan ScreenFrame
	still chan ScreenFrame
	done  chan struct{}
	// onFrame, when set before frames are sent, replaces the default still sink.
	onFrame func(ScreenFrame)
}

func newVideoRig(t *testing.T, onVideo func(ScreenFrame)) *videoRig {
	t.Helper()
	client, host := pipe(t)
	t.Cleanup(func() { client.Close(); host.Close() })
	r := &videoRig{t: t, in: make(chan Frame), acks: make(chan uint32, 1024), keys: make(chan struct{}, 64),
		video: make(chan ScreenFrame, 1024), still: make(chan ScreenFrame, 1024), done: make(chan struct{})}
	host.OnStream(func(s Stream) {
		if !isScreenAckStream(s) {
			return
		}
		go func() {
			for {
				f, err := s.Recv(0)
				if err != nil {
					return
				}
				if isScreenKeyRequest(f.Payload) {
					r.keys <- struct{}{}
				} else if seq, ok := decodeScreenAck(f.Payload); ok {
					r.acks <- seq
				}
			}
		}()
	})
	if onVideo == nil {
		onVideo = func(fr ScreenFrame) { r.video <- fr }
	}
	v := &Viewer{Mux: client, onFrame: func(fr ScreenFrame) {
		if r.onFrame != nil {
			r.onFrame(fr)
			return
		}
		r.still <- fr
	}, onVideo: onVideo}
	go func() {
		v.screenLoop(Stream{Mux: client, ID: StreamScreen, in: r.in}, ScreenOpen{Codec: "h264", V2: true})
		close(r.done)
	}()
	return r
}

func (r *videoRig) send(fr ScreenFrame) {
	r.t.Helper()
	b, err := encodeScreenFrame(fr, time.Unix(1, 0))
	if err != nil {
		r.t.Fatal(err)
	}
	select {
	case r.in <- Frame{Type: msgData, Payload: b}:
	case <-time.After(5 * time.Second):
		r.t.Fatal("screen loop stopped reading")
	}
}

func (r *videoRig) unit(seq uint32, key bool) {
	r.send(ScreenFrame{Seq: seq, Video: []byte{0, 0, 0, 1, byte(seq)}, Key: key})
}

func (r *videoRig) finish() {
	r.t.Helper()
	close(r.in)
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
		r.t.Fatal("screen loop did not finish")
	}
}

func wantSeqs(t *testing.T, ch chan ScreenFrame, want []uint32) {
	t.Helper()
	for _, w := range want {
		select {
		case fr := <-ch:
			if fr.Seq != w {
				t.Fatalf("got seq %d, want %d", fr.Seq, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("seq %d never delivered", w)
		}
	}
	select {
	case fr := <-ch:
		t.Fatalf("unexpected extra seq %d", fr.Seq)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestVideoViewerWaitsForKeyframe(t *testing.T) {
	r := newVideoRig(t, nil)
	r.unit(1, false)
	r.unit(2, false)
	r.unit(3, true)
	r.unit(4, false)
	r.finish()
	wantSeqs(t, r.video, []uint32{3, 4})
}

// Decoders hold pictures back unless a keyframe says that none is reordered,
// and phones' encoders do not say it. Every viewer gets it said.
func TestVideoViewerSaysThatNothingIsReordered(t *testing.T) {
	silent := []byte("\x00\x00\x00\x01\x67\x64\x00\x32\xac\xb4\x02\x20\x09\x6f\x2e\x80\x00\x00\x00\x01\x68\xce\x38\x80\x00\x00\x00\x01\x65\x88\x84")
	says := h264.NoReorder(silent)
	if bytes.Equal(says, silent) {
		t.Fatal("nothing to say")
	}
	r := newVideoRig(t, nil)
	r.send(ScreenFrame{Seq: 1, Video: silent, Key: true})
	r.send(ScreenFrame{Seq: 2, Video: silent}) // no keyframe, whatever is in it
	r.send(ScreenFrame{Seq: 3, Video: says, Key: true})
	r.finish()
	for i, want := range [][]byte{says, silent, says} {
		if fr := <-r.video; !bytes.Equal(fr.Video, want) {
			t.Errorf("unit %d: %x, want %x", i+1, fr.Video, want)
		}
	}
}

func TestVideoViewerDeliversEveryUnitInOrder(t *testing.T) {
	var got []uint32
	r := newVideoRig(t, func(fr ScreenFrame) {
		time.Sleep(time.Millisecond)
		got = append(got, fr.Seq)
	})
	for i := uint32(1); i <= 200; i++ {
		r.unit(i, i == 1)
	}
	r.finish()
	if len(got) != 200 {
		t.Fatalf("delivered %d units, want 200", len(got))
	}
	for i, s := range got {
		if s != uint32(i+1) {
			t.Fatalf("position %d has seq %d", i, s)
		}
	}
}

func TestVideoStillGoesToOnFrame(t *testing.T) {
	r := newVideoRig(t, nil)
	var enc bytes.Buffer
	if err := jpeg.Encode(&enc, solid(16, 16, color.RGBA{R: 200, A: 255}), nil); err != nil {
		t.Fatal(err)
	}
	r.unit(1, true)
	r.send(ScreenFrame{Seq: 2, Full: true, Image: enc.Bytes()})
	r.unit(3, true)
	r.finish()
	wantSeqs(t, r.video, []uint32{1, 3})
	select {
	case fr := <-r.still:
		if fr.Seq != 2 || !fr.Full || len(fr.Image) == 0 {
			t.Fatalf("still %+v", fr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still never reached OnFrame")
	}
}

func TestVideoViewerAcksEveryUnit(t *testing.T) {
	r := newVideoRig(t, nil)
	r.unit(1, false) // held: no keyframe yet
	r.unit(2, false)
	r.unit(3, true)
	r.unit(4, false)
	r.finish()
	for want := uint32(1); want <= 4; want++ {
		select {
		case seq := <-r.acks:
			if seq != want {
				t.Fatalf("ack %d, want %d", seq, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("ack %d never arrived", want)
		}
	}
}

func TestVideoStillOrderedWithVideo(t *testing.T) {
	var mu sync.Mutex
	var log []string
	add := func(s string) { mu.Lock(); log = append(log, s); mu.Unlock() }
	r := newVideoRig(t, func(fr ScreenFrame) { add(fmt.Sprintf("video %d", fr.Seq)) })
	r.onFrame = func(fr ScreenFrame) {
		time.Sleep(30 * time.Millisecond) // a slow still must still precede later video
		add(fmt.Sprintf("still %d", fr.Seq))
	}
	var enc bytes.Buffer
	if err := jpeg.Encode(&enc, solid(16, 16, color.RGBA{R: 200, A: 255}), nil); err != nil {
		t.Fatal(err)
	}
	r.unit(1, true)
	r.send(ScreenFrame{Seq: 2, Full: true, Image: enc.Bytes()})
	r.unit(3, true)
	r.unit(4, false)
	r.finish()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	want := []string{"video 1", "still 2", "video 3", "video 4"}
	if fmt.Sprint(log) != fmt.Sprint(want) {
		t.Fatalf("order %v, want %v", log, want)
	}
}

// A frame that cannot be read breaks the video: what follows it is dropped
// until a keyframe. The viewer asks for one at once, not after the encoder's
// next periodic keyframe, and again each second while none comes. A viewer
// with no broken frame asks for nothing: the host starts with a keyframe.
func TestVideoViewerAsksForAKeyframeAfterABrokenFrame(t *testing.T) {
	r := newVideoRig(t, nil)
	r.unit(1, true)
	r.unit(2, false)
	select {
	case <-r.keys:
		t.Fatal("asked for a keyframe with nothing lost")
	case <-time.After(100 * time.Millisecond):
	}
	select {
	case r.in <- Frame{Type: msgData, Payload: []byte{1, 2, 3}}:
	case <-time.After(5 * time.Second):
		t.Fatal("screen loop stopped reading")
	}
	select {
	case <-r.keys:
	case <-time.After(5 * time.Second):
		t.Fatal("a broken frame did not ask for a keyframe")
	}
	// Deltas while it waits: one more request after a second, not one each.
	for i := uint32(4); i < 10; i++ {
		r.unit(i, false)
	}
	select {
	case <-r.keys:
		t.Fatal("asked again within a second")
	case <-time.After(300 * time.Millisecond):
	}
	time.Sleep(800 * time.Millisecond)
	r.unit(10, false)
	select {
	case <-r.keys:
	case <-time.After(5 * time.Second):
		t.Fatal("did not ask again while no keyframe came")
	}
	r.unit(11, true)
	time.Sleep(1100 * time.Millisecond)
	r.unit(12, false)
	r.finish()
	wantSeqs(t, r.video, []uint32{1, 2, 11, 12})
	select {
	case <-r.keys:
		t.Fatal("asked after the keyframe came")
	default:
	}
}
