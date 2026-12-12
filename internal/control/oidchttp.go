package control

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// oidcState binds one login round trip to the node waiting for approval and
// to the browser that confirmed the request on this origin.
type oidcState struct {
	NodeID      string
	Exp         time.Time
	Provider    *OIDCProvider
	BrowserHash [32]byte
	claimed     bool // retained through exchange so provider replacement can retire it
}

const maxPendingOIDCStates = 1024

// SetOIDC enables SSO login: joins without an auth key send the user
// through the provider instead of waiting for manual approval.
func (s *Server) SetOIDC(p *OIDCProvider) {
	s.oidcMu.Lock()
	if s.oidc != p {
		// Provider replacement is a permanent revocation boundary. Merely
		// comparing pointers on reads would revive old sessions if the old
		// provider object were installed again later.
		s.accounts.mu.Lock()
		s.accounts.byToken = nil
		s.accounts.pending = nil
		s.accounts.mu.Unlock()
		// Retirement is permanent even if the same provider object is later
		// installed again. In-flight exchanges retain a claimed state until
		// completion, so clearing this map also revokes their final approval.
		s.oidcStatesMu.Lock()
		s.oidcStates = make(map[string]oidcState)
		s.oidcStatesMu.Unlock()
	}
	s.oidc = p
	s.oidcMu.Unlock()
}

func (s *Server) oidcProvider() *OIDCProvider {
	s.oidcMu.Lock()
	defer s.oidcMu.Unlock()
	return s.oidc
}

// publicURL uses the operator-configured origin, never caller-controlled
// Host or forwarding headers. Join URLs can contain node credentials.
func (s *Server) publicURL(path string) string { return s.publicBase + path }

func (s *Server) oidcCookie(w http.ResponseWriter, token string, expiry time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: "mnet_oidc_login", Value: token, Path: "/oidc/", HttpOnly: true, Secure: strings.HasPrefix(s.publicBase, "https://"), SameSite: http.SameSiteLaxMode, Expires: expiry, MaxAge: maxAge})
}

// handleOIDCStart kicks off the login: the node must prove its identity
// with its join token, then the browser goes to the provider.
//
// The link is issued to whoever requested the enrollment and can be passed
// to anyone, so opening it (GET) only shows what is being asked. The login
// starts from that page's same-origin POST, and the callback is accepted
// only from the browser that made it. A signed-in person who is merely
// navigated to the link, or to a provider link someone else started, does
// not approve the device.
func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeErr(w, http.StatusMethodNotAllowed, "GET or POST only")
		return
	}
	if r.Method == http.MethodPost && !s.requireSameOrigin(w, r) {
		return
	}
	// Keep provider selection and state insertion in one retirement scope.
	// Provider calls are not made here; AuthURL only formats local metadata.
	s.oidcMu.Lock()
	p := s.oidc
	if p == nil {
		s.oidcMu.Unlock()
		writeErr(w, http.StatusNotFound, "sso is not configured")
		return
	}
	node, err := s.store.AuthorizeNode(r.URL.Query().Get("node_id"), r.URL.Query().Get("token"))
	if err != nil {
		s.oidcMu.Unlock()
		joinLoginFailure(w, http.StatusUnauthorized, "unknown node or token")
		return
	}
	if r.Method == http.MethodGet {
		s.oidcMu.Unlock()
		networkName := ""
		if network := s.store.Network(node.NetworkID); network != nil {
			networkName = network.Name
		}
		action := "/oidc/start?" + url.Values{"node_id": {r.URL.Query().Get("node_id")}, "token": {r.URL.Query().Get("token")}}.Encode()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// Under the default no-referrer policy a browser submits this
		// page's form with Origin: null, which the same-origin check on
		// that POST refuses. same-origin keeps the real Origin on it
		// and still sends nothing to the provider it redirects to.
		w.Header().Set("Referrer-Policy", "same-origin")
		fmt.Fprintf(w, deviceConfirmHTML, html.EscapeString(node.Name), html.EscapeString(networkName), html.EscapeString(action))
		return
	}
	state, browser := newOIDCState(), newOIDCState()
	s.oidcStatesMu.Lock()
	for k, st := range s.oidcStates {
		if !time.Now().Before(st.Exp) {
			delete(s.oidcStates, k)
		}
	}
	if len(s.oidcStates) >= maxPendingOIDCStates {
		s.oidcStatesMu.Unlock()
		s.oidcMu.Unlock()
		w.Header().Set("Retry-After", "60")
		joinLoginFailure(w, http.StatusTooManyRequests, "too many pending logins; try again later")
		return
	}
	exp := time.Now().Add(10 * time.Minute)
	s.oidcStates[state] = oidcState{NodeID: node.ID, Exp: exp, Provider: p, BrowserHash: sha256.Sum256([]byte(browser))}
	s.oidcStatesMu.Unlock()
	s.oidcMu.Unlock()
	s.oidcCookie(w, browser, exp, 600)
	http.Redirect(w, r, p.AuthURL(state, s.publicURL("/oidc/callback")), http.StatusSeeOther)
}

