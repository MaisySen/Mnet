//go:build multiesrig

// Package multiesrig runs the real Multies server, the real Mnet control
// server and the Mnet app's Go layer (package mobile) together on this
// computer, and checks that they work as one system. It is not part of the
// normal test run: it needs a Multies checkout with its dependencies
// installed, Node.js, and about half an hour.
//
//	MNET_RIG_MULTIES=/path/to/multies go test -tags multiesrig -v -timeout 90m ./scripts/multies-rig
//
// The servers and the recording proxies listen on 127.0.0.1 only. The
// phones' WireGuard sockets are the app's own and listen as on a phone (all
// interfaces, a random port); the rig turns off the public STUN servers the
// app would ask for its address, so nothing leaves this computer. The service
// secret, the state key,
// the admin password and every person's password are made at run time and
// passed to the servers in their environment; none is written to a file.
// Multies gets a new SQLite database in a temporary folder, which is removed
// at the end with everything else the run made.
//
// Three recording taps sit on the links between the parts, so every request
// and reply can be compared with the contract:
//
//	phones   -> tap "app"  -> control   (control's -base-url is this tap)
//	control  -> tap "svc"  -> Multies   (control's -multies-url is this tap)
//	Multies  -> tap "back" -> control   (Multies' MNET_CONTROL_URL is this tap)
//
// A tap whose target is down closes the connection without an answer, the
// way a stopped server looks to its callers. The browser side of Multies
// (sign up, Allow, the Devices page) is driven over HTTP with a cookie jar,
// the way the web pages call it.
//
// Optional settings:
//
//	MNET_RIG_NODE      the node executable (default: node on PATH)
//	MNET_RIG_HOLD=1    also run the 15 minute pause while Multies is down
//	MNET_RIG_EVIDENCE  a file to write the evidence summary to (no secrets)
//	MNET_RIG_KEEP=1    keep the temporary folder (it holds tokens; delete it)
package multiesrig

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"fintex.au/mnet/internal/stun"
)

// stateScope is the name both control instances keep their state under.
const stateScope = "mnet-rig"

// randomText is 32 random bytes as base64url without padding.
func randomText() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// freePort asks the system for a free loopback port.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// proc is one server process the rig started. Its output is kept in memory
// and in a file in the temporary folder.
type proc struct {
	name   string
	cmd    *exec.Cmd
	exited chan struct{}

	mu    sync.Mutex
	lines []line
}

type line struct {
	at   time.Time
	text string
}

func (p *proc) add(text string) {
	p.mu.Lock()
	p.lines = append(p.lines, line{time.Now(), text})
	p.mu.Unlock()
}

// loggedSince reports whether an output line since from contains s.
func (p *proc) loggedSince(from time.Time, s string) bool {
	return len(p.linesSince(from, s)) > 0
}

// linesSince is the output lines since from that contain s.
func (p *proc) linesSince(from time.Time, s string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, l := range p.lines {
		if !l.at.Before(from) && strings.Contains(l.text, s) {
			out = append(out, l.text)
		}
	}
	return out
}

func (p *proc) tail(n int) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	start := max(0, len(p.lines)-n)
	var out []string
	for _, l := range p.lines[start:] {
		out = append(out, l.at.Format("15:04:05.000")+" "+l.text)
	}
	return strings.Join(out, "\n")
}

func (p *proc) alive() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// kill ends the process at once, without a chance to finish anything (on
// Windows there is no signal to send; this is TerminateProcess).
func (p *proc) kill() {
	if p == nil || p.cmd.Process == nil {
		return
	}
	p.cmd.Process.Kill()
	select {
	case <-p.exited:
	case <-time.After(15 * time.Second):
	}
}

func startProc(t *testing.T, name, dir string, env []string, logPath string, bin string, args ...string) *proc {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	p := &proc{name: name, cmd: cmd, exited: make(chan struct{})}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			p.add(line)
			fmt.Fprintln(out, line)
		}
		out.Close()
	}()
	go func() {
		cmd.Wait()
		pw.Close()
		close(p.exited)
	}()
	return p
}

