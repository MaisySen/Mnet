//go:build linux

package main

// This process owner is restricted to the explicit attended engineering mode.
// It covers coordinator loss while this local injector and X server survive,
// never general process-death, physical ownership or OS-wide isolation.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"fintex.au/mnet/internal/desk"
	"fintex.au/mnet/internal/ffvideo"
	"fintex.au/mnet/internal/session"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

const attendedProcessArg = "--mnet-private-attended-input-v1"
const attendedProcessLease = 2 * time.Second

type attendedProcessCommand struct {
	DeskInput *desk.Input `json:",omitempty"`
	Keyboard  string      `json:",omitempty"`
	Kind      string
	ID        uint64
	Event     session.InputEvent
	// The size of the video the event's position is in, 0 by 0 for pictures.
	VideoW, VideoH int `json:",omitempty"`
}
type attendedProcessReply struct {
	Kind string
	ID   uint64
	OK   bool
	// Refused goes with OK false, and means what inputRefused does: the
	// process goes on. Any other refusal ends it.
	Refused       bool `json:",omitempty"`
	Width, Height int  // of the screen, with "ready"
	// What the process holds: after an event, and with "holding", which goes
	// before each press. The X server keeps it if the process dies.
	Buttons, Keys []byte `json:",omitempty"`
}

// errPreheld refuses a button that someone at the computer holds, and the
// release that belongs to a press refused for that.
const errPreheld = inputRefused("a button that is not this injector's to press or release")

// Only fixed inherited descriptors cross this boundary. No TCP/socket path,
// environment-selected executable, remote peer label or shell is involved.
func runAttendedProcess(in io.Reader, out io.Writer, lease time.Duration) (result error) {
	if lease <= 0 {
		return errors.New("invalid local input lease")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	owner, err := claimAttendedInjectorOwner(cancel)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, owner.Close()) }()
	backend, err := newAttendedX11Injector()
	if err != nil {
		return errors.New("local input unavailable")
	}
	input := backend.(*attendedX11Injector)
	// Release only this injector's own ledger, never global pressed-state sweep.
	// A release that fails is a failure however the process came to its end.
	defer func() { result = errors.Join(result, input.Close()) }()
	commands := make(chan attendedProcessCommand, 1)
	pulse := make(chan struct{}, 1)
	go func() {
		defer cancel()
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 1024), 32768)
		for scanner.Scan() {
			var c attendedProcessCommand
			if json.Unmarshal(scanner.Bytes(), &c) != nil {
				return
			}
			switch c.Kind {
			case "pulse":
				select {
				case pulse <- struct{}{}:
				default:
				}
			case "input", "release":
				if c.ID == 0 || c.DeskInput != nil || c.Keyboard != "" {
					return
				}
				select {
				case commands <- c:
				case <-ctx.Done():
					return
				default:
					return
				}
			default:
				return
			}
		}
	}()
	go func() {
		timer := time.NewTimer(lease)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-pulse:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(lease)
			case <-timer.C:
				cancel()
				return
			}
		}
	}()
	encoder := json.NewEncoder(out)
	if encoder.Encode(attendedProcessReply{Kind: "ready", OK: true, Width: input.host.w, Height: input.host.h}) != nil {
		return errors.New("local input reply unavailable")
	}
	input.host.tell = func(buttons, keys []byte) error {
		if encoder.Encode(attendedProcessReply{Kind: "holding", Buttons: buttons, Keys: keys}) != nil {
			return errAttendedInputRetired // nobody is there to read it
		}
		return nil
	}
	var last uint64
	for {
		select {
		case <-ctx.Done():
			return nil
		case command := <-commands:
			if command.ID <= last {
				return errors.New("retired local input request")
			}
			last = command.ID
			if command.VideoW != 0 || command.VideoH != 0 {
				// The same check as CheckCaptureGeometry's: the video must be one
				// of this injector's own screen.
				if w, h := ffvideo.VideoSize(input.host.w, input.host.h); command.VideoW != w || command.VideoH != h {
					return errors.New("attended input/video geometry differs")
				}
			}
			input.host.SetVideoSize(func() (int, int) { return command.VideoW, command.VideoH })
			live := func() bool { return ctx.Err() == nil }
			ev := command.Event
			if command.Kind == "release" {
				err = input.host.ReleaseAll()
			} else if ev.Kind == "pointer" && (ev.Action == "down" || ev.Action == "click" || ev.Action == "up") {
				button := buttonCode(ev.Button)
				// A release without a recorded press is never used to fix guessed state.
				if ev.Action == "up" && !input.host.pressed[button] {
					err = errPreheld
				} else if ev.Action != "up" {
					p, e := xproto.QueryPointer(input.host.conn, input.host.root).Reply()
					if e != nil {
						err = errors.New("attended pointer state unavailable")
					} else if p.Mask&(uint16(1)<<uint(button+7)) != 0 {
						err = errPreheld
					} else {
						err = nil
					}
				} else {
					err = nil
				}
			} else {
				err = nil
			}
			if err == nil && command.Kind == "input" {
				err = input.InjectAuthorized(ev, live)
			}
			if errors.Is(err, errAttendedInputRetired) {
				return nil // the owner went in the middle of it, which is no failure
			}
			ok := err == nil
			// A press outside the picture was made for another screen than this
			// process sees.
			refused := errors.Is(err, session.ErrInputRefused) && !errors.Is(err, errOutsideFrame)
			if encoder.Encode(attendedProcessReply{Kind: "input", ID: command.ID, OK: ok, Refused: refused, Buttons: input.host.heldButtons(), Keys: input.host.keys}) != nil {
				return errors.New("local input reply unavailable")
			}
			if !ok && !refused {
				return errors.New("local input refused")
			}
		}
	}
}

