package control

import (
	"math"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// fairBudget shares the calls to Multies' service/device between workspaces
// and, within one, between people, so that nobody can use up what others
// need. Two rules, both of which have to allow a call:
//
//   - a person and a workspace each have a share of their own, smaller than
//     the whole;
//   - the whole is deviceCallsPerMinute with deviceCallBurst at once, and the
//     more calls a workspace had lately, the more of the whole must be left
//     for its next one. When the whole runs low, what flows in therefore goes
//     to the workspace that had the least.
//
// A workspace can so count on its equal part of the whole: with n workspaces
// asking, deviceCallsPerMinute/n a minute each, whatever the others do, and
// more when they leave some. Calls that many of them make in the same moment
// can still turn one away for a few seconds. The part shrinks as n grows: it
// is what there is.
type fairBudget struct {
	mu      sync.Mutex
	whole   *rate.Limiter
	people  map[string]*share
	tenants map[string]*share
	active  int // workspaces served in the last minute, as of counted
	counted time.Time
}

type share struct {
	limit *rate.Limiter
	used  float64 // calls lately: each fades over about a minute
	last  time.Time
}

const (
	ownerCallsPerMinute = 90
	ownerCallBurst      = 40
	spaceCallsPerMinute = 120
	spaceCallBurst      = 45
	// deviceCallReserve is the part of the whole that a workspace reaches only
	// as far as it is below its equal part. At that part it leaves half of it.
	deviceCallReserve = 30
	// maxShares bounds each table. Shares nobody used for two minutes are
	// full again and are dropped first.
	maxShares = 8192
)

func newFairBudget() *fairBudget {
	return &fairBudget{whole: rate.NewLimiter(rate.Every(time.Minute/deviceCallsPerMinute), deviceCallBurst), people: map[string]*share{}, tenants: map[string]*share{}}
}

func shareOf(table map[string]*share, key string, perMinute, burst int, now time.Time) *share {
	s := table[key]
	if s == nil {
		if len(table) >= maxShares {
			for k, old := range table {
				if now.Sub(old.last) > 2*time.Minute {
					delete(table, k)
				}
			}
			if len(table) >= maxShares {
				return nil
			}
		}
		s = &share{limit: rate.NewLimiter(rate.Every(time.Minute/time.Duration(perMinute)), burst)}
		table[key] = s
	}
	return s
}

// activeAt is how many workspaces share the whole, counted once a second.
func (b *fairBudget) activeAt(now time.Time) int {
	if age := now.Sub(b.counted); age < 0 || age >= time.Second {
		b.active, b.counted = 0, now
		for _, s := range b.tenants {
			if now.Sub(s.last) < time.Minute {
				b.active++
			}
		}
	}
	return max(b.active, 1)
}

// allow takes one call for a person in a workspace. A refused one costs
// nothing anywhere.
func (b *fairBudget) allow(workspace, owner string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	space := shareOf(b.tenants, workspace, spaceCallsPerMinute, spaceCallBurst, now)
	person := shareOf(b.people, workspace+"\x00"+owner, ownerCallsPerMinute, ownerCallBurst, now)
	if space == nil || person == nil || space.limit.TokensAt(now) < 1 || person.limit.TokensAt(now) < 1 {
		return false
	}
	used := space.used * math.Exp(-max(now.Sub(space.last), 0).Minutes())
	part := used * float64(b.activeAt(now)) / deviceCallsPerMinute // 1 at its equal part
	if b.whole.TokensAt(now) < 1+deviceCallReserve*part*part/(1+part*part) {
		return false
	}
	b.whole.AllowN(now, 1)
	space.limit.AllowN(now, 1)
	person.limit.AllowN(now, 1)
	space.used = used + 1
	space.last, person.last = now, now
	return true
}
