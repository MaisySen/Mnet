package multies

// Client is mnet-control's caller of the Multies service routes under
// /api/mnet/service/. Every call carries the shared service secret and
// nothing else: no cookie, no browser session, no person's credential.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// MaxCheckBatch is the most enrollment IDs one check or left call names.
	MaxCheckBatch = 200
	// callTimeout bounds one service call from dial to the last body byte.
	callTimeout = 10 * time.Second
	// MinSecretLength is the shortest service secret accepted.
	MinSecretLength = 16
	maxSecretLength = 1024
	maxEnrollBody   = 16 << 10
	// A check answer carries each device's sharing: up to 50 grants and 8 KB
	// of Always allow entries for each of MaxCheckBatch enrollments. An answer
	// refused for its size would count as no answer, and enough of those
	// pause every device.
	maxCheckBody   = 8 << 20
	maxDeviceBody  = 1 << 20
	maxRequestBody = 64 << 10
)

// Client calls one configured Multies origin. Build it with NewClient.
type Client struct {
	base   string
	secret string
	http   *http.Client
}

// NewClient accepts an https origin with nothing after the host, or plain
// http for a Multies running on this machine (127.0.0.1, ::1 or localhost)
// during development. The secret is 16 to 1024 printable characters without
// spaces. Errors never repeat the secret. Redirects are not followed, so
// the secret is only ever sent to this origin.
func NewClient(baseURL, secret string) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("the Multies address must be an origin such as https://multies.example, with no path, query or user name")
	}
	host := u.Hostname()
	local := host == "127.0.0.1" || host == "::1" || host == "localhost"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return nil, errors.New("the Multies address must use https (plain http is allowed only for a Multies on this machine)")
	}
	if len(secret) < MinSecretLength || len(secret) > maxSecretLength {
		return nil, fmt.Errorf("the Multies service secret must be %d to %d characters", MinSecretLength, maxSecretLength)
	}
	for i := 0; i < len(secret); i++ {
		if secret[i] <= ' ' || secret[i] > '~' {
			return nil, errors.New("the Multies service secret must be printable characters without spaces")
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.ResponseHeaderTimeout = callTimeout
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &Client{
		base:   u.Scheme + "://" + u.Host,
		secret: secret,
		http: &http.Client{
			Transport: transport,
			Timeout:   callTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// URL is the configured Multies origin, without a trailing slash.
func (c *Client) URL() string { return c.base }

// String never shows the secret.
func (c *Client) String() string { return "Multies client for " + c.base }

// GoString never shows the secret.
func (c *Client) GoString() string { return c.String() }

// Refused is a service call Multies answered with a decision against it.
// Status is the HTTP status; no body text is kept.
type Refused struct {
	Op     string
	Status int
	Code   string // Multies' error code, read only for the refusals it names
}

func (e *Refused) Error() string {
	return fmt.Sprintf("Multies %s refused with HTTP %d", e.Op, e.Status)
}

// Is reports Multies' 403 for a workspace without Mnet as ErrWorkspaceOff.
func (e *Refused) Is(target error) bool {
	return target == ErrWorkspaceOff && e.Status == http.StatusForbidden && e.Code == codeWorkspaceOff
}

// codeWorkspaceOff is Multies' error code for a workspace whose operator has
// not turned Mnet on (the workspace flag mnetEnroll).
const codeWorkspaceOff = "mnet_workspace_off"

// refusalCode reads only error.code from a Multies error body; anything
// else in it, including the message, is left out of the error.
func refusalCode(body []byte) string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || len(e.Error.Code) > 64 {
		return ""
	}
	return e.Error.Code
}

// Unreachable is a service call that got no usable answer. Status is the
// HTTP status, or 0 when there was no response or the body was unusable.
type Unreachable struct {
	Op     string
	Status int
	Reason string
}

func (e *Unreachable) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("Multies %s: HTTP %d", e.Op, e.Status)
	}
	return "Multies " + e.Op + ": " + e.Reason
}

func (e *Unreachable) Is(target error) bool { return target == ErrUnavailable }

// call posts body to path and decodes a 2xx answer into out with
// DecodeAnswer: a field Multies added is ignored, a missing required field,
// a wrong type or a duplicate key is not. HTTP 401, 404, 408, 429, every
// 5xx, redirects and broken answers are Unreachable: they say nothing about
// the device. Other 4xx are Refused.
func (c *Client) call(ctx context.Context, op, path string, body, out any, limit int64) error {
	data, err := c.fetch(ctx, op, path, body, limit)
	if err != nil {
		return err
	}
	if DecodeAnswer(data, out) != nil {
		return &Unreachable{Op: op, Reason: "answer not in the agreed shape"}
	}
	return nil
}

// fetch is call without the decoding: the body of a 2xx answer.
func (c *Client) fetch(ctx context.Context, op, path string, body any, limit int64) ([]byte, error) {
	if c == nil || c.http == nil || ctx == nil {
		return nil, &Unreachable{Op: op, Reason: "not configured"}
	}
	raw, err := json.Marshal(body)
	if err != nil || len(raw) > maxRequestBody {
		return nil, &Unreachable{Op: op, Reason: "request too large"}
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(raw))
	if err != nil {
		return nil, &Unreachable{Op: op, Reason: "request could not be built"}
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mnet-control")
	res, err := c.http.Do(req)
	if err != nil {
		// The transport error can quote the request URL; keep it out.
		reason := "no answer"
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "timed out"
		}
		return nil, &Unreachable{Op: op, Reason: reason}
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
	case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusNotFound, res.StatusCode == http.StatusRequestTimeout, res.StatusCode == http.StatusTooManyRequests, res.StatusCode >= 500, res.StatusCode < 400:
		io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil, &Unreachable{Op: op, Status: res.StatusCode}
	default:
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return nil, &Refused{Op: op, Status: res.StatusCode, Code: refusalCode(body)}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, &Unreachable{Op: op, Reason: "answer unreadable or too large"}
	}
	return data, nil
}

// Enroll implements Enroller: service/exchange for a handoff, service/redeem
// for an add code. The answer is checked by Policy.AuthorizeEnrollment.
func (c *Client) Enroll(ctx context.Context, req EnrollmentRequest) (Enrollment, error) {
	var out Enrollment
	if req.Handoff != nil {
		h := req.Handoff
		body := map[string]string{
			"code": h.Code, "verifier": h.Verifier, "workspaceId": h.WorkspaceID, "deviceKey": req.DeviceKey,
			"platform": req.Platform, "redirectUri": h.RedirectURI, "state": h.State, "challenge": h.Challenge,
		}
		err := c.call(ctx, "exchange", "/api/mnet/service/exchange", body, &out, maxEnrollBody)
		return out, err
	}
	body := map[string]string{"code": req.AddCode, "deviceKey": req.DeviceKey, "deviceName": req.DeviceName, "platform": req.Platform}
	err := c.call(ctx, "redeem", "/api/mnet/service/redeem", body, &out, maxEnrollBody)
	return out, err
}

// CheckResult is Multies' current answer for one enrollment.
type CheckResult struct {
	ID          string `json:"id"`
	Allowed     bool   `json:"allowed"`
	UserID      string `json:"userId"`
	UserName    string `json:"userName"`
	WorkspaceID string `json:"workspaceId"`
	Role        string `json:"role"`
	// Sharing is what the device shares, or nil when Multies sent none or
	// one that is not well formed. That never makes the answer unusable.
	Sharing *Sharing `json:"-"`
}

type checkAnswer struct {
	Results []struct {
		ID          string          `json:"id" mnet:"required"`
		Allowed     *bool           `json:"allowed" mnet:"required"`
		UserID      string          `json:"userId"`
		UserName    string          `json:"userName"`
		WorkspaceID string          `json:"workspaceId"`
		Role        string          `json:"role"`
		Sharing     json.RawMessage `json:"sharing"`
	} `json:"results" mnet:"required"`
}

// Check asks Multies whether each enrollment is still allowed. It returns
// one result per requested ID. An answer that leaves an ID out, names one
// twice, adds one or has no explicit allowed value is Unreachable, never a
// denial: only an explicit allowed:false denies.
func (c *Client) Check(ctx context.Context, ids []string) (map[string]CheckResult, error) {
	if len(ids) == 0 || len(ids) > MaxCheckBatch {
		return nil, &Unreachable{Op: "check", Reason: "batch size out of range"}
	}
	var answer checkAnswer
	if err := c.call(ctx, "check", "/api/mnet/service/check", map[string][]string{"enrollmentIds": ids}, &answer, maxCheckBody); err != nil {
		return nil, err
	}
	asked := make(map[string]bool, len(ids))
	for _, id := range ids {
		asked[id] = true
	}
	out := make(map[string]CheckResult, len(ids))
	for _, r := range answer.Results {
		if !asked[r.ID] || r.Allowed == nil {
			return nil, &Unreachable{Op: "check", Reason: "answer not in the agreed shape"}
		}
		if _, twice := out[r.ID]; twice {
			return nil, &Unreachable{Op: "check", Reason: "answer not in the agreed shape"}
		}
		result := CheckResult{ID: r.ID, Allowed: *r.Allowed, UserID: r.UserID, UserName: CleanLabel(r.UserName, maxLabel), WorkspaceID: r.WorkspaceID, Role: r.Role}
		if *r.Allowed && len(r.Sharing) > 0 {
			result.Sharing, _ = ParseSharing(r.Sharing)
		}
		out[r.ID] = result
	}
	if len(out) != len(asked) {
		return nil, &Unreachable{Op: "check", Reason: "answer left enrollments out"}
	}
	return out, nil
}

// Left tells Multies these enrollments ended on the Mnet side (the device
// left, an operator removed it, or its key expired). It returns how many
// Multies marked removed.
func (c *Client) Left(ctx context.Context, ids []string) (int, error) {
	if len(ids) == 0 || len(ids) > MaxCheckBatch {
		return 0, &Unreachable{Op: "left", Reason: "batch size out of range"}
	}
	var answer struct {
		Removed *int `json:"removed" mnet:"required"`
	}
	if err := c.call(ctx, "left", "/api/mnet/service/left", map[string][]string{"enrollmentIds": ids}, &answer, maxEnrollBody); err != nil {
		return 0, err
	}
	if answer.Removed == nil || *answer.Removed < 0 {
		return 0, &Unreachable{Op: "left", Reason: "answer not in the agreed shape"}
	}
	return *answer.Removed, nil
}

var _ Enroller = (*Client)(nil)