// handleOIDCCallback finishes the login: verified identity approves the
// waiting node.
func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if !oidcGET(w, r) {
		return
	}
	p := s.oidcProvider()
	if p == nil {
		writeErr(w, http.StatusNotFound, "sso is not configured")
		return
	}
	state := r.URL.Query().Get("state")
	var proof [32]byte
	cookie, cookieErr := r.Cookie("mnet_oidc_login")
	if cookieErr == nil {
		proof = sha256.Sum256([]byte(cookie.Value))
	}
	s.oidcStatesMu.Lock()
	st, ok := s.oidcStates[state]
	// A callback without the confirming browser's proof cannot complete or
	// consume that browser's login. Every matching attempt is one-use.
	if ok && !st.claimed && cookieErr == nil && subtle.ConstantTimeCompare(proof[:], st.BrowserHash[:]) == 1 {
		st.claimed = true
		s.oidcStates[state] = st
	} else {
		ok = false
	}
	s.oidcStatesMu.Unlock()
	if ok {
		s.oidcCookie(w, "", time.Unix(1, 0), -1)
		defer func() {
			s.oidcStatesMu.Lock()
			if s.oidcStates[state] == st {
				delete(s.oidcStates, state)
			}
			s.oidcStatesMu.Unlock()
		}()
	}
	if !ok || !time.Now().Before(st.Exp) || st.Provider != p {
		joinLoginFailure(w, http.StatusBadRequest, "login state unknown, expired or started in another browser; open the approval link again in this browser")
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		joinLoginFailure(w, http.StatusForbidden, "identity provider refused: "+e)
		return
	}
	claims, err := p.Exchange(r.Context(), r.URL.Query().Get("code"), s.publicURL("/oidc/callback"), state)
	if err != nil {
		joinLoginFailure(w, http.StatusForbidden, "login failed: "+err.Error())
		return
	}
	if err := s.approveOIDCState(state, st, claims); err != nil {
		var refusal *NetworkRefusal
		if errors.As(err, &refusal) {
			// The person is who they say and the server admits them; this
			// network's own list does not. Say so, since trying again
			// with the same account cannot work.
			who := claims.Email
			if who == "" {
				who = claims.Subject
			}
			s.audit(r, "sso_network_refused", who, st.NodeID+" "+refusal.NetworkID, false)
			networkRefusalPage(w, refusal.NetworkName)
			return
		}
		joinLoginFailure(w, http.StatusForbidden, "login state retired or approval unavailable; try connecting again")
		return
	}
	user := claims.Email
	if user == "" {
		user = claims.Subject
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, deviceApprovedHTML, html.EscapeString(user))
}

// The device name is chosen by whoever sent the request, so the page says so
// instead of presenting it as proof of whose device this is.
const deviceConfirmHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Approve device - Mnet</title><style>` + joinPageStyle + `button.button{border:0;font:inherit;font-weight:600;cursor:pointer}.subject{overflow-wrap:anywhere}@media(forced-colors:active){button,.button{border:1px solid ButtonText}:focus-visible{outline-color:Highlight}}</style></head><body><div class="shell"><header><svg aria-hidden="true" width="40" height="40" style="flex-shrink:0;vertical-align:middle;margin-right:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>Mnet</header><main class="card"><p class="eyebrow">Device enrollment</p><h1>Approve this device?</h1><p class="subject">A device calling itself <b>%s</b> is asking to join the network <b>%s</b>.</p><p>Continue only if you started this request yourself on that device. The name is chosen by whoever sent the request. If someone else sent you this link, close this tab.</p><form method="post" action="%s"><button class="button" type="submit">Continue to sign in and approve</button></form><p class="hint">Opening this page does not approve anything. After you continue, signing in with an allowed identity approves the device.</p></main></div></body></html>`

// Only the query-based authorization-code flow is supported. Reject other
// methods before allocating or consuming state.
func oidcGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeErr(w, http.StatusMethodNotAllowed, "GET only")
		return false
	}
	return true
}

// Final authorization and persistence serialize with SetOIDC. No provider
// network request runs under these locks. A completed approval is not undone
// by a later provider replacement; a replacement that wins rejects the flow.
func (s *Server) approveOIDCState(state string, attempt oidcState, claims *OIDCClaims) error {
	s.oidcMu.Lock()
	defer s.oidcMu.Unlock()
	if attempt.Provider == nil || attempt.Provider != s.oidc || claims == nil {
		return ErrUnauthorized
	}
	s.oidcStatesMu.Lock()
	current, ok := s.oidcStates[state]
	valid := ok && current == attempt && current.claimed && time.Now().Before(current.Exp)
	s.oidcStatesMu.Unlock()
	if !valid {
		return ErrUnauthorized
	}
	return s.store.ApproveNodeSignIn(attempt.NodeID, attempt.Provider.cfg.Issuer, claims)
}
