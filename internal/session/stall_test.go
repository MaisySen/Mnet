package session

import (
	"encoding/binary"
	"math/rand/v2"
	"net"
	"testing"
	"time"
)

// stallPeer is the far end of a mux, by hand: it reads pings and answers when
// told.
func stallPeer(t *testing.T) (*Mux, net.Conn, chan Frame) {
	t.Helper()
	a, b := net.Pipe()
	m := newMux(a, StreamFile+1)
	m.start()
	t.Cleanup(func() { m.Close(); b.Close() })
	pings := make(chan Frame, 16)
	go func() {
		for {
			f, err := readFrame(b)
			if err != nil {
				return
			}
			if f.Type == msgPing {
				pings <- f
			}
		}
	}()
	return m, b, pings
}

func stallPing(t *testing.T, pings chan Frame) Frame {
	t.Helper()
	select {
	case f := <-pings:
		return f
	case <-time.After(5 * time.Second):
		t.Fatal("no ping")
		return Frame{}
	}
}

func stallAnswer(t *testing.T, peer net.Conn, payload []byte) {
	t.Helper()
	if err := writeFrame(peer, Frame{StreamID: StreamControl, Type: msgPong, Priority: PriInteractive, Payload: payload}); err != nil {
		t.Fatal(err)
	}
}

func TestStalledUntilTheFarEndAnswers(t *testing.T) {
	m, peer, pings := stallPeer(t)
	if m.Stalled() {
		t.Fatal("stalled before anything was asked")
	}
	ping := stallPing(t, pings)
	m.Stalled()
	select {
	case <-pings:
		t.Fatal("asked again at once")
	case <-time.After(stallLate + 20*time.Millisecond):
	}
	if !m.Stalled() {
		t.Fatal("no answer, and not stalled")
	}
	// The answer to something older says nothing of this question.
	stallAnswer(t, peer, binary.BigEndian.AppendUint64(nil, binary.BigEndian.Uint64(ping.Payload)-1))
	stallAnswer(t, peer, nil)
	time.Sleep(20 * time.Millisecond)
	if !m.Stalled() {
		t.Fatal("an older answer counted")
	}
	stallAnswer(t, peer, ping.Payload)
	for end := time.Now().Add(5 * time.Second); m.Stalled(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the answer did not count")
		}
	}
	stallPing(t, pings) // and the next question went out
}

// A peer may skip an answer when it has no room for it. That must not look
// like a lost link for ever.
func TestStalledAsksAgainWhenNoAnswerComes(t *testing.T) {
	m, peer, pings := stallPeer(t)
	m.Stalled()
	stallPing(t, pings)
	time.Sleep(stallAskAgain + 20*time.Millisecond)
	if !m.Stalled() {
		t.Fatal("the first question was forgotten")
	}
	stallAnswer(t, peer, stallPing(t, pings).Payload)
	for end := time.Now().Add(5 * time.Second); m.Stalled(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the second answer did not count")
		}
	}
}

// stallRun moves the pointer every 17 ms for a while over a made-up link, on a
// clock of its own. rtt is the round trip of what is sent at a time; nothing
// overtakes, as on any one connection. It reports when moves were dropped.
func stallRun(length time.Duration, rtt func(at time.Duration) time.Duration) (dropped []time.Duration) {
	const start = int64(1_000_000_000_000)
	type answer struct{ sent, arrives int64 }
	var w stallWatch
	var open []answer
	last := int64(0)
	for at := time.Duration(0); at < length; at += 17 * time.Millisecond {
		now := start + at.Nanoseconds()
		for len(open) > 0 && open[0].arrives <= now {
			w.answered(open[0].sent, open[0].arrives)
			open = open[1:]
		}
		if w.ask(now) {
			last = max(last, now+rtt(at).Nanoseconds())
			open = append(open, answer{now, last})
		}
		if w.stalled(now) {
			dropped = append(dropped, at)
		}
	}
	return dropped
}

func stallBetween(dropped []time.Duration, from, to time.Duration) (n int) {
	for _, at := range dropped {
		if at >= from && at < to {
			n++
		}
	}
	return n
}

const ms = time.Millisecond