// cleanEnv is this process's environment without any MNET_ setting, so
// nothing from the shell can point a server somewhere else.
func cleanEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(strings.ToUpper(kv), "MNET_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// rig is one run of everything.
type rig struct {
	t          *testing.T
	dir        string
	multiesDir string
	nodeBin    string
	controlBin string

	secret    string // the service secret Multies and control share
	stateKey  string
	adminPW   string
	appSecret string
	opsEmail  string

	multiesPort int
	appURL      string // Multies as the browser sees it

	direct bool // control calls Multies at appURL, not through the svc tap

	app  *tap // phones -> control
	svc  *tap // control -> Multies
	back *tap // Multies -> control

	multies *proc

	mu        sync.Mutex
	controls  []*proc
	ctlPort   map[*proc]int
	evidence  []string
	browser   []browserCall
	multiesUp []time.Time // when each Multies process started answering
	people    int
	startedAt time.Time
}

// note records one line of evidence for the report and the test log.
func (r *rig) note(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	r.mu.Lock()
	r.evidence = append(r.evidence, fmt.Sprintf("[%6.1fs] %s", time.Since(r.startedAt).Seconds(), line))
	r.mu.Unlock()
	r.t.Log(line)
}

// rigOptions are for a rig that real phones use (TestServeForPhones).
type rigOptions struct {
	appPort     int  // the phones' address of control (0: any free port)
	multiesPort int  // Multies' port (0: any free port)
	direct      bool // control calls Multies at its own address, the one browsers open
}

func newRig(t *testing.T) *rig { return newRigWith(t, rigOptions{}) }

func newRigWith(t *testing.T, opts rigOptions) *rig {
	t.Helper()
	multiesDir := os.Getenv("MNET_RIG_MULTIES")
	if multiesDir == "" {
		t.Skip("set MNET_RIG_MULTIES to a Multies checkout with node_modules installed")
	}
	if _, err := os.Stat(filepath.Join(multiesDir, "src", "entry", "node.ts")); err != nil {
		t.Fatalf("MNET_RIG_MULTIES does not look like a Multies checkout: %v", err)
	}
	nodeBin := os.Getenv("MNET_RIG_NODE")
	if nodeBin == "" {
		nodeBin = "node"
	}
	dir, err := os.MkdirTemp("", "mnet-rig-")
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{
		t: t, dir: dir, multiesDir: multiesDir, nodeBin: nodeBin,
		secret: randomText(), stateKey: randomText(), adminPW: randomText(), appSecret: randomText(),
		opsEmail:  "ops-" + strings.ToLower(randomText()[:8]) + "@example.com",
		ctlPort:   map[*proc]int{},
		startedAt: time.Now(),
	}
	t.Cleanup(r.close)
	// No public STUN: the phones find their addresses on this computer only.
	servers := stun.DefaultServers
	stun.DefaultServers = nil
	t.Cleanup(func() { stun.DefaultServers = servers })

	// control, built from this checkout.
	r.controlBin = filepath.Join(dir, "mnet-control")
	if runtime.GOOS == "windows" {
		r.controlBin += ".exe"
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", r.controlBin, "./cmd/mnet-control")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build mnet-control: %v\n%s", err, out)
	}

	r.multiesPort = opts.multiesPort
	if r.multiesPort == 0 {
		r.multiesPort = freePort(t)
	}
	r.direct = opts.direct
	r.appURL = fmt.Sprintf("http://127.0.0.1:%d", r.multiesPort)
	r.app = newTapOn(t, "app", opts.appPort)
	r.svc = newTap(t, "svc")
	r.back = newTap(t, "back")
	r.svc.setTarget(r.appURL)
	r.startMulties()
	ctl := r.startControl(true)
	r.useControl(ctl)
	return r
}

// The node server listens on every interface by default. This preload,
// outside the Multies checkout, makes every listener it opens loopback only.
const loopbackPreload = `import net from "node:net";
const listen = net.Server.prototype.listen;
net.Server.prototype.listen = function (...args) {
  if (typeof args[0] === "number" || (typeof args[0] === "string" && /^\d+$/.test(args[0]))) {
    if (typeof args[1] === "string" || args[1] === undefined || args[1] === null) args[1] = "127.0.0.1";
    else if (typeof args[1] === "function") args.splice(1, 0, "127.0.0.1");
  } else if (args[0] && typeof args[0] === "object" && args[0].port !== undefined) {
    args[0] = { ...args[0], host: "127.0.0.1" };
  }
  return listen.apply(this, args);
};
`

