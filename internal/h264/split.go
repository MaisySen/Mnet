// Package h264 splits a raw Annex-B H.264 byte stream into access units.
//
// An access unit is one picture. The splitter hands each one out with 4-byte
// start codes, and puts the latest SPS and PPS in front of every key unit so
// that a viewer can start decoding at any key.
package h264

import (
	"bytes"
	"errors"
	"io"
)

const (
	// MaxNALSize is the largest single NAL unit accepted. A larger one is
	// an error, which keeps a corrupt or hostile stream from using memory
	// without bound.
	MaxNALSize = 4 << 20

	// MaxUnitSize is the largest access unit the splitter will build.
	MaxUnitSize = 32 << 20

	readChunk = 64 << 10
)

// ErrNALTooLarge reports a NAL unit larger than MaxNALSize.
var ErrNALTooLarge = errors.New("h264: NAL unit larger than 4 MiB")

// ErrUnitTooLarge reports an access unit larger than MaxUnitSize.
var ErrUnitTooLarge = errors.New("h264: access unit larger than 32 MiB")

// NAL unit types the splitter cares about.
const (
	nalSlice = 1
	nalIDR   = 5
	nalSEI   = 6
	nalSPS   = 7
	nalPPS   = 8
	nalAUD   = 9
)

var startCode3 = []byte{0, 0, 1}
var startCode4 = []byte{0, 0, 0, 1}

// Splitter reads an Annex-B stream and returns one access unit at a time.
type Splitter struct {
	r   io.Reader
	buf []byte // unconsumed input; starts at or before a start code
	// searched is how many bytes of buf were already scanned for a start
	// code after the first one, so that rescans stay linear.
	searched int
	eof      bool
	err      error // sticky

	// Only the latest SPS and PPS are kept (one id each, as x264 and NVENC
	// emit), as NAL bytes without start code.
	sps, pps []byte

	scratch [readChunk]byte // read buffer, reused by every fill
	curSize int             // bytes in cur

	cur      [][]byte // NAL units of the unit being built, without start codes
	hasSlice bool
	key      bool
}

// NewSplitter returns a Splitter reading from r.
func NewSplitter(r io.Reader) *Splitter {
	return &Splitter{r: r}
}

// Next returns the next access unit and whether it is a key (IDR) unit. At
// the end of the stream it returns the last unit, and then io.EOF.
func (s *Splitter) Next() (unit []byte, key bool, err error) {
	if s.err != nil {
		return nil, false, s.err
	}
	for {
		// Do not wait for the next NAL to end if its first bytes already
		// show that it begins a new picture.
		if s.hasSlice && s.nextBeginsPicture() {
			if u, k, ok := s.build(); ok {
				return u, k, nil
			}
			continue
		}
		n, ok, err := s.nextNAL()
		if err != nil {
			s.err = err
			if err == io.EOF {
				if u, k, ok := s.flush(); ok {
					// Deliver the last unit; EOF follows on the next call.
					return u, k, nil
				}
			}
			return nil, false, err
		}
		if !ok {
			continue
		}
		u, k, ok, err := s.push(n)
		if err != nil {
			s.err = err
			return nil, false, err
		}
		if ok {
			return u, k, nil
		}
	}
}

// nextBeginsPicture peeks at the buffered start of the next NAL and reports
// whether it starts a new picture: an AUD, SPS, PPS or SEI, or a slice with
// first_mb_in_slice 0. It is only called while the current unit has a slice.
func (s *Splitter) nextBeginsPicture() bool {
	i := bytes.Index(s.buf, startCode3)
	if i < 0 || len(s.buf) < i+4 {
		return false
	}
	h := s.buf[i+3:]
	switch h[0] & 0x1f {
	case nalAUD, nalSPS, nalPPS, nalSEI:
		return true
	case nalSlice, nalIDR:
		return len(h) >= 2 && h[1]&0x80 != 0
	}
	return false
}

// nextNAL returns the next complete NAL unit (without start code or trailing
// zero bytes). ok is false for an empty NAL that should be skipped.
func (s *Splitter) nextNAL() (nal []byte, ok bool, err error) {
	for {
		// Find the opening start code.
		i := bytes.Index(s.buf, startCode3)
		if i < 0 {
			// Keep the last two bytes: they may begin a start code.
			if len(s.buf) > 2 {
				s.buf = append(s.buf[:0], s.buf[len(s.buf)-2:]...)
			}
			s.searched = 0
			if s.eof {
				return nil, false, io.EOF
			}
			if err := s.fill(); err != nil {
				return nil, false, err
			}
			continue
		}
		start := i + 3
		from := start
		if s.searched > from {
			from = s.searched
		}
		var end int
		if j := bytes.Index(s.buf[from:], startCode3); j >= 0 {
			end = from + j
		} else if s.eof {
			end = len(s.buf)
		} else {
			if len(s.buf)-start > MaxNALSize+4 {
				return nil, false, ErrNALTooLarge
			}
			// Resume scanning two bytes before the end next time.
			s.searched = len(s.buf) - 2
			if s.searched < start {
				s.searched = start
			}
			if err := s.fill(); err != nil {
				return nil, false, err
			}
			continue
		}
		body := s.buf[start:end]
		for len(body) > 0 && body[len(body)-1] == 0 {
			body = body[:len(body)-1]
		}
		if len(body) > MaxNALSize {
			return nil, false, ErrNALTooLarge
		}
		// Copy: the buffer is reused. Consume up to the next start code.
		out := append([]byte(nil), body...)
		s.buf = s.buf[end:] // reslice; fill reallocates and drops the dead head
		s.searched = 0
		return out, len(out) > 0, nil
	}
}

