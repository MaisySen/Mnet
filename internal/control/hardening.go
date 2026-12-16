package control

// Hardening: security headers, per-IP rate limits on the open
// endpoints, and an append-only audit log of administrative and
// join events.

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/time/rate"

	"fintex.au/mnet/internal/privatefs"
)

// securityHeaders sets browser hardening headers on every response.
// API responses additionally deny all content loading; the dashboard
// pages keep inline scripts working with a self-only policy.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/admin/api/") {
			h.Set("Content-Security-Policy", "default-src 'none'")
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// ipLimiters keeps a token bucket per client IP, expiring buckets
// idle for an hour so the map does not grow forever.
type ipLimiters struct {
	mu        sync.Mutex
	m         map[string]*ipBucket
	r         rate.Limit
	b         int
	now       func() time.Time
	onLimit   func() // optional, called on every 429
	address   func(*http.Request) string
	nextSweep time.Time
	// maxBuckets bounds the table; 0 means maxIPBuckets.
	maxBuckets int
}

type ipBucket struct {
	lim  *rate.Limiter
	last time.Time
}

func newIPLimiters(perMinute, burst int) *ipLimiters {
	return &ipLimiters{
		m:   make(map[string]*ipBucket),
		r:   rate.Limit(float64(perMinute) / 60),
		b:   burst,
		now: time.Now,
	}
}

// allow reports whether this IP may proceed right now.
func (l *ipLimiters) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	bkt := l.bucketLocked(ip, now)
	return bkt != nil && bkt.lim.AllowN(now, 1)
}

// reserve takes one token for ip at now when one is there, and returns how
// to give it back, for a caller that may still refuse for another reason.
func (l *ipLimiters) reserve(ip string, now time.Time) (giveBack func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	bkt := l.bucketLocked(ip, now)
	if bkt == nil {
		return nil, false
	}
	r := bkt.lim.ReserveN(now, 1)
	if !r.OK() || r.DelayFrom(now) > 0 {
		r.CancelAt(now)
		return nil, false
	}
	return func() { r.CancelAt(now) }, true
}

// bucketLocked finds or makes ip's bucket, or returns nil when the table
// is full. Caller holds mu.
func (l *ipLimiters) bucketLocked(ip string, now time.Time) *ipBucket {
	if !now.Before(l.nextSweep) {
		for ip, bkt := range l.m {
			if now.Sub(bkt.last) > time.Hour {
				delete(l.m, ip)
			}
		}
		l.nextSweep = now.Add(time.Minute)
	}
	bkt, ok := l.m[ip]
	if !ok {
		// Fail closed under address churn instead of evicting active buckets
		// (which would let a caller reset its admission budget).
		limit := l.maxBuckets
		if limit == 0 {
			limit = maxIPBuckets
		}
		if len(l.m) >= limit {
			return nil
		}
		bkt = &ipBucket{lim: rate.NewLimiter(l.r, l.b)}
		l.m[ip] = bkt
	}
	bkt.last = now
	return bkt
}

// limit wraps h with a 429 when the client IP exceeds the bucket.
func (l *ipLimiters) limit(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		address := clientIP
		if l.address != nil {
			address = l.address
		}
		if !l.allow(limiterKey(address(r))) {
			if l.onLimit != nil {
				l.onLimit()
			}
			w.Header().Set("Retry-After", "60")
			writeErr(w, http.StatusTooManyRequests, "rate limited; retry later")
			return
		}
		h(w, r)
	}
}

// limiterKey groups an IPv6 client by its /64: one subscriber or host
// normally holds that whole prefix, so a bucket per address would not bound
// it and would let it fill the bucket table. IPv4 keeps one bucket per
// address. Audit records still carry the full address.
func limiterKey(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Unmap().Is4() {
		return address
	}
	prefix, err := ip.WithZone("").Prefix(64)
	if err != nil {
		return address
	}
	return prefix.String()
}

// A bounded table and amortized expiry scan keep unique-address floods
// from growing memory without limit or turning each request into O(n).
const maxIPBuckets = 10000

// clientIP never trusts a forwarding header without an explicit proxy policy.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// proxyAddress trusts X-Forwarded-For only from a configured direct peer.
// Walk right to left, stopping at the first untrusted hop. A forged prefix
// supplied by that hop is never allowed to choose the limiter/audit address.
func proxyAddress(r *http.Request, trusted []*net.IPNet) string {
	direct := clientIP(r)
	isTrusted := func(ip net.IP) bool {
		for _, network := range trusted {
			if network.Contains(ip) {
				return true
			}
		}
		return false
	}
	peer := net.ParseIP(direct)
	if peer == nil || !isTrusted(peer) {
		return direct
	}
	raw := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	if raw == "" || len(raw) > 4096 {
		return direct
	}
	hops := strings.Split(raw, ",")
	if len(hops) > 32 {
		return direct
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(hops[i]))
		// Invalid chains fail closed to the directly observed peer.
		if ip == nil {
			return direct
		}
		if !isTrusted(ip) || i == 0 {
			return ip.String()
		}
	}
	return direct
}

// Audit event, one JSON object per line in <store>.audit.jsonl.
type auditEvent struct {
	At     time.Time `json:"at"`
	Event  string    `json:"event"`           // admin_login, join, node_approve, ...
	IP     string    `json:"ip,omitempty"`    // client address when there is one
	Actor  string    `json:"actor,omitempty"` // node name or "admin"
	Detail string    `json:"detail,omitempty"`
	OK     bool      `json:"ok"`
}