func TestSteadyLinkLosesNoMoves(t *testing.T) {
	// From the first move on where the answer is quick, and after the first
	// answer on any other.
	for _, rtt := range []time.Duration{1 * ms, 20 * ms, 300 * ms, 500 * ms, 600 * ms, 1000 * ms, 1300 * ms, 1500 * ms} {
		dropped := stallRun(60*time.Second, func(time.Duration) time.Duration { return rtt })
		if n := stallBetween(dropped, rtt+40*ms, time.Hour); n != 0 || rtt <= stallLate && len(dropped) != 0 {
			t.Errorf("%v: %d moves dropped, %d of them once the link was known", rtt, len(dropped), n)
		}
	}
}

// A direct path that falls back to a relay stays usable, and so does the way
// back.
func TestMovesFollowALinkThatChanges(t *testing.T) {
	const change = 10 * time.Second
	for _, c := range []struct{ before, after time.Duration }{
		{20 * ms, 600 * ms}, {20 * ms, 1000 * ms}, {20 * ms, 1500 * ms}, {1000 * ms, 20 * ms}, {1500 * ms, 300 * ms},
	} {
		dropped := stallRun(60*time.Second, func(at time.Duration) time.Duration {
			if at < change {
				return c.before
			}
			return c.after
		})
		settled := change + c.before + 3*c.after + 100*ms
		if n := stallBetween(dropped, settled, time.Hour); n != 0 {
			t.Errorf("%v to %v: %d moves dropped after a few answers", c.before, c.after, n)
		}
		if c.after < c.before && stallBetween(dropped, change, time.Hour) != 0 {
			t.Errorf("%v to %v: a link that got faster lost moves", c.before, c.after)
		}
	}
}

func TestJitteryLinkLosesFewMoves(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, c := range []struct {
		low, high time.Duration
		most      int // of 3530 moves
	}{{20 * ms, 400 * ms, 0}, {200 * ms, 900 * ms, 35}, {600 * ms, 1400 * ms, 35}} {
		dropped := stallRun(60*time.Second, func(time.Duration) time.Duration {
			return c.low + time.Duration(random.Int64N(int64(c.high-c.low)))
		})
		if n := stallBetween(dropped, 3*c.high, time.Hour); n > c.most {
			t.Errorf("%v to %v: %d moves dropped", c.low, c.high, n)
		}
	}
}

// Whatever the link was like, one that stands still is noticed soon, also when
// it keeps stopping, and is back in use as soon as it goes on.
func TestStallDropsMovesOnEveryLink(t *testing.T) {
	for _, rtt := range []time.Duration{5 * ms, 20 * ms, 300 * ms, 1000 * ms, 1500 * ms} {
		stalls := [][2]time.Duration{
			{20 * time.Second, 30 * time.Second}, {31 * time.Second, 36 * time.Second}, {37 * time.Second, 42 * time.Second},
		}
		dropped := stallRun(60*time.Second, func(at time.Duration) time.Duration {
			for _, s := range stalls {
				if at >= s[0]-rtt/2 && at < s[1] {
					return s[1] - at + rtt
				}
			}
			return rtt
		})
		for n, s := range stalls {
			// An answer that was on its way may still come; then usual and late.
			noticed := s[0] + 2*rtt + stallLate + 50*ms
			all := int((s[1] - noticed) / (17 * ms))
			if got := stallBetween(dropped, noticed, s[1]); got < all {
				t.Errorf("%v, stall %d: %d of %d moves dropped", rtt, n+1, got, all)
			}
		}
		if n := stallBetween(dropped, 42*time.Second+3*rtt+100*ms, time.Hour); n != 0 {
			t.Errorf("%v: %d moves dropped after the stall was over", rtt, n)
		}
	}
}

// What a link was like before it got faster does not hide a stall for long.
func TestStallIsNoticedSoonOnALinkThatGotFaster(t *testing.T) {
	const change, stall, end = 10 * time.Second, 12 * time.Second, 15 * time.Second
	dropped := stallRun(end, func(at time.Duration) time.Duration {
		switch {
		case at < change:
			return 1000 * ms
		case at < stall:
			return 20 * ms
		}
		return time.Hour
	})
	if len(dropped) == 0 {
		t.Fatal("not noticed")
	}
	// The first moves of all are dropped until the slow link is known.
	if n := stallBetween(dropped, 2*time.Second, stall); n != 0 {
		t.Errorf("%d moves dropped before the stall", n)
	}
	from := stall + 20*ms + stallLate + 50*ms
	if got, all := stallBetween(dropped, from, end), int((end-from)/(17*ms)); got < all {
		t.Errorf("%d of %d moves dropped", got, all)
	}
}
