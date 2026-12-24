package daemon

// How long this device goes by a map that the control server has not
// confirmed. A map may be used for a day, so that devices keep reaching each
// other while the server is away; but for that day nobody could be shut out.
// What happens without anyone at the device being asked therefore needs a
// server that answered just now: any answer to the map poll counts, also one
// that says nothing has changed.
//
// The poll answers at least every 50 seconds, so an answer is at most about 100
// seconds old when the next one is due. A failed poll is tried again after 2
// to 3.5 seconds. A server that restarts, or takes a minute to wake, stays
// inside the limits.
//
// What the server confirms is its own view. When only its link to Multies is
// down it goes on answering, for up to 15 minutes by its own rule, with what
// Multies said last.

import (
	"context"
	"math/rand/v2"
	"time"

	"fintex.au/mnet/internal/bootclock"
)

const (
	// ConfirmLimit is how old the server's last answer may be for Always
	// allow, for coming back to a session, and for a session that began by
	// Always allow.
	ConfirmLimit = 3 * time.Minute
	// AttendedConfirmLimit is the same for a session a person allowed.
	AttendedConfirmLimit = 10 * time.Minute
	// ConfirmWait is how long an answer is waited for when one is needed now.
	ConfirmWait = 10 * time.Second
	// askedPoll bounds one poll that somebody waits for.
	askedPoll = 4 * time.Second
)

// noteAnswered records that the server answered a poll sent at sent, by
// bootclock.Running, and that its answer is in force. The age of an answer
// counts from the question: how long it was on its way is not known.
func (d *Daemon) noteAnswered(sent time.Duration) {
	d.mu.Lock()
	d.answeredAt, d.answered = sent, true
	if bootclock.Running()-sent < ConfirmLimit {
		d.doubtUntil = 0
	}
	d.mu.Unlock()
}

// ConfirmedFor is how long ago the poll the server last answered was sent, or
// far too long when it has answered none in this run.
func (d *Daemon) ConfirmedFor() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, age := d.confirmedLocked()
	return age
}

// confirmedLocked is ConfirmedFor and the moment it is true of, by one reading
// of the clock: the device may fall asleep between two. Caller holds mu.
func (d *Daemon) confirmedLocked() (now, age time.Duration) {
	now = bootclock.Running()
	if !d.answered {
		return now, 1<<63 - 1
	}
	return now, now - d.answeredAt
}

const (
	// forcedEvery is the shortest time between two polls that do not wait
	// their turn, whoever wants them and however many do.
	forcedEvery = time.Second
	// retryEvery is the shortest time from a poll that failed to the next,
	// unless the network changes or somebody new asks.
	retryEvery = 2 * time.Second
	// forcedSpread and retrySpread are how far such a poll, and a poll after
	// a failed one, is put off at random: a server that comes back must not
	// meet every phone in the same moment.
	forcedSpread = 400 * time.Millisecond
	retrySpread  = 1500 * time.Millisecond
)

func spread(most time.Duration) time.Duration { return rand.N(most) }

// AskNow makes the map poll ask at once instead of waiting for a change. It
// returns at once, and does nothing while such a poll is on its way or was
// begun less than forcedEvery ago. It reports whether this call had it ask.
func (d *Daemon) AskNow() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.askNowLocked()
}

func (d *Daemon) askNowLocked() bool {
	if d.forcing || !d.forcedAt.IsZero() && time.Since(d.forcedAt) < forcedEvery {
		return false
	}
	select {
	case d.ask <- struct{}{}:
		d.forcing, d.forcedAt = true, time.Now()
		return true
	default:
		return false
	}
}

// forcedBegins has forcedEvery count from when the poll is really sent.
func (d *Daemon) forcedBegins() {
	d.mu.Lock()
	d.forcedAt = time.Now()
	d.mu.Unlock()
}

// forcedDone ends what AskNow began.
func (d *Daemon) forcedDone() {
	d.mu.Lock()
	d.forcing = false
	d.mu.Unlock()
}

