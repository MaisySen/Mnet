package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// webStarted is an opener that starts nothing: that would open the person's
// browser. It hands the command line over instead. The test goes on in an empty
// folder, which has to stay empty: a file whose folder went missing would land
// in the working directory, which is the source tree otherwise.
func webStarted(t *testing.T, system, folder string, fails error) (webOpener, chan []string) {
	t.Helper()
	here := t.TempDir()
	t.Chdir(here)
	t.Cleanup(func() {
		if left := webLeft(t, here); left != nil {
			t.Errorf("in the working directory: %q", left)
		}
	})
	started := make(chan []string, 1)
	return webOpener{system: system, folder: folder, start: func(args []string) error { started <- args; return fails }}, started
}

func webLeft(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

const webTestToken = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

// Every account of a Unix computer can read every command line.
func TestNoCommandLineShowsTheToken(t *testing.T) {
	const page = "http://127.0.0.1:4711/#" + webTestToken
	for _, system := range []string{"linux", "darwin", "freebsd"} {
		t.Run(system, func(t *testing.T) {
			folder := t.TempDir()
			o, started := webStarted(t, system, folder, nil)
			tidy, err := o.open(page)
			if err != nil {
				t.Fatal(err)
			}
			args := <-started
			if want := map[string]string{"darwin": "/usr/bin/open"}[system]; len(args) != 2 || want != "" && args[0] != want || want == "" && args[0] != "xdg-open" {
				t.Fatalf("command %q", args)
			}
			// The folder has a random number in its name, which can have the
			// digits of the port in it, but no colon and no dot.
			line := strings.Join(args, " ")
			for _, secret := range []string{webTestToken, "127.0.0.1", ":4711"} {
				if strings.Contains(line, secret) {
					t.Fatalf("the command line gives %q away: %q", secret, line)
				}
			}
			file := args[1]
			// Browsers in a snap or flatpak see neither /tmp nor hidden folders.
			inside, err := filepath.Rel(folder, file)
			if err != nil || strings.HasPrefix(inside, ".") || strings.Contains(inside, string(filepath.Separator)+".") || filepath.Ext(file) != ".html" {
				t.Fatalf("the file is at %q in %q", file, folder)
			}
			if runtime.GOOS != "windows" {
				for path, want := range map[string]os.FileMode{file: 0o600, filepath.Dir(file): 0o700 | os.ModeDir} {
					if info, err := os.Lstat(path); err != nil || info.Mode() != want {
						t.Errorf("%s: %v %v, want %v", path, info.Mode(), err, want)
					}
				}
			}
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			html := string(b)
			for _, want := range []string{`http-equiv="refresh" content="0;url=` + page + `"`, `name="referrer" content="no-referrer"`, `default-src 'none'`, `<a href="` + page + `"`} {
				if !strings.Contains(html, want) {
					t.Errorf("no %s in\n%s", want, html)
				}
			}
			if loads := regexp.MustCompile(`(?i)<(script|link|img|iframe|style|object|embed)|src=|@import`).FindString(html); loads != "" {
				t.Errorf("the page has %s", loads)
			}
			tidy()
			tidy() // once more does no harm
			if left := webLeft(t, folder); left != nil {
				t.Errorf("left behind: %q", left)
			}
		})
	}
}

// Windows shows a command line to the same person and administrators only.
func TestBrowserCommandOnWindows(t *testing.T) {
	const page = "http://127.0.0.1:1/#abc"
	t.Setenv("SystemRoot", `C:\Windows`)
	folder := t.TempDir()
	o, started := webStarted(t, "windows", folder, nil)
	if _, err := o.open(page); err != nil {
		t.Fatal(err)
	}
	args := <-started
	if len(args) != 3 || !strings.HasPrefix(args[0], `C:\Windows`) || !strings.HasSuffix(args[0], "rundll32.exe") || args[1] != "url.dll,FileProtocolHandler" || args[2] != page {
		t.Errorf("command %q", args)
	}
	if left := webLeft(t, folder); left != nil {
		t.Errorf("a file that nothing needs: %q", left)
	}
}

// Without a home folder to write to there is still a private place.
func TestOpenerWithoutAHomeFolder(t *testing.T) {
	temp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	o, started := webStarted(t, "linux", filepath.Join(temp, "missing"), nil)
	tidy, err := o.open("http://127.0.0.1:1/#" + webTestToken)
	if err != nil {
		t.Fatal(err)
	}
	if file := (<-started)[1]; !strings.HasPrefix(file, temp) {
		t.Fatalf("the file is at %q", file)
	}
	tidy()
	if left := webLeft(t, temp); left != nil {
		t.Errorf("left behind: %q", left)
	}
}

// Whatever becomes of the page, its file does not stay.
func TestFileForTheBrowserIsRemoved(t *testing.T) {
	for _, c := range []struct {
		name   string
		fails  error
		wait   time.Duration
		during func(t *testing.T, stop context.CancelFunc, r *webTestRun, file string)
	}{
		{name: "page connected", during: func(t *testing.T, _ context.CancelFunc, r *webTestRun, file string) {
			b, err := os.ReadFile(file)
			if err != nil {
				t.Error(err)
				return
			}
			r.url <- regexp.MustCompile(`http://127[^"]+`).FindString(string(b))
			p := r.page(t, true)
			p.until("who is asked", func(s webSaid) bool { return s.T == "asking" })
		}},
		{name: "time up", wait: 50 * time.Millisecond},
		{name: "Ctrl-C", during: func(_ *testing.T, stop context.CancelFunc, _ *webTestRun, _ string) { stop() }},
		{name: "no browser", fails: errors.New("not installed")},
	} {
		t.Run(c.name, func(t *testing.T) {
			folder := t.TempDir()
			o, started := webStarted(t, "linux", folder, c.fails)
			h := startWebHost(t, nil)
			go h.serve()
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			r := startWebRun(t, ctx, h, func(w *webRun) {
				w.open = o.open
				if c.wait > 0 {
					w.openWait = c.wait
				}
			})
			args := <-started
			if c.during != nil {
				c.during(t, stop, r, args[len(args)-1])
			}
			webEventually(t, "the file is gone", func() bool { return webLeft(t, folder) == nil })
		})
	}
}

// Two pages with the same address means that somebody else has it. Which of
// them is the person's cannot be known, so neither goes on.
func TestAddressUsedTwiceEndsTheSession(t *testing.T) {
	h := startWebHost(t, nil)
	go h.serve()
	r := startWebRun(t, context.Background(), h, nil)
	page := <-r.url
	r.url <- page
	first := r.page(t, true)
	first.until("the answer", func(s webSaid) bool { return s.T == "joined" })
	u, err := url.Parse(page)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(token string) {
		c, answer, err := (&websocket.Dialer{Subprotocols: []string{webProtocol, token}}).Dial("ws://"+u.Host+"/ws", map[string][]string{"Origin": {"http://" + u.Host}})
		if err == nil {
			c.Close()
			t.Fatal("a second page got in")
		}
		if answer == nil || answer.StatusCode != http.StatusForbidden {
			t.Fatalf("refused with %v", err)
		}
	}
	// Someone who does not know it ends nothing.
	dial(webTestToken)
	select {
	case err := <-r.done:
		t.Fatalf("a wrong token ended the session: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	dial(u.Fragment)
	if text := first.ending(); !strings.Contains(text, "opened a second time") {
		t.Errorf("the page says %q", text)
	}
	if err := r.wait(t); err == nil || !strings.Contains(err.Error(), "opened a second time") {
		t.Errorf("the terminal says %v", err)
	}
}
