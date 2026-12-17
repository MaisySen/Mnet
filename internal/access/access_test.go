package access

import (
	"strings"
	"testing"
)

func TestAccessRule(t *testing.T) {
	host := Device{ID: "enr_h", OwnerID: "usr_bidur", Platform: "android"}
	mine := Device{ID: "enr_m", OwnerID: "usr_bidur", Platform: "ios"}
	sam := Device{ID: "enr_s", OwnerID: "usr_sam", Platform: "android"}
	for _, c := range []struct {
		name   string
		viewer Device
		host   Device
		grants []Grant
		want   Level
	}{
		{"no grants", mine, host, nil, None},
		{"mine covers own", mine, host, []Grant{{"mine", "", "control"}}, Control},
		{"mine does not cover others", sam, host, []Grant{{"mine", "", "control"}}, None},
		{"device covers that device", mine, host, []Grant{{"device", "enr_m", "view"}}, View},
		{"device does not cover another", mine, host, []Grant{{"device", "enr_x", "view"}}, None},
		{"device never covers another person's device", sam, host, []Grant{{"device", "enr_s", "control"}}, None},
		{"person", sam, host, []Grant{{"person", "usr_sam", "view"}}, View},
		{"person never covers the owner", mine, host, []Grant{{"person", "usr_bidur", "control"}}, None},
		{"everyone covers others", sam, host, []Grant{{"everyone", "", "see"}}, See},
		{"everyone covers own", mine, host, []Grant{{"everyone", "", "see"}}, See},
		{"highest wins", sam, host, []Grant{{"everyone", "", "see"}, {"person", "usr_sam", "control"}}, Control},
		{"unknown level", mine, host, []Grant{{"mine", "", "admin"}}, None},
		{"unknown kind", mine, host, []Grant{{"team", "", "control"}}, None},
		{"iphone host is capped", mine, Device{ID: "enr_i", OwnerID: "usr_bidur", Platform: "ios"}, []Grant{{"mine", "", "control"}}, See},
		{"itself", host, host, []Grant{{"mine", "", "control"}}, None},
		{"no owner", Device{ID: "enr_q"}, Device{ID: "enr_r"}, []Grant{{"mine", "", "control"}, {"everyone", "", "control"}}, None},
	} {
		if got := Of(c.viewer, c.host, c.grants); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestGrantListShape(t *testing.T) {
	ok := []Grant{{"mine", "", "control"}, {"everyone", "", "see"}, {"person", "usr_1", "view"}, {"device", "enr_1", "view"}}
	if !ValidGrants(ok) || !ValidGrants(nil) {
		t.Fatal("a good list is refused")
	}
	many := make([]Grant, MaxGrants+1)
	for i := range many {
		many[i] = Grant{"person", "usr_" + strings.Repeat("a", i+1), "see"}
	}
	for name, bad := range map[string][]Grant{
		"twice": {{"mine", "", "see"}, {"mine", "", "control"}}, "none": {{"mine", "", "none"}}, "empty level": {{"mine", "", ""}},
		"id on mine": {{"mine", "x", "see"}}, "no id": {{"person", "", "see"}}, "bad id": {{"person", "-x", "see"}},
		"kind": {{"Mine", "", "see"}}, "too many": many,
	} {
		if ValidGrants(bad) {
			t.Errorf("%s accepted", name)
		}
	}
}
