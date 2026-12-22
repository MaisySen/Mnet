package main

import (
	"time"

	"fintex.au/mnet/internal/session"
)

const (
	// webWindow is how many units may be on their way to the page at once. The
	// page confirms a unit when its decoder has taken it, so nothing piles up
	// in the socket or in the decoder, where it could not be dropped.
	webWindow = 4
	// webStillWindow is the same for pictures: one being decoded, one next.
	webStillWindow = 2
	// webLate is how long a unit may wait here before the page counts as
	// behind, and webMostQueued how many may wait at once.
	webLate       = 250 * time.Millisecond
	webMostQueued = 60
	// webKeyAgain is the wait before a keyframe is asked for again.
	webKeyAgain = time.Second
)

type webUnit struct {
	frame session.ScreenFrame
	at    time.Time
}

func (u webUnit) still() bool { return len(u.frame.Video) == 0 }

// webScreen is what waits to go to the page, and what is on its way there.
// It never lets a queue build: when the page falls behind, everything that
// waits is dropped, and video goes on from the next keyframe, asked for once
// the page has caught up. The caller holds a lock.
type webScreen struct {
	queue   []webUnit
	flight  []uint32 // sent and not confirmed yet, oldest first
	video   bool     // there has been video: pictures alone need no keyframe
	waiting bool     // video is dropped until a keyframe comes
	askNext time.Time
}

func (s *webScreen) push(fr session.ScreenFrame, now time.Time) {
	u := webUnit{frame: fr, at: now}
	if u.still() {
		// Only the newest picture is worth sending.
		if n := len(s.queue); n > 0 && s.queue[n-1].still() {
			s.queue = s.queue[:n-1]
		}
		s.queue = append(s.queue, u)
		return
	}
	s.video = true
	if fr.Key {
		if s.waiting && len(s.flight) >= webWindow {
			s.askNext = now // still behind: this one would only wait, so ask for another then
			return
		}
		// Nothing before a keyframe is needed for what comes after it.
		s.queue, s.waiting = append(s.queue[:0], u), false
		return
	}
	if s.waiting {
		return
	}
	if len(s.queue) >= webMostQueued || len(s.queue) > 0 && now.Sub(s.queue[0].at) > webLate {
		s.lost(now)
		return
	}
	s.queue = append(s.queue, u)
}

// lost drops the video that waits, up to the next keyframe. The page calls
// for it when its decoder failed. A picture that waits still shows.
func (s *webScreen) lost(now time.Time) {
	kept := s.queue[:0]
	for _, u := range s.queue {
		if u.still() {
			kept = append(kept, u)
		}
	}
	clear(s.queue[len(kept):]) // do not keep dropped units alive
	s.queue = kept
	if !s.waiting {
		s.waiting, s.askNext = true, now
	}
}

// next takes the unit to send now, if the page can take one.
func (s *webScreen) next() (session.ScreenFrame, bool) {
	if len(s.queue) == 0 {
		return session.ScreenFrame{}, false
	}
	u, window := s.queue[0], webWindow
	if u.still() {
		window = webStillWindow
	}
	if len(s.flight) >= window {
		return session.ScreenFrame{}, false
	}
	s.queue[0] = webUnit{}
	s.queue = s.queue[1:]
	s.flight = append(s.flight, u.frame.Seq)
	return u.frame, true
}

// ack confirms seq and everything sent before it.
func (s *webScreen) ack(seq uint32) {
	for i, sent := range s.flight {
		if sent == seq {
			s.flight = append(s.flight[:0], s.flight[i+1:]...)
			return
		}
	}
}

// askKey reports whether to ask the host for a keyframe now, and if not, when
// to look again; zero is not before something else changes.
func (s *webScreen) askKey(now time.Time) (ask bool, again time.Duration) {
	// While something is on its way the page is still behind. Before the first
	// unit there is nothing to ask for: a host begins with a keyframe.
	if !s.video || !s.waiting || len(s.flight) > 0 {
		return false, 0
	}
	if early := s.askNext.Sub(now); early > 0 {
		return false, early
	}
	s.askNext = now.Add(webKeyAgain)
	return true, webKeyAgain
}
