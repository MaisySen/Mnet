package h264

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

var sc4 = []byte{0, 0, 0, 1}

func nal(typ byte, body ...byte) []byte {
	return append([]byte{typ}, body...)
}

// stream joins NALs with the given start code.
func stream(code []byte, nals ...[]byte) []byte {
	var out []byte
	for _, n := range nals {
		out = append(out, code...)
		out = append(out, n...)
	}
	return out
}

// want builds an expected unit with 4-byte start codes.
func want(nals ...[]byte) []byte { return stream(sc4, nals...) }

var (
	sps    = nal(0x67, 0x42, 0x00, 0x1f)
	pps    = nal(0x68, 0xce, 0x38, 0x80)
	aud    = nal(0x09, 0xf0)
	idr    = nal(0x65, 0x88, 0x84) // first bit 1: first_mb_in_slice = 0
	idr2   = nal(0x65, 0x44, 0x01) // first bit 0: continues the picture
	pFirst = nal(0x41, 0x9a, 0x01)
	pMore  = nal(0x41, 0x1a, 0x02)
	sei    = nal(0x06, 0x05, 0x01)
)

type unit struct {
	data []byte
	key  bool
}

func collect(t *testing.T, r io.Reader) []unit {
	t.Helper()
	s := NewSplitter(r)
	var out []unit
	for {
		u, key, err := s.Next()
		if err == io.EOF {
			if u != nil {
				t.Fatalf("unit returned together with io.EOF")
			}
			return out
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		out = append(out, unit{append([]byte(nil), u...), key})
	}
}

func TestSplitsAtAUD(t *testing.T) {
	in := stream(sc4, aud, sps, pps, idr, aud, pFirst, pMore, aud, pMore)
	got := collect(t, bytes.NewReader(in))
	if len(got) != 3 {
		t.Fatalf("got %d units, want 3", len(got))
	}
	if !got[0].key || got[1].key || got[2].key {
		t.Fatalf("key flags %v %v %v", got[0].key, got[1].key, got[2].key)
	}
	if !bytes.Equal(got[0].data, want(aud, sps, pps, idr)) {
		t.Fatalf("unit 0 = % x", got[0].data)
	}
	if !bytes.Equal(got[1].data, want(aud, pFirst, pMore)) {
		t.Fatalf("unit 1 = % x", got[1].data)
	}
	if !bytes.Equal(got[2].data, want(aud, pMore)) {
		t.Fatalf("unit 2 = % x", got[2].data)
	}
}

func TestSplitsAtFirstSlice(t *testing.T) {
	// No AUDs: pictures are cut where a slice has first_mb_in_slice 0 after a slice.
	in := stream(sc4, sps, pps, idr, idr2, pFirst, pMore, sei, pFirst)
	got := collect(t, bytes.NewReader(in))
	if len(got) != 3 {
		t.Fatalf("got %d units, want 3", len(got))
	}
	if !bytes.Equal(got[0].data, want(sps, pps, idr, idr2)) || !got[0].key {
		t.Fatalf("unit 0 = % x key=%v", got[0].data, got[0].key)
	}
	if !bytes.Equal(got[1].data, want(pFirst, pMore)) || got[1].key {
		t.Fatalf("unit 1 = % x", got[1].data)
	}
	// The SEI belongs to the picture that follows it.
	if !bytes.Equal(got[2].data, want(sei, pFirst)) || got[2].key {
		t.Fatalf("unit 2 = % x", got[2].data)
	}
}

func TestKeyGetsParameterSets(t *testing.T) {
	sps2 := nal(0x67, 0x64, 0x00, 0x28)
	pps2 := nal(0x68, 0xee, 0x3c)
	// Parameter sets only once at the start, then a later key with stale copies
	// inside it, then a key with none at all.
	in := stream(sc4,
		sps, pps, idr, pFirst,
		sps2, pps2, idr, pFirst,
		aud, idr, aud, pFirst)
	got := collect(t, bytes.NewReader(in))
	if len(got) != 6 {
		t.Fatalf("got %d units, want 6", len(got))
	}
	if !bytes.Equal(got[0].data, want(sps, pps, idr)) {
		t.Fatalf("unit 0 = % x", got[0].data)
	}
	if !bytes.Equal(got[1].data, want(pFirst)) {
		t.Fatalf("non-key unit carries parameter sets: % x", got[1].data)
	}
	if !bytes.Equal(got[2].data, want(sps2, pps2, idr)) {
		t.Fatalf("unit 2 = % x", got[2].data)
	}
	// Key with no parameter sets in the stream gets the latest ones.
	if !bytes.Equal(got[4].data, want(aud, sps2, pps2, idr)) || !got[4].key {
		t.Fatalf("unit 4 = % x", got[4].data)
	}
	if got[5].key || bytes.Contains(got[5].data, sps2) {
		t.Fatalf("unit 5 = % x", got[5].data)
	}
}

func TestKeyReplacesInlineParameterSets(t *testing.T) {
	// SPS/PPS inside a unit after its AUD must not be duplicated.
	in := stream(sc4, aud, sps, pps, idr, aud, sps, pps, idr)
	got := collect(t, bytes.NewReader(in))
	if len(got) != 2 {
		t.Fatalf("got %d units", len(got))
	}
	for i, u := range got {
		if bytes.Count(u.data, sps) != 1 || bytes.Count(u.data, pps) != 1 {
			t.Fatalf("unit %d has duplicate parameter sets: % x", i, u.data)
		}
	}
}

func TestThreeByteStartCodes(t *testing.T) {
	sc3 := []byte{0, 0, 1}
	in := stream(sc3, aud, sps, pps, idr, aud, pFirst)
	got := collect(t, bytes.NewReader(in))
	if len(got) != 2 {
		t.Fatalf("got %d units, want 2", len(got))
	}
	if !bytes.Equal(got[0].data, want(aud, sps, pps, idr)) || !bytes.Equal(got[1].data, want(aud, pFirst)) {
		t.Fatalf("units = % x | % x", got[0].data, got[1].data)
	}
}

func TestTrailingZerosAndGarbageBeforeFirstStart(t *testing.T) {
	in := append([]byte{0xff, 0xee, 0x00}, stream(sc4, aud, sps, pps, idr)...)
	in = append(in, 0, 0, 0, 0)
	in = append(in, stream(sc4, aud, pFirst)...)
	in = append(in, 0, 0)
	got := collect(t, bytes.NewReader(in))
	if len(got) != 2 || !bytes.Equal(got[0].data, want(aud, sps, pps, idr)) || !bytes.Equal(got[1].data, want(aud, pFirst)) {
		t.Fatalf("units = %v", got)
	}
}

func TestOneByteReads(t *testing.T) {
	in := stream(sc4, aud, sps, pps, idr, aud, pFirst, pMore)
	got := collect(t, bytes.NewBuffer(in)) // baseline
	slow := collect(t, &oneByte{r: bytes.NewReader(in)})
	if len(got) != len(slow) {
		t.Fatalf("%d vs %d", len(got), len(slow))
	}
	for i := range got {
		if !bytes.Equal(got[i].data, slow[i].data) || got[i].key != slow[i].key {
			t.Fatalf("unit %d differs", i)
		}
	}
}

type oneByte struct{ r io.Reader }

func (o *oneByte) Read(p []byte) (int, error) { return o.r.Read(p[:1]) }

func TestHugeNALIsAnError(t *testing.T) {
	big := append([]byte{0x65, 0x88}, make([]byte, MaxNALSize+10)...)
	for i := 2; i < len(big); i++ {
		big[i] = 0x55
	}
	s := NewSplitter(bytes.NewReader(stream(sc4, aud, sps, pps, big)))
	var err error
	for err == nil {
		_, _, err = s.Next()
	}
	if !errors.Is(err, ErrNALTooLarge) {
		t.Fatalf("err = %v, want ErrNALTooLarge", err)
	}
	if _, _, again := s.Next(); !errors.Is(again, ErrNALTooLarge) {
		t.Fatalf("error not sticky: %v", again)
	}
}

func TestReadErrorPassesThrough(t *testing.T) {
	boom := errors.New("boom")
	r := io.MultiReader(bytes.NewReader(stream(sc4, aud, idr)), errReader{boom})
	s := NewSplitter(r)
	var err error
	for err == nil {
		_, _, err = s.Next()
	}
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func FuzzSplitter(f *testing.F) {
	f.Add(stream(sc4, aud, sps, pps, idr, aud, pFirst))
	f.Add(stream([]byte{0, 0, 1}, sps, pps, idr, idr2, pFirst, sei, pMore))
	f.Add([]byte{0, 0, 0, 0, 0, 0, 1})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		s := NewSplitter(bytes.NewReader(data))
		for i := 0; i < len(data)+8; i++ {
			u, _, err := s.Next()
			if err != nil {
				return
			}
			if len(u) < 5 || !bytes.HasPrefix(u, sc4) {
				t.Fatalf("unit does not start with a start code: % x", u)
			}
		}
		t.Fatalf("too many units for %d bytes", len(data))
	})
}
