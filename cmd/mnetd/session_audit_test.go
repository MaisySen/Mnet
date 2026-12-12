package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Refusals record a name claimed by an unauthenticated socket (hello metadata
// may be 16 KiB). The audit file must keep bounded, printable evidence instead
// of storing whatever that peer chose.
func TestSessionAuditBoundsUnverifiedPeerText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.jsonl")
	audit := &sessionLogger{path: path}
	hostile := "evil\x1b[2J\r\nforged accept\u009b‮" + strings.Repeat("A", 16000)
	audit.log(sessionAudit{Event: "refuse", Viewer: hostile, SourceIP: "100.64.0.7", Reason: "current peer identity unavailable or ambiguous"})
	audit.log(sessionAudit{Event: "accept", Viewer: "laptop-2", SourceIP: "100.64.0.8"})
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(rows) != 2 {
		t.Fatalf("2 audit events stored as %d lines", len(rows))
	}
	var refused, accepted sessionAudit
	if err := json.Unmarshal([]byte(rows[0]), &refused); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(rows[1]), &accepted); err != nil {
		t.Fatal(err)
	}
	if len(rows[0]) > 512 {
		t.Fatalf("one refused hello stored %d audit bytes", len(rows[0]))
	}
	for _, r := range refused.Viewer {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x202e {
			t.Fatalf("control character %U stored from an unverified hello", r)
		}
	}
	if !strings.HasPrefix(refused.Viewer, "evil") || refused.SourceIP != "100.64.0.7" || refused.Event != "refuse" || refused.Reason == "" {
		t.Fatalf("refusal evidence lost: %+v", refused)
	}
	if accepted.Viewer != "laptop-2" || accepted.SourceIP != "100.64.0.8" || accepted.Event != "accept" {
		t.Fatalf("verified record changed: %+v", accepted)
	}
}
