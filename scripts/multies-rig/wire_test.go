//go:build multiesrig

package multiesrig

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// exchange is one request through a tap and what came back.
type exchange struct {
	Tap        string
	At, Done   time.Time
	Method     string
	Path       string
	Query      url.Values
	ReqHeader  http.Header
	ReqBody    []byte
	Rewritten  bool // the rig changed the answer on its way (see tap.rewriteMap)
	Status     int  // 0 while waiting; -1 when no answer was given (target down)
	RespHeader http.Header
	RespBody   []byte
	RespSize   int
}

// gate holds the first request it matches until the test decides.
type gate struct {
	match   func(*http.Request) bool
	used    bool
	arrived chan struct{}
	decide  chan bool // true: send it on; false: drop it
}

// tap is a recording reverse proxy on 127.0.0.1.
type tap struct {
	name string
	ln   net.Listener
	srv  *http.Server
	tr   *http.Transport

	mu     sync.Mutex
	target *url.URL
	down   bool
	log    []*exchange
	gates  []*gate
	drops  []func(*http.Request) bool
	// mapValidity, when set, replaces valid_for_s in every map answer.
	mapValidity int
	// relayOff refuses new relay connections; relayCut ends the open ones.
	relayOff bool
	relayCut context.Context
	cutRelay context.CancelFunc
}

const keepBody = 256 << 10

func newTap(t *testing.T, name string) *tap { return newTapOn(t, name, 0) }

// newTapOn listens on one chosen loopback port (0: any free one).
func newTapOn(t *testing.T, name string, port int) *tap {
	t.Helper()
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	tp := &tap{name: name, ln: ln, tr: &http.Transport{MaxIdleConnsPerHost: 64, IdleConnTimeout: 30 * time.Second}}
	tp.relayCut, tp.cutRelay = context.WithCancel(context.Background())
	tp.srv = &http.Server{Handler: tp, ReadHeaderTimeout: 10 * time.Second}
	go tp.srv.Serve(ln)
	return tp
}

func (tp *tap) url() string { return "http://" + tp.ln.Addr().String() }

func (tp *tap) close() {
	tp.srv.Close()
	tp.tr.CloseIdleConnections()
}

func (tp *tap) setTarget(raw string) {
	u, _ := url.Parse(raw)
	tp.mu.Lock()
	tp.target = u
	tp.mu.Unlock()
	tp.tr.CloseIdleConnections()
}

// setDown makes the tap drop every new request without an answer.
func (tp *tap) setDown(down bool) {
	tp.mu.Lock()
	tp.down = down
	tp.mu.Unlock()
}

// drop makes the tap give no answer to every request match accepts, until
// clearDrops.
func (tp *tap) drop(match func(*http.Request) bool) {
	tp.mu.Lock()
	tp.drops = append(tp.drops, match)
	tp.mu.Unlock()
}

// rewriteMap makes every map answered from now on say valid_for_s = seconds
// (0: leave maps alone), as a control build with a short map lifetime would.
func (tp *tap) rewriteMap(seconds int) {
	tp.mu.Lock()
	tp.mapValidity = seconds
	tp.mu.Unlock()
}

// setRelay takes the relay away from every device (off: new relay
// connections get no answer and open ones end) or gives it back, so that
// traffic that still flows between devices can only be direct.
func (tp *tap) setRelay(on bool) {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	tp.relayOff = !on
	if on {
		tp.relayCut, tp.cutRelay = context.WithCancel(context.Background())
	} else {
		tp.cutRelay()
	}
}

func (tp *tap) clearDrops() {
	tp.mu.Lock()
	tp.drops = nil
	tp.mu.Unlock()
}

// hold adds a gate for the next request match accepts.
func (tp *tap) hold(match func(*http.Request) bool) *gate {
	g := &gate{match: match, arrived: make(chan struct{}), decide: make(chan bool, 1)}
	tp.mu.Lock()
	tp.gates = append(tp.gates, g)
	tp.mu.Unlock()
	return g
}

