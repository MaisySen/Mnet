package session

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"time"
)

// Screen frames version 2, for viewers whose hello said ScreenV2. JSON frames
// carry each picture as base64, a third larger than the picture itself; these
// carry its bytes as they are.
//
//	byte 0       version (2)
//	byte 1       flags: 1 full picture, 2 tiles, 4 video (8 added: a keyframe)
//	bytes 2-5    sequence number
//	bytes 6-13   when the host captured it, Unix nanoseconds on the host's clock
//	full:        the picture's bytes to the end
//	video:       the access unit's Annex-B bytes to the end
//	tiles:       count (2 bytes), then for each: x, y, w, h (2 bytes each),
//	             length (4 bytes) and that many bytes
const (
	screenWireVersion = 2
	screenWireHeader  = 14
	screenFlagFull    = 1
	screenFlagTiles   = 2
	screenFlagVideo   = 4
	screenFlagKey     = 8
	screenTileHeader  = 12
)

var errScreenWire = errors.New("session: malformed screen frame")

// encodeScreenFrame writes fr in version 2. captured is the host's clock.
func encodeScreenFrame(fr ScreenFrame, captured time.Time) ([]byte, error) {
	n := screenWireHeader
	var flags byte
	if len(fr.Video) > 0 {
		if fr.Full || len(fr.Tiles) != 0 {
			return nil, errScreenWire
		}
		flags = screenFlagVideo
		if fr.Key {
			flags |= screenFlagKey
		}
		n += len(fr.Video)
	} else if fr.Key {
		return nil, errScreenWire
	} else if fr.Full {
		flags = screenFlagFull
		n += len(fr.Image)
	} else {
		flags = screenFlagTiles
		if len(fr.Tiles) > maxDeltaTiles {
			return nil, errScreenWire
		}
		n += 2
		for _, t := range fr.Tiles {
			if !tileFitsWire(t.Rect) {
				return nil, errScreenWire
			}
			n += screenTileHeader + len(t.Image)
		}
	}
	if n > maxPayload {
		return nil, errors.New("session: screen frame exceeds payload limit")
	}
	b := make([]byte, screenWireHeader, n)
	b[0], b[1] = screenWireVersion, flags
	binary.BigEndian.PutUint32(b[2:6], fr.Seq)
	binary.BigEndian.PutUint64(b[6:14], uint64(captured.UnixNano()))
	if flags&screenFlagVideo != 0 {
		return append(b, fr.Video...), nil
	}
	if fr.Full {
		return append(b, fr.Image...), nil
	}
	b = binary.BigEndian.AppendUint16(b, uint16(len(fr.Tiles)))
	for _, t := range fr.Tiles {
		r := t.Rect
		b = binary.BigEndian.AppendUint16(b, uint16(r.X))
		b = binary.BigEndian.AppendUint16(b, uint16(r.Y))
		b = binary.BigEndian.AppendUint16(b, uint16(r.W))
		b = binary.BigEndian.AppendUint16(b, uint16(r.H))
		b = binary.BigEndian.AppendUint32(b, uint32(len(t.Image)))
		b = append(b, t.Image...)
	}
	return b, nil
}

func tileFitsWire(r Rect) bool {
	return r.X >= 0 && r.Y >= 0 && r.W > 0 && r.H > 0 && r.X <= 0xffff && r.Y <= 0xffff && r.W <= 0xffff && r.H <= 0xffff
}

// decodeScreenFrame reads a version 2 frame. Byte slices in the result share
// b's storage. Geometry is checked later, against the screen, by the viewer.
func decodeScreenFrame(b []byte) (ScreenFrame, time.Time, error) {
	if len(b) < screenWireHeader || b[0] != screenWireVersion {
		return ScreenFrame{}, time.Time{}, errScreenWire
	}
	fr := ScreenFrame{Seq: binary.BigEndian.Uint32(b[2:6])}
	captured := time.Unix(0, int64(binary.BigEndian.Uint64(b[6:14])))
	rest := b[screenWireHeader:]
	switch b[1] {
	case screenFlagVideo, screenFlagVideo | screenFlagKey:
		if len(rest) == 0 {
			return ScreenFrame{}, time.Time{}, errScreenWire
		}
		fr.Video, fr.Key = rest, b[1]&screenFlagKey != 0
		return fr, captured, nil
	case screenFlagFull:
		if len(rest) == 0 {
			return ScreenFrame{}, time.Time{}, errScreenWire
		}
		fr.Full, fr.Image = true, rest
		return fr, captured, nil
	case screenFlagTiles:
		if len(rest) < 2 {
			return ScreenFrame{}, time.Time{}, errScreenWire
		}
		count := int(binary.BigEndian.Uint16(rest))
		rest = rest[2:]
		if count == 0 || count > maxDeltaTiles || count*screenTileHeader > len(rest) {
			return ScreenFrame{}, time.Time{}, errScreenWire
		}
		fr.Tiles = make([]Tile, 0, count)
		for i := 0; i < count; i++ {
			if len(rest) < screenTileHeader {
				return ScreenFrame{}, time.Time{}, errScreenWire
			}
			r := Rect{
				X: int(binary.BigEndian.Uint16(rest[0:2])),
				Y: int(binary.BigEndian.Uint16(rest[2:4])),
				W: int(binary.BigEndian.Uint16(rest[4:6])),
				H: int(binary.BigEndian.Uint16(rest[6:8])),
			}
			size := binary.BigEndian.Uint32(rest[8:12])
			rest = rest[screenTileHeader:]
			if size == 0 || uint64(size) > uint64(len(rest)) || r.W == 0 || r.H == 0 {
				return ScreenFrame{}, time.Time{}, errScreenWire
			}
			fr.Tiles = append(fr.Tiles, Tile{Rect: r, Image: rest[:size]})
			rest = rest[size:]
		}
		if len(rest) != 0 {
			return ScreenFrame{}, time.Time{}, errScreenWire
		}
		return fr, captured, nil
	}
	return ScreenFrame{}, time.Time{}, errScreenWire
}

// The acknowledgement channel: the viewer opens it once it knows the host
// sends version 2, and sends the sequence number of each frame it has read.
// An acknowledgement covers every earlier frame too, so one that is not sent
// is made good by the next.
const screenAckKind = "mnet-screen-ack-v1"

type screenAckOpen struct {
	Kind string `json:"kind"`
}

func isScreenAckStream(s Stream) bool {
	var m screenAckOpen
	return json.Unmarshal(s.OpenJSON, &m) == nil && m.Kind == screenAckKind
}

func encodeScreenAck(seq uint32) []byte {
	return binary.BigEndian.AppendUint32(nil, seq)
}

// A request for a keyframe is one byte on the same channel; an acknowledgement
// is four, so a host that knows only acknowledgements ignores it.
func encodeScreenKeyRequest() []byte { return []byte{1} }

func isScreenKeyRequest(b []byte) bool { return len(b) == 1 && b[0] == 1 }

func decodeScreenAck(b []byte) (uint32, bool) {
	if len(b) != 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32(b), true
}