// startMulties starts (or restarts, on the same database) the Multies node
// server with the device bridge on.
func (r *rig) startMulties() {
	t := r.t
	t.Helper()
	preload := filepath.Join(r.dir, "loopback.mjs")
	if err := os.WriteFile(preload, []byte(loopbackPreload), 0o600); err != nil {
		t.Fatal(err)
	}
	preloadURL := "file:///" + filepath.ToSlash(preload)
	env := cleanEnv(
		fmt.Sprintf("PORT=%d", r.multiesPort),
		"DATABASE_PATH="+filepath.Join(r.dir, "multies", "multies.db"),
		"OUTBOX_DIR="+filepath.Join(r.dir, "multies", "outbox"),
		"APP_URL="+r.appURL,
		"APP_SECRET="+r.appSecret,
		"NODE_ENV=development",
		"MNET_DEVICE_BRIDGE=on",
		"MNET_SERVICE_SECRET="+r.secret,
		"MNET_CONTROL_URL="+r.back.url(),
		"TRUST_PROXY=true",
		"PLATFORM_ADMIN_EMAILS="+r.opsEmail,
		"PASSWORD_BREACH_CHECK=false",
	)
	os.MkdirAll(filepath.Join(r.dir, "multies"), 0o700)
	n := r.countLogs("multies")
	r.multies = startProc(t, "multies", r.multiesDir, env, filepath.Join(r.dir, fmt.Sprintf("multies-%d.log", n)),
		r.nodeBin, "--import", "tsx", "--import", preloadURL, "src/entry/node.ts")
	// Node transpiles the whole app at start: about two minutes here.
	started := time.Now()
	deadline := started.Add(300 * time.Second)
	for time.Now().Before(deadline) {
		if !r.multies.alive() {
			t.Fatalf("Multies exited:\n%s", r.multies.tail(40))
		}
		res, err := http.Get(r.appURL + "/api/health")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				r.note("Multies started in %s", time.Since(started).Round(time.Second))
				r.mu.Lock()
				r.multiesUp = append(r.multiesUp, started)
				r.mu.Unlock()
				return
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("Multies did not answer /api/health:\n%s", r.multies.tail(40))
}

// webBuilt says whether the Multies checkout has its web app built, without
// which its node server serves the API but no pages.
func (r *rig) webBuilt() bool {
	_, err := os.Stat(filepath.Join(r.multiesDir, "dist", "web"))
	return err == nil
}

// sql runs one statement on Multies' database while Multies runs, with the
// SQLite driver of the Multies checkout (nothing in the checkout changes),
// and returns the rows of a query as JSON.
func (r *rig) sql(query string, args ...any) string {
	r.t.Helper()
	if args == nil {
		args = []any{}
	}
	params, _ := json.Marshal(args)
	const script = `const D = require("better-sqlite3");
const db = new D(process.argv[1]);
db.pragma("busy_timeout = 10000");
const st = db.prepare(process.argv[2]);
const p = JSON.parse(process.argv[3]);
const out = st.reader ? st.all(...p) : st.run(...p);
process.stdout.write(JSON.stringify(out));
db.close();`
	cmd := exec.Command(r.nodeBin, "-e", script, filepath.Join(r.dir, "multies", "multies.db"), query, string(params))
	cmd.Dir = r.multiesDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("sql %q: %v\n%s", query, err, out)
	}
	return string(out)
}

func (r *rig) countLogs(prefix string) int {
	m, _ := filepath.Glob(filepath.Join(r.dir, prefix+"-*.log"))
	return len(m)
}

