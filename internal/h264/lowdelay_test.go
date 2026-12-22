package h264

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// bitsOf writes fields as the standard names them: u(n) and ue(v).
type bitsOf struct{ bitWriter }

func (b *bitsOf) u(n int, vs ...uint) *bitsOf {
	for _, v := range vs {
		b.bits(v, n)
	}
	return b
}
func (b *bitsOf) e(vs ...uint) *bitsOf {
	for _, v := range vs {
		b.ue(v)
	}
	return b
}

// nal ends the fields the way every parameter set ends.
func (b *bitsOf) nal() []byte { return b.done() }

// upToVUI is a 1920x1080 parameter set as far as the flag that says whether
// VUI follows.
func upToVUI(profile uint, refs uint) *bitsOf {
	b := &bitsOf{}
	b.u(8, 0x67, profile, 0, 42).e(0)
	if profile == 100 {
		b.e(1, 0, 0).u(1, 0, 0)
	}
	return b.e(0, 0, 2).e(refs).u(1, 0).e(119, 67).u(1, 1, 1, 1).e(0, 0, 0, 4)
}

// noReorder is the end of a VUI that allows no picture to be held back.
func noReorder(b *bitsOf, refs uint) []byte { return b.u(1, 1, 1).e(2, 1, 16, 16, 0, refs).nal() }

func TestNoReorderAddsTheHint(t *testing.T) {
	hrd := func(b *bitsOf) { b.e(1).u(4, 1, 2).e(9, 9).u(1, 0).e(8, 8).u(1, 1).u(5, 23, 23, 23, 24) }
	// Everything that may stand before the hint, so that it lands behind it.
	full := func(restriction bool) *bitsOf {
		b := upToVUI(77, 3).u(1, 1)
		b.u(1, 1).u(8, 255).u(16, 40, 33)          // aspect ratio, spelled out
		b.u(1, 1, 0)                               // overscan
		b.u(1, 1).u(3, 5).u(1, 0, 1).u(8, 1, 1, 1) // colours
		b.u(1, 1).e(0, 0)                          // chroma position
		b.u(1, 1).u(32, 1, 120).u(1, 1)            // timing
		b.u(1, 1)
		hrd(b)
		b.u(1, 1)
		hrd(b)
		b.u(1, 0) // low delay
		b.u(1, 1) // picture structure
		return b
	}
	scaled := func() *bitsOf {
		b := &bitsOf{}
		b.u(8, 0x67, 100, 0, 42).e(0, 1, 0, 0).u(1, 0, 1)
		b.u(1, 1).e(16)       // the 1st list: next scale 8-8=0 after one entry
		b.u(1, 0, 0, 0, 0, 0) // the other 4x4 lists
		b.u(1, 1)
		for range 64 {
			b.e(0) // the 1st 8x8 list, every entry the same as before
		}
		return b.u(1, 0).e(0, 0, 2, 1).u(1, 0).e(119, 67).u(1, 1, 1, 0)
	}
	for _, c := range []struct {
		name     string
		in, want []byte
	}{
		{"no VUI", upToVUI(66, 1).u(1, 0).nal(), noReorder(upToVUI(66, 1).u(1, 1).u(1, 0, 0, 0, 0, 0, 0, 0, 0), 1)},
		{"no VUI, high profile", upToVUI(100, 2).u(1, 0).nal(), noReorder(upToVUI(100, 2).u(1, 1).u(1, 0, 0, 0, 0, 0, 0, 0, 0), 2)},
		{"VUI without it", full(false).u(1, 0).nal(), noReorder(full(false), 3)},
		{"VUI that allows reordering", full(true).u(1, 1, 1).e(0, 0, 10, 10, 2, 4).nal(), noReorder(full(true), 3)},
		{"scaling lists", scaled().u(1, 0).nal(), noReorder(scaled().u(1, 1).u(1, 0, 0, 0, 0, 0, 0, 0, 0), 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			unit := want(aud, c.in, pps, idr)
			before := bytes.Clone(unit)
			if got := NoReorder(unit); !bytes.Equal(got, want(aud, c.want, pps, idr)) {
				t.Fatalf("got  %x\nwant %x", got, want(aud, c.want, pps, idr))
			}
			if !bytes.Equal(unit, before) {
				t.Fatal("the unit that came in was changed")
			}
			// Three-byte start codes stay what they are.
			if got := NoReorder(stream(startCode3, c.in, pps, idr)); !bytes.Equal(got, stream(startCode3, c.want, pps, idr)) {
				t.Fatalf("with short start codes: %x", got)
			}
			// It is there now, so there is nothing left to do.
			done := want(c.want, pps, idr)
			if got := NoReorder(done); &got[0] != &done[0] {
				t.Fatal("written again")
			}
		})
	}
}

// The first three are what encoders on a computer write: they say it.
func TestNoReorderLeavesTheRestAlone(t *testing.T) {
	real := func(s string) []byte {
		sps, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return want(sps, pps, idr)
	}
	for name, u := range map[string][]byte{
		"x264":             real("6764002aacb403c0113f2e0220000003002000000f11e30654"),
		"Intel":            real("2764002aac2b403c0113f2e022000003000200000300f1d08000895400002255117bdf076870ca80"),
		"Windows":          real("6742c02a95a01e0089f961000003000100000300780da08846a0"),
		"no parameter set": want(aud, pFirst),
		"cut short":        want(nal(0x67, 100, 0, 42), pps, idr),
		"empty":            want(nal(0x67), idr),
		"unknown fields":   want(nal(0x67, 0x42, 0x00, 0x1f, 0, 0, 3, 0, 0, 3, 0, 0, 3), idr),
		"nothing":          nil,
	} {
		if got := NoReorder(u); !bytes.Equal(got, u) || len(u) > 0 && &got[0] != &u[0] {
			t.Errorf("%s: became %x", name, got)
		}
	}
}

func FuzzNoReorder(f *testing.F) {
	f.Add(want(upToVUI(100, 2).u(1, 0).nal(), pps, idr))
	f.Fuzz(func(t *testing.T, b []byte) {
		if got := NoReorder(b); len(got) > len(b)+64*(1+bytes.Count(b, startCode3)) {
			t.Fatalf("%d bytes became %d", len(b), len(got))
		}
	})
}
