package control

import (
	"strings"
	"testing"
)

// The dashboard explains a rejected network name in its own words. Keep that
// sentence present and true to the rule the store actually applies.
func TestDashboardNetworkNameGuidanceMatchesStoreRule(t *testing.T) {
	const guidance = "Use 1 to 32 letters, digits or hyphens with no spaces, starting and ending with a letter or digit."
	if !strings.Contains(dashboardHTML, guidance) {
		t.Fatalf("dashboard no longer carries the network name guidance %q", guidance)
	}
	if !strings.Contains(dashboardHTML, "error.message==='"+ErrBadName.Error()+"'") {
		t.Fatalf("dashboard guidance is not tied to the store's %q rejection", ErrBadName)
	}
	for _, name := range []string{"a", "Home-2", strings.Repeat("a", 32)} {
		if _, err := cleanName(name); err != nil {
			t.Errorf("guidance allows %q but the store rejects it: %v", name, err)
		}
	}
	for _, name := range []string{"", "my home", "-home", "home-", "home_net", strings.Repeat("a", 33)} {
		if _, err := cleanName(name); err != ErrBadName {
			t.Errorf("guidance excludes %q but the store answered %v", name, err)
		}
	}
}
