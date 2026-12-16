package multies

// Enrollment through Multies. The person-scoped Request/Evidence shape above
// does not describe it: the device holds no Multies credential, path B learns
// its workspace only from Multies' answer, and Multies answers with the
// enrollment it recorded rather than account and membership states. So the
// policy has a second, equally deny-by-default entry point for this one
// operation, with its own trust boundary (Enroller).

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ErrUnavailable means Multies could not be reached or did not give a usable
// answer: no connection, a timeout, HTTP 429 or 5xx, a route that is switched
// off, or a body that is not the agreed shape. It is never a decision about
// the device. It carries no upstream detail.
var ErrUnavailable = errors.New("Multies cannot be reached right now")

// ErrWorkspaceOff means Multies refused the join because Mnet is not turned
// on for the workspace (an operator turns it on per workspace).
var ErrWorkspaceOff = errors.New("Mnet is not turned on for this workspace")

// Platforms that may enroll. The phones return through the app link; the
// desktop platforms return through a loopback listener.
const (
	PlatformAndroid = "android"
	PlatformIOS     = "ios"
	PlatformWindows = "windows"
	PlatformMacOS   = "macos"
	PlatformLinux   = "linux"
)

// PhoneRedirect is the only return address a phone's handoff may use. The
// iPhone app receives it inside Apple's sign-in session, Android by its link.
const PhoneRedirect = "mnet://multies/callback"

// MaxDeviceName is the longest device name, in characters, Multies accepts.
const MaxDeviceName = 40

// maxLabel bounds a person or workspace name kept for display.
const maxLabel = 80

// Handoff is what Multies sent the app after a person approved it (path A),
// with the PKCE verifier only the app knows.
type Handoff struct {
	Code        string
	Verifier    string
	WorkspaceID string
	State       string
	Challenge   string
	RedirectURI string
}

// EnrollmentRequest asks Multies to enroll one device key. Exactly one of
// Handoff (path A) or AddCode (path B, the QR code) is set.
type EnrollmentRequest struct {
	DeviceKey  string // base64url SHA-256 of the WireGuard public key
	DeviceName string
	Platform   string
	Handoff    *Handoff
	AddCode    string
}

// Enrollment is what Multies recorded for an enrolled device. UserID, not a
// name or an email address, identifies the owner. The names are labels for
// display only.
//
// In Multies' answer the identifiers, the device key, the platform and the
// role must be present (mnet:"required"); the names are labels and may be
// missing. A field Multies adds later is ignored.
type Enrollment struct {
	EnrollmentID  string `json:"enrollmentId" mnet:"required"`
	UserID        string `json:"userId" mnet:"required"`
	UserName      string `json:"userName"`
	WorkspaceID   string `json:"workspaceId" mnet:"required"`
	WorkspaceName string `json:"workspaceName"`
	DeviceKey     string `json:"deviceKey" mnet:"required"`
	DeviceName    string `json:"deviceName"`
	Platform      string `json:"platform" mnet:"required"`
	Role          string `json:"role" mnet:"required"`
	// CheckedAt is when the request that produced this answer started.
	CheckedAt time.Time `json:"-"`
}

// Enroller is the trust boundary for enrollment. An implementation must
// present the handoff or add code to Multies over an authenticated channel
// and return only what Multies itself answered; a decoded request body is
// not an implementation. Return an error wrapping ErrUnavailable when
// Multies could not be asked, any other error for a refusal.
type Enroller interface {
	Enroll(context.Context, EnrollmentRequest) (Enrollment, error)
}

// validCode bounds an opaque one-use value (code, state) without guessing
// its format: 16 to 512 URL-safe characters.
func validCode(s string) bool {
	if len(s) < 16 || len(s) > 512 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", c)) {
			return false
		}
	}
	return true
}

// ValidPlatform reports whether platform may enroll.
func ValidPlatform(platform string) bool {
	switch platform {
	case PlatformAndroid, PlatformIOS, PlatformWindows, PlatformMacOS, PlatformLinux:
		return true
	}
	return false
}

// validRedirect accepts the app link for a phone, and for a desktop
// platform only its own loopback listener: http://127.0.0.1:<port>/mnet/callback.
func validRedirect(platform, uri string) bool {
	if platform == PlatformAndroid || platform == PlatformIOS {
		return uri == PhoneRedirect
	}
	rest, ok := strings.CutPrefix(uri, "http://127.0.0.1:")
	if !ok {
		return false
	}
	port, path, ok := strings.Cut(rest, "/")
	if !ok || path != "mnet/callback" || len(port) < 1 || len(port) > 5 || port[0] == '0' {
		return false
	}
	n := 0
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n >= 1 && n <= 65535
}

