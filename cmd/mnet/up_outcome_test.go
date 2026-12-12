package main

import (
	"strings"
	"testing"
	"time"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/daemon"
)

const refusedKey = "up: join: control: forbidden: invalid or expired auth key"

const unreachable = "up: join: control: request transport failed (details withheld to protect device credentials)"

func TestUpOutcomeFollowsOneRequestToItsEnd(t *testing.T) {
	elsewhere := "up: this device is already enrolled in network \"home\" on control.example.com, and was asked to join a different one"
	joined := daemon.Status{Status: "up", Server: "https://control.example.com", Network: "home", NodeName: "laptop", IPv4: "100.64.0.1"}
	withError := func(st daemon.Status, reason string) daemon.Status {
		st.LastError = reason
		return st
	}
	type sample struct {
		st      daemon.Status
		after   time.Duration
		verdict upVerdict
		says    []string // each must appear in the message
		never   []string // none may appear
	}
	for _, tc := range []struct {
		name    string
		watch   upWatch
		samples []sample
	}{
		{"a join that works says where this computer now is",
			upWatch{before: daemon.Status{Status: "down"}, network: "home", fromInvite: true},
			[]sample{
				{daemon.Status{Status: "down"}, 50 * time.Millisecond, upPending, nil, nil},
				{daemon.Status{Status: "joining", Network: "home"}, 200 * time.Millisecond, upPending, nil, nil},
				{joined, 400 * time.Millisecond, upConnected, []string{"Connected to home as laptop (100.64.0.1)"}, nil},
			}},
		{"a used invite is named as an invite, not as an auth key",
			upWatch{before: daemon.Status{Status: "down"}, network: "home", fromInvite: true},
			[]sample{
				{daemon.Status{Status: "down", LastError: refusedKey}, 300 * time.Millisecond, upFailed,
					[]string{"invite", "already been used or has expired", "ask for a new"}, []string{"auth key", "forbidden"}},
			}},
		{"a refused key typed as a flag is named as a key",
			upWatch{before: daemon.Status{Status: "down"}, network: "home"},
			[]sample{
				{daemon.Status{Status: "down", LastError: refusedKey}, 300 * time.Millisecond, upFailed,
					[]string{"auth key", "already used or expired"}, []string{"invite"}},
			}},
		{"an error left by an earlier attempt is not blamed on this one",
			upWatch{before: daemon.Status{Status: "down", LastError: refusedKey}, network: "home", fromInvite: true},
			[]sample{
				{daemon.Status{Status: "down", LastError: refusedKey}, 50 * time.Millisecond, upPending, nil, nil},
				{daemon.Status{Status: "joining"}, 150 * time.Millisecond, upPending, nil, nil},
				{daemon.Status{Status: "down", LastError: refusedKey}, 400 * time.Millisecond, upFailed, []string{"invite"}, nil},
			}},
		{"the same refusal seen long after the request is this request's",
			upWatch{before: daemon.Status{Status: "down", LastError: refusedKey}, network: "home", fromInvite: true},
			[]sample{
				{daemon.Status{Status: "down", LastError: refusedKey}, 2500 * time.Millisecond, upFailed, []string{"invite"}, nil},
			}},
		{"any other refusal is passed on in the daemon's words",
			upWatch{before: daemon.Status{Status: "down"}, network: "home"},
			[]sample{
				{daemon.Status{Status: "down", LastError: "up: join: control: names use lowercase letters, numbers and dashes"}, 300 * time.Millisecond, upFailed,
					[]string{"could not connect: join: control: names use lowercase letters, numbers and dashes"}, []string{"up: join"}},
			}},
		{"a repeated up on a connected computer reports it connected, whatever older error it carries",
			upWatch{before: withError(joined, "poll: timeout"), network: "home"},
			[]sample{
				{withError(joined, "poll: timeout"), 100 * time.Millisecond, upConnected, []string{"Connected to home as laptop"}, nil},
			}},
		{"an invite for another network is refused, not reported as connected",
			upWatch{before: joined, network: "office", fromInvite: true},
			[]sample{
				{joined, 50 * time.Millisecond, upPending, nil, nil},
				{withError(joined, elsewhere), 200 * time.Millisecond, upFailed, []string{"already enrolled in network \"home\""}, []string{"up: this"}},
			}},
		{"a device awaiting approval is given its link",
			upWatch{before: daemon.Status{Status: "down"}, network: "home"},
			[]sample{
				{daemon.Status{Status: "waiting-approval", ApprovalURL: "https://control.example.com/approve/abc"}, 300 * time.Millisecond, upNeedsApproval,
					[]string{"approve this device here:\nhttps://control.example.com/approve/abc"}, nil},
			}},
		{"a server that cannot be reached is said at once, by its host, and the daemon keeps trying",
			upWatch{before: daemon.Status{Status: "down"}, server: "https://control.example.com"},
			[]sample{
				{daemon.Status{Status: "joining", Server: "https://control.example.com"}, 150 * time.Millisecond, upPending, nil, nil},
				{daemon.Status{Status: "down", Server: "https://control.example.com", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 2, InSec: 1}}, 300 * time.Millisecond, upRetrying,
					[]string{"Can't reach control.example.com yet. Mnet keeps trying; `mnet status` shows progress and `mnet down` stops it."},
					[]string{"could not connect", "transport", "https://"}},
			}},
		{"a plain up names the server the device was saved with",
			upWatch{before: daemon.Status{Status: "down", Server: "https://saved.example.com:8443/"}},
			[]sample{
				{daemon.Status{Status: "down", Server: "https://saved.example.com:8443/", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 2, InSec: 1}}, 300 * time.Millisecond, upRetrying,
					[]string{"Can't reach saved.example.com:8443 yet."}, nil},
			}},
		{"a retry that was pending before the request is not yet this request's",
			upWatch{before: daemon.Status{Status: "down", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 5, InSec: 40}}, server: "https://control.example.com"},
			[]sample{
				{daemon.Status{Status: "down", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 5, InSec: 40}}, 50 * time.Millisecond, upPending, nil, nil},
				{daemon.Status{Status: "down", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 2, InSec: 1}}, 200 * time.Millisecond, upRetrying, []string{"Can't reach control.example.com yet."}, nil},
			}},
		{"the same pending retry seen long after the request is this request's",
			upWatch{before: daemon.Status{Status: "down", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 2, InSec: 1}}, server: "https://control.example.com"},
			[]sample{
				{daemon.Status{Status: "down", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 2, InSec: 1}}, 150 * time.Millisecond, upPending, nil, nil},
				{daemon.Status{Status: "down", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 2, InSec: 1}}, 2500 * time.Millisecond, upRetrying, []string{"Can't reach control.example.com yet."}, nil},
			}},
		{"a retry with no known server still says something plain",
			upWatch{before: daemon.Status{Status: "down"}},
			[]sample{
				{daemon.Status{Status: "down", LastError: unreachable, StartRetry: &daemon.StartRetry{Attempt: 2, InSec: 1}}, 300 * time.Millisecond, upRetrying, []string{"Can't reach the server yet."}, nil},
			}},
		{"an expired approval is a failure",
			upWatch{before: daemon.Status{Status: "key-expired"}},
			[]sample{
				{daemon.Status{Status: "key-expired"}, 100 * time.Millisecond, upFailed, []string{"expired"}, nil},
			}},
	} {
		watch := tc.watch
		for i, s := range tc.samples {
			st := s.st
			verdict, message := watch.observe(&st, s.after)
			if verdict != s.verdict {
				t.Errorf("%s: sample %d verdict = %d (%q), want %d", tc.name, i, verdict, message, s.verdict)
			}
			for _, want := range s.says {
				if !strings.Contains(message, want) {
					t.Errorf("%s: sample %d message %q lacks %q", tc.name, i, message, want)
				}
			}
			for _, bad := range s.never {
				if strings.Contains(message, bad) {
					t.Errorf("%s: sample %d message %q contains %q", tc.name, i, message, bad)
				}
			}
		}
	}
}