func (tp *tap) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	r.Body.Close()
	ex := &exchange{Tap: tp.name, At: time.Now(), Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(),
		ReqHeader: r.Header.Clone(), ReqBody: body}
	tp.mu.Lock()
	tp.log = append(tp.log, ex)
	var g *gate
	for _, cand := range tp.gates {
		if !cand.used && cand.match(r) {
			cand.used, g = true, cand
			break
		}
	}
	tp.mu.Unlock()
	if g != nil {
		close(g.arrived)
		if !<-g.decide {
			tp.finish(ex, -1, nil, nil, 0)
			panic(http.ErrAbortHandler)
		}
		// The caller may have died meanwhile; a held request still goes on,
		// as one already on the wire would.
		r = r.WithContext(context.WithoutCancel(r.Context()))
	}
	tp.mu.Lock()
	target, down := tp.target, tp.down
	for _, d := range tp.drops {
		if d(r) {
			down = true
		}
	}
	relayCut := tp.relayCut
	if r.URL.Path == "/api/relay/ws" {
		down = down || tp.relayOff
	}
	tp.mu.Unlock()
	if r.URL.Path == "/api/relay/ws" {
		ctx, cancel := context.WithCancel(r.Context())
		stop := context.AfterFunc(relayCut, cancel)
		defer stop()
		defer cancel()
		r = r.WithContext(ctx)
	}
	if target == nil || down {
		tp.finish(ex, -1, nil, nil, 0)
		panic(http.ErrAbortHandler)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	rw := &recWriter{ResponseWriter: w, tp: tp, ex: ex}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			// The caller's own forwarded address goes on, as a front proxy's
			// would; control trusts it only from 127.0.0.1.
			if v := pr.In.Header["X-Forwarded-For"]; v != nil {
				pr.Out.Header["X-Forwarded-For"] = v
			}
		},
		ModifyResponse: func(res *http.Response) error {
			tp.mu.Lock()
			seconds := tp.mapValidity
			tp.mu.Unlock()
			if seconds == 0 || res.StatusCode != 200 || res.Request.URL.Path != "/api/map" {
				return nil
			}
			raw, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				return err
			}
			var m map[string]any
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if dec.Decode(&m) == nil && m["valid_for_s"] != nil {
				m["valid_for_s"] = seconds
				raw, _ = json.Marshal(m)
				tp.mu.Lock()
				ex.Rewritten = true
				tp.mu.Unlock()
			}
			res.Body = io.NopCloser(bytes.NewReader(raw))
			res.ContentLength = int64(len(raw))
			res.Header.Set("Content-Length", fmt.Sprint(len(raw)))
			return nil
		},
		Transport:     tp.tr,
		FlushInterval: -1,
		ErrorHandler: func(http.ResponseWriter, *http.Request, error) {
			// The target is down or went away: no answer at all.
			tp.finish(ex, -1, nil, nil, 0)
			panic(http.ErrAbortHandler)
		},
	}
	proxy.ServeHTTP(rw, r)
	rw.done()
}

func (tp *tap) finish(ex *exchange, status int, h http.Header, body []byte, size int) {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if ex.Status != 0 && status != -1 {
		return
	}
	ex.Status, ex.RespHeader, ex.RespBody, ex.RespSize, ex.Done = status, h, body, size, time.Now()
}

type recWriter struct {
	http.ResponseWriter
	tp     *tap
	ex     *exchange
	status int
	buf    bytes.Buffer
	size   int
}

func (w *recWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *recWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.size += len(b)
	if w.buf.Len() < keepBody {
		w.buf.Write(b[:min(len(b), keepBody-w.buf.Len())])
	}
	return w.ResponseWriter.Write(b)
}

func (w *recWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *recWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *recWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.status = http.StatusSwitchingProtocols
	w.tp.finish(w.ex, w.status, w.Header().Clone(), nil, 0)
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func (w *recWriter) done() {
	if w.status == http.StatusSwitchingProtocols {
		return
	}
	w.tp.finish(w.ex, w.status, w.Header().Clone(), append([]byte(nil), w.buf.Bytes()...), w.size)
}

// since returns a copy of the exchanges recorded at or after from that
// match f (nil: all).
func (tp *tap) since(from time.Time, f func(*exchange) bool) []exchange {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	var out []exchange
	for _, ex := range tp.log {
		if ex.At.Before(from) {
			continue
		}
		if f == nil || f(ex) {
			out = append(out, *ex)
		}
	}
	return out
}

// statuses counts answer statuses, for evidence.
func statuses(list []exchange) string {
	counts := map[int]int{}
	var order []int
	for _, ex := range list {
		if _, ok := counts[ex.Status]; !ok {
			order = append(order, ex.Status)
		}
		counts[ex.Status]++
	}
	var parts []string
	for _, s := range order {
		label := fmt.Sprint(s)
		switch s {
		case -1:
			label = "no-answer"
		case 0:
			label = "open"
		}
		parts = append(parts, fmt.Sprintf("%s x%d", label, counts[s]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// byNode picks the phone requests made with one node's credential.
func byNode(nodeID string) func(*exchange) bool {
	return func(ex *exchange) bool {
		return ex.ReqHeader.Get("X-Node-ID") == nodeID || ex.Query.Get("node_id") == nodeID
	}
}

func pathIs(method, path string) func(*exchange) bool {
	return func(ex *exchange) bool { return ex.Method == method && ex.Path == path }
}

func both(a, b func(*exchange) bool) func(*exchange) bool {
	return func(ex *exchange) bool { return a(ex) && b(ex) }
}
