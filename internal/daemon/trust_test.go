package daemon

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/bootclock"
)

// However many ask, one poll is wanted at a time and at most one a second.
// (Security review, December 2026.)
func TestAskNowIsBounded(t *testing.T) {
	d, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	polls := 0
	crowd := func(long time.Duration) {
		for end := time.Now().Add(long); time.Now().Before(end); time.Sleep(time.Millisecond) {
			d.AskNow()
			select {
			case <-d.ask:
				polls++
			default:
			}
		}
	}
	crowd(1300 * time.Millisecond)
	if polls != 1 {
		t.Fatalf("%d polls while the first is on its way", polls)
	}
	d.forcedBegins()
	d.forcedDone()
	crowd(700 * time.Millisecond)
	if polls != 1 {
		t.Fatal("a second poll within a second")
	}
	crowd(700 * time.Millisecond)
	if polls != 2 {
		t.Fatalf("%d polls, want the second", polls)
	}
}

// A session that doubts asks once, however many look. While that fails the
// poll is repeated at the retry pace, so a silent server gets five polls for
// one doubt. A fresh answer ends the doubt, and the next doubt asks again. The
// age of an answer counts from the question.
func TestDoubtAsksOnceAndRepeatsAFailedPollFourTimes(t *testing.T) {
	d, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var moved time.Duration
	t.Cleanup(func() { bootclock.Skip(-moved) })
	pass := func(by time.Duration) { moved += by; bootclock.Skip(by) }
	var doubt Doubt
	sent := bootclock.Running()
	pass(50 * time.Second) // the poll waited for a change
	d.noteAnswered(sent)
	if age := d.ConfirmedFor(); age < 50*time.Second {
		t.Fatalf("the answer is %s old", age)
	}
	for round := 1; round <= 2; round++ {
		if !d.Trusted(&doubt, false, 0) {
			t.Fatal("ended with a good answer")
		}
		pass(ConfirmLimit)
		polls := 0
		for again := true; again; again = d.doubted() {
			if polls > 0 {
				polls++ // the poll loop repeats it
			}
			for i := 0; i < 1000; i++ {
				if !d.Trusted(&doubt, false, 0) {
					t.Fatal("ended before the server could answer")
				}
				select {
				case <-d.ask:
					polls++
				default:
				}
			}
			d.forcedDone() // it failed
			d.mu.Lock()
			d.forcedAt = time.Time{}
			d.mu.Unlock()
			pass(retryEvery)
		}
		if polls != 5 {
			t.Fatalf("round %d: %d polls", round, polls)
		}
		if d.Trusted(&doubt, false, 0) {
			t.Fatal("goes on without an answer")
		}
		d.noteAnswered(bootclock.Running())
	}
}

