package deskhost

import "fintex.au/mnet/internal/cooldown"

// Rests are how long viewers have to wait after a no, for viewing and for
// control. One may be used by several Serves, one after the other.
type Rests struct{ view, control *cooldown.Cooldown }

// NewRests is Rests in which nobody has to wait.
func NewRests() *Rests {
	return &Rests{view: &cooldown.Cooldown{}, control: &cooldown.Cooldown{}}
}
