package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/dns"
	"fintex.au/mnet/internal/fingers"
	"fintex.au/mnet/internal/netmap"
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
	for _, command := range []string{docFolder, docReset, docRights, docShow, docNoState, docDaemon, docJoin, docInstall, docStart, docFirewall, docStatus, docHost, docLeave, docStop, docRemove, docNoFirewall, docDelete} {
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
	for _, part := range []string{"window", "ctrl-c", "ask", "push"} {
		if code := wholePart(part); code != 2 {
			t.Errorf("%s gives exit code %d", part, code)
		}
	}
}

func TestALostClickIsRepeatedWithinTheQuietSecond(t *testing.T) {
	const pause = 20 * time.Millisecond
	for name, c := range map[string]struct {
		works int           // the press that closes the box, 0 for none
		takes time.Duration // a press
		limit time.Duration
		lost  int // -1 for at least one
		ok    bool
	}{
		"the first works":   {1, 0, time.Minute, 0, true},
		"the third works":   {3, 0, time.Minute, 2, true},
		"none does":         {0, 0, 25 * pause, -1, false},
		"the runner stalls": {1, 2 * pause, pause, 0, false},
	} {
		presses := 0
		lost, ok := pressUntilGone(func() { presses++; time.Sleep(c.takes) }, func() bool { return c.works > 0 && presses >= c.works }, time.Now().Add(c.limit), pause)
		if ok != c.ok || lost != c.lost && (c.lost >= 0 || lost < 1) {
			t.Errorf("%s: %d lost of %d, reached %v", name, lost, presses, ok)
		}
		if c.ok && presses != c.works {
			t.Errorf("%s: pressed %d times", name, presses)
		}
	}
}

func TestTheRightsOfAProcess(t *testing.T) {
	if got := processRights(uint32(os.Getpid())); !strings.Contains(got, "integrity S-1-16-") {
		t.Error("of this one:", got)
	}
	if got := processRights(0); !strings.HasPrefix(got, "OpenProcess: ") {
		t.Error("of none:", got)
	}
}

// asWho runs the part "who" of this binary with a token.
func asWho(t *testing.T, token windows.Token, dir string) (is who, err error) {
	t.Helper()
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
		return is, fmt.Errorf("%w: %s", err, failed.Stderr)
	}
	if err == nil {
		err = json.Unmarshal(out, &is)
	}
	return is, err
}

// icacls runs a command for a folder of the test's own. command names it as
// wholeDir.
func icacls(t *testing.T, command, dir string) string {
	t.Helper()
	command = strings.Replace(command, wholeDir, `"`+dir+`"`, 1)
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe"))
	// The quotes go on as they are.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, CmdLine: command}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", command, err, out)
	}
	return string(out)
}

// newFolder makes a folder as in a parent that passes no rights on. Windows
// then gives it the creator's own, which are not inherited, so icacls
// /inheritance:r leaves them. The runner's temporary folder is like that, and
// C:\ usually is not.
func newFolder(t *testing.T) string {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "parent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := user.User.Sid.String()
	icacls(t, `icacls `+wholeDir+` /inheritance:r /grant:r "*`+me+`:F"`, parent)
	dir := filepath.Join(parent, "Mnet")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Whatever Windows gave it, this one is there.
	icacls(t, `icacls `+wholeDir+` /grant "*`+me+`:F"`, dir)
	return dir
}

func TestOrdinaryWindowAndTheDocumentedRights(t *testing.T) {
	dir := newFolder(t)
	var self who
	if err := self.describeToken(windows.GetCurrentProcessToken()); err != nil {
		t.Fatal(err)
	}
	token, err := ordinaryToken()
	var is who
	if err == nil {
		defer token.Close()
		is, err = asWho(t, token, dir)
	}
	if err != nil || is.admin() {
		say := fmt.Sprintf("no program without an administrator's rights starts here: %v\nthis one: %+v\nthat one: %+v", err, self, is)
		if self.admin() {
			// So it is where the account is an administrator and Windows gives
			// no other token. TestWholeHost reports that in its result.
			t.Skip("UNPROVEN: " + say)
		}
		t.Fatal(say)
	}
	if !is.CanWrite {
		t.Error("it cannot write into its own temporary folder, so this test says nothing")
	}
	before := icacls(t, docShow, dir)
	icacls(t, docReset, dir)
	icacls(t, docRights, dir)
	shown := icacls(t, docShow, dir)
	owner, list, err := rightsOf(dir)
	if err != nil {
		t.Fatal(err)
	}
	if why := documentedRights(list); why != "" {
		t.Error(why)
	}
	after, err := asWho(t, token, dir)
	if err != nil {
		t.Fatal(err)
	}
	if after.CanWrite {
		t.Error("with the documented rights it can still write into the folder")
	}
	if t.Failed() || self.admin() {
		t.Logf("this one: %+v\nthat one: %+v\nthe folder belonged to %s\nbefore: %s\nafter: %s", self, is, owner, before, shown)
	}
}

