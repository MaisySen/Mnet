//go:build windows

package localapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
	tokens := prepared(t, dir)
	prepared(t, dir)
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
	if err != nil || read != tokens.Viewer() {
		t.Fatalf("an interactive user cannot read the viewer capability: %v", err)
	}
	var sent []string
	transport := Transport{StateDir: dir, Base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.Header.Get(TokenHeader))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}, nil
	})}
	r, _ := http.NewRequest("GET", "http://127.0.0.1:47373/localapi/session-peers", nil)
	resp, err := transport.RoundTrip(r)
	if err != nil || len(sent) != 1 || sent[0] != tokens.Viewer() {
		t.Fatal("the session's read did not use the viewer capability", err)
	}
	resp.Body.Close()
	r, _ = http.NewRequest("POST", "http://127.0.0.1:47373/localapi/down", nil)
	if _, err := transport.RoundTrip(r); !errors.Is(err, ErrNeedsAdministrator) || len(sent) != 1 {
		t.Fatal("the session's down was not refused before sending:", err)
	}
}

// Beside a Windows service a person's own program is denied the full
// capability by its DACL. Where Windows says so depends on the folder: one
// that is private too hides even the file's attributes, one the person may
// list gives them away and refuses the open. Both use the viewer capability,
// for the two reads only. A full one that is missing fails closed, for the same
// person too. What else Windows reports as a denial is named at readTokenFile.
func TestTransportFallsBackOnlyWhenWindowsDeniesTheFullToken(t *testing.T) {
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
	state := func(t *testing.T, listable bool) (string, *Capabilities) {
		t.Helper()
		dir := t.TempDir() + `\state`
		c := prepared(t, dir)
		if listable {
			sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;;FR;;;IU)")
			if err != nil {
				t.Fatal(err)
			}
			acl, _, err := sd.DACL()
			if err != nil {
				t.Fatal(err)
			}
			if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
				t.Fatal(err)
			}
		}
		return dir, c
	}
	for _, folder := range []struct {
		name     string
		listable bool
	}{{"private folder", false}, {"folder the person may list", true}} {
		t.Run("denied in a "+folder.name, func(t *testing.T) {
			dir, c := state(t, folder.listable)
			defer impersonate(t, user.User.Sid, admins)()
			_, lstatErr := os.Lstat(tokenPath(dir))
			f, openErr := os.Open(tokenPath(dir))
			if openErr == nil {
				f.Close()
			}
			if folder.listable && lstatErr != nil || !folder.listable && !errors.Is(lstatErr, windows.ERROR_ACCESS_DENIED) || !errors.Is(openErr, windows.ERROR_ACCESS_DENIED) {
				t.Fatalf("not the denial this case is about: Lstat %v, Open %v", lstatErr, openErr)
			}
			if _, err := ReadToken(dir); err == nil || strings.Contains(err.Error(), dir) {
				t.Fatalf("denied full capability read, or its path named: %v", err)
			}
			transport, sent := recorded(dir)
			for _, target := range []string{"http://mnetd/localapi/status", "http://127.0.0.1:47373/localapi/session-peers"} {
				if err := try(transport, "GET", target); err != nil {
					t.Fatal(err)
				}
			}
			if len(*sent) != 2 || (*sent)[0] != c.Viewer() || (*sent)[1] != c.Viewer() {
				t.Fatal("reads did not use the viewer capability")
			}
			*sent = nil
			for _, r := range [][2]string{{"POST", "http://mnetd/localapi/down"}, {"POST", "http://mnetd/localapi/up"}, {"POST", "http://mnetd/localapi/leave"}, {"GET", "http://mnetd/localapi/up"}, {"HEAD", "http://mnetd/localapi/status"}, {"GET", "http://mnetd/localapi/status/../down"}} {
				err := try(transport, r[0], r[1])
				if !errors.Is(err, ErrNeedsAdministrator) || err.Error() != "this needs an administrator: run the command elevated" {
					t.Fatalf("%s %s with only the viewer capability: %v", r[0], r[1], err)
				}
			}
			if err := try(transport, "GET", "http://untrusted.example/localapi/status"); err == nil {
				t.Fatal("unapproved destination accepted")
			}
			if len(*sent) != 0 {
				t.Fatal("a request the viewer capability cannot make was sent anyway")
			}
		})
		t.Run("missing in a "+folder.name, func(t *testing.T) {
			dir, c := state(t, folder.listable)
			if err := os.Remove(tokenPath(dir)); err != nil {
				t.Fatal(err)
			}
			defer impersonate(t, user.User.Sid, admins)()
			failsClosed(t, dir, c.Full(), ErrCredential)
		})
	}
	t.Run("no viewer capability either", func(t *testing.T) {
		dir := t.TempDir() + `\state`
		if _, err := Prepare(dir); err != nil {
			t.Fatal(err)
		}
		defer impersonate(t, user.User.Sid, admins)()
		transport, sent := recorded(dir)
		if err := try(transport, "GET", "http://mnetd/localapi/status"); err != ErrCredential || len(*sent) != 0 {
			t.Fatal("no capability:", err)
		}
	})
}

