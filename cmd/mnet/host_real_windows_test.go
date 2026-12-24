package main

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"fintex.au/mnet/internal/deskhost"
	"fintex.au/mnet/internal/session"
	"fintex.au/mnet/internal/winscreen"
	"golang.org/x/sys/windows"
)

// The TestRealDesktop tests show the consent box and press its buttons with
// the real mouse and keyboard of the computer they run on: they are for
// GitHub's disposable Windows runner. Each begins with needRealDesktop.

// realMessageBox is the dialog, kept from before TestMain takes it away. Only
// needRealDesktop gives it back.
var (
	realMessageBox = procMessageBoxTimeoutW
	realPath       = os.Getenv("PATH") // for the programs that TestWholeHost starts
	noMessageBox   = hostUser32.NewProc("MessageBoxTimeoutW, which a test reached without needRealDesktop,")
)

// These tests run on a computer someone may be using. No test may show it a
// dialog: the real one is swapped out for the whole test binary, and for the
// commands that tests run as processes of it, before any test runs. What
// reaches it panics, and session host refuses to start. The PATH is emptied,
// so that no ffmpeg is found; only TestWholeHost gives it back.
//
// TestWholeHost also runs this binary as a part of itself (wholePart).
func TestMain(m *testing.M) {
	if part := os.Getenv(wholePartEnv); part != "" {
		os.Exit(wholePart(part))
	}
	procMessageBoxTimeoutW = noMessageBox
	os.Setenv("PATH", "")
	os.Exit(m.Run())
}

// realDesktopWanted is the rule: all three variables, with exactly these
// values. runner is what tells GitHub's own machines from a self-hosted one,
// which may be somebody's computer.
func realDesktopWanted(asked, onGitHub, runner string) bool {
	return asked == "1" && onGitHub == "true" && runner == "github-hosted"
}

func needRealDesktop(t *testing.T) {
	t.Helper()
	if !realDesktopWanted(os.Getenv("MNET_REAL_DESKTOP"), os.Getenv("GITHUB_ACTIONS"), os.Getenv("RUNNER_ENVIRONMENT")) {
		t.Skip("uses the real screen, mouse and keyboard: runs only on GitHub's own runners (GITHUB_ACTIONS=true, RUNNER_ENVIRONMENT=github-hosted) with MNET_REAL_DESKTOP=1")
	}
	if procMessageBoxTimeoutW == realMessageBox {
		return // given back already, and a dialog may be reading it
	}
	procMessageBoxTimeoutW = realMessageBox
	t.Cleanup(func() { procMessageBoxTimeoutW = noMessageBox })
}

func TestRealDesktopIsOnlyForTheRunner(t *testing.T) {
	for _, c := range []struct {
		asked, onGitHub, runner string
		want                    bool
	}{
		{"1", "true", "github-hosted", true},
		{"", "", "", false}, {"1", "", "", false}, {"", "true", "github-hosted", false}, {"1", "", "github-hosted", false},
		{"0", "true", "github-hosted", false}, {"true", "true", "github-hosted", false}, {" 1", "true", "github-hosted", false},
		{"1", "false", "github-hosted", false}, {"1", "1", "github-hosted", false},
		{"1", "true", "", false}, {"1", "true", "self-hosted", false}, {"1", "true", "true", false}, {"1", "true", "GitHub-hosted", false},
	} {
		if got := realDesktopWanted(c.asked, c.onGitHub, c.runner); got != c.want {
			t.Errorf("MNET_REAL_DESKTOP=%q GITHUB_ACTIONS=%q RUNNER_ENVIRONMENT=%q: %v, want %v", c.asked, c.onGitHub, c.runner, got, c.want)
		}
	}
	// Without it no dialog can show. None is tried.
	if procMessageBoxTimeoutW.Find() == nil {
		t.Error("a test can show a dialog without needRealDesktop")
	}
	if path, err := exec.LookPath("ffmpeg"); err == nil {
		t.Errorf("a test can run %s", path)
	}
	// winscreen's capture and injector cannot be taken away from here, so no
	// other test may name what leads to them, and every test here asks first.
	names, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	guarded := map[string]int{"host_real_windows_test.go": 0, "host_whole_windows_test.go": 0}
	for _, name := range names {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := guarded[name]; ok {
			guarded[name] = checkGuards(t, file)
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && slices.Contains([]string{"winscreen", "windowsDevices", "runSessionHost", "messageBox"}, id.Name) {
				t.Errorf("%s uses %s, which belongs in host_real_windows_test.go or host_whole_windows_test.go", name, id.Name)
			}
			return true
		})
	}
	for name, n := range guarded {
		if n == 0 {
			t.Errorf("no test found to check in %s", name)
		}
	}
}

