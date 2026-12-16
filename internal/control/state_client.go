package control

// The client of Multies' state routes, GET and PUT /api/mnet/service/state
// (contract Addendum 2 B). It has its own reading of statuses: the shared
// service call would turn 409, 412 and 413 into a refusal, and here they
// are decisions about whose write wins. Errors carry fixed reasons only:
// never the blob, the secret, a URL or upstream text.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"fintex.au/mnet/internal/multies"
)

const (
	stateReadTimeout  = 10 * time.Second
	stateWriteTimeout = 4 * time.Second
	// maxStateAnswer bounds a GET body, above the 900,000 character limit.
	maxStateAnswer = 1_000_000
	statePath      = "/api/mnet/service/state"
)

// stateErrKind says what a state call's failure means for the caller.
type stateErrKind int

const (
	// stateUnreachable: no usable answer. Never "empty", never a reason to
	// write.
	stateUnreachable stateErrKind = iota
	// stateMissing: Multies holds no state for the scope although devices
	// are enrolled (409 state_missing).
	stateMissing
	// stateSuperseded: another instance claimed the state (409).
	stateSuperseded
	// stateConflict: the stored generation is not the one written on (412).
	stateConflict
	// stateScopeLimit: Multies holds state for as many servers as it allows.
	stateScopeLimit
	// stateRefused: Multies refused the write as malformed or too large.
	stateRefused
)

// stateCallError is a failed state call. Reason is a fixed phrase.
type stateCallError struct {
	Kind       stateErrKind
	Status     int
	Reason     string
	Generation int64 // the head's numbers, on 409 superseded and 412
	Epoch      int64
}

func (e *stateCallError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("Multies state: %s (HTTP %d)", e.Reason, e.Status)
	}
	return "Multies state: " + e.Reason
}

// stateKindOf reports the kind of err, stateUnreachable for anything that
// is not a stateCallError.
func stateKindOf(err error) stateErrKind {
	var e *stateCallError
	if errors.As(err, &e) {
		return e.Kind
	}
	return stateUnreachable
}

func unreachableState(status int, reason string) error {
	return &stateCallError{Kind: stateUnreachable, Status: status, Reason: reason}
}

// stateClient calls one Multies origin for one scope.
type stateClient struct {
	base, secret, scope string
	http                *http.Client
	readTimeout         time.Duration
	writeTimeout        time.Duration
}

func newStateClient(baseURL, secret, scope string) (*stateClient, error) {
	// The same origin and secret rules as the service client.
	checked, err := multies.NewClient(baseURL, secret)
	if err != nil {
		return nil, err
	}
	if !ValidStateScope(scope) {
		return nil, errors.New("the state scope must be 1 to 63 lowercase letters, digits, dots and dashes, starting with a letter or digit")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.ResponseHeaderTimeout = stateReadTimeout
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &stateClient{
		base:   checked.URL(),
		secret: secret,
		scope:  scope,
		http: &http.Client{
			Transport: transport,
			// Redirects are never followed: the secret stays with Multies.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		readTimeout:  stateReadTimeout,
		writeTimeout: stateWriteTimeout,
	}, nil
}

func (c *stateClient) String() string   { return "Multies state client for " + c.base }
func (c *stateClient) GoString() string { return c.String() }

func (c *stateClient) url() string {
	return c.base + statePath + "?scope=" + url.QueryEscape(c.scope)
}

// stateRead is what GET answered.
type stateRead struct {
	exists     bool
	blob       string
	generation int64
	epoch      int64
	writeID    string
}

// stateErrorAnswer is Multies' error shape with the head's numbers beside
// it. Fields Multies adds are ignored.
type stateErrorAnswer struct {
	Error struct {
		Code string `json:"code" mnet:"required"`
	} `json:"error" mnet:"required"`
	Generation *int64 `json:"generation"`
	Epoch      *int64 `json:"epoch"`
}

func readStateError(res *http.Response) (stateErrorAnswer, bool) {
	var answer stateErrorAnswer
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	if err != nil || len(raw) > 4096 || multies.DecodeAnswer(raw, &answer) != nil {
		return answer, false
	}
	return answer, true
}

func positiveHeader(h http.Header, name string) (int64, bool) {
	v := h.Get(name)
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil && n >= 1 && strconv.FormatInt(n, 10) == v
}

func doneStatus(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusNotFound || code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500 || code < 200 || (code >= 300 && code < 400)
}

// get reads the newest stored state. Only 200 with X-Mnet-State-Exists:
// false means there is none. 409 state_missing is stateMissing; everything
// else that is not a whole, checksummed blob is stateUnreachable.
func (c *stateClient) get(ctx context.Context, force bool) (stateRead, error) {
	ctx, cancel := context.WithTimeout(ctx, c.readTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(), nil)
	if err != nil {
		return stateRead{}, unreachableState(0, "request could not be built")
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Accept", "text/plain")
	req.Header.Set("User-Agent", "mnet-control")
	if force {
		req.Header.Set("X-Mnet-State-Init", "force")
	}
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return stateRead{}, unreachableState(0, "timed out")
		}
		return stateRead{}, unreachableState(0, "no answer")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusOK:
	case res.StatusCode == http.StatusConflict:
		answer, ok := readStateError(res)
		if ok && answer.Error.Code == "state_missing" {
			return stateRead{}, &stateCallError{Kind: stateMissing, Status: res.StatusCode, Reason: "no state is stored although devices are enrolled"}
		}
		return stateRead{}, unreachableState(res.StatusCode, "unexpected answer")
	default:
		io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return stateRead{}, unreachableState(res.StatusCode, "no usable answer")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxStateAnswer+1))
	if err != nil {
		return stateRead{}, unreachableState(0, "answer cut short")
	}
	if len(body) > maxStateAnswer {
		return stateRead{}, unreachableState(0, "answer too large")
	}
	switch res.Header.Get("X-Mnet-State-Exists") {
	case "false":
		if len(body) != 0 {
			return stateRead{}, unreachableState(0, "answer not in the agreed shape")
		}
		return stateRead{exists: false}, nil
	case "true":
	default:
		return stateRead{}, unreachableState(0, "answer not in the agreed shape")
	}
	gen, okGen := positiveHeader(res.Header, "X-Mnet-State-Generation")
	epoch, okEpoch := positiveHeader(res.Header, "X-Mnet-State-Epoch")
	writeID := res.Header.Get("X-Mnet-State-Write-Id")
	if !okGen || !okEpoch || writeID == "" || len(body) == 0 || len(body) > stateMaxChars {
		return stateRead{}, unreachableState(0, "answer not in the agreed shape")
	}
	if stateChecksum(string(body)) != res.Header.Get("X-Mnet-State-Sha256") {
		return stateRead{}, unreachableState(0, "checksum does not match")
	}
	return stateRead{exists: true, blob: string(body), generation: gen, epoch: epoch, writeID: writeID}, nil
}

