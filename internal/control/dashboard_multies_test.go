package control

import (
	"strings"
	"testing"
)

// The dashboard shows who owns a device that joined through Multies and
// which workspace a network belongs to, offers removal only for a network
// without devices, and keeps Multies networks out of the invite picker.
func TestDashboardShowsMultiesDevicesAndRemovesEmptyNetworks(t *testing.T) {
	for _, want := range []string{
		"joined with Multies",
		"fact('Joined with','Multies')",
		"fact('Owner',esc(n.owner_name",
		"'Multies workspace '+esc(n.workspace_name)",
		"inUse.has(n.id)?'<span class=\"muted\">Has devices</span>':'<button class=\"danger\">Remove network</button>'",
		"'Remove network':'deleteNet'",
		"deleteNet:'/admin/api/networks/delete'",
		"net?{network_id:id}",
		"const invitable=nets.filter(n=>!n.workspace_id)",
		"#nets button",
	} {
		if !strings.Contains(dashboardHTML, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
	// Names from Multies are escaped like every other device-supplied text.
	for _, raw := range []string{"+n.owner_name+", "+n.workspace_name+", "+n.device_name+"} {
		if strings.Contains(dashboardHTML, raw) {
			t.Errorf("dashboard writes %q into markup unescaped", raw)
		}
	}
}