// stillAsked is for an answer that came just as somebody asked, to a poll sent
// at sent. One sent before the device slept is too old for them: it reports
// that a poll must still be sent. Otherwise what AskNow began is done.
func (d *Daemon) stillAsked(sent time.Duration) bool {
	if bootclock.Running()-sent >= ConfirmLimit {
		return true
	}
	d.forcedDone()
	return false
}

// doubted is for the poll that follows one that failed or was cut short by a
// change of network. While a session doubts it must want an answer at once: an
// ordinary one waits for a change of the map, longer than the doubt lasts. It
// takes the place of the ordinary poll and so goes out no sooner. A server that
// stays silent gets at most five such polls for one doubt and device, the one
// Trusted asks for and one after each retryEvery within ConfirmWait, and one
// more for each change of network in that time. Sessions that begin to doubt
// together each have Trusted ask once: at most N + 4 polls for N of them.
func (d *Daemon) doubted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if bootclock.Running() >= d.doubtUntil {
		return false
	}
	select {
	case <-d.ask: // the same poll answers whoever has just asked
	default:
	}
	d.forcing = true
	return true
}

// Confirm reports whether the server has answered within ConfirmLimit. When
// it has not, it is asked now and waited for up to ConfirmWait: a phone that
// only slept gets its answer, and the map with it, before anything is decided.
func (d *Daemon) Confirm() bool {
	for end := time.Now().Add(ConfirmWait); ; time.Sleep(20 * time.Millisecond) {
		if d.ConfirmedFor() < ConfirmLimit {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		d.AskNow()
	}
}

// Doubt belongs to one running session: since when it goes by an answer that
// is too old. The daemon's mu protects it.
type Doubt struct {
	since time.Duration // by bootclock.Running, 0 without a doubt
	asked bool          // a poll was asked for in this doubt
}

// Trusted reports whether a running session may go on, as far as the age of
// the server's last answer goes. One a person allowed may outlive it longer,
// and counts from when they did, admitted by bootclock.Running: they can
// allow it without the server. A device that slept finds the answer too old
// when it wakes, so the server is asked, once, as soon as AskNow takes it, and
// given a moment. Only a poll that fails is repeated (doubted), however many
// look. ConfirmWait counts from the first look that finds the answer
// too old, not from when the server is asked.
//
// Pictures, input and the watcher of a session look at the same time, while the
// poll loop goes on. Each look is made whole in one hold of mu, so that neither
// another look nor an answer comes between what it finds and what it does.
func (d *Daemon) Trusted(doubt *Doubt, attended bool, admitted time.Duration) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now, age := d.confirmedLocked()
	limit := ConfirmLimit
	if attended {
		age, limit = min(age, now-admitted), AttendedConfirmLimit
	}
	if age < limit {
		doubt.since, doubt.asked = 0, false
		return true
	}
	if doubt.since == 0 {
		doubt.since = max(now, 1)
		d.doubtUntil = doubt.since + ConfirmWait
	}
	if !doubt.asked {
		doubt.asked = d.askNowLocked()
	}
	return now-doubt.since < ConfirmWait
}

// trustLoop keeps Always allow suspended while the server is silent, and the
// filter up to date with this device's own addresses.
func (d *Daemon) trustLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		d.checkTrust()
		d.mu.Lock()
		serves := len(d.state.AdvertiseRoutes) > 0
		d.mu.Unlock()
		if serves {
			d.reguard()
		}
	}
}

func (d *Daemon) checkTrust() {
	if d.ConfirmedFor() >= ConfirmLimit {
		d.sharing.Suspend()
	}
}

// untilAsked is untilChange that also ends when somebody needs an answer now.
func (d *Daemon) untilAsked(ctx context.Context, changes <-chan struct{}, call func(context.Context)) (moved, asked bool) {
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); call(callCtx) }()
	select {
	case <-done:
		return false, false
	case <-changes:
		moved = true
	case <-d.ask:
		asked = true
	}
	cancel()
	<-done
	return moved, asked
}