// checkGuards reports the tests in a file that do not begin with
// needRealDesktop, and counts all of them.
func checkGuards(t *testing.T, file *ast.File) (guarded int) {
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || !strings.HasPrefix(f.Name.Name, "Test") || f.Name.Name == t.Name() || f.Name.Name == "TestMain" {
			continue
		}
		var name string
		if first, ok := f.Body.List[0].(*ast.ExprStmt); ok {
			if call, ok := first.X.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok {
					name = id.Name
				}
			}
		}
		if name != "needRealDesktop" {
			t.Errorf("%s does not begin with needRealDesktop", f.Name.Name)
		}
		guarded++
	}
	return guarded
}

var (
	procFindWindowExW  = hostUser32.NewProc("FindWindowExW")
	procGetWindowTextW = hostUser32.NewProc("GetWindowTextW")
	procKeybdEvent     = hostUser32.NewProc("keybd_event")
)

const (
	vkReturn = 0x0d
	vkLeft   = 0x25
	vkY      = 0x59

	boxTimedOut = 32000 // MB_TIMEDOUT

	// afterReading is long enough for the quiet second, with the 50 ms
	// between two looks and a slow runner.
	afterReading = hostReadTime + 700*time.Millisecond
)

// person is somebody at the runner's own mouse and keyboard.
type person struct {
	mouse *winscreen.Injector // one picture pixel is one of the screen
}

func atTheDesk(t *testing.T) *person {
	t.Helper()
	needRealDesktop(t)
	winscreen.SetDPIAware() // as the command does, before any window
	if !winscreen.OnInputDesktop() {
		t.Fatal("this runner has no usable desktop: the one in front is not this session's")
	}
	c, err := winscreen.NewCapturer()
	if err != nil {
		t.Fatalf("this runner has no usable desktop: %v", err)
	}
	w, h := c.Screen()
	c.Close()
	mouse, err := winscreen.NewInjector(w, h)
	if err != nil {
		t.Fatalf("this runner has no usable mouse: %v", err)
	}
	t.Cleanup(func() {
		if err := mouse.Close(); err != nil {
			t.Errorf("let go of the mouse: %v", err)
		}
	})
	t.Logf("screen %dx%d, last input %v ago", w, h, sinceInput())
	return &person{mouse: mouse}
}

func (p *person) clickOn(t *testing.T, window uintptr) {
	t.Helper()
	r := rectOf(windows.HWND(window))
	ev := session.InputEvent{Kind: "pointer", Action: "click", Button: "left", X: int(r.Left+r.Right) / 2, Y: int(r.Top+r.Bottom) / 2}
	if err := p.mouse.Inject(ev); err != nil {
		t.Fatalf("click at (%d,%d): %v", ev.X, ev.Y, err)
	}
}

// press presses and releases keys as a keyboard does, by virtual key: the
// injector's own typing sends characters instead.
func (p *person) press(t *testing.T, keys ...uintptr) {
	t.Helper()
	needRealDesktop(t)
	const extended, up = 1, 2
	for _, vk := range keys {
		var flags uintptr
		if vk == vkLeft {
			flags = extended // the arrow, not the number pad's 4
		}
		procKeybdEvent.Call(vk, 0, flags, 0)
		procKeybdEvent.Call(vk, 0, flags|up, 0)
	}
}

// toFront makes sure the keyboard goes to the dialog. The dialog asks for
// that itself, which Windows may refuse a program that is not in front.
func (p *person) toFront(t *testing.T, dialog windows.HWND) {
	t.Helper()
	inFront := func(wait time.Duration) bool {
		for deadline := time.Now().Add(wait); ; time.Sleep(5 * time.Millisecond) {
			if windows.GetForegroundWindow() == dialog {
				return true
			}
			if time.Now().After(deadline) {
				return false
			}
		}
	}
	if inFront(150 * time.Millisecond) {
		return
	}
	t.Logf("the dialog did not take the keyboard by itself: in front is %s; clicking its text", describeWindow(windows.GetForegroundWindow()))
	text := childOf(processOf(dialog), uintptr(dialog), "Static", func(s string) bool { return s != "" })
	if text == 0 {
		t.Fatal("the dialog has no text to click on")
	}
	for range 3 { // one can get lost, as in okTooSoon
		p.clickOn(t, text)
		if inFront(300 * time.Millisecond) {
			return
		}
		t.Logf("that click did not bring it to the front: %s is", describeWindow(windows.GetForegroundWindow()))
	}
	t.Fatal("the dialog does not come to the front")
}

