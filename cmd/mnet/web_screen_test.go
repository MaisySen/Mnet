package main

import (
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
)

func webVideo(seq uint32, key bool) session.ScreenFrame {
	return session.ScreenFrame{Seq: seq, Key: key, Video: []byte{0, 0, 0, 1, 0x65, byte(seq)}}
}

func webStill(seq uint32) session.ScreenFrame {
	return session.ScreenFrame{Seq: seq, Full: true, Image: []byte{byte(seq)}}
}

func webTake(s *webScreen) []uint32 {
	var out []uint32
	for {
		fr, ok := s.next()
		if !ok {
			return out
		}
		out = append(out, fr.Seq)
	}
}

func webSame(t *testing.T, what string, got []uint32, want ...uint32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: sent %v, want %v", what, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: sent %v, want %v", what, got, want)
		}
	}
}

func TestWebScreenKeepsOrderWithinItsWindow(t *testing.T) {
	now := time.Unix(100, 0)
	var s webScreen
	for seq := uint32(1); seq <= 6; seq++ {
		s.push(webVideo(seq, seq == 1), now)
	}
	webSame(t, "first window", webTake(&s), 1, 2, 3, 4)
	s.ack(2) // covers 1 too
	webSame(t, "after a confirmation", webTake(&s), 5, 6)
	s.ack(99) // never sent: confirms nothing
	if len(s.flight) != 4 {
		t.Fatalf("on the way: %v", s.flight)
	}
}

func TestWebScreenDropsToTheNextKeyframeWhenBehind(t *testing.T) {
	now := time.Unix(100, 0)
	var s webScreen
	for seq := uint32(1); seq <= 6; seq++ {
		s.push(webVideo(seq, seq == 1), now)
	}
	webSame(t, "first window", webTake(&s), 1, 2, 3, 4)
	now = now.Add(webLate + time.Millisecond)
	s.push(webVideo(7, false), now)
	if len(s.queue) != 0 || !s.waiting {
		t.Fatalf("a page that is behind keeps %d units waiting", len(s.queue))
	}
	if ask, _ := s.askKey(now); ask {
		t.Fatal("asked for a keyframe while the page is still behind")
	}
	// A keyframe it cannot take yet would only wait, and so would what follows.
	s.push(webVideo(8, true), now)
	s.push(webVideo(9, false), now)
	webSame(t, "while behind", webTake(&s))
	s.ack(4)
	ask, again := s.askKey(now)
	if !ask || again != webKeyAgain {
		t.Fatalf("caught up: ask=%v again=%v", ask, again)
	}
	if ask, _ = s.askKey(now.Add(webKeyAgain - 1)); ask {
		t.Fatal("asked twice within a second")
	}
	if ask, _ = s.askKey(now.Add(webKeyAgain)); !ask {
		t.Fatal("a request that brought nothing was not repeated")
	}
	s.push(webVideo(10, false), now) // useless without its keyframe
	s.push(webVideo(11, true), now)
	s.push(webVideo(12, false), now)
	webSame(t, "from the keyframe", webTake(&s), 11, 12)
	s.ack(12)
	if ask, _ = s.askKey(now.Add(time.Hour)); ask {
		t.Fatal("asked with the picture whole")
	}
}

func TestWebScreenNeverHoldsMoreThanItsMost(t *testing.T) {
	now := time.Unix(100, 0)
	var s webScreen
	s.push(webVideo(1, true), now)
	for seq := uint32(2); seq < 1000; seq++ {
		s.push(webVideo(seq, false), now)
		if len(s.queue) > webMostQueued {
			t.Fatalf("%d units wait", len(s.queue))
		}
	}
	if !s.waiting {
		t.Fatal("a flood did not count as behind")
	}
}

func TestWebScreenKeyframeReplacesWhatWaits(t *testing.T) {
	now := time.Unix(100, 0)
	var s webScreen
	for seq := uint32(1); seq <= 7; seq++ {
		s.push(webVideo(seq, seq == 1 || seq == 7), now)
	}
	webSame(t, "newest keyframe only", webTake(&s), 7)
}

func TestWebScreenSendsOnlyTheNewestPicture(t *testing.T) {
	now := time.Unix(100, 0)
	var s webScreen
	s.push(webStill(1), now)
	s.push(webStill(2), now)
	webSame(t, "pictures", webTake(&s), 2)
	s.push(webStill(3), now)
	webSame(t, "a second one", webTake(&s), 3)
	s.push(webStill(4), now)
	s.push(webStill(5), now)
	webSame(t, "window full", webTake(&s))
	s.ack(2)
	webSame(t, "newest after a confirmation", webTake(&s), 5)
	if ask, again := s.askKey(now.Add(time.Hour)); ask || again != 0 {
		t.Fatal("pictures alone asked for a keyframe")
	}
}

// A still inside video ("the screen is off") must reach the page even while
// video is dropped, and in its place.
func TestWebScreenKeepsAStillWhileVideoIsDropped(t *testing.T) {
	now := time.Unix(100, 0)
	var s webScreen
	s.push(webVideo(1, true), now)
	s.push(webStill(2), now)
	s.push(webVideo(3, false), now)
	s.lost(now)
	s.push(webVideo(4, false), now)
	webSame(t, "the still", webTake(&s), 2)
	s.ack(2)
	if ask, _ := s.askKey(now); !ask {
		t.Fatal("a failed decoder did not ask for a keyframe at once")
	}
}
