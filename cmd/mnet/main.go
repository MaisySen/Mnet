// mnet is the Mnet command line. It talks to a running mnetd over the
// local API.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/localapi"
	"fintex.au/mnet/internal/version"
)

func defaultStateDir() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "mnet")
	}
	return "/var/lib/mnet"
}

func client(stateDir string) *http.Client {
	network, addr := daemon.SocketPath(stateDir)
	var base http.RoundTripper = http.DefaultTransport
	if network == "unix" {
		base = &http.Transport{Dial: func(_, _ string) (net.Conn, error) { return net.Dial("unix", addr) }}
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: localapi.Transport{StateDir: stateDir, Base: base}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func apiBase() string {
	if runtime.GOOS == "windows" {
		return "http://127.0.0.1:47373"
	}
	return "http://mnetd" // dummy host, the unix socket carries it
}

// stateDir is set in main from --state before any subcommand runs.
var stateDir string

func main() {
	stateDir = defaultStateDir()
	args := os.Args[1:]
	for len(args) > 0 && args[0] == "--state" {
		if len(args) < 2 {
			fatal("--state needs a directory")
		}
		stateDir = args[1]
		args = args[2:]
	}
	if len(args) == 0 {
		usage()
		return
	}
	hc := client(stateDir)

	switch args[0] {
	case "version":
		noArguments(args)
		fmt.Printf("mnet %s\n", version.Version)
	case "up":
		request, notice, err := upRequest(args[1:])
		must(err)
		if notice != "" {
			fmt.Println(notice)
		}
		watch := upWatch{before: *status(hc), fromInvite: notice != ""}
		watch.network, _ = request["network"].(string)
		watch.server, _ = request["server"].(string)
		b, _ := json.Marshal(request)
		r, err := hc.Post(apiBase()+"/localapi/up", "application/json", bytes.NewReader(b))
		mustReach(err)
		checkResponse(r)
		r.Body.Close()
		// The daemon has only taken the request. Follow it for a short
		// while so a join that works, waits for approval or is refused is
		// said here, not left for a later `mnet status`.
		acknowledged := time.Now()
		var st *daemon.Status
		verdict, message := upPending, ""
		for verdict == upPending && time.Since(acknowledged) < upWatchTime {
			time.Sleep(150 * time.Millisecond)
			st = status(hc)
			verdict, message = watch.observe(st, time.Since(acknowledged))
		}
		if verdict == upPending {
			verdict, message = watch.giveUp(st)
		}
		if verdict == upFailed {
			fatal(message)
		}
		if code := upExitStatus(verdict); code != 0 {
			// Not connected and not refused: the daemon is still at it.
			fmt.Fprintln(os.Stderr, message)
			os.Exit(code)
		}
		fmt.Println(message)
	case "wait":
		timeout, err := waitTimeout(args[1:])
		must(err)
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		st, err := waitUntilUp(ctx, hc, apiBase(), 250*time.Millisecond)
		if err != nil {
			if st != nil && st.Status == "waiting-approval" && st.ApprovalURL != "" {
				fmt.Println("approve this device using the private link from mnet status")
			} else if st != nil && st.Status == "waiting-approval" && st.ApprovalHidden {
				fmt.Println(approvalHiddenLine)
			}
			fatal(err.Error())
		}
		fmt.Printf("up: %s\n", st.IPv4)
	case "down":
		noArguments(args)
		r, err := hc.Post(apiBase()+"/localapi/down", "application/json", nil)
		mustReach(err)
		checkResponse(r)
		r.Body.Close()
		fmt.Println("down")
	case "leave":
		noArguments(args)
		r, err := hc.Post(apiBase()+"/localapi/leave", "application/json", nil)
		mustReach(err)
		checkResponse(r)
		var result daemon.LeaveResult
		err = json.NewDecoder(r.Body).Decode(&result)
		r.Body.Close()
		must(err)
		fmt.Println(leaveLine(result))
	case "status":
		asJSON, err := statusJSONRequested(args[1:])
		must(err)
		st := status(hc)
		if asJSON {
			must(writeJSONStatus(os.Stdout, st))
		} else {
			printStatus(st)
		}
	case "open":
		layout, err := homeArgs(args[1:])
		must(err)
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		must(runHome(ctx, hc, apiBase(), layout))
	case "devices":
		if len(args) != 1 {
			fatal("usage: mnet devices (read-only Linux X11 snapshot)")
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		must(runDeviceWindow(ctx, hc, apiBase()))
	case "ip":
		noArguments(args)
		st := status(hc)
		if st.Status != "up" || st.IPv4 == "" {
			fatal("not up")
		}
		fmt.Println(st.IPv4)
	case "desk":
		runDesk(args[1:])
	case "session":
		runSession(args[1:])
	case "ping":
		if len(args) != 2 {
			fatal("usage: mnet ping <exact-peer>")
		}
		target, err := selectPingTarget(args[1], status(hc))
		must(err)
		ping(target)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "mnet: unknown command %q\n\n", args[0])
		usage()
		os.Exit(2)
	}
}

func usage() { fmt.Print(usageText) }

const usageText = `mnet - the Mnet command line

  mnet up "INVITE-LINK" [--name NAME]  (join with the link you were sent; keep the quotes, it contains # and &)
  mnet up --server https://control.example.com --network mynet [--auth-key KEY] [--name NAME]
          [--advertise-routes CIDR,...] [--reset-routing]
          Exit routing is unsupported. --reset-routing clears saved routing roles while down.
          mnet up ends with exit status 0 when this device is connected or waiting for approval,
          75 when the server cannot be reached yet (mnetd keeps trying: mnet status shows progress,
          mnet down stops it) or the join is still under way, and exit status 1 when the join failed.
  mnet down
  mnet leave  (leave the network for good and forget it; the next mnet up may join any network)
  mnet wait [--timeout 60s]  (observe current Up state; timeout does not stop startup)
  mnet status [--json]  (private local status; may include an approval link)
  mnet open [--layout FILE] (local engineering home; no sign-in or automatic connection)
  mnet devices  (read-only Linux X11 snapshot, manual refresh; no network/session changes)
  mnet ip
  mnet ping <node>
  mnet desk prepare REQUEST_FILE NEW_PRIVATE_DIR (offline one-shot draft pair; no approval or input)
  mnet desk layout-check FILE [--edge DISPLAY EDGE PIXEL]  (offline geometry only)
  mnet desk layout-view FILE           (native offline geometry inspector; Linux X11)
  mnet session browse  (Linux X11 chooser, exact current peer; no automatic control)
  mnet session web <peer> [--no-video] [--no-open]
                            (view a phone's or computer's screen in this computer's browser, and
                            control it when that device allows it; --no-video asks for pictures
                            only, --no-open just prints the page's address)
  mnet session view <peer>  (attended Linux X11, view-only)
  mnet session point <peer> (attended Linux X11, explicit pointer request; no keyboard/dragging)
  mnet session connect <peer> [--save-frames DIR] [--send-file PATH]
  mnet session send <peer> <file>
  mnet session host         (Windows only: share this computer's screen; asks here before each
                            device sees it, and again before it may use the mouse and keyboard)
  mnet version

Global flag: --state DIR (default: user config dir /mnet)
The daemon (mnetd) must be running, as root or Administrator.
`

const approvalHiddenLine = "Run mnet status as an administrator to see the approval link."

func status(hc *http.Client) *daemon.Status {
	r, err := hc.Get(apiBase() + "/localapi/status")
	mustReach(err)
	defer r.Body.Close()
	checkResponse(r)
	var st daemon.Status
	must(json.NewDecoder(r.Body).Decode(&st))
	return &st
}

func printStatus(st *daemon.Status) {
	writeHumanStatus(os.Stdout, st)
}

func writeHumanStatus(out io.Writer, st *daemon.Status) {
	fmt.Fprintf(out, "status:  %s\n", st.Status)
	if st.LastError != "" {
		fmt.Fprintf(out, "error:   %s\n", st.LastError)
	}
	if st.Warning != "" {
		fmt.Fprintf(out, "warning: %s\n", st.Warning)
	}
	if st.StartRetry != nil {
		// The error above is the last attempt's; the daemon is not giving up.
		when := "now"
		if st.StartRetry.InSec > 0 {
			when = fmt.Sprintf("in %ds", st.StartRetry.InSec)
		}
		fmt.Fprintf(out, "retry:   start attempt %d %s (mnet down stops retrying)\n", st.StartRetry.Attempt, when)
	}
	if st.Status == "down" {
		return
	}
	fmt.Fprintf(out, "server:  %s\nnetwork: %s\n", st.Server, st.Network)
	// Joining and waiting for approval come before any address is assigned.
	address := st.IPv4
	if address == "" {
		address = "no mesh address yet"
	}
	if st.NodeName == "" {
		fmt.Fprintf(out, "this node: (%s)\n", address)
	} else {
		fmt.Fprintf(out, "this node: %s (%s)\n", st.NodeName, address)
	}
	if st.Interface != "" {
		fmt.Fprintf(out, "interface: %s\n", st.Interface)
	}
	if st.DNSError != "" {
		fmt.Fprintf(out, "private DNS: not working: %s\n", st.DNSError)
	}
	if st.ApprovalURL != "" {
		fmt.Fprintf(out, "\napprove this device here:\n%s\n", st.ApprovalURL)
		return
	}
	if st.ApprovalHidden {
		// Read with the read-only capability, which every program in the
		// session can read, so the link that can approve this device is left
		// out.
		fmt.Fprintf(out, "\n%s\n", approvalHiddenLine)
		return
	}
	if len(st.Peers) == 0 {
		fmt.Fprintln(out, "\nno peers yet")
		return
	}
	fmt.Fprintln(out)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tIP\tSTATUS\tPATH\tLAST HANDSHAKE\tRX/TX")
	for _, p := range st.Peers {
		online := "offline"
		if p.HandshakeState == "unavailable" || p.HandshakeState == "clock-skew" {
			online = "unknown"
		}
		if p.Online {
			online = "online"
		}
		path := "unknown"
		if p.Endpoint != "" {
			path = "direct"
		}
		if p.Relay && p.Endpoint != "" {
			path = "relay"
		}
		handshake := "never"
		switch p.HandshakeState {
		case "unavailable":
			handshake = "unavailable"
		case "clock-skew":
			handshake = "clock skew"
		default:
			if p.LastHandshake >= 0 {
				handshake = fmt.Sprintf("%ds ago", p.LastHandshake)
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d/%d\n", p.Name, p.IPv4, online, path, handshake, p.Rx, p.Tx)
	}
	w.Flush()
}

func ping(target string) {
	// ICMP checks reachability to the selected current map address. It does not
	// authenticate a remote person/key, prove application health or grant input.
	out, err := runPing(target)
	if err != nil {
		fatal("ping: " + err.Error())
	}
	fmt.Print(out)
}

// noArguments refuses trailing words for a command that takes none. The
// global --state flag is only read before the command; ignoring it afterwards
// would act on a different daemon than the one the user named.
func noArguments(args []string) {
	if len(args) != 1 {
		fatal("usage: mnet " + args[0] + " (no arguments; put --state DIR before the command)")
	}
}

// mustReach reports a failed local API request as a next step. The raw
// transport error names an internal URL and socket and says nothing to do.
func mustReach(err error) {
	if err != nil {
		fatal(daemonRequestError(err).Error())
	}
}

func daemonRequestError(err error) error {
	var timeout net.Error
	switch {
	case errors.Is(err, localapi.ErrNeedsAdministrator):
		// Only the read-only capability was readable, as for a person's own
		// mnet beside a Windows service. Nothing was sent.
		return localapi.ErrNeedsAdministrator
	case errors.Is(err, localapi.ErrDamagedCredential):
		return errors.New("the local daemon capability local-api-token in the state directory is damaged; stop mnetd, remove that file and start mnetd again to make a new one")
	case errors.Is(err, localapi.ErrCredential):
		return errors.New("cannot read the local daemon capability; start mnetd, then run mnet as the same user with the same --state DIR")
	case errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("local daemon did not answer in time; it may still be working, check mnet status")
	default:
		return errors.New("local daemon not reached; start mnetd (as root or Administrator), then run mnet with the same --state DIR")
	}
}

func must(err error) {
	if err != nil {
		fatal(err.Error())
	}
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "mnet: "+msg)
	os.Exit(1)
}

func checkResponse(r *http.Response) {
	if err := responseError(r); err != nil {
		fatal(err.Error())
	}
}

// responseError keeps the daemon's one-line refusal reason. Local API errors
// are fixed text; still print only one bounded printable line of the body.
func responseError(r *http.Response) error {
	if r.StatusCode >= 200 && r.StatusCode < 300 {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 256))
	line, _, _ := strings.Cut(string(body), "\n")
	reason := strings.TrimSpace(strings.Map(func(c rune) rune {
		if c < 0x20 || c > 0x7e {
			return -1
		}
		return c
	}, line))
	if reason == "" {
		return fmt.Errorf("daemon request failed: HTTP %d", r.StatusCode)
	}
	return fmt.Errorf("daemon request failed: HTTP %d: %s", r.StatusCode, reason)
}