// When the short watch ends with nothing decided, the command says so. A
// computer still in one network after being asked into another did not join.
func TestUpOutcomeWhenTheWatchRunsOut(t *testing.T) {
	watch := upWatch{before: daemon.Status{Status: "down"}, network: "home"}
	verdict, message := watch.giveUp(&daemon.Status{Status: "joining"})
	if verdict != upPending || !strings.Contains(message, "mnet status") {
		t.Errorf("still joining: verdict %d message %q", verdict, message)
	}
	refusal := "up: this device is already enrolled in network \"home\" on control.example.com"
	joined := daemon.Status{Status: "up", Network: "home", NodeName: "laptop", IPv4: "100.64.0.1", LastError: refusal}
	watch = upWatch{before: joined, network: "office", fromInvite: true}
	if verdict, _ := watch.observe(&joined, 100*time.Millisecond); verdict != upPending {
		t.Errorf("a refusal identical to the one before is not yet known to be new, got %d", verdict)
	}
	verdict, message = watch.giveUp(&joined)
	if verdict != upFailed || !strings.Contains(message, "already enrolled in network \"home\"") {
		t.Errorf("asked into office while in home: verdict %d message %q", verdict, message)
	}
	joined.LastError = ""
	verdict, message = watch.giveUp(&joined)
	if verdict != upFailed || !strings.Contains(message, "home") {
		t.Errorf("asked into office while in home, no reason given: verdict %d message %q", verdict, message)
	}
}

// The refusal is recognised by the control plane's own sentence.
func TestRefusedKeyTextMatchesTheControlPlane(t *testing.T) {
	if !strings.Contains(refusedKey, control.ErrBadAuthKey.Error()) || refusedKeyText != control.ErrBadAuthKey.Error() {
		t.Fatalf("refusedKeyText %q does not match the control plane's %q", refusedKeyText, control.ErrBadAuthKey.Error())
	}
}

// Scripts tell the three ends of `mnet up` apart by its exit status, and
// the usage text says which is which.
func TestUpExitStatusSeparatesConnectedStillTryingAndFailed(t *testing.T) {
	for verdict, want := range map[upVerdict]int{upConnected: 0, upNeedsApproval: 0, upRetrying: 75, upPending: 75, upFailed: 1} {
		if got := upExitStatus(verdict); got != want {
			t.Errorf("verdict %d exits %d, want %d", verdict, got, want)
		}
	}
	for _, want := range []string{"exit status 0", "75", "exit status 1", "mnet status", "mnet down"} {
		if !strings.Contains(usageText, want) {
			t.Errorf("usage text does not mention %q", want)
		}
	}
}
