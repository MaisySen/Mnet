package deskhost

import (
	"sync"
	"time"
)

const (
	// restFirst is how long a viewer waits after a question about it got no
	// yes, doubled each time in a row up to restMost.
	restFirst = 5 * time.Second
	restMost  = 5 * time.Minute
	// maxResting bounds the viewers remembered.
	maxResting = 256
)

// cooldown keeps a viewer from asking the person at the computer over and
// over. A no, no answer in time, a request taken back and, for viewing, a
// session ended at the computer all count; a yes that is applied clears it.
// Viewing and control have one each, by the viewer's key. A question that ends
// because the host does is neither.
type cooldown struct {
	mu sync.Mutex
	m  map[string]rest
}

// Rests are how long viewers have to wait after a no, for viewing and for
// control. One may be used by several Serves, one after the other.
type Rests struct{ view, control *cooldown }

// NewRests is Rests in which nobody has to wait.
func NewRests() *Rests { return &Rests{view: newCooldown(), control: newCooldown()} }

type rest struct{ until, wait time.Duration }

func newCooldown() *cooldown { return &cooldown{m: map[string]rest{}} }

// left is how long key still has to wait.
func (c *cooldown) left(key string, now time.Duration) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(c.m[key].until-now, 0)
}

func (c *cooldown) declined(key string, now time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	old, known := c.m[key]
	if !known && len(c.m) >= maxResting {
		// Forget the one whose wait ends, or ended, first.
		first := ""
		for k, r := range c.m {
			if first == "" || r.until < c.m[first].until {
				first = k
			}
		}
		delete(c.m, first)
	}
	wait := min(max(2*old.wait, restFirst), restMost)
	c.m[key] = rest{until: now + wait, wait: wait}
}

func (c *cooldown) cleared(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, key)
}

// last is what key has to wait for, to hand to clearedSince.
func (c *cooldown) last(key string) rest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[key]
}

// clearedSince is cleared, unless a no came after before was read.
func (c *cooldown) clearedSince(key string, before rest) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m[key] == before {
		delete(c.m, key)
	}
}
