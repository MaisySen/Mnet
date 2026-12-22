package main

import (
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/relay"
	"golang.org/x/sys/windows"
)

// What of TestWholeHost needs neither the runner nor a screen. Nothing here
// installs, opens a port to others, or shows anything.

func TestWholeHostFollowsTheDocs(t *testing.T) {
	b, err := os.ReadFile("../../docs/operations.md")
	if err != nil {
		t.Fatal(err)
	}
	_, guide, ok := strings.Cut(string(b), "\n## Trying the Windows host, step by step")
	if !ok {
		t.Fatal("docs/operations.md has no steps for the Windows host")
	}
	guide, _, _ = strings.Cut(guide, "\n## ")
	// Some commands stand in backticks and some on a line of their own.
	var lines strings.Builder
	for line := range strings.Lines(guide) {
		if text := strings.TrimSpace(line); !strings.Contains(text, "`") {
			line = "`" + text + "`\n"
		}
		lines.WriteString(line)
	}
	guide = lines.String()
	for _, command := range []string{docFolder, docRights, docNoState, docDaemon, docJoin, docInstall, docStart, docFirewall, docStatus, docHost, docLeave, docStop, docRemove, docNoFirewall, docDelete} {
		_, rest, ok := strings.Cut(guide, "`"+command+"`")
		if !ok {
			t.Errorf("the steps do not have this command, or not in this place: %s", command)
			continue
		}
		guide = rest
	}
}

func TestWholeHostRefusesWhatItDidNotMake(t *testing.T) {
	if why := (wholeFound{}).refusal(); why != "" {
		t.Errorf("an empty computer is refused: %s", why)
	}
	for _, f := range []wholeFound{{service: true}, {api: true}, {adapter: true}, {folders: []string{wholeDir}}, {folders: []string{wholeState}}} {
		if f.refusal() == "" {
			t.Errorf("%+v is not refused", f)
		}
	}
	for name, want := range map[string]bool{"EventLog": true, "mnet-no-such-service": false} {
		if got, err := serviceExists(name); err != nil || got != want {
			t.Errorf("service %s: %v (%v)", name, got, err)
		}
	}
}

func TestWholeHostPartsAreOnlyForTheRunner(t *testing.T) {
	for _, name := range []string{"MNET_REAL_DESKTOP", "GITHUB_ACTIONS", "RUNNER_ENVIRONMENT"} {
		t.Setenv(name, "")
	}
	if realDesktopWanted(os.Getenv("MNET_REAL_DESKTOP"), os.Getenv("GITHUB_ACTIONS"), os.Getenv("RUNNER_ENVIRONMENT")) {
		t.Fatal("the guard is open")
	}
	for _, part := range []string{"window", "ctrl-c"} {
		if code := wholePart(part); code != 2 {
			t.Errorf("%s gives exit code %d", part, code)
		}
	}
}

// asOrdinary runs the part "who" of this binary with the token that the test
// gives to the host.
func asOrdinary(t *testing.T, dir string) (is who) {
	t.Helper()
	token, err := ordinaryToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, dir)
	cmd.Env = append(os.Environ(), wholePartEnv+"=who")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, Token: syscall.Token(token)}
	out, err := cmd.Output()
	var failed *exec.ExitError
	if errors.As(err, &failed) {
		t.Fatalf("%v: %s", err, failed.Stderr)
	}
	if err == nil {
		err = json.Unmarshal(out, &is)
	}
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return is
}

func TestOrdinaryWindowAndTheDocumentedRights(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Mnet")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	is := asOrdinary(t, dir)
	t.Logf("before: %+v", is)
	if is.Elevated {
		t.Error("an ordinary window's program has an administrator's rights")
	}
	if !is.CanWrite {
		t.Error("it cannot write into its own temporary folder, so this test says nothing")
	}
	// The guide's command, for this folder. cmd passes the quotes on as they
	// are.
	command := strings.Replace(docRights, wholeDir, `"`+dir+`"`, 1)
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe"))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, CmdLine: command}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", command, err, out)
	}
	if is = asOrdinary(t, dir); is.CanWrite {
		t.Error("with the documented rights it can still write into the folder")
	}
}

