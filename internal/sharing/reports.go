package sharing

// What the host has to tell Multies, through the control server, in order:
// sessions that started, reached control and ended, the latest copy of the
// Always allow list, and grants lowered here. Nothing waits for it.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"fintex.au/mnet/internal/access"
	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/netmap"
)

// maxReports bounds the queue. When it is full the oldest session report
// makes room.
const maxReports = 100

// report is one queued request. For "always" the list is filled in when it
// is sent, so the latest one goes.
type report struct {
	Op   string           `json:"op"`
	Body netmap.SharingOp `json:"body"`
	n    uint64           // which report this is, while running
	// refused counts the answers that refused it; after is when to try again.
	refused int
	after   time.Time
}

// refusedTries is how often a report about a session is sent that is refused.
// The server may not know the viewer for a moment, or not yet, and what is
// dropped is missing from the history for good.
const refusedTries = 5

type reporter struct {
	mu      sync.Mutex
	queue   []report
	count   uint64
	working bool
	wake    chan struct{}
	cancel  context.CancelFunc
	// delays replaces the waits between tries in tests.
	delays []time.Duration
	dead   bool // closed
	done   sync.WaitGroup
}

var reportDelays = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute}

func (r *reporter) load(dir string) {
	var q []report
	if readJSON(filepath.Join(dir, reportsFile), &q) && len(q) <= maxReports {
		r.queue = q
		for i := range r.queue {
			r.count++
			r.queue[i].n = r.count
		}
	}
	r.wake = make(chan struct{}, 1)
}

// add queues a report and starts sending. It does no file or network work of
// its own: the sender does.
func (r *reporter) add(h *Host, rep report) {
	r.mu.Lock()
	if r.dead {
		r.mu.Unlock()
		return
	}
	r.putLocked(rep)
	r.mu.Unlock()
	r.kick(h)
}

// putLocked adds to the queue. Caller holds mu.
func (r *reporter) putLocked(rep report) {
	if rep.Op != "session" {
		// Only the latest list, and the latest word about a target, matter.
		kept := r.queue[:0]
		for _, q := range r.queue {
			if q.Op != rep.Op || q.Body.Kind != rep.Body.Kind || q.Body.TargetID != rep.Body.TargetID {
				kept = append(kept, q)
			}
		}
		r.queue = kept
	}
	for len(r.queue) >= maxReports {
		drop := 0
		for i, q := range r.queue {
			if q.Op == "session" {
				drop = i
				break
			}
		}
		r.queue = append(r.queue[:drop], r.queue[drop+1:]...)
	}
	r.count++
	rep.n = r.count
	r.queue = append(r.queue, rep)
}

// withdraw takes back a queued grant for a target.
func (r *reporter) withdraw(kind, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := r.queue[:0]
	for _, q := range r.queue {
		if q.Op != "grant" || q.Body.Kind != kind || q.Body.TargetID != id {
			kept = append(kept, q)
		}
	}
	r.queue = kept
}

// kick starts the sender when there is something to send, or ends its wait.
func (r *reporter) kick(h *Host) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dead || len(r.queue) == 0 {
		return
	}
	if r.working {
		select {
		case r.wake <- struct{}{}:
		default:
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.working, r.cancel = true, cancel
	r.done.Add(1)
	go func() { defer r.done.Done(); r.send(ctx, h) }()
}

func (r *reporter) close() {
	r.mu.Lock()
	r.dead = true
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
	r.done.Wait()
}

func (r *reporter) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queue = nil
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
}