func windowText(window uintptr) string {
	var buf [2048]uint16
	n, _, _ := procGetWindowTextW.Call(window, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func describeWindow(window windows.HWND) string {
	if window == 0 {
		return "no window"
	}
	var class [64]uint16
	_, _ = windows.GetClassName(window, &class[0], int32(len(class)))
	return fmt.Sprintf("window %#x of class %q, process %d (this one is %d), at %+v", window, windows.UTF16ToString(class[:]), processOf(window), os.Getpid(), rectOf(window))
}

// describeBoxes says what became of a process's message boxes.
func describeBoxes(process uint32) string {
	class16 := windows.StringToUTF16Ptr(dialogClass)
	var all []string
	for w := uintptr(0); ; {
		if w, _, _ = procFindWindowExW.Call(0, w, uintptr(unsafe.Pointer(class16)), 0); w == 0 {
			break
		}
		if box := windows.HWND(w); processOf(box) == process {
			var words []string
			childOf(process, w, "Static", func(s string) bool { words = append(words, s); return false })
			all = append(all, fmt.Sprintf("%q with %q, visible %v, %s, %s", windowText(w), words, windows.IsWindowVisible(box), describeWindow(box), describeCover(box)))
		}
	}
	if len(all) == 0 {
		return "no box is open"
	}
	return "open: " + strings.Join(all, "; ")
}

// describeCover says whether a box is on top.
func describeCover(box windows.HWND) string {
	ok, _, _ := procGetDlgItem.Call(uintptr(box), boxOK)
	over := "the box itself"
	if w := windowOver(windows.HWND(ok)); w != box {
		over = describeWindow(w)
	}
	return fmt.Sprintf("stays on top: %v, at its OK button: %s", staysOnTop(box), over)
}

func processOf(window windows.HWND) (pid uint32) {
	_, _ = windows.GetWindowThreadProcessId(window, &pid)
	return pid
}

// child is childOf this process.
func child(parent uintptr, class string, right func(text string) bool) uintptr {
	return childOf(uint32(os.Getpid()), parent, class, right)
}

// childOf is the first window of a class in parent (0 for the desktop) that
// belongs to a process and whose text is right, or 0.
func childOf(process uint32, parent uintptr, class string, right func(text string) bool) uintptr {
	class16 := windows.StringToUTF16Ptr(class)
	for w := uintptr(0); ; {
		if w, _, _ = procFindWindowExW.Call(parent, w, uintptr(unsafe.Pointer(class16)), 0); w == 0 {
			return 0
		}
		if processOf(windows.HWND(w)) == process && right(windowText(w)) {
			return w
		}
	}
}

// question is one asked with the command's approver and its real box.
type question struct {
	approver *hostApprover
	title    string
	asked    time.Time
	over     chan struct{} // closed once allowed is there
	allowed  bool
	took     time.Duration

	mu    sync.Mutex
	boxes []boxAnswer
}

type boxAnswer struct {
	code int
	read bool
}

func (q *question) answers() []boxAnswer {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]boxAnswer(nil), q.boxes...)
}

// ask asks as deskhost does, elsewhere. box is messageBox but for one test.
func ask(t *testing.T, box questionBox, control bool, timeout time.Duration) *question {
	t.Helper()
	q := &question{title: "Mnet: see this screen?", over: make(chan struct{})}
	q.approver = &hostApprover{
		show: func(string, string) {},
		box: func(ctx context.Context, title, text string, at *workplace) (int, bool, bool) {
			code, read, covered := box(ctx, title, text, at)
			q.mu.Lock()
			defer q.mu.Unlock()
			q.boxes = append(q.boxes, boxAnswer{code, read})
			return code, read, covered
		},
	}
	state, how := deskhost.StateAskingView, q.approver.AskView
	if control {
		q.title = "Mnet: allow control?"
		state, how = deskhost.StateAskingControl, q.approver.AskControl
	}
	q.approver.Tell(state)
	q.asked = time.Now()
	go func() {
		q.allowed = how("Test phone", timeout)
		q.took = time.Since(q.asked)
		close(q.over)
	}()
	t.Cleanup(func() {
		if t.Failed() {
			keepDesktop(t, strings.NewReplacer("/", "-", " ", "-").Replace(t.Name())+"-failed")
		}
		q.approver.close()
		select {
		case <-q.over:
		case <-time.After(5 * time.Second):
			t.Error("the dialog does not close")
		}
	})
	return q
}

