package control

// The server's side of the state kept by Multies (contract Addendum 2 E
// and G): load it before serving, answer "starting" until then, claim it
// before the first request is served, and stop serving when another
// instance takes it over.

import (
	"bufio"
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"time"
)

// startingMessage is what every gated route answers while not ready.
const startingMessage = "Mnet is starting. Try again in a moment."

// stateUngated reports the routes that answer while the state is not
// ready: the health check, the landing page and the Multies config.
func stateUngated(r *http.Request) bool {
	switch r.URL.Path {
	case "/healthz", "/":
		return true
	case "/api/multies/config":
		return r.Method == http.MethodGet || r.Method == http.MethodHead
	}
	return false
}

// stateServing reports whether this server serves its registry now. It is
// always true for the state file.
func (s *Server) stateServing() bool {
	r := s.store.remote
	return r == nil || r.currentMode() == modeReady
}

// stateRetryAfter is the Retry-After of a "starting" answer: 2 seconds when
// superseded (another instance serves), 5 while loading.
func (s *Server) stateRetryAfter() string {
	if r := s.store.remote; r != nil && r.currentMode() == modeSuperseded {
		return "2"
	}
	return "5"
}

func writeStarting(w http.ResponseWriter, retryAfter string) {
	w.Header().Set("Retry-After", retryAfter)
	writeErr(w, http.StatusServiceUnavailable, startingMessage)
}

// stateGate answers every gated route with 503 while the state is not
// ready, claims the state before the first request it lets through, and
// makes a superseded server load the state again once a request arrives
// stateSupersededWait after it was superseded.
func (s *Server) stateGate(next http.Handler) http.Handler {
	if s.store.remote == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stateUngated(r) {
			next.ServeHTTP(w, r)
			return
		}
		if retry, ok := s.stateAdmit(); !ok {
			writeStarting(w, retry)
			return
		}
		next.ServeHTTP(&stateResponse{ResponseWriter: w, s: s}, r)
	})
}

func (s *Server) stateAdmit() (string, bool) {
	rs := s.store.remote
	rs.mu.Lock()
	mode, claimed, since := rs.mode, rs.claimed, rs.supersededAt
	now := rs.now()
	rs.mu.Unlock()
	switch mode {
	case modeLoading:
		return "5", false
	case modeSuperseded:
		if now.Sub(since) >= stateSupersededWait {
			log.Printf("state: superseded for %s and still asked; loading the stored state again", stateSupersededWait)
			s.startStateBoot()
			return "5", false
		}
		return "2", false
	}
	if !claimed {
		if err := s.store.ensureClaimed(); err != nil {
			log.Printf("state: could not claim the stored state: %v", err)
			return s.stateRetryAfter(), false
		}
	}
	return "", true
}

// stateResponse keeps a request that was let through from answering 401,
// 403 or 404 about a device when the state stopped being ready while it
// ran (a long poll, a write that found itself superseded). Those become
// the "starting" answer; so does a 500 from a superseded server. A 500
// while loading stays: the change was not saved.
type stateResponse struct {
	http.ResponseWriter
	s       *Server
	wrote   bool
	swallow bool
}

func (w *stateResponse) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.wrote = true
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError:
		if mode := w.s.store.remote.currentMode(); mode != modeReady && (code != http.StatusInternalServerError || mode == modeSuperseded) {
			w.swallow = true
			h := w.ResponseWriter.Header()
			h.Del("Content-Length")
			h.Set("Content-Type", "application/json")
			h.Set("Retry-After", w.s.stateRetryAfter())
			w.ResponseWriter.WriteHeader(http.StatusServiceUnavailable)
			w.ResponseWriter.Write([]byte(`{"error":"` + startingMessage + `"}` + "\n"))
			return
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *stateResponse) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.swallow {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

func (w *stateResponse) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok && !w.swallow {
		f.Flush()
	}
}

// Hijack lets the relay upgrade to a WebSocket through the guard.
func (w *stateResponse) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("connection cannot be taken over")
	}
	w.wrote = true
	return h.Hijack()
}

// RunStateStore loads the registry Multies keeps and calls onFirstReady
// once, the first time the server is ready. For the state file it calls
// onFirstReady at once. It returns at once; loading goes on in the
// background until ctx ends.
func (s *Server) RunStateStore(ctx context.Context, onFirstReady func()) {
	if s.store.remote == nil {
		if onFirstReady != nil {
			onFirstReady()
		}
		return
	}
	s.stateMu.Lock()
	s.stateCtx, s.stateFirstReady = ctx, onFirstReady
	s.stateMu.Unlock()
	s.startStateBoot()
}

