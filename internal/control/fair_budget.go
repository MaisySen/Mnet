package control

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// fairBudget shares the calls to Multies' service/device between workspaces
// and, within one, between people, so that nobody can use up what others
// need. Three rules, all of which have to allow a call:
//
//   - a person and a workspace each have a share of their own, smaller than
//     the whole;
//   - the whole is deviceCallsPerMinute with deviceCallBurst at once;
//   - the last deviceCallReserve of the whole are for workspaces that have
//     asked little in the last minute. However many busy ones there are, they
//     leave that much, and what flows in fills it first.
type fairBudget struct {
	mu      sync.Mutex
	whole   *rate.Limiter
	people  map[string]*share
	tenants map[string]*share
}

type share struct {
	limit *rate.Limiter
	since time.Time // start of the minute being counted
	used  int       // calls in it
	last  time.Time
}

const (
	ownerCallsPerMinute = 90
	ownerCallBurst      = 40
	spaceCallsPerMinute = 120
	spaceCallBurst      = 45
	// deviceCallReserve is kept for workspaces with at most quietCalls calls
	// in the minute.
	deviceCallReserve = 15
	quietCalls        = 6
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
		s = &share{limit: rate.NewLimiter(rate.Every(time.Minute/time.Duration(perMinute)), burst), since: now}
		table[key] = s
	}
	if now.Sub(s.since) >= time.Minute {
		s.since, s.used = now, 0
	}
	return s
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
	need := 1.0
	if space.used >= quietCalls {
		need += deviceCallReserve
	}
	if b.whole.TokensAt(now) < need {
		return false
	}
	b.whole.AllowN(now, 1)
	space.limit.AllowN(now, 1)
	person.limit.AllowN(now, 1)
	space.used++
	space.last, person.last = now, now
	return true
}
