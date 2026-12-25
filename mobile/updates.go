package mobile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// App updates. The control server says which version is the newest
// (/api/app/latest). The app shows it, and the person decides. An Android
// update is a file of that same server, checked against the sum it gave;
// Android itself then refuses one that is not signed with the app's key.
// An iPhone update is a page of Apple's.

const updateMax = 200 << 20

var (
	updateHTTP    = &http.Client{Timeout: 15 * time.Second, CheckRedirect: noRedirect}
	downloadHTTP  = &http.Client{Timeout: 20 * time.Minute, CheckRedirect: noRedirect}
	updateVersion = regexp.MustCompile(`^[0-9][0-9A-Za-z.-]{0,31}$`)
	updateSum     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	appleHosts    = map[string]bool{"testflight.apple.com": true, "beta.itunes.apple.com": true, "apps.apple.com": true}
)

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

type update struct {
	Build   int    `json:"build"`
	Version string `json:"version"`
	URL     string `json:"url"`
	Notes   string `json:"notes,omitempty"`
	Size    int64  `json:"size,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

var errUpdate = errors.New("the update could not be checked")

// CheckForUpdate returns the newest version for platform ("android" or
// "ios") as {"build":..,"version":..,"url":..,"notes":..,"size":..,"sha256":..},
// or "" when build is the newest or the server offers none. Blocks on the
// network.
func CheckForUpdate(controlURL, platform string, build int) (string, error) {
	base, err := baseURL(controlURL, true)
	if err != nil {
		return "", err
	}
	res, err := updateHTTP.Get(strings.TrimRight(base.String(), "/") + "/api/app/latest")
	if err != nil {
		return "", errUpdate
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return "", nil // a server without updates
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var all map[string]update
	if err != nil || res.StatusCode != http.StatusOK || json.Unmarshal(raw, &all) != nil {
		return "", errUpdate
	}
	u, ok := all[platform]
	if !ok || u.Build <= build {
		return "", nil
	}
	if !u.valid(base, platform) {
		return "", errUpdate
	}
	if n := []rune(u.Notes); len(n) > 300 {
		u.Notes = string(n[:300])
	}
	out, _ := json.Marshal(u)
	return string(out), nil
}

// valid makes u.URL absolute and says whether it leads where an update of
// this platform may come from.
func (u *update) valid(base *url.URL, platform string) bool {
	if !updateVersion.MatchString(u.Version) {
		return false
	}
	link := u.URL
	if strings.HasPrefix(link, "/") {
		link = strings.TrimRight(base.String(), "/") + link // a server's address may have a path
	}
	to, err := url.Parse(link)
	if err != nil || to.User != nil || to.Fragment != "" {
		return false
	}
	switch platform {
	case "android":
		if to.Scheme != base.Scheme || to.Host != base.Host || to.RawQuery != "" || u.Size < 1 || u.Size > updateMax || !updateSum.MatchString(u.SHA256) {
			return false
		}
	case "ios":
		if to.Scheme != "https" || !appleHosts[to.Host] {
			return false
		}
	default:
		return false
	}
	u.URL = to.String()
	return true
}

// DownloadUpdate saves the Android update that CheckForUpdate described to
// path, replacing what is there. On an error nothing is left at path.
// Blocks on the network.
func DownloadUpdate(controlURL, description, path string) (err error) {
	failed := errors.New("the update could not be downloaded")
	base, err := baseURL(controlURL, true)
	if err != nil {
		return err
	}
	var u update
	if json.Unmarshal([]byte(description), &u) != nil || !u.valid(base, "android") {
		return failed
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.URL, nil)
	if err != nil {
		return failed
	}
	res, err := downloadHTTP.Do(req)
	if err != nil {
		return failed
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return failed
	}
	_ = os.Remove(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return failed
	}
	defer func() {
		if err != nil {
			_ = os.Remove(path)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, u.Size+1))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil || n != u.Size || hex.EncodeToString(h.Sum(nil)) != u.SHA256 {
		return failed
	}
	return nil
}
