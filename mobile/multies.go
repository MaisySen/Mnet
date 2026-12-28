package mobile

// Joining a Multies workspace from the phone. Two ways in, both ending in the
// same saved credential an invite join leaves behind, so the VPN service
// starts the same way afterwards:
//
//   - Sign-in (path A). MultiesBeginSignIn makes the Multies approval link and
//     saves the attempt privately, so it survives the app being ended while
//     the browser is open. The browser returns to mnet://multies/callback,
//     which MultiesCompleteSignIn checks and turns into an enrollment.
//   - Add code (path B). MultiesAddDevice enrolls with the one-time code of an
//     mnet://multies/add link, after the app asked the person.
//
// Every call that can fail returns an error whose text starts with one of the
// Multies* kinds below, optionally followed by ": " and a sentence the control
// server wrote for the person. Nothing here logs, and no error carries the
// one-time code, the verifier, the proof or a device credential.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/curve25519"

	"fintex.au/mnet/internal/controlclient"
	"fintex.au/mnet/internal/daemon"
	"fintex.au/mnet/internal/privatefs"
)

// Kinds of Multies failure. The app picks its sentence and button from these.
const (
	// MultiesUnreachable: no reply from the control server at all. The app
	// says the phone is offline when it has no connection, else that Multies
	// cannot be reached.
	MultiesUnreachable = "unreachable"
	// MultiesDown: the control server could not reach Multies (503), or was
	// failing. Trying again later can work.
	MultiesDown = "multies-unreachable"
	// MultiesBusy: the control server asked the phone to slow down (429).
	MultiesBusy = "busy"
	// MultiesOff: this control server does not offer Multies sign-in.
	MultiesOff = "not-enabled"
	// MultiesDeclined: the person did not allow it on the Multies page.
	MultiesDeclined = "declined"
	// MultiesRefused: the control server refused the enrollment. The text
	// after ": " is its plain sentence, when it gave one.
	MultiesRefused = "refused"
	// MultiesNoAttempt: a sign-in answer arrived with no sign-in waiting for
	// it, such as the same answer a second time.
	MultiesNoAttempt = "no-attempt"
	// MultiesWrongState: the answer does not belong to the waiting sign-in.
	MultiesWrongState = "state-mismatch"
	// MultiesReplayed: the waiting sign-in already had its answer.
	MultiesReplayed = "replayed"
	// MultiesExpired: the waiting sign-in is too old to finish.
	MultiesExpired = "expired"
	// MultiesBadLink: a link or setting that is not what Mnet makes or accepts.
	MultiesBadLink = "bad-link"
	// MultiesAlreadyJoined: this phone already has a network. It leaves first.
	MultiesAlreadyJoined = "already-joined"
	// MultiesFailed: anything else.
	MultiesFailed = "failed"
)

// MultiesRedirect is the only return address the phone apps use.
const MultiesRedirect = "mnet://multies/callback"

const (
	attemptFile     = "multies-signin.json"
	attemptLifetime = 15 * time.Minute
	maxLinkLength   = 4096
	maxDeviceName   = 40
)

// phonePlatform is the kind of phone Multies is told about.
var phonePlatform = platformOf(runtime.GOOS)

func platformOf(goos string) string {
	if goos == "ios" {
		return "ios"
	}
	return "android"
}

// multiesMu makes the sign-in and add calls one at a time, so the same answer
// arriving twice cannot be used twice.
var multiesMu sync.Mutex

// multiesHTTP is replaced by tests. Its limit is above the 90 seconds a
// sleeping control server may take to wake (wake).
var multiesHTTP = &http.Client{Timeout: 100 * time.Second}

// The first call of an enrollment wakes the control server, whose host
// sleeps when idle and takes about a minute to start (contract section H).
// One retry, after the wait the server asked for, bounded.
var (
	wakeLimit    = 90 * time.Second
	wakePauseMax = 10 * time.Second
)