// maxAuditField bounds each caller-influenced audit string. Refused joins
// record names taken from an unauthenticated request body.
const maxAuditField = 256

// auditText cuts s to at most max bytes without splitting a character.
func auditText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max] + "..."
}

// audit appends one event to the audit log. Write failures go to the
// server log only; auditing must never break the request it records.
func (s *Server) audit(r *http.Request, event, actor, detail string, ok bool) {
	ev := auditEvent{At: time.Now().UTC(), Event: event, Actor: auditText(actor, maxAuditField), Detail: auditText(detail, maxAuditField), OK: ok}
	if r != nil {
		ev.IP = s.clientAddress(r)
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	if s.auditStdout {
		// The host keeps standard output; its files do not survive it.
		fmt.Fprintln(os.Stdout, string(b))
	}
	if s.auditPath == "" {
		return
	}
	f, err := s.openAuditLocked()
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnet-control: audit: %v\n", err)
		return
	}
	if s.auditMaxBytes > 0 {
		f = s.rotateAuditLocked(f, int64(len(b))+1)
		if f == nil {
			return
		}
	}
	defer f.Close()
	fmt.Fprintln(f, string(b))
}

// DefaultAuditMaxBytes is the audit log size mnet-control rotates at unless
// told otherwise.
const DefaultAuditMaxBytes = 10 << 20

// rotatedAuditSuffix names the one full audit log that is kept.
const rotatedAuditSuffix = ".1"

// rotateAuditLocked starts a new audit log when next more bytes would take
// the open one past the limit. The full log is renamed to <log>.1, replacing
// the one kept before, so at most two files exist. It was created or
// tightened as a private file when it was opened and keeps that protection
// under its new name; the new log is created private by openAuditLocked.
//
// An event is never dropped for the limit. An empty log is not rotated, so
// an event larger than the limit is written alone. When rotation is refused
// (something other than a regular file sits at <log>.1, or the rename
// fails) the reason goes to the server log and the event is appended to the
// log as it is. Returns the file to write to, or nil when there is none.
// Caller holds auditMu.
func (s *Server) rotateAuditLocked(f *os.File, next int64) *os.File {
	info, err := f.Stat()
	if err != nil || info.Size() == 0 || info.Size()+next <= s.auditMaxBytes {
		return f
	}
	kept := s.auditPath + rotatedAuditSuffix
	// Rename replaces a link without following it, but a link there is not
	// something this server made: leave it and say so, as for the log itself.
	if existing, err := os.Lstat(kept); err == nil && !existing.Mode().IsRegular() {
		fmt.Fprintf(os.Stderr, "mnet-control: audit: %s must be a regular file; the audit log was not rotated and keeps growing\n", kept)
		return f
	} else if err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "mnet-control: audit: the audit log was not rotated and keeps growing: %v\n", err)
		return f
	}
	// Windows does not rename an open file.
	f.Close()
	if err := os.Rename(s.auditPath, kept); err != nil {
		fmt.Fprintf(os.Stderr, "mnet-control: audit: the audit log was not rotated and keeps growing: %v\n", err)
	}
	f, err = s.openAuditLocked()
	if err != nil {
		fmt.Fprintf(os.Stderr, "mnet-control: audit: %v\n", err)
		return nil
	}
	return f
}

// openAuditLocked opens the audit log for appending, with the protection
// the state file beside it has: a regular file, never a link, readable by
// its owner only. A log this server creates is private from its first byte.
// One that already exists (an older build, a restore, a rotation tool) is
// tightened before it is written to. Caller holds auditMu.
func (s *Server) openAuditLocked() (*os.File, error) {
	info, err := os.Lstat(s.auditPath)
	if os.IsNotExist(err) {
		created, createErr := privatefs.CreateFile(s.auditPath)
		if createErr != nil {
			return nil, createErr
		}
		created.Close()
		info, err = os.Lstat(s.auditPath)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("audit log must be a regular file; nothing was written")
	}
	f, err := os.OpenFile(s.auditPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, fmt.Errorf("audit log was replaced while it was opened; nothing was written")
	}
	// Every time, not once per file: a replacement can reuse the file
	// identity of the log it replaced, and audit events are human-scale.
	if err := privatefs.ProtectFile(s.auditPath); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Counters for the metrics endpoint. Atomic-free: all increments
// happen under a small mutex; the rates involved are human-scale.
type metrics struct {
	mu           sync.Mutex
	StartedAt    time.Time
	JoinsOK      int64
	JoinsFailed  int64
	LoginsOK     int64
	LoginsFailed int64
	RateLimited  int64

	PendingRefused int64
	PendingExpired int64

	MultiesEnrollOK       int64
	MultiesEnrollFailed   int64
	MultiesRevoked        int64 // removed because Multies said so
	MultiesRecheckRemoved int64 // removed because a check said not allowed
	MultiesExpiredRemoved int64
	MultiesChecksFailed   int64 // check batches Multies did not answer usably
	MultiesLeftSent       int64
	MultiesLeftFailed     int64
}

func (m *metrics) bump(field *int64) {
	m.mu.Lock()
	*field++
	m.mu.Unlock()
}
