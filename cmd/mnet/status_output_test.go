package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"fintex.au/mnet/internal/daemon"
)

func TestJSONStatusRoundTrip(t *testing.T) {
	st := &daemon.Status{Status: "waiting-approval", Interface: "utun57", NodeName: "device \"one\"\nline", Server: "https://control.example", Network: "home", IPv4: "100.64.0.1", ApprovalURL: "https://control.example/oidc/start?token=private-fixture", LastError: "diagnostic", Peers: []daemon.PeerStatus{{Name: "peer", IPv4: "100.64.0.2"}}}
	var out bytes.Buffer
	if err := writeJSONStatus(&out, st); err != nil {
		t.Fatal(err)
	}
	var decoded daemon.Status
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal("output was not standalone JSON", err)
	}
	if decoded.Interface != st.Interface || decoded.NodeName != st.NodeName || decoded.Status != st.Status || decoded.ApprovalURL != st.ApprovalURL || len(decoded.Peers) != 1 {
		t.Fatal("status fields changed")
	}
	for _, field := range []string{`"private_key"`, `"node_token"`, `"auth_key"`} {
		if strings.Contains(out.String(), field) {
			t.Fatal("saved secret field exposed")
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("fixture write failure") }
func TestJSONStatusWriteAndFlags(t *testing.T) {
	if err := writeJSONStatus(failingWriter{}, &daemon.Status{}); err == nil {
		t.Fatal("write failure lost")
	}
	for _, args := range [][]string{{"--other"}, {"--json", "extra"}} {
		if _, err := statusJSONRequested(args); err == nil {
			t.Fatal("invalid status flag accepted")
		}
	}
	if yes, err := statusJSONRequested([]string{"--json"}); !yes || err != nil {
		t.Fatal("JSON flag rejected")
	}
	if yes, err := statusJSONRequested(nil); yes || err != nil {
		t.Fatal("default status changed")
	}
}

func TestHumanStatusActualInterface(t *testing.T) {
	for _, test := range []struct {
		name         string
		state        daemon.Status
		want, absent string
	}{
		{"actual", daemon.Status{Status: "up", Interface: "utun57", NodeName: "node", IPv4: "100.64.0.1"}, "interface: utun57\n", "interface: utun\n"},
		{"legacy", daemon.Status{Status: "up", NodeName: "node", IPv4: "100.64.0.1"}, "this node: node (100.64.0.1)\n", "interface:"},
		{"down", daemon.Status{Status: "down", Interface: "utun57"}, "status:  down\n", "interface:"},
		{"denied", daemon.Status{Status: "waiting-approval", Interface: "utun57", ApprovalURL: "https://fixture.invalid/approve"}, "interface: utun57\n", "no peers yet"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			writeHumanStatus(&out, &test.state)
			if !strings.Contains(out.String(), test.want) || strings.Contains(out.String(), test.absent) {
				t.Fatal("human status interface contract mismatch", out.String())
			}
		})
	}
}

func TestHumanPeerStatusMissingAndFutureEvidence(t *testing.T) {
	for _, tc := range []struct {
		state              string
		age                int64
		endpoint           string
		relay, online      bool
		want, status, path string
	}{
		{"unavailable", -1, "", false, false, "unavailable", "unknown", "unknown"},
		{"clock-skew", -1, "127.0.0.1:1234", false, false, "clock skew", "unknown", "direct"},
		{"never", -1, "127.0.0.1:1234", false, false, "never", "offline", "direct"},
		{"recent", 0, "127.0.0.1:1234", false, true, "0s ago", "online", "direct"},
		{"stale", 180, "relay://fixture", true, false, "180s ago", "offline", "relay"},
		{"recent", 42, "", false, true, "42s ago", "online", "unknown"},
		// Older daemons omit handshake_state. Preserve their age/sentinel display.
		{"", -1, "127.0.0.1:1234", false, false, "never", "offline", "direct"},
		{"", 1, "127.0.0.1:1234", false, true, "1s ago", "online", "direct"},
	} {
		t.Run(tc.state+tc.want+tc.path, func(t *testing.T) {
			var out bytes.Buffer
			writeHumanStatus(&out, &daemon.Status{Status: "up", Peers: []daemon.PeerStatus{{Name: "fixture", IPv4: "100.64.0.2", LastHandshake: tc.age, HandshakeState: tc.state, Endpoint: tc.endpoint, Online: tc.online, Relay: tc.relay, Rx: 4, Tx: 8}}})
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			row := strings.Fields(lines[len(lines)-1])
			want := strings.Fields("fixture 100.64.0.2 " + tc.status + " " + tc.path + " " + tc.want + " 4/8")
			if strings.Join(row, "|") != strings.Join(want, "|") {
				t.Fatal("peer status evidence changed", out.String())
			}
		})
	}
}

