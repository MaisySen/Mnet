// mnet-control is the Mnet control plane: registration,
// network maps, admin dashboard and the packet relay in one binary.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fintex.au/mnet/internal/control"
	"fintex.au/mnet/internal/relay"
	"fintex.au/mnet/internal/version"
)

func main() {
	var (
		listen = flag.String("listen", ":8080", "address to listen on")
		data   = flag.String("data", "mnet-control.json", "state file")
		base   = flag.String("base-url", "", "public base URL clients use, for example https://control.example.com (defaults to http://<listen>)")
		// Secrets have no environment default: usage output prints defaults.
		password     = flag.String("admin-password", "", "admin dashboard password (or MNET_ADMIN_PASSWORD, preferred so it stays out of the process list); generated and printed if empty")
		oidcIss      = flag.String("oidc-issuer", os.Getenv("MNET_OIDC_ISSUER"), "OIDC issuer URL for SSO joins (or MNET_OIDC_ISSUER)")
		oidcID       = flag.String("oidc-client-id", os.Getenv("MNET_OIDC_CLIENT_ID"), "OIDC client id (or MNET_OIDC_CLIENT_ID)")
		oidcSec      = flag.String("oidc-client-secret", "", "OIDC client secret (or MNET_OIDC_CLIENT_SECRET, preferred so it stays out of the process list)")
		oidcSubjects = flag.String("oidc-allowed-subjects", os.Getenv("MNET_OIDC_ALLOWED_SUBJECTS"), "comma-separated allowed OIDC subjects (exact issuer-local IDs)")
		oidcDomains  = flag.String("oidc-allowed-email-domains", os.Getenv("MNET_OIDC_ALLOWED_EMAIL_DOMAINS"), "comma-separated allowed OIDC email domains; requires verified email")
		proxies      = flag.String("trusted-proxies", os.Getenv("MNET_TRUSTED_PROXIES"), "comma-separated trusted reverse-proxy CIDRs; empty ignores X-Forwarded-For (or MNET_TRUSTED_PROXIES)")
		showVer      = flag.Bool("version", false, "print version and exit")
		defNet       = flag.String("default-network", os.Getenv("MNET_DEFAULT_NETWORK"), "create this network when the store starts empty (or MNET_DEFAULT_NETWORK); survives hosts with ephemeral disks")
		maxPending   = flag.Int("max-pending-per-network", control.DefaultMaxPendingPerNetwork, "never-approved join requests one network keeps before it refuses further joins without an auth key; 0 for no limit")
		auditMax     = flag.Int64("audit-max-bytes", control.DefaultAuditMaxBytes, "size in bytes the audit log may reach before it is renamed to <log>.1 (replacing the one kept before) and started again; 0 for no limit")
		appURL       = flag.String("app-url", "", "https address where people get the Mnet app, for example https://example.com/mnet; shown as \"Get the app\" on the invite page and the dashboard")
		appDir       = flag.String("app-dir", os.Getenv("MNET_APP_DIR"), "folder with updates.json and the Android app it names, offered to the apps as an update (or MNET_APP_DIR); empty offers none")
		pendingAge   = flag.Duration("pending-max-age", control.DefaultPendingMaxAge, "remove a join request nobody approved after this long and release its mesh address; 0 to keep requests until approved or denied")
		multiesURL   = flag.String("multies-url", os.Getenv("MNET_MULTIES_URL"), "Multies address, for example https://multies.example, for joining devices through Multies (or MNET_MULTIES_URL); needs -multies-secret too")
		// No environment default here: usage output prints defaults.
		multiesSecret = flag.String("multies-secret", "", "service secret shared with Multies (or MNET_MULTIES_SECRET, preferred so it stays out of the process list); needs -multies-url too")
		stateStore    = flag.String("state-store", envOr("MNET_STATE_STORE", "file"), "where the registry is kept: file (the -data file) or multies (sealed with MNET_STATE_KEY and stored by Multies, for hosts without a lasting disk; needs -multies-url and the service secret) (or MNET_STATE_STORE)")
		relayGB       = flag.String("relay-monthly-gb", envOr("MNET_RELAY_MONTHLY_GB", "0"), "gigabytes the relay may send in a calendar month (UTC), for hosts that stop or charge above an allowance; from 90% every device without a direct connection is slowed down; 0 for no limit (or MNET_RELAY_MONTHLY_GB)")
		stateScope    = flag.String("state-scope", os.Getenv("MNET_STATE_SCOPE"), "name of this deployment's state in Multies, required with -state-store multies, for example the control server's host name (or MNET_STATE_SCOPE)")
	)
	flag.Parse()
	if *multiesSecret == "" {
		*multiesSecret = os.Getenv("MNET_MULTIES_SECRET")
	}
	// A flag given on the command line wins, as it did when the environment
	// was the flag's default; otherwise the environment applies.
	given := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if !given["admin-password"] {
		*password = os.Getenv("MNET_ADMIN_PASSWORD")
	}
	if !given["oidc-client-secret"] {
		*oidcSec = os.Getenv("MNET_OIDC_CLIENT_SECRET")
	}
	if *showVer {
		log.Printf("mnet-control %s", version.Version)
		return
	}
	var err error
	publicBase := *base
	if publicBase == "" {
		if publicBase, err = defaultPublicBase(*listen); err != nil {
			log.Fatalf("server: %v", err)
		}
	}

	// With -state-store multies the registry lives in Multies; the state
	// key, the previous key and the forced start are read from the
	// environment only, never from a flag.
	remote := false
	var store *control.Store
	switch strings.TrimSpace(*stateStore) {
	case "file":
		// Devices that join through Multies live only in the registry: with
		// the state file on a public server they are lost with the file at
		// the next restart. The state file is for a server on this machine.
		if strings.TrimSpace(*multiesURL) != "" && !onThisMachine(publicBase) {
			log.Fatalf("multies: joining through Multies on a public server needs -state-store multies; the state file is allowed only when -base-url is on this machine. Not starting")
		}
		store, err = control.Open(*data)
		if err != nil {
			log.Fatalf("open store: %v", err)
		}
	case "multies":
		remote = true
		scope := strings.TrimSpace(*stateScope)
		var accept int64
		if v := strings.TrimSpace(os.Getenv("MNET_STATE_ACCEPT_GENERATION")); v != "" {
			if accept, err = strconv.ParseInt(v, 10, 64); err != nil || accept < 1 {
				log.Fatalf("state: MNET_STATE_ACCEPT_GENERATION must be the generation number sealed in the restored state, 1 or more; not starting")
			}
		}
		store, err = control.NewRemoteStore(*data, control.RemoteStateOptions{
			MultiesURL: strings.TrimSpace(*multiesURL), MultiesSecret: *multiesSecret, Scope: scope,
			Key: os.Getenv("MNET_STATE_KEY"), PreviousKey: os.Getenv("MNET_STATE_KEY_PREVIOUS"),
			DefaultNetwork: *defNet, InitForce: os.Getenv("MNET_STATE_INIT_FORCE") == "1",
			AcceptGeneration: accept,
		})
		if err != nil {
			log.Fatalf("state: %v; not starting", err)
		}
		log.Printf("state: kept in Multies at %s as %q; loading it after the listener starts", strings.TrimSpace(*multiesURL), scope)
	default:
		log.Fatalf("-state-store must be file or multies")
	}
	if err := store.SetPendingPolicy(control.PendingPolicy{MaxPerNetwork: *maxPending, MaxAge: *pendingAge}); err != nil {
		log.Fatalf("-max-pending-per-network, -pending-max-age: %v", err)
	}
	allowance, err := strconv.ParseFloat(strings.TrimSpace(*relayGB), 64)
	if err != nil || !(allowance >= 0 && allowance <= 1e6) {
		log.Fatalf("-relay-monthly-gb must be a number of gigabytes, 0 or more")
	}
	store.SetRelayAllowance(int64(allowance * 1e9))
	if *auditMax < 0 {
		log.Fatalf("-audit-max-bytes cannot be negative; use 0 for no limit")
	}
	hub := relay.NewHub()
	var proxyCIDRs []string
	if strings.TrimSpace(*proxies) != "" {
		proxyCIDRs = strings.Split(*proxies, ",")
	}
	multiesOn := strings.TrimSpace(*multiesURL) != "" && *multiesSecret != ""
	opts := control.ServerOptions{TrustedProxyCIDRs: proxyCIDRs, AuditMaxBytes: *auditMax, AppURL: *appURL, AppDir: strings.TrimSpace(*appDir)}
	if multiesOn {
		opts.MultiesURL, opts.MultiesSecret = strings.TrimSpace(*multiesURL), *multiesSecret
	}
	srv, generated, err := control.NewServerWithOptions(store, hub, publicBase, *password, opts)
	if err != nil {
		log.Fatalf("server: %v", err)
	}
	switch {
	case multiesOn:
		log.Printf("multies: ON, devices can join through %s; devices are checked every %s", srv.MultiesURL(), control.MultiesCheckInterval)
	case strings.TrimSpace(*multiesURL) != "":
		log.Printf("multies: OFF, -multies-url is set without -multies-secret (flag or MNET_MULTIES_SECRET)")
	case *multiesSecret != "":
		log.Printf("multies: OFF, the Multies service secret is set without -multies-url (flag or MNET_MULTIES_URL)")
	}
	if !remote && *defNet != "" && len(store.Networks()) == 0 {
		if _, err := store.CreateNetwork(*defNet); err != nil {
			log.Fatalf("default network: %v", err)
		}
		log.Printf("created default network %q (fresh state)", *defNet)
	}
	if *oidcIss != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		p, err := control.NewOIDCProvider(ctx, control.OIDCConfig{
			Issuer: *oidcIss, ClientID: *oidcID, ClientSecret: *oidcSec,
			AllowedSubjects: splitList(*oidcSubjects), AllowedEmailDomains: splitList(*oidcDomains)})
		cancel()
		if err != nil {
			log.Fatalf("oidc: %v", err)
		}
		srv.SetOIDC(p)
		log.Printf("sso: OIDC login via %s; register redirect URL <public base>/oidc/callback", *oidcIss)
	} else {
		var ignored []string
		for _, setting := range []struct{ flag, value string }{
			{"-oidc-client-id", *oidcID}, {"-oidc-client-secret", *oidcSec},
			{"-oidc-allowed-subjects", *oidcSubjects}, {"-oidc-allowed-email-domains", *oidcDomains},
		} {
			if strings.TrimSpace(setting.value) != "" {
				ignored = append(ignored, setting.flag)
			}
		}
		if len(ignored) > 0 {
			log.Printf("sso: OFF, devices need manual approval: %s set (flag or environment) without -oidc-issuer", strings.Join(ignored, ", "))
		}
	}
	if generated != "" {
		log.Printf("admin password (set MNET_ADMIN_PASSWORD to choose your own): %s", generated)
	}
	// SIGTERM (service managers, containers) and Ctrl-C stop the server in
	// order: the requests in flight are finished. With the state file every
	// acknowledged change is already on disk. With the state in Multies every
	// acknowledged change is already stored there; last-seen times and
	// endpoints are flushed once, inside the grace.
	stopping, stopNotify := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopNotify()
	// The background work starts once the registry is loaded: at once for
	// the state file, when Multies' state is ready otherwise.
	startBackground := func() {
		if *pendingAge > 0 {
			// Short ages are checked as often as they can pass.
			go srv.RunPendingExpiry(stopping, max(time.Second, min(time.Minute, *pendingAge)))
		}
		if srv.MultiesEnabled() {
			go srv.RunMultiesRecheck(stopping, control.MultiesCheckInterval)
		}
		if remote {
			go srv.RunStateFlush(stopping, control.StateFlushInterval)
		}
	}
	if !remote {
		startBackground()
	}
	requests, releaseRequests := context.WithCancel(context.Background())
	defer releaseRequests()
	httpServer := control.NewHTTPServer(*listen, srv.Handler())
	httpServer.BaseContext = func(net.Listener) context.Context { return requests }
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-stopping.Done()
		stopNotify() // a second signal ends the process at once
		log.Printf("stopping: finishing requests in flight (at most %s)", shutdownGrace)
		// Map long polls wait on their request context. Release them after
		// ordinary requests have had a moment, so they do not use up the grace.
		release := time.AfterFunc(shutdownGrace/10, releaseRequests)
		defer release.Stop()
		grace, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		defer cancel()
		shut := make(chan struct{})
		go func() {
			defer close(shut)
			if err := httpServer.Shutdown(grace); err != nil {
				log.Printf("stopping: closing requests still open after %s", shutdownGrace)
				httpServer.Close()
			}
		}()
		if remote {
			// One flush of last-seen times and endpoints, one try of at most
			// stateStopFlush, started early enough to end inside the grace.
			select {
			case <-shut:
			case <-time.After(shutdownGrace - stateStopFlush):
			}
			srv.FlushStateOnStop()
		}
		<-shut
	}()
	if remote {
		// Listen first: /healthz answers while the registry loads, and every
		// other route says the server is starting.
		listener, err := net.Listen("tcp", *listen)
		if err != nil {
			log.Fatal(err)
		}
		srv.RunStateStore(stopping, startBackground)
		log.Printf("mnet-control %s listening on %s", version.Version, *listen)
		log.Printf("dashboard: %s/admin", publicBase)
		if err := httpServer.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	} else {
		log.Printf("mnet-control %s listening on %s", version.Version, *listen)
		log.Printf("dashboard: %s/admin", publicBase)
		if err := httpServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}
	<-stopped
	log.Printf("mnet-control stopped")
}

// stateStopFlush is the one try of the flush on SIGTERM: the write limit.
const stateStopFlush = 4 * time.Second

// envOr is the environment value of name, or fallback when it is unset or
// empty. Only for settings that are not secret: usage prints flag defaults.
func envOr(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

// onThisMachine reports whether the public base URL names this machine:
// localhost or a loopback address.
func onThisMachine(publicBase string) bool {
	u, err := url.Parse(publicBase)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// shutdownGrace is how long requests in flight get to finish after SIGTERM.
// It is under the 10 seconds container runtimes wait by default before they
// kill a stopping process, and far under the 90 second default of systemd.
const shutdownGrace = 8 * time.Second

// defaultPublicBase is the local origin used when -base-url is not set.
// A wildcard or empty listen host is reachable as localhost; a specific
// host is the only address the listener answers on.
func defaultPublicBase(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("-listen %q is not host:port; fix it or set -base-url", listen)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

func splitList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	items := strings.Split(raw, ",")
	for i := range items {
		items[i] = strings.TrimSpace(items[i])
	}
	return items
}
