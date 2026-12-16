package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strings"
)

// SignInRule is one network's own list of who may add a device to it by
// signing in. It only narrows: a person must first pass the server's rule
// (OIDCConfig) and then, if the device's network has a rule, match it too,
// by the same test: an exact subject, or a verified email address at an
// exact domain. A network with two empty lists has no rule.
type SignInRule struct {
	AllowedEmailDomains []string `json:"allowed_email_domains"`
	AllowedSubjects     []string `json:"allowed_subjects"`
}

// One network's rule is typed by a person, so it is small.
const (
	maxSignInDomains      = 64
	maxSignInSubjects     = 256
	maxSignInDomainBytes  = 253
	maxSignInSubjectBytes = 255
)

func (r SignInRule) empty() bool { return len(r.AllowedEmailDomains)+len(r.AllowedSubjects) == 0 }

func (r SignInRule) admits(c *OIDCClaims) bool {
	return r.empty() || identityMatches(r.AllowedSubjects, r.AllowedEmailDomains, c)
}

func (r SignInRule) clone() SignInRule {
	return SignInRule{AllowedEmailDomains: append([]string{}, r.AllowedEmailDomains...), AllowedSubjects: append([]string{}, r.AllowedSubjects...)}
}

// identityMatches is the one admission test, used for the server's rule and
// for a network's. A subject is exact within the issuer. An email counts
// only when the provider says it is verified, and only its whole domain.
func identityMatches(subjects, domains []string, c *OIDCClaims) bool {
	if slices.Contains(subjects, c.Subject) {
		return true
	}
	if !c.EmailVerified {
		return false
	}
	local, domain, ok := strings.Cut(c.Email, "@")
	if !ok || local == "" || strings.Contains(domain, "@") {
		return false
	}
	for _, allowed := range domains {
		if strings.EqualFold(domain, allowed) {
			return true
		}
	}
	return false
}

// cleanEmailDomain returns the exact domain a rule may name, lower case.
func cleanEmailDomain(raw string) (string, bool) {
	domain := strings.ToLower(strings.TrimSpace(raw))
	if domain == "" || strings.ContainsAny(domain, "@/*: \t\r\n") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", false
	}
	return domain, true
}

// cleanSignInRule checks a rule before it is stored and returns its own
// copy, with domains in lower case and repeats removed. A list that could
// never match, or that nobody could read, is refused, not stored.
func cleanSignInRule(rule SignInRule) (SignInRule, error) {
	out := SignInRule{AllowedEmailDomains: []string{}, AllowedSubjects: []string{}}
	if len(rule.AllowedEmailDomains) > maxSignInDomains || len(rule.AllowedSubjects) > maxSignInSubjects {
		return out, fmt.Errorf("a network can list at most %d email domains and %d account IDs", maxSignInDomains, maxSignInSubjects)
	}
	for _, raw := range rule.AllowedEmailDomains {
		domain, ok := cleanEmailDomain(raw)
		if !ok || len(domain) > maxSignInDomainBytes {
			return out, errors.New("an email domain must look like example.com, with no @, spaces or wildcards")
		}
		if !slices.Contains(out.AllowedEmailDomains, domain) {
			out.AllowedEmailDomains = append(out.AllowedEmailDomains, domain)
		}
	}
	for _, subject := range rule.AllowedSubjects {
		if subject == "" || len(subject) > maxSignInSubjectBytes || strings.ContainsFunc(subject, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return out, fmt.Errorf("an account ID cannot be empty, longer than %d characters or hold a line break", maxSignInSubjectBytes)
		}
		if !slices.Contains(out.AllowedSubjects, subject) {
			out.AllowedSubjects = append(out.AllowedSubjects, subject)
		}
	}
	return out, nil
}

// ErrNotAllowedOnNetwork refuses a signed-in person the device's network
// does not list. errors.As to *NetworkRefusal names the network.
var ErrNotAllowedOnNetwork = errors.New("this account is not allowed on this network")

// NetworkRefusal says which network's rule refused a signed-in person.
type NetworkRefusal struct{ NetworkID, NetworkName string }

func (e *NetworkRefusal) Error() string { return ErrNotAllowedOnNetwork.Error() }

func (e *NetworkRefusal) Is(target error) bool { return target == ErrNotAllowedOnNetwork }

// NetworkSignInRule returns a copy of one network's rule, by ID or name.
// A network without one gives two empty lists.
func (s *Store) NetworkSignInRule(networkID string) (SignInRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.findNetworkLocked(networkID)
	if n == nil {
		return SignInRule{}, ErrNotFound
	}
	return s.data.NetworkSSO[n.ID].clone(), nil
}

