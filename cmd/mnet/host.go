package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/deskhost"
	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/session"
)

// mnet session host shares this computer's screen, and its mouse and keyboard
// when the person here allows that too, from their signed-in session. The
// daemon runs as a service, which has no desktop. This file is the part that
// needs no particular system; host_windows.go has the screen, the dialogs and
// the check that the local API really is the daemon's.

const hostUsage = "usage: mnet session host [--allow-unverified-daemon] (Windows only)"

const (
	// hostEvery is how often the daemon is asked how viewers are reached,
	// and an idle host looks whether the screen changed size.
	hostEvery = 2 * time.Second
	// hostRetryFirst is the wait after a failure, doubled up to hostRetryMost.
	// hostGiveUp failures in a row end the command; one after hostWorked of
	// hosting is the first of a new row.
	hostRetryFirst = time.Second
	hostRetryMost  = 30 * time.Second
	hostGiveUp     = 8
	hostWorked     = time.Minute
	// hostAddressEvery is the wait while the system does not have the mesh
	// address ready, which is no failure for up to hostAddressMost.
	hostAddressEvery = 250 * time.Millisecond
	hostAddressMost  = 15 * time.Second
	// hostSettle is the wait after the screen changed size.
	hostSettle = 250 * time.Millisecond
	// hostStopWait bounds the wait for hosting to end once it was told to.
	// The encoder may take 12 s; what the viewer holds is let go before that.
	hostStopWait = 15 * time.Second
)

type hostOptions struct {
	// allowUnverified takes whatever program answers as the local API for
	// the daemon.
	allowUnverified bool
}

func parseHostOptions(args []string) (hostOptions, error) {
	var o hostOptions
	for _, a := range args {
		if a != "--allow-unverified-daemon" || o.allowUnverified {
			return hostOptions{}, errors.New(hostUsage)
		}
		o.allowUnverified = true
	}
	return o, nil
}

// hostVerify is the check that the local API really is the daemon's, or nil
// when the options turn it off, which it warns of.
func hostVerify(o hostOptions, check func(net.Conn) error, warn io.Writer) func(net.Conn) error {
	if o.allowUnverified {
		fmt.Fprintln(warn, "WARNING: --allow-unverified-daemon: whichever program answers as Mnet's local API on this computer decides who counts as an approved device. Use this for engineering runs only.")
		return nil
	}
	return check
}

// hostStop is what tells the command to stop: Ctrl+C, the closing of the
// console, or a call of stop. notify is signal.NotifyContext. release gives
// the console's events back to the system, which then ends the program at
// once: only for when hosting is over.
func hostStop(notify func(context.Context, ...os.Signal) (context.Context, context.CancelFunc)) (ctx context.Context, stop, release context.CancelFunc) {
	told, release := notify(context.Background(), os.Interrupt, syscall.SIGTERM)
	ctx, stop = context.WithCancel(told)
	return ctx, stop, release
}

func sessionHost(args []string) {
	o, err := parseHostOptions(args)
	must(err)
	must(runSessionHost(o))
}

// softwareEncoder is ffvideo's last resort, which uses the processor.
const softwareEncoder = "libx264"

// hostEncoder makes the encoder and says its name. prefer is the hardware one
// that worked last time, to try first. Trying encoders and the encoder itself
// end with ctx.
type hostEncoder func(ctx context.Context, prefer string) (src *ffvideo.Source, name string, err error)

// hostDevices are the screen and input of one run of deskhost.Serve, which
// closes them.
type hostDevices struct {
	capturer session.Capturer
	injector session.Injector
	video    hostEncoder // nil for none
	// check reports, without taking a picture, that the screen is no longer
	// the one these were made for.
	check func() error
}

func (d hostDevices) close() {
	for _, v := range []any{d.injector, d.capturer} {
		if c, ok := v.(io.Closer); ok {
			c.Close()
		}
	}
}

// host is the command, with what the system provides as fields.
type host struct {
	api      *hostAPI
	out      *hostOutput
	approver *hostApprover
	controls *hostControls
	paths    *hostPaths

	devices func() (hostDevices, error)
	serve   func(context.Context, deskhost.Options) error
	// canListen tries the mesh address before devices are made, which can take
	// longer than the address needs to be ready.
	canListen func(meshIP string) error
	// listenTrouble says what is wrong when the mesh address cannot be
	// listened on and trying again is no use, "" for any other error.
	listenTrouble func(error) string
	// addressNotReady is an error of listening on an address that the system
	// is still setting up, as Windows does for some seconds.
	addressNotReady func(error) bool
	// screenChanged asks for new devices, and secureDesktop is what a capture
	// gives while the secure desktop is in front.
	screenChanged, secureDesktop error

	now      func() time.Time
	sleep    func(context.Context, time.Duration) bool
	every    time.Duration
	stopWait time.Duration

	rests     *deskhost.Rests // the waits after a no, for as long as the command runs
	encoder   string          // the hardware encoder that worked last
	videoNote string          // the last thing said about video
}

