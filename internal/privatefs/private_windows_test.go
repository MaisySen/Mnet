//go:build windows

package privatefs

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

func assertPrivateDACL(t *testing.T, path string, reader *windows.SID) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatalf("descriptor: %v", err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("DACL still inherits parent permissions")
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		t.Fatal("missing owner")
	}
	if reader == nil {
		reader = owner
	}
	allowed := map[string]bool{reader.String(): true, "S-1-5-18": true, "S-1-5-32-544": true}
	found := make(map[string]bool)
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount == 0 {
		t.Fatal("empty/null DACL")
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Fatal("unexpected ACE type")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !allowed[sid.String()] {
			t.Fatalf("unexpected granted principal %s", sid.String())
		}
		found[sid.String()] = true
	}
	for principal := range allowed {
		if !found[principal] {
			t.Fatalf("missing expected grant for %s", principal)
		}
	}
}

func TestWindowsDACLRestrictsIdentityDirectoryAndFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0777); err != nil {
		t.Fatal(err)
	}
	// Simulate an existing inherited/broad directory before migration.
	broad, err := windows.SecurityDescriptorFromString("D:(A;OICI;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := broad.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if err = EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	assertPrivateDACL(t, dir, nil)
	path := filepath.Join(dir, "identity.json")
	if err = WriteFile(path, []byte("test identity fixture")); err != nil {
		t.Fatal(err)
	}
	assertPrivateDACL(t, path, nil)
	// Owner may replace and read; no Users/Everyone/authenticated-users grants.
	if err = WriteFile(path, []byte("updated fixture")); err != nil {
		t.Fatal(err)
	}
	assertPrivateDACL(t, path, nil)
}

func TestWindowsPrivateOutputsDoNotInheritBroadParent(t *testing.T) {
	// Exercise long paths and a parent that explicitly grants inherited access.
	parent := filepath.Join(t.TempDir(), strings.Repeat("a", 118), strings.Repeat("b", 118))
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	longParent := `\\?\` + parent
	broad, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := broad.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(longParent, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	before, err := windows.GetNamedSecurityInfo(longParent, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	// An elevated token can assign Administrators as the object owner while
	// the ACL deliberately grants access to the creating account's user SID.
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	file, err := CreateFile(filepath.Join(parent, "recording.mjpeg"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	assertPrivateDACL(t, `\\?\`+file.Name(), user.User.Sid)
	if duplicate, err := CreateFile(file.Name()); !os.IsExist(err) {
		if duplicate != nil {
			duplicate.Close()
		}
		t.Fatalf("exclusive create returned %v", err)
	}
	stage, err := MkdirTemp(parent, ".stage-")
	if err != nil {
		t.Fatal(err)
	}
	assertPrivateDACL(t, `\\?\`+stage, user.User.Sid)
	temp, err := CreateTemp(parent, ".output-")
	if err != nil {
		t.Fatal(err)
	}
	defer temp.Close()
	assertPrivateDACL(t, `\\?\`+temp.Name(), user.User.Sid)
	after, err := windows.GetNamedSecurityInfo(longParent, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil || before.String() != after.String() {
		t.Fatal("output creation changed the parent DACL", err)
	}
}

// The read-only local API capability must be readable by programs in the
// signed-in person's session (INTERACTIVE, S-1-5-4) and by nobody else beyond
// the private grants. The directory around it keeps its private DACL: a file
// opened by its full path needs only traverse, which Windows grants to
// everyone by default, and its own DACL.
func TestInteractiveReadableFileAddsOnlyInteractiveRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	before := daclString(t, dir)
	path := filepath.Join(dir, "shared")
	if err := WriteNewInteractiveReadable(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	assertInteractiveReadableDACL(t, path)
	// Re-protecting the directory (every private write does) propagates its
	// inheritable grants; it must not strip the file's explicit one.
	if err := EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	assertInteractiveReadableDACL(t, path)
	if err := WriteInteractiveReadable(path, []byte("replaced")); err != nil {
		t.Fatal(err)
	}
	assertInteractiveReadableDACL(t, path)
	if err := ProtectInteractiveReadable(path); err != nil {
		t.Fatal(err)
	}
	assertInteractiveReadableDACL(t, path)
	// A private file beside it stays private, and the directory is unchanged.
	private := filepath.Join(dir, "private")
	if err := WriteFile(private, []byte("private")); err != nil {
		t.Fatal(err)
	}
	assertPrivateDACL(t, private, nil)
	assertPrivateDACL(t, dir, nil)
	if after := daclString(t, dir); after != before {
		t.Fatalf("directory DACL changed from %s to %s", before, after)
	}
	// ProtectFile turns it back into a private file: callers must not mix them.
	if err := ProtectFile(path); err != nil {
		t.Fatal(err)
	}
	assertPrivateDACL(t, path, nil)
}

func daclString(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatalf("descriptor: %v", err)
	}
	return sd.String()
}

// assertInteractiveReadableDACL checks the exact grants: full access for the
// owner, SYSTEM and Administrators, FILE_GENERIC_READ for INTERACTIVE, each
// once, none inheritable, and no inheritance from the directory.
func assertInteractiveReadableDACL(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatalf("descriptor: %v", err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("DACL still inherits parent permissions")
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		t.Fatal("missing owner")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		t.Fatal("null DACL")
	}
	assertInteractiveReadableGrants(t, acl, owner)
}

// assertInteractiveReadableGrants checks a DACL built for owner: each of the
// distinct principals among owner, SYSTEM and Administrators has full access
// once, INTERACTIVE has FILE_GENERIC_READ once, and nothing is inheritable.
func assertInteractiveReadableGrants(t *testing.T, acl *windows.ACL, owner *windows.SID) {
	t.Helper()
	// FILE_ALL_ACCESS, the "FA" of the private grants.
	const all = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
	want := map[string]windows.ACCESS_MASK{
		owner.String(): all,
		"S-1-5-18":     all,
		"S-1-5-32-544": all,
		"S-1-5-4":      windows.FILE_GENERIC_READ,
	}
	found := make(map[string]int)
	if acl.AceCount == 0 {
		t.Fatal("empty DACL")
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Fatal("unexpected ACE type")
		}
		if ace.Header.AceFlags != 0 {
			t.Fatalf("ACE flags %#x: a file grant must be explicit and not inheritable", ace.Header.AceFlags)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		mask, ok := want[sid]
		if !ok {
			t.Fatalf("unexpected granted principal %s", sid)
		}
		if ace.Mask != mask {
			t.Fatalf("%s granted %#x, want %#x", sid, ace.Mask, mask)
		}
		found[sid]++
	}
	for principal := range want {
		if found[principal] != 1 {
			t.Fatalf("%s granted %d times, want once", principal, found[principal])
		}
	}
}

// In service use the state is owned by SYSTEM, and after an elevated
// console by Administrators: the owner's grant is not repeated then.
func TestInteractiveReadableDescriptorForServiceOwners(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []windows.WELL_KNOWN_SID_TYPE{windows.WinLocalSystemSid, windows.WinBuiltinAdministratorsSid} {
		owner, err := windows.CreateWellKnownSid(kind)
		if err != nil {
			t.Fatal(err)
		}
		for _, sid := range []*windows.SID{owner, user.User.Sid} {
			sd, err := readableDescriptor(sid)
			if err != nil {
				t.Fatal(err)
			}
			acl, _, err := sd.DACL()
			if err != nil || acl == nil {
				t.Fatal("null DACL")
			}
			assertInteractiveReadableGrants(t, acl, sid)
		}
	}
}
