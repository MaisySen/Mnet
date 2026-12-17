package control

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every page this server serves shows Mnet's own mark, and a tab icon only
// where the page's Content-Security-Policy lets it load, so no page asks the
// browser for something its policy refuses.
func TestPagesShowTheMnetMarkAndAllowedTabIcon(t *testing.T) {
	s := &Server{}
	serve := func(h func(http.ResponseWriter, *http.Request), target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, "https://control.invalid"+target, nil))
		return rec
	}
	pages := map[string]*httptest.ResponseRecorder{
		"landing":         serve(s.handleLanding, "/"),
		"operator":        serve(s.handleDashboardPage, "/admin"),
		"approve link":    serve(s.handleApprovePage, "/join/approve?node_id=n1"),
		"member account":  serve(s.handleAccountPage, "/account/"),
		"sign-in failed":  serve(func(w http.ResponseWriter, _ *http.Request) { accountLoginFailure(w, http.StatusBadRequest) }, "/account/oidc/callback"),
		"page not found":  serve(notFound, "/no-such-page"),
		"invite":          serve(s.handleInvitePage, "/invite"),
		"device confirm":  staticPage(fmt.Sprintf(deviceConfirmHTML, "phone", "net", "/oidc/start")),
		"device approved": staticPage(fmt.Sprintf(deviceApprovedHTML, "person@example.com")),
		"device refused":  staticPage(fmt.Sprintf(deviceNotApprovedHTML, "detail")),
		"account refused": staticPage(fmt.Sprintf(accountNotAllowedHTML, "net")),
	}
	for name, rec := range pages {
		body, csp := rec.Body.String(), rec.Header().Get("Content-Security-Policy")
		if !strings.Contains(body, mnetMarkPaths) {
			t.Errorf("%s: no Mnet mark", name)
		}
		if strings.Contains(body, `points="20,79 20,39 50,67 80,39 80,79"`) {
			t.Errorf("%s: still shows the Multies mark as Mnet's logo", name)
		}
		if strings.Contains(body, "%!") {
			t.Errorf("%s: a format verb was mangled", name)
		}
		icon := strings.Contains(body, `rel="icon"`)
		allowed := csp == "" || strings.Contains(csp, "img-src data:")
		switch {
		case icon && !allowed:
			t.Errorf("%s: tab icon its policy %q refuses", name, csp)
		case icon && !strings.Contains(body, faviconLinks):
			t.Errorf("%s: tab icon is not the kit's", name)
		case !icon && allowed:
			t.Errorf("%s: no tab icon although its policy allows one", name)
		}
	}
	// The invite page reads a one-time key from its address and stays sealed:
	// no image source, so no tab icon.
	if inv := pages["invite"]; strings.Contains(inv.Header().Get("Content-Security-Policy"), "img-src") || strings.Contains(inv.Body.String(), "<link") {
		t.Errorf("invite page is no longer sealed")
	}
}

func staticPage(html string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	rec.WriteString(html)
	return rec
}
