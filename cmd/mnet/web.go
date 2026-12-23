package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"fintex.au/mnet/internal/session"
)

// mnet session web shows a device's screen in this computer's own browser: on
// Windows and macOS there is no other viewer. The page is served on 127.0.0.1
// (web_server.go), decodes the video itself and sends the mouse and typing
// back (web_bridge.go). Its files are in web/.
//
// It dials every host that `session connect` does, phones, headless Linux
// hosts and attended computers, so it does not require an attended host: a
// phone refuses a hello that does. That requirement protects nobody here
// either. It is the shared device that decides who may see it, with or without
// a question, and this side checks who it is as strictly as the other viewers:
// before dialing, on the answer, and every second after that.

const webUsage = "usage: mnet session web <peer> [--no-video] [--no-open]"

const (
	// webOpenWait is how long the page's address is good for.
	webOpenWait = time.Minute
	// webHelloWait is how long a connected page may take to say what it can.
	webHelloWait = 10 * time.Second
	// webFirstScreen is what the other viewers allow from the host's yes to
	// its first picture, here until the page has made one of what came.
	webFirstScreen = 15 * time.Second
	// webFlush is the time a last release has to leave before the connection
	// closes. The host lets go by itself then too.
	webFlush = 100 * time.Millisecond
)

type webOptions struct {
	peer    string
	noVideo bool // ask for pictures only
	noOpen  bool // print the address and leave the browser alone
}

func parseWebOptions(args []string) (webOptions, error) {
	var o webOptions
	for _, a := range args {
		switch {
		case a == "--no-video" && !o.noVideo:
			o.noVideo = true
		case a == "--no-open" && !o.noOpen:
			o.noOpen = true
		case a != "" && !strings.HasPrefix(a, "--") && o.peer == "":
			o.peer = a
		default:
			return webOptions{}, errors.New(webUsage)
		}
	}
	if o.peer == "" {
		return webOptions{}, errors.New(webUsage)
	}
	return o, nil
}

func sessionWeb(args []string) {
	o, err := parseWebOptions(args)
	if err != nil {
		fatal(err.Error())
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP) // the last: the terminal was closed
	defer cancel()
	w := &webRun{selector: o.peer, out: os.Stdout, noVideo: o.noVideo, openWait: webOpenWait, firstScreen: webFirstScreen,
		prepare: func(ctx context.Context) (*cliSessionAuthorization, string, error) {
			access, name, err := prepareDesktopView(ctx, o.peer)
			if access != nil {
				access.requireAttended = false
			}
			return access, name, err
		},
		dial: dialSessionTryAuthorizedContext, open: newWebOpener().open}
	if o.noOpen {
		w.open = nil
	}
	if err := w.run(ctx); err != nil {
		fatal(err.Error())
	}
}

// webRun is one run of the command: one page, one attempt, one session. It
// never dials again by itself, since that would ask the person there again.
type webRun struct {
	selector    string // the device as the person typed it
	out         io.Writer
	noVideo     bool
	openWait    time.Duration
	firstScreen time.Duration
	silent      time.Duration // webSilent unless a test says otherwise
	prepare     func(context.Context) (*cliSessionAuthorization, string, error)
	dial        func(context.Context, *cliSessionAuthorization, string) (*session.Mux, error)
	// open starts the browser; nil leaves it to the person. What it needed for
	// that is gone after tidy.
	open func(page string) (tidy func(), err error)
}

