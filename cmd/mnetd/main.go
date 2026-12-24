// mnetd is the Mnet node daemon. Run it as root (Linux, macOS) or
// Administrator (Windows), then drive it with the mnet CLI.
// On Windows it also installs and runs as a service: see
// service_windows.go.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/version"
)

func defaultStateDir() string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "mnet")
	}
	return "/var/lib/mnet"
}

// options carries the parsed flags so the same boot path serves the
// console and the Windows service handler.
type options struct {
	stateDir string
	ifname   string
	verbose  bool
	up       bool
	fakeTun  bool
	selfTest string
	server   string
	network  string
	name     string
	authKey  string
	// joinNotice is logged once when a start that came from -invite
	// begins. It never holds the key.
	joinNotice string

	advExit   bool
	advRoutes string
	useExit   string

	sessHost     bool
	sessAttended bool
	sessAuto     bool
	sessAllow    string
	sessRec      string
	sessProof    bool
	proofDir     string

	serviceAction string
	ready         chan<- error // set by SCM; console leaves nil
}

func main() {
	if maybeRunAttendedProcess() {
		return
	}
	var (
		stateDir     = flag.String("state", defaultStateDir(), "state directory")
		ifname       = flag.String("ifname", daemon.DefaultInterfaceName(), "TUN interface name (macOS utun selects an available kernel name)")
		verbose      = flag.Bool("verbose", false, "verbose wireguard logging")
		deskInspect  = new(deskPathFlag)
		deskRunFile  = new(deskPathFlag)
		showVer      = flag.Bool("version", false, "print version and exit")
		up           = flag.Bool("up", false, "join immediately using saved state, an invite or the flags below")
		inviteLink   = flag.String("invite", "", "invite link to join with, in double quotes; replaces -server, -network and -auth-key, implies -up")
		fakeTun      = flag.Bool("fake-tun", false, "validation rigs: in-memory TUN, no root needed")
		selfTest     = flag.String("self-test", "", "validation rigs: ping this peer mesh IP and exit")
		server       = flag.String("server", "", "control plane URL, needed on first join")
		network      = flag.String("network", "", "network to join, needed on first join")
		name         = flag.String("name", "", "node name (default: hostname)")
		authKey      = flag.String("auth-key", "", "pre-auth key for instant join")
		advExit      = flag.Bool("advertise-exit-node", false, "offer to carry other nodes' internet traffic")
		advRoutes    = flag.String("advertise-routes", "", "comma separated subnet CIDRs this node serves")
		useExit      = flag.String("exit-node", "", "peer name or mesh IP to send internet traffic through")
		sessHost     = flag.Bool("session-host", false, "host remote-desktop sessions on this node (mesh port 5909)")
		sessAttended = flag.Bool("session-attended", false, "Linux X11: require local view/control approval; no files or recording")
		sessAuto     = flag.Bool("session-auto-accept", false, "accept sessions without prompting (required on headless daemons)")
		sessAllow    = flag.String("session-allow", "", "comma separated node names allowed to start sessions (default: every mesh peer)")
		sessRec      = flag.String("session-record", "", "record hosted sessions as MJPEG videos in this directory")
		sessProof    = flag.Bool("session-proof", false, "validation rigs: run a full two-node session over the mesh on userspace tunnels and exit")
		proofDir     = flag.String("proof-dir", "/tmp/mnet-session-proof", "artifact directory for -session-proof")
		service      = flag.String("service", "", "service control: Windows install/remove/run; Linux print-unit; macOS print-plist (read-only)")
	)
	flag.Var(deskInspect, "desk-inspect", "read-only Linux X11 geometry/keyboard and public certificate evidence; no approval or listener")
	flag.Var(deskRunFile, "desk-run", "Linux X11: explicit one-shot Shared Desk engineering run JSON; no daemon/network membership implied")
	flag.Usage = usage
	flag.Parse()
	if deskInspect.seen {
		if flag.NFlag() != 1 || flag.NArg() != 0 {
			log.Fatal("desk-inspect cannot combine with daemon, session or service options")
		}
		if err := inspectDeskLocal(deskInspect.path, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if deskRunFile.seen {
		if flag.NFlag() != 1 || flag.NArg() != 0 {
			log.Fatal("desk-run cannot combine with daemon, session or service options")
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if err := runDeskFile(ctx, deskRunFile.path, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if flag.NArg() != 0 {
		// Parsing stopped at this word and ignored every later flag, -state
		// included. Never start on a state directory the user did not name.
		log.Fatalf("mnetd: unexpected argument %q; mnetd takes flags only (see -h), and the mnet CLI drives up/down/status", flag.Arg(0))
	}
	if *showVer {
		log.Printf("mnetd %s", version.Version)
		return
	}
	o := options{
		stateDir:      *stateDir,
		ifname:        *ifname,
		verbose:       *verbose,
		up:            *up,
		fakeTun:       *fakeTun,
		selfTest:      *selfTest,
		server:        *server,
		network:       *network,
		name:          *name,
		authKey:       *authKey,
		advExit:       *advExit,
		advRoutes:     *advRoutes,
		useExit:       *useExit,
		sessHost:      *sessHost,
		sessAttended:  *sessAttended,
		sessAuto:      *sessAuto,
		sessAllow:     *sessAllow,
		sessRec:       *sessRec,
		sessProof:     *sessProof,
		proofDir:      *proofDir,
		serviceAction: *service,
	}
	if err := o.useInvite(*inviteLink); err != nil {
		log.Fatalf("mnetd: %v", err)
	}
	if err := dispatch(o); err != nil {
		log.Fatalf("mnetd: %v", err)
	}
}

// usage answers -h and a flag that does not parse: how to join first, then
// every flag.
func usage() {
	fmt.Fprint(flag.CommandLine.Output(), `mnetd - the Mnet node daemon (run as root or Administrator)

  mnetd -up -invite "INVITE-LINK" [-name NAME]  (join with the link you were sent; keep the quotes, it contains # and &)
  mnetd -up -server https://control.example.com -network mynet [-auth-key KEY] [-name NAME]
  mnetd -up  (start again from the saved state of an earlier join)

Without -up the daemon waits for the mnet command line: mnet up, mnet down, mnet status.

Flags:
`)
	flag.PrintDefaults()
}

// dispatch routes the run: explicit service control, an implicit
// Windows service session, or the console daemon.
func dispatch(o options) error {
	if err := validateAttendedOptions(o); err != nil {
		return err
	}
	if o.serviceAction != "" {
		return runServiceAction(o)
	}
	if isServiceSession() {
		return runAsService(o)
	}
	return runDaemon(o, nil)
}

// runDaemon boots the daemon and blocks until SIGINT/SIGTERM or, when
// stop is non-nil (the Windows service manager), until stop closes.
func runDaemon(o options, stop <-chan struct{}) error {
	if err := validateAttendedOptions(o); err != nil {
		return err
	}
	var attended attendedUI
	if o.sessAttended {
		var err error
		attended, err = newAttendedUI()
		if err != nil {
			return err
		}
	}
	if o.sessProof {
		if err := runSessionProof(o.server, o.network, o.authKey, o.proofDir, o.verbose); err != nil {
			return err
		}
		return nil
	}

	releaseState, err := lockDaemonState(o.stateDir)
	if err != nil {
		return err
	}
	defer releaseState()

	var d *daemon.Daemon
	var got chan []byte
	var ct *tuntest.ChannelTUN
	if o.fakeTun {
		d, ct, got, err = selfTestDaemon(o.stateDir, o.verbose)
	} else {
		d, err = daemon.New(daemon.Config{StateDir: o.stateDir, IfName: o.ifname, Verbose: o.verbose, ManagedIface: true})
	}
	if err != nil {
		return err
	}

	defer d.Close() // process lifetime is terminal, unlike a reusable local Down
	if o.selfTest != "" {
		if err := runSelfTest(d, ct, got, o.server, o.network, o.name, o.authKey, o.selfTest); err != nil {
			return err
		}
		return nil
	}

	if o.advExit || o.advRoutes != "" || o.useExit != "" {
		var routes []string
		if o.advRoutes != "" {
			routes = strings.Split(o.advRoutes, ",")
		}
		// A routing flag that cannot be honoured stops the daemon here. Going
		// on would start without the role that was asked for, or save a role
		// that makes this and every later start fail.
		if err := d.RequestRouting(o.advExit, routes, o.useExit); err != nil {
			return fmt.Errorf("routing: %w", err)
		}
	}
	if o.up {
		if o.joinNotice != "" {
			log.Printf("mnetd: %s", o.joinNotice)
		}
		// A failed unattended start must be visible to `mnet status` and
		// `mnet wait`, not only in this process's log. It is tried again
		// while the control plane cannot be reached: nobody is here to.
		go d.UpReported(o.server, o.network, o.name, o.authKey)
	}

	apiCtx, cancelAPI := context.WithCancel(context.Background())
	defer cancelAPI()
	apiReady := make(chan error, 1)
	apiDone := make(chan error, 1)
	go func() { apiDone <- d.ServeLocalAPIContext(apiCtx, apiReady) }()
	if err := <-apiReady; err != nil {
		d.Close()
		return err
	}
	if o.ready != nil {
		o.ready <- nil
	}

	stopHosting := func() {}
	if o.sessHost {
		allow := map[string]bool{}
		for _, n := range strings.Split(o.sessAllow, ",") {
			if n = strings.TrimSpace(n); n != "" {
				allow[n] = true
			}
		}
		owner := newSessionHostOwner()
		hostDone := make(chan struct{})
		go func() {
			defer close(hostDone)
			runSessionHostWithUI(owner, d, o.stateDir, o.sessAuto, allow, o.sessRec, attended)
		}()
		stopHosting = func() { owner.Close(); <-hostDone }
		defer stopHosting()
	}
	log.Printf("mnetd %s ready (state: %s)", version.Version, o.stateDir)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sig)
	if stop != nil {
		select {
		case <-sig:
		case <-stop:
		case err := <-apiDone:
			d.Close()
			return err
		}
	} else {
		select {
		case <-sig:
		case err := <-apiDone:
			d.Close()
			return err
		}
	}
	log.Printf("mnetd: shutting down")
	stopHosting() // first: viewers may hold buttons and keys of this desktop
	cancelAPI()
	d.Close()
	// Do not exit the process before the API goroutine has closed/unlinked
	// its listener. A clean service stop must complete that teardown.
	return <-apiDone
}
