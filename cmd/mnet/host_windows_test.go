package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"fintex.au/mnet/internal/daemon"
	"golang.org/x/sys/windows"
)

// These use the real tables, service manager and a window that is never
// shown. The dialog, the capturer and the injector are never touched:
// host_real_windows_test.go does that, on GitHub's runner alone.

func TestTCPTableNamesTheProcessAtTheOtherEnd(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp4", ln.Addr().String()) // not accepted yet
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rows, err := tcpTable()
	if err != nil {
		t.Fatal(err)
	}
	client, server := connEnds(c)
	me := uint32(os.Getpid())
	if err := checkDaemonConn(client, server, rows, me); err != nil {
		t.Fatalf("this program's own listener: %v", err)
	}
	if err := checkDaemonConn(client, server, rows, me+1); !errors.Is(err, errOtherDaemon) {
		t.Fatalf("as another process: %v", err)
	}
}

func TestServicePID(t *testing.T) {
	pid, err := servicePID("EventLog")
	if err != nil || pid == 0 {
		t.Fatalf("a service that always runs: %d, %v", pid, err)
	}
	if pid, err := servicePID("mnet-no-such-service"); err == nil || pid != 0 {
		t.Fatalf("a service that does not exist: %d, %v", pid, err)
	}
	// This program listens, and is not the service, whether or not the
	// computer has it.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := verifyDaemon(c); !errors.Is(err, errOtherDaemon) && !errors.Is(err, errNoDaemonService) {
		t.Fatalf("the check of %s let another program pass: %v", daemon.WindowsService, err)
	}
}

func TestListenTroubleIsExplained(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, err = net.Listen("tcp4", ln.Addr().String())
	if why := listenTrouble(fmt.Errorf("deskhost: listen: %w", err)); err == nil || !strings.Contains(why, "already hosts sessions") {
		t.Fatalf("a second listener gives %v: %q", err, why)
	}
	// Windows also refuses ports it has reserved, as Hyper-V makes it do.
	denied := &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", windows.WSAEACCES)}
	if why := listenTrouble(denied); !strings.Contains(why, "reserved") || !strings.Contains(why, "excludedportrange") || !strings.Contains(why, "another program") {
		t.Fatalf("a reserved port gives %q", why)
	}
	if why := listenTrouble(errors.New("another failure")); why != "" {
		t.Fatalf("another failure gives %q", why)
	}
}

func TestAnAddressThatIsNotReadyIsRecognised(t *testing.T) {
	// 192.0.2.0/24 is for documentation: no computer has it.
	_, err := net.Listen("tcp4", "192.0.2.1:0")
	if err == nil || !addressNotReady(fmt.Errorf("deskhost: listen: %w", err)) {
		t.Errorf("an address that is not here gives %v", err)
	}
	if addressNotReady(windows.WSAEADDRINUSE) || addressNotReady(nil) {
		t.Error("something else counts as an address that is not ready")
	}
}

func TestSigningOutStopsTheHostAndWaitsForIt(t *testing.T) {
	stopped, ended := make(chan struct{}), make(chan struct{})
	window, err := newSessionEndWindow(func() { close(stopped); <-ended })
	if err != nil {
		t.Fatal(err)
	}
	defer procPostMessageW.Call(window, wmClose, 0, 0)
	if windows.IsWindowVisible(windows.HWND(window)) {
		t.Fatal("the window shows")
	}
	send := hostUser32.NewProc("SendMessageW")
	if r, _, _ := send.Call(window, wmQueryEndSession, 0, 0); r != 1 {
		t.Fatal("signing out was refused")
	}
	send.Call(window, wmEndSession, 0, 0) // called off
	select {
	case <-stopped:
		t.Fatal("stopped though nobody signed out")
	default:
	}
	answered := make(chan struct{})
	go func() { send.Call(window, wmEndSession, 1, 0); close(answered) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("signing out did not stop the host")
	}
	select {
	case <-answered:
		t.Fatal("signing out did not wait for the host")
	case <-time.After(100 * time.Millisecond):
	}
	close(ended)
	select {
	case <-answered:
	case <-time.After(5 * time.Second):
		t.Fatal("signing out hangs")
	}
}

// A window of the message box's class, never shown, stands in for the dialog:
// closing a question that is over has to reach it with a Cancel.
func TestMootDialogIsCancelled(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	window := func(class string) uintptr {
		w, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(class))), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
		if w == 0 {
			t.Fatal(err)
		}
		return w
	}
	dialog, other := window(dialogClass), window("STATIC")
	defer procDestroyWindow.Call(dialog)
	defer procDestroyWindow.Call(other)
	if windows.IsWindowVisible(windows.HWND(dialog)) || windows.IsWindowVisible(windows.HWND(other)) {
		t.Fatal("a window shows")
	}
	if shows, covered := keepOnTop(windows.GetCurrentThreadId()); shows || covered {
		t.Fatal("a dialog that does not show counts as shown")
	}
	cancelDialog(windows.GetCurrentThreadId())
	peek := hostUser32.NewProc("PeekMessageW")
	const remove = 1
	answers := 0
	for {
		var m windowMessage
		if r, _, _ := peek.Call(uintptr(unsafe.Pointer(&m)), 0, wmCommand, wmCommand, remove); r == 0 {
			break
		}
		if m.window != dialog || m.wParam != 2 /* IDCANCEL */ {
			t.Fatalf("sent %+v", m)
		}
		answers++
	}
	if answers != 1 {
		t.Fatalf("the dialog was answered %d times", answers)
	}
}

