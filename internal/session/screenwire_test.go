package session

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestScreenFrameV2RoundTripFull(t *testing.T) {
	at := time.Unix(1_800_000_000, 123456789)
	in := ScreenFrame{Seq: 42, Full: true, Image: []byte{0xff, 0xd8, 1, 2, 3}}
	b, err := encodeScreenFrame(in, at)
	if err != nil {
		t.Fatal(err)
	}
	// The picture's own bytes, plus a fixed header: no base64.
	if len(b) != screenWireHeader+len(in.Image) {
		t.Fatalf("encoded %d bytes, want %d", len(b), screenWireHeader+len(in.Image))
	}
	out, captured, err := decodeScreenFrame(b)
	if err != nil {
		t.Fatal(err)
	}
	if out.Seq != 42 || !out.Full || !bytes.Equal(out.Image, in.Image) || len(out.Tiles) != 0 || !captured.Equal(at) {
		t.Fatalf("round trip gave %+v at %v", out, captured)
	}
}

func TestScreenFrameV2RoundTripTiles(t *testing.T) {
	in := ScreenFrame{Seq: 7, Tiles: []Tile{
		{Rect: Rect{X: 0, Y: 64, W: 64, H: 64}, Image: []byte{1, 2, 3}},
		{Rect: Rect{X: 8128, Y: 0, W: 64, H: 32}, Image: []byte{4}},
	}}
	b, err := encodeScreenFrame(in, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := decodeScreenFrame(b)
	if err != nil {
		t.Fatal(err)
	}
	if out.Full || len(out.Tiles) != 2 {
		t.Fatalf("decoded %+v", out)
	}
	for i := range in.Tiles {
		if out.Tiles[i].Rect != in.Tiles[i].Rect || !bytes.Equal(out.Tiles[i].Image, in.Tiles[i].Image) {
			t.Fatalf("tile %d: got %+v want %+v", i, out.Tiles[i], in.Tiles[i])
		}
	}
}

func TestScreenFrameV2RejectsMalformed(t *testing.T) {
	good, err := encodeScreenFrame(ScreenFrame{Seq: 1, Tiles: []Tile{{Rect: Rect{W: 8, H: 8}, Image: []byte{9, 9}}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"empty":         nil,
		"short header":  good[:screenWireHeader-1],
		"wrong version": append([]byte{1}, good[1:]...),
		"unknown flags": append([]byte{screenWireVersion, 3}, good[2:]...),
		"full no image": append(append([]byte{}, good[:1]...), append([]byte{screenFlagFull}, good[2:screenWireHeader]...)...),
		"tile cut":      good[:len(good)-1],
		"trailing":      append(append([]byte{}, good...), 0),
		"zero tiles":    append(append([]byte{}, good[:screenWireHeader]...), 0, 0),
	}
	zeroLength := append([]byte{}, good...)
	binary.BigEndian.PutUint32(zeroLength[screenWireHeader+2+8:], 0)
	cases["zero length tile"] = zeroLength[:len(zeroLength)-2]
	zeroWidth := append([]byte{}, good...)
	binary.BigEndian.PutUint16(zeroWidth[screenWireHeader+2+4:], 0)
	cases["zero width tile"] = zeroWidth
	for name, b := range cases {
		if _, _, err := decodeScreenFrame(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestScreenFrameV2RefusesWhatItCannotCarry(t *testing.T) {
	if _, err := encodeScreenFrame(ScreenFrame{Full: true, Image: make([]byte, maxPayload)}, time.Now()); err == nil {
		t.Fatal("a frame over the payload limit was encoded")
	}
	if _, err := encodeScreenFrame(ScreenFrame{Tiles: []Tile{{Rect: Rect{X: 70000, W: 1, H: 1}, Image: []byte{1}}}}, time.Now()); err == nil {
		t.Fatal("a tile outside 16-bit geometry was encoded")
	}
}

func TestScreenAckRoundTrip(t *testing.T) {
	seq, ok := decodeScreenAck(encodeScreenAck(0xfffffffe))
	if !ok || seq != 0xfffffffe {
		t.Fatalf("got %d %v", seq, ok)
	}
	if _, ok := decodeScreenAck([]byte{1, 2, 3}); ok {
		t.Fatal("short ack accepted")
	}
}

func FuzzDecodeScreenFrame(f *testing.F) {
	full, _ := encodeScreenFrame(ScreenFrame{Seq: 1, Full: true, Image: []byte{1, 2}}, time.Unix(1, 0))
	tiles, _ := encodeScreenFrame(ScreenFrame{Seq: 2, Tiles: []Tile{{Rect: Rect{X: 1, Y: 2, W: 3, H: 4}, Image: []byte{5}}}}, time.Unix(2, 0))
	f.Add(full)
	f.Add(tiles)
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		fr, at, err := decodeScreenFrame(b)
		if err != nil {
			return
		}
		// Whatever decodes must encode back to the same bytes.
		again, err := encodeScreenFrame(fr, at)
		if err != nil {
			t.Fatalf("decoded frame does not encode: %v", err)
		}
		if !bytes.Equal(again, b) {
			t.Fatalf("re-encoded frame differs")
		}
	})
}