// startControl starts one mnet-control with the state kept in Multies and
// an empty data folder of its own. wait: until /healthz says ready.
func (r *rig) startControl(wait bool) *proc {
	t := r.t
	t.Helper()
	port := freePort(t)
	n := r.countLogs("control")
	data := filepath.Join(r.dir, fmt.Sprintf("control-data-%d", n))
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	env := cleanEnv("MNET_MULTIES_SECRET="+r.secret, "MNET_STATE_KEY="+r.stateKey, "MNET_ADMIN_PASSWORD="+r.adminPW)
	p := startProc(t, fmt.Sprintf("control-%d", n), data, env, filepath.Join(r.dir, fmt.Sprintf("control-%d.log", n)), r.controlBin,
		"-listen", fmt.Sprintf("127.0.0.1:%d", port),
		"-base-url", r.app.url(),
		"-data", filepath.Join(data, "mnet-control.json"),
		"-default-network", "home",
		"-state-store", "multies",
		"-state-scope", stateScope,
		"-multies-url", r.multiesForControl(),
		// The phones' tap is the front proxy; a flood test sends its own
		// X-Forwarded-For through it to come from other addresses.
		"-trusted-proxies", "127.0.0.1/32",
	)
	r.mu.Lock()
	r.controls = append(r.controls, p)
	r.ctlPort[p] = port
	r.mu.Unlock()
	if wait {
		r.waitState(p, "ready", 60*time.Second)
	}
	return p
}

// multiesForControl is the Multies address control is given, which it also
// tells phones to open in their browser.
func (r *rig) multiesForControl() string {
	if r.direct {
		return r.appURL
	}
	return r.svc.url()
}

func (r *rig) controlURL(p *proc) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return fmt.Sprintf("http://127.0.0.1:%d", r.ctlPort[p])
}

// useControl points the phones' tap and Multies' tap at one control.
func (r *rig) useControl(p *proc) {
	r.app.setTarget(r.controlURL(p))
	r.back.setTarget(r.controlURL(p))
}

// controlState is the X-Mnet-State of /healthz, or "" when it does not answer.
func (r *rig) controlState(p *proc) string {
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Get(r.controlURL(p) + "/healthz")
	if err != nil {
		return ""
	}
	res.Body.Close()
	return res.Header.Get("X-Mnet-State")
}

func (r *rig) waitState(p *proc, want string, limit time.Duration) time.Duration {
	r.t.Helper()
	start := time.Now()
	for time.Since(start) < limit {
		if !p.alive() {
			r.t.Fatalf("%s exited:\n%s", p.name, p.tail(40))
		}
		if r.controlState(p) == want {
			return time.Since(start)
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.t.Fatalf("%s not %s after %s:\n%s", p.name, want, limit, p.tail(30))
	return 0
}

func (r *rig) close() {
	for _, p := range r.controls {
		p.kill()
	}
	r.multies.kill()
	r.app.close()
	r.svc.close()
	r.back.close()
	if path := os.Getenv("MNET_RIG_EVIDENCE"); path != "" {
		r.mu.Lock()
		body := strings.Join(r.evidence, "\n") + "\n"
		r.mu.Unlock()
		os.WriteFile(path, []byte(body), 0o600)
	}
	if r.t.Failed() {
		for _, p := range r.controls {
			r.t.Logf("--- %s output (last lines)\n%s", p.name, p.tail(60))
		}
		if r.multies != nil {
			r.t.Logf("--- multies output (last lines)\n%s", r.multies.tail(60))
		}
	}
	if os.Getenv("MNET_RIG_KEEP") == "1" {
		r.t.Logf("kept %s (it holds tokens; delete it)", r.dir)
		return
	}
	// Windows may hold a file for a moment after its process ended.
	for i := 0; i < 20; i++ {
		if os.RemoveAll(r.dir) == nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	r.t.Logf("could not remove %s", r.dir)
}

// getJSON decodes a JSON body into a generic map.
func getJSON(b []byte) map[string]any {
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

// keys is the sorted key list of a JSON object.
func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// eventually polls f until it is true or limit passes, and says how long it took.
func eventually(limit time.Duration, f func() bool) (time.Duration, bool) {
	start := time.Now()
	for {
		if f() {
			return time.Since(start), true
		}
		if time.Since(start) > limit {
			return time.Since(start), false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

var _ = context.Background