// Most computers have no administrator's token for ordinaryToken to restrict,
// so the same is tried with a group that every program has.
func TestTokenWithoutAGroupLosesItsRights(t *testing.T) {
	const authenticated = "S-1-5-11"
	dir := newFolder(t)
	icacls(t, docReset, dir)
	icacls(t, `icacls `+wholeDir+` /inheritance:r /grant:r "*`+authenticated+`:(OI)(CI)F"`, dir)
	for _, c := range []struct {
		without string
		want    bool
	}{{"S-1-5-32-547", true}, {authenticated, false}} {
		token, err := tokenWithout([]string{c.without})
		if err != nil {
			t.Fatal(err)
		}
		is, err := asWho(t, token, dir)
		token.Close()
		if err != nil {
			t.Fatalf("without %s: %v", c.without, err)
		}
		if is.CanWrite != c.want {
			t.Errorf("without %s it can write: %v", c.without, is.CanWrite)
		}
		if denied := strings.Contains(is.Token, authenticated+" deny only"); denied == c.want {
			t.Errorf("without %s the token is: %s", c.without, is.Token)
		}
		if !strings.Contains(is.Token, "integrity S-1-16-8192,") {
			t.Errorf("not of medium integrity: %s", is.Token)
		}
	}
}

func TestDocumentedRightsAreAWholeList(t *testing.T) {
	good := []string{"A;OICI;FA;;;SY", "A;OICI;FA;;;BA", "A;OICI;0x1200a9;;;BU"}
	if why := documentedRights(good); why != "" {
		t.Error(why)
	}
	if why := documentedRights([]string{"A;ID;FA;;;BA", "A;ID;0x1200a9;;;BU", "A;ID;FA;;;SY"}); why != "" {
		t.Error("a file in the folder:", why)
	}
	for _, bad := range [][]string{nil, good[:2], append(good[:3:3], "A;;FA;;;S-1-5-21-1-2-3-1001"), append(good[:3:3], "A;OICIIO;0x1301bf;;;AU"),
		{good[0], good[1], "A;OICI;FA;;;BU"}, append(good[:3:3], good[2]), append(good[:3:3], "odd")} {
		if documentedRights(bad) == "" {
			t.Errorf("%v passes", bad)
		}
	}
}

// The command has to work before the runner uses it: here it asks a resolver
// that only this computer reaches.
func TestWindowsAsksAPrivateNameByAddress(t *testing.T) {
	const at = "127.0.0.53"
	s, err := dns.New(at)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Start(); err != nil {
		t.Skipf("no DNS port here: %v", err)
	}
	m := &netmap.Map{Self: netmap.Node{Name: "desk", IPv4: "100.64.0.1"}, Peers: []netmap.Node{{Name: wholeViewer, IPv4: "100.64.0.2"}}}
	m.Network.Name = "home"
	s.Update(m)
	w := &whole{t: t, env: os.Environ()}
	if out, err := w.powershell(askName(m.Peers[0].FQDN("home"), at)); err != nil || out != "100.64.0.2" {
		t.Errorf("a known name: %q (%v)", out, err)
	}
	if out, err := w.powershell(askName("nobody.home.mnet", at)); err == nil {
		t.Errorf("a name that nobody has: %q", out)
	}
}

func TestWindowsTellsTheSizeOfEachFamily(t *testing.T) {
	adapters, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(adapters, func(a net.Interface) bool { return a.Flags&net.FlagLoopback != 0 })
	if at < 0 {
		t.Skip("no loopback adapter")
	}
	w := &whole{t: t, env: os.Environ()}
	// Loopback has no limit, which Windows writes as the largest number.
	if out, err := w.powershell(askSizes(adapters[at].Index)); err != nil || !slices.Contains(strings.Fields(out), "IPv4=4294967295") {
		t.Errorf("%q (%v)", out, err)
	}
}

func TestOnlyAdministratorsAreGoodOwners(t *testing.T) {
	for owner, want := range map[string]bool{"BA": true, "SY": true, "LA": true, "S-1-5-21-1-2-3-1001": false, "BU": false, "": false} {
		if safe, _ := ownerOf(owner); safe != want {
			t.Errorf("%q is a good owner: %v", owner, safe)
		}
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

// The first hosted runs pressed without having moved, and heard nothing: the
// host took the press for a finger's, which may still become something else.
func TestTheHostTakesAPressAtOnceOnlyFromAMouse(t *testing.T) {
	r := fingers.New(1024, 768, true)
	can := webAbilitiesFor(webAllowed("", "touch", "text", "keys"))
	now := time.Second
	does := func(in webInput) (did []string) {
		t.Helper()
		in.Kind, in.X, in.Y, in.FW, in.FH = "pointer", 50, 60, 1024, 768
		ev, ok := in.event(can)
		if !ok {
			t.Fatalf("the viewer does not send %+v", in)
		}
		now += 10 * time.Millisecond
		out, _ := r.Take(ev, now)
		for _, o := range out {
			did = append(did, o.Action)
		}
		return did
	}
	down, up := webInput{Action: "down", Button: "left"}, webInput{Action: "up", Button: "left"}
	for _, c := range []struct {
		in   webInput
		want string
	}{{down, ""}, {up, "click"}, {webInput{Action: "move"}, "move"}, {down, "down"}, {up, "up"}} {
		if got := strings.Join(does(c.in), " "); got != c.want {
			t.Errorf("%s with %q does %q, want %q", c.in.Action, c.in.Button, got, c.want)
		}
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
