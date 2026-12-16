//go:build multiesrig

package multiesrig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// person is someone using Multies in a browser: a cookie jar and the
// headers the web pages send.
type person struct {
	r        *rig
	Name     string
	Email    string
	password string
	xff      string
	c        *http.Client

	UserID  string
	OrgID   string // the workspace Multies made for them
	OrgName string

	recent []time.Time // this person's calls to the per-person Mnet routes
}

// personPath is what Multies limits per person, reads included: 20 a minute.
var personPath = regexp.MustCompile(`^/api/mnet/(authorize$|authorizations(/|$)|approved-devices$|workspace-devices$|add-codes$|enrollments/)`)

// pace keeps this person under Multies' per-person limit of 20 Mnet calls a
// minute, as a person clicking through the pages would be.
func (p *person) pace(path string) {
	route, _, _ := strings.Cut(path, "?")
	if !personPath.MatchString(route) {
		return
	}
	now := time.Now()
	kept := p.recent[:0]
	for _, at := range p.recent {
		if now.Sub(at) < 61*time.Second {
			kept = append(kept, at)
		}
	}
	p.recent = kept
	if len(p.recent) >= 18 {
		time.Sleep(time.Until(p.recent[0].Add(61 * time.Second)))
		p.recent = p.recent[1:]
	}
	p.recent = append(p.recent, time.Now())
}

// browserLog keeps the browser's own calls, for the contract checks.
type browserCall struct {
	Who, Method, Path string
	At                time.Time
	Status            int
	Body              []byte
}

func (r *rig) newPerson(name, email string) *person {
	r.mu.Lock()
	r.people++
	n := r.people
	r.mu.Unlock()
	jar, _ := cookiejar.New(nil)
	return &person{r: r, Name: name, Email: email, password: randomText(), xff: fmt.Sprintf("10.77.%d.%d", n/200, n%200+1),
		c: &http.Client{Jar: jar, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// call sends one request to Multies the way its web pages do.
func (p *person) call(method, path string, body any) (int, []byte) {
	p.r.t.Helper()
	p.pace(path)
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	at := time.Now()
	req, _ := http.NewRequest(method, p.r.appURL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", p.r.appURL)
	req.Header.Set("X-Forwarded-For", p.xff)
	req.Header.Set("Accept", "application/json")
	res, err := p.c.Do(req)
	if err != nil {
		return -1, []byte(err.Error())
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	p.r.mu.Lock()
	p.r.browser = append(p.r.browser, browserCall{Who: p.Name, Method: method, Path: path, At: at, Status: res.StatusCode, Body: b})
	p.r.mu.Unlock()
	return res.StatusCode, b
}

func (p *person) must(method, path string, body any, want int) map[string]any {
	p.r.t.Helper()
	st, b := p.call(method, path, body)
	if st != want {
		p.r.t.Fatalf("%s %s %s: %d %s", p.Name, method, path, st, trimBody(b))
	}
	return getJSON(b)
}

func trimBody(b []byte) string {
	s := string(b)
	if len(s) > 400 {
		s = s[:400] + "..."
	}
	return s
}

// signUp makes a new Multies account with a password, confirms its email
// address through the local outbox, and reads its workspace.
func (r *rig) signUp(name, email string) *person {
	r.t.Helper()
	p := r.newPerson(name, email)
	p.must("POST", "/api/auth/sign-up/email", map[string]string{"name": name, "email": email, "password": p.password}, 200)
	p.confirmEmail()
	p.me()
	return p
}

// signIn starts a new session (a fresh sign in).
func (p *person) signIn() {
	p.r.t.Helper()
	p.must("POST", "/api/auth/sign-in/email", map[string]string{"email": p.Email, "password": p.password}, 200)
}

func (p *person) me() {
	p.r.t.Helper()
	m := p.must("GET", "/api/account/me", nil, 200)
	if u, ok := m["user"].(map[string]any); ok {
		p.UserID, _ = u["id"].(string)
	}
	if o, ok := m["organization"].(map[string]any); ok {
		p.OrgID, _ = o["id"].(string)
		p.OrgName, _ = o["name"].(string)
	}
}

var linkPattern = regexp.MustCompile(`https?://\S+`)

// confirmEmail opens the confirmation link Multies wrote to the outbox.
func (p *person) confirmEmail() {
	t := p.r.t
	t.Helper()
	outbox := filepath.Join(p.r.dir, "multies", "outbox")
	var link string
	deadline := time.Now().Add(20 * time.Second)
	for link == "" && time.Now().Before(deadline) {
		entries, _ := os.ReadDir(outbox)
		for i := len(entries) - 1; i >= 0 && link == ""; i-- {
			b, err := os.ReadFile(filepath.Join(outbox, entries[i].Name()))
			if err != nil {
				continue
			}
			var m struct {
				To      []string `json:"to"`
				Subject string   `json:"subject"`
				Text    string   `json:"text"`
			}
			if json.Unmarshal(b, &m) != nil || !strings.Contains(m.Subject, "Confirm your email") {
				continue
			}
			for _, to := range m.To {
				if strings.EqualFold(to, p.Email) {
					link = linkPattern.FindString(m.Text)
				}
			}
		}
		if link == "" {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if link == "" {
		t.Fatalf("no confirmation mail for %s", p.Email)
	}
	req, _ := http.NewRequest("GET", link, nil)
	req.Header.Set("X-Forwarded-For", p.xff)
	res, err := p.c.Do(req)
	if err != nil {
		t.Fatalf("confirm %s: %v", p.Email, err)
	}
	res.Body.Close()
	if res.StatusCode >= 400 {
		t.Fatalf("confirm %s: %d", p.Email, res.StatusCode)
	}
}

// setMnet turns Mnet on or off for one workspace as an operator does in the
// console: Multies' workspace flag mnetEnroll is off unless an operator
// turns it on. p must be a signed-in operator.
func (p *person) setMnet(orgID string, on bool) {
	p.r.t.Helper()
	p.must("PUT", "/api/console/flags/mnetEnroll/workspaces/"+orgID, map[string]any{"value": on, "reason": "integration rig: Mnet for this test workspace"}, 200)
}

// invite makes other a member of p's workspace with role.
func (p *person) invite(name, email, role string) *person {
	t := p.r.t
	t.Helper()
	inv := p.must("POST", "/api/team/invites", map[string]string{"email": email, "role": role}, 201)
	link, _ := inv["link"].(string)
	if link == "" {
		// Some answers wrap the invite.
		if i, ok := inv["invite"].(map[string]any); ok {
			link, _ = i["link"].(string)
		}
	}
	_, token, ok := strings.Cut(link, "/invite/")
	if !ok {
		t.Fatalf("invite answer without a link: %v", inv)
	}
	other := p.r.signUp(name, email)
	other.must("POST", "/api/invites/"+token+"/accept", nil, 200)
	return other
}

// inviteExisting makes other, who already has a workspace of their own, a
// member of p's workspace with role too.
func (p *person) inviteExisting(other *person, role string) {
	t := p.r.t
	t.Helper()
	inv := p.must("POST", "/api/team/invites", map[string]string{"email": other.Email, "role": role}, 201)
	link, _ := inv["link"].(string)
	if link == "" {
		if i, ok := inv["invite"].(map[string]any); ok {
			link, _ = i["link"].(string)
		}
	}
	_, token, ok := strings.Cut(link, "/invite/")
	if !ok {
		t.Fatalf("invite answer without a link: %v", inv)
	}
	other.must("POST", "/api/invites/"+token+"/accept", nil, 200)
}