func maybeRunAttendedProcess() bool {
	if len(os.Args) != 2 || (os.Args[1] != attendedProcessArg && os.Args[1] != deskProcessArg) {
		return false
	}
	in := os.NewFile(3, "attended-input")
	out := os.NewFile(4, "attended-reply")
	if in == nil || out == nil {
		os.Exit(2)
	}
	var err error
	if os.Args[1] == deskProcessArg {
		err = runDeskProcess(in, out, attendedProcessLease)
	} else {
		err = runAttendedProcess(in, out, attendedProcessLease)
	}
	_ = in.Close()
	_ = out.Close()
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
	return true
}

type attendedProcessInjector struct {
	width, height int
	videoSize     func() (int, int) // nil without video; under eventMu
	writer        *os.File
	replies       chan attendedProcessReply
	exit          chan struct{}
	cmd           *exec.Cmd
	writeMu       sync.Mutex
	eventMu       sync.Mutex
	closeOnce     sync.Once
	terminal      chan struct{}
	id            uint64
	err           error
	display       string // the X server's
}

func newAttendedProcessInjector(command *exec.Cmd) (*attendedProcessInjector, error) {
	return newInputProcessWithInit(command, nil)
}
func newInputProcessWithInit(command *exec.Cmd, initial *attendedProcessCommand) (*attendedProcessInjector, error) {
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		inRead.Close()
		inWrite.Close()
		return nil, err
	}
	command.ExtraFiles = []*os.File{inRead, outWrite}
	command.Stderr = io.Discard
	if err = command.Start(); err != nil {
		inRead.Close()
		inWrite.Close()
		outRead.Close()
		outWrite.Close()
		return nil, err
	}
	inRead.Close()
	outWrite.Close()
	p := &attendedProcessInjector{writer: inWrite, replies: make(chan attendedProcessReply, 2), exit: make(chan struct{}), terminal: make(chan struct{}), cmd: command, display: os.Getenv("DISPLAY")}
	var holding attendedProcessReply // by its last word; for others once read is closed
	gone, read := make(chan struct{}), make(chan struct{})
	go func() {
		p.err = command.Wait()
		close(gone)
		<-read
		if p.err != nil {
			p.err = errors.Join(p.err, liftHeldByDead(p.display, holding.Buttons, holding.Keys))
		}
		close(p.exit)
		p.retire()
	}()
	go func() {
		defer close(read)
		defer outRead.Close()
		scanner := bufio.NewScanner(outRead)
		scanner.Buffer(make([]byte, 256), 1024)
		for scanner.Scan() {
			var r attendedProcessReply
			if json.Unmarshal(scanner.Bytes(), &r) != nil {
				return
			}
			if holding = r; r.Kind == "holding" {
				continue
			}
			select {
			case p.replies <- r:
			case <-gone:
			}
		}
	}()
	if initial != nil {
		if err := p.send(*initial); err != nil {
			p.Close()
			return nil, errors.New("local input initialization failed")
		}
	}
	select {
	case r := <-p.replies:
		p.width, p.height = r.Width, r.Height
		if r.Kind != "ready" || !r.OK || r.Width <= 0 || r.Height <= 0 {
			p.Close()
			return nil, errors.New("local injector not ready")
		}
	case <-p.exit:
		p.Close()
		return nil, errors.New("local injector exited before ready")
	case <-time.After(2 * time.Second):
		p.Close()
		return nil, errors.New("local injector readiness timed out")
	}
	go func() {
		timer := time.NewTicker(500 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-p.terminal:
				return
			case <-p.exit:
				return
			case <-timer.C:
				if p.send(attendedProcessCommand{Kind: "pulse"}) != nil {
					p.retire()
					return
				}
			}
		}
	}()
	return p, nil
}