// run returns nil when the session ended because somebody wanted it to.
func (w *webRun) run(ctx context.Context) error {
	access, name, err := w.prepare(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	server, err := newWebServer(w.openWait)
	if err != nil {
		return err
	}
	defer server.Close()
	fmt.Fprintf(w.out, "The page for %s:\n  %s\nIt works once, on this computer, within %s. Closing it ends the session.\n",
		sessionTerminalText(access.peer.Name, 64), server.URL(), webWait(w.openWait))
	tidy := func() {}
	if w.open == nil {
		fmt.Fprintln(w.out, "Open it in your browser.")
	} else if tidy, err = w.open(server.URL()); err != nil {
		fmt.Fprintln(w.out, "No browser could be opened. Open the address yourself.")
	} else {
		fmt.Fprintln(w.out, "It is opening in your browser. If it does not, open the address yourself.")
	}
	conn, err := server.wait(ctx)
	tidy()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	text, failed := w.show(ctx, conn, access, name, server.again)
	if failed {
		return errors.New(text)
	}
	if text != "" {
		fmt.Fprintln(w.out, text)
	}
	return nil
}

func webWait(d time.Duration) string {
	if d == time.Minute {
		return "a minute"
	}
	return d.String()
}

// show runs the session on the page. text is why it ended, as the page and the
// terminal say it; "" when the person closed or ended the page.
func (w *webRun) show(ctx context.Context, conn *websocket.Conn, access *cliSessionAuthorization, name string, again <-chan struct{}) (text string, failed bool) {
	peer := sessionTerminalText(access.peer.Name, 64)
	bridge := newWebBridge(conn, func() bool { return !access.denied.Load() }, w.silent)
	// The connection closes with the context it was dialed under. It has to
	// outlast ctx by the last release, so it gets one of its own.
	dialing, hangUp := context.WithCancel(context.WithoutCancel(ctx))
	var mux *session.Mux
	var dialed chan viewDialResult // until its result was read
	defer func() {
		bridge.close(text)
		if dialed != nil {
			hangUp()
			mux = (<-dialed).mux
		} else if mux != nil {
			time.Sleep(webFlush)
		}
		if mux != nil {
			mux.Close()
		}
		hangUp()
		bridge.join()
	}()

	hello := session.Hello{ControlV1: true}
	select {
	case decodes := <-bridge.hello:
		// The page answered before anybody is asked, so a browser that cannot
		// show video costs the person there no second question.
		if decodes && !w.noVideo {
			hello.Codecs = []string{"h264"}
		}
	case <-time.After(webHelloWait):
		return "The page did not start. Run the command again.", true
	case <-ctx.Done():
		return webStopped, false
	case <-again:
		return webUsedTwice, true
	case <-bridge.over:
		return w.pageEnded(bridge.why, peer)
	}
	bridge.tell(map[string]any{"t": "asking", "peer": peer})
	access.hello = &hello
	dialed = make(chan viewDialResult, 1)
	go func(result chan<- viewDialResult) {
		m, err := w.dial(dialing, access, name)
		result <- viewDialResult{m, err}
	}(dialed)

	var closed <-chan struct{}
	var late <-chan time.Time
	first := bridge.first
	for {
		select {
		case <-ctx.Done():
			return webStopped, false
		case <-again:
			return webUsedTwice, true
		case <-bridge.over:
			return w.pageEnded(bridge.why, peer)
		case r := <-dialed:
			dialed, mux = nil, r.mux
			if ctx.Err() != nil {
				return webStopped, false
			}
			if r.err != nil || mux == nil {
				return webDialEnding(r.err, access.denied.Load(), peer), true
			}
			closed, late = mux.Closed(), time.After(w.firstScreen)
			bridge.tell(map[string]any{"t": "joined", "peer": peer})
			bridge.attach(mux)
		case <-first:
			first, late = nil, nil
		case <-late:
			if bridge.sentVideo() {
				return w.pageEnded(errWebNoDecode, peer)
			}
			return fmt.Sprintf("No picture came from %s, so the session was ended.", peer), true
		case <-closed:
			switch {
			case access.denied.Load():
				return webDenied(peer), true
			case mux.PeerEnded():
				return peer + " ended the session.", false
			}
			return webLost(peer), true
		}
	}
}

const webStopped = "Mnet was stopped on this computer, so the session is over."

// webUsedTwice: only one page was meant to have the address, and it is not
// known which of the two this one is.
const webUsedTwice = "The page's address was opened a second time, so the session was ended. If that was not you, someone else may have seen the address. Run the command again."

func webLost(peer string) string {
	return "The connection to " + peer + " was lost. Run the command again to go on."
}

func webDenied(peer string) string {
	return "This computer may no longer view " + peer + ", or could not check that it may. The session is over."
}

// pageEnded is how the session ended when the page did.
func (w *webRun) pageEnded(why error, peer string) (text string, failed bool) {
	switch {
	case errors.Is(why, errWebNoDecode):
		return "This browser cannot show the video from " + peer + ". To see pictures instead, run: mnet session web " + sessionTerminalText(w.selector, 64) + " --no-video", true
	case errors.Is(why, errWebStuck):
		return webLost(peer), true
	case errors.Is(why, errWebProtocol):
		return "The page stopped working. Run the command again.", true
	}
	return "", false
}

// webDialEnding is why there is no session, for the person.
func webDialEnding(err error, denied bool, peer string) string {
	var refused *session.RefusedError
	var op *net.OpError
	switch {
	case errors.As(err, &refused):
		if reason := sessionTerminalText(refused.Reason, 200); reason != "" {
			return peer + " said no: " + reason
		}
		return peer + " said no."
	case denied || errors.Is(err, errCLISessionIdentity):
		return webDenied(peer)
	case errors.As(err, &op) && op.Op == "dial":
		if connectionRefused(err) {
			return peer + " is not sharing its screen. Start sharing there, then run the command again."
		}
		return peer + " could not be reached. Check that it is on and connected to Mnet."
	case errors.As(err, &op) && op.Timeout():
		return "Nobody answered at " + peer + "."
	}
	return peer + " did not answer, or ended the connection first."
}

// connectionRefused tells a device where nothing listens from one that is off.
func connectionRefused(err error) bool {
	const windowsRefused = syscall.Errno(10061) // WSAECONNREFUSED
	return errors.Is(err, syscall.ECONNREFUSED) || runtime.GOOS == "windows" && errors.Is(err, windowsRefused)
}