// newTrusted is a daemon that the server has just answered, and a way to
// move the time its answer ages by.
func newTrusted(t *testing.T) (*Daemon, func(time.Duration)) {
	t.Helper()
	d, err := New(Config{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var moved time.Duration
	t.Cleanup(func() { d.Close(); bootclock.Skip(-moved) })
	d.noteAnswered(bootclock.Running())
	return d, func(by time.Duration) { moved += by; bootclock.Skip(by) }
}

// The device falls asleep in the middle of a look at a running session, which
// just then waits for the daemon's lock. The doubt begins when it is awake
// again: the server still gets its moment.
func TestSleepDuringALookLeavesTimeToAsk(t *testing.T) {
	d, pass := newTrusted(t)
	var doubt Doubt
	first := make(chan bool)
	d.mu.Lock()
	go func() { first <- d.Trusted(&doubt, false, 0) }()
	time.Sleep(50 * time.Millisecond) // it waits for the lock now
	pass(ConfirmLimit)
	d.mu.Unlock()
	if !<-first || !d.Trusted(&doubt, false, 0) {
		t.Fatal("ended before the server could answer")
	}
	pass(ConfirmWait)
	if d.Trusted(&doubt, false, 0) {
		t.Fatal("goes on without an answer")
	}
}

// A doubt may begin when no poll can be asked for: one was begun less than a
// second ago, or is still on its way and brings an answer from before the
// sleep. A later look asks then, and only one.
func TestDoubtAsksAsSoonAsItCan(t *testing.T) {
	for _, onItsWay := range []bool{false, true} {
		t.Run(map[bool]string{false: "just answered", true: "on its way"}[onItsWay], func(t *testing.T) {
			d, pass := newTrusted(t)
			var doubt Doubt
			asks := func() (n int) {
				t.Helper()
				for range 100 {
					if !d.Trusted(&doubt, false, 0) {
						t.Fatal("ended before the server was asked")
					}
					select {
					case <-d.ask:
						n++
					default:
					}
				}
				return n
			}
			lastBegan := func(at time.Time) { d.mu.Lock(); d.forcedAt = at; d.mu.Unlock() }
			d.AskNow()
			<-d.ask
			lastBegan(time.Now().Add(time.Hour)) // less than a second ago, however slow the machine
			sent := bootclock.Running()
			answered := func() { d.forcedDone(); d.noteAnswered(sent) }
			if !onItsWay {
				answered()
			}
			pass(ConfirmLimit)
			if n := asks(); n != 0 {
				t.Fatalf("asked %d times within a second", n)
			}
			if onItsWay {
				answered()
			}
			lastBegan(time.Time{})
			if n := asks(); n != 1 {
				t.Fatalf("asked %d times, want 1", n)
			}
			d.forcedDone() // the server is silent
			lastBegan(time.Time{})
			if n := asks(); n != 0 {
				t.Fatalf("asked %d times more", n)
			}
		})
	}
}

// The answer to a poll from before the sleep comes just as somebody asks. It
// is too old to be what they asked for.
func TestOldAnswerIsNotWhatWasAskedFor(t *testing.T) {
	d, pass := newTrusted(t)
	d.AskNow()
	<-d.ask
	var doubt Doubt
	pass(ConfirmLimit)
	if !d.Trusted(&doubt, false, 0) || !d.doubted() {
		t.Fatal("a failed poll is not repeated while a session doubts")
	}
	sent := bootclock.Running()
	d.noteAnswered(sent)
	if d.doubted() {
		t.Fatal("the doubt outlives a new answer")
	}
	m := workspaceMap()
	if d.takeAnswer(context.Background(), m, sent, true) || d.forcing {
		t.Fatal("asks again after a new answer")
	}
	d.mu.Lock()
	d.forcedAt = time.Time{}
	d.mu.Unlock()
	d.AskNow()
	<-d.ask
	pass(ConfirmLimit)
	if d.takeAnswer(context.Background(), m, sent, false) {
		t.Fatal("asks again when nobody asked")
	}
	if !d.takeAnswer(context.Background(), m, sent, true) || !d.forcing {
		t.Fatal("an old answer was taken for a new one")
	}
	if age := d.ConfirmedFor(); age < ConfirmLimit {
		t.Fatalf("the old answer counts as %s old", age)
	}
}

// The same with a server and the daemon's own poll: the device sleeps twice
// within a second.
func TestSleepRightAfterAnAnswerAsksAgain(t *testing.T) {
	p := newMeshPair(t, true)
	var moved time.Duration
	t.Cleanup(func() { bootclock.Skip(-moved) })
	sleeps := func() {
		for p.host.ConfirmedFor() < ConfirmLimit {
			bootclock.Skip(time.Hour)
			moved += time.Hour
		}
	}
	sleeps()
	if !p.host.Confirm() {
		t.Fatal("no answer")
	}
	sleeps()
	var doubt Doubt
	for end := time.Now().Add(6 * time.Second); p.host.ConfirmedFor() >= ConfirmLimit; time.Sleep(10 * time.Millisecond) {
		if !p.host.Trusted(&doubt, false, 0) {
			t.Fatal("ended")
		}
		if time.Now().After(end) {
			t.Fatal("the server is not asked")
		}
	}
}

// Pictures, taps and the watcher look at one session at the same time. The
// answer comes while they doubt: one that finds it new does not end the
// session for one that still found it old, and none leaves a doubt behind that
// the answer has ended. The order is not forced, only tried
// very often: a pass on a slow machine proves little.
func TestAnswerDuringSeveralLooksEndsNothing(t *testing.T) {
	d, pass := newTrusted(t)
	var doubt Doubt
	for round, end := 1, time.Now().Add(time.Second); time.Now().Before(end); round++ {
		pass(ConfirmLimit)
		var ended atomic.Bool
		var looks sync.WaitGroup
		for range 8 {
			looks.Go(func() {
				for range 100 {
					if !d.Trusted(&doubt, false, 0) {
						ended.Store(true)
					}
				}
			})
		}
		d.noteAnswered(bootclock.Running())
		looks.Wait()
		if ended.Load() {
			t.Fatalf("round %d: ended although the server answered", round)
		}
		if d.doubted() {
			t.Fatalf("round %d: the poll loop still takes the session for one that doubts", round)
		}
		if !d.Trusted(&doubt, false, 0) {
			t.Fatal("ended with a good answer")
		}
	}
}
