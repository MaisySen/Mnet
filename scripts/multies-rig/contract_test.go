//go:build multiesrig

package multiesrig

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The contract's shapes, checked against what actually crossed the wire.

var (
	idPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	b64Pattern   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	statePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)
)

func same(got []string, want ...string) bool {
	sortStrings(want)
	return strings.Join(got, ",") == strings.Join(want, ",")
}

func decoded32(s string) bool {
	if !b64Pattern.MatchString(s) {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(b) == 32
}

// sentence is a plain sentence for a person: not empty, no status number,
// no upstream operation name.
func sentence(s string) bool {
	return s != "" && strings.HasSuffix(s, ".") && !strings.Contains(s, "HTTP") && !strings.Contains(s, "Multies exchange") &&
		!strings.Contains(s, "Multies redeem") && !strings.Contains(s, "{")
}

type tally struct {
	seen   map[string]int
	bad    map[string][]string
	notes  map[string]map[string]int
	orders []string
}

func newTally() *tally {
	return &tally{seen: map[string]int{}, bad: map[string][]string{}, notes: map[string]map[string]int{}}
}

// remark counts something worth reporting that the contract allows.
func (t *tally) remark(route, what string) {
	if t.notes[route] == nil {
		t.notes[route] = map[string]int{}
	}
	t.notes[route][what]++
}

func (t *tally) saw(route string) {
	if _, ok := t.seen[route]; !ok {
		t.orders = append(t.orders, route)
	}
	t.seen[route]++
}

func (t *tally) fail(route, format string, args ...any) {
	if len(t.bad[route]) < 5 {
		t.bad[route] = append(t.bad[route], fmt.Sprintf(format, args...))
	}
}

func (t *tally) lines() []string {
	var out []string
	for _, r := range t.orders {
		var remarks []string
		for what, n := range t.notes[r] {
			remarks = append(remarks, fmt.Sprintf("%s x%d", what, n))
		}
		sortStrings(remarks)
		note := ""
		if len(remarks) > 0 {
			note = " (noted: " + strings.Join(remarks, "; ") + ")"
		}
		if len(t.bad[r]) == 0 {
			out = append(out, fmt.Sprintf("%s: %d exchanges, all as agreed%s", r, t.seen[r], note))
		} else {
			out = append(out, fmt.Sprintf("%s: %d exchanges, DIFFERS: %s%s", r, t.seen[r], strings.Join(t.bad[r], "; "), note))
		}
	}
	return out
}

// checkContract walks every recorded exchange and browser call. It returns
// one line per route; a route that differs is also a test error.
func (r *rig) checkContract() []string {
	tl := newTally()
	enrollKeys := map[string]bool{"pubkey": true, "name": true, "device_name": true, "platform": true, "nonce": true, "proof": true, "handoff": true, "add_code": true}

	for _, ex := range r.app.since(zeroTime, nil) {
		if ex.Status <= 0 {
			continue
		}
		req, resp := getJSON(ex.ReqBody), getJSON(ex.RespBody)
		switch {
		case ex.Path == "/api/multies/config":
			route := "phone GET /api/multies/config"
			tl.saw(route)
			if ex.Status != 200 || !same(keys(resp), "enabled", "multies_url") || resp["enabled"] != true {
				tl.fail(route, "%d %v", ex.Status, keys(resp))
			}
		case ex.Path == "/api/multies/enroll/begin":
			route := "phone POST /api/multies/enroll/begin"
			tl.saw(route)
			if !same(keys(req), "pubkey") {
				tl.fail(route, "request keys %v", keys(req))
			}
			switch ex.Status {
			case 200:
				if !same(keys(resp), "nonce", "server_key") || !decoded32(fmt.Sprint(resp["nonce"])) || !decoded32(fmt.Sprint(resp["server_key"])) {
					tl.fail(route, "answer %v", keys(resp))
				}
			case 429:
				if ex.RespHeader.Get("Retry-After") == "" {
					tl.fail(route, "429 without Retry-After")
				}
			default:
				tl.fail(route, "status %d", ex.Status)
			}
		case ex.Path == "/api/multies/enroll":
			route := "phone POST /api/multies/enroll"
			tl.saw(route)
			for k := range req {
				if !enrollKeys[k] {
					tl.fail(route, "request key %q", k)
				}
			}
			_, h := req["handoff"]
			_, c := req["add_code"]
			if h == c {
				tl.fail(route, "handoff %v add_code %v", h, c)
			}
			if hm, ok := req["handoff"].(map[string]any); ok && !same(keys(hm), "code", "verifier", "workspace_id", "state", "challenge", "redirect_uri") {
				tl.fail(route, "handoff keys %v", keys(hm))
			}
			if hm, ok := req["handoff"].(map[string]any); ok && hm["redirect_uri"] != "mnet://multies/callback" {
				tl.fail(route, "redirect_uri %v", hm["redirect_uri"])
			}
			switch ex.Status {
			case 200:
				if !same(keys(resp), "node_id", "node_token", "approved", "workspace_name", "owner_name") || resp["approved"] != true {
					tl.fail(route, "answer keys %v approved %v", keys(resp), resp["approved"])
				}
			case 403, 503, 500:
				msg, _ := resp["error"].(string)
				if !same(keys(resp), "error") || !sentence(msg) {
					tl.fail(route, "%d answer %v", ex.Status, keys(resp))
				}
			case 429:
				// Over a limit (per address, or control's cap on joins,
				// Addendum 3 H3 and L1). The app shows its own "busy" words.
				if !same(keys(resp), "error") || ex.RespHeader.Get("Retry-After") == "" {
					tl.fail(route, "429 answer %v without Retry-After", keys(resp))
				}
				tl.remark(route, fmt.Sprintf("429 %q", resp["error"]))
			default:
				tl.fail(route, "status %d", ex.Status)
			}
		case ex.Path == "/api/map" || ex.Path == "/api/join/status" || ex.Path == "/api/relay/ws":
			route := "phone " + ex.Method + " " + ex.Path
			tl.saw(route)
			if ex.Status == 401 || ex.Status == 403 {
				msg, _ := resp["error"].(string)
				switch {
				case ex.Status != 401:
				case msg == "node no longer authorized":
					// The phone reads only the status; the contract's words
					// for a removed device are "unknown node or token".
					tl.remark(route, `401 "node no longer authorized" (denied device)`)
				case msg != "unknown node or token":
					tl.fail(route, "401 says %q", msg)
				}
			}
			if ex.Status == 503 && ex.RespHeader.Get("Retry-After") == "" {
				tl.fail(route, "503 without Retry-After")
			}
			if ex.Path == "/api/join/status" && (ex.Query.Get("token") != "" || ex.ReqHeader.Get("X-Node-Token") == "" || ex.ReqHeader.Get("X-Node-ID") == "") {
				tl.fail(route, "the node credential is not in the headers (Addendum 3, 14)")
			}
			if ex.Path == "/api/map" && ex.Status == 200 && ex.RespSize <= keepBody {
				// A workspace network's map names every device's owner and
				// device, and never another device's enrollment id or token.
				network, _ := resp["network"].(map[string]any)
				self, _ := resp["self"].(map[string]any)
				if network["workspace_id"] == nil {
					break
				}
				if resp["workspace_name"] == nil || self["owner_id"] == nil || self["device_name"] == nil || self["platform"] == nil {
					tl.fail(route, "workspace map without workspace or self labels")
				}
				if !ex.Rewritten && fmt.Sprint(resp["valid_for_s"]) != "86400" {
					tl.fail(route, "workspace map valid_for_s %v, want 86400 (Addendum 3, 8)", resp["valid_for_s"])
				}
				peers, _ := resp["peers"].([]any)
				for _, p := range peers {
					pm, _ := p.(map[string]any)
					if pm["enrollment_id"] != nil || pm["token"] != nil || pm["node_token"] != nil {
						tl.fail(route, "a peer carries an enrollment id or a token")
					}
					if pm["owner_id"] == nil || pm["owner_name"] == nil || pm["device_name"] == nil || pm["platform"] == nil {
						tl.fail(route, "a peer without owner or device labels")
					}
				}
			}
		}
	}

	pubKeys := map[string]bool{}
	for _, ex := range r.app.since(zeroTime, pathIs("POST", "/api/multies/enroll")) {
		if pk, ok := getJSON(ex.ReqBody)["pubkey"].(string); ok {
			pubKeys[deviceKeyOf(pk)] = true
		}
	}
	enrollmentAnswer := []string{"enrollmentId", "userId", "userName", "workspaceId", "workspaceName", "deviceKey", "deviceName", "platform", "role"}
	for _, ex := range r.svc.since(zeroTime, nil) {
		if ex.Status <= 0 {
			continue
		}
		route := "control->Multies " + ex.Method + " " + ex.Path
		tl.saw(route)
		if ex.ReqHeader.Get("Authorization") != "Bearer "+r.secret {
			tl.fail(route, "no service secret")
		}
		if ex.ReqHeader.Get("Cookie") != "" || ex.ReqHeader.Get("Origin") != "" {
			tl.fail(route, "cookie or origin sent")
		}
		req, resp := getJSON(ex.ReqBody), getJSON(ex.RespBody)
		switch ex.Path {
		case "/api/mnet/service/exchange", "/api/mnet/service/redeem":
			if ex.Path == "/api/mnet/service/exchange" && !same(keys(req), "code", "verifier", "workspaceId", "deviceKey", "platform", "redirectUri", "state", "challenge") {
				tl.fail(route, "request keys %v", keys(req))
			}
			if ex.Path == "/api/mnet/service/redeem" && !same(keys(req), "code", "deviceKey", "deviceName", "platform") {
				tl.fail(route, "request keys %v", keys(req))
			}
			if !pubKeys[fmt.Sprint(req["deviceKey"])] {
				tl.fail(route, "deviceKey is not the SHA-256 of a key a phone sent")
			}
			switch ex.Status {
			case 200:
				if !same(keys(resp), enrollmentAnswer...) {
					tl.fail(route, "answer keys %v", keys(resp))
				}
				for _, k := range []string{"enrollmentId", "userId", "workspaceId"} {
					if !idPattern.MatchString(fmt.Sprint(resp[k])) {
						tl.fail(route, "%s not an identifier", k)
					}
				}
				if resp["deviceKey"] != req["deviceKey"] {
					tl.fail(route, "answer for another device key")
				}
			case 400, 403, 409:
			case 503:
				// A database failure: try again, the code is not used up
				// (Addendum 3, L3).
				tl.remark(route, "503 database failure")
			default:
				tl.fail(route, "refused with %d (control reads it as unreachable)", ex.Status)
			}
		case "/api/mnet/service/check":
			ids, _ := req["enrollmentIds"].([]any)
			if !same(keys(req), "enrollmentIds") || len(ids) == 0 || len(ids) > 200 {
				tl.fail(route, "request %v with %d ids", keys(req), len(ids))
			}
			if ex.Status != 200 {
				tl.fail(route, "status %d", ex.Status)
				break
			}
			results, _ := resp["results"].([]any)
			if !same(keys(resp), "results") || len(results) != len(ids) {
				tl.fail(route, "answer %v, %d results for %d ids", keys(resp), len(results), len(ids))
			}
			asked := map[string]int{}
			for _, id := range ids {
				asked[fmt.Sprint(id)]++
			}
			for _, x := range results {
				m, _ := x.(map[string]any)
				if !same(keys(m), "id", "allowed", "userId", "userName", "workspaceId", "role") {
					tl.fail(route, "result keys %v", keys(m))
				}
				if _, ok := m["allowed"].(bool); !ok {
					tl.fail(route, "allowed is not a boolean")
				}
				asked[fmt.Sprint(m["id"])]--
			}
			for id, n := range asked {
				if n != 0 {
					tl.fail(route, "id %s answered %d times too few", id, n)
				}
			}
		case "/api/mnet/service/left":
			if !same(keys(req), "enrollmentIds") || ex.Status != 200 || !same(keys(resp), "removed") {
				tl.fail(route, "request %v status %d answer %v", keys(req), ex.Status, keys(resp))
			}
			if _, ok := resp["removed"].(float64); !ok {
				tl.fail(route, "removed is not a number")
			}
		case "/api/mnet/service/state":
			if scopes := ex.Query["scope"]; len(scopes) != 1 || scopes[0] != stateScope {
				tl.fail(route, "scope %v", scopes)
			}
			if ex.Method == "GET" {
				switch {
				case ex.Status == 200 && ex.RespHeader.Get("X-Mnet-State-Exists") == "true":
					for _, h := range []string{"X-Mnet-State-Generation", "X-Mnet-State-Epoch", "X-Mnet-State-Write-Id", "X-Mnet-State-Sha256"} {
						if ex.RespHeader.Get(h) == "" {
							tl.fail(route, "no %s", h)
						}
					}
					if !strings.HasPrefix(string(ex.RespBody), "TU5T") || !strings.HasPrefix(ex.RespHeader.Get("Content-Type"), "text/plain") {
						tl.fail(route, "blob or content type")
					}
				case ex.Status == 200 && ex.RespHeader.Get("X-Mnet-State-Exists") == "false":
					if ex.RespSize != 0 {
						tl.fail(route, "exists false with a body")
					}
				default:
					tl.fail(route, "GET status %d", ex.Status)
				}
				break
			}
			h := ex.ReqHeader
			_, epoch := h["X-Mnet-State-Epoch"]
			claim := h.Get("X-Mnet-State-Claim")
			if _, err := strconv.Atoi(h.Get("X-Mnet-State-Base")); err != nil || epoch == (claim == "true") ||
				!statePattern.MatchString(h.Get("X-Mnet-State-Write-Id")) || !statePattern.MatchString(h.Get("X-Mnet-State-Writer")) {
				tl.fail(route, "PUT headers")
			}
			sum := sha256.Sum256(ex.ReqBody)
			if h.Get("X-Mnet-State-Sha256") != base64.RawURLEncoding.EncodeToString(sum[:]) {
				tl.fail(route, "checksum header does not match the body")
			}
			if !strings.HasPrefix(string(ex.ReqBody), "TU5T") || !b64Pattern.Match(ex.ReqBody) || len(ex.ReqBody) > 900000 {
				tl.fail(route, "blob shape (%d chars)", len(ex.ReqBody))
			}
			switch ex.Status {
			case 200:
				if !same(keys(resp), "generation", "epoch") {
					tl.fail(route, "answer %v", keys(resp))
				}
			case 409, 412, 503:
				e, _ := resp["error"].(map[string]any)
				if e == nil || !same(keys(e), "code", "message") {
					tl.fail(route, "%d error shape %v", ex.Status, keys(resp))
				}
				tl.remark(route, fmt.Sprintf("%d %v", ex.Status, e["code"]))
			default:
				tl.fail(route, "PUT status %d", ex.Status)
			}
		default:
			tl.fail(route, "a route outside the contract")
		}
	}

	for _, ex := range r.back.since(zeroTime, nil) {
		if ex.Status <= 0 {
			continue
		}
		route := "Multies->control " + ex.Method + " " + ex.Path
		tl.saw(route)
		req, resp := getJSON(ex.ReqBody), getJSON(ex.RespBody)
		if ex.Path == "/healthz" {
			if ex.ReqHeader.Get("Authorization") != "" || ex.ReqHeader.Get("Cookie") != "" {
				tl.fail(route, "wake call carries a credential")
			}
			continue
		}
		if ex.ReqHeader.Get("Authorization") != "Bearer "+r.secret {
			tl.fail(route, "no service secret")
		}
		switch ex.Path {
		case "/api/multies/presence":
			if !idPattern.MatchString(ex.Query.Get("workspace_id")) || len(ex.Query) != 1 {
				tl.fail(route, "query %v", ex.Query)
			}
			if ex.Status == 200 {
				devs, _ := resp["devices"].([]any)
				if !same(keys(resp), "devices") {
					tl.fail(route, "answer %v", keys(resp))
				}
				for _, d := range devs {
					m, _ := d.(map[string]any)
					if !same(keys(m), "enrollment_id", "online", "last_seen_ms", "mesh_ip") {
						tl.fail(route, "device keys %v", keys(m))
					}
				}
			} else if ex.Status != 503 {
				tl.fail(route, "status %d", ex.Status)
			}
		case "/api/multies/revoked":
			if !same(keys(req), "enrollment_ids") {
				tl.fail(route, "request %v", keys(req))
			}
			if ex.Status == 200 && !same(keys(resp), "removed") {
				tl.fail(route, "answer %v", keys(resp))
			}
		default:
			tl.fail(route, "a route outside the contract")
		}
	}

	r.mu.Lock()
	calls := append([]browserCall(nil), r.browser...)
	r.mu.Unlock()
	for _, c := range calls {
		m := getJSON(c.Body)
		switch {
		case c.Method == "POST" && c.Path == "/api/mnet/add-codes" && c.Status == 201:
			route := "browser POST /api/mnet/add-codes"
			tl.saw(route)
			code, _ := m["code"].(string)
			if !same(keys(m), "code", "expiresIn", "url") || m["expiresIn"] != float64(300) || m["url"] != r.appURL+"/mnet/add?c="+url.QueryEscape(code) {
				tl.fail(route, "answer %v expiresIn %v", keys(m), m["expiresIn"])
			}
		case c.Method == "GET" && strings.HasPrefix(c.Path, "/api/mnet/workspace-devices") && c.Status == 200:
			route := "browser GET /api/mnet/workspace-devices"
			tl.saw(route)
			if !same(keys(m), "devices", "canRemoveAll", "truncated") {
				tl.fail(route, "answer %v", keys(m))
			}
			devs, _ := m["devices"].([]any)
			for _, d := range devs {
				dm, _ := d.(map[string]any)
				if !same(keys(dm), "id", "deviceName", "platform", "userId", "userName", "mine", "online", "lastSeen") {
					tl.fail(route, "device keys %v", keys(dm))
				}
			}
		case c.Method == "DELETE" && strings.HasPrefix(c.Path, "/api/mnet/enrollments/") && c.Status == 200:
			route := "browser DELETE /api/mnet/enrollments/:id"
			tl.saw(route)
			if !same(keys(m), "removed") || m["removed"] != true {
				tl.fail(route, "answer %v", keys(m))
			}
		case c.Method == "POST" && strings.HasSuffix(c.Path, "/decision") && c.Status == 200:
			route := "browser POST /api/mnet/authorizations/:id/decision"
			tl.saw(route)
			to, _ := m["redirectTo"].(string)
			u, err := url.Parse(to)
			if err != nil || u.Scheme != "mnet" || u.Host != "multies" || u.Path != "/callback" || !same(keys(anyMap(u.Query())), "state", "workspaceId", "code") {
				tl.fail(route, "redirect %q", u)
			}
		}
	}
	out := tl.lines()
	for _, l := range out {
		if strings.Contains(l, "DIFFERS") {
			r.t.Errorf("contract: %s", l)
		}
	}
	return out
}

// zeroTime selects everything a tap recorded.
var zeroTime time.Time
