package cooldown

import (
	"testing"
	"time"
)

// Noes in a row double the wait. One long after the last wait ended starts
// over: an owner who missed a question last week is not a refusal today.
func TestAnOldNoIsForgotten(t *testing.T) {
	var c Cooldown
	c.Declined("a", 0)
	c.Declined("a", 5*time.Second)
	if got := c.Left("a", 5*time.Second); got != 10*time.Second {
		t.Fatalf("waits %v, want 10s", got)
	}
	later := 15*time.Second + restForgotten + time.Second
	c.Declined("a", later)
	if got := c.Left("a", later); got != restFirst {
		t.Fatalf("waits %v, want %v", got, restFirst)
	}
}