// wake asks the control server for its Multies configuration, waiting for
// it to start if it was asleep, and says whether sign-in is offered.
func wake(control string) (*controlclient.MultiesConfig, error) {
	var cfg *controlclient.MultiesConfig
	var err error
	for try := 0; try < 2; try++ {
		if try > 0 {
			pause := controlclient.RetryAfter(err)
			if pause <= 0 {
				pause = 2 * time.Second
			}
			if pause > wakePauseMax {
				pause = wakePauseMax
			}
			time.Sleep(pause)
		}
		ctx, cancel := context.WithTimeout(context.Background(), wakeLimit)
		cfg, err = client(control).MultiesConfig(ctx)
		cancel()
		if err == nil || !controlclient.Unreachable(err) {
			break
		}
	}
	if err != nil {
		return nil, classify(err)
	}
	return cfg, nil
}

type multiesError struct{ kind, sentence string }

func (e *multiesError) Error() string {
	if e.sentence != "" {
		return e.kind + ": " + e.sentence
	}
	return e.kind
}

func failKind(kind string) error { return &multiesError{kind: kind} }

// MultiesErrorKind returns the kind an error from these calls starts with.
func MultiesErrorKind(err error) string {
	var m *multiesError
	if errors.As(err, &m) {
		return m.kind
	}
	if err == nil {
		return ""
	}
	return MultiesFailed
}

// classify turns a control client failure into a kind. Only the control
// server's own cleaned sentence is kept.
func classify(err error) error {
	if err == nil {
		return nil
	}
	var m *multiesError
	if errors.As(err, &m) {
		return m
	}
	var netErr net.Error
	switch status := controlclient.StatusCode(err); {
	case controlclient.Transport(err), errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr):
		return failKind(MultiesUnreachable)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &multiesError{kind: MultiesRefused, sentence: controlclient.Reason(err)}
	case status == http.StatusNotFound:
		return failKind(MultiesOff)
	case status == http.StatusTooManyRequests:
		return failKind(MultiesBusy)
	case status >= 500:
		return failKind(MultiesDown)
	case status >= 400:
		return &multiesError{kind: MultiesRefused, sentence: controlclient.Reason(err)}
	case controlclient.Unreachable(err):
		return failKind(MultiesDown)
	}
	return failKind(MultiesFailed)
}

func client(base string) *controlclient.Client {
	return &controlclient.Client{Base: base, HTTP: multiesHTTP}
}

// MultiesConfig asks the control server at controlURL whether Multies sign-in
// is on. It returns {"enabled":true,"multies_url":"https://..."} or
// {"enabled":false,"multies_url":""}. A server without the feature answers
// enabled false, not an error. Blocks on the network: never call it on the
// main thread.
func MultiesConfig(controlURL string) (string, error) {
	if _, err := baseURL(controlURL, true); err != nil {
		return "", err
	}
	cfg, err := wake(controlURL)
	if err != nil {
		return "", err
	}
	if cfg.Enabled {
		if _, err := baseURL(cfg.MultiesURL, false); err != nil {
			// A server naming a Multies the app would not open is a server
			// the app cannot use for sign-in.
			cfg.Enabled, cfg.MultiesURL = false, ""
		}
	}
	out, _ := json.Marshal(struct {
		Enabled    bool   `json:"enabled"`
		MultiesURL string `json:"multies_url"`
	}{cfg.Enabled, strings.TrimRight(cfg.MultiesURL, "/")})
	return string(out), nil
}

// baseURL accepts an https address with nothing after the host but an
// optional path, or plain http for this computer or the emulator's host
// (development only). control servers may have a path; a Multies may not.
func baseURL(raw string, pathAllowed bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, failKind(MultiesBadLink)
	}
	switch u.Scheme {
	case "https":
	case "http":
		host := u.Hostname()
		if host != "localhost" && host != "10.0.2.2" && !net.ParseIP(host).IsLoopback() {
			return nil, failKind(MultiesBadLink)
		}
	default:
		return nil, failKind(MultiesBadLink)
	}
	if !pathAllowed && strings.Trim(u.Path, "/") != "" {
		return nil, failKind(MultiesBadLink)
	}
	return u, nil
}