// SetNetworkSignInRule replaces one network's rule. Two empty lists remove
// it, and the network again admits everyone the server's rule admits.
// Devices already approved stay approved: the rule is asked at sign-in.
func (s *Store) SetNetworkSignInRule(networkID string, rule SignInRule) error {
	rule, err := cleanSignInRule(rule)
	end, werr := s.beginWrite()
	if werr != nil {
		return werr
	}
	defer end()
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.findNetworkLocked(networkID)
	if n == nil {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	previous, had := s.data.NetworkSSO[n.ID]
	mapWasNil := s.data.NetworkSSO == nil
	if rule.empty() {
		delete(s.data.NetworkSSO, n.ID)
	} else {
		if s.data.NetworkSSO == nil {
			s.data.NetworkSSO = map[string]SignInRule{}
		}
		s.data.NetworkSSO[n.ID] = rule
	}
	return s.commitLocked(func() {
		if had {
			s.data.NetworkSSO[n.ID] = previous
		} else {
			delete(s.data.NetworkSSO, n.ID)
		}
		if mapWasNil {
			s.data.NetworkSSO = nil
		}
	})
}

// ApproveNodeSignIn approves a waiting device for a person the provider
// verified, unless the device's network has a rule that does not list
// them. The rule is read under the same lock as the approval, so a rule
// saved first is never missed.
func (s *Store) ApproveNodeSignIn(nodeID, issuer string, claims *OIDCClaims) error {
	if claims == nil || issuer == "" || claims.Subject == "" {
		return fmt.Errorf("verified issuer and subject required")
	}
	user := claims.Email
	if user == "" {
		user = claims.Subject
	}
	return s.approveNode(nodeID, &user, &ApprovalIdentity{Issuer: issuer, Subject: claims.Subject}, claims)
}

// handleAdminNetworkSSO reads (GET ?network_id=) or replaces (PUT) one
// network's sign-in rule. Both answer {network_id, allowed_email_domains,
// allowed_subjects} as stored. PUT needs all three keys and nothing else.
func (s *Server) handleAdminNetworkSSO(w http.ResponseWriter, r *http.Request) {
	answer := func(id string) {
		rule, err := s.store.NetworkSignInRule(id)
		if err != nil {
			writeErr(w, http.StatusNotFound, "unknown network")
			return
		}
		writeJSON(w, http.StatusOK, struct {
			NetworkID string `json:"network_id"`
			SignInRule
		}{id, rule})
	}
	switch r.Method {
	case http.MethodGet:
		network := s.store.Network(r.URL.Query().Get("network_id"))
		if network == nil {
			writeErr(w, http.StatusNotFound, "unknown network")
			return
		}
		answer(network.ID)
	case http.MethodPut:
		defer r.Body.Close()
		var body struct {
			NetworkID string
			Rule      SignInRule
		}
		// Lists start non-nil so a JSON null, which is refused, cannot pass as empty.
		err := decodeStrictObject(json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)), map[string]any{
			"network_id": &body.NetworkID, "allowed_email_domains": &body.Rule.AllowedEmailDomains, "allowed_subjects": &body.Rule.AllowedSubjects,
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, "Invalid request. Send network_id, allowed_email_domains and allowed_subjects (lists of text) only.")
			return
		}
		network := s.store.Network(body.NetworkID)
		if network == nil {
			writeErr(w, http.StatusNotFound, "unknown network")
			return
		}
		if err := s.store.SetNetworkSignInRule(network.ID, body.Rule); err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, ErrNotFound) {
				code = http.StatusNotFound
			}
			writeStoreErr(w, "save sign-in rule", err, code)
			return
		}
		stored, _ := s.store.NetworkSignInRule(network.ID)
		s.audit(r, "network_sso_set", "admin", fmt.Sprintf("%s domains=%d subjects=%d", network.ID, len(stored.AllowedEmailDomains), len(stored.AllowedSubjects)), true)
		answer(network.ID)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "GET or PUT only")
	}
}

// networkRefusalPage tells a person who signed in correctly that the
// network they were adding a device to does not list their account. It
// names the network they were already shown, and nothing about the rule.
func networkRefusalPage(w http.ResponseWriter, network string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, accountNotAllowedHTML, html.EscapeString(network))
}

const accountNotAllowedHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Account not allowed - Mnet</title><style>` + joinPageStyle + `.subject{overflow-wrap:anywhere}@media(forced-colors:active){:focus-visible{outline-color:Highlight}}</style></head><body><div class="shell"><header><svg aria-hidden="true" width="40" height="40" style="flex-shrink:0;vertical-align:middle;margin-right:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>Mnet</header><main class="card"><p class="eyebrow">Device enrollment</p><h1>Device was not approved</h1><p class="subject">This account is not allowed on the network %s, so it did not approve the device.</p><p>Sign in with an account that is allowed, or ask the person who runs the network to allow this one. You can close this tab.</p><p class="hint">This does not change any other device.</p></main></div></body></html>`
