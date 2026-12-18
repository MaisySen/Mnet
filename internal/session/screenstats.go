package session

import (
	"fmt"
	"time"
)

// ScreenStats is how a host's screen stream went over one period. It says
// nothing about what the pictures show.
type ScreenStats struct {
	Period   time.Duration
	Codec    string // "jpeg", or "h264" for video
	Frames   int    // pictures or video units sent
	Bytes    int    // bytes of them on the wire
	Held     int    // times a picture could not be made: link or relay allowance
	Dropped  int    // video units discarded so that the link could catch up
	Quality  int    // JPEG quality asked of the capturer; 0 when it cannot be tuned
	Bitrate  int    // bits a second asked of the video encoder at the end of the period
	Relayed  bool   // the relay's allowance applied at the end of the period
	V2       bool   // version 2 frames with acknowledgements
	Window   float64
	InFlight int
	// AckDelay is the latest time from sending a picture to its
	// acknowledgement, BaseDelay the shortest lately. Their difference is
	// what waits in queues on the way.
	AckDelay  time.Duration
	BaseDelay time.Duration
	RTT       time.Duration
}

// String is one line for a log.
func (s ScreenStats) String() string {
	secs := s.Period.Seconds()
	if secs <= 0 {
		secs = 1
	}
	path := "direct"
	if s.Relayed {
		path = "relayed"
	}
	return fmt.Sprintf("screen %s: %.1f pictures/s, %.0f kbit/s, %d kbit/s asked, held %d, dropped %d, quality %d, %s, v2 %t, window %.1f, in flight %d, ack %dms (base %dms), rtt %dms",
		s.Codec, float64(s.Frames)/secs, float64(s.Bytes)*8/1000/secs, s.Bitrate/1000, s.Held, s.Dropped, s.Quality, path, s.V2,
		s.Window, s.InFlight, s.AckDelay.Milliseconds(), s.BaseDelay.Milliseconds(), s.RTT.Milliseconds())
}

const screenStatsEvery = 5 * time.Second

// screenQuality picks the JPEG quality each second. While pictures are
// often held back, by the link or by the relay's allowance, smaller ones get
// more of them through, so the quality goes down; once few are held it climbs
// back. It never goes above the band the round trip allows.
type screenQuality struct {
	q           int
	ticks, held int
}

const (
	qualityLowest = 35
	qualityDown   = 10
	qualityUp     = 5
)

func (s *screenQuality) next(rtt time.Duration) int {
	top := qualityForRTT(rtt)
	if s.q == 0 {
		s.q = top
	}
	switch {
	case s.ticks > 0 && s.held*2 > s.ticks:
		s.q -= qualityDown
	case s.ticks == 0 || s.held*10 < s.ticks:
		s.q += qualityUp
	}
	if s.q > top {
		s.q = top
	}
	if s.q < qualityLowest {
		s.q = qualityLowest
	}
	s.ticks, s.held = 0, 0
	return s.q
}