// attempt is one sign-in waiting for its answer, saved owner-readable only.
type attempt struct {
	State      string `json:"state"`
	Verifier   string `json:"verifier"`
	Challenge  string `json:"challenge"`
	PubKey     string `json:"pubkey"`
	Control    string `json:"control"`
	DeviceName string `json:"device_name"`
	Name       string `json:"name"`
	Created    int64  `json:"created_unix"`
	// Set once the answer arrived, so Try again can finish without a new
	// sign-in when the first enrollment could not reach the server.
	Code        string `json:"code,omitempty"`
	WorkspaceID string `json:"workspace_id,omitempty"`
}

func attemptPath(stateDir string) string { return filepath.Join(stateDir, attemptFile) }

func loadAttempt(stateDir string) (*attempt, error) {
	b, err := os.ReadFile(attemptPath(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, failKind(MultiesFailed)
	}
	var a attempt
	if json.Unmarshal(b, &a) != nil || a.State == "" || a.Verifier == "" || a.PubKey == "" || a.Control == "" {
		os.Remove(attemptPath(stateDir))
		return nil, nil
	}
	return &a, nil
}

func saveAttempt(stateDir string, a *attempt) error {
	if err := privatefs.EnsureDir(stateDir); err != nil {
		return failKind(MultiesFailed)
	}
	b, _ := json.Marshal(a)
	if err := privatefs.WriteFile(attemptPath(stateDir), b); err != nil {
		return failKind(MultiesFailed)
	}
	return nil
}

func forgetAttempt(stateDir string) { os.Remove(attemptPath(stateDir)) }

func randomText() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", failKind(MultiesFailed)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// DeviceKey is base64url, no padding, of SHA-256 over the raw 32-byte
// WireGuard public key given in standard base64.
func deviceKey(pubKey string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(pubKey)
	if err != nil || len(raw) != 32 {
		return "", failKind(MultiesFailed)
	}
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// cleanDeviceName is the name Multies shows: trimmed, without control
// characters, at most 40 characters.
func cleanDeviceName(raw string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		// Control and format characters, such as a hidden direction mark,
		// could make the name read as something it is not.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, raw)
	name = strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(name) > maxDeviceName {
		name = strings.TrimSpace(string([]rune(name)[:maxDeviceName]))
	}
	if name == "" {
		name = "Android phone"
	}
	return name
}

// nodeName is the name the network uses: lowercase letters, digits and
// dashes, at most 32 (android DeviceName.fit, internal/daemon joinName).
func nodeName(deviceName string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(deviceName) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			continue
		}
		dash = true
	}
	name := b.String()
	if len(name) > 32 {
		name = name[:32]
	}
	name = strings.TrimRight(name, "-")
	if name == "" {
		return "device"
	}
	return name
}

// freshIdentity loads the saved state and makes sure it has a key pair and
// no credential. A phone that is on a network leaves it first.
func freshIdentity(stateDir string) (*daemon.State, error) {
	st, err := daemon.LoadState(stateDir)
	if err != nil {
		return nil, failKind(MultiesFailed)
	}
	if st.NodeID != "" || st.NodeToken != "" {
		return nil, failKind(MultiesAlreadyJoined)
	}
	if err := st.EnsureKey(stateDir); err != nil {
		return nil, failKind(MultiesFailed)
	}
	return st, nil
}

// MultiesBeginSignIn starts a sign-in and returns the Multies page to open in
// the browser. multiesURL is the one MultiesConfig returned. A newer sign-in
// replaces an older one that never finished. Makes no network request.
func MultiesBeginSignIn(stateDir, controlURL, multiesURL, deviceName string) (string, error) {
	multiesMu.Lock()
	defer multiesMu.Unlock()
	if _, err := baseURL(controlURL, true); err != nil {
		return "", err
	}
	base, err := baseURL(multiesURL, false)
	if err != nil {
		return "", err
	}
	st, err := freshIdentity(stateDir)
	if err != nil {
		return "", err
	}
	key, err := deviceKey(st.PublicKey)
	if err != nil {
		return "", err
	}
	state, err := randomText()
	if err != nil {
		return "", err
	}
	verifier, err := randomText()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	shown := cleanDeviceName(deviceName)
	a := &attempt{State: state, Verifier: verifier, Challenge: challenge, PubKey: st.PublicKey,
		Control: strings.TrimRight(strings.TrimSpace(controlURL), "/"), DeviceName: shown, Name: nodeName(shown),
		Created: time.Now().Unix()}
	if err := saveAttempt(stateDir, a); err != nil {
		return "", err
	}
	q := []string{
		"redirectUri=" + url.QueryEscape(MultiesRedirect),
		"deviceKey=" + url.QueryEscape(key),
		"challenge=" + url.QueryEscape(challenge),
		"state=" + url.QueryEscape(state),
		"platform=" + phonePlatform,
		"capability=enroll",
		"deviceName=" + url.QueryEscape(shown),
	}
	return strings.TrimRight(base.Scheme+"://"+base.Host, "/") + "/mnet/authorize?" + strings.Join(q, "&"), nil
}