// liftHeldByDead lets go of what an input process held that died before it
// could do so itself. The X server keeps that down for ever.
func liftHeldByDead(display string, buttons, keys []byte) error {
	if len(buttons)+len(keys) == 0 {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		c, err := xgb.NewConnDisplay(display)
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		x := &x11Host{root: xproto.Setup(c).DefaultScreen(c).Root, keys: keys}
		for _, btn := range buttons {
			x.pressed[btn] = true
		}
		done <- errors.Join(xtest.Init(c), x.releaseOver(c))
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second): // a server that stands still ends nothing here
		return errors.New("input of a dead process not let go")
	}
}

func (p *attendedProcessInjector) send(c attendedProcessCommand) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	select {
	case <-p.terminal:
		return errors.New("local input retired")
	default:
	}
	if err := p.writer.SetWriteDeadline(time.Now().Add(250 * time.Millisecond)); err != nil {
		return err
	}
	return json.NewEncoder(p.writer).Encode(c)
}
func (p *attendedProcessInjector) retire() {
	p.closeOnce.Do(func() { close(p.terminal); _ = p.writer.Close() })
}
func (p *attendedProcessInjector) Close() error {
	p.retire()
	select {
	case <-p.exit:
		return p.err
	case <-time.After(3 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.exit
		return errors.New("local injector did not confirm release")
	}
}
func (p *attendedProcessInjector) Inject(session.InputEvent) error {
	return errors.New("attended input requires exact authorization")
}
func (p *attendedProcessInjector) InjectAuthorized(ev session.InputEvent, live func() bool) error {
	p.eventMu.Lock()
	defer p.eventMu.Unlock()
	if len(ev.Text) > 4096 {
		return inputRefused("local text command too large")
	}
	if live == nil || !live() {
		p.retire()
		return errAttendedInputRetired
	}
	return p.commandLocked(attendedProcessCommand{Kind: "input", Event: ev}, live)
}

// ReleaseAll has the child let go of what it holds, where the mouse is.
func (p *attendedProcessInjector) ReleaseAll() error {
	p.eventMu.Lock()
	defer p.eventMu.Unlock()
	return p.commandLocked(attendedProcessCommand{Kind: "release"}, func() bool { return true })
}

func (p *attendedProcessInjector) commandLocked(c attendedProcessCommand, live func() bool) error {
	if p.videoSize != nil {
		c.VideoW, c.VideoH = p.videoSize()
	}
	p.id++
	c.ID = p.id
	if p.send(c) != nil {
		p.retire()
		return errors.New("local input command failed")
	}
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	// A long text takes the child several exchanges with the X server for
	// each character.
	timeout := time.NewTimer(2*time.Second + time.Duration(len(c.Event.Text))*5*time.Millisecond)
	defer timeout.Stop()
	for {
		select {
		case r := <-p.replies:
			if r.Kind == "input" && r.ID == p.id && r.Refused {
				return inputRefused("local input refused")
			}
			if r.Kind != "input" || r.ID != p.id || !r.OK {
				p.retire()
				return errors.New("local input refused or retired")
			}
			return nil
		case <-tick.C:
			if !live() {
				p.retire()
				return errAttendedInputRetired
			}
		case <-p.exit:
			return errors.New("local input process exited")
		case <-p.terminal:
			return errors.New("local input process retired")
		case <-timeout.C:
			p.retire()
			return errors.New("local input command timed out")
		}
	}
}

// SetVideoSize has every event go with the size of the video its viewer sees.
func (p *attendedProcessInjector) SetVideoSize(size func() (int, int)) {
	p.eventMu.Lock()
	defer p.eventMu.Unlock()
	p.videoSize = size
}

func (p *attendedProcessInjector) CheckCaptureGeometry(width, height int) error {
	if width != p.width || height != p.height {
		return errors.New("attended input/capture geometry differs")
	}
	return nil
}
func startAttendedProcessInjector() (session.Injector, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, errors.New("local injector executable unavailable")
	}
	return startAttendedProcessCommand(exec.Command(executable, attendedProcessArg))
}

func (p *attendedProcessInjector) Stopped() <-chan struct{} { return p.terminal }

func startAttendedProcessCommand(command *exec.Cmd) (session.Injector, error) {
	process, err := newAttendedProcessInjector(command)
	if err != nil {
		return nil, err
	}
	return process, nil
}
