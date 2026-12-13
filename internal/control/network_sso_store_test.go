package control

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fintex.au/mnet/internal/netmap"
)

// A network can have its own, narrower list of who may add a device by
// signing in. It is kept beside the networks, never on the network record,
// because that record is sent whole to every device.
func TestNetworkSignInRuleIsKeptPerNetwork(t *testing.T) {
	st := pendingStore(t, PendingPolicy{})
	home := st.Network("home")
	other, err := st.CreateNetwork("other")
	if err != nil {
		t.Fatal(err)
	}
	if rule, err := st.NetworkSignInRule(home.ID); err != nil || len(rule.AllowedEmailDomains)+len(rule.AllowedSubjects) != 0 {
		t.Fatalf("a new network has a rule: %+v %v", rule, err)
	}
	if _, err := st.NetworkSignInRule("net-missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rule of an unknown network: %v", err)
	}
	if err := st.SetNetworkSignInRule("net-missing", SignInRule{AllowedSubjects: []string{"a"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rule for an unknown network: %v", err)
	}
	given := SignInRule{AllowedEmailDomains: []string{" Example.TEST ", "staff.example.test", "example.test"}, AllowedSubjects: []string{"user-1", "User-1", "user-1"}}
	// The network may be named, as it may for an access rule.
	if err := st.SetNetworkSignInRule("home", given); err != nil {
		t.Fatal(err)
	}
	// The caller's lists are not kept, so changing them later changes nothing.
	given.AllowedSubjects[0] = "changed"
	want := SignInRule{AllowedEmailDomains: []string{"example.test", "staff.example.test"}, AllowedSubjects: []string{"user-1", "User-1"}}
	got, err := st.NetworkSignInRule(home.ID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("stored rule is %+v, want %+v (%v)", got, want, err)
	}
	got.AllowedEmailDomains[0] = "changed"
	if again, _ := st.NetworkSignInRule(home.ID); !reflect.DeepEqual(again, want) {
		t.Fatalf("a returned rule aliases the stored one: %+v", again)
	}
	if rule, _ := st.NetworkSignInRule(other.ID); len(rule.AllowedEmailDomains)+len(rule.AllowedSubjects) != 0 {
		t.Fatalf("a rule for one network reached another: %+v", rule)
	}
	// It survives a restart, under its own key in the state file.
	raw, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(file["network_sso"]), "staff.example.test") || strings.Contains(string(file["networks"]), "example.test") {
		t.Fatalf("rule is not stored beside the networks: %s", raw)
	}
	reopened, err := Open(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if again, err := reopened.NetworkSignInRule(home.ID); err != nil || !reflect.DeepEqual(again, want) {
		t.Fatalf("rule after a restart: %+v %v", again, err)
	}
	// No device is told who may sign in.
	key, err := st.CreateAuthKey(home.ID, "fixture", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	joined, err := st.Join(netmap.JoinRequest{Network: "home", Name: "laptop", PubKey: pendingKey(1), AuthKey: key.Key})
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.Map(joined.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if sent, _ := json.Marshal(m); strings.Contains(string(sent), "example.test") || strings.Contains(string(sent), "user-1") {
		t.Fatalf("a device's map holds the sign-in rule: %s", sent)
	}
	// Two empty lists take the rule away again.
	if err := st.SetNetworkSignInRule(home.ID, SignInRule{}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(st.Path())
	if strings.Contains(string(raw), "network_sso") {
		t.Fatalf("a cleared rule is still stored: %s", raw)
	}
}

func TestNetworkSignInRuleIsChecked(t *testing.T) {
	st := pendingStore(t, PendingPolicy{})
	home := st.Network("home")
	good := SignInRule{AllowedEmailDomains: []string{"example.test"}, AllowedSubjects: []string{"user-1"}}
	if err := st.SetNetworkSignInRule(home.ID, good); err != nil {
		t.Fatal(err)
	}
	many := func(n int, prefix string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = prefix + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + ".test"
		}
		return out
	}
	for name, rule := range map[string]SignInRule{
		"address, not a domain": {AllowedEmailDomains: []string{"user@example.test"}},
		"wildcard":              {AllowedEmailDomains: []string{"*.example.test"}},
		"leading dot":           {AllowedEmailDomains: []string{".example.test"}},
		"trailing dot":          {AllowedEmailDomains: []string{"example.test."}},
		"space inside":          {AllowedEmailDomains: []string{"exam ple.test"}},
		"empty domain":          {AllowedEmailDomains: []string{""}},
		"path":                  {AllowedEmailDomains: []string{"example.test/x"}},
		"port":                  {AllowedEmailDomains: []string{"example.test:443"}},
		"long domain":           {AllowedEmailDomains: []string{strings.Repeat("a", 250) + ".test"}},
		"too many domains":      {AllowedEmailDomains: many(maxSignInDomains+1, "d")},
		"empty subject":         {AllowedSubjects: []string{""}},
		"long subject":          {AllowedSubjects: []string{strings.Repeat("s", maxSignInSubjectBytes+1)}},
		"line break in subject": {AllowedSubjects: []string{"user-1\r"}},
		"too many subjects":     {AllowedSubjects: many(maxSignInSubjects+1, "s")},
	} {
		if err := st.SetNetworkSignInRule(home.ID, rule); err == nil || errors.Is(err, ErrNotSaved) || errors.Is(err, ErrNotFound) {
			t.Errorf("%s: accepted or misreported: %v", name, err)
		}
	}
	if got, _ := st.NetworkSignInRule(home.ID); !reflect.DeepEqual(got, good) {
		t.Fatalf("a refused rule replaced the stored one: %+v", got)
	}
	// The limits themselves are accepted.
	atLimit := SignInRule{AllowedEmailDomains: many(maxSignInDomains, "d"), AllowedSubjects: append(many(maxSignInSubjects-1, "s"), strings.Repeat("s", maxSignInSubjectBytes))}
	if err := st.SetNetworkSignInRule(home.ID, atLimit); err != nil {
		t.Fatalf("a rule at the limits was refused: %v", err)
	}
}

func TestNetworkSignInRuleIsUnchangedWhenNotSaved(t *testing.T) {
	st := pendingStore(t, PendingPolicy{})
	home := st.Network("home")
	good := SignInRule{AllowedEmailDomains: []string{"example.test"}, AllowedSubjects: []string{}}
	if err := st.SetNetworkSignInRule(home.ID, good); err != nil {
		t.Fatal(err)
	}
	path := st.path
	// An existing regular file cannot also become the parent directory.
	st.path = filepath.Join(st.path, "not-a-directory", "state.json")
	for _, rule := range []SignInRule{{AllowedSubjects: []string{"user-2"}}, {}} {
		if err := st.SetNetworkSignInRule(home.ID, rule); !errors.Is(err, ErrNotSaved) {
			t.Fatalf("rule with a failing save: %v", err)
		}
	}
	st.path = path
	if got, _ := st.NetworkSignInRule(home.ID); !reflect.DeepEqual(got.AllowedEmailDomains, good.AllowedEmailDomains) || len(got.AllowedSubjects) != 0 {
		t.Fatalf("a failed save changed the rule: %+v", got)
	}
}

// The network's list uses the same matching as the server's: an exact
// subject, or a verified email at an exact domain.
func TestSignInRuleMatching(t *testing.T) {
	rule := SignInRule{AllowedEmailDomains: []string{"example.test"}, AllowedSubjects: []string{"user-1"}}
	for _, c := range []struct {
		name   string
		claims OIDCClaims
		want   bool
	}{
		{"listed subject", OIDCClaims{Subject: "user-1"}, true},
		{"subject is exact", OIDCClaims{Subject: "User-1"}, false},
		{"verified domain", OIDCClaims{Subject: "x", Email: "a@example.test", EmailVerified: true}, true},
		{"domain ignores case", OIDCClaims{Subject: "x", Email: "a@EXAMPLE.test", EmailVerified: true}, true},
		{"unverified email", OIDCClaims{Subject: "x", Email: "a@example.test"}, false},
		{"subdomain", OIDCClaims{Subject: "x", Email: "a@sub.example.test", EmailVerified: true}, false},
		{"suffix", OIDCClaims{Subject: "x", Email: "a@example.test.evil", EmailVerified: true}, false},
		{"two at signs", OIDCClaims{Subject: "x", Email: "a@b@example.test", EmailVerified: true}, false},
		{"other domain", OIDCClaims{Subject: "x", Email: "a@elsewhere.test", EmailVerified: true}, false},
	} {
		if got := rule.admits(&c.claims); got != c.want {
			t.Errorf("%s: admitted=%v, want %v", c.name, got, c.want)
		}
	}
	// A network without a rule adds nothing to the server's own check.
	if !(SignInRule{}).admits(&OIDCClaims{Subject: "anyone"}) {
		t.Error("an empty rule refused someone")
	}
}

// The editor lives with the other technical controls, starts hidden, and is
// shown only when the state says people can sign in on this server.
func TestDashboardHasTheNetworkSignInEditor(t *testing.T) {
	start := strings.Index(dashboardHTML, `<details id="advancedSettings">`)
	end := strings.Index(dashboardHTML, "</details>\n</fieldset>")
	if start < 0 || end < start {
		t.Fatal("Advanced settings not found")
	}
	advanced := dashboardHTML[start:end]
	for _, want := range []string{
		`<section id="signInSection" class="hidden">`,
		"<h2>Who can sign in to this network</h2>",
		`<select id="signInNet">`,
		`<textarea id="signInDomains"`,
		`<textarea id="signInSubjects"`,
		`<button id="signInSave" disabled>Save</button>`,
		`<button id="signInReload" class="ghost" type="button">Reload</button>`,
		`id="signInMsg"`,
	} {
		if !strings.Contains(advanced, want) {
			t.Errorf("Advanced settings lacks %q", want)
		}
	}
	for _, want := range []string{
		"state.sso_enabled===true",
		"fetch('/admin/api/networks/sso',{method:'PUT'",
		"'/admin/api/networks/sso?network_id='+encodeURIComponent(id)",
		"allowed_email_domains:lines('#signInDomains'),allowed_subjects:lines('#signInSubjects')",
	} {
		if !strings.Contains(dashboardHTML, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
	// What is stored is put into the text boxes as text.
	_, show, found := strings.Cut(dashboardHTML, "function showSignIn(")
	if !found {
		t.Fatal("dashboard lacks showSignIn")
	}
	show, _, _ = strings.Cut(show, "\n")
	if !strings.Contains(show, ".value=") || strings.Contains(show, "innerHTML") {
		t.Errorf("stored lists are not shown as plain text: %s", show)
	}
}