// MultiesPendingSignIn reports whether a sign-in is waiting for its answer or
// for Try again.
func MultiesPendingSignIn(stateDir string) bool {
	multiesMu.Lock()
	defer multiesMu.Unlock()
	a, _ := loadAttempt(stateDir)
	return a != nil && time.Since(time.Unix(a.Created, 0)) < attemptLifetime
}

// MultiesCancelSignIn forgets a waiting sign-in.
func MultiesCancelSignIn(stateDir string) {
	multiesMu.Lock()
	defer multiesMu.Unlock()
	forgetAttempt(stateDir)
}

// One value of a link's query, present at most once and no longer than max.
func single(q url.Values, key string, max int) (string, bool) {
	v := q[key]
	if len(v) > 1 || (len(v) == 1 && len(v[0]) > max) {
		return "", false
	}
	if len(v) == 0 {
		return "", true
	}
	return v[0], true
}

// token accepts the characters a code or id can have and nothing else.
func token(s string, min, max int) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~') {
			return false
		}
	}
	return true
}

// mnetLink parses an mnet://multies/<path> link and returns its query, or
// nil when it is anything else.
func mnetLink(raw, path string) url.Values {
	if len(raw) > maxLinkLength {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "mnet" || u.Host != "multies" || u.Path != path || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil
	}
	return q
}

// MultiesCompleteSignIn finishes the waiting sign-in with the link the
// browser returned. It checks the link belongs to that sign-in, then enrolls
// this phone and saves its credential where an invite join would. It returns
// JSON: server, network, name (to save for the VPN service), workspace_name,
// owner_name and device_name. Blocks on the network.
func MultiesCompleteSignIn(stateDir, callbackURL string) (string, error) {
	multiesMu.Lock()
	defer multiesMu.Unlock()
	q := mnetLink(callbackURL, "/callback")
	if q == nil {
		return "", failKind(MultiesBadLink)
	}
	state, ok1 := single(q, "state", 256)
	code, ok2 := single(q, "code", 512)
	workspace, ok3 := single(q, "workspaceId", 128)
	problem, ok4 := single(q, "error", 64)
	if !ok1 || !ok2 || !ok3 || !ok4 || state == "" {
		return "", failKind(MultiesBadLink)
	}
	// Mixed grant and denial fields must not clear the waiting sign-in.
	// The issuer sends state with either an error or a code and workspace.
	if q.Has("error") {
		if len(q) != 2 || !token(problem, 1, 64) {
			return "", failKind(MultiesBadLink)
		}
	} else if len(q) != 3 || !q.Has("code") || !q.Has("workspaceId") {
		return "", failKind(MultiesBadLink)
	}
	a, err := loadAttempt(stateDir)
	if err != nil {
		return "", err
	}
	if a == nil {
		return "", failKind(MultiesNoAttempt)
	}
	if subtle.ConstantTimeCompare([]byte(state), []byte(a.State)) != 1 {
		// Someone else's link, or an old one. The waiting sign-in stays.
		return "", failKind(MultiesWrongState)
	}
	if time.Since(time.Unix(a.Created, 0)) >= attemptLifetime {
		forgetAttempt(stateDir)
		return "", failKind(MultiesExpired)
	}
	if a.Code != "" {
		return "", failKind(MultiesReplayed)
	}
	if problem != "" {
		forgetAttempt(stateDir)
		if problem == "access_denied" {
			return "", failKind(MultiesDeclined)
		}
		return "", failKind(MultiesDown)
	}
	// The control server takes codes of 16 to 512 such characters.
	if !token(code, 16, 512) || !token(workspace, 1, 128) {
		return "", failKind(MultiesBadLink)
	}
	a.Code, a.WorkspaceID = code, workspace
	if err := saveAttempt(stateDir, a); err != nil {
		return "", err
	}
	return finishSignIn(stateDir, a)
}