// statePut is one write. Exactly one of a normal write (Epoch) and a claim.
type statePut struct {
	base    int64
	epoch   int64
	claim   bool
	writeID string
	writer  string
	blob    string
}

// put sends one try of p and returns the stored generation and epoch.
func (c *stateClient) put(ctx context.Context, p statePut) (int64, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, c.writeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.url(), bytes.NewReader([]byte(p.blob)))
	if err != nil {
		return 0, 0, unreachableState(0, "request could not be built")
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mnet-control")
	req.Header.Set("X-Mnet-State-Base", strconv.FormatInt(p.base, 10))
	if p.claim {
		req.Header.Set("X-Mnet-State-Claim", "true")
	} else {
		req.Header.Set("X-Mnet-State-Epoch", strconv.FormatInt(p.epoch, 10))
	}
	req.Header.Set("X-Mnet-State-Write-Id", p.writeID)
	req.Header.Set("X-Mnet-State-Writer", p.writer)
	req.Header.Set("X-Mnet-State-Sha256", stateChecksum(p.blob))
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return 0, 0, unreachableState(0, "timed out")
		}
		return 0, 0, unreachableState(0, "no answer")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusOK:
		var answer struct {
			Generation *int64 `json:"generation" mnet:"required"`
			Epoch      *int64 `json:"epoch" mnet:"required"`
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 4097))
		if err != nil || len(raw) > 4096 || multies.DecodeAnswer(raw, &answer) != nil || answer.Generation == nil || answer.Epoch == nil || *answer.Generation < 1 || *answer.Epoch < 1 {
			return 0, 0, unreachableState(0, "answer not in the agreed shape")
		}
		return *answer.Generation, *answer.Epoch, nil
	case res.StatusCode == http.StatusConflict || res.StatusCode == http.StatusPreconditionFailed:
		answer, ok := readStateError(res)
		if !ok {
			return 0, 0, unreachableState(res.StatusCode, "answer not in the agreed shape")
		}
		head := func(kind stateErrKind, reason string) error {
			e := &stateCallError{Kind: kind, Status: res.StatusCode, Reason: reason}
			if answer.Generation != nil {
				e.Generation = *answer.Generation
			}
			if answer.Epoch != nil {
				e.Epoch = *answer.Epoch
			}
			return e
		}
		switch {
		case res.StatusCode == http.StatusConflict && answer.Error.Code == "state_superseded":
			return 0, 0, head(stateSuperseded, "another server has taken over this state")
		case res.StatusCode == http.StatusConflict && answer.Error.Code == "state_scope_limit":
			return 0, 0, head(stateScopeLimit, "Multies keeps state for too many servers")
		case res.StatusCode == http.StatusPreconditionFailed && answer.Error.Code == "state_conflict":
			return 0, 0, head(stateConflict, "the stored state changed since it was read")
		}
		return 0, 0, unreachableState(res.StatusCode, "unexpected answer")
	case doneStatus(res.StatusCode):
		io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return 0, 0, unreachableState(res.StatusCode, "no usable answer")
	default:
		io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return 0, 0, &stateCallError{Kind: stateRefused, Status: res.StatusCode, Reason: "write refused"}
	}
}
