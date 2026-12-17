package session

import "net"

// CutOff makes closing conn end it at once on both sides: what was still to be
// sent is thrown away and the far end is told by a reset. Otherwise a viewer
// that lost its access would first be sent the pictures still waiting, and
// hear of the end only after them. Call it before closing.
func CutOff(conn net.Conn) {
	if c, ok := conn.(interface{ SetLinger(sec int) error }); ok {
		_ = c.SetLinger(0)
	}
}