// MultiesRetrySignIn tries the enrollment of an answered sign-in again, after
// it could not reach the server. MultiesNoAttempt when there is none.
func MultiesRetrySignIn(stateDir string) (string, error) {
	multiesMu.Lock()
	defer multiesMu.Unlock()
	a, err := loadAttempt(stateDir)
	if err != nil {
		return "", err
	}
	if a == nil || a.Code == "" {
		return "", failKind(MultiesNoAttempt)
	}
	if time.Since(time.Unix(a.Created, 0)) >= attemptLifetime {
		forgetAttempt(stateDir)
		return "", failKind(MultiesExpired)
	}
	return finishSignIn(stateDir, a)
}

func finishSignIn(stateDir string, a *attempt) (string, error) {
	st, err := freshIdentity(stateDir)
	if err != nil {
		forgetAttempt(stateDir)
		return "", err
	}
	if st.PublicKey != a.PubKey {
		// The page approved another key than this phone now holds.
		forgetAttempt(stateDir)
		return "", failKind(MultiesExpired)
	}
	handoff := &controlclient.MultiesHandoff{Code: a.Code, Verifier: a.Verifier, WorkspaceID: a.WorkspaceID,
		State: a.State, Challenge: a.Challenge, RedirectURI: MultiesRedirect}
	out, err := enroll(stateDir, st, a.Control, a.Name, a.DeviceName, handoff, "")
	switch MultiesErrorKind(err) {
	case "", MultiesRefused, MultiesOff, MultiesAlreadyJoined, MultiesFailed:
		// Done, or refused for good: the answer cannot be used again.
		forgetAttempt(stateDir)
	}
	return out, err
}

