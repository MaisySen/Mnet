package mobile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckForUpdateAndDownload(t *testing.T) {
	const app = "the new app"
	h := sha256.Sum256([]byte(app))
	sum := hex.EncodeToString(h[:])
	answer, served := "{}", app
	mux := http.NewServeMux()
	mux.HandleFunc("/api/app/latest", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(answer)) })
	mux.HandleFunc("/app/mnet-0.13.0.apk", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(served)) })
	ts := httptest.NewServer(mux)
	defer ts.Close()
	set := func(platform string, u update) {
		b, _ := json.Marshal(map[string]update{platform: u})
		answer = string(b)
	}
	good := update{Build: 22, Version: "0.13.0", URL: "/app/mnet-0.13.0.apk", Size: int64(len(app)), SHA256: sum}

	if got, err := CheckForUpdate(ts.URL, "android", 21); got != "" || err != nil {
		t.Fatalf("no update offered: %q %v", got, err)
	}
	set("android", good)
	for _, same := range []int{22, 23} {
		if got, err := CheckForUpdate(ts.URL, "android", same); got != "" || err != nil {
			t.Fatalf("build %d: %q %v", same, got, err)
		}
	}
	found, err := CheckForUpdate(ts.URL+"/", "android", 21)
	if err != nil || found == "" {
		t.Fatalf("a newer build: %q %v", found, err)
	}

	path := filepath.Join(t.TempDir(), "update.apk")
	if err := os.WriteFile(path, []byte("left over"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := DownloadUpdate(ts.URL, found, path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != app {
		t.Fatalf("saved %q", b)
	}
	for _, wrong := range []string{"the bad app", "short", app + " and more"} {
		served = wrong
		if DownloadUpdate(ts.URL, found, path) == nil {
			t.Errorf("%q was accepted", wrong)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%q was left behind", wrong)
		}
	}

	// Never from anywhere but this server.
	for name, change := range map[string]func(*update){
		"another host": func(u *update) { u.URL = "https://example.test/app/mnet-0.13.0.apk" },
		"host trick":   func(u *update) { u.URL = "//example.test/app/mnet-0.13.0.apk" },
		"no sum":       func(u *update) { u.SHA256 = "" },
		"no size":      func(u *update) { u.Size = 0 },
		"too big":      func(u *update) { u.Size = updateMax + 1 },
		"odd version":  func(u *update) { u.Version = "0.13 <b>" },
	} {
		u := good
		change(&u)
		if name != "host trick" {
			set("android", u)
			if got, err := CheckForUpdate(ts.URL, "android", 21); err == nil || got != "" {
				t.Errorf("%s: %q %v", name, got, err)
			}
		}
		b, _ := json.Marshal(u)
		if DownloadUpdate(ts.URL, string(b), path) == nil {
			t.Errorf("%s: downloaded", name)
		}
	}

	for link, ok := range map[string]bool{"https://testflight.apple.com/join/x": true, "https://apps.apple.com/app/id1": true,
		"http://testflight.apple.com/join/x": false, "https://testflight.apple.com.example.test/": false, "itms-services://?action=x": false, "/app/x": false} {
		set("ios", update{Build: 24, Version: "0.13.0", URL: link})
		if got, err := CheckForUpdate(ts.URL, "ios", 23); (err == nil && got != "") != ok {
			t.Errorf("ios %s: %q %v", link, got, err)
		}
	}
	answer = "<html>"
	if _, err := CheckForUpdate(ts.URL, "android", 21); err == nil {
		t.Error("a page was read as an answer")
	}
}