// A full capability another program holds with no sharing is busy, not
// denied: whoever may read it is not quietly given less.
func TestTransportFailsClosedWhileTheFullTokenIsHeld(t *testing.T) {
	dir := t.TempDir() + `\state`
	c := prepared(t, dir)
	pin(t, tokenPath(dir), 0)
	failsClosed(t, dir, c.Full(), ErrCredential)
}

// A program in the session may hold the viewer file open as it likes: with
// no sharing at all, or with a plain open, which does not share delete. That
// must never stop the full capability, nor a rotation of it, nor bring an
// old viewer value back; it can only keep the viewer capability away while
// the handle is held.
func TestPinnedViewerTokenNeverHoldsUpTheFullCapability(t *testing.T) {
	dir := t.TempDir() + `\state`
	first := prepared(t, dir)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	answer := func(c *Capabilities, credential string) int {
		r, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:47373/localapi/status", nil)
		r.Header.Set(TokenHeader, credential)
		rec := httptest.NewRecorder()
		RequireTokens(c.Full(), c.Viewer, ok).ServeHTTP(rec, r)
		return rec.Code
	}

	// Held with no sharing at all, across a restart.
	held := pin(t, viewerTokenPath(dir), 0)
	c, err := Prepare(dir)
	if err != nil || c.Full() != first.Full() {
		t.Fatal("a pinned viewer file held up the full capability:", err)
	}
	err = c.RefreshViewer()
	t.Logf("pinned with no sharing: %v", err)
	if err == nil || c.Viewer() != "" || viewerFailure(err) != viewerUnread {
		t.Fatal("a viewer value that could not be read was accepted")
	}
	if answer(c, c.Full()) != http.StatusOK || answer(c, first.Viewer()) != http.StatusUnauthorized {
		t.Fatal("pinned viewer file: the full capability must work and the viewer one must not")
	}
	held.release()
	if err := c.RefreshViewer(); err != nil || c.Viewer() != first.Viewer() {
		t.Fatal("a viewer file that could not be opened was replaced, or not taken back once it could:", err)
	}
	if grants(t, viewerTokenPath(dir))["S-1-5-4"] != windows.FILE_GENERIC_READ {
		t.Fatal("viewer file not readable by the session again")
	}

	// Held by a plain open across a rotation of the full capability.
	plain, err := os.Open(viewerTokenPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if err := os.Remove(tokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	rotated, err := Prepare(dir)
	if err != nil || rotated.Full() == first.Full() {
		t.Fatal("a held viewer file stopped the rotation:", err)
	}
	if full, err := ReadToken(dir); err != nil || full != rotated.Full() {
		t.Fatal("rotated full capability not published", err)
	}
	rotatedErr := rotated.RefreshViewer()
	t.Logf("held by a plain open across a rotation: %v", rotatedErr)
	if rotatedErr == nil || rotated.Viewer() != "" {
		t.Fatal("the old viewer value survived a rotation")
	}
	if answer(rotated, rotated.Full()) != http.StatusOK || answer(rotated, first.Viewer()) != http.StatusUnauthorized {
		t.Fatal("after rotation: the full capability must work and the old viewer one must not")
	}
	// Still held at the next start: the old value is never taken back, and
	// what an earlier full capability left is not readable to the session.
	again, err := Prepare(dir)
	if err != nil || again.Full() != rotated.Full() {
		t.Fatal(err)
	}
	againErr := again.RefreshViewer()
	if againErr == nil || again.Viewer() != "" {
		t.Fatal("the old viewer value came back at the next start")
	}
	// Each try names its own temporary file; the category stays the same, so
	// the retry logs it once.
	if viewerFailure(rotatedErr) != viewerUnreplaced || viewerFailure(againErr) != viewerUnreplaced || rotatedErr.Error() == againErr.Error() {
		t.Fatalf("blocked replacement categories %q and %q for %q and %q", viewerFailure(rotatedErr), viewerFailure(againErr), rotatedErr, againErr)
	}
	if _, readable := grants(t, viewerTokenPath(dir))["S-1-5-4"]; readable {
		t.Fatal("a viewer value of an earlier full capability is readable to the session")
	}
	plain.Close()
	if err := again.RefreshViewer(); err != nil || again.Viewer() == first.Viewer() || !viewerMatches(again.Full(), again.Viewer()) {
		t.Fatal("no new viewer capability once the handle was closed:", err)
	}
	if read, err := ReadViewerToken(dir); err != nil || read != again.Viewer() {
		t.Fatal("new viewer capability not published", err)
	}
	if grants(t, viewerTokenPath(dir))["S-1-5-4"] != windows.FILE_GENERIC_READ {
		t.Fatal("new viewer file not readable by the session")
	}
}

type pinned struct {
	h    windows.Handle
	done bool
}

func (p *pinned) release() {
	if !p.done {
		p.done = true
		windows.CloseHandle(p.h)
	}
}

// pin opens path for reading with the given share mode, as any program in
// the session may, and closes it at the end of the test at the latest.
func pin(t *testing.T, path string, share uint32) *pinned {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := &pinned{h: h}
	t.Cleanup(p.release)
	return p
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