// MultiesAddCode returns the one-time code of an mnet://multies/add link, or
// "" when the link is not one. The app asks the person before using it.
func MultiesAddCode(link string) string {
	q := mnetLink(link, "/add")
	if q == nil || len(q) != 1 {
		return ""
	}
	code, ok := single(q, "c", 43)
	// The QR issuer encodes exactly 32 bytes with unpadded base64url.
	if !ok || len(code) != 43 || link != "mnet://multies/add?c="+code {
		return ""
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(code)
	if err != nil || len(raw) != 32 {
		return ""
	}
	return code
}

// MultiesAddDevice enrolls this phone with the one-time code of an
// mnet://multies/add link. Call it only after the person agreed. Returns the
// same JSON as MultiesCompleteSignIn. Blocks on the network.
func MultiesAddDevice(stateDir, controlURL, link, deviceName string) (string, error) {
	multiesMu.Lock()
	defer multiesMu.Unlock()
	code := MultiesAddCode(link)
	if code == "" {
		return "", failKind(MultiesBadLink)
	}
	if _, err := baseURL(controlURL, true); err != nil {
		return "", err
	}
	st, err := freshIdentity(stateDir)
	if err != nil {
		return "", err
	}
	shown := cleanDeviceName(deviceName)
	return enroll(stateDir, st, strings.TrimRight(strings.TrimSpace(controlURL), "/"), nodeName(shown), shown, nil, code)
}

// proof is the device's answer to the enrollment challenge: base64url of
// HMAC-SHA256 keyed with X25519(device private key, server key) over the raw
// 32 nonce bytes. Both inputs arrive base64url encoded.
func proof(privateKey, serverKey, nonce string) (string, error) {
	priv, err := base64.StdEncoding.DecodeString(privateKey)
	if err != nil || len(priv) != 32 {
		return "", failKind(MultiesFailed)
	}
	server, err := decodeURLBytes(serverKey)
	if err != nil || len(server) != 32 {
		return "", failKind(MultiesFailed)
	}
	n, err := decodeURLBytes(nonce)
	if err != nil || len(n) != 32 {
		return "", failKind(MultiesFailed)
	}
	shared, err := curve25519.X25519(priv, server)
	if err != nil {
		return "", failKind(MultiesFailed)
	}
	mac := hmac.New(sha256.New, shared)
	mac.Write(n)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// decodeURLBytes reads base64url with or without padding.
func decodeURLBytes(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// enroll proves the key, sends the enrollment, learns the network from the
// first map and saves the credential. stateDir must not be in use by a
// running node.
func enroll(stateDir string, st *daemon.State, control, name, shown string, handoff *controlclient.MultiesHandoff, addCode string) (string, error) {
	// First, the call that wakes a sleeping control server.
	cfg, err := wake(control)
	if err != nil {
		return "", err
	}
	if !cfg.Enabled {
		return "", failKind(MultiesOff)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cc := client(control)
	// A new challenge every time: the server uses a nonce up once a proof
	// passes, so a retry after a 503 cannot reuse the last one.
	begin, err := cc.MultiesEnrollBegin(ctx, st.PublicKey)
	if err != nil {
		return "", classify(err)
	}
	signed, err := proof(st.PrivateKey, begin.ServerKey, begin.Nonce)
	if err != nil {
		return "", err
	}
	enrolled, err := cc.MultiesEnroll(ctx, controlclient.MultiesEnroll{PubKey: st.PublicKey, Name: name, DeviceName: shown,
		Platform: phonePlatform, Nonce: begin.Nonce, Proof: signed, Handoff: handoff, AddCode: addCode})
	if err != nil {
		return "", classify(err)
	}
	// The answer names no network. The device's first map does, by id, which
	// is how the VPN service and the daemon name it from now on.
	member := &controlclient.Client{Base: control, NodeID: enrolled.NodeID, Token: enrolled.NodeToken, HTTP: multiesHTTP}
	network, workspace := "", enrolled.WorkspaceName
	for try := 0; try < 3 && network == ""; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(try) * time.Second):
			}
		}
		m, err := member.WaitMap(ctx, 0)
		if err == nil && m.Network.ID != "" {
			network = m.Network.ID
			if workspace == "" {
				workspace = m.WorkspaceName
			}
			// The person who allowed it may have renamed the device on the
			// Allow page. Multies keeps that name and every other device
			// shows it, so this phone keeps it too.
			if strings.TrimSpace(m.Self.DeviceName) != "" {
				shown = cleanDeviceName(m.Self.DeviceName)
			}
		}
	}
	if network == "" && handoff != nil {
		network = workspaceNetwork(handoff.WorkspaceID)
	}
	if network == "" {
		// The code is spent and the credential issued: keep it. A Multies
		// device never posts a join, so its saved network only has to be
		// stable; status names the real one once a map arrives.
		network = "multies"
	}
	st.Server, st.Network, st.NodeName = control, network, name
	st.NodeID, st.NodeToken, st.AuthKey, st.Enrollment = enrolled.NodeID, enrolled.NodeToken, "", daemon.EnrollmentMulties
	if err := st.Save(stateDir); err != nil {
		return "", failKind(MultiesFailed)
	}
	out, _ := json.Marshal(map[string]string{
		"server": control, "network": network, "name": name, "device_name": shown,
		"workspace_name": workspace, "owner_name": enrolled.OwnerName,
	})
	return string(out), nil
}

// workspaceNetwork is the contract's network name for a workspace: "ws-"
// and the lowercased id with every character outside [a-z0-9-] as "-",
// within the 63 characters a name may have. Used only when the first map
// could not be read.
func workspaceNetwork(id string) string {
	name := []byte("ws-" + strings.ToLower(id))
	for i, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			name[i] = '-'
		}
	}
	if len(name) > 63 {
		name = name[:63]
	}
	return strings.TrimRight(string(name), "-")
}
