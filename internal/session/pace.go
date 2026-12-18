package session

import "time"

// RelayedScreenBytesPerSecond is how much screen a host sends when its
// packets go through the shared relay: about 1 Mbit/s. The relay may run on a
// host with a small monthly allowance; a direct path costs it nothing.
const RelayedScreenBytesPerSecond = 125_000

// paceBurst is how many seconds of unused allowance are kept, so the first
// pictures after a tap are not held back.
const paceBurst = 2

// pacer spaces screen updates so that they average a byte rate. An update is
// never cut short: a large one is sent whole and the next ones wait for it.
// While updates wait, the capturer is not asked, so what is sent next is the
// screen as it is then and not a queue of old pictures.
type pacer struct {
	rate  int
	level float64
	last  time.Time
}

// ready reports whether an update may be sent now at rate bytes a second.
// Zero or less means no limit.
func (p *pacer) ready(now time.Time, rate int) bool {
	if rate <= 0 {
		p.rate = 0
		return true
	}
	if p.rate <= 0 {
		p.level, p.last = float64(rate*paceBurst), now
	}
	p.rate = rate
	if d := now.Sub(p.last); d > 0 {
		p.level += d.Seconds() * float64(rate)
		p.last = now
	}
	if most := float64(rate * paceBurst); p.level > most {
		p.level = most
	}
	return p.level > 0
}

// banked reports whether at least n bytes of allowance are saved up at rate
// bytes a second: ready only says the allowance is not overdrawn. Zero or less
// means no limit.
func (p *pacer) banked(now time.Time, rate, n int) bool {
	return p.ready(now, rate) && (rate <= 0 || p.level >= float64(n))
}

func (p *pacer) sent(n int) {
	if p.rate > 0 {
		p.level -= float64(n)
	}
}