// dialog waits until the question shows with words in its text.
func (q *question) dialog(t *testing.T, words string) windows.HWND {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if w := windows.HWND(child(0, dialogClass, func(s string) bool { return s == q.title })); w != 0 && windows.IsWindowVisible(w) &&
			child(uintptr(w), "Static", func(s string) bool { return strings.Contains(s, words) }) != 0 {
			after, cover, onTop := time.Since(q.asked), describeCover(w), staysOnTop(w)
			t.Logf("the dialog with %q shows after %v: %s, %s", words, after, describeWindow(w), cover)
			if !onTop {
				t.Error("the dialog did not stay on top from the start")
			}
			return w
		}
		select {
		case <-q.over:
			t.Fatalf("answered %v after %v, before a dialog with %q was seen; the boxes gave %+v", q.allowed, q.took, words, q.answers())
		default:
		}
	}
	t.Fatalf("no dialog %q with %q shows; the boxes gave %+v; %s; in front is %s", q.title, words, q.answers(), describeBoxes(uint32(os.Getpid())), describeWindow(windows.GetForegroundWindow()))
	return 0
}

// button is a dialog's OK or Cancel button.
func button(t *testing.T, dialog windows.HWND, id uintptr) uintptr {
	t.Helper()
	b, _, err := procGetDlgItem.Call(uintptr(dialog), id)
	if b == 0 {
		t.Fatalf("the dialog has no button %d: %v", id, err)
	}
	return b
}

// uncovered is button, once a click on it reaches the dialog: a person clicks
// what they see.
func uncovered(t *testing.T, dialog windows.HWND, id uintptr) uintptr {
	t.Helper()
	b := button(t, dialog, id)
	from, first := time.Now(), windowOver(windows.HWND(b))
	for over := first; over != dialog; over = windowOver(windows.HWND(b)) {
		if time.Since(from) > 500*time.Millisecond {
			t.Fatalf("button %d stays covered by %s; %s", id, describeWindow(over), describeBoxes(processOf(dialog)))
		}
		time.Sleep(time.Millisecond)
	}
	if first != dialog {
		t.Logf("button %d was covered for %v, first by %s", id, time.Since(from), describeWindow(first))
	}
	return b
}

// stillOpen fails the test if the question was answered.
func (q *question) stillOpen(t *testing.T, when string) {
	t.Helper()
	select {
	case <-q.over:
		t.Fatalf("%s: answered %v; the boxes gave %+v", when, q.allowed, q.answers())
	default:
	}
}

// want waits for the answer, and compares what each box gave with boxes.
func (q *question) want(t *testing.T, within time.Duration, allowed bool, boxes ...boxAnswer) {
	t.Helper()
	from := time.Now()
	select {
	case <-q.over:
	case <-time.After(within):
		t.Fatalf("no answer within %v; the boxes gave %+v", within, q.answers())
	}
	got := q.answers()
	t.Logf("answered %v, %v after the last step and %v after the question; the boxes gave %+v", q.allowed, time.Since(from), q.took, got)
	if q.allowed != allowed {
		t.Errorf("the answer is %v, want %v", q.allowed, allowed)
	}
	if fmt.Sprint(got) != fmt.Sprint(boxes) {
		t.Errorf("the boxes gave %+v, want %+v", got, boxes)
	}
	if w := child(0, dialogClass, func(s string) bool { return s == q.title }); w != 0 {
		t.Errorf("a dialog is left: %s", describeWindow(windows.HWND(w)))
	}
}

// keepDesktop leaves a picture of the screen for the workflow to upload, when
// it asks.
func keepDesktop(t *testing.T, name string) {
	t.Helper()
	dir := os.Getenv("MNET_REAL_DESKTOP_PICTURES")
	if dir == "" {
		return
	}
	jpg, err := func() ([]byte, error) {
		c, err := winscreen.NewCapturer()
		if err != nil {
			return nil, err
		}
		defer c.Close()
		jpg, _, err := c.Capture()
		return jpg, err
	}()
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, name+".jpg"), jpg, 0o600)
	}
	if err != nil {
		t.Log("picture not kept:", err)
		return
	}
	t.Logf("kept the picture %s.jpg", name)
}