// DeviceKeyFor is the deviceKey of a raw 32-byte WireGuard public key:
// base64url without padding of its SHA-256.
func DeviceKeyFor(publicKey []byte) string {
	sum := sha256.Sum256(publicKey)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// CleanLabel makes a name from another system safe to store and show: it
// drops control and invisible formatting characters (which can reorder
// displayed text), folds runs of spaces, trims, and keeps at most max
// characters.
func CleanLabel(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	var b strings.Builder
	space := false
	count := 0
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if count >= max {
			break
		}
		if space {
			if count+1 >= max {
				break
			}
			b.WriteByte(' ')
			count++
			space = false
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

// Valid reports whether the request is well formed: what
// AuthorizeEnrollment checks before anything is sent to Multies. A caller
// can ask first, before spending anything of its own on the attempt.
func (req EnrollmentRequest) Valid() bool { return validRequest(req) }

// validRequest checks the shape of an enrollment before anything is sent.
func validRequest(req EnrollmentRequest) bool {
	if !validDeviceKey(req.DeviceKey) || !ValidPlatform(req.Platform) {
		return false
	}
	name := strings.TrimSpace(req.DeviceName)
	if CleanLabel(name, MaxDeviceName) == "" || utf8.RuneCountInString(name) > MaxDeviceName || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	if (req.Handoff == nil) == (req.AddCode == "") {
		return false
	}
	if req.Handoff == nil {
		return validCode(req.AddCode)
	}
	h := req.Handoff
	if !validCode(h.Code) || !validCode(h.State) || !validVerifier(h.Verifier) || !idPattern.MatchString(h.WorkspaceID) || !validDeviceKey(h.Challenge) || !validRedirect(req.Platform, h.RedirectURI) {
		return false
	}
	// The PKCE pair is checked here too, so a wrong verifier never spends
	// the one-use code. Multies checks it again.
	sum := sha256.Sum256([]byte(h.Verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(h.Challenge)) == 1
}

// AuthorizeEnrollment asks the configured Enroller to enroll one device and
// accepts the answer only when it is bound to exactly the requested device
// key, platform and (for a handoff) workspace, names a valid enrollment,
// user and workspace, and is not for a guest. The zero Policy, a missing
// Enroller, a malformed request and every mismatch return ErrDenied; an
// Enroller that could not reach Multies yields ErrUnavailable. Neither
// carries upstream detail. The result is one decision for one enrollment,
// made now; whether it still holds is asked again by the caller's re-check.
func (p Policy) AuthorizeEnrollment(ctx context.Context, req EnrollmentRequest) (Enrollment, error) {
	deny := func() (Enrollment, error) { return Enrollment{}, ErrDenied }
	if ctx == nil || ctx.Err() != nil || p.Enroller == nil || !validRequest(req) {
		return deny()
	}
	req.DeviceName = CleanLabel(req.DeviceName, MaxDeviceName)
	wantKey, wantPlatform, wantWorkspace := req.DeviceKey, req.Platform, ""
	if req.Handoff != nil {
		wantWorkspace = req.Handoff.WorkspaceID
		h := *req.Handoff
		req.Handoff = &h // the Enroller gets its own copy
	}
	now := time.Now
	if p.Now != nil {
		now = p.Now
	}
	started := now()
	got, err := p.Enroller.Enroll(ctx, req)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			return Enrollment{}, ErrUnavailable
		}
		if errors.Is(err, ErrWorkspaceOff) {
			return Enrollment{}, ErrWorkspaceOff
		}
		return deny()
	}
	if ctx.Err() != nil {
		return deny()
	}
	if !idPattern.MatchString(got.EnrollmentID) || !idPattern.MatchString(got.UserID) || !idPattern.MatchString(got.WorkspaceID) {
		return deny()
	}
	if got.DeviceKey != wantKey || got.Platform != wantPlatform || got.Role == "guest" {
		return deny()
	}
	if wantWorkspace != "" && got.WorkspaceID != wantWorkspace {
		return deny()
	}
	out := Enrollment{
		EnrollmentID:  got.EnrollmentID,
		UserID:        got.UserID,
		UserName:      CleanLabel(got.UserName, maxLabel),
		WorkspaceID:   got.WorkspaceID,
		WorkspaceName: CleanLabel(got.WorkspaceName, maxLabel),
		DeviceKey:     got.DeviceKey,
		DeviceName:    CleanLabel(got.DeviceName, MaxDeviceName),
		Platform:      got.Platform,
		Role:          CleanLabel(got.Role, 32),
		CheckedAt:     started,
	}
	if out.DeviceName == "" {
		out.DeviceName = req.DeviceName
	}
	return out, nil
}
