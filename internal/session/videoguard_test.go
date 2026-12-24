package session

import (
	"sync"
	"testing"
	"time"
)

// heldSource is a VideoSource whose NextVideo waits until released, and which
// notes every call.
type heldSource struct {
	mu      sync.Mutex
	calls   []string
	entered chan struct{}
	release chan struct{}
}

func (s *heldSource) note(c string) {
	s.mu.Lock()
	s.calls = append(s.calls, c)
	s.mu.Unlock()
}

func (s *heldSource) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *heldSource) StartVideo(string, int) (int, int, error) { return 720, 1280, nil }
func (s *heldSource) NextVideo(time.Duration) (VideoUnit, error) {
	s.note("next")
	s.entered <- struct{}{}
	<-s.release
	return VideoUnit{Data: []byte{0, 0, 0, 1, 0x41}}, nil
}
func (s *heldSource) SetBitrate(int)   { s.note("bitrate") }
func (s *heldSource) RequestKeyFrame() { s.note("key") }
func (s *heldSource) StopVideo()       { s.note("stop") }

// A released encoder is never called again, and StopVideo does not reach it
// while a NextVideo is still waiting there.
func TestVideoGuardCallsNothingAfterStop(t *testing.T) {
	src := &heldSource{entered: make(chan struct{}, 1), release: make(chan struct{})}
	g := &videoGuard{src: src}
	done := make(chan struct{})
	go func() {
		g.NextVideo(time.Second)
		close(done)
	}()
	<-src.entered
	stopped := make(chan struct{})
	go func() {
		g.StopVideo()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("StopVideo returned while NextVideo was still waiting in the source")
	case <-time.After(50 * time.Millisecond):
	}
	if calls := src.got(); len(calls) != 1 {
		t.Fatalf("calls %v while NextVideo waits, want only next", calls)
	}
	close(src.release)
	<-done
	<-stopped
	g.SetBitrate(500_000)
	g.RequestKeyFrame()
	g.StopVideo()
	if _, err := g.NextVideo(time.Millisecond); err == nil {
		t.Fatal("NextVideo after StopVideo did not fail")
	}
	if calls := src.got(); len(calls) != 2 || calls[0] != "next" || calls[1] != "stop" {
		t.Fatalf("source calls %v, want next then stop and nothing after", calls)
	}
}