// A good OK closes the box while it is looked at. What was behind it did not
// cover it, and the OK counts.
func TestABoxThatClosesWhileLookedAtWasNotCovered(t *testing.T) {
	covered := func() (bool, bool) { return true, true }
	for name, c := range map[string]struct {
		visible []bool
		shows   bool
	}{"closed before": {[]bool{false}, false}, "closed meanwhile": {[]bool{true, false}, false}, "open": {[]bool{true, true}, true}} {
		asked := 0
		shows, over, ordinary := lookAtBox(func() bool { asked++; return c.visible[asked-1] }, covered)
		if shows != c.shows || over != c.shows || ordinary != c.shows {
			t.Errorf("%s: shows %v, covered %v, by an ordinary window %v", name, shows, over, ordinary)
		}
	}
}

// Again windows that never show. The box has to stay on top without asking for
// it: whether raise is allowed depends on who is in front, and on GitHub's runner
// it is not.
func TestAQuestionStaysOnTopFromTheStart(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	owner, err := newBoxOwner(windows.StringToUTF16Ptr("Mnet"))
	if err != nil {
		t.Fatal("no window to own the dialog:", err)
	}
	defer procDestroyWindow.Call(owner)
	window := func(owner uintptr) windows.HWND {
		w, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(dialogClass))), 0, 0x80000000 /* WS_POPUP */, 0, 0, 0, 0, owner, 0, 0, 0)
		if w == 0 {
			t.Fatal(err)
		}
		t.Cleanup(func() { procDestroyWindow.Call(w) })
		return windows.HWND(w)
	}
	dialog, alone := window(owner), window(0)
	if !staysOnTop(windows.HWND(owner)) || !staysOnTop(dialog) {
		t.Errorf("stays on top: the owner %v, the dialog %v", staysOnTop(windows.HWND(owner)), staysOnTop(dialog))
	}
	if staysOnTop(alone) {
		t.Error("an ordinary window counts as one that stays on top")
	}
	keepOnTop(windows.GetCurrentThreadId())
	if staysOnTop(alone) {
		t.Error("a dialog that does not show was touched")
	}
	err = raise(alone)
	var front uint32
	_, _ = windows.GetWindowThreadProcessId(windows.GetForegroundWindow(), &front)
	t.Logf("raise gives %v, and the window stays on top: %v; in front is process %d, this is %d", err, staysOnTop(alone), front, os.Getpid())
	for _, w := range []windows.HWND{windows.HWND(owner), dialog, alone} {
		if windows.IsWindowVisible(w) || windows.GetForegroundWindow() == w {
			t.Error("a window shows or has the keyboard")
		}
	}
}

// After a question the person types where they typed before, unless they have
// gone elsewhere meanwhile.
func TestTheKeyboardGoesBackAfterAQuestion(t *testing.T) {
	const none, box, owner, editor, browser, taskbar, gone = 0, 1, 2, 3, 4, 5, 6
	among := func(all ...windows.HWND) func(windows.HWND) bool {
		return func(w windows.HWND) bool { return slices.Contains(all, w) }
	}
	ours, usable, onTop := among(box, owner), among(box, owner, editor, browser, taskbar), among(box, owner, taskbar)
	for name, c := range map[string]struct {
		inFront     []windows.HWND // before the question, then at each look
		after, want windows.HWND
	}{
		"as before":                        {[]windows.HWND{editor, box, box}, owner, editor},
		"the box itself has it still":      {[]windows.HWND{editor, box}, box, editor},
		"over before the first look":       {[]windows.HWND{editor}, owner, editor},
		"the box never had it":             {[]windows.HWND{editor, editor}, editor, none},
		"went elsewhere at the end":        {[]windows.HWND{editor, box}, browser, none},
		"went elsewhere, then answered":    {[]windows.HWND{editor, box, browser, box}, owner, browser},
		"came by the taskbar":              {[]windows.HWND{editor, editor, taskbar, none, box}, owner, editor},
		"one that stays on top, as before": {[]windows.HWND{taskbar, box}, owner, taskbar},
		"closed meanwhile":                 {[]windows.HWND{gone, box}, owner, none},
		"nothing before":                   {[]windows.HWND{none, box}, owner, none},
		"nothing after":                    {[]windows.HWND{editor, box}, none, none},
		"the last question's":              {[]windows.HWND{owner, box}, owner, none},
	} {
		worked := c.inFront[0]
		for _, front := range c.inFront[1:] {
			worked = workedIn(worked, front, ours, onTop)
		}
		if got := goesBackTo(c.after, worked, ours, usable); got != c.want {
			t.Errorf("%s: the keyboard goes to %d, want %d", name, got, c.want)
		}
	}
}

// Only that it is there: no test calls it outside GitHub's runner.
func TestTimedMessageBoxExists(t *testing.T) {
	if err := realMessageBox.Find(); err != nil {
		t.Fatal(err)
	}
}

// The tick count starts again after 49 days, and an input's time can be a
// little ahead of it.
func TestSinceInput(t *testing.T) {
	for _, c := range []struct {
		tick, last uint32
		want       time.Duration
	}{
		{5000, 5000, 0},
		{6500, 5000, 1500 * time.Millisecond},
		{5000, 5016, 0},
		{400, ^uint32(0) - 599, time.Second},
	} {
		if got := sinceTick(c.tick, c.last); got != c.want {
			t.Errorf("tick %d, input at %d: %v, want %v", c.tick, c.last, got, c.want)
		}
	}
	for _, p := range []*windows.LazyProc{procGetLastInputInfo, procGetTickCount} {
		if err := p.Find(); err != nil {
			t.Error(err)
		}
	}
	if size := unsafe.Sizeof(lastInputInfo{}); size != 8 {
		t.Errorf("LASTINPUTINFO is %d bytes", size)
	}
}
