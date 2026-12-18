package session

import (
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestPacerAveragesTheRateAndNeverLimitsADirectPath(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	const rate, frame = 125_000, 50_000
	var p pacer
	total := 0
	for i := 0; i < 60*12; i++ {
		if p.ready(now, rate) {
			p.sent(frame)
			total += frame
		}
		now = now.Add(time.Second / 12)
	}
	const seconds = 60
	if most := rate*(seconds+paceBurst) + frame; total > most {
		t.Fatalf("sent %d bytes in %d s, more than %d", total, seconds, most)
	}
	if least := rate * seconds * 9 / 10; total < least {
		t.Fatalf("sent only %d bytes in %d s, want at least %d", total, seconds, least)
	}
	for i := 0; i < 100; i++ {
		if !p.ready(now, 0) {
			t.Fatal("a direct path was limited")
		}
		p.sent(10 << 20)
	}
	if !p.ready(now, rate) {
		t.Fatal("bytes sent directly were charged to the relay")
	}
}

func TestPacerKeepsABoundedBurstAfterAQuietScreen(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var p pacer
	p.ready(now, 1000)
	now = now.Add(time.Hour)
	sent := 0
	for p.ready(now, 1000) {
		p.sent(100)
		sent += 100
	}
	if sent != 1000*paceBurst {
		t.Fatalf("burst of %d bytes after an hour, want %d", sent, 1000*paceBurst)
	}
}

// After an update larger than what was saved, the allowance is back in the
// black long before it could carry a like one again. banked tells the two
// apart.
func TestPacerBankedNeedsTheBytesSavedUp(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var p pacer
	if !p.banked(now, 1000, 2000) {
		t.Fatal("a fresh allowance does not hold its burst")
	}
	p.sent(2500) // 500 bytes overdrawn
	now = now.Add(600 * time.Millisecond)
	if !p.ready(now, 1000) || p.banked(now, 1000, 1000) {
		t.Fatal("100 bytes saved counted as 1000")
	}
	now = now.Add(time.Second)
	if !p.banked(now, 1000, 1000) {
		t.Fatal("1100 bytes saved did not count as 1000")
	}
	if !p.banked(now, 0, 1<<30) {
		t.Fatal("a direct path was limited")
	}
}

type countingCapturer struct{ asked atomic.Int64 }

func (c *countingCapturer) Capture() ([]byte, bool, error) {
	c.asked.Add(1)
	return make([]byte, 40_000), true, nil
}
func (c *countingCapturer) Geometry() (int, int) { return 720, 1600 }

// The capturer must not be asked while updates wait: asking uses up the
// latest picture, and the screen the viewer waits for would never be sent.
func TestRelayedHostWaitsBeforeItCaptures(t *testing.T) {
	run := func(rate int) int64 {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		go func() {
			buf := make([]byte, 64<<10)
			for {
				if _, err := b.Read(buf); err != nil {
					return
				}
			}
		}()
		c := &countingCapturer{}
		h := ServeHostWithOptions(newMux(a, 5), c, nil, 60, HostOptions{ScreenBytesPerSecond: func() int { return rate }})
		time.Sleep(700 * time.Millisecond)
		h.Mux.Close()
		h.Stop()
		return c.asked.Load()
	}
	limited, direct := run(20_000), run(0)
	if limited < 1 || limited > 3 {
		t.Fatalf("limited host captured %d times, want 1 to 3", limited)
	}
	if direct < 10 {
		t.Fatalf("direct host captured %d times, want at least 10", direct)
	}
}
