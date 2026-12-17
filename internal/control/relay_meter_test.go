package control

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestRelayMeterSlowsEveryDeviceNearTheAllowanceUntilNextMonth(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	m := &relayMeter{now: func() time.Time { return now }, limit: 100_000_000}
	for {
		if _, _, saving := m.status(); saving {
			break
		}
		if ok, _ := m.charge("a", 1400); !ok {
			t.Fatal("a packet was refused before the allowance was nearly used")
		}
	}
	if use, _, _ := m.status(); use.Bytes < 90_000_000 || use.Bytes > 90_010_000 {
		t.Fatalf("saving began at %d bytes", use.Bytes)
	}
	passed := func(source string, seconds int) (bytes int) {
		for i := 0; i < seconds*100; i++ {
			if ok, _ := m.charge(source, 1400); ok {
				bytes += 1400
			}
			now = now.Add(10 * time.Millisecond)
		}
		return bytes
	}
	for _, source := range []string{"a", "b"} {
		got := passed(source, 60)
		if most := relaySaveBurst + 61*relaySaveRate; got > most || got < 60*relaySaveRate {
			t.Fatalf("device %s relayed %d bytes in a minute while saving, want %d to %d", source, got, 60*relaySaveRate, most)
		}
	}
	now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if use, _, saving := m.status(); saving || use.Bytes != 0 || use.Month != "2027-01" {
		t.Fatalf("new month: %+v saving %v", use, saving)
	}
	if got := passed("a", 1); got != 100*1400 {
		t.Fatalf("slowed down in a new month: %d bytes", got)
	}
}

func TestRelayMeterWithoutAnAllowanceOnlyCounts(t *testing.T) {
	m := &relayMeter{}
	marks := 0
	for i := 0; i < 2000; i++ {
		ok, mark := m.charge("a", 1400)
		if !ok {
			t.Fatal("refused without an allowance")
		}
		if mark {
			marks++
		}
	}
	if use, _, saving := m.status(); saving || use.Bytes != 2000*(1400+relayFrameCost) || marks != 2 {
		t.Fatalf("bytes %d, marks %d, saving %v", use.Bytes, marks, saving)
	}
}

func TestRelayCountSurvivesARestartAndLeavesTheRegistryAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := s.durableHashLocked()
	for i := 0; i < 1000; i++ {
		s.ChargeRelay("node", 1400)
	}
	if s.durableHashLocked() != hash {
		t.Fatal("relayed traffic counts as a change to the devices and would be saved before every reply")
	}
	if s.volatileSeq == s.savedSeq {
		t.Fatal("relayed traffic was not marked for the next flush")
	}
	if _, err := s.CreateNetwork("office"); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if use, _, _ := again.relay.status(); use.Bytes != 1000*(1400+relayFrameCost) {
		t.Fatalf("after a restart: %d bytes", use.Bytes)
	}
	// The sealed copy kept in Multies holds the same number.
	b, err := json.Marshal(s.storedViewLocked(true))
	if err != nil {
		t.Fatal(err)
	}
	data, err := loadStateData(b)
	if err != nil || data.RelayUse == nil || data.RelayUse.Bytes != 1000*(1400+relayFrameCost) {
		t.Fatalf("stored view: %+v, %v", data.RelayUse, err)
	}
}