func TestRealDesktopConsentShowsAndClosesWhenItIsOver(t *testing.T) {
	needRealDesktop(t)
	for _, c := range []struct {
		name    string
		control bool
		over    func(*hostApprover)
	}{
		{"the viewer left", false, func(a *hostApprover) { a.Tell(deskhost.StateEnded) }},
		{"the host stops", true, func(a *hostApprover) { a.close() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			atTheDesk(t)
			q := ask(t, messageBox, c.control, 30*time.Second)
			dialog := q.dialog(t, `"Test phone"`)
			thread, err := windows.GetWindowThreadProcessId(dialog, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Nothing covers the buttons.
			for _, id := range []uintptr{boxOK, idCancel} {
				b := uncovered(t, dialog, id)
				t.Logf("button %d %q at %+v", id, windowText(b), rectOf(windows.HWND(b)))
			}
			if shows, covered := keepOnTop(thread); !shows || covered {
				t.Errorf("the command sees its own dialog: %v, covered: %v; %s", shows, covered, describeCover(dialog))
			}
			time.Sleep(300 * time.Millisecond) // for the picture
			keepDesktop(t, "consent-"+strings.ReplaceAll(c.name, " ", "-"))
			q.stillOpen(t, "nobody answered")
			c.over(q.approver)
			// Whether a second had passed by then depends on the runner.
			read := false
			select {
			case <-q.over:
				read = q.answers()[0].read
			case <-time.After(time.Second):
				t.Fatal("the dialog did not close within a second")
			}
			q.want(t, time.Second, false, boxAnswer{idCancel, read})
			if windows.IsWindow(dialog) {
				t.Error("the dialog is still there")
			}
		})
	}
}

func TestRealDesktopConsentCancelRefuses(t *testing.T) {
	needRealDesktop(t)
	p := atTheDesk(t)
	q := ask(t, messageBox, false, 30*time.Second)
	dialog := q.dialog(t, `"Test phone"`)
	time.Sleep(afterReading)
	t.Logf("last input %v ago", sinceInput())
	p.clickOn(t, uncovered(t, dialog, idCancel))
	q.want(t, 3*time.Second, false, boxAnswer{idCancel, true})
}

// neverOver has a deadline that it does not keep.
type neverOver struct {
	context.Context
	at time.Time
}

func (c neverOver) Deadline() (time.Time, bool) { return c.at, true }

func TestRealDesktopConsentTimeoutRefuses(t *testing.T) {
	needRealDesktop(t)
	t.Run("the question's", func(t *testing.T) {
		atTheDesk(t)
		const timeout = 3 * time.Second
		q := ask(t, messageBox, true, timeout)
		q.dialog(t, `"Test phone"`)
		// Nobody touched anything, so it had been read by then.
		q.want(t, timeout+time.Second, false, boxAnswer{idCancel, true})
		if q.took < timeout {
			t.Errorf("over after %v, before its %v", q.took, timeout)
		}
	})
	// Windows' own is for when closing the dialog does not work.
	t.Run("the dialog's own", func(t *testing.T) {
		atTheDesk(t)
		q := ask(t, func(_ context.Context, title, text string, at *workplace) (int, bool, bool) {
			return messageBox(neverOver{context.Background(), time.Now().Add(time.Second)}, title, text, at)
		}, false, 30*time.Second)
		q.dialog(t, `"Test phone"`)
		q.want(t, 5*time.Second, false, boxAnswer{boxTimedOut, true})
	})
}

// howToPressOK are the two ways a person has: the button, or the arrow to it
// and Enter, since Cancel has the focus.
var howToPressOK = []struct {
	name  string
	press func(*testing.T, *person, windows.HWND)
}{
	{"mouse", func(t *testing.T, p *person, dialog windows.HWND) { p.clickOn(t, uncovered(t, dialog, boxOK)) }},
	{"keyboard", func(t *testing.T, p *person, dialog windows.HWND) {
		p.toFront(t, dialog)
		p.press(t, vkLeft, vkReturn)
	}},
}

// pressUntil presses until that has worked, and again after each pause in which
// it has not. lost counts the presses that did nothing. It fails when none has
// worked at limit, or when a press ends after that.
func pressUntil(press func(), worked func() bool, limit time.Time, pause time.Duration) (lost int, ok bool) {
	for {
		press()
		pressed := time.Now()
		if !pressed.Before(limit) {
			return lost, false
		}
		for !worked() {
			if time.Since(pressed) >= pause {
				lost++
				if !time.Now().Before(limit) {
					return lost, false
				}
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if worked() {
			return lost, true
		}
	}
}

// okTooSoon says OK within the quiet second that began at from, and returns the
// box that asks again. A click in a box's first milliseconds may not reach it,
// though it shows and nothing covers it. Such a click answers nothing and
// leaves the question open, so the person clicks again.
func (q *question) okTooSoon(t *testing.T, p *person, how int, dialog windows.HWND, from time.Time) windows.HWND {
	t.Helper()
	pause, presses := 200*time.Millisecond, 0
	if how != 0 {
		pause = hostReadTime // keys are pressed once: the box has the keyboard by then
	}
	lost, ok := pressUntil(func() {
		if presses++; presses > 1 {
			q.stillOpen(t, "after a click that did not reach the box")
			t.Logf("click %d on OK did not reach the box; %s; in front is %s", presses-1, describeCover(dialog), describeWindow(windows.GetForegroundWindow()))
		}
		howToPressOK[how].press(t, p, dialog)
	}, func() bool { return !windows.IsWindow(dialog) }, from.Add(hostReadTime), pause)
	if !ok {
		t.Fatalf("no OK by %s reached the box within its quiet second: %d of %d did nothing, %v have passed; the boxes gave %+v; %s; in front is %s", howToPressOK[how].name,
			lost, presses, time.Since(from), q.answers(), describeBoxes(processOf(dialog)), describeWindow(windows.GetForegroundWindow()))
	}
	t.Logf("lost clicks on OK: %d", lost)
	again := q.dialog(t, "That OK came too soon and did not count.")
	q.stillOpen(t, "after an OK that came too soon")
	t.Logf("the first box gave %+v", q.answers())
	return again
}

func TestRealDesktopConsentOKAfterAQuietSecondAllows(t *testing.T) {
	needRealDesktop(t)
	for i, how := range howToPressOK {
		t.Run(how.name, func(t *testing.T) {
			p := atTheDesk(t)
			q := ask(t, messageBox, i == 1, 30*time.Second)
			dialog := q.dialog(t, `"Test phone"`)
			time.Sleep(afterReading)
			t.Logf("last input %v ago", sinceInput())
			q.stillOpen(t, "before OK")
			how.press(t, p, dialog)
			q.want(t, 3*time.Second, true, boxAnswer{boxOK, true})
		})
	}
}

func TestRealDesktopConsentOKTooSoonAsksAgain(t *testing.T) {
	needRealDesktop(t)
	for i, how := range howToPressOK {
		t.Run(how.name, func(t *testing.T) {
			p := atTheDesk(t)
			q := ask(t, messageBox, i == 1, 30*time.Second)
			dialog := q.dialog(t, `"Test phone"`)
			dialog = q.okTooSoon(t, p, i, dialog, time.Now())
			time.Sleep(afterReading)
			q.stillOpen(t, "while the second dialog is read")
			how.press(t, p, dialog)
			q.want(t, 3*time.Second, true, boxAnswer{boxOK, false}, boxAnswer{boxOK, true})
		})
	}
}

// holdsKeyboard makes sure that a box of this process has the keyboard. It never
// clicks, as toFront does: a click can fall through a box that has just opened,
// and the window behind it is then where the person worked last.
func holdsKeyboard(t *testing.T, dialog windows.HWND) {
	t.Helper()
	from, asked := time.Now(), false
	for windows.GetForegroundWindow() != dialog {
		switch waited := time.Since(from); {
		case waited > 500*time.Millisecond:
			t.Fatalf("the dialog does not get the keyboard: %s has it", describeWindow(windows.GetForegroundWindow()))
		case waited > 150*time.Millisecond && !asked:
			asked = true
			t.Logf("the dialog did not take the keyboard by itself: in front is %s", describeWindow(windows.GetForegroundWindow()))
			procSetForegroundWindow.Call(uintptr(dialog))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// toTheDesktop gives the keyboard to the desktop, and returns that window.
func toTheDesktop(t *testing.T) windows.HWND {
	t.Helper()
	desktop := windows.GetShellWindow()
	procSetForegroundWindow.Call(uintptr(desktop))
	for deadline := time.Now().Add(2 * time.Second); windows.GetForegroundWindow() != desktop; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the desktop does not take the keyboard: %s has it", describeWindow(windows.GetForegroundWindow()))
		}
	}
	return desktop
}

// Whoever typed in a window before the question types there again after it.
// Somebody who has gone to another window stays there.
//
// A click that falls through the box to the window behind it is, for Windows and
// so for the command, a click in that window: the person has gone there. So
// nothing here clicks a box that has just opened. The OK that comes too soon is
// typed, and the keys go to the box, which has the keyboard by then.
// ConsentOKTooSoonAsksAgain clicks it.
func TestRealDesktopConsentGivesTheKeyboardBack(t *testing.T) {
	needRealDesktop(t)
	p := atTheDesk(t)
	w := &whole{t: t, person: p, env: os.Environ()}
	tw := w.showWindow(0)
	left := func(_ *testing.T, q *question, _ windows.HWND) { q.approver.Tell(deskhost.StateEnded) }
	for _, c := range []struct {
		name  string
		moves bool // to the desktop, while the question is open
		end   func(*testing.T, *question, windows.HWND)
		boxes []boxAnswer
	}{
		{"OK by mouse", false, func(t *testing.T, _ *question, d windows.HWND) { howToPressOK[0].press(t, p, d) }, []boxAnswer{{boxOK, true}}},
		{"OK by keyboard", false, func(t *testing.T, _ *question, d windows.HWND) { howToPressOK[1].press(t, p, d) }, []boxAnswer{{boxOK, true}}},
		{"too soon, then OK", false, func(t *testing.T, _ *question, d windows.HWND) { howToPressOK[0].press(t, p, d) }, []boxAnswer{{boxOK, false}, {boxOK, true}}},
		{"Cancel", false, func(t *testing.T, _ *question, d windows.HWND) { p.clickOn(t, uncovered(t, d, idCancel)) }, []boxAnswer{{idCancel, true}}},
		{"the viewer left", false, left, []boxAnswer{{idCancel, true}}},
		{"elsewhere, then OK", true, func(t *testing.T, _ *question, d windows.HWND) { howToPressOK[0].press(t, p, d) }, []boxAnswer{{boxOK, true}}},
		{"elsewhere, and the viewer left", true, left, []boxAnswer{{idCancel, true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			whole := w.t
			w.t = t // whose log and failure it is
			defer func() { w.t = whole }()
			w.workIn(tw)
			want := tw.window
			q := ask(t, messageBox, false, 30*time.Second)
			dialog := q.dialog(t, `"Test phone"`)
			seen := time.Now()
			holdsKeyboard(t, dialog)
			if c.moves {
				want = toTheDesktop(t)
			}
			if !c.boxes[0].read {
				dialog = q.okTooSoon(t, p, 1, dialog, seen)
			}
			time.Sleep(afterReading)
			c.end(t, q, dialog)
			q.want(t, 3*time.Second, c.boxes[0].code == boxOK, c.boxes...)
			w.keyboardIn(want, "after the question")
			if c.moves {
				return
			}
			_, mark := tw.since(0)
			p.press(t, vkLeft)
			w.expect(tw.ear, mark, "a key after the question", []string{"key"}, func(h []windowSaid) bool { return len(h) == 2 && h[0].N == vkLeft })
		})
	}
}

// bury puts a question behind the other windows, and reports whether it comes
// back on top within a second.
func bury(t *testing.T, dialog windows.HWND) bool {
	t.Helper()
	const (
		bottom = 1                        // HWND_BOTTOM, which also ends staying on top
		flags  = 0x0001 | 0x0002 | 0x0010 // SWP_NOSIZE, SWP_NOMOVE and SWP_NOACTIVATE
	)
	if r, _, err := procSetWindowPos.Call(uintptr(dialog), bottom, 0, 0, 0, 0, flags); r == 0 {
		t.Fatal(err)
	}
	t.Logf("right after it was put behind the others: %s", describeCover(dialog))
	from := time.Now()
	for !staysOnTop(dialog) {
		if time.Since(from) > time.Second {
			t.Logf("it does not come back: %s", describeBoxes(processOf(dialog)))
			return false
		}
		time.Sleep(time.Millisecond)
	}
	uncovered(t, dialog, boxOK)
	t.Logf("back on top after %v", time.Since(from))
	return true
}

// A question that ends up behind other windows comes back over them, where
// Windows lets it, and the person goes on typing where they were.
func TestRealDesktopConsentComesBackOnTop(t *testing.T) {
	needRealDesktop(t)
	p := atTheDesk(t)
	q := ask(t, messageBox, false, 30*time.Second)
	dialog := q.dialog(t, `"Test phone"`)
	uncovered(t, dialog, boxOK)

	typing := toTheDesktop(t)
	if !bury(t, dialog) {
		t.Fatal("the question does not come back")
	}
	time.Sleep(afterReading)
	if front := windows.GetForegroundWindow(); front != typing {
		t.Errorf("the keyboard went to %s", describeWindow(front))
	}
	howToPressOK[0].press(t, p, dialog)
	q.want(t, 3*time.Second, true, boxAnswer{boxOK, true})
}

// It was read before, and comes back right under a click meant for the window
// that covered it. That click allows nothing.
func TestRealDesktopConsentIsReadAgainOnceItIsBack(t *testing.T) {
	needRealDesktop(t)
	p := atTheDesk(t)
	q := ask(t, messageBox, true, 30*time.Second)
	dialog := q.dialog(t, `"Test phone"`)
	p.toFront(t, dialog) // so that this program may raise it
	time.Sleep(afterReading)
	if !bury(t, dialog) {
		t.Fatal("the question does not come back")
	}
	dialog = q.okTooSoon(t, p, 0, dialog, time.Now())
	if child(uintptr(dialog), "Static", func(s string) bool { return strings.Contains(s, "If another window lies over") }) == 0 {
		t.Error("the second question does not say that the first was covered")
	}
	time.Sleep(afterReading)
	howToPressOK[0].press(t, p, dialog)
	q.want(t, 3*time.Second, true, boxAnswer{boxOK, false}, boxAnswer{boxOK, true})
}

const askPartTitle = "Mnet: a question from the background"

// askPart is this binary as a program that asks (wholePart). It says what its
// box gave, and first what Windows does when such a program asks for a window to
// stay on top, with one that never shows.
func askPart() {
	winscreen.SetDPIAware()
	func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		w, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Static"))), 0, 0x80000000 /* WS_POPUP */, 0, 0, 0, 0, 0, 0, 0, 0)
		defer procDestroyWindow.Call(w)
		err := raise(windows.HWND(w))
		var guarded uint32
		const lockTimeout = 0x2000 // SPI_GETFOREGROUNDLOCKTIMEOUT, in milliseconds
		hostUser32.NewProc("SystemParametersInfoW").Call(lockTimeout, 0, uintptr(unsafe.Pointer(&guarded)), 0)
		fmt.Printf("raising a window made as an ordinary one gives %v, and it stays on top: %v; the foreground is guarded for %d ms after input\n", err, staysOnTop(windows.HWND(w)), guarded)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	code, read, _ := messageBox(ctx, askPartTitle, "Does this stay on top?", &workplace{})
	fmt.Printf("the box gave %d, read %v\n", code, read)
}

// The person works in another program, and the one that asks was never in front.
// That is how it is with mnet session host.
func TestRealDesktopConsentOfAProgramInTheBackground(t *testing.T) {
	needRealDesktop(t)
	p := atTheDesk(t)
	front := windows.GetForegroundWindow()
	t.Logf("in front is %s", describeWindow(front))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	start := func() (*exec.Cmd, windows.HWND) {
		t.Helper()
		// Input just now, so that Windows guards the foreground.
		if err := p.mouse.Inject(session.InputEvent{Kind: "pointer", Action: "move", X: 100 + out.Len(), Y: 600}); err != nil {
			t.Fatal(err)
		}
		c := exec.Command(self)
		c.Env = append(os.Environ(), wholePartEnv+"=ask")
		c.Stdout, c.Stderr = &out, &out
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
		pid := uint32(c.Process.Pid)
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			w := windows.HWND(childOf(pid, 0, dialogClass, func(s string) bool { return s == askPartTitle }))
			if w != 0 && windows.IsWindowVisible(w) {
				onTop, cover := staysOnTop(w), describeCover(w)
				t.Logf("the dialog shows: %s, %s", describeWindow(w), cover)
				if !onTop {
					t.Error("the dialog did not stay on top from the start")
				}
				return c, w
			}
			if time.Now().After(deadline) {
				t.Fatalf("no dialog shows: %s", describeBoxes(pid))
			}
		}
	}

	c, dialog := start()
	uncovered(t, dialog, boxOK)
	time.Sleep(afterReading)
	if now := windows.GetForegroundWindow(); now == dialog {
		t.Log("UNPROVEN: that a program which may not take the foreground can ask: Windows gave it that")
	} else {
		t.Logf("the dialog did not get the keyboard; in front is %s", describeWindow(now))
	}
	if !staysOnTop(dialog) {
		t.Errorf("the dialog does not stay on top: %s", describeCover(dialog))
	}
	keepDesktop(t, "consent-from-the-background") // with its button in the taskbar
	howToPressOK[0].press(t, p, dialog)
	if err := c.Wait(); err != nil || !strings.Contains(out.String(), "the box gave 1, read true") {
		t.Fatalf("after OK it says %q (%v)", out.String(), err)
	}
	t.Logf("the program said: %s", out.String())

	// Whether Windows lets such a program raise its question again is Windows'
	// choice. This only says what it was.
	_, dialog = start()
	time.Sleep(200 * time.Millisecond)
	if !bury(t, dialog) {
		time.Sleep(time.Second)
		keepDesktop(t, "consent-stays-behind") // with a button that flashed
	}
}

func TestRealDesktopConsentTypedYAllowsNothing(t *testing.T) {
	needRealDesktop(t)
	p := atTheDesk(t)
	q := ask(t, messageBox, true, 30*time.Second)
	dialog := q.dialog(t, `"Test phone"`)
	p.toFront(t, dialog)
	time.Sleep(afterReading)
	// The key, and the character as programs that type send it.
	p.press(t, vkY)
	for _, text := range []string{"y", "Y"} {
		if err := p.mouse.Inject(session.InputEvent{Kind: "key", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(700 * time.Millisecond)
	q.stillOpen(t, "after a typed y")
	if !windows.IsWindowVisible(dialog) || windows.GetForegroundWindow() != dialog {
		t.Fatalf("the dialog lost the keyboard; in front is %s", describeWindow(windows.GetForegroundWindow()))
	}
	// Enter alone refuses. That it arrives shows that the y did too.
	p.press(t, vkReturn)
	q.want(t, 3*time.Second, false, boxAnswer{idCancel, true})
}
