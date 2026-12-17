package control

import (
	"sync"
	"time"

	"fintex.au/mnet/internal/netmap"
)

// viewTTL is how long Multies' answer about a device may be given again. A
// change made here and a notice from Multies end it at once.
const viewTTL = 5 * time.Second

// viewCache keeps Multies' last answer about each device for a moment, so
// that an app that asks again and again costs Multies, and the budget its
// workspace shares, one call. The zero value is ready.
type viewCache struct {
	mu   sync.Mutex
	held map[string]heldView // by enrollment ID
	// cleared counts what ended answers: one that was asked for before the
	// latest of these may be from before the change, and is not kept.
	cleared uint64
}

type heldView struct {
	view      *netmap.DeviceView // not to be changed
	workspace string
	at        time.Time
}

func (c *viewCache) get(enrollment string, now time.Time) *netmap.DeviceView {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h, ok := c.held[enrollment]; ok && h.fresh(now) {
		return h.view
	}
	return nil
}

func (h heldView) fresh(now time.Time) bool {
	age := now.Sub(h.at)
	return age >= 0 && age < viewTTL
}

// begin is called before Multies is asked; put takes what it returns.
func (c *viewCache) begin() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cleared
}

// put keeps an answer, whose age counts from the question. What is too old
// goes, so there are never more than a few seconds' calls in it.
func (c *viewCache) put(enrollment, workspace string, view *netmap.DeviceView, begun uint64, asked time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cleared != begun {
		return
	}
	for id, h := range c.held {
		if !h.fresh(asked) {
			delete(c.held, id)
		}
	}
	if c.held == nil {
		c.held = map[string]heldView{}
	}
	c.held[enrollment] = heldView{view: view, workspace: workspace, at: asked}
}

func (c *viewCache) forget(enrollment string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cleared++
	delete(c.held, enrollment)
}

func (c *viewCache) forgetWorkspace(workspace string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cleared++
	for id, h := range c.held {
		if h.workspace == workspace {
			delete(c.held, id)
		}
	}
}
