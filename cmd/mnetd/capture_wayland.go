//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"fintex.au/mnet/internal/session"
)

// Wayland backend: grim captures the full desktop (wlroots
// compositors: Sway, Hyprland, Wayfire, River, KDE with the wlr
// protocol); ydotool injects input at the evdev level, which works on
// every Wayland compositor (needs the ydotoold socket). GNOME and
// others without the wlr-screencopy protocol use the portal backend
// (capture_portal_linux.go).

// grim and ydotool are separate programs the host waits on inside its capture
// and input loops. One that stops answering (a stalled compositor, a dead
// ydotoold socket) is killed after this long instead of holding the session.
var waylandToolTimeout = 10 * time.Second

// waylandTool prepares one bounded run of an external tool. A tool that
// leaves a child holding its output open is not waited on past a second more.
func waylandTool(ctx context.Context, limit time.Duration, name string, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd, cancel
}

// grimShot takes one bounded screenshot.
func grimShot() ([]byte, error) {
	cmd, cancel := waylandTool(context.Background(), waylandToolTimeout, "grim", "-t", "png", "-")
	defer cancel()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("grim: %w", err)
	}
	return out, nil
}

type waylandCapturer struct {
	w, h int
	last []byte
}

func newWaylandCapturer() (session.Capturer, error) {
	w, h, err := grimSize()
	if err != nil {
		return nil, err
	}
	return &waylandCapturer{w: w, h: h}, nil
}

// grimSize learns the desktop size from one grim capture's header.
func grimSize() (int, int, error) {
	out, err := grimShot()
	if err != nil {
		return 0, 0, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		return 0, 0, fmt.Errorf("grim output: %w", err)
	}
	return cfg.Width, cfg.Height, nil
}

// Geometry is the size of the frames Capture sends, like the other
// backends: the desktop capped on its long edge.
func (c *waylandCapturer) Geometry() (int, int) {
	scale := capScale(c.w, c.h)
	return c.w / scale, c.h / scale
}

// FrameScale is how far Capture downscales the desktop.
func (c *waylandCapturer) FrameScale() int { return capScale(c.w, c.h) }

func (c *waylandCapturer) Capture() ([]byte, bool, error) {
	out, err := grimShot()
	if err != nil {
		return nil, false, err
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, false, err
	}
	// Cap the long edge like the X11 backend.
	scale := capScale(c.w, c.h)
	var enc image.Image = img
	if scale > 1 {
		if rgba, ok := img.(*image.RGBA); ok {
			enc = downscale(rgba, scale)
		} else {
			enc = toRGBADownscale(img, scale)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, enc, &jpeg.Options{Quality: 70}); err != nil {
		return nil, false, err
	}
	changed := !bytes.Equal(buf.Bytes(), c.last)
	c.last = buf.Bytes()
	return buf.Bytes(), changed, nil
}

// toRGBADownscale handles non-RGBA sources by nearest-neighbor sampling.
func toRGBADownscale(src image.Image, factor int) *image.RGBA {
	b := src.Bounds()
	w := b.Dx() / factor
	h := b.Dy() / factor
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			out.Set(x, y, src.At(b.Min.X+x*factor, b.Min.Y+y*factor))
		}
	}
	return out
}

// waylandInjector drives ydotool. Coordinates arrive in capture-frame
// pixels (downscaled); ydotool talks absolute device pixels, so scale
// back up. Note ydotool's absolute moves use a virtual input device:
// compositors map it to the focused output, matching grim's capture.
type waylandInjector struct {
	stopOnce       sync.Once
	stop           chan struct{} // closed by Close: ends the tool an Inject is waiting on
	mu             sync.Mutex
	closed         bool
	held           [3]bool // left, right, middle: pressed by a viewer, not yet released
	scaleX, scaleY float64
	textMode       string
}

func newWaylandInjector() session.Injector {
	w, h, err := grimSize()
	if err != nil || w == 0 {
		return &waylandInjector{stop: make(chan struct{}), scaleX: 1, scaleY: 1}
	}
	scale := capScale(w, h)
	return &waylandInjector{stop: make(chan struct{}), scaleX: float64(scale), scaleY: float64(scale)}
}

// run waits for one tool for at most limit, or until Close.
func (i *waylandInjector) run(limit time.Duration, stdin string, name string, args ...string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-i.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	cmd, done := waylandTool(ctx, limit, name, args...)
	defer done()
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", name, err, out)
	}
	return nil
}

func (i *waylandInjector) ydotool(args ...string) error {
	return i.run(waylandToolTimeout, "", "ydotool", args...)
}

// SetFrameScale replaces the scale guessed from grim with the scale of the
// capturer this injector is paired with. Without grim (the portal capture
// path) there is no other way to learn it.
func (i *waylandInjector) SetFrameScale(scale int) {
	if scale < 1 {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.scaleX, i.scaleY = float64(scale), float64(scale)
}

// ydotool's click argument: the button in the low bits, then whether to
// press it, release it, or both.
const (
	ydotoolDown = 0x40
	ydotoolUp   = 0x80
)

func ydotoolClickCode(button, action int) string {
	return fmt.Sprintf("0x%02X", button|action)
}

func (i *waylandInjector) Inject(ev session.InputEvent) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return fmt.Errorf("injector closed")
	}
	x := int(float64(ev.X) * i.scaleX)
	y := int(float64(ev.Y) * i.scaleY)
	switch ev.Kind {
	case "pointer":
		switch ev.Action {
		case "move":
			return i.ydotool("mousemove", "--absolute", "-x", strconv.Itoa(x), "-y", strconv.Itoa(y))
		case "click", "down", "up":
			if err := i.ydotool("mousemove", "--absolute", "-x", strconv.Itoa(x), "-y", strconv.Itoa(y)); err != nil {
				return err
			}
			button := 0
			switch ev.Button {
			case "right":
				button = 1
			case "middle":
				button = 2
			}
			switch ev.Action {
			case "down":
				if err := i.ydotool("click", ydotoolClickCode(button, ydotoolDown)); err != nil {
					return err
				}
				i.held[button] = true
				return nil
			case "up":
				if err := i.ydotool("click", ydotoolClickCode(button, ydotoolUp)); err != nil {
					return err
				}
				i.held[button] = false
				return nil
			}
			return i.ydotool("click", ydotoolClickCode(button, ydotoolDown|ydotoolUp))
		case "scroll":
			btn := "0xC5" // down
			if ev.DY < 0 {
				btn = "0xC4" // up
			}
			return i.ydotool("click", btn)
		}
	case "key":
		if ev.Text != "" {
			return i.TypeText(ev.Text)
		}
	}
	return nil
}

// Close rejects further input and releases the buttons this injector left
// down, so a viewer's unfinished press does not outlive its session. It ends
// the tool a running Inject is waiting on rather than queueing behind it,
// and is safe for repeated host Stop calls.
func (i *waylandInjector) Close() error {
	i.stopOnce.Do(func() { close(i.stop) })
	i.mu.Lock()
	defer i.mu.Unlock()
	i.closed = true
	var failed error
	for button, down := range i.held {
		if !down {
			continue
		}
		// The injector's own stop signal is already set, so this release
		// runs on its own bounded wait.
		cmd, done := waylandTool(context.Background(), waylandToolTimeout, "ydotool", "click", ydotoolClickCode(button, ydotoolUp))
		if out, err := cmd.CombinedOutput(); err != nil {
			failed = errors.Join(failed, fmt.Errorf("ydotool: %v: %s", err, out))
		}
		done()
		i.held[button] = false
	}
	return failed
}
