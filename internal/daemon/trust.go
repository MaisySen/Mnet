package daemon

// How long this device goes by a map that the control server has not
// confirmed. A map may be used for a day, so that devices keep reaching each
// other while the server is away; but for that day nobody could be shut out.
// What happens without anyone at the device being asked therefore needs a
// server that answered just now: any answer to the map poll counts, also one
// that says nothing has changed.
//
// The poll answers at least every 50 seconds. A poll that died unnoticed is
// given up after 70 and tried again every 2, so a server that restarts or
// takes a minute to wake stays well inside the limits.

import (
	"context"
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

// noteAnswered records that the server answered and its answer is in force.
func (d *Daemon) noteAnswered() {
	d.mu.Lock()
	d.answeredAt, d.answered = bootclock.Running(), true
	d.mu.Unlock()
}

// ConfirmedFor is how long ago the server last answered, or far too long when
// it has not in this run.
func (d *Daemon) ConfirmedFor() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.answered {
		return 1<<63 - 1
	}
	return bootclock.Running() - d.answeredAt
}

// AskNow makes the map poll ask at once instead of waiting for a change. It
// returns at once.
func (d *Daemon) AskNow() {
	select {
	case d.ask <- struct{}{}:
	default:
	}
}

// Confirm reports whether the server has answered within ConfirmLimit. When
// it has not, it is asked now and waited for up to ConfirmWait: a phone that
// only slept gets its answer, and the map with it, before anything is decided.
func (d *Daemon) Confirm() bool {
	if d.ConfirmedFor() < ConfirmLimit {
		return true
	}
	end := time.Now().Add(ConfirmWait)
	for asked := (time.Time{}); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if now := time.Now(); now.Sub(asked) > time.Second {
			d.AskNow()
			asked = now
		}
		if d.ConfirmedFor() < ConfirmLimit {
			return true
		}
	}
	return false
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
