package daemon

import (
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

// A session that doubts asks once; a fresh answer ends the doubt, and the
// next doubt asks again. The age of an answer counts from the question.
func TestTrustedAsksOncePerDoubt(t *testing.T) {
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
		asks := 0
		for i := 0; i < 1000; i++ {
			if !d.Trusted(&doubt, false, 0) {
				t.Fatal("ended before the server could answer")
			}
			select {
			case <-d.ask:
				asks++
				d.forcedDone()
				d.mu.Lock()
				d.forcedAt = time.Time{}
				d.mu.Unlock()
			default:
			}
		}
		if asks != 1 {
			t.Fatalf("round %d: asked %d times", round, asks)
		}
		pass(ConfirmWait)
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

// Pictures, taps and the watcher look at one session at the same time. The
// answer comes while they doubt: one that finds it new does not end the
// session for one that still found it old.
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
		if !d.Trusted(&doubt, false, 0) {
			t.Fatal("ended with a good answer")
		}
	}
}
