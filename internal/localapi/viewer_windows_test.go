//go:build windows

package localapi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"fintex.au/mnet/internal/privatefs"
	"golang.org/x/sys/windows"
)

// The daemon runs as LocalSystem and its state directory is private to the
// owner, SYSTEM and Administrators. A program in the signed-in person's
// session must still open the viewer capability by its full path: the file's
// own DACL grants INTERACTIVE read, and Windows grants everyone traverse
// through the directory ("bypass traverse checking"). The directory and the
// full capability stay private.
func TestViewerTokenFileReadableByInteractiveUsers(t *testing.T) {
	dir := t.TempDir() + `\state`
	if err := privatefs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	before := dacl(t, dir)
	tokens, err := EnsureTokens(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureTokens(dir); err != nil {
		t.Fatal(err)
	}
	if after := dacl(t, dir); after != before {
		t.Fatalf("state directory DACL changed from %s to %s", before, after)
	}
	if strings.Contains(before, ";;;IU)") || strings.Contains(before, "S-1-5-4)") {
		t.Fatalf("state directory grants interactive users: %s", before)
	}
	viewer := grants(t, viewerTokenPath(dir))
	if viewer["S-1-5-4"] != windows.FILE_GENERIC_READ {
		t.Fatalf("viewer capability grants INTERACTIVE %#x, want FILE_GENERIC_READ", viewer["S-1-5-4"])
	}
	allowed := map[string]bool{owner(t, viewerTokenPath(dir)): true, "S-1-5-18": true, "S-1-5-32-544": true, "S-1-5-4": true}
	for principal := range viewer {
		if !allowed[principal] {
			t.Fatalf("viewer capability grants %v, want the private grants and INTERACTIVE read only", viewer)
		}
	}
	if _, ok := grants(t, tokenPath(dir))["S-1-5-4"]; ok {
		t.Fatal("full capability grants interactive users")
	}

	// Now read as another person in the session would: the same token with
	// this account's own SID and Administrators usable for deny only and
	// every privilege removed but traverse.
	if !tokenHasEnabledGroup(t, "S-1-5-4") {
		t.Skip("this process is not in an interactive logon, so it cannot stand for one")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	asOther := impersonate(t, user.User.Sid, admins)
	defer asOther()
	if _, err := os.ReadDir(dir); err == nil {
		t.Fatal("restricted token can list the private state directory: the check proves nothing")
	}
	if _, err := ReadToken(dir); err == nil {
		t.Fatal("restricted token can read the full capability: the check proves nothing")
	}
	read, err := ReadViewerToken(dir)
	if err != nil || read != tokens.Viewer {
		t.Fatalf("an interactive user cannot read the viewer capability: %v", err)
	}
	var sent []string
	transport := Transport{StateDir: dir, Base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.Header.Get(TokenHeader))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}, nil
	})}
	r, _ := http.NewRequest("GET", "http://127.0.0.1:47373/localapi/session-peers", nil)
	resp, err := transport.RoundTrip(r)
	if err != nil || len(sent) != 1 || sent[0] != tokens.Viewer {
		t.Fatal("the session's read did not use the viewer capability", err)
	}
	resp.Body.Close()
	r, _ = http.NewRequest("POST", "http://127.0.0.1:47373/localapi/down", nil)
	if _, err := transport.RoundTrip(r); !errors.Is(err, ErrNeedsAdministrator) || len(sent) != 1 {
		t.Fatal("the session's down was not refused before sending:", err)
	}
}

func dacl(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatalf("descriptor: %v", err)
	}
	return sd.String()
}

func owner(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatalf("descriptor: %v", err)
	}
	sid, _, err := sd.Owner()
	if err != nil || sid == nil {
		t.Fatal("missing owner")
	}
	return sid.String()
}

// grants maps each allowed principal of a protected DACL to its access mask.
func grants(t *testing.T, path string) map[string]windows.ACCESS_MASK {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatalf("descriptor: %v", err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("%s inherits its DACL", path)
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		t.Fatal("null DACL")
	}
	out := make(map[string]windows.ACCESS_MASK)
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 {
			t.Fatalf("unexpected ACE type %d flags %#x", ace.Header.AceType, ace.Header.AceFlags)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		if _, dup := out[sid]; dup {
			t.Fatalf("%s granted twice", sid)
		}
		out[sid] = ace.Mask
	}
	return out
}

func tokenHasEnabledGroup(t *testing.T, sid string) bool {
	t.Helper()
	groups, err := windows.GetCurrentProcessToken().GetTokenGroups()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups.AllGroups() {
		if g.Sid.String() == sid && g.Attributes&windows.SE_GROUP_ENABLED != 0 && g.Attributes&windows.SE_GROUP_USE_FOR_DENY_ONLY == 0 {
			return true
		}
	}
	return false
}

// impersonate makes this goroutine's thread use the process token with the
// given SIDs usable only to deny and all privileges but traverse removed.
// The returned function reverts and releases the thread.
func impersonate(t *testing.T, disable ...*windows.SID) func() {
	t.Helper()
	const disableMaxPrivilege = 0x1
	var process windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &process); err != nil {
		t.Fatal(err)
	}
	defer process.Close()
	sids := make([]windows.SIDAndAttributes, len(disable))
	for i, sid := range disable {
		sids[i].Sid = sid
	}
	var restricted windows.Token
	create := windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")
	ok, _, err := create.Call(uintptr(process), disableMaxPrivilege, uintptr(len(sids)), uintptr(unsafe.Pointer(&sids[0])), 0, 0, 0, 0, uintptr(unsafe.Pointer(&restricted)))
	if ok == 0 {
		t.Fatalf("CreateRestrictedToken: %v", err)
	}
	defer restricted.Close()
	var thread windows.Token
	if err := windows.DuplicateTokenEx(restricted, windows.TOKEN_IMPERSONATE|windows.TOKEN_QUERY, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &thread); err != nil {
		t.Fatal(err)
	}
	runtime.LockOSThread()
	if err := windows.SetThreadToken(nil, thread); err != nil {
		runtime.UnlockOSThread()
		thread.Close()
		t.Fatal(err)
	}
	return func() {
		if err := windows.RevertToSelf(); err != nil {
			// The thread keeps the restricted token: never hand it back.
			t.Errorf("RevertToSelf: %v", err)
			thread.Close()
			return
		}
		runtime.UnlockOSThread()
		thread.Close()
	}
}
