// Package cooldown keeps a viewer from asking a device's owner over and over.
package cooldown

import (
	"sync"
	"time"
)

const (
	// restFirst is how long a viewer waits after a question about it got no
	// yes, doubled each time in a row up to restMost.
	restFirst = 5 * time.Second
	restMost  = 5 * time.Minute
	// restForgotten is how long after its last wait ended a viewer starts
	// from the first wait again.
	restForgotten = 10 * time.Minute
	// MaxResting bounds the viewers remembered.
	MaxResting = 256
)

// Cooldown keeps a viewer from asking the person at a device over and over. A
// no, no answer in time, a request taken back and, for viewing, a session
// ended at a computer all count; a yes that is applied clears it. Viewing and
// control have one each, by the viewer's key. A question that ends because
// the host does is neither. The zero Cooldown is ready to use.
type Cooldown struct {
	mu sync.Mutex
	m  map[string]Rest
}

// Rest is a wait: when it ends, and how long it was. The zero Rest is none.
type Rest struct{ Until, Wait time.Duration }

// Left is how long key still has to wait.
func (c *Cooldown) Left(key string, now time.Duration) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(c.m[key].Until-now, 0)
}

// Declined notes a no for key.
func (c *Cooldown) Declined(key string, now time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	old, known := c.m[key]
	if !known && len(c.m) >= MaxResting {
		// Forget the one whose wait ends, or ended, first.
		first := ""
		for k, r := range c.m {
			if first == "" || r.Until < c.m[first].Until {
				first = k
			}
		}
		delete(c.m, first)
	}
	if now-old.Until > restForgotten {
		old.Wait = 0
	}
	wait := min(max(2*old.Wait, restFirst), restMost)
	if c.m == nil {
		c.m = map[string]Rest{}
	}
	c.m[key] = Rest{Until: now + wait, Wait: wait}
}

// Cleared ends key's wait and its doubling.
func (c *Cooldown) Cleared(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, key)
}

// Last is what key has to wait for, to hand to ClearedSince.
func (c *Cooldown) Last(key string) Rest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[key]
}

// ClearedSince is Cleared, unless a no came after before was read.
func (c *Cooldown) ClearedSince(key string, before Rest) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m[key] == before {
		delete(c.m, key)
	}
}

// Len is how many viewers are remembered.
func (c *Cooldown) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}
