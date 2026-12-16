package control

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeStateStore stands in for Multies' state routes (contract Addendum 2 B)
// for tests only: decisions a to d on one scope's rows, with hooks to make
// it fail, hold or lose answers.
type fakeStateStore struct {
	t  *testing.T
	mu sync.Mutex

	rows   map[string][]fakeStateRow // scope -> rows, oldest first
	active bool                      // an enrollment is active: no row means state_missing

	getStatus     int           // forced status for GET
	putStatus     int           // forced status for PUT
	getDelay      time.Duration // GET waits this long first
	getBody       string        // when set, served instead of the head's blob (checksum kept)
	badChecksum   bool          // serve a wrong X-Mnet-State-Sha256
	storeThenFail int           // the answers of the next n PUTs that succeed (stored or a retry of a stored one) are lost: 503 instead
	hold          chan struct{} // when set, a PUT waits for it before deciding
	holding       chan struct{} // receives once per PUT that waits on hold

	gets  int
	puts  []fakeStatePut
	force []bool // X-Mnet-State-Init: force per GET
}

type fakeStateRow struct {
	generation, epoch int64
	writeID, writer   string
	sha               string
	data              string
}

type fakeStatePut struct {
	base    int64
	epoch   string // "" for a claim
	claim   bool
	writeID string
	writer  string
	blob    string
	status  int
}

func newFakeStateStore(t *testing.T) *fakeStateStore {
	return &fakeStateStore{t: t, rows: map[string][]fakeStateRow{}}
}

var fakeStateIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)
var fakeStateIntPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,14})$`)

// fakeStateBody is ^[A-Za-z0-9_-]{60,900000}$, which Go's regexp cannot
// spell with a repeat that large.
func fakeStateBody(s string) bool {
	if len(s) < 60 || len(s) > stateMaxChars {
		return false
	}
	return strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") == ""
}

func fakeStateError(w http.ResponseWriter, status int, code string, extra map[string]any) {
	body := map[string]any{"error": map[string]string{"code": code, "message": "fixture message"}}
	for k, v := range extra {
		body[k] = v
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func (f *fakeStateStore) head(scope string) fakeStateRow {
	rows := f.rows[scope]
	if len(rows) == 0 {
		return fakeStateRow{}
	}
	return rows[len(rows)-1]
}

func (f *fakeStateStore) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	if r.Header.Get("Authorization") != "Bearer "+fixtureServiceSecret || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	scopes := r.URL.Query()["scope"]
	if len(scopes) != 1 || !ValidStateScope(scopes[0]) {
		fakeStateError(w, 400, "invalid_request", nil)
		return
	}
	scope := scopes[0]
	switch r.Method {
	case http.MethodGet:
		f.serveGet(w, r, scope)
	case http.MethodPut:
		f.servePut(w, r, scope, string(raw))
	default:
		fakeStateError(w, 404, "not_found", nil)
	}
}

func (f *fakeStateStore) serveGet(w http.ResponseWriter, r *http.Request, scope string) {
	f.mu.Lock()
	f.gets++
	f.force = append(f.force, r.Header.Get("X-Mnet-State-Init") == "force")
	delay, status := f.getDelay, f.getStatus
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
		io.WriteString(w, `{"error":{"code":"fixture","message":"fixture upstream detail"}}`)
		return
	}
	rows := f.rows[scope]
	if len(rows) == 0 {
		if f.active && r.Header.Get("X-Mnet-State-Init") != "force" {
			fakeStateError(w, http.StatusConflict, "state_missing", nil)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("X-Mnet-State-Exists", "false")
		w.WriteHeader(200)
		return
	}
	head := rows[len(rows)-1]
	body := head.data
	if f.getBody != "" {
		body = f.getBody
	}
	sum := stateChecksum(body)
	if f.badChecksum {
		sum = stateChecksum(body + "x")
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain")
	h.Set("X-Mnet-State-Exists", "true")
	h.Set("X-Mnet-State-Generation", strconv.FormatInt(head.generation, 10))
	h.Set("X-Mnet-State-Epoch", strconv.FormatInt(head.epoch, 10))
	h.Set("X-Mnet-State-Write-Id", head.writeID)
	h.Set("X-Mnet-State-Sha256", sum)
	w.WriteHeader(200)
	io.WriteString(w, body)
}

func (f *fakeStateStore) servePut(w http.ResponseWriter, r *http.Request, scope, blob string) {
	h := r.Header
	base, epoch, claim := h.Get("X-Mnet-State-Base"), h.Get("X-Mnet-State-Epoch"), h.Get("X-Mnet-State-Claim")
	put := fakeStatePut{epoch: epoch, claim: claim == "true", writeID: h.Get("X-Mnet-State-Write-Id"), writer: h.Get("X-Mnet-State-Writer"), blob: blob}
	put.base, _ = strconv.ParseInt(base, 10, 64)
	record := func(status int) {
		put.status = status
		f.puts = append(f.puts, put)
	}
	f.mu.Lock()
	hold, holding := f.hold, f.holding
	f.mu.Unlock()
	if hold != nil {
		if holding != nil {
			holding <- struct{}{}
		}
		<-hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.putStatus != 0 {
		record(f.putStatus)
		w.WriteHeader(f.putStatus)
		io.WriteString(w, `{"error":{"code":"fixture","message":"fixture upstream detail"}}`)
		return
	}
	headersOK := fakeStateIntPattern.MatchString(base) && (epoch == "") != (claim == "") && (claim == "" || claim == "true") &&
		(epoch == "" || fakeStateIntPattern.MatchString(epoch)) && fakeStateIDPattern.MatchString(put.writeID) && fakeStateIDPattern.MatchString(put.writer) &&
		len(h.Get("X-Mnet-State-Sha256")) == 43
	if !headersOK {
		record(400)
		fakeStateError(w, 400, "invalid_request", nil)
		return
	}
	if len(blob) > stateMaxChars {
		record(413)
		fakeStateError(w, 413, "state_too_large", nil)
		return
	}
	if !fakeStateBody(blob) || blob[:4] != "TU5T" {
		record(400)
		fakeStateError(w, 400, "invalid_request", nil)
		return
	}
	if stateChecksum(blob) != h.Get("X-Mnet-State-Sha256") {
		record(400)
		fakeStateError(w, 400, "state_checksum", nil)
		return
	}
	head := f.head(scope)
	var normalEpoch int64 = -1
	if epoch != "" {
		normalEpoch, _ = strconv.ParseInt(epoch, 10, 64)
	}
	switch {
	case head.writeID != "" && head.writeID == put.writeID: // a: retry of a stored write
		if f.storeThenFail > 0 {
			f.storeThenFail--
			record(503)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		record(200)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]int64{"generation": head.generation, "epoch": head.epoch})
		return
	case normalEpoch >= 0 && head.epoch > normalEpoch: // b
		record(409)
		fakeStateError(w, 409, "state_superseded", map[string]any{"generation": head.generation, "epoch": head.epoch})
		return
	case head.generation != put.base || (normalEpoch >= 0 && (normalEpoch != head.epoch || put.base == 0)): // c
		record(412)
		fakeStateError(w, 412, "state_conflict", map[string]any{"generation": head.generation, "epoch": head.epoch, "writeId": head.writeID})
		return
	}
	next := fakeStateRow{generation: put.base + 1, epoch: head.epoch, writeID: put.writeID, writer: put.writer, sha: h.Get("X-Mnet-State-Sha256"), data: blob}
	if put.claim {
		next.epoch = head.epoch + 1
	}
	f.rows[scope] = append(f.rows[scope], next)
	if f.storeThenFail > 0 {
		f.storeThenFail--
		record(503)
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	record(200)
	w.Header().Set("Content-Type", "application/json")
	// An added field is ignored by the client.
	json.NewEncoder(w).Encode(map[string]any{"generation": next.generation, "epoch": next.epoch, "stored": true})
}

func (f *fakeStateStore) putCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.puts)
}

func (f *fakeStateStore) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets
}

func (f *fakeStateStore) lastPut() fakeStatePut {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.puts) == 0 {
		f.t.Fatal("no PUT")
	}
	return f.puts[len(f.puts)-1]
}

// headRow is the newest stored row of scope.
func (f *fakeStateStore) headRow(scope string) fakeStateRow {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.head(scope)
}

func (f *fakeStateStore) set(apply func(f *fakeStateStore)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	apply(f)
}
