package h264

import (
	"bytes"
	"math/bits"
)

// NoReorder returns unit with parameter sets that say no picture is ever
// shown after a later one. Many encoders leave that out, phones' above all. A
// decoder then has to expect reordering and holds several pictures back,
// Chrome's hardware decoders for one: the screen is seen late, and the last
// change on a still screen is not seen at all. Mnet's hosts never reorder,
// since units go out with no times of their own.
//
// A unit that says it already, has no parameter set or has one this does not
// understand comes back as it is.
func NoReorder(unit []byte) []byte {
	var out []byte
	copied := 0
	for at := 0; ; {
		i := bytes.Index(unit[at:], startCode3)
		if i < 0 {
			break
		}
		start := at + i + 3
		end := len(unit)
		if j := bytes.Index(unit[start:], startCode3); j >= 0 {
			end = start + j
		}
		at = end
		if start == end {
			continue
		}
		switch unit[start] & 0x1f {
		case nalSlice, nalIDR:
			at = len(unit) // no parameter set comes after the picture begins
			continue
		case nalSPS:
		default:
			continue
		}
		for end > start && unit[end-1] == 0 { // of the next start code
			end--
		}
		if sps, ok := spsNoReorder(unit[start:end]); ok {
			out = append(append(out, unit[copied:start]...), sps...)
			copied = end
		}
	}
	if copied == 0 {
		return unit
	}
	return append(out, unit[copied:]...)
}

// spsNoReorder rewrites one SPS. ok is false when there is nothing to do.
func spsNoReorder(sps []byte) (out []byte, ok bool) {
	r := &bitReader{b: bytes.ReplaceAll(sps, []byte{0, 0, 3}, []byte{0, 0})}
	r.bits(8)
	profile := r.bits(8)
	r.bits(16) // constraints and level
	r.ue()     // id
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		lists := 8
		if r.ue() == 3 { // 4:4:4
			r.bits(1)
			lists = 12
		}
		r.ue()    // luma bit depth
		r.ue()    // chroma bit depth
		r.bits(1) // transform bypass
		if r.bits(1) == 1 {
			for i := range lists {
				if r.bits(1) == 1 {
					r.scalingList(i)
				}
			}
		}
	}
	r.ue() // frame number length
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		r.bits(1)
		r.ue()
		r.ue()
		for n := r.ue(); n > 0 && !r.bad; n-- {
			r.ue()
		}
	}
	refs := r.ue()
	r.bits(1) // gaps in frame numbers
	r.ue()    // width
	r.ue()    // height
	if r.bits(1) == 0 {
		r.bits(1) // fields or frames
	}
	r.bits(1) // direct inference
	if r.bits(1) == 1 {
		for range 4 {
			r.ue() // cropping
		}
	}
	vuiAt := r.at
	vui := r.bits(1) == 1
	if vui {
		if r.bits(1) == 1 && r.bits(8) == 255 { // aspect ratio
			r.bits(32)
		}
		if r.bits(1) == 1 {
			r.bits(1) // overscan
		}
		if r.bits(1) == 1 {
			r.bits(4) // video format and range
			if r.bits(1) == 1 {
				r.bits(24) // colours
			}
		}
		if r.bits(1) == 1 { // chroma position
			r.ue()
			r.ue()
		}
		if r.bits(1) == 1 { // timing
			r.bits(32)
			r.bits(32)
			r.bits(1)
		}
		nal := r.bits(1) == 1
		if nal {
			r.hrd()
		}
		vcl := r.bits(1) == 1
		if vcl {
			r.hrd()
		}
		if nal || vcl {
			r.bits(1) // low delay
		}
		r.bits(1) // picture structure
	}
	hintAt := r.at
	if vui && r.bits(1) == 1 {
		r.bits(1) // vectors over the edge
		for range 4 {
			r.ue()
		}
		if r.ue() == 0 && !r.bad {
			return nil, false
		}
	}
	if r.bad || refs > 16 {
		return nil, false
	}

	w := &bitWriter{}
	if vui {
		w.copy(r.b, hintAt)
	} else {
		w.copy(r.b, vuiAt)
		w.bits(1, 1)
		w.bits(0, 8) // none of the fields before the hint
	}
	w.bits(3, 2) // the hint is here; vectors may go over the edge
	w.ue(2)      // the standard's own defaults for what is not said:
	w.ue(1)      // bytes in a picture, bits in a macroblock,
	w.ue(16)     // and the length of vectors
	w.ue(16)
	w.ue(0)    // pictures that are shown after a later one
	w.ue(refs) // pictures a decoder keeps
	return w.done(), true
}

// bitReader reads the fields of a parameter set. Past the end it is bad and
// gives zeros.
type bitReader struct {
	b   []byte
	at  int // in bits
	bad bool
}

func (r *bitReader) bits(n int) (v uint) {
	for ; n > 0; n-- {
		if r.at >= 8*len(r.b) {
			r.bad = true
			return 0
		}
		v = v<<1 | uint(r.b[r.at/8]>>(7-r.at%8)&1)
		r.at++
	}
	return v
}

func (r *bitReader) ue() uint {
	zeros := 0
	for r.bits(1) == 0 {
		if zeros++; r.bad || zeros > 31 {
			r.bad = true
			return 0
		}
	}
	return 1<<zeros - 1 + r.bits(zeros)
}

func (r *bitReader) scalingList(i int) {
	size := 16
	if i >= 6 {
		size = 64
	}
	last := 8
	for range size {
		k := int(r.ue())
		if k%2 == 1 { // signed: 1, -1, 2, -2
			k = (k + 1) / 2
		} else {
			k = -k / 2
		}
		if last = (last + k + 256) % 256; last == 0 || r.bad {
			return
		}
	}
}

func (r *bitReader) hrd() {
	n := r.ue() + 1
	r.bits(8)
	for ; n > 0 && !r.bad; n-- {
		r.ue()
		r.ue()
		r.bits(1)
	}
	r.bits(20)
}

type bitWriter struct {
	b []byte
	n int // bits
}

func (w *bitWriter) bits(v uint, n int) {
	for n--; n >= 0; n-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>n&1) << (7 - w.n%8)
		w.n++
	}
}

func (w *bitWriter) ue(v uint) {
	n := bits.Len(v + 1)
	w.bits(0, n-1)
	w.bits(v+1, n)
}

func (w *bitWriter) copy(b []byte, n int) {
	r := &bitReader{b: b}
	for range n {
		w.bits(r.bits(1), 1)
	}
}

// done ends the parameter set and keeps start codes out of it.
func (w *bitWriter) done() []byte {
	w.bits(1, 1)
	var out []byte
	zeros := 0
	for _, x := range w.b {
		if zeros == 2 && x <= 3 {
			out, zeros = append(out, 3), 0
		}
		if out = append(out, x); x == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}