// A node that is joining or waiting for approval has no mesh address yet.
// Status printed "this node: name ()", which reads as a broken address.
func TestHumanStatusWithoutMeshAddress(t *testing.T) {
	for _, test := range []struct {
		name  string
		state daemon.Status
		want  string
	}{
		{"joining", daemon.Status{Status: "joining", Server: "https://control.example", Network: "home", NodeName: "laptop"}, "this node: laptop (no mesh address yet)\n"},
		{"waiting", daemon.Status{Status: "waiting-approval", NodeName: "laptop", ApprovalURL: "https://fixture.invalid/approve"}, "this node: laptop (no mesh address yet)\n"},
		{"unnamed", daemon.Status{Status: "joining"}, "this node: (no mesh address yet)\n"},
		{"addressed", daemon.Status{Status: "up", NodeName: "laptop", IPv4: "100.64.0.7"}, "this node: laptop (100.64.0.7)\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			writeHumanStatus(&out, &test.state)
			if !strings.Contains(out.String(), test.want) || strings.Contains(out.String(), "()") {
				t.Fatalf("human status node line:\n%s", out.String())
			}
		})
	}
}

// A service start that is being retried reads as a plain failure unless
// status says that another attempt is coming and how to stop it.
func TestHumanStatusShowsAPendingStartRetry(t *testing.T) {
	var out bytes.Buffer
	writeHumanStatus(&out, &daemon.Status{Status: "down", LastError: "up: join: control: request transport failed", StartRetry: &daemon.StartRetry{Attempt: 4, InSec: 7}})
	want := "status:  down\nerror:   up: join: control: request transport failed\nretry:   start attempt 4 in 7s (mnet down stops retrying)\n"
	if out.String() != want {
		t.Fatalf("pending retry:\n%s", out.String())
	}
	out.Reset()
	writeHumanStatus(&out, &daemon.Status{Status: "down", LastError: "up: join: control: request transport failed", StartRetry: &daemon.StartRetry{Attempt: 2}})
	if !strings.Contains(out.String(), "retry:   start attempt 2 now (") {
		t.Fatalf("due retry:\n%s", out.String())
	}
	out.Reset()
	writeHumanStatus(&out, &daemon.Status{Status: "down", LastError: "up: join: control: forbidden"})
	if strings.Contains(out.String(), "retry") {
		t.Fatalf("a terminal failure was shown as retrying:\n%s", out.String())
	}
	var encoded bytes.Buffer
	if err := writeJSONStatus(&encoded, &daemon.Status{Status: "down", LastError: "x", StartRetry: &daemon.StartRetry{Attempt: 4, InSec: 7}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(encoded.String(), `"start_retry":{"attempt":4,"in_sec":7}`) {
		t.Fatalf("JSON status lacks the pending retry: %s", encoded.String())
	}
	encoded.Reset()
	if err := writeJSONStatus(&encoded, &daemon.Status{Status: "down", LastError: "x"}); err != nil || strings.Contains(encoded.String(), "start_retry") {
		t.Fatalf("JSON status shows a retry that is not pending: %s", encoded.String())
	}
}

// The log sends people to the status for what is wrong with private DNS.
func TestHumanStatusSaysWhatIsWrongWithPrivateDNS(t *testing.T) {
	st := &daemon.Status{Status: "up", NodeName: "pc", IPv4: "100.64.0.1", DNSError: "DNS UDP bind: the port is taken"}
	var out bytes.Buffer
	writeHumanStatus(&out, st)
	if !strings.Contains(out.String(), "\nprivate DNS: not working: DNS UDP bind: the port is taken\n") {
		t.Errorf("status says %q", out.String())
	}
	st.DNSError = ""
	out.Reset()
	if writeHumanStatus(&out, st); strings.Contains(out.String(), "DNS") {
		t.Errorf("without trouble status says %q", out.String())
	}
}

func TestAWarningIsNoFailedJoin(t *testing.T) {
	st := &daemon.Status{Status: "up", Network: "home", NodeName: "pc", IPv4: "100.64.0.1", Warning: "large transfers may stall"}
	verdict, said := (&upWatch{before: daemon.Status{Status: "down"}, network: "home"}).observe(st, 0)
	if verdict != upConnected || said != "Connected to home as pc (100.64.0.1)\nWarning: large transfers may stall" {
		t.Errorf("verdict %v: %q", verdict, said)
	}
	var out bytes.Buffer
	writeHumanStatus(&out, st)
	if !strings.HasPrefix(out.String(), "status:  up\nwarning: large transfers may stall\n") {
		t.Errorf("status says %q", out.String())
	}
}
