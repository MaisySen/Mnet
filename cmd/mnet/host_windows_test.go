package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"fintex.au/mnet/internal/daemon"
	"golang.org/x/sys/windows"
)

// These use the real tables, service manager and a window that is never
// shown. The dialog, the capturer and the injector are never touched.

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

func TestAddressInUseIsRecognised(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, err = net.Listen("tcp4", ln.Addr().String())
	if err == nil || !addressInUse(fmt.Errorf("deskhost: listen: %w", err)) {
		t.Fatalf("a second listener gives %v", err)
	}
	if addressInUse(errors.New("another failure")) {
		t.Fatal("another failure counts as an address in use")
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
// closing a question that is over has to reach it with a No.
func TestMootDialogIsAnsweredNo(t *testing.T) {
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
	answerNo(windows.GetCurrentThreadId())
	peek := hostUser32.NewProc("PeekMessageW")
	const remove = 1
	answers := 0
	for {
		var m windowMessage
		if r, _, _ := peek.Call(uintptr(unsafe.Pointer(&m)), 0, wmCommand, wmCommand, remove); r == 0 {
			break
		}
		if m.window != dialog || m.wParam != idNo {
			t.Fatalf("sent %+v", m)
		}
		answers++
	}
	if answers != 1 {
		t.Fatalf("the dialog was answered %d times", answers)
	}
}

// Only that it is there: it is never called by a test.
func TestTimedMessageBoxExists(t *testing.T) {
	if err := procMessageBoxTimeoutW.Find(); err != nil {
		t.Fatal(err)
	}
}
