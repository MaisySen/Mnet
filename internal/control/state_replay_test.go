package control

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// replayAsNewGeneration stores an old blob as a new head generation, as a
// party holding only the service secret can through Multies' PUT route.
func replayAsNewGeneration(t *testing.T, fake *fakeMultiesService, old fakeStateRow) {
	t.Helper()
	head := fake.state.headRow(fixtureScope)
	srv := httptest.NewServer(http.HandlerFunc(fake.state.serve))
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/mnet/service/state?scope="+fixtureScope, bytes.NewReader([]byte(old.data)))
	req.Header.Set("Authorization", "Bearer "+fixtureServiceSecret)
	req.Header.Set("X-Mnet-State-Base", strconv.FormatInt(head.generation, 10))
	req.Header.Set("X-Mnet-State-Claim", "true")
	req.Header.Set("X-Mnet-State-Write-Id", "AAAAAAAAAAAAAAAAAAAAAA")
	req.Header.Set("X-Mnet-State-Writer", "BBBBBBBBBBBBBBBBBBBBBB")
	req.Header.Set("X-Mnet-State-Sha256", stateChecksum(old.data))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("replay PUT: %d", res.StatusCode)
	}
}

// The review's case: someone with only the service secret stores an older
// sealed blob as the newest generation. A server must not take it as the
// truth (a removed device and a deleted auth key would come back with
// their old credentials): it stays loading and writes nothing. An operator
// who restores an old generation on purpose names it for one start.
func TestRemoteOldBlobReplayedAsNewGenerationIsRefused(t *testing.T) {
	fake := newFakeMulties(t)
	key := newStateKeyText(t)
	a := newRemote(t, fake, key)
	if !a.boot(t) {
		t.Fatal("not ready")
	}
	ak, err := a.st.CreateAuthKey(a.st.Network("home").ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	rec := serve(a.s, http.MethodPost, "/api/join", joinBody("home", "laptop", 7, ak.Key), nil)
	var joined netmap.JoinResponse
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &joined) != nil {
		t.Fatalf("join %d %s", rec.Code, rec.Body)
	}
	old := fake.state.headRow(fixtureScope)
	if err := a.st.DeleteNode(joined.NodeID); err != nil {
		t.Fatal(err)
	}
	if err := a.st.DeleteAuthKey(ak.ID); err != nil {
		t.Fatal(err)
	}
	replayAsNewGeneration(t, fake, old)

	b := newRemote(t, fake, key)
	puts := fake.state.putCount()
	for i := 0; i < 3; i++ {
		if b.boot(t) {
			t.Fatal("a replayed old blob was loaded")
		}
	}
	if b.mode() != modeLoading || fake.state.putCount() != puts || len(b.st.Networks()) != 0 {
		t.Fatalf("mode %s, %d writes", b.mode(), fake.state.putCount()-puts)
	}
	if code, _ := mapFor(t, b.s, joined); code != http.StatusServiceUnavailable {
		t.Fatalf("the removed device's old credential: %d", code)
	}

	// The operator restores that generation on purpose for one start.
	restored := newRemote(t, fake, key, func(o *RemoteStateOptions) { o.AcceptGeneration = old.generation })
	if !restored.boot(t) {
		t.Fatal("the named generation was not accepted")
	}
	if len(restored.st.Snapshot().AuthKeys) != 1 {
		t.Fatal("the restored registry is not the named generation's")
	}
	// Its first write seals the registry as the new generation, so the
	// next start needs nothing named.
	if code, _ := mapFor(t, restored.s, joined); code != http.StatusOK {
		t.Fatalf("restored device: %d", code)
	}
	if !newRemote(t, fake, key).boot(t) {
		t.Fatal("the next start after a restore did not load the state")
	}
}