func newHost(api *hostAPI, out *hostOutput, box questionBox) *host {
	h := &host{api: api, out: out, paths: &hostPaths{}, serve: deskhost.Serve, canListen: deskhost.CanListen, rests: deskhost.NewRests(),
		addressNotReady: func(error) bool { return false },
		now:             time.Now, sleep: sessionConnectPause, every: hostEvery, stopWait: hostStopWait}
	h.controls = &hostControls{say: out.line}
	h.approver = &hostApprover{box: box, show: h.show}
	return h
}

// run hosts until ctx ends or q is typed. It returns after Serve has, so that
// whatever a viewer held down is let go before the program ends.
func (h *host) run(ctx context.Context, stdin io.Reader) error {
	defer h.out.flush(time.Second)
	// Also the check of the daemon, before this program does anything else.
	if _, err := h.meshStatus(ctx); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer h.approver.close()
	go h.readKeys(stdin, stop)
	done := make(chan error, 1)
	go func() { done <- h.loop(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	h.out.line("Stopping.")
	select {
	case err := <-done:
		return err
	case <-time.After(h.stopWait):
		return errors.New("sharing did not stop in time; a key or mouse button may still be held down: press and release it here")
	}
}

func (h *host) readKeys(stdin io.Reader, quit func()) {
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		h.controls.key(sc.Text(), quit)
	}
	h.out.line("No more keys can be read here. Ctrl+C, or closing this window, stops sharing.")
}

// meshStatus is the daemon's status while this computer is on the mesh.
func (h *host) meshStatus(ctx context.Context) (*daemon.Status, error) {
	st, err := h.api.status(ctx)
	if err != nil {
		return nil, err
	}
	if st.Status != "up" || st.IPv4 == "" || st.NodeName == "" {
		return nil, fmt.Errorf("this computer is not connected to its Mnet network (status: %s); see mnet status, and mnet up", sessionTerminalText(st.Status, 32))
	}
	return st, nil
}

// loop hosts again after what ends deskhost.Serve early, until ctx ends or it
// goes wrong too often.
func (h *host) loop(ctx context.Context) error {
	failures, wait, waiting := 0, hostRetryFirst, false
	var noAddress time.Time // since when, zero for not
	for {
		began := h.now()
		err := h.attempt(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if h.now().Sub(began) >= hostWorked {
			failures, wait = 0, hostRetryFirst // however it ended
		}
		if !h.addressNotReady(err) {
			noAddress = time.Time{}
		}
		switch {
		case errors.Is(err, h.screenChanged):
			h.out.line("The screen changed size: starting again. A viewer that was connected has to ask again.")
			if !h.sleep(ctx, hostSettle) {
				return nil
			}
			continue
		case errors.Is(err, h.secureDesktop):
			// No devices can be made at the lock screen. That passes.
			if !waiting {
				h.out.line("Waiting for this computer to be unlocked.")
			}
			waiting = true
			if !h.sleep(ctx, h.every) {
				return nil
			}
			continue
		case h.addressNotReady(err) && (noAddress.IsZero() || h.now().Sub(noAddress) < hostAddressMost):
			if noAddress.IsZero() {
				noAddress = h.now()
				h.out.line("Waiting for this computer's Mnet address to be ready.")
			}
			if !h.sleep(ctx, hostAddressEvery) {
				return nil
			}
			continue
		case h.listenTrouble(err) != "":
			return errors.New(h.listenTrouble(err))
		}
		waiting = false
		if failures++; failures >= hostGiveUp {
			return fmt.Errorf("sharing failed %d times in a row, giving up: %w", failures, err)
		}
		h.out.line(fmt.Sprintf("Sharing stopped: %v. Trying again in %s.", err, wait))
		if !h.sleep(ctx, wait) {
			return nil
		}
		wait = min(2*wait, hostRetryMost)
	}
}

var errMeshMoved = errors.New("this computer's place on the mesh changed, or mnetd stopped answering")

// attempt makes the devices and serves with them once. Its error is why that
// ended, never nil unless ctx did.
func (h *host) attempt(parent context.Context) error {
	st, err := h.meshStatus(parent)
	if err != nil {
		return err
	}
	h.paths.take(st, nil)
	if err := h.canListen(st.IPv4); err != nil {
		return err
	}
	dev, video, err := h.makeDevices(parent)
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancelCause(parent)
	watched := make(chan struct{})
	go func() { defer close(watched); h.watch(ctx, st, dev, stop) }()
	defer func() { stop(nil); <-watched }()
	err = h.serve(ctx, deskhost.Options{
		MeshIP: st.IPv4, NodeName: st.NodeName,
		Peers: h.api.peers, ConfirmedFor: h.api.confirmedFor, ScreenRate: h.paths.rate,
		Listening: func() {
			h.out.line(fmt.Sprintf("Ready: devices on your network can ask to see this screen, as %s (%s). You are asked about each one here.", sessionTerminalText(st.NodeName, 64), st.IPv4))
			h.out.line("Keep this window open. Type q and Enter, or press Ctrl+C, to stop sharing.")
		},
		Rests: h.rests, Started: h.controls.started,
		Capturer: dev.capturer, Injector: dev.injector, Video: video,
		Approver: h.approver, Log: h.out.log(), PauseErrors: []error{h.secureDesktop},
	})
	if err == nil {
		err = context.Cause(ctx)
	}
	if err == nil {
		err = errors.New("hosting ended by itself")
	}
	return err
}

// makeDevices does not wait for them once ctx ends: trying encoders can take
// half a minute.
func (h *host) makeDevices(ctx context.Context) (hostDevices, session.VideoSource, error) {
	type made struct {
		dev   hostDevices
		video session.VideoSource
		name  string
		note  string
		err   error
	}
	c, prefer := make(chan made, 1), h.encoder
	go func() {
		var m made
		if m.dev, m.err = h.devices(); m.err == nil && m.dev.video != nil {
			m.video, m.name, m.note = hostVideo(ctx, m.dev.video, prefer)
		}
		c <- m
	}()
	select {
	case m := <-c:
		// The software one is not kept: tried first it always works, and the
		// hardware that failed once would never be tried again.
		if m.name != "" && m.name != softwareEncoder {
			h.encoder = m.name
		}
		// Encoders that were cut short say nothing about ffmpeg.
		if m.note != "" && m.note != h.videoNote && ctx.Err() == nil {
			h.videoNote = m.note
			h.out.line(m.note)
		}
		return m.dev, m.video, m.err
	case <-ctx.Done():
		go func() {
			if m := <-c; m.err == nil {
				m.dev.close()
			}
		}()
		return hostDevices{}, nil, ctx.Err()
	}
}

// hostVideo is the encoder that source gives and its name, or nil, which must
// be the interface's own nil and not a nil *ffvideo.Source in it, and a line
// that says why.
func hostVideo(ctx context.Context, source hostEncoder, prefer string) (video session.VideoSource, name, note string) {
	src, name, err := source(ctx, prefer)
	switch {
	case err == nil && src != nil:
		return src, name, ""
	case err == nil || errors.Is(err, exec.ErrNotFound):
		return nil, "", "The screen goes as pictures. Installing ffmpeg gives smoother video."
	}
	return nil, "", "The screen goes as pictures: ffmpeg cannot make H.264 video here (" + sessionTerminalText(err.Error(), 300) + "). Installing an ffmpeg that can gives smoother video."
}

// watch asks the daemon, while one attempt hosts, how the viewers are
// reached, and ends the attempt when this computer's place on the mesh
// changes. While nobody is connected it also ends it when the screen changes
// size: the first capture would find that out only after a viewer was let in.
func (h *host) watch(ctx context.Context, on *daemon.Status, dev hostDevices, stop context.CancelCauseFunc) {
	tick := time.NewTicker(h.every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		h.paths.take(h.api.status(ctx))
		if ctx.Err() != nil {
			return
		}
		if h.paths.moved(on.IPv4, on.NodeName) {
			stop(errMeshMoved)
			return
		}
		if dev.check != nil && h.approver.idle() {
			if err := dev.check(); err != nil {
				stop(err)
				return
			}
		}
	}
}

const hostKeys = "  Type a letter, then Enter: r takes control back, e ends its session, q stops sharing."

// show says what state the host is in. It is deskhost's Tell, so it only
// queues lines.
func (h *host) show(state, viewer string) {
	name := "The viewer"
	if viewer != "" {
		name = `"` + viewer + `"`
	}
	switch state {
	case deskhost.StateAskingView:
		h.out.line("A device asks to see this screen: answer in the dialog. If you do not see it, look for Mnet in the taskbar.")
	case deskhost.StateViewing:
		h.out.line(name + " sees this screen and cannot use the mouse or keyboard.")
		h.out.line(hostKeys)
	case deskhost.StateAskingControl:
		h.out.line(name + " asks to use the mouse and keyboard: answer in the dialog. If you do not see it, look for Mnet in the taskbar.")
	case deskhost.StateControlling:
		h.out.line(name + " uses this computer's mouse and keyboard.")
		h.out.line(hostKeys)
	case deskhost.StateSecureDesktop:
		h.out.line("Windows shows its secure desktop or the lock screen. " + name + " does not see it and cannot use it.")
	case deskhost.StateSharing:
		h.out.line("The screen is shared again.")
	case deskhost.StateEnded:
		h.controls.ended()
		h.out.line("Nobody sees this screen now.")
	}
}

// connEnds are a connection's two addresses, this end first.
func connEnds(c net.Conn) (client, server addrPort) {
	return addrPortOf(c.LocalAddr()), addrPortOf(c.RemoteAddr())
}
