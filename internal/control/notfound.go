package control

import (
	"fmt"
	"net/http"
	"strings"
)

// handleAdminSubtree catches what the exact /admin route does not: the
// dashboard address with a trailing slash, and unknown paths below it.
func (s *Server) handleAdminSubtree(w http.ResponseWriter, r *http.Request) {
	// Only a page view is sent on. A redirected write could be replayed.
	if r.URL.Path == "/admin/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		http.Redirect(w, r, "/admin", http.StatusMovedPermanently)
		return
	}
	notFound(w, r)
}

// notFound answers an address this server does not serve. A program calling
// an API path keeps a JSON error; a person in a browser gets a page with a
// way back instead of the bare default text. The requested address is
// chosen by whoever made the link, so the page never repeats it.
func notFound(w http.ResponseWriter, r *http.Request) {
	for _, api := range []string{"/api/", "/admin/api/", "/account/api/"} {
		if strings.HasPrefix(r.URL.Path, api) {
			w.Header().Set("Content-Security-Policy", "default-src 'none'")
			w.Header().Set("Cache-Control", "no-store")
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprintf(w, notFoundHTML)
}

const notFoundHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Page not found - Mnet</title>
<style>` + joinPageStyle + `.routes a{display:inline-block;padding:12px 0;margin-right:24px}@media(forced-colors:active){button,.button{border:1px solid ButtonText}button:disabled{border-color:GrayText;color:GrayText}:focus-visible{outline-color:Highlight}}</style>
</head>
<body><div class="shell"><header><svg aria-hidden="true" width="40" height="40" style="flex-shrink:0;vertical-align:middle;margin-right:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>Mnet</header>
<main class="card">
<p class="eyebrow">Mnet control service</p><h1>Page not found</h1>
<p>This address is not a page on this Mnet control service. The link may be mistyped or out of date.</p>
<a class="button" href="/">Back to Mnet</a>
<p class="hint routes"><a href="/account/">Your approved devices</a><a href="/admin">Operator dashboard</a></p>
<p class="hint">Nothing was changed. A device approval link from the Mnet app must be opened exactly as it was shown.</p>
</main><footer style="font-size:.875rem;color:#5a5a5f;line-height:1.65;margin-top:24px">Mnet is provided by Fintex Australia Pty Ltd (ABN 60 688 406 108), New South Wales, Australia.</footer></div></body>
</html>`
