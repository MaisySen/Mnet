package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fintex.au/mnet/internal/relay"
)

func updatesServer(t *testing.T, dir string) *httptest.Server {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := NewServerWithOptions(store, relay.NewHub(), "http://localhost", "a long test password", ServerOptions{AppDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func fetch(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

func TestAppUpdates(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ts := updatesServer(t, dir)
	latest := func() map[string]appRelease {
		t.Helper()
		code, body, _ := fetch(t, ts.URL+"/api/app/latest")
		out := map[string]appRelease{}
		if code != 200 || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("latest: %d %s", code, body)
		}
		return out
	}
	if got := latest(); len(got) != 0 {
		t.Fatalf("offered without updates.json: %v", got)
	}

	put("mnet-0.13.0.apk", "first")
	put("secret.txt", "private")
	put("mnet-0.12.0.apk", "older")
	// With the mark some Windows editors add.
	put("updates.json", "\ufeff"+`{"android":{"build":22,"version":"0.13.0","file":"mnet-0.13.0.apk","notes":"New."},
		"ios":{"build":24,"version":"0.13.0","url":"https://testflight.apple.com/join/x"}}`)
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	want := appRelease{Build: 22, Version: "0.13.0", URL: "/app/mnet-0.13.0.apk", Notes: "New.", Size: 5, SHA256: sum("first")}
	got := latest()
	if got["android"] != want || got["ios"].URL != "https://testflight.apple.com/join/x" {
		t.Fatalf("latest = %+v", got)
	}
	code, body, h := fetch(t, ts.URL+"/app/mnet-0.13.0.apk")
	if code != 200 || body != "first" || h.Get("Content-Type") != "application/vnd.android.package-archive" {
		t.Fatalf("file: %d %q %v", code, body, h)
	}
	for _, p := range []string{"/app/", "/app/updates.json", "/app/secret.txt", "/app/mnet-0.12.0.apk", "/app/..%2fsecret.txt", "/app/%2e%2e/secret.txt"} {
		if code, body, _ := fetch(t, ts.URL+p); code == 200 && (strings.Contains(body, "private") || strings.Contains(body, "older") || strings.Contains(body, "android")) {
			t.Errorf("%s was served", p)
		}
	}

	// A new release is offered without a restart.
	put("mnet-0.13.0.apk", "second!")
	if got := latest()["android"]; got.SHA256 != sum("second!") || got.Size != 7 {
		t.Fatalf("after a change: %+v", got)
	}
	// One bad entry leaves the other in place.
	for _, bad := range []string{`{"build":22,"version":"0.13.0","file":"../secret.txt"}`, `{"build":22,"version":"0.13.0","file":"mnet-0.14.0.apk"}`,
		`{"build":0,"version":"0.13.0","file":"mnet-0.13.0.apk"}`} {
		put("updates.json", `{"android":`+bad+`,"ios":{"build":24,"version":"0.13.0","url":"https://testflight.apple.com/join/x"}}`)
		if got := latest(); got["ios"].Build != 24 || got["android"].Build != 0 {
			t.Errorf("%s: %+v", bad, got)
		}
	}
	put("updates.json", "not json")
	if got := latest(); len(got) != 0 {
		t.Errorf("a broken file: %v", got)
	}
}
