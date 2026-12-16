package control

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fixtureScope = "control.test"

func fakeStateServer(t *testing.T) (*fakeStateStore, *stateClient) {
	t.Helper()
	f := newFakeStateStore(t)
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	c, err := newStateClient(srv.URL, fixtureServiceSecret, fixtureScope)
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func sealedFixture(t *testing.T, key *stateKey) string {
	t.Helper()
	blob, err := sealState(key, fixtureScope, stateEnvelope{Generation: 1, Data: []byte(`{"networks":{},"nodes":{},"auth_keys":{},"node_tokens":{},"next_ip":{}}`)})
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

func TestStateClientWritesAndReadsWithTheContractHeaders(t *testing.T) {
	f, c := fakeStateServer(t)
	key := mustStateKey(t, newStateKeyText(t))
	read, err := c.get(context.Background(), false)
	if err != nil || read.exists {
		t.Fatalf("empty scope: %+v %v", read, err)
	}
	blob := sealedFixture(t, key)
	writer, id := newStateID(), newStateID()
	gen, epoch, err := c.put(context.Background(), statePut{base: 0, claim: true, writeID: id, writer: writer, blob: blob})
	if err != nil || gen != 1 || epoch != 1 {
		t.Fatalf("claim: %d %d %v", gen, epoch, err)
	}
	p := f.lastPut()
	if !p.claim || p.epoch != "" || p.base != 0 || p.writeID != id || p.writer != writer || p.blob != blob {
		t.Fatalf("claim sent %+v", p)
	}
	// The same write id again is a retry of the stored write.
	if gen, epoch, err = c.put(context.Background(), statePut{base: 0, claim: true, writeID: id, writer: writer, blob: blob}); err != nil || gen != 1 || epoch != 1 {
		t.Fatalf("retry: %d %d %v", gen, epoch, err)
	}
	if gen, epoch, err = c.put(context.Background(), statePut{base: 1, epoch: 1, writeID: newStateID(), writer: writer, blob: blob}); err != nil || gen != 2 || epoch != 1 {
		t.Fatalf("write: %d %d %v", gen, epoch, err)
	}
	if p = f.lastPut(); p.claim || p.epoch != "1" || p.base != 1 {
		t.Fatalf("write sent %+v", p)
	}
	read, err = c.get(context.Background(), false)
	if err != nil || !read.exists || read.generation != 2 || read.epoch != 1 || read.blob != blob {
		t.Fatalf("read: %+v %v", read, err)
	}

	// Another claim on the head raises the epoch; the old epoch is
	// superseded, a stale base conflicts.
	if _, epoch, err = c.put(context.Background(), statePut{base: 2, claim: true, writeID: newStateID(), writer: newStateID(), blob: blob}); err != nil || epoch != 2 {
		t.Fatalf("second claim: %d %v", epoch, err)
	}
	_, _, err = c.put(context.Background(), statePut{base: 3, epoch: 1, writeID: newStateID(), writer: writer, blob: blob})
	if e, ok := err.(*stateCallError); !ok || e.Kind != stateSuperseded || e.Generation != 3 || e.Epoch != 2 {
		t.Fatalf("old epoch: %#v", err)
	}
	_, _, err = c.put(context.Background(), statePut{base: 2, epoch: 2, writeID: newStateID(), writer: writer, blob: blob})
	if e, ok := err.(*stateCallError); !ok || e.Kind != stateConflict || e.Generation != 3 {
		t.Fatalf("stale base: %#v", err)
	}
}

func TestStateClientReadsOnlyAWholeAnswerAsState(t *testing.T) {
	key := mustStateKey(t, newStateKeyText(t))
	f, c := fakeStateServer(t)
	f.set(func(s *fakeStateStore) {
		s.rows[fixtureScope] = []fakeStateRow{{generation: 4, epoch: 2, writeID: newStateID(), data: sealedFixture(t, key)}}
	})
	for name, apply := range map[string]func(*fakeStateStore){
		"401":          func(f *fakeStateStore) { f.getStatus = 401 },
		"404":          func(f *fakeStateStore) { f.getStatus = 404 },
		"408":          func(f *fakeStateStore) { f.getStatus = 408 },
		"429":          func(f *fakeStateStore) { f.getStatus = 429 },
		"500":          func(f *fakeStateStore) { f.getStatus = 500 },
		"503":          func(f *fakeStateStore) { f.getStatus = 503 },
		"400":          func(f *fakeStateStore) { f.getStatus = 400 },
		"302":          func(f *fakeStateStore) { f.getStatus = 302 },
		"bad checksum": func(f *fakeStateStore) { f.badChecksum = true },
	} {
		f.set(func(f *fakeStateStore) { f.getStatus, f.badChecksum = 0, false; apply(f) })
		_, err := c.get(context.Background(), false)
		if err == nil || stateKindOf(err) != stateUnreachable {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && (strings.Contains(err.Error(), "fixture upstream detail") || strings.Contains(err.Error(), fixtureServiceSecret) || strings.Contains(err.Error(), "http://")) {
			t.Errorf("%s: error carries detail: %v", name, err)
		}
	}
	f.set(func(f *fakeStateStore) { f.getStatus, f.badChecksum = 0, false })

	// No row: "none", unless an enrollment is active; force turns that back.
	f.set(func(f *fakeStateStore) { f.rows = map[string][]fakeStateRow{}; f.active = true })
	if _, err := c.get(context.Background(), false); stateKindOf(err) != stateMissing {
		t.Fatalf("state_missing: %v", err)
	}
	if read, err := c.get(context.Background(), true); err != nil || read.exists {
		t.Fatalf("forced: %+v %v", read, err)
	}

	// A timeout is unreachable.
	c.readTimeout = 50 * time.Millisecond
	f.set(func(f *fakeStateStore) { f.getDelay = time.Second })
	if _, err := c.get(context.Background(), false); stateKindOf(err) != stateUnreachable || err == nil {
		t.Fatalf("timeout: %v", err)
	}
}

func TestStateClientMalformedAnswersAreUnreachable(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"exists missing": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) },
		"exists false with a body": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Mnet-State-Exists", "false")
			io.WriteString(w, "TU5T")
		},
		"no generation": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Mnet-State-Exists", "true")
			w.Header().Set("X-Mnet-State-Sha256", stateChecksum("TU5TAAAA"))
			io.WriteString(w, "TU5TAAAA")
		},
		"409 without code": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"state_missing"}`)
		},
	} {
		srv := httptest.NewServer(handler)
		c, err := newStateClient(srv.URL, fixtureServiceSecret, fixtureScope)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.get(context.Background(), false); err == nil || stateKindOf(err) != stateUnreachable {
			t.Errorf("%s: %v", name, err)
		}
		srv.Close()
	}
}

func TestStateClientWriteFailuresAreClassified(t *testing.T) {
	key := mustStateKey(t, newStateKeyText(t))
	blob := sealedFixture(t, key)
	f, c := fakeStateServer(t)
	for status, kind := range map[int]stateErrKind{500: stateUnreachable, 503: stateUnreachable, 429: stateUnreachable, 401: stateUnreachable, 404: stateUnreachable, 400: stateRefused, 413: stateRefused} {
		f.set(func(f *fakeStateStore) { f.putStatus = status })
		_, _, err := c.put(context.Background(), statePut{base: 0, claim: true, writeID: newStateID(), writer: newStateID(), blob: blob})
		if err == nil || stateKindOf(err) != kind {
			t.Errorf("HTTP %d: %v", status, err)
		}
		if err != nil && (strings.Contains(err.Error(), "fixture upstream detail") || strings.Contains(err.Error(), blob[:40])) {
			t.Errorf("HTTP %d: error carries detail: %v", status, err)
		}
	}
	f.set(func(f *fakeStateStore) { f.putStatus = 0 })
	// The checksum is the one of the bytes sent.
	if _, _, err := c.put(context.Background(), statePut{base: 0, claim: true, writeID: newStateID(), writer: newStateID(), blob: blob}); err != nil {
		t.Fatal(err)
	}
}

func TestStateClientDoesNotFollowRedirects(t *testing.T) {
	var reached atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Store(true) }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	c, err := newStateClient(redirect.URL, fixtureServiceSecret, fixtureScope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.get(context.Background(), false); stateKindOf(err) != stateUnreachable || err == nil {
		t.Fatalf("redirected read: %v", err)
	}
	if _, _, err := c.put(context.Background(), statePut{base: 0, claim: true, writeID: newStateID(), writer: newStateID(), blob: "TU5T"}); err == nil {
		t.Fatal("redirected write succeeded")
	}
	if reached.Load() {
		t.Fatal("the redirect target was called")
	}
	if strings.Contains(c.String()+c.GoString(), fixtureServiceSecret) {
		t.Fatal("client formatting shows the secret")
	}
}
