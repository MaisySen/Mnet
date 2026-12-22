package main

import (
	"errors"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// webOpener opens the page in the person's browser.
//
// The page's address holds the token, and a command line is no place for it on
// Linux and macOS: every account of the computer can read every command line
// there. So the browser gets a file that only this person can read, and the
// file sends it on to the page. Windows shows a process's command line only
// to who may open the process, which is the same person, the system and
// administrators, so there the address goes to the browser itself.
type webOpener struct {
	system string
	folder string // the person's home folder, for the file
	start  func(args []string) error
}

func newWebOpener() webOpener {
	home, _ := os.UserHomeDir()
	return webOpener{system: runtime.GOOS, folder: home, start: startWebProgram}
}

// open starts the browser. tidy removes what was made for it, and may be
// called more than once; after an error there is nothing left to remove.
func (o webOpener) open(page string) (tidy func(), err error) {
	nothing := func() {}
	tidy = nothing
	if o.system != "windows" {
		if page, tidy, err = webHandover(o.folder, page); err != nil {
			return nothing, err
		}
	}
	if err = o.start(browserCommand(o.system, page)); err != nil {
		tidy()
		return nothing, err
	}
	return tidy, nil
}

// webHandover writes the file that sends the browser to page. It is in a new
// folder of its own in the home folder and not in /tmp or a hidden folder,
// which browsers installed as a snap cannot read (Firefox on Ubuntu is one).
// Where the home folder cannot be written to, the system's place for such
// files has to do.
func webHandover(home, page string) (file string, tidy func(), err error) {
	const name = "mnet-screen-"
	folder := ""
	if home != "" {
		folder, err = os.MkdirTemp(home, name) // mode 0700
	}
	if folder == "" {
		if folder, err = os.MkdirTemp("", name); err != nil {
			return "", nil, err
		}
	}
	tidy = func() { _ = os.RemoveAll(folder) }
	file = filepath.Join(folder, "screen.html")
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = f.WriteString(webHandoverPage(page))
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		tidy()
		return "", nil, err
	}
	return file, tidy, nil
}

// webHandoverPage loads nothing and names itself to nobody. The link is for a
// browser that does not go on by itself.
func webHandoverPage(page string) string {
	page = html.EscapeString(page)
	return `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="referrer" content="no-referrer">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'">
<meta http-equiv="refresh" content="0;url=` + page + `">
<title>Mnet</title>
<p><a href="` + page + `" rel="noreferrer">Show the screen</a></p>
</html>
`
}

// browserCommand opens target, an address or a file, with what the person's
// system opens such things with.
func browserCommand(system, target string) []string {
	switch system {
	case "windows":
		// By its full path, so that no program of that name elsewhere runs.
		// Not cmd /c start, which would read the address as a command.
		return []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", target}
	case "darwin":
		return []string{"/usr/bin/open", target}
	}
	return []string{"xdg-open", target}
}

func startWebProgram(args []string) error {
	cmd := exec.Command(args[0], args[1:]...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // it may last as long as the browser
	return nil
}
