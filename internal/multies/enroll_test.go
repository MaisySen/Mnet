package multies

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

type enrollFunc func(context.Context, EnrollmentRequest) (Enrollment, error)

func (f enrollFunc) Enroll(c context.Context, r EnrollmentRequest) (Enrollment, error) {
	return f(c, r)
}

const fixtureVerifier = "fixture-verifier-0123456789-abcdefghijklmnopqrstuvwxyz"

func fixtureChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func handoffRequest() EnrollmentRequest {
	return EnrollmentRequest{
		DeviceKey:  DeviceKeyFor(make([]byte, 32)),
		DeviceName: "Fixture Phone",
		Platform:   PlatformAndroid,
		Handoff: &Handoff{
			Code: "fixture-code-0123456789", Verifier: fixtureVerifier, WorkspaceID: "ws_fixture",
			State: "fixture-state-0123456789", Challenge: fixtureChallenge(fixtureVerifier), RedirectURI: PhoneRedirect,
		},
	}
}

func answerFor(req EnrollmentRequest) Enrollment {
	ws := "ws_fixture"
	if req.Handoff != nil {
		ws = req.Handoff.WorkspaceID
	}
	return Enrollment{EnrollmentID: "enr_fixture", UserID: "user_fixture", UserName: "Fixture Person", WorkspaceID: ws, WorkspaceName: "Fixture Team", DeviceKey: req.DeviceKey, DeviceName: req.DeviceName, Platform: req.Platform, Role: "member"}
}

func echoPolicy(alter func(*Enrollment)) Policy {
	return Policy{Enroller: enrollFunc(func(_ context.Context, r EnrollmentRequest) (Enrollment, error) {
		e := answerFor(r)
		if alter != nil {
			alter(&e)
		}
		return e, nil
	})}
}

func TestEnrollmentAcceptsOnlyTheBoundAnswer(t *testing.T) {
	req := handoffRequest()
	got, err := echoPolicy(nil).AuthorizeEnrollment(context.Background(), req)
	if err != nil || got.UserID != "user_fixture" || got.WorkspaceID != "ws_fixture" || got.DeviceKey != req.DeviceKey || got.EnrollmentID != "enr_fixture" || got.CheckedAt.IsZero() {
		t.Fatalf("enrollment %+v / %v", got, err)
	}
	add := handoffRequest()
	add.Handoff, add.AddCode = nil, "fixture-add-code-0123456789"
	if got, err := echoPolicy(nil).AuthorizeEnrollment(context.Background(), add); err != nil || got.WorkspaceID != "ws_fixture" {
		t.Fatalf("add code enrollment %+v / %v", got, err)
	}
}

func TestEnrollmentDeniesEveryMalformedRequestBeforeAskingMulties(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func(*EnrollmentRequest)
	}{
		{"neither handoff nor add code", func(r *EnrollmentRequest) { r.Handoff = nil }},
		{"both handoff and add code", func(r *EnrollmentRequest) { r.AddCode = "fixture-add-code-0123456789" }},
		{"bad device key", func(r *EnrollmentRequest) { r.DeviceKey = "short" }},
		{"unknown platform", func(r *EnrollmentRequest) { r.Platform = "tv" }},
		{"empty device name", func(r *EnrollmentRequest) { r.DeviceName = "  " }},
		{"long device name", func(r *EnrollmentRequest) { r.DeviceName = strings.Repeat("a", 41) }},
		{"control character in name", func(r *EnrollmentRequest) { r.DeviceName = "a\nb" }},
		{"other redirect for android", func(r *EnrollmentRequest) { r.Handoff.RedirectURI = "https://evil.example/callback" }},
		{"wrong verifier", func(r *EnrollmentRequest) { r.Handoff.Verifier = strings.Repeat("v", 43) }},
		{"short code", func(r *EnrollmentRequest) { r.Handoff.Code = "abc" }},
		{"code with spaces", func(r *EnrollmentRequest) { r.Handoff.Code = "fixture code 0123456789" }},
		{"bad workspace", func(r *EnrollmentRequest) { r.Handoff.WorkspaceID = "owner@example.invalid" }},
		{"missing state", func(r *EnrollmentRequest) { r.Handoff.State = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := handoffRequest()
			tc.alter(&req)
			asked := false
			p := Policy{Enroller: enrollFunc(func(context.Context, EnrollmentRequest) (Enrollment, error) {
				asked = true
				return answerFor(req), nil
			})}
			if _, err := p.AuthorizeEnrollment(context.Background(), req); !errors.Is(err, ErrDenied) {
				t.Fatalf("want denial, got %v", err)
			}
			if asked {
				t.Fatal("a malformed request reached Multies and could spend its code")
			}
		})
	}
}

