package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/invite"
	"fintex.au/mnet/internal/netmap"
	"fintex.au/mnet/internal/proofnet"
	"fintex.au/mnet/internal/session"
	"fintex.au/mnet/internal/winscreen"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// TestWholeHost is mnet session host as a whole: set up as docs/operations.md
// tells the owner to, with mnetd as the real service on a real Wintun
// adapter, and viewed over Mnet by a second device inside this process. It
// installs a service, an adapter and a firewall rule and takes over the
// screen, so it is for GitHub's disposable Windows runner alone.

const (
	// wholePartEnv has this binary run as a part of the test (wholePart).
	wholePartEnv = "MNET_WHOLE_HOST_PART"
	// wholeFilesEnv is the folder with the built mnet.exe, mnetd.exe and
	// mnet-control.exe, and with wintun.dll.
	wholeFilesEnv = "MNET_WHOLE_HOST"

	wholeDir   = `C:\Mnet`
	wholeState = `C:\MnetState`
	// wholeMark says that this test made wholeDir. The workflow's clean-up
	// touches nothing without it.
	wholeMark = wholeDir + `\made-by-TestWholeHost`

	wholeAdapter = "mnet0"
	wholeViewer  = "second-device"
)

// wholePrograms are the files that go into wholeDir. Whoever can change one of
// them has its rights.
var wholePrograms = []string{"mnet.exe", "mnetd.exe", "wintun.dll"}

// The commands of docs/operations.md, letter for letter, in its order.
// TestWholeHostFollowsTheDocs holds them to that.
const (
	docFolder     = `New-Item -ItemType Directory C:\Mnet`
	docReset      = `icacls C:\Mnet /reset`
	docRights     = `icacls C:\Mnet /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" "*S-1-5-32-545:(OI)(CI)RX"`
	docShow       = `icacls C:\Mnet`
	docNoState    = `Test-Path C:\MnetState`
	docDaemon     = `C:\Mnet\mnetd.exe -state C:\MnetState`
	docJoin       = `C:\Mnet\mnet.exe --state C:\MnetState up "INVITE-LINK"`
	docInstall    = `C:\Mnet\mnetd.exe -state C:\MnetState -service install`
	docStart      = `sc.exe start mnetd`
	docFirewall   = `New-NetFirewallRule -DisplayName "Mnet screen sharing" -Direction Inbound -Program "C:\Mnet\mnet.exe" -Protocol TCP -LocalPort 5909 -Action Allow`
	docStatus     = `C:\Mnet\mnet.exe --state C:\MnetState status`
	docHost       = `C:\Mnet\mnet.exe --state C:\MnetState session host`
	docLeave      = `C:\Mnet\mnet.exe --state C:\MnetState leave`
	docStop       = `sc.exe stop mnetd`
	docRemove     = `C:\Mnet\mnetd.exe -service remove`
	docNoFirewall = `Remove-NetFirewallRule -DisplayName "Mnet screen sharing"`
	docDelete     = `Remove-Item -Recurse -Force C:\Mnet, C:\MnetState`
)

// wholeFound is what is on the computer before the test starts.
type wholeFound struct {
	service bool     // a service called mnetd, running or not
	api     bool     // something answers where mnetd's local API is
	adapter bool     // an adapter of Mnet's name
	folders []string // of wholeDir and wholeState, those that exist
}

// refusal is why the test must not go on, "" for none: whatever is there
// belongs to somebody.
func (f wholeFound) refusal() string {
	switch {
	case f.service:
		return "a service called " + daemon.WindowsService + " is installed here"
	case f.api:
		return "something answers at the address of mnetd's local API"
	case f.adapter:
		return "there is a network adapter called " + wholeAdapter
	case len(f.folders) > 0:
		return strings.Join(f.folders, " and ") + " exists"
	}
	return ""
}

func lookAround() (f wholeFound, err error) {
	if f.service, err = serviceExists(daemon.WindowsService); err != nil {
		return f, err
	}
	network, addr := daemon.SocketPath(wholeState)
	if c, err := net.DialTimeout(network, addr, 3*time.Second); err == nil {
		c.Close()
		f.api = true
	}
	_, err = net.InterfaceByName(wholeAdapter)
	f.adapter = err == nil
	for _, dir := range []string{wholeDir, wholeState} {
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			f.folders = append(f.folders, dir)
		}
	}
	return f, nil
}

// serviceExists only asks. Anything but a clear no is a yes or an error.
func serviceExists(name string) (bool, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, err
	}
	defer windows.CloseServiceHandle(manager)
	name16, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false, err
	}
	service, err := windows.OpenService(manager, name16, windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	windows.CloseServiceHandle(service)
	return true, nil
}

var (
	hostAdvapi32 = windows.NewLazySystemDLL("advapi32.dll")
	hostGdi32    = windows.NewLazySystemDLL("gdi32.dll")

	procCreateRestrictedToken = hostAdvapi32.NewProc("CreateRestrictedToken")

	procFreeConsole              = hostKernel32.NewProc("FreeConsole")
	procAttachConsole            = hostKernel32.NewProc("AttachConsole")
	procSetConsoleCtrlHandler    = hostKernel32.NewProc("SetConsoleCtrlHandler")
	procGenerateConsoleCtrlEvent = hostKernel32.NewProc("GenerateConsoleCtrlEvent")
	procQueryPerformanceCounter  = hostKernel32.NewProc("QueryPerformanceCounter")
	procQueryPerformanceFreq     = hostKernel32.NewProc("QueryPerformanceFrequency")

	procGetSystemMetrics = hostUser32.NewProc("GetSystemMetrics")
	procGetAsyncKeyState = hostUser32.NewProc("GetAsyncKeyState")
	procGetCursorPos     = hostUser32.NewProc("GetCursorPos")
	procTranslateMessage = hostUser32.NewProc("TranslateMessage")
	procClientToScreen   = hostUser32.NewProc("ClientToScreen")
	procGetClientRect    = hostUser32.NewProc("GetClientRect")
	procSetTimer         = hostUser32.NewProc("SetTimer")
	procGetDC            = hostUser32.NewProc("GetDC")
	procReleaseDC        = hostUser32.NewProc("ReleaseDC")
	procFillRect         = hostUser32.NewProc("FillRect")

	procCreateSolidBrush = hostGdi32.NewProc("CreateSolidBrush")
	procDeleteObject     = hostGdi32.NewProc("DeleteObject")
)

const administrators = "S-1-5-32-544"

// privilegedGroups are those that Windows takes from an administrator's
// programs in an ordinary window.
var privilegedGroups = []string{
	administrators,
	"S-1-5-114",    // local account and member of Administrators
	"S-1-5-32-547", // Power Users
	"S-1-5-32-548", // Account Operators
	"S-1-5-32-549", // Server Operators
	"S-1-5-32-550", // Print Operators
	"S-1-5-32-551", // Backup Operators
	"S-1-5-32-552", // Replicator
	"S-1-5-32-556", // Network Configuration Operators
	"S-1-5-32-569", // Cryptographic Operators
	"S-1-5-32-578", // Hyper-V Administrators
}

// ordinaryToken is this process's token without its administrator's rights,
// as a program has that is started from an ordinary window: the privileged
// groups can only deny, the privileges are gone but for the one everybody
// has, and the integrity is medium. Where UAC is off, as on GitHub's runners,
// Windows keeps no such token ready, and the one that
// SaferComputeTokenFromLevel makes there keeps the administrator's rights.
func ordinaryToken() (windows.Token, error) { return tokenWithout(privilegedGroups) }

func tokenWithout(groups []string) (token windows.Token, err error) {
	var own windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(),
		windows.TOKEN_DUPLICATE|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_QUERY|windows.TOKEN_ADJUST_DEFAULT, &own); err != nil {
		return 0, fmt.Errorf("OpenProcessToken: %w", err)
	}
	defer own.Close()
	deny := make([]windows.SIDAndAttributes, len(groups))
	for i, g := range groups {
		if deny[i].Sid, err = windows.StringToSid(g); err != nil {
			return 0, err
		}
	}
	const disableMaxPrivilege = 1
	r, _, callErr := procCreateRestrictedToken.Call(uintptr(own), disableMaxPrivilege, uintptr(len(deny)), uintptr(unsafe.Pointer(&deny[0])),
		0, 0, 0, 0, uintptr(unsafe.Pointer(&token)))
	if r == 0 {
		return 0, fmt.Errorf("CreateRestrictedToken: %w", callErr)
	}
	defer func() {
		if err != nil {
			token.Close()
			token = 0
		}
	}()
	medium, err := windows.CreateWellKnownSid(windows.WinMediumLabelSid)
	if err != nil {
		return token, err
	}
	label := windows.Tokenmandatorylabel{Label: windows.SIDAndAttributes{Sid: medium, Attributes: windows.SE_GROUP_INTEGRITY}}
	if err = windows.SetTokenInformation(token, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&label)), label.Size()); err != nil {
		return token, fmt.Errorf("medium integrity: %w", err)
	}
	// What the program makes belongs to the user and not to the
	// administrators, or it could not open its own things again.
	user, err := own.GetTokenUser()
	if err != nil {
		return token, err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return token, err
	}
	var all []windows.EXPLICIT_ACCESS
	for _, sid := range []*windows.SID{user.User.Sid, system} {
		all = append(all, windows.EXPLICIT_ACCESS{AccessPermissions: windows.GENERIC_ALL, AccessMode: windows.GRANT_ACCESS,
			Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeValue: windows.TrusteeValueFromSID(sid)}})
	}
	acl, err := windows.ACLFromEntries(all, nil)
	if err != nil {
		return token, err
	}
	owner := struct{ sid *windows.SID }{user.User.Sid} // TOKEN_OWNER
	if err = windows.SetTokenInformation(token, windows.TokenOwner, (*byte)(unsafe.Pointer(&owner)), uint32(unsafe.Sizeof(owner))); err != nil {
		return token, fmt.Errorf("owner: %w", err)
	}
	dacl := struct{ acl *windows.ACL }{acl} // TOKEN_DEFAULT_DACL
	if err = windows.SetTokenInformation(token, windows.TokenDefaultDacl, (*byte)(unsafe.Pointer(&dacl)), uint32(unsafe.Sizeof(dacl))); err != nil {
		return token, fmt.Errorf("default DACL: %w", err)
	}
	return token, nil
}

