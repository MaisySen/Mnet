package session

import (
	"encoding/binary"
	"time"
)

const (
	// stallAskAgain is the wait before an open question is asked again: a peer
	// without room for an answer skips it.
	stallAskAgain = time.Second
	// stallLate is how much longer than usual an answer may take before the
	// link counts as standing still.
	stallLate = 500 * time.Millisecond
	// stallUsual is the longest answer that can be usual, so that a link that
	// stops is noticed within two seconds whatever came before.
	stallUsual = 1500 * time.Millisecond
)

// Stalled reports whether the link stands still, and asks the far end for the
// next sign of life. The question goes behind the input sent before, so while
// it is open that input may not have arrived either. The bytes waiting here do
// not show that: the system takes many thousands of them off this side's hands
// before a link that stands still is felt.
func (m *Mux) Stalled() bool {
	now := time.Now().UnixNano()
	m.stallMu.Lock()
	ask := m.stall.ask(now)
	stalled := m.stall.stalled(now)
	m.stallMu.Unlock()
	if ask {
		var ts [8]byte
		binary.BigEndian.PutUint64(ts[:], uint64(now))
		_ = m.sendWithWait(StreamControl, msgPing, PriInteractive, ts[:], false)
	}
	return stalled
}

// stallWatch judges a link by its answers. Times are in unix nanoseconds.
type stallWatch struct {
	from  int64 // the oldest question without an answer, or 0
	asked int64 // the newest one
	// took is how long the last answers took, the newest at next-1. There are
	// only a few, so that a link that changes, as when a direct path falls back
	// to a relay, is soon judged by what it is now.
	took [5]int64
	next int
}

// ask says whether to ask now, and notes that it was done.
func (w *stallWatch) ask(now int64) bool {
	if w.from != 0 && now-w.asked < stallAskAgain.Nanoseconds() {
		return false
	}
	w.asked = now
	if w.from == 0 {
		w.from = now
	}
	return true
}

// answered takes the answer to the question asked at sent.
func (w *stallWatch) answered(sent, now int64) {
	if w.from == 0 || sent < w.from {
		return
	}
	w.from = 0
	w.took[w.next%len(w.took)] = now - sent
	w.next++
}

// usual is the second longest of the last answers: the longest may be the one
// that a stall held up. A single answer has to do at the start.
func (w *stallWatch) usual() int64 {
	var longest, second int64
	for _, t := range w.took {
		if t > longest {
			longest, second = t, longest
		} else if t > second {
			second = t
		}
	}
	if w.next == 1 {
		second = longest
	}
	if most := stallUsual.Nanoseconds(); second > most {
		return most
	}
	return second
}

func (w *stallWatch) stalled(now int64) bool {
	return w.from != 0 && now-w.from > w.usual()+stallLate.Nanoseconds()
}