func TestWholeHostCleanUpRefusesElsewhere(t *testing.T) {
	const script = "../../scripts/windows-whole-host-cleanup.ps1"
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`),
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", filepath.FromSlash(script))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); !strings.EqualFold(name, "MNET_REAL_DESKTOP") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "only for GitHub") {
		t.Errorf("it does not refuse: %v\n%s", err, out)
	}
	// The refusal has to come before anything else.
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "if ($env:MNET_REAL_DESKTOP -cne '1' -or $env:GITHUB_ACTIONS -cne 'true' -or $env:RUNNER_ENVIRONMENT -cne 'github-hosted') {") {
			t.Errorf("the script begins with %q and not with its refusal", line)
		}
		break
	}
	for _, name := range []string{wholeDir, wholeState, wholeMark, daemon.WindowsService, wholeAdapter, "Mnet screen sharing"} {
		if !strings.Contains(string(b), "'"+name+"'") {
			t.Errorf("the script does not know %s", name)
		}
	}
}

func TestSecondDeviceJoinsWithAnInvite(t *testing.T) {
	store, err := control.Open(filepath.Join(t.TempDir(), "control.json"))
	if err != nil {
		t.Fatal(err)
	}
	// On loopback alone. The server writes its address into the invites.
	listener := httptest.NewUnstartedServer(nil)
	base := "http://" + listener.Listener.Addr().String()
	server, _, err := control.NewServer(store, relay.NewHub(), base, "pw")
	if err != nil {
		t.Fatal(err)
	}
	listener.Config.Handler = server.Handler()
	listener.Start()
	t.Cleanup(listener.Close)
	c := newWholeControl(t, base)
	c.makeNetwork(t, "pw")
	_, addr, _ := joinAsSecond(t, c.invite(t))
	if !addr.Is4() || !addr.IsValid() {
		t.Errorf("the second device got the address %v", addr)
	}
}

func TestWholeWindowIsFoundInAPicture(t *testing.T) {
	const screenW, screenH = 1024, 768
	at := windowSaid{X: wholeWindowX, Y: wholeWindowY, N: wholeWindowW, M: wholeWindowH}
	for _, half := range []int{1, 2} { // the video may be smaller than the screen
		img := image.NewRGBA(image.Rect(0, 0, screenW/half, screenH/half))
		for y := range img.Rect.Dy() {
			for x := range img.Rect.Dx() {
				wx, wy := x*half-at.X, y*half-at.Y
				if wx >= 0 && wy >= 0 && wx < at.N && wy < at.M {
					img.SetRGBA(x, y, wholeColours[wy/(at.M/2)*2+wx/(at.N/2)])
				} else {
					img.SetRGBA(x, y, color.RGBA{A: 255})
				}
			}
		}
		if why := wholeWindowIn(img, at, screenW, screenH); why != "" {
			t.Errorf("1/%d: %s", half, why)
		}
		moved := at
		moved.X += at.N / 2
		if wholeWindowIn(img, moved, screenW, screenH) == "" {
			t.Errorf("1/%d: the window is found where it is not", half)
		}
	}
	if _, _, err := decodeAll([]wholeUnit{{data: []byte("no video")}}); err == nil {
		t.Error("what is no video decodes")
	}
}

func TestProgramAndWindowOutputByLines(t *testing.T) {
	e := &ear{}
	p := &program{hear: e.hear}
	for _, b := range []string{`{"At":5,"What":"left `, "down\",\"X\":7,\"Y\":8}\r\n{\"What\":\"move\"}\nnot json\nhalf a li"} {
		if n, err := p.Write([]byte(b)); n != len(b) || err != nil {
			t.Fatal(n, err)
		}
	}
	if heard, next := e.since(0); next != 3 || heard[0] != (windowSaid{At: 5, What: "left down", X: 7, Y: 8}) || heard[2].What != "? not json" {
		t.Errorf("heard %+v", heard)
	}
	if heard, _ := e.since(1, "left"); len(heard) != 0 {
		t.Errorf("from before the mark: %+v", heard)
	}
	if ok, n := p.said("not", 0); !ok || n != 3 {
		t.Errorf("said: %v, %d lines", ok, n)
	}
	if ok, _ := p.said("not", 3); ok {
		t.Error("an old line counts as new")
	}
}
