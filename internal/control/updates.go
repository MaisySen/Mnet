package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// App updates. The operator puts updates.json, and the Android app it names,
// in one folder (ServerOptions.AppDir):
//
//	{"android": {"build": 22, "version": "0.13.0", "file": "mnet-0.13.0.apk", "notes": "What is new."},
//	 "ios":     {"build": 24, "version": "0.13.0", "url": "https://testflight.apple.com/join/...", "notes": "..."}}
//
// Apps ask GET /api/app/latest. The folder is read again when it changes, so
// a release needs no restart. The answer says nothing about any network.

const updatesMax = 16 << 10

var appFileName = regexp.MustCompile(`^mnet-[0-9][0-9A-Za-z.-]{0,40}\.apk$`)

type appRelease struct {
	Build   int    `json:"build"`
	Version string `json:"version"`
	URL     string `json:"url"`
	Notes   string `json:"notes,omitempty"`
	Size    int64  `json:"size,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

type appUpdates struct {
	dir string

	mu       sync.Mutex
	hashedAs string // name, size and time of the file sum belongs to
	sum      string
	said     map[string]bool // problems logged, each once: anyone may ask
}

func (u *appUpdates) problem(format string, args ...any) {
	if !u.said[format] {
		if u.said == nil {
			u.said = map[string]bool{}
		}
		u.said[format] = true
		log.Printf("updates: "+format, args...)
	}
}

// read returns what updates.json offers now, by platform, and the name of
// the Android file. Anything wrong with one platform leaves that one out.
func (u *appUpdates) read() (map[string]appRelease, string) {
	out := map[string]appRelease{}
	if u.dir == "" {
		return out, ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	f, err := os.Open(filepath.Join(u.dir, "updates.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			u.problem("cannot read updates.json")
		}
		return out, ""
	}
	raw, err := io.ReadAll(io.LimitReader(f, updatesMax+1))
	f.Close()
	var in map[string]struct {
		appRelease
		File string `json:"file"`
	}
	// Windows editors may save a mark at the start of the file.
	if err != nil || len(raw) > updatesMax || json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &in) != nil {
		u.problem("updates.json is not what it should be; no update is offered")
		return out, ""
	}
	file := ""
	if a, ok := in["android"]; ok {
		path := filepath.Join(u.dir, a.File)
		info, err := os.Lstat(path)
		switch {
		case a.Build < 1 || a.Version == "" || !appFileName.MatchString(a.File):
			u.problem("the android entry needs build, version and a file named mnet-<version>.apk")
		case err != nil || !info.Mode().IsRegular():
			u.problem("the android file is not in the folder")
		default:
			key := a.File + "|" + info.ModTime().UTC().Format(time.RFC3339Nano) + "|" + strconv.FormatInt(info.Size(), 10)
			if key != u.hashedAs {
				sum, err := fileSum(path)
				if err != nil {
					u.problem("the android file cannot be read")
					break
				}
				u.hashedAs, u.sum = key, sum
			}
			r := a.appRelease
			r.URL, r.Size, r.SHA256 = "/app/"+a.File, info.Size(), u.sum
			out["android"], file = r, a.File
		}
	}
	if i, ok := in["ios"]; ok {
		if i.Build < 1 || i.Version == "" || !strings.HasPrefix(i.URL, "https://") {
			u.problem("the ios entry needs build, version and an https url")
		} else {
			r := i.appRelease
			r.Size, r.SHA256 = 0, ""
			out["ios"] = r
		}
	}
	return out, file
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Server) handleAppLatest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeErr(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	releases, _ := s.updates.read()
	writeJSON(w, http.StatusOK, releases)
}

// handleAppFile serves the one Android file updates.json names, nothing else
// in the folder.
func (s *Server) handleAppFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/app/")
	_, file := s.updates.read()
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || file == "" || name != file {
		notFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, filepath.Join(s.updates.dir, file))
}