// wholePart is this binary run as a part of the test, by the test. It returns
// the exit code.
func wholePart(part string) int {
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, part+":", err)
		return 1
	}
	if part == "who" {
		// Asks and touches nothing but the folder it is given.
		who, err := whoAmI(os.Args[1])
		if err != nil {
			return fail(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(who); err != nil {
			return fail(err)
		}
		return 0
	}
	if !realDesktopWanted(os.Getenv("MNET_REAL_DESKTOP"), os.Getenv("GITHUB_ACTIONS"), os.Getenv("RUNNER_ENVIRONMENT")) {
		fmt.Fprintln(os.Stderr, part+": only for GitHub's own runners")
		return 2
	}
	switch part {
	case "window":
		if err := wholeWindow(); err != nil {
			return fail(err)
		}
		return 0
	case "ask":
		askPart()
		return 0
	case "push":
		if err := pushPart(os.Args[1:]); err != nil {
			return fail(err)
		}
		return 0
	case "ctrl-c":
		pid, err := strconv.ParseUint(os.Args[1], 10, 32)
		if err == nil {
			err = pressCtrlC(uint32(pid))
		}
		if err != nil {
			return fail(err)
		}
		return 0
	}
	return fail(errors.New("no such part"))
}

// who is what a program is and may do.
type who struct {
	Elevated       bool   // Windows says that it has an administrator's rights
	Administrators string // that group in its token: enabled, deny only or absent
	Interactive    bool   // counts as a signed-in person's, who may read the viewer capability
	CanWrite       bool   // can put a file into the folder
	Token          string // the rest, for the log
}

// admin reports whether an administrator's rights are in effect. Elevated
// alone does not say that.
func (w who) admin() bool { return w.Administrators == "enabled" }

// describeToken fills in all but CanWrite.
func (w *who) describeToken(token windows.Token) error {
	w.Elevated = token.IsElevated()
	groups, err := token.GetTokenGroups()
	if err != nil {
		return err
	}
	w.Administrators = "absent"
	var say []string
	for _, g := range groups.AllGroups() {
		state := "off"
		switch {
		case g.Attributes&windows.SE_GROUP_USE_FOR_DENY_ONLY != 0:
			state = "deny only"
		case g.Attributes&windows.SE_GROUP_ENABLED != 0:
			state = "enabled"
		}
		if g.Sid.String() == administrators {
			w.Administrators = state
		}
		if g.Sid.IsWellKnown(windows.WinInteractiveSid) && state == "enabled" {
			w.Interactive = true
		}
		say = append(say, g.Sid.String()+" "+state)
	}
	number := func(class uint32) string {
		var n, size uint32
		if err := windows.GetTokenInformation(token, class, (*byte)(unsafe.Pointer(&n)), 4, &size); err != nil {
			return err.Error()
		}
		return strconv.Itoa(int(n))
	}
	integrity, err := integrityOf(token)
	if err != nil {
		integrity = err.Error()
	}
	var size uint32
	privileges := ""
	list := make([]uint64, 512)
	if err := windows.GetTokenInformation(token, windows.TokenPrivileges, (*byte)(unsafe.Pointer(&list[0])), uint32(8*len(list)), &size); err != nil {
		privileges = err.Error()
	} else {
		var names []string
		for _, p := range (*windows.Tokenprivileges)(unsafe.Pointer(&list[0])).AllPrivileges() {
			names = append(names, fmt.Sprintf("%d:%#x", p.Luid.LowPart, p.Attributes))
		}
		privileges = strings.Join(names, " ")
	}
	uac := "unknown"
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, registry.QUERY_VALUE); err == nil {
		if n, _, err := key.GetIntegerValue("EnableLUA"); err == nil {
			uac = strconv.FormatUint(n, 10)
		}
		key.Close()
	}
	w.Token = fmt.Sprintf("elevation type %s (1 default, 2 full, 3 limited), EnableLUA %s, integrity %s, privileges (number:attributes) %s, groups %s",
		number(windows.TokenElevationType), uac, integrity, privileges, strings.Join(say, ", "))
	return nil
}

func whoAmI(dir string) (w who, err error) {
	if err := w.describeToken(windows.GetCurrentProcessToken()); err != nil {
		return w, err
	}
	f, err := os.CreateTemp(dir, "ordinary-user-*")
	if err == nil {
		w.CanWrite = true
		f.Close()
		return w, os.Remove(f.Name())
	}
	if !errors.Is(err, os.ErrPermission) {
		return w, err
	}
	return w, nil
}

// integrityOf is a token's integrity level: S-1-16-8192 for an ordinary
// program, S-1-16-12288 for an administrator's.
func integrityOf(token windows.Token) (string, error) {
	label := make([]uint64, 16) // Windows wants it aligned
	var size uint32
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&label[0])), uint32(8*len(label)), &size); err != nil {
		return "", err
	}
	return (*windows.Tokenmandatorylabel)(unsafe.Pointer(&label[0])).Label.Sid.String(), nil
}

// processRights says what a process may do, or why this one is not told.
func processRights(pid uint32) string {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fmt.Sprintf("OpenProcess: %v", err)
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return fmt.Sprintf("OpenProcessToken: %v", err)
	}
	defer token.Close()
	integrity, err := integrityOf(token)
	if err != nil {
		return fmt.Sprintf("its integrity: %v", err)
	}
	return fmt.Sprintf("elevated %v, integrity %s", token.IsElevated(), integrity)
}

// describeFront says which window has the keyboard, and its program's rights.
func describeFront() string {
	front := windows.GetForegroundWindow()
	return describeWindow(front) + ", " + processRights(processOf(front))
}

// pushed is one try to move the pointer.
type pushed struct {
	X, Y     int
	Said     string // what Inject returned
	From, To [2]int32
	Front    string // as this program sees it
}

func (p pushed) moved() bool { return p.From != p.To }

// pushPart moves the pointer to each "x,y" as the host does for a viewer, and
// says what came of it (wholePart).
func pushPart(places []string) error {
	winscreen.SetDPIAware()
	screenW, _, _ := procGetSystemMetrics.Call(0)
	screenH, _, _ := procGetSystemMetrics.Call(1)
	mouse, err := winscreen.NewInjector(int(screenW), int(screenH))
	if err != nil {
		return err
	}
	defer mouse.Close()
	pointer := func() (at [2]int32) {
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&at)))
		return at
	}
	for _, place := range places {
		var p pushed
		if _, err := fmt.Sscanf(place, "%d,%d", &p.X, &p.Y); err != nil {
			return err
		}
		p.Front, p.From = describeFront(), pointer()
		p.Said = fmt.Sprint(mouse.Inject(session.InputEvent{Kind: "pointer", Action: "move", X: p.X, Y: p.Y}))
		time.Sleep(100 * time.Millisecond)
		p.To = pointer()
		if err := json.NewEncoder(os.Stdout).Encode(p); err != nil {
			return err
		}
	}
	return nil
}

// pressCtrlC does to a program's console what the keys do. It leaves this
// process without a console.
func pressCtrlC(pid uint32) error {
	procFreeConsole.Call()
	if r, _, err := procAttachConsole.Call(uintptr(pid)); r == 0 {
		return fmt.Errorf("AttachConsole: %w", err)
	}
	// Everybody at that console hears it, this process as well.
	if r, _, err := procSetConsoleCtrlHandler.Call(0, 1); r == 0 {
		return fmt.Errorf("SetConsoleCtrlHandler: %w", err)
	}
	if r, _, err := procGenerateConsoleCtrlEvent.Call(windows.CTRL_C_EVENT, 0); r == 0 {
		return fmt.Errorf("GenerateConsoleCtrlEvent: %w", err)
	}
	return nil
}

