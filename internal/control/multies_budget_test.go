package control

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// beginFrom starts an attempt from a client address and returns the
// answer, the nonce and this device's proof.
func (d fixtureDevice) beginFrom(t *testing.T, s *Server, addr string) (*httptest.ResponseRecorder, string, string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "https://control.test/api/multies/enroll/begin", bytes.NewReader([]byte(`{"pubkey":"`+d.pubKey+`"}`)))
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = addr
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		return rec, "", ""
	}
	var got struct {
		Nonce     string `json:"nonce"`
		ServerKey string `json:"server_key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return rec, got.Nonce, d.proofFor(t, got.Nonce, got.ServerKey)
}

func enrollFrom(s *Server, addr string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, "https://control.test/api/multies/enroll", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = addr
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	return rec
}

// The review's case: clients with no credential, from a few addresses, each with its own key and a made-up add code, make control
// call Multies' redeem route. All exchange and redeem calls together are
// capped at 120 a minute with a burst of 40; over it the app gets 429 and
// its attempt is kept for a later try.
func TestMultiesExchangeAndRedeemCallsAreCappedTogether(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, clock := multiesServer(t, fake)
	s.multiesLim = newIPLimiters(6000, 6000) // per-address pacing is not what this checks
	var limited []struct {
		addr, nonce, proof string
		d                  fixtureDevice
		code               string
	}
	reached, refused := 0, 0
	// 100 attempts from 20 addresses: few enough per address that the
	// attempts the cap keeps open stay under the per-address bound.
	for ip := 1; ip <= 20; ip++ {
		addr := fmt.Sprintf("203.0.113.%d:4000", ip)
		for i := 0; i < 5; i++ {
			d := newFixtureDevice(t)
			rec, nonce, proof := d.beginFrom(t, s, addr)
			if rec.Code != http.StatusOK {
				t.Fatalf("begin from %s: %d %s", addr, rec.Code, rec.Body)
			}
			code := fmt.Sprintf("made-up-code-%08d-%02d", i, ip)
			rec = enrollFrom(s, addr, d.addCodeBody(nonce, proof, code))
			switch rec.Code {
			case http.StatusTooManyRequests:
				refused++
				if rec.Header().Get("Retry-After") == "" {
					t.Fatal("a capped enrollment does not say when to retry")
				}
				limited = append(limited, struct {
					addr, nonce, proof string
					d                  fixtureDevice
					code               string
				}{addr, nonce, proof, d, code})
			case http.StatusForbidden:
				reached++
			default:
				t.Fatalf("enroll: %d %s", rec.Code, rec.Body)
			}
		}
	}
	if got := fake.count("redeem"); got != 40 || reached != 40 || refused != 60 {
		t.Fatalf("redeem calls reaching Multies: %d (403: %d, 429: %d), want the burst of 40", got, reached, refused)
	}
	// A path A sign-in shares the same cap.
	phone := newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	rec, nonce, proof := phone.beginFrom(t, s, "198.51.100.1:4000")
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	if rec := enrollFrom(s, "198.51.100.1:4000", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID)); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("exchange over the cap: %d", rec.Code)
	}
	// Half a minute refills 60 calls, of which the budget holds at most
	// its burst of 40. A refused attempt is still good for its retry.
	clock.Advance(30 * time.Second)
	if rec := enrollFrom(s, "198.51.100.1:4000", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID)); rec.Code != http.StatusOK {
		t.Fatalf("retry of a capped sign-in: %d %s", rec.Code, rec.Body)
	}
	for _, l := range limited[:39] {
		if rec := enrollFrom(s, l.addr, l.d.addCodeBody(l.nonce, l.proof, l.code)); rec.Code != http.StatusForbidden {
			t.Fatalf("retry after the refill: %d %s", rec.Code, rec.Body)
		}
	}
	if got := fake.count("redeem"); got != 79 {
		t.Fatalf("redeem calls after the refill: %d", got)
	}
	l := limited[39]
	if rec := enrollFrom(s, l.addr, l.d.addCodeBody(l.nonce, l.proof, l.code)); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("41st call in the refilled half minute: %d", rec.Code)
	}
}

// One client address may hold at most 8 begun enrollments at once; others
// are not affected, and finishing one makes room.
func TestMultiesEnrollAttemptsArePerAddressBounded(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, clock := multiesServer(t, fake)
	phone := newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	const busy = "203.0.113.9:4000"
	_, nonce, proof := phone.beginFrom(t, s, busy)
	for i := 1; i < maxEnrollAttemptsPerAddress; i++ {
		if rec, _, _ := newFixtureDevice(t).beginFrom(t, s, busy); rec.Code != http.StatusOK {
			t.Fatalf("attempt %d from one address: %d", i+1, rec.Code)
		}
	}
	rec, _, _ := newFixtureDevice(t).beginFrom(t, s, busy)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || maxEnrollAttemptsPerAddress != 8 {
		t.Fatalf("attempt %d from one address: %d", maxEnrollAttemptsPerAddress+1, rec.Code)
	}
	if rec, _, _ := newFixtureDevice(t).beginFrom(t, s, "203.0.113.10:4000"); rec.Code != http.StatusOK {
		t.Fatalf("another address: %d", rec.Code)
	}
	if rec := enrollFrom(s, busy, phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID)); rec.Code != http.StatusOK {
		t.Fatalf("finishing an attempt: %d %s", rec.Code, rec.Body)
	}
	if rec, _, _ := newFixtureDevice(t).beginFrom(t, s, busy); rec.Code != http.StatusOK {
		t.Fatalf("after one finished: %d", rec.Code)
	}
	clock.Advance(enrollAttemptLifetime + time.Second)
	for i := 0; i < maxEnrollAttemptsPerAddress; i++ {
		if rec, _, _ := newFixtureDevice(t).beginFrom(t, s, busy); rec.Code != http.StatusOK {
			t.Fatalf("after the attempts expired, %d: %d", i, rec.Code)
		}
	}
}

// Limits per client address are checked before the cap for everyone: one
// address hammering Multies with made-up codes gets at most 10 calls a
// minute through, requests refused for a bad proof or by the per-address
// limits use none of the shared cap, and other addresses keep joining.
func TestOneAddressHammeringDoesNotStopOthersJoining(t *testing.T) {
	fake := newFakeMulties(t)
	s, _, _ := multiesServer(t, fake)
	s.multiesLim = newIPLimiters(6000, 6000) // the request pacing per address is not what this checks
	const noisy = "203.0.113.66:4000"
	limited := 0
	for i := 0; i < 60; i++ {
		d := newFixtureDevice(t)
		rec, nonce, proof := d.beginFrom(t, s, noisy)
		if rec.Code == http.StatusTooManyRequests {
			continue // 8 begun attempts held open
		}
		rec = enrollFrom(s, noisy, d.addCodeBody(nonce, proof, fmt.Sprintf("made-up-code-%010d", i)))
		if rec.Code == http.StatusTooManyRequests {
			limited++
			if rec.Header().Get("Retry-After") == "" {
				t.Fatal("no Retry-After")
			}
		}
	}
	if got := fake.count("redeem"); got != multiesCallsPerAddress || multiesCallsPerAddress != 10 {
		t.Fatalf("one address made %d calls to Multies, want %d", got, multiesCallsPerAddress)
	}
	if limited == 0 {
		t.Fatal("the address was never told to wait")
	}

	// Wrong proofs from many addresses cost nothing.
	for i := 0; i < 50; i++ {
		addr := fmt.Sprintf("198.18.0.%d:4000", i+1)
		d := newFixtureDevice(t)
		_, nonce, _ := d.beginFrom(t, s, addr)
		if rec := enrollFrom(s, addr, d.addCodeBody(nonce, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "made-up-code-0000000000")); rec.Code != http.StatusForbidden {
			t.Fatalf("wrong proof: %d", rec.Code)
		}
	}
	if got := fake.count("redeem"); got != multiesCallsPerAddress {
		t.Fatalf("wrong proofs reached Multies: %d calls", got)
	}

	// Someone else joins.
	phone := newFixtureDevice(t)
	fake.approve("fixture-code-0000000001", withChallenge(teamA))
	_, nonce, proof := phone.beginFrom(t, s, "198.51.100.7:4000")
	if rec := enrollFrom(s, "198.51.100.7:4000", phone.handoffBody(nonce, proof, "fixture-code-0000000001", teamA.workspaceID)); rec.Code != http.StatusOK {
		t.Fatalf("another address joining: %d %s", rec.Code, rec.Body)
	}
	// What the noisy address could not use is still there for others: the
	// shared burst of 40 holds 29 more calls, then refuses.
	for i := 0; i < 29; i++ {
		addr := fmt.Sprintf("192.0.2.%d:4000", i/9+1)
		d := newFixtureDevice(t)
		_, nonce, proof := d.beginFrom(t, s, addr)
		if rec := enrollFrom(s, addr, d.addCodeBody(nonce, proof, fmt.Sprintf("other-code-%012d", i))); rec.Code != http.StatusForbidden {
			t.Fatalf("call %d from other addresses: %d", i, rec.Code)
		}
	}
	d := newFixtureDevice(t)
	_, nonce, proof = d.beginFrom(t, s, "192.0.2.200:4000")
	if rec := enrollFrom(s, "192.0.2.200:4000", d.addCodeBody(nonce, proof, "other-code-999999999999")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("41st call in the burst: %d", rec.Code)
	}
}
