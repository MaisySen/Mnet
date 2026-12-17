package mobile

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"testing"
	"time"

	"fintex.au/mnet/internal/session"
)

// noisy is a screen whose picture takes many packets.
func noisy(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 900, 900))
	rnd := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(rnd.Uint32())
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Access taken away at the device while Multies cannot be told: the viewer's
// own map stays as it is, so it learns of the end from the host alone, whose
// filter takes nothing more from it.
func TestTheViewerLearnsAtOnceThatItWasShutOut(t *testing.T) {
	for _, c := range []struct {
		name          string
		direct, heavy bool
		pause         time.Duration
		inMulties     bool // both maps change
	}{
		{"relay, at once", false, false, 0, false},
		{"relay, at once, with large pictures", false, true, 0, false},
		{"relay, after 2 seconds", false, false, 2 * time.Second, false},
		{"relay, large pictures under way", false, true, 300 * time.Millisecond, false},
		{"direct, at once", true, false, 0, false},
		{"direct, at once, with large pictures", true, true, 0, false},
		{"direct, after 2 seconds", true, false, 2 * time.Second, false},
		{"relay, at once, in Multies", false, true, 0, true},
		{"direct, at once, in Multies", true, true, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newWorkspaceRigWith(t, c.direct)
			r.share("view")
			if c.direct {
				r.waitDirect()
			}
			if c.heavy {
				r.app.with(func() { r.app.still, r.app.moving = noisy(t), true })
			}
			r.multies.mu.Lock()
			r.multies.down = !c.inMulties
			r.multies.mu.Unlock()
			_, app, err := r.from(r.viewer, session.Hello{})
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(c.pause)
			began := time.Now()
			if c.inMulties {
				r.multies.change(rigHost, func(d *rigDevice) { d.Grants = d.Grants[:1] })
			} else if err := r.sharing.SetGrant("person", "usr_sam", "none"); err != nil {
				t.Fatal(err)
			}
			r.eventually("the host goes on", time.Second, func() bool { return r.app.count(&r.app.ends) == 1 })
			host := time.Since(began)
			select {
			case <-app.closed:
				t.Logf("host %s, viewer %s", host.Round(time.Millisecond), time.Since(began).Round(time.Millisecond))
			case <-time.After(5 * time.Second):
				t.Fatalf("the viewer has heard nothing for 5 s (host ended after %s)", host.Round(time.Millisecond))
			}
			if took := time.Since(began); took > 2*time.Second {
				t.Fatalf("the viewer heard after %s", took)
			}
		})
	}
}