// ticks is a clock that processes of one computer share, finer than theirs of
// the day.
func ticks() time.Duration {
	var n, perSecond int64
	procQueryPerformanceCounter.Call(uintptr(unsafe.Pointer(&n)))
	procQueryPerformanceFreq.Call(uintptr(unsafe.Pointer(&perSecond)))
	return time.Duration(n/perSecond)*time.Second + time.Duration(n%perSecond*int64(time.Second)/perSecond)
}

// The window is in the corner of the screen, out of the way of the dialogs.
const (
	wholeWindowClass           = "MnetWholeHostTest"
	wholeWindowX, wholeWindowY = 20, 20
	wholeWindowW, wholeWindowH = 360, 240
	wholeBarH                  = 16 // the strip that changes, at the bottom
)

// wholeColours are the window's quarters: top left, top right, bottom left
// and bottom right.
var wholeColours = [4]color.RGBA{{220, 30, 30, 255}, {30, 180, 60, 255}, {40, 60, 210, 255}, {230, 200, 40, 255}}

// windowSaid is what the window says of itself (What "window", with its size
// in N and M) and of what it hears.
type windowSaid struct {
	At   time.Duration // by ticks
	What string
	X, Y int
	N, M int
}

func (s windowSaid) kind() string {
	what, _, _ := strings.Cut(s.What, " ")
	return what
}

// wholeWindow shows a window until its input ends, and writes what the window
// hears. It is a program of its own, because the injector of a program without
// an administrator's rights cannot reach a window of one with them.
func wholeWindow() error {
	runtime.LockOSThread()
	winscreen.SetDPIAware()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	out := json.NewEncoder(os.Stdout)
	say := func(what string, x, y, n, m int) { _ = out.Encode(windowSaid{ticks(), what, x, y, n, m}) }
	fill := func(dc uintptr, r windows.Rect, c color.RGBA) {
		brush, _, _ := procCreateSolidBrush.Call(uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16)
		procFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), brush)
		procDeleteObject.Call(brush)
	}
	const (
		wmEraseBkgnd                         = 0x0014
		wmKeyDown, wmKeyUp, wmChar           = 0x0100, 0x0101, 0x0102
		wmTimer                              = 0x0113
		wmMouseMove, wmLeftDown, wmLeftUp    = 0x0200, 0x0201, 0x0202
		popupVisible, topmostTool, everyTick = 0x90000000, 0x00000088, 33
	)
	step := int32(0)
	proc := windows.NewCallback(func(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
		x, y := int(int16(lParam)), int(int16(lParam>>16))
		switch message {
		case wmEraseBkgnd:
			for i, c := range wholeColours {
				left, top := int32(i%2)*wholeWindowW/2, int32(i/2)*wholeWindowH/2
				fill(wParam, windows.Rect{Left: left, Top: top, Right: left + wholeWindowW/2, Bottom: top + wholeWindowH/2}, c)
			}
			return 1
		case wmTimer:
			// Something has to change, or there is no new picture to send.
			step = (step + 6) % wholeWindowW
			dc, _, _ := procGetDC.Call(window)
			bar := windows.Rect{Top: wholeWindowH - wholeBarH, Right: wholeWindowW, Bottom: wholeWindowH}
			fill(dc, bar, color.RGBA{A: 255})
			bar.Left, bar.Right = step, step+60
			fill(dc, bar, color.RGBA{255, 255, 255, 255})
			procReleaseDC.Call(window, dc)
			return 0
		case wmMouseMove:
			say("move", x, y, int(wParam&1), 0)
		case wmLeftDown:
			say("left down", x, y, 0, 0)
		case wmLeftUp:
			say("left up", x, y, 0, 0)
		case wmKeyDown:
			say("key down", 0, 0, int(wParam), 0)
		case wmKeyUp:
			say("key up", 0, 0, int(wParam), 0)
		case wmChar:
			say("char", 0, 0, int(wParam), 0)
		}
		r, _, _ := procDefWindowProcW.Call(window, uintptr(message), wParam, lParam)
		return r
	})
	name := windows.StringToUTF16Ptr(wholeWindowClass)
	instance, _, _ := procGetModuleHandleW.Call(0)
	class := windowClass{proc: proc, instance: instance, className: name}
	class.size = uint32(unsafe.Sizeof(class))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); r == 0 {
		return fmt.Errorf("RegisterClassEx: %w", err)
	}
	window, _, err := procCreateWindowExW.Call(topmostTool, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), popupVisible,
		wholeWindowX, wholeWindowY, wholeWindowW, wholeWindowH, 0, 0, instance, 0)
	if window == 0 {
		return fmt.Errorf("CreateWindowEx: %w", err)
	}
	if r, _, err := procSetTimer.Call(window, 1, everyTick, 0); r == 0 {
		return fmt.Errorf("SetTimer: %w", err)
	}
	var client windows.Rect
	var corner struct{ x, y int32 }
	procGetClientRect.Call(window, uintptr(unsafe.Pointer(&client)))
	procClientToScreen.Call(window, uintptr(unsafe.Pointer(&corner)))
	say("window", int(corner.x), int(corner.y), int(client.Right), int(client.Bottom))
	var m windowMessage
	for {
		// 0 is WM_QUIT and -1 a failure.
		if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return errors.New("the window is gone")
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// program is one that the test started, with what it said so far.
type program struct {
	name string
	cmd  *exec.Cmd
	in   io.WriteCloser
	over chan struct{} // closed when it has ended, err then says how
	err  error

	hear func(string) // instead of the test's log

	mu    sync.Mutex
	part  []byte // of a line
	lines []string
}

// Write takes in what the program says. It is both its outputs, so exec calls
// it from one goroutine.
func (p *program) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.part = append(p.part, b...)
	for {
		line, rest, ok := bytes.Cut(p.part, []byte("\n"))
		if !ok {
			return len(b), nil
		}
		text := strings.TrimRight(string(line), "\r")
		p.part = rest
		p.lines = append(p.lines, text)
		p.hear(text)
	}
}

// said reports whether a line has words in it, from the from-th line on, and
// how many lines there are.
func (p *program) said(words string, from int) (bool, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(p.lines[min(from, len(p.lines)):], func(l string) bool { return strings.Contains(l, words) }), len(p.lines)
}

func (p *program) running() bool {
	select {
	case <-p.over:
		return false
	default:
		return true
	}
}

// whole is the state of the test.
type whole struct {
	t      *testing.T
	person *person
	env    []string      // of the programs it starts
	token  windows.Token // an ordinary window's, 0 for this process's own
	is     who           // what programs with token are
	took   []string      // what a person wants to know, for the end
}

func (w *whole) note(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	w.t.Log(line)
	w.took = append(w.took, line)
}

// start starts a program. flags are how its console is made.
func (w *whole) start(name string, flags uint32, token windows.Token, env []string, hear func(string), argv ...string) *program {
	w.t.Helper()
	p := &program{name: name, over: make(chan struct{}), hear: hear}
	if hear == nil {
		p.hear = func(line string) { w.t.Logf("%s: %s", name, line) }
	}
	p.cmd = exec.Command(argv[0], argv[1:]...)
	p.cmd.Env = append(slices.Clone(w.env), env...)
	p.cmd.Stdout, p.cmd.Stderr = p, p
	p.cmd.WaitDelay = 5 * time.Second
	p.cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, Token: syscall.Token(token)}
	in, err := p.cmd.StdinPipe()
	if err == nil {
		err = p.cmd.Start()
	}
	if err != nil {
		w.t.Fatalf("start %s: %v", name, err)
	}
	p.in = in
	go func() {
		p.err = p.cmd.Wait()
		close(p.over)
	}()
	w.t.Cleanup(func() {
		if p.running() {
			_ = p.cmd.Process.Kill()
		}
		select {
		case <-p.over:
		case <-time.After(15 * time.Second):
			w.t.Errorf("%s does not end", name)
		}
	})
	return p
}

