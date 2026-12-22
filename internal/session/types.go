package session

import "strconv"

// Payload types carried as JSON on the typed streams.

// ScreenOpen describes the screen stream.
type ScreenOpen struct {
	Codec  string `json:"codec"` // "jpeg" in v1
	Width  int    `json:"width"`
	Height int    `json:"height"`
	FPS    int    `json:"fps"`
	// V2: frames are binary (screenwire.go) and the viewer acknowledges each
	// one. Only sent to a viewer whose hello said ScreenV2.
	V2 bool `json:"v2,omitempty"`
	// Deltas, with V2: the host may send tile deltas, so the viewer must keep
	// a decoded copy of the last picture. Without it, pictures pass through.
	Deltas bool `json:"deltas,omitempty"`
}

// ScreenFrame is one screen update. Full frames carry Image; delta
// frames carry Tiles to composite onto the last full frame. Viewers
// composite deltas internally and always surface complete frames.
type ScreenFrame struct {
	Seq   uint32 `json:"seq"`
	Full  bool   `json:"full"`
	Rects []Rect `json:"rects,omitempty"`
	Image []byte `json:"image,omitempty"` // codec bytes (JPEG in v1)
	Tiles []Tile `json:"tiles,omitempty"`
	// Video is one access unit (Annex-B) of a video stream, and Key says it
	// can be decoded without the ones before it. Version 2 frames only.
	Video []byte `json:"-"`
	Key   bool   `json:"-"`
}

type Rect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// InputEvent is one viewer-to-host input message.
type InputEvent struct {
	ControlSession string `json:"control_session,omitempty"`
	ControlRequest string `json:"control_request,omitempty"`
	Kind           string `json:"kind"` // "pointer", "key" or "nav"
	X              int    `json:"x,omitempty"`
	Y              int    `json:"y,omitempty"`
	Button         string `json:"button,omitempty"` // "left", "right", "middle"
	Action         string `json:"action,omitempty"` // "down", "up", "move", "cancel", "click", "scroll"; keys: see CheckKey
	DX             int    `json:"dx,omitempty"`     // scroll delta
	DY             int    `json:"dy,omitempty"`
	Text           string `json:"text,omitempty"` // for kind=key
	// ID names one finger of a live touch, so several can be down at once.
	ID int `json:"id,omitempty"`
	// Key is a navigation target (kind=nav: back, home, recents,
	// notifications) or a key by name (kind=key: see CheckKey).
	Key string `json:"key,omitempty"`
	// Mods are the modifiers of a shortcut (kind=key with a Key: see CheckKey),
	// or those held while the mouse does something (see CheckMods).
	Mods KeyMods `json:"mods,omitempty"`
	// FW and FH are the size of the picture the viewer was looking at, so the
	// host can drop an event made against a picture it no longer shows.
	FW int `json:"fw,omitempty"`
	FH int `json:"fh,omitempty"`
	// Clock is when the viewer sent the event, in ms by a clock of its own
	// that began with the session, 1 at the earliest; 0 from a viewer that does
	// not say. Viewer sets it. A viewer can write anything here: it only tells
	// how far apart two events were, never whether one is allowed or late.
	Clock ViewerTime `json:"clock,omitempty"`
	// Fine says that a scroll's DX and DY are 120ths of a wheel notch rather
	// than notches. It never travels: a host sets it, only for an injector
	// that is a FineScroller.
	Fine bool `json:"-"`
}

// ViewerTime is a viewer's time in whole milliseconds. One that is anything
// else on the wire is read as 0, a viewer that does not say: a strange time
// alone is no reason to drop what the person did.
type ViewerTime int64

func (v *ViewerTime) UnmarshalJSON(b []byte) error {
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		n = 0
	}
	*v = ViewerTime(n)
	return nil
}

// ChatMessage is one chat line.
type ChatMessage struct {
	From string `json:"from"`
	Text string `json:"text"`
	At   int64  `json:"at"` // unix seconds
}

// FileOffer opens a file transfer stream.
type FileOffer struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"` // hex digest of the whole file
}

// FileAccept is the receiver's answer.
type FileAccept struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
	Offset int64  `json:"offset"` // resume position
}

// FileAck closes a completed transfer.
type FileAck struct {
	OK     bool   `json:"ok"`
	SHA256 string `json:"sha256"` // receiver's computed digest
}