func TestEnrollmentDeniesAnswersNotBoundToTheRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func(*Enrollment)
	}{
		{"different device key", func(e *Enrollment) { e.DeviceKey = DeviceKeyFor([]byte("another key")) }},
		{"different workspace", func(e *Enrollment) { e.WorkspaceID = "ws_other" }},
		{"different platform", func(e *Enrollment) { e.Platform = PlatformWindows }},
		{"guest", func(e *Enrollment) { e.Role = "guest" }},
		{"no enrollment id", func(e *Enrollment) { e.EnrollmentID = "" }},
		{"email as user id", func(e *Enrollment) { e.UserID = "owner@example.invalid" }},
		{"no user", func(e *Enrollment) { e.UserID = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := echoPolicy(tc.alter).AuthorizeEnrollment(context.Background(), handoffRequest()); !errors.Is(err, ErrDenied) || got != (Enrollment{}) {
				t.Fatalf("want empty denial, got %+v / %v", got, err)
			}
		})
	}
}

func TestEnrollmentSeparatesUnreachableFromDeniedWithoutDetail(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want error
	}{
		{&Unreachable{Op: "exchange", Status: 503}, ErrUnavailable},
		{&Unreachable{Op: "exchange", Status: 429}, ErrUnavailable},
		{&Refused{Op: "exchange", Status: 403}, ErrDenied},
		{&Refused{Op: "redeem", Status: 403, Code: "mnet_workspace_off"}, ErrWorkspaceOff},
		{&Refused{Op: "redeem", Status: 403, Code: "forbidden"}, ErrDenied},
		{errors.New("private upstream detail"), ErrDenied},
	} {
		p := Policy{Enroller: enrollFunc(func(context.Context, EnrollmentRequest) (Enrollment, error) { return Enrollment{}, tc.err })}
		_, err := p.AuthorizeEnrollment(context.Background(), handoffRequest())
		if err != tc.want {
			t.Fatalf("%v: got %v, want exactly %v", tc.err, err, tc.want)
		}
	}
	if _, err := (Policy{}).AuthorizeEnrollment(context.Background(), handoffRequest()); !errors.Is(err, ErrDenied) {
		t.Fatalf("zero policy: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := echoPolicy(nil).AuthorizeEnrollment(ctx, handoffRequest()); !errors.Is(err, ErrDenied) {
		t.Fatalf("canceled: %v", err)
	}
}

func TestEnrollmentLabelsAreCleaned(t *testing.T) {
	got, err := echoPolicy(func(e *Enrollment) {
		e.UserName = "  Fixture‮ Person\n" + strings.Repeat("x", 200)
		e.DeviceName = ""
	}).AuthorizeEnrollment(context.Background(), handoffRequest())
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(got.UserName, "‮\n") || len([]rune(got.UserName)) > maxLabel || !strings.HasPrefix(got.UserName, "Fixture Person") {
		t.Fatalf("label not cleaned: %q", got.UserName)
	}
	if got.DeviceName != "Fixture Phone" {
		t.Fatalf("empty device name from Multies should fall back to the requested one, got %q", got.DeviceName)
	}
}

func TestDesktopRedirectIsOnlyTheLoopbackListener(t *testing.T) {
	for uri, want := range map[string]bool{
		"http://127.0.0.1:53111/mnet/callback":  true,
		"http://127.0.0.1:0/mnet/callback":      false,
		"http://127.0.0.1:99999/mnet/callback":  false,
		"http://localhost:53111/mnet/callback":  false,
		"http://127.0.0.1:53111/other":          false,
		"https://127.0.0.1:53111/mnet/callback": false,
		PhoneRedirect:                         false,
	} {
		if got := validRedirect(PlatformWindows, uri); got != want {
			t.Errorf("%s: %v, want %v", uri, got, want)
		}
	}
	if !ValidPlatform(PlatformIOS) || !validRedirect(PlatformIOS, PhoneRedirect) || validRedirect(PlatformIOS, "http://127.0.0.1:4000/mnet/callback") {
		t.Fatal("an iPhone enrolls only through the app link")
	}
	if !validRedirect(PlatformAndroid, PhoneRedirect) || validRedirect(PlatformAndroid, PhoneRedirect+"/") {
		t.Fatal("android redirect must be exact")
	}
}