// run runs a program to its end and returns what it said.
func (w *whole) run(token windows.Token, env []string, argv ...string) (string, error) {
	w.t.Helper()
	p := w.start(filepath.Base(argv[0]), windows.CREATE_NO_WINDOW, token, env, func(string) {}, argv...)
	p.in.Close()
	select {
	case <-p.over:
	case <-time.After(90 * time.Second):
		return "", fmt.Errorf("%s does not end", p.name)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.TrimSpace(strings.Join(append(slices.Clone(p.lines), string(p.part)), "\n")), p.err
}

// powershell runs a command as typed into an Administrator window.
func (w *whole) powershell(command string) (string, error) {
	w.t.Helper()
	return w.run(0, nil, filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`),
		"-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference = 'Stop'; "+command+"; exit $LASTEXITCODE")
}

// step is powershell for a documented command, which has to work.
func (w *whole) step(command string) {
	w.t.Helper()
	out, err := w.powershell(command)
	if err != nil {
		w.t.Fatalf("%s\nfailed: %v\n%s", command, err, out)
	}
	w.t.Logf("%s\n%s", command, out)
}

// part runs this binary as a part of the test.
func (w *whole) part(token windows.Token, part string, args ...string) (string, error) {
	w.t.Helper()
	self, err := os.Executable()
	if err != nil {
		w.t.Fatal(err)
	}
	return w.run(token, []string{wholePartEnv + "=" + part}, append([]string{self}, args...)...)
}

// testWindow is the test's window, in a program of its own.
type testWindow struct {
	*program
	*ear
	window windows.HWND
	at     windowSaid
}

func (w *whole) showWindow(token windows.Token) *testWindow {
	w.t.Helper()
	self, err := os.Executable()
	if err != nil {
		w.t.Fatal(err)
	}
	tw := &testWindow{ear: &ear{}}
	tw.program = w.start("window", windows.CREATE_NO_WINDOW, token, []string{wholePartEnv + "=window"}, tw.ear.hear, self)
	if !w.until(20*time.Second, func() bool {
		said, _ := tw.since(0, "window")
		if len(said) > 0 {
			tw.at = said[0]
		}
		return len(said) > 0
	}) {
		said, _ := tw.since(0)
		w.t.Fatalf("the test's window does not show: %+v", said)
	}
	tw.window = windows.HWND(childOf(uint32(tw.cmd.Process.Pid), 0, wholeWindowClass, func(string) bool { return true }))
	return tw
}

// workIn has the person click in the test's window, and so give it the
// keyboard.
func (w *whole) workIn(tw *testWindow) {
	w.t.Helper()
	_, mark := tw.since(0)
	heard := func() []windowSaid { h, _ := tw.since(mark, "left"); return h }
	// The window may have just opened, and a click then can fall through it.
	lost, ok := pressUntil(func() { w.person.clickOn(w.t, uintptr(tw.window)) }, func() bool { return len(heard()) >= 2 }, time.Now().Add(5*time.Second), time.Second)
	if !ok || len(heard()) != 2 {
		w.t.Errorf("the person's own click: the window heard %+v, and %d clicks did nothing; in front is %s", heard(), lost, describeFront())
	} else {
		w.t.Logf("the person's own click arrived; lost before it: %d", lost)
	}
	w.keyboardIn(tw.window, "after the person's own click")
}

// keyboardIn checks which window has the keyboard.
func (w *whole) keyboardIn(want windows.HWND, when string) {
	w.t.Helper()
	if !w.until(time.Second, func() bool { return windows.GetForegroundWindow() == want }) {
		w.t.Errorf("%s the keyboard is in %s, and not in %s", when, describeFront(), describeWindow(want))
		return
	}
	w.t.Logf("%s the keyboard is in %s", when, describeFront())
}

// refusedInput finds out what comes of the mouse of a program with an ordinary
// window's rights, such as the host, while a window of an administrator's
// program has the keyboard and while an ordinary one has it.
func (w *whole) refusedInput() {
	t := w.t
	t.Helper()
	if w.token == 0 {
		return // the host has an administrator's rights itself
	}
	for _, c := range []struct {
		name  string
		token windows.Token
	}{{"an administrator's window", 0}, {"an ordinary window", w.token}} {
		tw := w.showWindow(c.token)
		w.workIn(tw)
		// Into the window, to where the runner's own terminal is, which is an
		// administrator's, and from there back.
		out, err := w.part(w.token, "push", "100,100", "700,400", "300,200")
		if err != nil {
			t.Errorf("the program that moves the pointer: %v\n%s", err, out)
		}
		moved, tries := 0, 0
		for line := range strings.SplitSeq(out, "\n") {
			var p pushed
			if json.Unmarshal([]byte(line), &p) != nil {
				t.Logf("it says %q", line)
				continue
			}
			tries++
			if p.moved() {
				moved++
			}
			t.Logf("with %s in front: %+v", c.name, p)
		}
		w.note("with %s in front, a program without an administrator's rights moved the pointer %d times of %d", c.name, moved, tries)
		if c.token != 0 && moved == 0 {
			t.Error("Windows takes no input for an ordinary window either")
		}
		tw.in.Close()
		select {
		case <-tw.over:
		case <-time.After(5 * time.Second):
			t.Fatal("the test's window does not close")
		}
	}
}

func (w *whole) until(within time.Duration, ok func() bool) bool {
	for deadline := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// ctrlC presses Ctrl+C in a program's console and waits for its end.
func (w *whole) ctrlC(p *program, within time.Duration) {
	w.t.Helper()
	from := time.Now()
	if out, err := w.part(0, "ctrl-c", strconv.Itoa(p.cmd.Process.Pid)); err != nil {
		w.t.Fatalf("Ctrl+C for %s: %v\n%s", p.name, err, out)
	}
	select {
	case <-p.over:
	case <-time.After(within):
		w.t.Fatalf("%s goes on %v after Ctrl+C", p.name, within)
	}
	if p.err != nil {
		w.t.Errorf("%s ended after Ctrl+C with: %v", p.name, p.err)
	}
	w.note("%s ended %v after Ctrl+C", p.name, time.Since(from).Round(time.Millisecond))
}

// wholeControl is the control server, asked as its dashboard asks it.
type wholeControl struct {
	base, network string
	hc            *http.Client
}

func newWholeControl(t *testing.T, base string) *wholeControl {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &wholeControl{base: base, hc: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

// makeNetwork signs in and makes the network home.
func (c *wholeControl) makeNetwork(t *testing.T, password string) {
	t.Helper()
	var ignored any
	if err := c.post("/admin/api/login", map[string]string{"password": password}, &ignored); err != nil {
		t.Fatal(err)
	}
	var network netmap.Network
	if err := c.post("/admin/api/networks", map[string]string{"name": "home"}, &network); err != nil {
		t.Fatal(err)
	}
	c.network = network.ID
}

func (c *wholeControl) post(path string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	r, err := c.hc.Post(c.base+path, "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", path, r.StatusCode)
	}
	return json.NewDecoder(r.Body).Decode(out)
}

func (c *wholeControl) invite(t *testing.T) string {
	t.Helper()
	var made struct {
		Link string `json:"link"`
	}
	if err := c.post("/admin/api/invites", map[string]string{"network_id": c.network}, &made); err != nil || made.Link == "" {
		t.Fatalf("no invite: %v", err)
	}
	return made.Link
}

func (w *whole) controlServer(files string) *wholeControl {
	t := w.t
	t.Helper()
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	probe.Close()
	c := newWholeControl(t, "http://"+addr)
	password := rand.Text()
	server := w.start("mnet-control", windows.CREATE_NO_WINDOW, 0, []string{"MNET_ADMIN_PASSWORD=" + password}, nil,
		filepath.Join(files, "mnet-control.exe"), "--listen", addr, "--base-url", c.base, "--data", filepath.Join(t.TempDir(), "control.json"))
	if !w.until(20*time.Second, func() bool {
		r, err := c.hc.Get(c.base + "/healthz")
		if err != nil {
			return !server.running()
		}
		r.Body.Close()
		return r.StatusCode == http.StatusOK
	}) || !server.running() {
		t.Fatal("the control server does not start")
	}
	c.makeNetwork(t, password)
	return c
}

// wholeDevice is the second device: Mnet's engine as phones use it, with a
// network stack of its own in place of an adapter.
type wholeDevice struct {
	d   *daemon.Daemon
	net *proofnet.Net
}

// joinAsSecond has the second device join with an invite. It opens no port
// yet. up starts it.
func joinAsSecond(t *testing.T, link string) (d *daemon.Daemon, addr netip.Addr, up func() error) {
	t.Helper()
	server, network, key, err := invite.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if d, err = daemon.New(daemon.Config{StateDir: filepath.Join(t.TempDir(), "state")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ip, err := d.Prepare(server, network, wholeViewer, key)
	if err != nil {
		t.Fatalf("the second device does not join: %v", err)
	}
	if addr, err = netip.ParseAddr(ip); err != nil {
		t.Fatal(err)
	}
	return d, addr, func() error { return d.Up(server, network, wholeViewer, key) }
}

func secondDevice(t *testing.T, link string) *wholeDevice {
	t.Helper()
	d, addr, up := joinAsSecond(t, link)
	tun, stack, err := proofnet.CreateNetTUN([]netip.Addr{addr}, nil, daemon.MTU)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetTUN(tun); err != nil {
		t.Fatal(err)
	}
	if err := up(); err != nil {
		t.Fatalf("the second device does not come up: %v", err)
	}
	return &wholeDevice{d: d, net: stack}
}

func (d *wholeDevice) dial(peer daemon.SessionPeer, within time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	c, err := d.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(netip.MustParseAddr(peer.IPv4), netmap.SessionPort))
	if err != nil {
		return nil, err // and no *gonet.TCPConn that is nil
	}
	return c, nil
}

// watching is one session of the second device.
type watching struct {
	mux     *session.Mux
	viewer  *session.Viewer
	control *session.ViewerControl

	mu    sync.Mutex
	video []wholeUnit
	still int
}

type wholeUnit struct {
	at   time.Time
	data []byte
	key  bool
}

func (v *watching) units() []wholeUnit {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.video)
}

func watch(m *session.Mux) *watching {
	v := &watching{mux: m, control: session.NewViewerControl(nil)}
	v.viewer = session.ConnectViewerWithOptions(m, session.ViewerOptions{
		Control: v.control,
		OnVideo: func(fr session.ScreenFrame) {
			v.mu.Lock()
			defer v.mu.Unlock()
			v.video = append(v.video, wholeUnit{time.Now(), bytes.Clone(fr.Video), fr.Key})
		},
		OnFrame: func(session.ScreenFrame) {
			v.mu.Lock()
			defer v.mu.Unlock()
			v.still++
		},
	})
	return v
}

// send sends what the browser viewer would for the same event.
func (v *watching) send(in webInput) error {
	st := v.control.Snapshot()
	if g := v.viewer.Geometry(); g != nil && in.Kind == "pointer" {
		in.FW, in.FH = g.Width, g.Height
	}
	ev, ok := in.event(webAbilitiesFor(st))
	if !ok {
		return fmt.Errorf("the browser viewer would not send %+v with control %q", in, st.State)
	}
	return v.viewer.SendInputFor(st, ev)
}

// answer finds a question of the host's, reads it, and says OK. It returns
// when that was. The person worked in the window worked until then.
func (w *whole) answer(host *program, title string, how int, worked windows.HWND) time.Time {
	t := w.t
	t.Helper()
	pid := uint32(host.cmd.Process.Pid)
	from := time.Now()
	var dialog windows.HWND
	if !w.until(15*time.Second, func() bool {
		dialog = windows.HWND(childOf(pid, 0, dialogClass, func(s string) bool { return s == title }))
		return dialog != 0 && windows.IsWindowVisible(dialog) &&
			childOf(pid, uintptr(dialog), "Static", func(s string) bool { return strings.Contains(s, `"`+wholeViewer+`"`) }) != 0
	}) {
		keepDesktop(t, "whole-no-question")
		t.Fatalf("no question %q that names the device; %s; in front is %s", title, describeBoxes(pid), describeWindow(windows.GetForegroundWindow()))
	}
	onTop, cover := staysOnTop(dialog), describeCover(dialog)
	t.Logf("%q shows after %v: %s, %s; in front is %s", title, time.Since(from).Round(time.Millisecond), describeWindow(dialog), cover, describeWindow(windows.GetForegroundWindow()))
	if !onTop {
		t.Error("the question did not stay on top from the start")
	}
	time.Sleep(afterReading)
	keepDesktop(t, "whole-"+strings.Trim(strings.NewReplacer(" ", "-", ":", "", "?", "").Replace(title), "-"))
	howToPressOK[how].press(t, w.person, dialog)
	pressed := time.Now()
	if !w.until(3*time.Second, func() bool { return !windows.IsWindow(dialog) }) {
		t.Fatalf("OK by %s does not close the question; %s; in front is %s", howToPressOK[how].name, describeBoxes(pid), describeWindow(windows.GetForegroundWindow()))
	}
	w.keyboardIn(worked, fmt.Sprintf("after OK for %q", title))
	return pressed
}

// view connects the second device and answers its question.
func (w *whole) view(d *wholeDevice, peer daemon.SessionPeer, host *program, how int) *watching {
	t := w.t
	t.Helper()
	dialed, worked := time.Now(), windows.GetForegroundWindow()
	conn, err := d.dial(peer, 15*time.Second)
	if err != nil {
		t.Fatalf("the second device does not reach the host: %v", err)
	}
	type joined struct {
		mux *session.Mux
		err error
	}
	got := make(chan joined, 1)
	go func() {
		m, err := dialAuthorizedCLIHello(conn, wholeViewer, time.Minute, peer,
			func() ([]daemon.SessionPeer, error) { return d.d.SessionPeers(), nil },
			session.Hello{ControlV1: true, Codecs: []string{"h264"}})
		got <- joined{m, err}
	}()
	pressed := w.answer(host, "Mnet: see this screen?", how, worked)
	var j joined
	select {
	case j = <-got:
	case <-time.After(15 * time.Second):
		conn.Close()
		t.Fatal("the host does not answer after OK")
	}
	if j.err != nil {
		t.Fatalf("not let in after OK: %v", j.err)
	}
	v := watch(j.mux)
	t.Cleanup(func() { j.mux.Close() })
	if !w.until(30*time.Second, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return len(v.video)+v.still > 0
	}) {
		t.Fatal("no picture came")
	}
	arrived := time.Now()
	if u := v.units(); len(u) > 0 {
		arrived = u[0].at
	}
	w.note("first picture %v after OK (%v after connecting, with the question)", arrived.Sub(pressed).Round(time.Millisecond), arrived.Sub(dialed).Round(time.Millisecond))
	return v
}

// takeControl asks for control and answers the question.
func (w *whole) takeControl(v *watching, host *program, how int) {
	t := w.t
	t.Helper()
	if !w.until(10*time.Second, func() bool { return v.control.Snapshot().State == "available" }) {
		t.Fatalf("control cannot be asked for: %+v", v.control.Snapshot())
	}
	worked := windows.GetForegroundWindow()
	if err := v.control.Request(); err != nil {
		t.Fatal(err)
	}
	pressed := w.answer(host, "Mnet: allow control?", how, worked)
	if !w.until(10*time.Second, func() bool { return v.control.Snapshot().State == "allowed" }) {
		t.Fatalf("no control after OK: %+v", v.control.Snapshot())
	}
	w.note("control %v after OK", time.Since(pressed).Round(time.Millisecond))
}

// decodeAll makes pictures of H.264 units with ffmpeg and returns the last
// and how many there were. PNG says its own size, so nothing is assumed.
func decodeAll(units []wholeUnit) (last image.Image, n int, err error) {
	var in bytes.Buffer
	for _, u := range units {
		in.Write(u.data)
	}
	var said bytes.Buffer
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "h264", "-i", "-", "-fps_mode", "passthrough",
		"-f", "image2pipe", "-c:v", "png", "-compression_level", "1", "-")
	cmd.Stdin, cmd.Stderr = &in, &said
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return nil, 0, err
	}
	for r := bufio.NewReader(out); ; n++ {
		if _, err := r.Peek(1); err != nil {
			break
		}
		img, err := png.Decode(r)
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, n, fmt.Errorf("picture %d: %w", n, err)
		}
		last = img
	}
	if err := cmd.Wait(); err != nil {
		return last, n, fmt.Errorf("%w: %s", err, strings.TrimSpace(said.String()))
	}
	if n == 0 {
		return nil, 0, errors.New("no picture: " + strings.TrimSpace(said.String()))
	}
	return last, n, nil
}

// wholeWindowIn is what is wrong with the window's four colours in a picture
// of the screen, "" for nothing.
func wholeWindowIn(img image.Image, at windowSaid, screenW, screenH int) string {
	b := img.Bounds()
	for i, want := range wholeColours {
		// The middle of each quarter, which has no strip.
		x := (at.X + at.N/4 + i%2*at.N/2) * b.Dx() / screenW
		y := (at.Y + at.M/4 + i/2*at.M/2) * b.Dy() / screenH
		r, g, bl, _ := img.At(x, y).RGBA()
		for _, d := range [3]int{int(r>>8) - int(want.R), int(g>>8) - int(want.G), int(bl>>8) - int(want.B)} {
			if d < -45 || d > 45 {
				return fmt.Sprintf("quarter %d at (%d,%d) is %d,%d,%d and not %d,%d,%d", i, x, y, r>>8, g>>8, bl>>8, want.R, want.G, want.B)
			}
		}
	}
	return ""
}

// ear is what the window has said.
type ear struct {
	mu   sync.Mutex
	said []windowSaid
}

func (e *ear) hear(line string) {
	var s windowSaid
	if json.Unmarshal([]byte(line), &s) != nil {
		s = windowSaid{What: "? " + line}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.said = append(e.said, s)
}

func (e *ear) since(mark int, kinds ...string) (heard []windowSaid, next int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.said[mark:] {
		if len(kinds) == 0 || slices.Contains(kinds, s.kind()) {
			heard = append(heard, s)
		}
	}
	return heard, len(e.said)
}

// keysHeld are the virtual keys that are down now, the mouse's buttons
// included.
func keysHeld() []int {
	down := []int{}
	for vk := 1; vk < 255; vk++ {
		if r, _, _ := procGetAsyncKeyState.Call(uintptr(vk)); r&0x8000 != 0 {
			down = append(down, vk)
		}
	}
	return down
}

func (w *whole) nothingHeld(when string) {
	w.t.Helper()
	if !w.until(3*time.Second, func() bool { return len(keysHeld()) == 0 }) {
		w.t.Errorf("%s the virtual keys %#x are still down", when, keysHeld())
		return
	}
	w.t.Logf("%s nothing is held down", when)
}

func (w *whole) expect(e *ear, mark int, what string, kinds []string, right func([]windowSaid) bool) []windowSaid {
	w.t.Helper()
	var heard []windowSaid
	if !w.until(5*time.Second, func() bool {
		heard, _ = e.since(mark, kinds...)
		return right(heard)
	}) {
		all, _ := e.since(mark)
		keepDesktop(w.t, "whole-input-failed")
		w.t.Errorf("%s: the window heard %+v; in front is %s", what, all, describeFront())
		return nil
	}
	w.t.Logf("%s: the window heard %d messages of it", what, len(heard))
	return heard
}

// setUp follows the documentation up to a running service, and has everything
// undone when the test ends.
func (w *whole) setUp(files string, c *wholeControl) {
	t := w.t
	t.Helper()
	found, err := lookAround()
	if err != nil {
		t.Fatal(err)
	}
	if why := found.refusal(); why != "" {
		t.Fatalf("not touching this computer: %s", why)
	}
	t.Cleanup(w.undo)
	w.step(docFolder)
	w.step(docShow) // what a new folder has here
	w.step(docReset)
	w.step(docRights)
	w.step(docShow)
	if out, err := w.powershell(docNoState); err != nil || out != "False" {
		t.Fatalf("%s says %q (%v)", docNoState, out, err)
	}
	if err := os.WriteFile(wholeMark, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range wholePrograms {
		b, err := os.ReadFile(filepath.Join(files, name))
		if err == nil {
			err = os.WriteFile(filepath.Join(wholeDir, name), b, 0o700)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{wholeDir}
	for _, name := range wholePrograms {
		paths = append(paths, filepath.Join(wholeDir, name))
	}
	for _, path := range paths {
		owner, list, err := rightsOf(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s belongs to %s and has the rights %v", path, owner, list)
		if why := documentedRights(list); why != "" {
			t.Errorf("%s: %s", path, why)
		}
		if safe, who := ownerOf(owner); safe {
			t.Logf("its owner is %s", who)
		} else {
			w.note("UNPROVEN: that %s belongs to the administrators: here it belongs to %s", path, who)
		}
	}
	w.ordinaryWindow()

	console := w.start("mnetd", windows.CREATE_NO_WINDOW, 0, nil, nil, strings.Fields(docDaemon)...)
	if !w.until(20*time.Second, func() bool {
		ready, _ := console.said("ready", 0)
		return ready || !console.running()
	}) || !console.running() {
		t.Fatal("mnetd does not start in a console")
	}
	from := time.Now()
	out, err := w.powershell(strings.Replace(docJoin, "INVITE-LINK", c.invite(t), 1))
	if err != nil || !strings.Contains(out, "Connected to home") {
		t.Fatalf("mnet up with the invite: %v\n%s", err, out)
	}
	w.note("joined with the invite in %v, with a new Wintun adapter", time.Since(from).Round(time.Millisecond))
	w.ctrlC(console, 20*time.Second)

	w.step(docInstall)
	from = time.Now()
	w.step(docStart)
	var last string
	if !w.until(60*time.Second, func() bool {
		last, err = w.run(w.token, nil, strings.Fields(docStatus)...)
		return err == nil && strings.HasPrefix(last, "status:  up")
	}) {
		t.Fatalf("the service does not come up: %v\n%s", err, last)
	}
	w.note("the service was up %v after it was started", time.Since(from).Round(time.Millisecond))
	t.Logf("mnet status in an ordinary window:\n%s", last)
	var st daemon.Status
	if !w.until(15*time.Second, func() bool { st, err = w.status(); return err == nil && st.DNSReady }) {
		t.Errorf("the service's private DNS does not get ready: %v, %q", err, st.DNSError)
	} else {
		w.note("private DNS was seen ready %v after the service was started", time.Since(from).Round(time.Millisecond))
	}
	if st.Warning != "" {
		t.Errorf("the service warns: %s", st.Warning)
	}

	adapter, err := net.InterfaceByName(wholeAdapter)
	if err != nil {
		t.Fatalf("the service is up without its adapter: %v", err)
	}
	addrs, _ := adapter.Addrs()
	// Go has one number for an adapter, which does not say whose it is. Only
	// IPv4's counts: Mnet carries no IPv6, whose size nobody sets.
	sizes, err := w.powershell(askSizes(adapter.Index))
	w.note("adapter %s: packet sizes %q, Go says %d; addresses %v", adapter.Name, strings.Fields(sizes), adapter.MTU, addrs)
	if err != nil || !slices.Contains(strings.Fields(sizes), fmt.Sprintf("IPv4=%d", daemon.MTU)) {
		t.Errorf("Windows' packet sizes for the adapter are %q (%v), and Mnet carries %d", sizes, err, daemon.MTU)
	}
}

// askSizes has Windows tell an adapter's packet size for each family it has.
func askSizes(adapter int) string {
	return fmt.Sprintf(`Get-NetIPInterface -InterfaceIndex %d | ForEach-Object { "$($_.AddressFamily)=$($_.NlMtu)" }`, adapter)
}

// ordinaryWindow finds out whether programs can be started here as from an
// ordinary window, and has the test use that. Where they cannot, the rest of
// the test runs as Administrator and says so.
func (w *whole) ordinaryWindow() {
	t := w.t
	t.Helper()
	if err := w.is.describeToken(windows.GetCurrentProcessToken()); err != nil {
		t.Fatal(err)
	}
	t.Logf("this test: %+v", w.is)
	unproven := func(format string, args ...any) {
		w.note("UNPROVEN: that session host works with an ordinary window's rights. It ran as Administrator, because "+format, args...)
	}
	token, err := ordinaryToken()
	if err != nil {
		unproven("no such token could be made: %v", err)
		return
	}
	t.Cleanup(func() { token.Close() })
	out, err := w.part(token, "who", wholeDir)
	var is who
	if err == nil {
		err = json.Unmarshal([]byte(out), &is)
	}
	if err != nil {
		unproven("no program starts with such a token: %v %s", err, out)
		return
	}
	t.Logf("an ordinary window's programs: %+v", is)
	if is.admin() {
		unproven("the token made for it still has an administrator's rights")
		return
	}
	if !is.Interactive {
		t.Error("an ordinary window's programs do not count as a signed-in person's")
	}
	if is.CanWrite {
		t.Errorf("an ordinary window's programs can change %s, from which the service runs as SYSTEM", wholeDir)
	}
	w.token, w.is = token, is
}

// rightsOf is who owns a file or folder and its list of rights, as SDDL has
// them, such as BA and A;OICI;FA;;;SY.
func rightsOf(path string) (owner string, list []string, err error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", nil, fmt.Errorf("the rights of %s: %w", path, err)
	}
	head, dacl, ok := strings.Cut(sd.String(), "D:")
	if !ok {
		return "", nil, fmt.Errorf("%s has no list of rights: everybody may do everything", path)
	}
	_, entries, _ := strings.Cut(dacl, "(")
	for entry := range strings.SplitSeq(entries, "(") {
		if entry = strings.TrimSuffix(entry, ")"); entry != "" {
			list = append(list, entry)
		}
	}
	return strings.TrimPrefix(head, "O:"), list, nil
}

// ownerOf says who an owner is in SDDL, and whether that is as good as the
// administrators. An owner can always change the rights.
func ownerOf(owner string) (safe bool, who string) {
	switch owner {
	case "BA":
		return true, "the administrators"
	case "SY":
		return true, "the system"
	case "LA":
		return true, "the built-in administrator, who made it. That is harmless: Windows gives all programs of that account an administrator's rights, unless a policy says otherwise"
	}
	return false, owner
}

// documentedRights is what is wrong with a list of rights, "" if it has what
// docRights gives and nothing else: all for the system and the administrators,
// and reading and running for the users.
func documentedRights(list []string) string {
	want := map[string]string{"SY": "FA", "BA": "FA", "BU": "0x1200a9"}
	for _, entry := range list {
		// Kind, inheritance, rights, two for objects, account.
		p := strings.Split(entry, ";")
		if len(p) != 6 || p[0] != "A" || want[p[5]] != p[2] || p[2] == "" {
			return fmt.Sprintf("the right %q does not belong there, of %v", entry, list)
		}
		delete(want, p[5])
	}
	if len(want) != 0 {
		return fmt.Sprintf("rights are missing: %v, of %v", want, list)
	}
	return ""
}

// undo takes everything away again, as the documentation does, and looks
// whether that worked. Each part is tried whatever became of the others.
func (w *whole) undo() {
	t := w.t
	if t.Failed() {
		keepDesktop(t, "whole-failed")
		out, _ := w.powershell(`Get-WinEvent -FilterHashtable @{LogName='Application'; ProviderName='mnetd'} -MaxEvents 30 | Format-Table -AutoSize -Wrap TimeCreated, Message | Out-String -Width 200`)
		t.Logf("the service's own events:\n%s", out)
	}
	if there, err := serviceExists(daemon.WindowsService); err != nil {
		t.Error(err)
	} else if there {
		if out, err := w.powershell(docLeave); err != nil || !strings.HasPrefix(out, "Left home. ") {
			t.Errorf("%s: %v\n%s", docLeave, err, out)
		}
		from := time.Now()
		if out, err := w.powershell(docStop); err != nil {
			t.Logf("%s: %v\n%s", docStop, err, out) // it may not run
		}
		if !w.until(30*time.Second, func() bool { _, err := servicePID(daemon.WindowsService); return err != nil }) {
			t.Error("the service does not stop")
		}
		if out, err := w.powershell(docRemove); err != nil {
			t.Errorf("%s: %v\n%s", docRemove, err, out)
		}
		t.Logf("the service stopped and was removed in %v", time.Since(from).Round(time.Millisecond))
	}
	if out, err := w.powershell(`if (Get-NetFirewallRule -DisplayName "Mnet screen sharing" -ErrorAction SilentlyContinue) { ` + docNoFirewall + ` }`); err != nil {
		t.Errorf("%s: %v\n%s", docNoFirewall, err, out)
	}
	if _, err := os.Lstat(wholeState); err == nil {
		// "If Windows says that a file is in use, wait a moment and run it
		// again", as below.
		out, err := w.powershell(docDelete)
		t.Logf("%s: %v %s", docDelete, err, out)
	}
	var left wholeFound
	var err error
	if !w.until(20*time.Second, func() bool {
		// The mark goes last.
		if os.RemoveAll(wholeState) == nil {
			_ = os.RemoveAll(wholeDir)
		}
		left, err = lookAround()
		return err == nil && left.refusal() == ""
	}) {
		t.Errorf("something is left: %s (%v)", left.refusal(), err)
	}
}

// firewall reports on Windows Firewall, and lets the host through it as the
// documentation does.
func (w *whole) firewall(d *wholeDevice, peer daemon.SessionPeer) {
	t := w.t
	t.Helper()
	state, err := w.powershell(`Get-NetFirewallProfile -PolicyStore ActiveStore | Format-Table -AutoSize Name, Enabled, DefaultInboundAction, NotifyOnListen | Out-String; ` +
		`Get-NetConnectionProfile | Format-Table -AutoSize InterfaceAlias, NetworkCategory | Out-String`)
	t.Logf("Windows Firewall (%v):\n%s", err, state)
	conn, err := d.dial(peer, 5*time.Second)
	if err == nil {
		conn.Close()
		w.note("UNPROVEN: that the firewall rule is needed: the host was reached without it")
	} else {
		w.note("without the firewall rule the host is not reached: %v", err)
	}
	w.step(docFirewall)
	from := time.Now()
	if !w.until(20*time.Second, func() bool {
		conn, err = d.dial(peer, 3*time.Second)
		return err == nil
	}) {
		t.Fatalf("with the documented firewall rule the host is not reached: %v", err)
	}
	conn.Close()
	w.note("with the documented rule it is, %v later", time.Since(from).Round(time.Millisecond))
}

// path waits until the service has a direct path to the second device, for
// the relay's allowance would hold the video down, and looks up its name.
func (w *whole) path() {
	t := w.t
	t.Helper()
	var st daemon.Status
	var err error
	from := time.Now()
	if !w.until(45*time.Second, func() bool {
		st, err = w.status()
		return err == nil && len(st.Peers) == 1 && st.Peers[0].Endpoint != "" && !st.Peers[0].Relay
	}) {
		t.Errorf("no direct path between the two: %v, peers %+v", err, st.Peers)
		return
	}
	t.Logf("a direct path after %v", time.Since(from).Round(time.Millisecond))

	// What the size is for: Windows itself refuses a packet that is too big.
	// 28 bytes are the headers. Whether the other device answers is no matter.
	for _, size := range []int{daemon.MTU, daemon.MTU + 1} {
		out, _ := w.run(w.token, nil, "ping.exe", "-4", "-f", "-n", "1", "-w", "1000", "-l", strconv.Itoa(size-28), st.Peers[0].IPv4)
		t.Logf("a packet of %d bytes that may not be split:\n%s", size, out)
		if refused := strings.Contains(out, "needs to be fragmented"); refused != (size > daemon.MTU) || !strings.Contains(out, "Ping statistics") {
			t.Errorf("Windows refuses a packet of %d bytes for the adapter: %v", size, refused)
		}
	}

	// Mnet does not set up Windows' own name lookup, so this asks its resolver
	// by address.
	peer := st.Peers[0]
	var said string
	if !w.until(15*time.Second, func() bool {
		said, err = w.powershell(askName(peer.FQDN, st.IPv4))
		return err == nil && said == peer.IPv4
	}) {
		t.Errorf("private DNS says of %s: %q (%v), want %s", peer.FQDN, said, err, peer.IPv4)
		return
	}
	w.note("Windows finds %s at %s through private DNS", peer.FQDN, said)
}

// status asks the service, as from an ordinary window.
func (w *whole) status() (st daemon.Status, err error) {
	out, err := w.run(w.token, nil, append(strings.Fields(docStatus), "--json")...)
	if err == nil {
		err = json.Unmarshal([]byte(out), &st)
	}
	return st, err
}

// askName has Windows ask one DNS server for a name's address.
func askName(name, server string) string {
	return fmt.Sprintf("(Resolve-DnsName -Name %s -Type A -Server %s -DnsOnly -NoHostsFile).IPAddress", name, server)
}

func TestWholeHost(t *testing.T) {
	needRealDesktop(t)
	files := os.Getenv(wholeFilesEnv)
	if files == "" {
		t.Fatalf("%s does not say where the programs are", wholeFilesEnv)
	}
	t.Setenv("PATH", realPath)
	began := time.Now()
	w := &whole{t: t}
	defer func() { t.Logf("In short:\n  %s", strings.Join(w.took, "\n  ")) }()
	for _, e := range os.Environ() {
		// What pwsh sets there keeps Windows' own PowerShell from its modules.
		if name, _, _ := strings.Cut(e, "="); !strings.EqualFold(name, "PSModulePath") {
			w.env = append(w.env, e)
		}
	}
	// The workflow's shell may have started this one deaf to Ctrl+C, which
	// the programs it starts would inherit.
	procSetConsoleCtrlHandler.Call(0, 0)
	w.person = atTheDesk(t)
	if held := keysHeld(); len(held) != 0 {
		t.Fatalf("the virtual keys %#x are down before the test", held)
	}

	c := w.controlServer(files)
	w.setUp(files, c)
	second := secondDevice(t, c.invite(t))

	// The host, in a window of its own as the person has it.
	from := time.Now()
	host := w.start("session host", windows.CREATE_NEW_CONSOLE, w.token, nil, nil, strings.Fields(docHost)...)
	if !w.until(60*time.Second, func() bool {
		ready, _ := host.said("Ready: devices on your network can ask", 0)
		return ready || !host.running()
	}) || !host.running() {
		t.Fatal("the host does not get ready")
	}
	w.note("the host was ready %v after it was started", time.Since(from).Round(time.Millisecond))
	if stopped, _ := host.said("Sharing stopped", 0); stopped {
		t.Error("the host calls it an error that it was not ready at once")
	}
	if warned, _ := host.said("runs as Administrator", 0); warned != w.is.Elevated {
		t.Errorf("the host warns of an Administrator window: %v, and Windows says elevated: %v", warned, w.is.Elevated)
	} else if warned && w.token != 0 {
		w.note("UNPROVEN: that the host does not warn in an ordinary window: Windows calls a program without the rights elevated here")
	}
	if pictures, _ := host.said("The screen goes as pictures", 0); pictures {
		t.Error("the host has no video")
	}
	var peer daemon.SessionPeer
	if !w.until(30*time.Second, func() bool {
		peers := second.d.SessionPeers()
		if len(peers) == 1 {
			peer = peers[0]
		}
		return len(peers) == 1
	}) {
		t.Fatal("the second device does not see the host")
	}
	w.path()
	w.firewall(second, peer)

	// What the viewer sees.
	w.refusedInput()
	t.Logf("before the test's window shows, in front is %s", describeFront())
	tw := w.showWindow(w.token)
	t.Logf("once it shows, in front is %s", describeFront())
	heard, at := tw.ear, tw.at
	screenW, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	screenH, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	t.Logf("a screen of %dx%d, with the test's window at (%d,%d), %dx%d", screenW, screenH, at.X, at.Y, at.N, at.M)

	w.workIn(tw)
	v := w.view(second, peer, host, 0)
	w.takeControl(v, host, 0)
	w.picture(v, at, int(screenW), int(screenH))
	w.workIn(tw)
	w.input(v, heard, at, int(screenW), int(screenH))

	// The viewer leaves with a key down.
	if err := v.send(webInput{Kind: "key", Action: "down", Key: "left"}); err != nil {
		t.Error(err)
	}
	if !w.until(3*time.Second, func() bool { return slices.Contains(keysHeld(), vkLeft) }) {
		t.Errorf("the left arrow does not go down: %#x", keysHeld())
	}
	_, lines := host.said("", 0)
	v.mux.Close()
	if !w.until(10*time.Second, func() bool { over, _ := host.said("Nobody sees this screen now.", lines); return over }) {
		t.Error("the host does not notice that the viewer left")
	}
	w.nothingHeld("after the viewer left")

	// Another session, this time answered with the keyboard, and Ctrl+C in the
	// middle of a drag.
	w.workIn(tw)
	v = w.view(second, peer, host, 1)
	w.takeControl(v, host, 1)
	w.workIn(tw)
	_, mark := heard.since(0)
	x, y := pictureAt(v, at, int(screenW), int(screenH), 100, 60)
	// The mouse has to move first in each session, or it is a finger.
	for _, in := range []webInput{{Kind: "pointer", Action: "move", X: x, Y: y}, {Kind: "pointer", Action: "down", Button: "left", X: x, Y: y}, {Kind: "key", Action: "down", Key: "right"}} {
		if err := v.send(in); err != nil {
			t.Error(err)
		}
	}
	const vkLButton, vkRButton, vkRight = 1, 2, 0x27
	if !w.until(3*time.Second, func() bool {
		held := keysHeld()
		return slices.Contains(held, vkRight) && (slices.Contains(held, vkLButton) || slices.Contains(held, vkRButton))
	}) {
		t.Errorf("the button and the right arrow are not both down: %#x", keysHeld())
	}
	w.ctrlC(host, hostStopWait+5*time.Second)
	if stopping, _ := host.said("Stopping.", 0); !stopping {
		t.Error("the host did not say that it stops")
	}
	w.nothingHeld("after Ctrl+C")
	w.expect(heard, mark, "what was held at Ctrl+C is let go", []string{"left", "key"}, func(h []windowSaid) bool {
		return slices.ContainsFunc(h, func(s windowSaid) bool { return s.What == "left up" }) &&
			slices.ContainsFunc(h, func(s windowSaid) bool { return s.What == "key up" && s.N == vkRight })
	})
	select {
	case <-v.mux.Closed():
	case <-time.After(5 * time.Second):
		t.Error("the viewer's session goes on without the host")
	}
	if out, err := w.powershell(`@(Get-Process ffmpeg -ErrorAction SilentlyContinue).Count`); err != nil || out != "0" {
		t.Errorf("ffmpeg processes left by the host: %q (%v)", out, err)
	}
	w.note("the whole took %v", time.Since(began).Round(time.Second))
}

// pictureAt is the picture's pixel for one of the window.
func pictureAt(v *watching, at windowSaid, screenW, screenH, x, y int) (int, int) {
	g := v.viewer.Geometry()
	if g == nil {
		return 0, 0
	}
	return (at.X + x) * g.Width / screenW, (at.Y + y) * g.Height / screenH
}

// picture checks what arrives of the screen.
func (w *whole) picture(v *watching, at windowSaid, screenW, screenH int) {
	t := w.t
	t.Helper()
	g := v.viewer.Geometry()
	if g == nil {
		t.Fatal("the host does not say what it sends")
	}
	if g.Codec != "h264" {
		t.Errorf("the screen comes as %s and not as H.264", g.Codec)
		return
	}
	const watched = 5 * time.Second
	before := len(v.units())
	time.Sleep(watched)
	units := v.units()
	size := 0
	for _, u := range units[before:] {
		size += len(u.data)
	}
	w.note("%.1f pictures a second over %v, %d kbit/s, %dx%d", float64(len(units)-before)/watched.Seconds(), watched, size*8/int(watched.Milliseconds()), g.Width, g.Height)
	if len(units)-before < 10 {
		t.Errorf("only %d pictures in %v while the screen changes", len(units)-before, watched)
	}
	if len(units) == 0 {
		return
	}
	if !units[0].key {
		t.Error("the video does not begin with a key")
	}
	img, _, err := decodeAll(units[:1])
	if err != nil {
		t.Errorf("the first picture alone does not decode: %v", err)
	} else if b := img.Bounds(); b.Dx() != g.Width || b.Dy() != g.Height {
		t.Errorf("the first picture is %dx%d, and the host said %dx%d", b.Dx(), b.Dy(), g.Width, g.Height)
	}
	if g.Width != screenW || g.Height != screenH {
		t.Errorf("the video is %dx%d of a screen of %dx%d", g.Width, g.Height, screenW, screenH)
	}
	// From the last key on, for the picture of now.
	key := len(units) - 1
	for key > 0 && !units[key].key {
		key--
	}
	img, n, err := decodeAll(units[key:])
	if err != nil {
		t.Errorf("the last %d units do not decode: %v", len(units)-key, err)
		return
	}
	t.Logf("%d pictures from the last %d units", n, len(units)-key)
	if n != len(units)-key {
		t.Errorf("%d units gave %d pictures", len(units)-key, n)
	}
	if why := wholeWindowIn(img, at, screenW, screenH); why != "" {
		t.Errorf("the video does not show the test's window: %s", why)
	}
}

// input checks that a click, a drag, a text and a shortcut arrive in the
// window, and how long a press takes.
func (w *whole) input(v *watching, heard *ear, at windowSaid, screenW, screenH int) {
	t := w.t
	t.Helper()
	send := func(ins ...webInput) {
		t.Helper()
		for _, in := range ins {
			if in.Kind == "pointer" {
				in.X, in.Y = pictureAt(v, at, screenW, screenH, in.X, in.Y)
			}
			if err := v.send(in); err != nil {
				t.Errorf("%+v: %v", in, err)
			}
		}
	}
	near := func(s windowSaid, what string, x, y int) bool {
		return s.What == what && max(s.X-x, x-s.X, s.Y-y, y-s.Y) <= 2
	}
	left := []string{"left"}

	// The first thing of a session is a tap of a finger, which has not moved
	// before. The host clicks when it lifts.
	_, mark := heard.since(0)
	send(webInput{Kind: "pointer", Action: "down", Button: "left", X: 40, Y: 200}, webInput{Kind: "pointer", Action: "up", Button: "left", X: 40, Y: 200})
	w.expect(heard, mark, "tap", left, func(h []windowSaid) bool {
		return len(h) == 2 && near(h[0], "left down", 40, 200) && near(h[1], "left up", 40, 200)
	})

	// A mouse moves over the picture first, and from then on is pressed at once.
	_, mark = heard.since(0)
	send(webInput{Kind: "pointer", Action: "move", X: 50, Y: 40})
	w.expect(heard, mark, "mouse", []string{"move"}, func(h []windowSaid) bool {
		return slices.ContainsFunc(h, func(s windowSaid) bool { return near(s, "move", 50, 40) })
	})

	var took []time.Duration
	for i := range 11 {
		x, y := 60+20*i, 50+10*i
		_, mark := heard.since(0)
		from := ticks()
		send(webInput{Kind: "pointer", Action: "down", Button: "left", X: x, Y: y})
		said := w.expect(heard, mark, "press", left, func(h []windowSaid) bool { return len(h) == 1 && near(h[0], "left down", x, y) })
		send(webInput{Kind: "pointer", Action: "up", Button: "left", X: x, Y: y})
		if said == nil {
			break
		}
		took = append(took, said[0].At-from)
		w.expect(heard, mark, "click", left, func(h []windowSaid) bool { return len(h) == 2 && near(h[1], "left up", x, y) })
	}
	if len(took) > 0 {
		slices.Sort(took)
		w.note("a press arrives in the window after %v (the middle of %d, from %v to %v)", took[len(took)/2].Round(10*time.Microsecond), len(took),
			took[0].Round(10*time.Microsecond), took[len(took)-1].Round(10*time.Microsecond))
	}

	_, mark = heard.since(0)
	send(webInput{Kind: "pointer", Action: "down", Button: "left", X: 60, Y: 60},
		webInput{Kind: "pointer", Action: "move", Button: "left", X: 150, Y: 90},
		webInput{Kind: "pointer", Action: "move", Button: "left", X: 300, Y: 180},
		webInput{Kind: "pointer", Action: "up", Button: "left", X: 300, Y: 180})
	w.expect(heard, mark, "drag", []string{"left", "move"}, func(h []windowSaid) bool {
		down := slices.IndexFunc(h, func(s windowSaid) bool { return near(s, "left down", 60, 60) })
		up := slices.IndexFunc(h, func(s windowSaid) bool { return near(s, "left up", 300, 180) })
		return down >= 0 && up > down && slices.ContainsFunc(h[down:up], func(s windowSaid) bool { return s.N == 1 && near(s, "move", 300, 180) })
	})

	const text = "Mnet \u00e9\u6f22"
	_, mark = heard.since(0)
	send(webInput{Kind: "key", Text: text})
	w.expect(heard, mark, "text", []string{"char"}, func(h []windowSaid) bool {
		var units []uint16
		for _, s := range h {
			units = append(units, uint16(s.N))
		}
		return string(utf16.Decode(units)) == text
	})

	_, mark = heard.since(0)
	send(webInput{Kind: "key", Key: "s", Mods: session.ModCtrl})
	w.expect(heard, mark, "Ctrl+S", []string{"key"}, func(h []windowSaid) bool {
		const vkControl, vkS = 0x11, 0x53
		var got []string
		for _, s := range h {
			got = append(got, fmt.Sprint(s.What, " ", s.N))
		}
		return slices.Equal(got, []string{fmt.Sprint("key down ", vkControl), fmt.Sprint("key down ", vkS), fmt.Sprint("key up ", vkS), fmt.Sprint("key up ", vkControl)})
	})
	w.nothingHeld("after the input")
}