// startStateBoot starts the read loop unless it is running.
func (s *Server) startStateBoot() {
	rs := s.store.remote
	rs.mu.Lock()
	if rs.booting {
		rs.mu.Unlock()
		return
	}
	rs.booting = true
	rs.mode, rs.loaded, rs.claimed = modeLoading, false, false
	rs.mu.Unlock()
	s.stateMu.Lock()
	ctx := s.stateCtx
	s.stateMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		s.bootState(ctx)
		rs.mu.Lock()
		rs.booting = false
		rs.mu.Unlock()
	}()
}

// bootState reads until the server is ready, waiting 1, 2, 4, 8 and then
// 15 seconds after each failure.
func (s *Server) bootState(ctx context.Context) {
	backoff := s.store.remote.backoff
	for attempt := 0; ctx.Err() == nil; attempt++ {
		if s.bootStateOnce(ctx) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff[min(attempt, len(backoff)-1)]):
		}
	}
}

// bootStateOnce is one pass of contract Addendum 2 E from step 4. It
// returns true when there is nothing more to do: ready, or superseded
// while starting.
func (s *Server) bootStateOnce(ctx context.Context) bool {
	rs := s.store.remote
	read, err := rs.client.get(ctx, false)
	if err != nil && stateKindOf(err) == stateMissing {
		if !rs.initForce {
			rs.mu.Lock()
			now := rs.now()
			say := now.Sub(rs.lastMissingLog) >= time.Minute
			if say {
				rs.lastMissingLog = now
			}
			rs.mu.Unlock()
			if say {
				log.Printf("state: Multies holds no state for this server although devices are enrolled; staying in loading. Set MNET_STATE_INIT_FORCE=1 to start empty anyway")
			}
			return false
		}
		log.Printf("state: MNET_STATE_INIT_FORCE is set; starting without the state Multies says is missing")
		read, err = rs.client.get(ctx, true)
	}
	if err != nil {
		log.Printf("state: cannot read the stored state, staying in loading: %v", err)
		return false
	}
	// Multies answers: a write need not wait out an earlier failure.
	rs.mu.Lock()
	rs.failFastUntil = time.Time{}
	rs.mu.Unlock()
	if read.exists {
		data, usage, accepted, err := rs.open(read)
		if err != nil {
			log.Printf("state: %v; staying in loading", err)
			return false
		}
		s.store.loadState(data, read.generation, read.epoch, usage, len(read.blob))
		if accepted {
			// Seal the restored registry as the newest generation now, so
			// the next start needs nothing named.
			if err := s.store.ensureClaimed(); err != nil {
				log.Printf("state: the restored state could not be stored again, staying in loading: %v", err)
				rs.mu.Lock()
				rs.loaded = false
				rs.mu.Unlock()
				return false
			}
		}
	} else {
		s.store.loadState(rs.initialData(), 0, 0, stateUsage{}, 0)
		// Generation 1 is written by a claim before the server is ready.
		if err := s.store.ensureClaimed(); err != nil {
			log.Printf("state: the first save to Multies failed, staying in loading: %v", err)
			rs.mu.Lock()
			rs.loaded = false
			rs.mu.Unlock()
			return false
		}
		log.Printf("state: Multies held no state; stored generation 1")
	}
	// Devices enrolled through Multies wait for one check round, at most
	// 10 seconds, before anyone sees them. A device Multies no longer
	// allows is removed in it and never gets a map.
	if s.multies != nil && s.store.hasUnconfirmed() {
		round, cancel := context.WithTimeout(ctx, 10*time.Second)
		s.multiesRecheck(round)
		cancel()
	}
	rs.mu.Lock()
	switch {
	case rs.mode == modeSuperseded:
		rs.mu.Unlock()
		return true
	case !rs.loaded:
		rs.mu.Unlock()
		return false
	}
	rs.mode = modeReady
	gen := rs.generation
	rs.mu.Unlock()
	log.Printf("state: ready, generation %d", gen)
	s.stateMu.Lock()
	first := s.stateFirstReady
	s.stateMu.Unlock()
	if first != nil {
		s.stateReadyOnce.Do(first)
	}
	return true
}

// detachAllRelays closes every relay connection: a superseded server no
// longer decides who may talk to whom.
func (s *Server) detachAllRelays() {
	if s.hub == nil {
		return
	}
	for id := range s.hub.OnlineNodes() {
		s.hub.Detach(id)
	}
}

// RunStateFlush stores volatile changes every interval while there are
// any, until ctx ends. It does nothing for the state file.
func (s *Server) RunStateFlush(ctx context.Context, every time.Duration) {
	if s.store.remote == nil {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if s.stateServing() {
			if err := s.store.FlushState(false); err != nil {
				log.Printf("state: last-seen times and endpoints not saved: %v", err)
			}
		}
	}
}

// FlushStateOnStop is the one flush on SIGTERM: one try, at most the
// write limit of 4 seconds.
func (s *Server) FlushStateOnStop() {
	if s.store.remote == nil || !s.stateServing() {
		return
	}
	if err := s.store.FlushState(true); err != nil {
		log.Printf("state: last-seen times and endpoints not saved on stop: %v", err)
	}
}