// fill reads one more chunk into buf. At the end of input it sets eof and
// returns nil.
func (s *Splitter) fill() error {
	if s.eof {
		return nil
	}
	n, err := s.r.Read(s.scratch[:])
	s.buf = append(s.buf, s.scratch[:n]...)
	if err == io.EOF {
		s.eof = true
		return nil
	}
	return err
}

// firstMBIsZero reports whether a slice NAL has first_mb_in_slice == 0: the
// first ue(v) after the NAL header is the single bit 1.
func firstMBIsZero(nal []byte) bool {
	return len(nal) >= 2 && nal[1]&0x80 != 0
}

// push adds a NAL to the unit being built, and returns the previous unit if
// this NAL starts a new one.
func (s *Splitter) push(nal []byte) (unit []byte, key bool, ok bool, err error) {
	typ := nal[0] & 0x1f
	switch typ {
	case nalSPS, nalPPS:
		// Cut first: the finished picture must keep the sets it was
		// coded with, not the ones that follow it.
		unit, key, ok = s.cutIfSlice()
		if typ == nalSPS {
			s.sps = nal
		} else {
			s.pps = nal
		}
		return
	case nalAUD:
		unit, key, ok = s.cutIfSlice()
		if !ok {
			s.reset()
		}
		err = s.add(nal)
		return
	case nalSEI:
		unit, key, ok = s.cutIfSlice()
		err = s.add(nal)
		return
	case nalSlice, nalIDR:
		if s.hasSlice && firstMBIsZero(nal) {
			unit, key, ok = s.build()
		}
		if err = s.add(nal); err != nil {
			return
		}
		s.hasSlice = true
		if typ == nalIDR {
			s.key = true
		}
		return
	}
	err = s.add(nal)
	return
}

func (s *Splitter) add(nal []byte) error {
	if s.curSize+len(nal)+4 > MaxUnitSize {
		return ErrUnitTooLarge
	}
	s.cur = append(s.cur, nal)
	s.curSize += len(nal) + 4
	return nil
}

// cutIfSlice ends the current unit if it holds a picture.
func (s *Splitter) cutIfSlice() ([]byte, bool, bool) {
	if s.hasSlice {
		return s.build()
	}
	return nil, false, false
}

// flush returns what is left at the end of the stream.
func (s *Splitter) flush() ([]byte, bool, bool) {
	if s.hasSlice {
		return s.build()
	}
	return nil, false, false
}

func (s *Splitter) reset() {
	s.cur = s.cur[:0]
	s.curSize = 0
	s.hasSlice = false
	s.key = false
}

// build serializes the current unit and resets the state. A key unit gets
// exactly one SPS and one PPS, after a leading AUD if there is one. While the
// stream has not yet shown both an SPS and a PPS the unit is dropped (ok is
// false), because a viewer could not start decoding there.
func (s *Splitter) build() (unit []byte, key bool, ok bool) {
	if s.sps == nil || s.pps == nil {
		s.reset()
		return nil, false, false
	}
	key = s.key
	size := 0
	for _, n := range s.cur {
		size += 4 + len(n)
	}
	if key {
		size += 8 + len(s.sps) + len(s.pps)
	}
	unit = make([]byte, 0, size)
	// Parameter sets go after a leading AUD, otherwise at the very front.
	at := 0
	if len(s.cur) > 0 && s.cur[0][0]&0x1f == nalAUD {
		at = 1
	}
	for i, n := range s.cur {
		if i == at {
			unit = s.appendParams(unit, key)
		}
		unit = append(unit, startCode4...)
		unit = append(unit, n...)
	}
	s.reset()
	return unit, key, true
}

// appendParams adds the latest SPS and PPS, if the unit is a key.
func (s *Splitter) appendParams(unit []byte, key bool) []byte {
	if !key {
		return unit
	}
	if s.sps != nil {
		unit = append(unit, startCode4...)
		unit = append(unit, s.sps...)
	}
	if s.pps != nil {
		unit = append(unit, startCode4...)
		unit = append(unit, s.pps...)
	}
	return unit
}