// send works through the queue, oldest first, and ends when it is empty or
// the server has nothing to take reports with. A report that is refused for
// good is dropped; one that got no answer is tried again before any other. One
// about a session that is refused is tried a few times more, and holds up
// only what comes after it about the same session.
func (r *reporter) send(ctx context.Context, h *Host) {
	fails := 0
	for {
		r.mu.Lock()
		if ctx.Err() != nil || r.dead {
			r.working = false
			r.mu.Unlock()
			r.kick(h) // for what was queued while this one was ending
			return
		}
		if len(r.queue) == 0 {
			r.mu.Unlock()
			h.keepReports(ctx, nil)
			r.mu.Lock()
			if len(r.queue) == 0 {
				r.working = false
				r.mu.Unlock()
				return
			}
			r.mu.Unlock()
			continue
		}
		next, later := r.nextLocked(time.Now())
		list := append([]report(nil), r.queue...)
		r.mu.Unlock()
		h.keepReports(ctx, list)
		if later > 0 {
			r.pause(ctx, later)
			continue
		}

		err := h.deliver(ctx, next)
		if ctx.Err() != nil {
			continue
		}
		wait := time.Duration(0)
		switch status := controlclient.StatusCode(err); {
		case err == nil, status >= 400 && status < 500 && status != http.StatusUnauthorized && status != http.StatusTooManyRequests && status != http.StatusRequestTimeout:
			fails = 0
			r.mu.Lock()
			if i := slices.IndexFunc(r.queue, func(q report) bool { return q.n == next.n }); i >= 0 {
				if q := &r.queue[i]; err != nil && q.Op == "session" && q.refused+1 < refusedTries {
					delays := r.waits()
					q.after = time.Now().Add(delays[min(q.refused, len(delays)-1)])
					q.refused++
				} else {
					r.queue = slices.Delete(r.queue, i, i+1)
				}
			}
			r.mu.Unlock()
			continue
		case errors.Is(err, controlclient.ErrNoSharing), errors.Is(err, controlclient.ErrUnauthorized):
			// Kept for when there is a server to take it; the next map, or
			// the next report, starts again.
			r.mu.Lock()
			r.working = false
			r.mu.Unlock()
			return
		default:
			delays := r.waits()
			asked := min(controlclient.RetryAfter(err), 5*time.Minute)
			if status == http.StatusTooManyRequests {
				// Nothing is wrong, only too fast: wait as long as told, and
				// do not let another report cut it short.
				waitFor(ctx, max(delays[0], asked))
				continue
			}
			wait = max(delays[min(fails, len(delays)-1)], asked)
		}
		if r.pause(ctx, wait) {
			fails++ // a try cut short by a new report says nothing new
		}
	}
}

// nextLocked is the first report that may be sent now, or how long until
// there is one. Caller holds mu; the queue is not empty.
func (r *reporter) nextLocked(now time.Time) (next report, later time.Duration) {
	waiting := map[string]bool{}
	for _, q := range r.queue {
		id := ""
		if q.Op == "session" {
			if id = q.Body.SessionID; waiting[id] {
				continue
			}
			if left := q.after.Sub(now); left > 0 {
				waiting[id] = true
				if later == 0 || left < later {
					later = left
				}
				continue
			}
		}
		return q, 0
	}
	return report{}, later
}

func (r *reporter) waits() []time.Duration {
	if r.delays != nil {
		return r.delays
	}
	return reportDelays
}

// pause waits for d, and reports whether nothing cut it short.
func (r *reporter) pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
		return true
	case <-r.wake:
	}
	return false
}

func waitFor(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// keepReports writes the queue down, without holding up anyone who adds to
// it. Best effort: a report that is not on disk is still sent. Once ctx has
// ended the queue is another membership's, or nobody's.
func (h *Host) keepReports(ctx context.Context, list []report) {
	h.filesMu.Lock()
	defer h.filesMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if len(list) == 0 {
		removeFile(h.dir, reportsFile)
		return
	}
	_ = writeJSON(h.dir, reportsFile, list)
}

// deliver sends one report and takes the view that answers it.
func (h *Host) deliver(ctx context.Context, rep report) error {
	body := rep.Body
	body.Op = rep.Body.Op
	if rep.Op == "always" {
		h.mu.Lock()
		list, paused, stop := h.copyLocked(), h.state.Paused, h.state.Stop
		h.mu.Unlock()
		body = netmap.SharingOp{Op: "always", Always: &list, Paused: &paused, StopSeen: &stop}
	}
	_, err := h.request(ctx, &body)
	if err == nil && rep.Op == "grant" {
		h.mu.Lock()
		for i := range h.state.Lowered {
			if l := &h.state.Lowered[i]; l.Kind == body.Kind && l.ID == body.TargetID && access.Parse(l.Level) == access.Parse(body.Level) {
				l.Sent, l.at, l.sentBy = true, h.running(), h.requests
			}
		}
		_ = h.saveLocked()
		h.mu.Unlock()
	}
	return err
}

// SessionStarted, SessionLevel and SessionEnded report one session of this
// host. They return at once.
func (h *Host) SessionStarted(id, viewerKey string, level access.Level, unattended bool) {
	h.session(netmap.SharingOp{Op: "session_start", SessionID: id, ViewerPubKey: viewerKey, Level: level.String(), Unattended: &unattended})
}

func (h *Host) SessionLevel(id string, level access.Level) {
	h.session(netmap.SharingOp{Op: "session_level", SessionID: id, Level: level.String()})
}

func (h *Host) SessionEnded(id, by string) {
	h.session(netmap.SharingOp{Op: "session_end", SessionID: id, EndedBy: by})
}

func (h *Host) session(op netmap.SharingOp) {
	if h != nil {
		h.reports.add(h, report{Op: "session", Body: op})
	}
}
