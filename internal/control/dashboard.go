package control

import (
	"fintex.au/mnet/internal/version"
	"fmt"
	"html"
	"net/http"
	"net/url"
)

// handleHealthz is the unauthenticated liveness probe for hosting platforms.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Mnet-Revision", version.Revision)
	if s.store != nil && s.store.remote != nil {
		w.Header().Set("X-Mnet-State", s.store.remote.currentMode().String())
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintln(w, "ok")
}

func (s *Server) handleLanding(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		notFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, landingHTML)
}

func (s *Server) handleDashboardPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, dashboardHTML)
}

// handleApprovePage is the link a client prints while it waits for approval.
// It sends the admin to the dashboard with the pending node highlighted.
func (s *Server) handleApprovePage(w http.ResponseWriter, r *http.Request) {
	rawID := r.URL.Query().Get("node_id")
	id := html.EscapeString(rawID)
	target := url.URL{Path: "/admin"}
	if rawID == "" {
		id = "Not supplied"
	} else {
		target.Fragment = "pending-" + rawID
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, approveHTML, id, html.EscapeString(target.String()))
}

const landingHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mnet</title>
<style>
:root{font:100% -apple-system,BlinkMacSystemFont,"SF Pro Text","Segoe UI",Roboto,Inter,system-ui,sans-serif;color:#1d1d1f;background:#f5f5f7;color-scheme:light}*{box-sizing:border-box}h1,h2,p,label{overflow-wrap:anywhere}input,select{min-width:0}body{margin:0;padding:32px 24px}.shell{max-width:1040px;margin:auto}header{display:flex;flex-wrap:wrap;gap:16px;align-items:center;justify-content:space-between;padding-bottom:28px;border-bottom:1px solid rgb(0 0 0 / 0.09)}.brand{font-size:1.625rem;font-weight:700;letter-spacing:-.03em}header span{overflow-wrap:anywhere;color:#5a5a5f;font-size:0.875rem}.hero{padding:64px 0 36px;max-width:760px}.eyebrow{font-size:0.75rem;font-weight:700;letter-spacing:.1em;text-transform:uppercase;color:#0066cc}h1{font-size:3.25rem;line-height:1.08;letter-spacing:-.045em;margin:16px 0 24px}h2{font-size:1.562rem;letter-spacing:-.025em;margin:8px 0 16px}p{line-height:1.65;color:#5a5a5f}a{color:#0066cc;text-underline-offset:4px}.intro{font-size:1.188rem;max-width:660px}.routes{display:grid;grid-template-columns:1fr 1fr;gap:20px}.card{padding:28px;background:white;border:1px solid rgb(0 0 0 / 0.09);border-radius:16px}.button{display:inline-block;padding:14px 20px;background:#0066cc;color:white;border-radius:10px;text-decoration:none;font-weight:600;margin:8px 0;min-height:50px}.button.secondary{background:#e8e8ed;color:#1d1d1f}.note{font-size:0.875rem}.technical{padding:24px 0}.technical code{background:#e8e8ed;padding:3px 8px;border-radius:6px;color:#1d1d1f;overflow-wrap:anywhere}footer{border-top:1px solid rgb(0 0 0 / 0.09);margin-top:32px;padding-top:24px;color:#5a5a5f;font-size:0.875rem;line-height:1.65}:focus-visible{outline:3px solid #0066cc;outline-offset:4px}@media(max-width:600px){body{padding:24px 18px}.hero{padding:40px 0 24px}h1{font-size:2rem}h2{font-size:1.375rem}.routes{grid-template-columns:1fr}.card{padding:24px}.button{display:block;text-align:center}header span{max-width:100%;text-align:left}}
@media(forced-colors:active){button,.button{border:1px solid ButtonText}button:disabled{border-color:GrayText;color:GrayText}:focus-visible{outline-color:Highlight}}</style>
</head>
<body><div class="shell">
<header><div class="brand"><svg aria-hidden="true" width="40" height="40" style="flex-shrink:0;vertical-align:middle;margin-right:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>Mnet</div><span>Private-network development build</span></header>
<main>
<section class="hero"><p class="eyebrow">Your network, clearly connected</p><h1>Your devices.<br>Within reach.</h1><p class="intro">WireGuard-encrypted connections, peer to peer when possible and relayed when needed.</p><p>This control service is for an existing Mnet network. Choose the access you already have.</p></section>
<div class="routes">
<section class="card"><p class="eyebrow">For network members</p><h2>Your approved devices</h2><p>Use the network ID from your operator. Signing in does not enroll a device or grant membership; device approval is not live connectivity.</p><a class="button" href="/account/">View your approved devices</a><p class="note">Read-only account view. This is not Multies sign-in.</p></section>
<section class="card"><p class="eyebrow">For network operators</p><h2>Manage this network</h2><p>Review device approvals, network configuration and explicit account grants. Operator sign-in is separate from member access.</p><a class="button secondary" href="/admin">Open operator dashboard</a><p class="note">Only use operator access assigned to you.</p></section>
</div>
<section class="technical"><h2>Adding a device</h2><p>Ask the person who runs this network for an invite link. Open it on the phone or computer you want to add and follow the steps on that page. An invite link works once, for 24 hours.</p><p>If you run this network, open the operator dashboard and choose Add a device. Signing into this website does not connect a device.</p></section>
</main>
<footer>Mnet is provided by <a href="https://fintex.au">Fintex Australia Pty Ltd</a> (ABN 60 688 406 108), New South Wales, Australia. Contact: contact@fintex.au.</footer>
</div></body>
</html>`

const joinPageStyle = `
:root{font:100%% -apple-system,BlinkMacSystemFont,"SF Pro Text","Segoe UI",Roboto,Inter,system-ui,sans-serif;color:#1d1d1f;background:#f5f5f7;color-scheme:light}*{box-sizing:border-box}body{margin:0;padding:48px 24px}.shell{max-width:720px;margin:auto}header{margin-bottom:28px;color:#0066cc;font-weight:700;font-size:1.375rem;letter-spacing:-.03em}.card{background:white;border:1px solid rgb(0 0 0 / 0.09);border-radius:16px;padding:32px}h1{font-size:2rem;line-height:1.2;letter-spacing:-.035em;margin:12px 0 24px}p{line-height:1.65;overflow-wrap:anywhere}.eyebrow{font-size:.75rem;letter-spacing:.08em;text-transform:uppercase;font-weight:700;color:#0066cc}code{display:block;background:#f5f5f7;border-radius:10px;padding:14px 16px;margin-top:8px;overflow-wrap:anywhere;font-size:.875rem}.hint{color:#5a5a5f;font-size:.875rem}a{color:#0066cc;text-underline-offset:4px}.button{display:inline-block;background:#0066cc;color:white;padding:14px 20px;border-radius:10px;text-decoration:none;font-weight:600;margin:12px 0;min-height:50px}:focus-visible{outline:3px solid #0066cc;outline-offset:4px}.back{display:inline-block;margin-top:24px;padding:12px 0}@media(max-width:600px){body{padding:24px 18px}.card{padding:24px 18px}h1{font-size:1.5rem}.button{display:block;text-align:center}}
`

const approveHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Approve device - Mnet</title>
<style>` + joinPageStyle + `@media(forced-colors:active){button,.button{border:1px solid ButtonText}button:disabled{border-color:GrayText;color:GrayText}:focus-visible{outline-color:Highlight}}</style>
</head>
<body><div class="shell"><header><svg aria-hidden="true" width="40" height="40" style="flex-shrink:0;vertical-align:middle;margin-right:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>Mnet</header>
<main class="card">
<p class="eyebrow">Device enrollment</p><h1>Review a device request</h1>
<p>Device ID from this link <code>%s</code></p>
<p>Use your assigned operator account to inspect the request in the dashboard, then approve or deny it there.</p>
<a class="button" href="%s">Open operator dashboard</a>
<p class="hint">This link does not check the device's current approval or connection status. Opening it does not approve a device or grant account membership.</p>
</main><a class="back" href="/">Back to Mnet</a></div></body>
</html>`

// Success follows verified identity and persisted approval, not a live VPN check.
const deviceApprovedHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Device approved - Mnet</title><style>` + joinPageStyle + `footer{font-size:.875rem;color:#5a5a5f;line-height:1.65;margin-top:24px;overflow-wrap:anywhere}.identity{overflow-wrap:anywhere}.identity b{font-size:.875em}@media(forced-colors:active){button,.button{border:1px solid ButtonText}button:disabled{border-color:GrayText;color:GrayText}:focus-visible{outline-color:Highlight}}</style></head><body><div class="shell"><header><svg aria-hidden="true" width="40" height="40" style="flex-shrink:0;vertical-align:middle;margin-right:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>Mnet</header><main class="card"><p class="eyebrow">Device enrollment</p><h1>Device approved</h1><p class="identity">Signed in as <b>%s</b>.</p><p>Your identity was verified and this device was approved to join the network.</p><p>Return to Mnet to check the connection status. You can close this tab.</p><p class="hint">Device approval does not confirm a live VPN connection or create account membership.</p></main><footer>Mnet is provided by Fintex Australia Pty Ltd (ABN 60 688 406 108), New South Wales, Australia.</footer></div></body></html>`

// A failed device sign-in keeps its status and reason. Only the presentation
// changes: this response is opened in a browser, usually on the phone being
// enrolled, where a bare JSON object is a dead end.
func joinLoginFailure(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, deviceNotApprovedHTML, html.EscapeString(reason))
}

const deviceNotApprovedHTML = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Device not approved - Mnet</title><style>` + joinPageStyle + `footer{font-size:.875rem;color:#5a5a5f;line-height:1.65;margin-top:24px;overflow-wrap:anywhere}@media(forced-colors:active){button,.button{border:1px solid ButtonText}button:disabled{border-color:GrayText;color:GrayText}:focus-visible{outline-color:Highlight}}</style></head><body><div class="shell"><header><svg aria-hidden="true" width="40" height="40" style="flex-shrink:0;vertical-align:middle;margin-right:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>Mnet</header><main class="card"><p class="eyebrow">Device enrollment</p><h1>Device was not approved</h1><p>This sign-in did not finish, so it did not approve the device.</p><p>Return to Mnet on the device and start connecting again to get a new sign-in link. You can close this tab.</p><p class="hint">If it keeps failing, give your network operator this detail <code>%s</code></p><p class="hint">This does not change account membership or any other device.</p></main><a class="back" href="/">Back to Mnet</a><footer>Mnet is provided by Fintex Australia Pty Ltd (ABN 60 688 406 108), New South Wales, Australia.</footer></div></body></html>`

const dashboardHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mnet admin</title>
<style>
:root{color-scheme:light;font:100% -apple-system,BlinkMacSystemFont,"SF Pro Text","Segoe UI",Roboto,Inter,system-ui,sans-serif;color:#1d1d1f;background:#f5f5f7}*{box-sizing:border-box}h1,h2,p,label{overflow-wrap:anywhere}input,select{min-width:0}body{margin:0}header{display:flex;align-items:center;justify-content:space-between;gap:16px;padding:24px max(24px,calc((100vw - 1160px)/2));border-bottom:1px solid rgb(0 0 0 / 0.09);background:white}h1{font-size:1.438rem;letter-spacing:-.03em;margin:0}main{padding:28px;max-width:1216px;margin:auto}section{margin-bottom:24px;background:white;border:1px solid rgb(0 0 0 / 0.09);border-radius:16px;padding:24px;min-width:0}h2{font-size:1.438rem;margin:0 0 16px;letter-spacing:-.025em}p{line-height:1.65}a{color:#0066cc;text-underline-offset:4px}table{scroll-padding-inline:8px;display:block;width:100%;max-width:100%;overflow-x:auto;border-collapse:collapse;font-size:0.875rem;margin:20px 0;scrollbar-color:#a1a1a6 #f5f5f7}th,td{text-align:left;padding:14px 12px;border-bottom:1px solid rgb(0 0 0 / 0.09);vertical-align:middle;min-width:90px;max-width:320px;overflow-wrap:anywhere}th{color:#5a5a5f;font-size:0.8125rem;font-weight:650;white-space:nowrap}code{background:#e8e8ed;padding:3px 6px;border-radius:6px;font-size:0.8125rem;overflow-wrap:anywhere}button{background:#0066cc;border:0;color:white;padding:12px 16px;border-radius:10px;cursor:pointer;font:600 .875rem system-ui;min-height:46px}button:hover{background:#0058b0}.row-actions{white-space:nowrap;min-width:180px}.row-actions button{white-space:nowrap;margin:4px 6px 4px 0}button.danger{background:#b00017}button.ghost{background:#e8e8ed;color:#1d1d1f}button:disabled{background:#e8e8ed;color:#5a5a5f;cursor:wait}input,select,textarea{background:white;border:1px solid rgb(0 0 0 / 0.16);color:#1d1d1f;padding:12px;border-radius:10px;font:inherit;min-height:46px;max-width:100%}input[type=checkbox]{min-height:0;accent-color:#0066cc;width:18px;height:18px}form.inline{display:flex;gap:12px;flex-wrap:wrap;align-items:center}form.inline>label{line-height:1.6;font-size:.875rem}form.inline>label>input:not([type=checkbox]),form.inline>label>select{display:block;width:100%;margin-top:6px}form.inline>label.check{display:flex;align-items:center;gap:10px;min-height:44px}label.check>input{flex:0 0 18px}textarea{resize:vertical}.badge{display:inline-block;padding:4px 10px;border-radius:999px;font-size:0.75rem;white-space:nowrap}.badge.on{background:#e5f1e8;color:#17692c}.badge.off{background:#e8e8ed;color:#5a5a5f}.badge.wait{background:#fff0d8;color:#8a4b00}.hidden,#login.hidden{display:none!important}#login{max-width:440px;margin:60px auto;padding:28px;border:1px solid rgb(0 0 0 / 0.09);border-radius:16px;background:white;display:flex;flex-direction:column;gap:14px}#login label{font-size:0.875rem;font-weight:650}.key{font-family:ui-monospace,monospace;word-break:break-all}.muted{color:#5a5a5f;font-size:0.875rem;line-height:1.65}footer{padding:24px 28px;color:#5a5a5f;font-size:0.875rem;line-height:1.65;max-width:1216px;margin:auto}details{background:#f5f5f7;border-radius:10px;padding:16px}summary{cursor:pointer;font-weight:600;color:#0066cc;min-height:44px;padding:11px 0}.admin-nav{display:flex;flex-wrap:wrap;gap:10px;margin-bottom:24px}.admin-nav a{background:#e8e8ed;padding:10px 14px;border-radius:10px;text-decoration:none;display:inline-flex;align-items:center;min-height:44px}.overview{padding:4px 0 20px}.overview h2{font-size:1.875rem}.overview p{max-width:760px;margin:8px 0}.eyebrow{font-size:0.75rem;letter-spacing:.08em;text-transform:uppercase;color:#0066cc;font-weight:700}:focus-visible{outline:3px solid #0066cc;outline-offset:4px}@media(max-width:600px){header{padding:18px;align-items:flex-start;flex-wrap:wrap}main{padding:20px 14px}section{padding:20px 16px}h2{font-size:1.375rem}#login{margin:30px 18px}.overview h2{font-size:1.75rem}form.inline{align-items:stretch}.policy-actions>button{width:100%;min-width:0;overflow-wrap:anywhere}form.inline>input:not([type=checkbox]),form.inline>select,form.inline>button,form.inline>label{width:100%}th,td{padding:12px 10px}.admin-nav a{font-size:0.875rem}footer{padding:20px 18px}}
#memberRead{scroll-margin-block:16px}
.copy-row{display:flex;flex-wrap:wrap;gap:12px;align-items:center;margin-top:6px}
.copy-row input{flex:1 1 220px;font-family:ui-monospace,monospace;font-size:.875rem}
label[for=inviteLink],label[for=inviteNet]{font-size:.875rem;font-weight:650}
#inviteNet{display:block;margin-top:6px}
#inviteResult{margin-top:20px}
#inviteQR{margin:20px 0 12px;forced-color-adjust:none}
#inviteQR svg{display:block;width:240px;max-width:100%;height:auto;border:1px solid rgb(0 0 0 / .16);border-radius:10px}
#inviteNote{font-weight:650;margin:0}
#appLinkRow{margin:12px 0 0}
#appLink{display:block;width:fit-content;padding:11px 0}
h3{font-size:1.0625rem;letter-spacing:-.01em;margin:24px 0 4px;overflow-wrap:anywhere}
#devicesHeading{margin-bottom:0}
details.row-details{background:none;border-radius:0;padding:0}
details.row-details dl{display:grid;gap:10px;margin:4px 0 12px}
details.row-details dt{font-size:.75rem;font-weight:650;color:#5a5a5f}
details.row-details dd{margin:2px 0 0;overflow-wrap:anywhere}
.row-more{min-width:130px}
ul.shares{list-style:none;margin:8px 0 0;padding:0;display:grid;gap:6px;font-size:.875rem;font-weight:400}
ul.shares li{display:flex;flex-wrap:wrap;align-items:center;gap:4px 12px}
ul.shares span{min-width:0;overflow-wrap:anywhere}
ul.shares button{margin:0;flex:0 0 auto;width:auto}
#nodes td:first-child{max-width:460px}
#advancedSettings{background:none;border-radius:0;padding:0;margin-bottom:24px}
#advancedSettings>summary{background:#e8e8ed;color:#1d1d1f;border-radius:10px;padding:13px 16px;min-height:46px}
#advancedSettings>p{margin:16px 0 20px}
#addDeviceSection,#deviceSection,#advancedSettings>summary{scroll-margin-block:16px}
@media(min-width:601px){#pending td,#nodes td{vertical-align:top}#pending td:not(.row-more):not(.row-actions),#nodes td:not(.row-more):not(.row-actions){padding-top:27px}}
#pending tbody tr.requested{outline:3px solid #0066cc;outline-offset:-3px}
.record-label{display:none}
@media(max-width:600px){
  #pending,#nodes,#keys,#members{overflow:visible}
  #pending thead,#nodes thead,#keys thead,#members thead{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}
  #pending tbody,#nodes tbody,#keys tbody,#members tbody{display:block;width:100%}
  #pending tbody tr,#nodes tbody tr,#keys tbody tr,#members tbody tr{display:block;border:1px solid rgb(0 0 0 / .09);border-radius:10px;background:#f5f5f7;padding:16px;margin-bottom:16px}
  #pending td,#nodes td,#keys td,#members td{display:block;min-width:0;max-width:none;border:0;padding:0 0 16px;overflow-wrap:anywhere}
  #pending td:last-child,#nodes td:last-child,#keys td:last-child,#members td:last-child{padding-bottom:0}
  #pending td:first-child:not([colspan]),#nodes td:first-child:not([colspan]){font-size:1rem;font-weight:650}
  .row-more{min-width:0}
  .badge{white-space:normal;border-radius:12px}
  .record-label{display:block;font-size:.75rem;font-weight:650;color:#5a5a5f;margin-bottom:6px;line-height:1.5}
  #pending .row-actions,#nodes .row-actions,#keys .row-actions,#members .row-actions{display:flex;flex-wrap:wrap;gap:8px;min-width:0;white-space:normal}
  .row-actions button{flex:1 1 120px;min-width:0;max-width:100%;white-space:normal;overflow-wrap:anywhere;margin:0}
}
@media(forced-colors:active){button,.button,#advancedSettings>summary{border:1px solid ButtonText}button:disabled{border-color:GrayText;color:GrayText}:focus-visible{outline-color:Highlight}}</style>
</head>
<body>
<header>
<div><svg aria-hidden="true" width="40" height="40" style="display:block;margin-bottom:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg><div class="eyebrow">Mnet / Operator</div><h1>Network dashboard</h1></div>
<div><button class="ghost hidden" id="refresh">Refresh</button> <button class="ghost hidden" id="logout">Sign out</button><div class="muted" id="refreshMsg" role="status" aria-live="polite" style="overflow-wrap:anywhere"></div></div>
</header>
<noscript><main><section><h2>JavaScript is required</h2><p class="muted">The operator dashboard cannot sign in or show networks without JavaScript. Turn JavaScript on for this site, then reload this page.</p><p><a href="/" style="display:inline-block;padding:13px 0">Back to Mnet</a></p></section></main></noscript>
<div id="login" class="hidden">
<div class="eyebrow">Operator access</div><h2>Sign in to manage networks</h2><p class="muted">Use your assigned operator password. Member access is separate.</p><label for="pw">Admin password</label>
<input id="pw" type="password" placeholder="Admin password" autocomplete="current-password" aria-describedby="loginMsg">
<button id="loginBtn">Sign in</button>
<div class="muted" id="loginMsg" role="status" aria-live="polite"></div>
</div>
<section id="stateReadFeedback" class="hidden" style="position:sticky;top:0;z-index:10;max-width:1160px;margin:12px auto;background:#fff;max-height:50vh;overflow-y:auto" aria-label="Dashboard refresh status"><p id="stateReadMsg" role="status" aria-live="polite"></p><button id="stateReadRetry" type="button">Retry dashboard refresh</button></section>
<section id="logoutFeedback" class="hidden" style="max-width:1160px;margin:16px auto" aria-label="Sign-out status"><p id="logoutMsg" class="muted" role="status" aria-live="polite" tabindex="-1"></p><button id="logoutRetry" class="ghost" type="button">Retry sign-out</button></section>
<main id="app" class="hidden"><fieldset id="dashboardControls" style="border:0;min-width:0;padding:0;margin:0" aria-label="Dashboard controls">
<div class="overview"><p class="eyebrow">Your private network</p><h2 id="overviewHeading" tabindex="-1">Your network</h2><p class="muted">Add a device with an invite link. It appears under Devices once it has joined.</p></div>
<nav class="admin-nav" aria-label="Dashboard sections"><a href="#addDeviceSection">Add a device</a><a href="#deviceSection">Devices</a><a href="#advancedSettings">Advanced settings</a></nav>
<section id="noNetworks" class="hidden" aria-labelledby="noNetworksHeading"><h2 id="noNetworksHeading">Name your network</h2><p class="muted">There is no network yet. Create one and you can start adding devices. People you invite will see its name.</p>
<form class="inline" id="firstNet">
<label for="firstNetName">Network name<input id="firstNetName" value="home" required maxlength="32" autocomplete="off" autocapitalize="none" spellcheck="false" aria-describedby="firstNetMsg"></label>
<button id="noNetworksGo">Create network</button>
</form><p id="firstNetMsg" tabindex="-1" class="muted" role="status" aria-live="polite"></p><button id="firstNetInspect" class="ghost hidden" type="button">Check again</button></section>
<div id="rowActionPanel" class="hidden" style="padding:16px 0"><p id="rowActionMsg" class="muted" role="status" aria-live="polite" tabindex="-1"></p><button id="rowActionInspect" class="ghost hidden" type="button">Inspect action result</button></div>
<section id="addDeviceSection" aria-labelledby="addDeviceHeading">
<h2 id="addDeviceHeading" tabindex="-1">Add a device</h2>
<p class="muted">Get a link for a phone or computer. Opening the link on that device adds it to your network.</p>
<p id="inviteNetRow" class="hidden"><label for="inviteNet">Network<select id="inviteNet"></select></label></p>
<button id="addDeviceBtn" type="button">Add a device</button>
<p id="addDeviceMsg" class="muted" role="status" aria-live="polite" tabindex="-1"></p>
<div id="inviteResult" class="hidden">
<label for="inviteLink">Invite link</label>
<div class="copy-row"><input id="inviteLink" readonly aria-describedby="inviteNote"><button id="inviteCopy" class="ghost" type="button" aria-label="Copy invite link">Copy</button></div>
<p id="inviteCopyMsg" class="muted" role="status" aria-live="polite"></p>
<div id="inviteQR"></div>
<p id="inviteNote">Works once, for 24 hours.</p>
<p class="muted">Send the link to the device, or point its camera at the code.</p>
</div>
<p id="appLinkRow" class="muted hidden">Each device needs the Mnet app before it can use the link. <a id="appLink" target="_blank" rel="noopener noreferrer">Get the app</a></p>
</section>
<section id="deviceSection" aria-labelledby="devicesHeading">
<h2 id="devicesHeading" tabindex="-1">Devices</h2>
<div id="approvalSection" class="hidden">
<h3 id="pendingHeading">Waiting for your approval</h3>
<p class="muted">These devices asked to join without an invite. Approve only the ones you recognise.</p>
<table id="pending" tabindex="0" role="table" aria-label="Pending device approvals"><thead><tr><th>Name</th><th>Asked</th><th>More</th><th>Actions</th></tr></thead><tbody></tbody></table>
<p class="muted" id="pendingPolicy"></p>
<p class="muted hidden" id="pendingFull" role="status" aria-live="polite"></p>
</div>
<div id="nodeSection">
<h3 id="approvedHeading" class="hidden">On your network</h3>
<table id="nodes" tabindex="0" role="table" aria-label="Devices"><thead><tr><th>Name</th><th>Status</th><th>Last seen</th><th>More</th><th>Actions</th></tr></thead><tbody></tbody></table>
<p class="muted hidden" id="noDevices">No devices on your network yet. Use Add a device above and it will appear here.</p>
</div>
</section>
<details id="advancedSettings">
<summary>Advanced settings</summary>
<p class="muted">Networks, auth keys, account access and access rules. Most networks never need these.</p>
<section id="networkSection">
<h2>Networks</h2>
<table id="nets" tabindex="0" aria-label="Networks, scroll horizontally for all columns"><thead><tr><th>Name</th><th>ID</th><th>Created</th><th>Actions</th></tr></thead><tbody></tbody></table>
<p class="muted">A network can be removed once it has no devices. Its auth keys and access settings go with it.</p>
<form class="inline" id="newNet" style="margin-top:.7rem">
<label for="netName">Network name<input aria-describedby="newNetMsg" id="netName" placeholder="new network name" required></label>
<button>Create network</button>
</form><p id="newNetMsg" tabindex="-1" class="muted" role="status" aria-live="polite"></p><button id="newNetInspect" class="ghost hidden" type="button">Inspect creation result</button>
</section>
<section id="keySection">
<h2>Auth keys</h2>
<table id="keys" tabindex="0" role="table" aria-label="Auth keys"><thead><tr><th>Key</th><th>Network</th><th>Note</th><th>Reusable</th><th>Uses</th><th>Expires</th><th></th></tr></thead><tbody></tbody></table>
<form class="inline" id="newKey" style="margin-top:.7rem">
<label for="keyNet">Network<select id="keyNet" aria-describedby="newKeyMsg"></select></label>
<label for="keyNote">Note (optional)<input id="keyNote" placeholder="note (optional)"></label>
<label class="muted check"><input id="keyReusable" type="checkbox"> reusable</label>
<label for="keyTTL">Lifetime, hours (0: never)<input id="keyTTL" type="number" min="0" placeholder="hours" style="width:6rem" title="Lifetime in hours, 0 for never"></label>
<button>Create key</button>
</form><p id="newKeyMsg" tabindex="-1" class="muted" role="status" aria-live="polite"></p><button id="newKeyInspect" class="ghost hidden" type="button">Inspect creation result</button>
</section>
<section id="membershipSection">
<h2>Account membership grants</h2>
<p class="muted">Inspect explicit account access for one network. Private issuer/subject identifiers are not email addresses. This does not list device approval provenance. Removing membership closes account queries, not VPN device connections.</p>
<p><label>Network <select id="memberNet"></select></label></p>
<details id="grantDetails"><summary>Add explicit account membership</summary>
<p class="muted">Use the exact issuer and subject from your trusted identity-provider records. Do not guess from an email address, name or device approval. This grants read-only account access to that principal's approved devices in the selected network, not operator privileges or device enrollment.</p>
<form id="memberGrant" class="inline">
<label>Issuer <input id="grantIssuer" autocomplete="off" required maxlength="2048"></label>
<label>Subject <input id="grantSubject" autocomplete="off" required maxlength="1024"></label>
<label class="muted check"><input id="grantVerified" type="checkbox" required> I checked this exact principal in trusted identity-provider records.</label>
<button type="submit">Review membership grant</button>
</form></details>
<p id="memberMsg" class="muted" role="status" aria-live="polite" tabindex="-1"></p><button id="memberRead" class="ghost" type="button">Inspect grants</button>
<table id="members" role="table" tabindex="0" aria-label="Account membership grants"><thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">Verified issuer</th><th role="columnheader" scope="col">Subject</th><th role="columnheader" scope="col">Actions</th></tr></thead><tbody></tbody></table>
</section>
<section id="signInSection" class="hidden">
<h2>Who can sign in to this network</h2>
<p class="muted">People can add a device by signing in. Everyone this server allows can do that on every network. To allow fewer people on one network, list their email domains or account IDs here. Leave both boxes empty to allow everyone the server allows. Devices already added stay.</p>
<p><label for="signInNet">Network <select id="signInNet"></select></label></p>
<label for="signInDomains">Email domains, one per line</label><textarea id="signInDomains" aria-describedby="signInMsg" disabled rows="3" placeholder="example.com" autocomplete="off" spellcheck="false" style="width:100%;font-family:monospace"></textarea>
<label for="signInSubjects" style="display:block;margin-top:16px">Account IDs from your sign-in provider, one per line</label><textarea id="signInSubjects" aria-describedby="signInMsg" disabled rows="3" autocomplete="off" spellcheck="false" style="width:100%;font-family:monospace"></textarea>
<div class="policy-actions" style="display:flex;flex-wrap:wrap;gap:12px;align-items:center;margin:20px 0 0"><button id="signInSave" disabled>Save</button> <button id="signInReload" class="ghost" type="button">Reload</button> <span id="signInMsg" class="muted" style="flex-basis:100%;min-width:0;overflow-wrap:anywhere" role="status"></span></div>
</section>
<section class="card" id="policySection">
<h2>ACL policy</h2>
<p class="muted">JSON rules: <code>[{"src":"*","dst":"*"}]</code>. Empty means allow all. With any rule present the default is deny. src is a node name or *; dst is a node name, *, or a subnet CIDR. Exit-node selection and internet routing are unsupported; an ACL does not enable them.</p>
<p><label for="aclNet">Network <select id="aclNet"></select></label></p>
<label for="aclText">Rules (JSON)</label><textarea id="aclText" aria-describedby="aclMsg" disabled rows="8" style="width:100%;font-family:monospace"></textarea>
<div class="policy-actions" style="display:flex;flex-wrap:wrap;gap:12px;align-items:center;margin:20px 0 0"><button id="aclSave" disabled>Save policy</button> <button id="aclReload" class="ghost" type="button">Reload policy</button> <span id="aclMsg" class="muted" style="flex-basis:100%;min-width:0;overflow-wrap:anywhere" role="status"></span></div>
</section>
</details>
</fieldset></main>
<footer>Mnet is provided by Fintex Australia Pty Ltd (ABN 60 688 406 108), New South Wales, Australia. Contact: contact@fintex.au.</footer>
<script>
const $ = (s) => document.querySelector(s);
const api = async (path, body) => {
  const r = await fetch(path, body === undefined ? {} : {method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
  if (r.status === 401) { showLogin(); throw new Error('auth'); }
  const j = await r.json().catch(()=>({}));
  if (!r.ok) {const error=new Error(j.error || r.statusText);error.status=r.status;error.responseReceived=r.status>=400 && r.status<500;throw error;}
  return j;
};
let viewGeneration=0, stateRequest=0, signingOut=false, memberRequest=0;
function clearGrant(){ $('#grantIssuer').value=''; $('#grantSubject').value=''; $('#grantVerified').checked=false; $('#grantDetails').open=false; }
let memberOperation=null;
// With no network there is nothing these sections can act on. Each says so
// in its own status line, because a disabled control explains nothing.
const needNetwork={newKeyMsg:'Create a network first. An auth key belongs to one network.',memberMsg:'Create a network first. Account access is granted for one network.',aclMsg:'Create a network first. A policy belongs to one network.'};
function noNetworks(){return !!state && !(state.networks||[]).length;}
function lockMembership(){
  const none=noNetworks(), locked=!!memberOperation || none;
  $('#memberGrant').setAttribute('aria-busy',String(!!memberOperation?.busy));
  $('#memberNet').disabled=locked;$('#memberRead').disabled=!!memberOperation?.busy || none;
  for(const field of $('#memberGrant').elements)field.disabled=locked;
  for(const button of document.querySelectorAll('#members button'))button.disabled=locked;
}
function resetMembership(){memberOperation=null;lockMembership();}
function clearMembers(){ memberRequest++; $('#members tbody').replaceChildren(); $('#memberMsg').textContent=''; }
function showLogin(){ const ended=!!state; $('#refreshMsg').textContent=''; clearInvite(); $('#addDeviceMsg').textContent=''; $('#logoutFeedback').classList.add('hidden');$('#logoutMsg').textContent='';viewGeneration++; clearRowAction(); clearCreateForms(); clearACL(); clearSignIn(); resetMembership(); clearMembers(); clearGrant(); state=null;stateFresh=false;showAppLink();$('#dashboardControls').disabled=false;$('#stateReadFeedback').classList.add('hidden');$('#stateReadMsg').textContent=''; $('#pw').value=''; $('#login').classList.remove('hidden'); $('#app').classList.add('hidden'); $('#refresh').classList.add('hidden'); $('#logout').classList.add('hidden'); for(const selector of ['#nets tbody','#nodes tbody','#keys tbody','#pending tbody']) $(selector).innerHTML=''; $('#aclText').value=''; for(const selector of ['#keyNet','#aclNet','#signInNet','#memberNet','#inviteNet']) $(selector).innerHTML=''; if(ended)$('#loginMsg').textContent='Your operator session ended. Sign in again to continue.'; $('#pw').focus(); }

function showApp(){ const entering=$('#app').classList.contains('hidden'); $('#login').classList.add('hidden'); $('#app').classList.remove('hidden'); $('#refresh').classList.remove('hidden'); $('#logout').classList.remove('hidden'); if(entering) $('#overviewHeading').focus(); }
function esc(s){ const d=document.createElement('div'); d.textContent=s==null?'':String(s); return d.innerHTML.replaceAll('"','&quot;').replaceAll("'",'&#39;'); }
function expires(t,now=Date.now()){
  if(!t) return 'never';
  const deadline=new Date(t).getTime();
  if(!Number.isFinite(deadline)) return 'unknown';
  let seconds=Math.floor((deadline-now)/1000);
  if(seconds<=0) return 'expired';
  if(seconds<60) return seconds+'s left';
  if(seconds<3600) return Math.floor(seconds/60)+'m left';
  if(seconds<86400) return Math.floor(seconds/3600)+'h left';
  return Math.floor(seconds/86400)+'d left';
}
function span(seconds){ for(const [size,unit] of [[86400,'day'],[3600,'hour'],[60,'minute']]) if(seconds>=size && Number.isInteger(seconds/size)) return seconds/size+' '+unit+(seconds===size?'':'s'); return seconds+' second'+(seconds===1?'':'s'); }
function ago(t){ if(!t || new Date(t).getUTCFullYear()===1) return 'Not recorded'; const s=(Date.now()-new Date(t).getTime())/1000;if(!Number.isFinite(s))return 'Unknown'; if(s<60) return Math.floor(s)+'s ago'; if(s<3600) return Math.floor(s/60)+'m ago'; if(s<86400) return Math.floor(s/3600)+'h ago'; return Math.floor(s/86400)+'d ago'; }
let state=null,stateFresh=false;
function validDashboard(data){
  if(!data || typeof data!=='object' || Array.isArray(data))return false;
  const strings=(item,fields)=>item && fields.every(field=>typeof item[field]==='string');
  const collection=(name,valid)=>Object.hasOwn(data,name) && (data[name]===null || Array.isArray(data[name])&&data[name].every(valid));
  return collection('networks',item=>strings(item,['id','name'])&&item.id.length>0) &&
    collection('nodes',item=>strings(item,['id','network_id','name','pubkey','ipv4'])&&item.id.length>0&&typeof item.approved==='boolean'&&(item.endpoints===null||Array.isArray(item.endpoints)&&item.endpoints.every(value=>typeof value==='string'))&&(item.routes==null||Array.isArray(item.routes)&&item.routes.every(value=>typeof value==='string'))) &&
    collection('auth_keys',item=>strings(item,['id','network_id','key','note'])&&item.id.length>0&&typeof item.reusable==='boolean'&&Number.isSafeInteger(item.uses)&&item.uses>=0) &&
    (data.app_url===undefined || typeof data.app_url==='string') &&
    (data.sso_enabled===undefined || typeof data.sso_enabled==='boolean') &&
    (data.approved_routes===undefined || data.approved_routes!==null && typeof data.approved_routes==='object' && !Array.isArray(data.approved_routes) && Object.values(data.approved_routes).every(list=>Array.isArray(list)&&list.every(value=>typeof value==='string'))) &&
    data.online_by_node && typeof data.online_by_node==='object' && !Array.isArray(data.online_by_node) && Object.values(data.online_by_node).every(value=>typeof value==='boolean');
}
async function load(){
  if(signingOut) return;
  const generation=viewGeneration, request=++stateRequest;
  let next;
  try {next=await api('/admin/api/state');if(!validDashboard(next))throw Error('invalid state');}
  catch(e){
    if(generation===viewGeneration && request===stateRequest && !signingOut){
      stateFresh=false;$('#dashboardControls').disabled=true;$('#stateReadFeedback').classList.remove('hidden');
      $('#stateReadMsg').textContent=state?'Could not refresh the dashboard. Displayed data may be out of date. Changes are paused until refresh succeeds.':'Could not check the dashboard. This does not confirm sign-out. Retry, or use Sign out.';
      $('#refresh').classList.remove('hidden');$('#logout').classList.remove('hidden');
    }
    return false;
  }
  if(generation!==viewGeneration || request!==stateRequest) return;
  const retryFocused=document.activeElement.id==='stateReadRetry';state=next;stateFresh=true;$('#dashboardControls').disabled=false;$('#stateReadFeedback').classList.add('hidden');$('#stateReadMsg').textContent='';showApp();render();revealRequested();revealSection();if(retryFocused)$('#overviewHeading').focus();return true;
}
$('#stateReadRetry').addEventListener('click',load);
// The approval link ends in #pending-<node id>. That row only exists after the
// first render, so the browser's own fragment scroll finds nothing. Reveal it
// once; later refreshes must not move the page or the focus again.
// Pending rows show no node ID, so the linked row also keeps a visible marker.
let requestRevealed=false;
function requestedRow(){
  if(!location.hash.startsWith('#pending-'))return null;
  try{return document.getElementById(decodeURIComponent(location.hash.slice(1)));}catch{return null;}
}
function revealRequested(){
  if(requestRevealed || !location.hash.startsWith('#pending-'))return;
  requestRevealed=true;
  const row=requestedRow();if(!row)return;
  row.scrollIntoView({block:'center'});row.querySelector('button')?.focus({preventScroll:true});
}
// Networks, auth keys, account access and the access rules are folded into
// Advanced settings. Going to one of them, from a chip or from an address
// saved before they were folded, opens it first.
function goToSection(id){
  const target=document.getElementById(id),advanced=$('#advancedSettings');
  if(!target || !$('#app').contains(target))return false;
  // Before the first network exists there is nothing to add a device to and
  // no device list. Those chips lead to the one step that comes first.
  if(target.classList.contains('hidden') && !$('#noNetworks').classList.contains('hidden')){
    $('#noNetworks').scrollIntoView({block:'start'});$('#firstNetName').focus({preventScroll:true});
    return true;
  }
  if(target===advanced || advanced.contains(target))advanced.open=true;
  target.scrollIntoView({block:'start'});
  (target===advanced?advanced.querySelector('summary'):target.querySelector('h2[tabindex]')||target).focus({preventScroll:true});
  return true;
}
for(const link of document.querySelectorAll('.admin-nav a'))link.addEventListener('click',event=>{if(goToSection(link.getAttribute('href').slice(1)))event.preventDefault();});
let sectionRevealed=false;
function revealSection(){
  if(sectionRevealed)return;
  sectionRevealed=true;
  const id=location.hash.slice(1),advanced=$('#advancedSettings');
  if(!/^[A-Za-z]+$/.test(id) || !advanced.contains(document.getElementById(id)) || document.getElementById(id)===advanced)return;
  advanced.open=true;document.getElementById(id).scrollIntoView({block:'start'});
}
// Where to get the app, when the operator told the server. The address is
// set as an attribute, never written into markup, and only if it is https.
function showAppLink(){
  const address=state && typeof state.app_url==='string' && /^https:\/\//.test(state.app_url)?state.app_url:'';
  if(address)$('#appLink').setAttribute('href',address);else $('#appLink').removeAttribute('href');
  $('#appLinkRow').classList.toggle('hidden',!address);
}
function netName(id){ const n=(state.networks||[]).find(n=>n.id===id); return n?(n.workspace_name?n.workspace_name+' (Multies)':n.name):id; }
// What a device offers to carry for the others, each with the owner's
// choice. Nothing is shared until it is approved here. The text comes from
// the device, so it is escaped; the buttons carry a marker because their
// words are also used for the device itself.
function routeLines(node){
  const offered=node.routes||[], shared=state.approved_routes?.[node.id]||[];
  if(!offered.length)return '';
  return '<ul class="shares">'+offered.map(route=>shared.includes(route)
    ?'<li><span>Sharing <code>'+esc(route)+'</code></span><button class="ghost" data-route="'+esc(route)+'">Stop</button></li>'
    :'<li><span>Wants to share <code>'+esc(route)+'</code></span><button data-route="'+esc(route)+'">Approve</button></li>').join('')+'</ul>';
}
function render(){
  const focusedAction=document.activeElement?.dataset?.mnetAction;
  const focusedTable=focusedAction?document.activeElement.closest('table'):null;
  const nets = state.networks||[], nodes=state.nodes||[], keys=state.auth_keys||[], online=state.online_by_node||{};
  // A network made for a Multies workspace shows the workspace's name. Only
  // a network with no devices offers removal; the server refuses others too.
  const inUse=new Set(nodes.map(n=>n.network_id));
  $('#nets tbody').innerHTML = nets.map(n=>'<tr><td>'+esc(n.name)+(n.workspace_name?'<div class="muted">Multies workspace '+esc(n.workspace_name)+'</div>':'')+'</td><td><code>'+esc(n.id)+'</code></td><td>'+ago(n.created_at)+'</td><td class="row-actions">'+(inUse.has(n.id)?'<span class="muted">Has devices</span>':'<button class="danger">Remove network</button>')+'</td></tr>').join('') || '<tr><td colspan="4" class="muted">No networks yet.</td></tr>';
  const pending = nodes.filter(n=>!n.approved);
  // The rows are rebuilt on every refresh. Remember which devices have their
  // details open so a refresh does not fold them under the reader.
  const openDetails=new Set(Array.from(document.querySelectorAll('details.row-details[open]'),more=>more.dataset.device));
  const fact=(label,value)=>'<div><dt>'+label+'</dt><dd>'+value+'</dd></div>';
  $('#pending tbody').innerHTML = pending.map(n=>'<tr><td>'+esc(n.name)+'</td><td>'+ago(n.created_at)+'</td><td class="row-more"><details class="row-details"><summary>Details</summary><dl>'+fact('Network',esc(netName(n.network_id)))+fact('Address','<code>'+esc(n.ipv4)+'</code>')+fact('Key','<code>'+esc(n.pubkey.slice(0,12))+'...</code>')+((n.routes||[]).length?fact('Wants to share',esc(n.routes.join(', '))):'')+'</dl></details></td><td class="row-actions"><button>Approve</button> <button class="danger">Deny</button></td></tr>').join('');
  // Say why a join was refused or a waiting request disappeared. A live
  // region is only rewritten when its text changes, so refreshes stay quiet.
  const bounds=state.pending||{}, fullNets=(Array.isArray(bounds.full_networks)?bounds.full_networks:[]).map(netName);
  const maxAge=bounds.max_age_seconds>0?span(bounds.max_age_seconds):'';
  const policyText=maxAge?'A request nobody approves is removed after '+maxAge+'. The device can ask again.':'';
  if($('#pendingPolicy').textContent!==policyText)$('#pendingPolicy').textContent=policyText;
  const fullText=fullNets.length?'Waiting list full for '+(fullNets.length>1?'networks ':'network ')+fullNets.join(', ')+'. A network keeps at most '+bounds.max_per_network+' requests that were never approved. New devices that ask to join without an invite are refused there until you approve or deny some'+(maxAge?', or older requests are removed':'')+'.':'';
  if($('#pendingFull').textContent!==fullText)$('#pendingFull').textContent=fullText;
  $('#pendingFull').classList.toggle('hidden',!fullText);
  const approved = nodes.filter(n=>n.approved);
  // Name, status and last seen are what an owner reads. The status is this
  // server's relay socket and says so: it is not a test of the device or of
  // its links to other devices. The address, the relay state by name and
  // the key sit in each device's own details.
  $('#nodes tbody').innerHTML = approved.map(n=>'<tr><td>'+esc(n.name)+(n.enrollment_id?'<div class="muted">'+esc(n.owner_name||'Owner not given')+', joined with Multies</div>':'')+routeLines(n)+'</td><td>'+(online[n.id]===true?'<span class="badge on">Connected to server</span>':'<span class="badge off">Not connected to server</span>')+'</td><td>'+ago(n.last_seen)+'</td><td class="row-more"><details class="row-details"><summary>Details</summary><dl>'+fact('Network',esc(netName(n.network_id)))+fact('Address','<code>'+esc(n.ipv4)+'</code>')+(n.enrollment_id?fact('Joined with','Multies')+fact('Owner',esc(n.owner_name||'Not given'))+fact('Device name',esc(n.device_name||'Not given')):fact('Signed in as',esc(n.user||'Not recorded')))+fact('Relay connection',online[n.id]===true?'connected':'not connected')+fact('Reported addresses',esc((n.endpoints||[]).join(', ')||'None reported'))+fact('Key expiry',expires(n.key_expiry))+'</dl><button class="ghost">Expire key</button></details></td><td class="row-actions"><button class="danger">Remove</button></td></tr>').join('');
  $('#approvalSection').classList.toggle('hidden',!pending.length && !fullText);
  $('#approvedHeading').classList.toggle('hidden',!pending.length);
  $('#nodes').classList.toggle('hidden',!approved.length);
  $('#noDevices').classList.toggle('hidden',!!approved.length);
  $('#deviceSection').classList.toggle('hidden',!nets.length);
  $('#keys tbody').innerHTML = keys.map(k=>'<tr><td class="key"><code>'+esc(k.key)+'</code></td><td>'+esc(netName(k.network_id))+'</td><td>'+esc(k.note)+'</td><td>'+(k.reusable?'yes':'no')+'</td><td>'+k.uses+'</td><td>'+expires(k.expires_at)+'</td><td class="row-actions"><button class="danger">Delete</button></td></tr>').join('') || '<tr><td colspan="7" class="muted">No keys.</td></tr>';
  // Set contextual names through DOM attributes, never interpolate names into HTML.
  const rowActions={Approve:'approve',Deny:'deny','Expire key':'expire',Remove:'remove',Delete:'deleteKey','Remove network':'deleteNet'};
  for(const [selector,items,label] of [
    ['#pending tbody tr',pending,n=>n.name+', '+n.ipv4],
    ['#nodes tbody tr',approved,n=>n.name+', '+n.ipv4],
    ['#keys tbody tr',keys,k=>(k.note||'auth key')+', network '+netName(k.network_id)],
    ['#nets tbody tr',nets,n=>netName(n.id)]
  ]) document.querySelectorAll(selector).forEach((row,index)=>{
    if(items[index]){
      if(selector==='#pending tbody tr')row.id='pending-'+items[index].id;
      row.querySelectorAll('button').forEach(button=>{
        const route=button.dataset.route;
        if(route!==undefined){
          const share=button.textContent==='Approve';
          button.setAttribute('aria-label',(share?'Approve sharing ':'Stop sharing ')+route+' from '+items[index].name);button.dataset.mnetAction=selector+':'+items[index].id+':share:'+route;
          button.addEventListener('click',()=>runRowAction(share?'shareRoute':'stopRoute',items[index].id,route));
          return;
        }
        const kind=rowActions[button.textContent];
        button.setAttribute('aria-label',button.textContent+' '+label(items[index]));button.dataset.mnetAction=selector+':'+items[index].id+':'+button.textContent;
        button.addEventListener('click',()=>runRowAction(kind,items[index].id));
      });
      const more=row.querySelector('details.row-details');
      if(more){
        more.dataset.device=selector+':'+items[index].id;more.open=openDetails.has(more.dataset.device);
        more.firstElementChild.setAttribute('aria-label','Details for '+items[index].name);more.firstElementChild.dataset.mnetAction=more.dataset.device+':details';
      }
    }
  });
  for(const table of document.querySelectorAll('#pending,#nodes,#keys')){
    table.tHead.setAttribute('role','rowgroup');table.tBodies[0].setAttribute('role','rowgroup');
    const headers=Array.from(table.tHead.rows[0].cells,cell=>cell.textContent||'Actions');
    for(const cell of table.tHead.rows[0].cells){if(!cell.textContent)cell.textContent='Actions';cell.setAttribute('scope','col');cell.setAttribute('role','columnheader');}
    for(const row of table.rows){row.setAttribute('role','row');}
    for(const row of table.tBodies[0].rows){for(const [index,cell] of Array.from(row.cells).entries()){
      cell.setAttribute('role','cell');
      if(cell.colSpan>1 || cell.classList.contains('row-actions') || cell.classList.contains('row-more'))continue;
      const label=document.createElement('span');label.className='record-label';label.setAttribute('aria-hidden','true');label.textContent=headers[index];cell.prepend(label);
    }}
  }
  const none=!nets.length;
  $('#noNetworks').classList.toggle('hidden',!none);
  // Devices join a Multies workspace's network through Multies, not invites.
  const invitable=nets.filter(n=>!n.workspace_id);
  $('#addDeviceSection').classList.toggle('hidden',!invitable.length);
  const selectedInvite=$('#inviteNet').value;
  $('#inviteNet').replaceChildren(...invitable.map(n=>new Option(n.name,n.id)));
  if(invitable.some(n=>n.id===selectedInvite)) $('#inviteNet').value=selectedInvite;
  $('#inviteNetRow').classList.toggle('hidden',invitable.length<2);
  showAppLink();
  if(inviteFor && !nets.some(n=>n.id===inviteFor)) clearInvite();
  const selectedKey=$('#keyNet').value;
  $('#keyNet').replaceChildren(...(none?[new Option('No networks yet','')]:nets.map(n=>new Option(n.name,n.id))));
  if(nets.some(n=>n.id===selectedKey)) $('#keyNet').value=selectedKey;
  const selectedACL=$('#aclNet').value;
  $('#aclNet').innerHTML = $('#keyNet').innerHTML;
  if(nets.some(n=>n.id===selectedACL)) $('#aclNet').value=selectedACL;
  const selectedSignIn=$('#signInNet').value;
  $('#signInNet').innerHTML = $('#keyNet').innerHTML;
  if(nets.some(n=>n.id===selectedSignIn)) $('#signInNet').value=selectedSignIn;
  // The list of who can sign in means something only where people can sign in.
  const signInOn=state.sso_enabled===true;
  $('#signInSection').classList.toggle('hidden',!signInOn);
  if(!signInOn || none){
    if(signInReadFor)clearSignIn();
    const reason=signInOn?'Create a network first. This list belongs to one network.':'';
    if($('#signInMsg').textContent!==reason)$('#signInMsg').textContent=reason;
    $('#signInNet').disabled=true;$('#signInReload').disabled=true;
  }else{
    if(!signInSaving){$('#signInNet').disabled=false;$('#signInReload').disabled=false;}
    if($('#signInNet').value!==signInReadFor) loadSignIn();
  }
  const selectedMember=$('#memberNet').value;
  $('#memberNet').innerHTML = $('#keyNet').innerHTML;
  if(nets.some(n=>n.id===selectedMember)) $('#memberNet').value=selectedMember;
  if(memberOperation){
    if(!nets.some(n=>n.id===memberOperation.network))$('#memberNet').add(new Option(memberOperation.network,memberOperation.network));
    $('#memberNet').value=memberOperation.network;
  }else if($('#memberNet').value!==selectedMember){ clearMembers(); clearGrant(); }
  lockMembership();
  if(!createStates.newKey.busy && !createStates.newKey.uncertain)enableCreateForm('newKey',!none);
  if(none){
    if(!aclNone){clearACL();aclNone=true;}
    $('#aclNet').disabled=true;$('#aclReload').disabled=true;
  }else if(aclNone){aclNone=false;$('#aclNet').disabled=false;$('#aclReload').disabled=false;}
  for(const [id,reason] of Object.entries(needNetwork)){
    const message=$('#'+id);
    if(none){if(message.textContent!==reason)message.textContent=reason;}
    else if(message.textContent===reason)message.textContent='';
  }
  if(!none && $('#aclNet').value!==aclReadFor) loadACL();
  lockRowActions();
  requestedRow()?.classList.add('requested');
  if(focusedAction){
    const replacement=Array.from(document.querySelectorAll('[data-mnet-action]')).find(button=>button.dataset.mnetAction===focusedAction);
    // A table with no rows left is hidden; the card heading takes the focus then.
    (replacement||(focusedTable?.getClientRects().length?focusedTable:$('#devicesHeading')))?.focus({preventScroll:true});
  }
}
async function loadMembers(){
  if(signingOut || !state || memberOperation?.busy) return;
  const inspecting=memberOperation;
  clearMembers();
  const request=memberRequest, generation=viewGeneration, id=$('#memberNet').value;
  if(!id){ $('#memberMsg').textContent='Choose a network first.'; return; }
  $('#memberMsg').textContent='Loading grants...';
  try {
    const r=await fetch('/admin/api/memberships?network_id='+encodeURIComponent(id));
    if(generation!==viewGeneration || request!==memberRequest || signingOut || $('#memberNet').value!==id) return;
    if(r.status===401){ showLogin(); return; }
    if(!r.ok) throw new Error('read failed');
    const j=await r.json();
    if(generation!==viewGeneration || request!==memberRequest || signingOut || $('#memberNet').value!==id) return;
    if(!j || !Array.isArray(j.memberships) || !j.memberships.every(member=>member && member.network_id===id && typeof member.issuer==='string' && member.issuer.length>0 && typeof member.subject==='string' && member.subject.length>0)) throw new Error('invalid response');
    const rows=j.memberships.map(member=>{
      const row=document.createElement('tr');row.setAttribute('role','row');
      for(const [index,value] of [member.issuer,member.subject].entries()){
        const cell=document.createElement('td');cell.setAttribute('role','cell');cell.style.overflowWrap='anywhere';
        const label=document.createElement('span');label.className='record-label';label.setAttribute('aria-hidden','true');label.textContent=index?'Subject':'Verified issuer';
        cell.append(label,document.createTextNode(value));row.append(cell);
      }
      const action=document.createElement('td'), remove=document.createElement('button');action.className='row-actions';action.setAttribute('role','cell');
      remove.className='danger'; remove.textContent='Remove grant';
      remove.setAttribute('aria-label','Remove grant for '+member.subject+', issuer '+member.issuer+'. Account membership.');
      remove.onclick=()=>revokeMember(id,member.issuer,member.subject,generation,request);
      action.append(remove); row.append(action);
      return row;
    });
    $('#members tbody').setAttribute('role','rowgroup');$('#members tbody').replaceChildren(...rows);
    if(inspecting && memberOperation===inspecting){resetMembership();if(inspecting.allow)clearGrant();}
    $('#memberMsg').textContent=rows.length ? rows.length+' explicit grant(s).' : 'No explicit grants for this network.';
    if(inspecting)$('#memberMsg').focus({preventScroll:true});
  } catch(e){
    if(generation===viewGeneration && request===memberRequest && !signingOut) $('#memberMsg').textContent=inspecting?'Could not inspect grants. The change remains unconfirmed. Inspect grants again before retrying.':'Could not read grants. Try again.';
  }
}
async function changeMembership(network,issuer,subject,allow,generation,request){
  if(memberOperation)return;
  if(allow)$('#grantDetails').open=true;
  clearMembers();
  const operation={network,issuer,subject,allow,busy:true};memberOperation=operation;lockMembership();
  $('#memberMsg').textContent=allow?'Adding membership...':'Removing membership...';
  try{
    const response=await fetch('/admin/api/memberships',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({network_id:network,issuer,subject,allow})});
    if(generation!==viewGeneration || memberOperation!==operation || signingOut)return;
    if(response.status===401){showLogin();return;}
    if(!response.ok){const error=new Error('membership failed');error.rejected=response.status>=400&&response.status<500;throw error;}
    resetMembership();if(allow)clearGrant();await loadMembers();
  }catch(error){
    if(generation!==viewGeneration || memberOperation!==operation || signingOut)return;
    operation.busy=false;
    if(error.rejected){
      resetMembership();$('#grantVerified').checked=false;
      $('#memberMsg').textContent=allow?'The grant was not accepted. Your issuer and subject are kept. Check them and verify the exact principal again before retrying.':'The removal was not accepted. Inspect grants before reviewing another removal.';
    }else{
      lockMembership();$('#memberMsg').textContent=allow?'Could not confirm grant. Inspect grants again before retrying.':'Could not confirm removal. Inspect grants again before retrying. VPN device connections are separate.';
    }
    $('#memberMsg').focus({preventScroll:true});
  }
}
async function revokeMember(network,issuer,subject,generation,request){
  const current=()=>!memberOperation && generation===viewGeneration && request===memberRequest && !signingOut && state && stateFresh && $('#memberNet').value===network;
  if(!current())return;
  if(!confirm('Remove account membership for network '+network+'?\nIssuer: '+issuer+'\nSubject: '+subject+'\nThis closes account queries. It does NOT disconnect VPN devices or revoke their credentials.'))return;
  if(current())await changeMembership(network,issuer,subject,false,generation,request);
}
$('#memberNet').onchange=()=>{if(memberOperation){$('#memberNet').value=memberOperation.network;return;}clearMembers();clearGrant();};
$('#memberGrant').onsubmit=async event=>{
  event.preventDefault();
  const generation=viewGeneration, request=memberRequest, network=$('#memberNet').value;
  const issuer=$('#grantIssuer').value, subject=$('#grantSubject').value;
  const current=()=>!memberOperation && generation===viewGeneration && request===memberRequest && !signingOut && state && stateFresh && $('#memberNet').value===network;
  if(!current() || !network || !issuer || !subject || !$('#grantVerified').checked)return;
  if(!confirm('Grant account membership?\nNetwork: '+network+'\nIssuer: '+issuer+'\nSubject: '+subject+'\nOnly continue if this exact principal was verified in trusted identity-provider records. This is not enrollment, operator access or VPN connectivity.'))return;
  if(current())await changeMembership(network,issuer,subject,true,generation,request);
};
$('#memberRead').onclick=loadMembers;
let aclRequest=0, aclTarget='', aclReadFor='', aclDirty=false, aclSaving=false, aclNone=false;
function clearACL(){aclNone=false;aclRequest++;aclTarget='';aclReadFor='';aclDirty=false;aclSaving=false;$('#aclText').value='';$('#aclText').disabled=true;$('#aclText').removeAttribute('aria-invalid');$('#aclSave').disabled=true;$('#aclReload').disabled=false;$('#aclNet').disabled=false;$('#aclMsg').textContent='';}
async function loadACL(){
  if(signingOut || !state || aclSaving)return;
  const generation=viewGeneration, request=++aclRequest, id=$('#aclNet').value;
  aclReadFor=id;aclTarget='';aclDirty=false;$('#aclText').value='';$('#aclText').disabled=true;$('#aclText').removeAttribute('aria-invalid');$('#aclSave').disabled=true;
  if(!id){$('#aclMsg').textContent='Choose a network first.';return;}
  $('#aclMsg').textContent='Loading policy...';
  const current=()=>generation===viewGeneration && request===aclRequest && !signingOut && state && $('#aclNet').value===id;
  try{
    const r=await fetch('/admin/api/acl?network_id='+encodeURIComponent(id));
    if(!current())return;
    if(r.status===401){showLogin();return;}
    if(!r.ok)throw Error();
    const j=await r.json();
    if(!current())return;
    if(!j || !Object.prototype.hasOwnProperty.call(j,'rules') || (j.rules!==null && (!Array.isArray(j.rules) || !j.rules.every(rule=>rule && typeof rule.src==='string' && typeof rule.dst==='string'))))throw Error();
    $('#aclText').value=JSON.stringify(j.rules||[],null,2);aclTarget=id;
    $('#aclText').disabled=false;$('#aclSave').disabled=false;
    $('#aclMsg').textContent='Policy loaded for network '+id+'.';
  }catch{if(current())$('#aclMsg').textContent='Could not read this policy. Reload before editing or saving.';}
}
$('#aclNet').onchange=()=>{
  // Network selection itself never writes a policy. Clear stale text at once.
  if(aclDirty && aclTarget && !confirm('Discard unsaved policy edits and switch networks?')){$('#aclNet').value=aclTarget;return;}
  loadACL();
};
$('#aclReload').onclick=()=>{if(aclDirty && !confirm('Discard unsaved policy edits and reload this network?'))return;loadACL();};
$('#aclText').addEventListener('input',()=>{aclDirty=true;$('#aclText').removeAttribute('aria-invalid');$('#aclMsg').textContent='Unsaved edits for network '+aclTarget+'.';});
$('#aclSave').onclick=async ()=>{
  const id=aclTarget;
  if(aclSaving || signingOut || !state || !stateFresh || !id || $('#aclNet').value!==id || $('#aclText').disabled)return;
  let rules;
  try{rules=JSON.parse($('#aclText').value||'[]');}
  catch{ $('#aclMsg').textContent='Invalid JSON. Fix the rules before saving.';$('#aclText').setAttribute('aria-invalid','true');$('#aclText').focus();return; }
  const generation=viewGeneration,request=++aclRequest;
  const current=()=>generation===viewGeneration && request===aclRequest && !signingOut && state && $('#aclNet').value===id;
  aclSaving=true;$('#aclSave').disabled=true;$('#aclReload').disabled=true;$('#aclNet').disabled=true;$('#aclText').disabled=true;$('#aclMsg').textContent='Saving policy for network '+id+'...';
  try{
    const r=await fetch('/admin/api/acl',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({network_id:id,rules})});
    if(!current())return;
    if(r.status===401){showLogin();return;}
    const j=await r.json().catch(()=>({}));
    if(!current())return;
    if(!r.ok){$('#aclMsg').textContent='Policy was not saved: '+(j.error||r.statusText);$('#aclText').disabled=false;$('#aclSave').disabled=false;return;}
    aclDirty=false;$('#aclText').disabled=false;$('#aclSave').disabled=false;$('#aclMsg').textContent='Saved policy for network '+id+'.';
  }catch{
    if(current()){$('#aclMsg').textContent='Could not confirm policy save. Reload to inspect the stored policy before retrying.';aclTarget='';}
  }finally{
    if(current()){aclSaving=false;$('#aclNet').disabled=false;$('#aclReload').disabled=false;}
  }
};
// Add a device. An invite is a link that names this server and the network
// and carries a key that works once. It is shown until the next invite, a
// network change or sign-out, and is never kept anywhere else in the page.
let inviteBusy=false, inviteFor='';
function clearInvite(){inviteFor='';$('#inviteResult').classList.add('hidden');$('#inviteLink').value='';$('#inviteQR').replaceChildren();$('#inviteCopyMsg').textContent='';$('#addDeviceBtn').textContent='Add a device';}
function validInvite(j){
  if(!j || typeof j.link!=='string' || typeof j.expires_at!=='string' || !Number.isFinite(Date.parse(j.expires_at)) || !Array.isArray(j.qr))return false;
  if(!/^https?:\/\/[^\s\/#?]+\/invite#n=[a-z0-9-]{1,32}&k=mnet_[A-Za-z0-9_-]{16,128}$/.test(j.link))return false;
  const size=j.qr.length;
  return size>=21 && size<=177 && j.qr.every(row=>typeof row==='string' && row.length===size && /^[01]+$/.test(row));
}
// rows is the server's QR matrix, one string of 0 and 1 per row. It is drawn
// with DOM calls only; the four light modules around it are what a camera
// needs to find the code.
function drawQR(rows){
  const svg=document.createElementNS('http://www.w3.org/2000/svg','svg'),back=document.createElementNS('http://www.w3.org/2000/svg','rect'),dark=document.createElementNS('http://www.w3.org/2000/svg','path');
  const quiet=4,size=rows.length+2*quiet;let d='';
  rows.forEach((row,y)=>{for(let x=0;x<row.length;x++)if(row[x]==='1')d+='M'+(x+quiet)+' '+(y+quiet)+'h1v1h-1z';});
  svg.setAttribute('viewBox','0 0 '+size+' '+size);svg.setAttribute('width','240');svg.setAttribute('height','240');svg.setAttribute('role','img');svg.setAttribute('aria-label','QR code for the invite link');svg.setAttribute('shape-rendering','crispEdges');
  back.setAttribute('width',String(size));back.setAttribute('height',String(size));back.setAttribute('fill','#fff');
  dark.setAttribute('d',d);dark.setAttribute('fill','#000');
  svg.append(back,dark);return svg;
}
async function addDevice(){
  if(inviteBusy || signingOut || !state || !stateFresh)return;
  const nets=state.networks||[], network=nets.length===1?nets[0].id:$('#inviteNet').value;
  if(!network)return;
  const generation=viewGeneration;inviteBusy=true;$('#addDeviceBtn').disabled=true;clearInvite();$('#addDeviceMsg').textContent='Getting an invite...';
  try{
    const invite=await api('/admin/api/invites',{network_id:network});
    if(generation!==viewGeneration || signingOut)return;
    if(!validInvite(invite))throw new Error('invalid invite');
    $('#inviteLink').value=invite.link;$('#inviteQR').replaceChildren(drawQR(invite.qr));$('#inviteResult').classList.remove('hidden');$('#addDeviceBtn').textContent='Add another device';inviteFor=network;
    $('#addDeviceMsg').textContent='Invite ready'+(nets.length>1?' for '+netName(network):'')+'.';
    load();
  }catch(error){
    if(generation!==viewGeneration || signingOut || error.message==='auth')return;
    $('#addDeviceMsg').textContent=error.responseReceived?'Invite was not created: '+error.message+'.':'Could not get an invite. Check your connection and try again.';
  }finally{inviteBusy=false;$('#addDeviceBtn').disabled=false;}
}
$('#addDeviceBtn').onclick=addDevice;
$('#inviteNet').onchange=()=>{clearInvite();$('#addDeviceMsg').textContent='';};
$('#inviteLink').addEventListener('focus',()=>$('#inviteLink').select());
$('#inviteCopy').onclick=async()=>{
  const link=$('#inviteLink').value;if(!link)return;
  $('#inviteCopyMsg').textContent='';
  try{await navigator.clipboard.writeText(link);if($('#inviteLink').value===link)$('#inviteCopyMsg').textContent='Link copied.';}
  catch{if($('#inviteLink').value!==link)return;$('#inviteLink').focus();$('#inviteLink').select();$('#inviteCopyMsg').textContent='Could not copy for you. The link is selected, so you can copy it yourself.';}
};
// Who can sign in to one network. Nothing is sent until Save, and Save sends
// both lists as they are shown. What comes back is what is stored.
let signInRequest=0, signInTarget='', signInReadFor='', signInSaving=false, signInDirty=false;
const signInFields=['#signInDomains','#signInSubjects'];
function signInLock(locked){for(const id of signInFields)$(id).disabled=locked;$('#signInSave').disabled=locked;}
function clearSignIn(){signInRequest++;signInTarget='';signInReadFor='';signInSaving=false;signInDirty=false;for(const id of signInFields)$(id).value='';signInLock(true);$('#signInMsg').textContent='';}
function validSignIn(rule,id){const list=value=>Array.isArray(value)&&value.every(item=>typeof item==='string');return !!rule && rule.network_id===id && list(rule.allowed_email_domains) && list(rule.allowed_subjects);}
function signInSummary(rule){return rule.allowed_email_domains.length+rule.allowed_subjects.length?'Only the people listed here can add a device to '+netName(rule.network_id)+' by signing in.':'Everyone this server allows can add a device to '+netName(rule.network_id)+' by signing in.';}
function showSignIn(rule){$('#signInDomains').value=rule.allowed_email_domains.join('\n');$('#signInSubjects').value=rule.allowed_subjects.join('\n');signInDirty=false;}
async function loadSignIn(){
  if(signingOut || !state || signInSaving)return;
  const generation=viewGeneration, request=++signInRequest, id=$('#signInNet').value;
  signInReadFor=id;signInTarget='';signInDirty=false;for(const field of signInFields)$(field).value='';signInLock(true);
  if(!id)return;
  $('#signInMsg').textContent='Reading the list...';
  const current=()=>generation===viewGeneration && request===signInRequest && !signingOut && state && $('#signInNet').value===id;
  try{
    const r=await fetch('/admin/api/networks/sso?network_id='+encodeURIComponent(id));
    if(!current())return;
    if(r.status===401){showLogin();return;}
    if(!r.ok)throw Error();
    const rule=await r.json();
    if(!current())return;
    if(!validSignIn(rule,id))throw Error();
    showSignIn(rule);signInTarget=id;signInLock(false);$('#signInMsg').textContent=signInSummary(rule);
  }catch{if(current())$('#signInMsg').textContent='Could not read this list. Press Reload before changing it.';}
}
$('#signInNet').onchange=()=>{
  if(signInDirty && signInTarget && !confirm('Discard your unsaved changes to who can sign in?')){$('#signInNet').value=signInTarget;return;}
  loadSignIn();
};
$('#signInReload').onclick=()=>{if(signInDirty && !confirm('Discard your unsaved changes to who can sign in?'))return;loadSignIn();};
for(const field of signInFields)$(field).addEventListener('input',()=>{signInDirty=true;$('#signInMsg').textContent='Not saved yet.';});
$('#signInSave').onclick=async ()=>{
  const id=signInTarget;
  if(signInSaving || signingOut || !state || !stateFresh || !id || $('#signInNet').value!==id || $('#signInSave').disabled)return;
  const lines=field=>$(field).value.split('\n').map(line=>line.trim()).filter(Boolean);
  const body={network_id:id,allowed_email_domains:lines('#signInDomains'),allowed_subjects:lines('#signInSubjects')};
  const generation=viewGeneration, request=++signInRequest;
  const current=()=>generation===viewGeneration && request===signInRequest && !signingOut && state && $('#signInNet').value===id;
  signInSaving=true;signInLock(true);$('#signInNet').disabled=true;$('#signInReload').disabled=true;$('#signInMsg').textContent='Saving...';
  try{
    const r=await fetch('/admin/api/networks/sso',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
    if(!current())return;
    if(r.status===401){showLogin();return;}
    const stored=await r.json().catch(()=>({}));
    if(!current())return;
    if(!r.ok){$('#signInMsg').textContent='Not saved: '+(stored.error||r.statusText);signInLock(false);return;}
    if(!validSignIn(stored,id))throw Error();
    showSignIn(stored);signInLock(false);$('#signInMsg').textContent='Saved. '+signInSummary(stored);
  }catch{
    if(current()){$('#signInMsg').textContent='Could not confirm the save. Press Reload to see what is stored before trying again.';signInTarget='';}
  }finally{
    if(current()){signInSaving=false;$('#signInNet').disabled=false;$('#signInReload').disabled=false;}
  }
};
let rowAction=null;
function clearRowAction(){rowAction=null;$('#rowActionPanel').classList.add('hidden');$('#rowActionMsg').textContent='';$('#rowActionInspect').classList.add('hidden');$('#rowActionInspect').disabled=false;}
function lockRowActions(){document.querySelectorAll('#pending button,#nodes button,#keys button,#nets button').forEach(button=>button.disabled=!!rowAction);}
function rowActionStatus(message,inspect=false){$('#rowActionMsg').textContent=message;$('#rowActionInspect').classList.toggle('hidden',!inspect);$('#rowActionMsg').focus();}
async function runRowAction(kind,id,route){
  if(rowAction || signingOut || !state || !stateFresh)return;
  const key=kind==='deleteKey', net=kind==='deleteNet', routed=kind==='shareRoute'||kind==='stopRoute', list=()=>net?state?.networks:key?state?.auth_keys:state?.nodes;
  const item=list()?.find(item=>item.id===id);if(!item)return;
  // A route choice is only sent for the offer and the approvals the owner saw.
  const seen=()=>JSON.stringify([list()?.find(item=>item.id===id),routed?state?.approved_routes?.[id]||[]:0]);
  const generation=viewGeneration, identity=seen();
  const table=net?'nets':key?'keys':item.approved?'nodes':'pending';
  const label=net?'Network '+netName(item.id)+', ID '+item.id:key?(item.note||'Auth key')+', network '+netName(item.network_id)+', key ID '+item.id:item.name+', '+item.ipv4+', network '+netName(item.network_id);
  const verb={approve:'Approve device',deny:'Deny device',remove:'Remove device',expire:'Expire device key',deleteKey:'Delete auth key',deleteNet:'Remove network',shareRoute:'Share '+route,stopRoute:'Stop sharing '+route}[kind];
  const consequence={deleteNet:'This removes the network, which has no devices, with its auth keys and access settings.',approve:'This approves this VPN device, not account membership.',deny:'This removes the pending request without approving the device. The device can ask to join again.',remove:'This removes this device from the network.',expire:'The device must rejoin.',deleteKey:'This prevents future joins with this auth key. Existing device credentials are separate.',shareRoute:'Other devices in this network will be able to reach these addresses through this device.',stopRoute:'Other devices in this network will no longer reach these addresses through this device.'}[kind];
  if(!confirm(verb+'?\n'+label+'\n'+consequence))return;
  if(generation!==viewGeneration || signingOut || !stateFresh || rowAction || seen()!==identity)return;
  const operation={kind,id,label};rowAction=operation;lockRowActions();
  const target=$('#'+table);target.parentNode.insertBefore($('#rowActionPanel'),target);$('#rowActionPanel').classList.remove('hidden');$('#rowActionInspect').classList.add('hidden');$('#rowActionMsg').textContent=verb+' pending: '+label+'.';
  const current=()=>rowAction===operation && generation===viewGeneration && !signingOut;
  try{
    const path={approve:'/admin/api/nodes/approve',deny:'/admin/api/nodes/deny',remove:'/admin/api/nodes/delete',expire:'/admin/api/nodes/expire',deleteKey:'/admin/api/authkeys/delete',deleteNet:'/admin/api/networks/delete',shareRoute:'/admin/api/nodes/routes',stopRoute:'/admin/api/nodes/routes'}[kind];
    await api(path,net?{network_id:id}:key?{id}:routed?{node_id:id,route,approve:kind==='shareRoute'}:{node_id:id});if(!current())return;
    const refreshed=await load();if(!current())return;
    if(!refreshed){rowActionStatus(verb+' request accepted, but the list could not be refreshed. Inspect the result before another action. '+label+'.',true);return;}
    rowAction=null;lockRowActions();rowActionStatus(verb+' request completed. List refreshed. '+label+'.');
  }catch(error){
    if(!current())return;
    if(error.responseReceived){rowAction=null;lockRowActions();rowActionStatus(verb+' was rejected. No retry was sent. '+label+'.');}
    else rowActionStatus('Could not confirm '+verb.toLowerCase()+'. Inspect the result before another action. No retry was sent. '+label+'.',true);
  }finally{
    if(rowAction===operation && generation!==viewGeneration)rowActionStatus('Action outcome needs inspection after the sign-out attempt. No action was repeated.',true);
  }
}
$('#rowActionInspect').addEventListener('click',async()=>{
  const operation=rowAction,generation=viewGeneration;if(!operation)return;
  $('#rowActionInspect').disabled=true;
  const refreshed=await load();if(rowAction!==operation||generation!==viewGeneration||signingOut)return;
  $('#rowActionInspect').disabled=false;
  if(!refreshed){rowActionStatus('Could not refresh the list. Action outcome is still unconfirmed. No retry was sent. '+operation.label+'.',true);return;}
  rowAction=null;lockRowActions();rowActionStatus('List refreshed for inspection. Check '+operation.label+' before choosing another action. No action was repeated.');
});
async function approve(id){await runRowAction('approve',id);}
async function delNode(id){await runRowAction('remove',id);}
async function delKey(id){await runRowAction('deleteKey',id);}
async function expireNode(id){await runRowAction('expire',id);}
let signingIn=false;
$('#loginBtn').onclick = async ()=>{
  if(signingIn)return;
  if(!$('#pw').value){ $('#loginMsg').textContent='Enter your operator password.'; $('#pw').setAttribute('aria-invalid','true'); $('#pw').focus(); return; }
  signingIn=true; $('#pw').removeAttribute('aria-invalid'); $('#loginBtn').disabled=true; $('#loginMsg').textContent='Signing in...';
  try{ await api('/admin/api/login',{password:$('#pw').value}); $('#pw').value=''; $('#pw').removeAttribute('aria-invalid'); $('#loginMsg').textContent=''; await load(); }
  catch(e){ $('#loginMsg').textContent=e.message==='auth'?'Password was not accepted. Try again.':e.status===429?'Too many sign-in attempts. Wait a minute, then try again.':'Could not sign in. Check your connection and try again.'; if(e.message==='auth')$('#pw').setAttribute('aria-invalid','true'); $('#pw').focus(); }
  finally{ signingIn=false; $('#loginBtn').disabled=false; }
};
$('#pw').addEventListener('input',()=>$('#pw').removeAttribute('aria-invalid'));
$('#pw').addEventListener('keydown', e=>{ if(e.key==='Enter') $('#loginBtn').click(); });
// A refresh that changes nothing on screen still has to confirm it ran. Only
// the button says so; the background refresh must not talk every ten seconds.
$('#refresh').onclick = async ()=>{
  $('#refreshMsg').textContent='';
  if(await load()===true)$('#refreshMsg').textContent='Dashboard refreshed at '+new Date().toLocaleTimeString()+'.';
};
async function signOut(){
  if(signingOut)return;
  const generation=++viewGeneration;signingOut=true;
  if(memberOperation)memberOperation={network:memberOperation.network,allow:memberOperation.allow,busy:false};
  clearMembers();clearGrant();lockMembership();clearInvite();$('#addDeviceMsg').textContent='';
  $('#logoutFeedback').classList.remove('hidden');$('#logoutMsg').textContent='Signing out...';
  $('#logout').disabled=true;$('#logoutRetry').disabled=true;$('#dashboardControls').disabled=true;
  try{await api('/admin/api/logout',{});showLogin();$('#loginMsg').textContent='Signed out.';}
  catch(error){
    if(error.message==='auth')$('#loginMsg').textContent='This session is no longer active.';
    else if(generation===viewGeneration){
      $('#logoutMsg').textContent='Sign-out was not confirmed. This session may still be active. Retry sign-out before leaving this device.';
      $('#logoutMsg').focus();$('#logoutFeedback').scrollIntoView({block:'start'});
    }
  }finally{
    signingOut=false;$('#logout').disabled=false;$('#logoutRetry').disabled=false;$('#dashboardControls').disabled=!!state&&!stateFresh;
    if(memberOperation){$('#memberMsg').textContent='Sign-out was not confirmed. The membership change is still unconfirmed. Inspect grants before making another change.';lockMembership();}
  }
}
$('#logout').onclick=signOut;
$('#logoutRetry').onclick=signOut;
const createStates={newNet:{busy:false,uncertain:false},newKey:{busy:false,uncertain:false},firstNet:{busy:false,uncertain:false}};
function enableCreateForm(id,enabled){document.querySelectorAll('#'+id+' input,#'+id+' select,#'+id+' button').forEach(control=>control.disabled=!enabled);}
function clearCreateForms(){for(const id of ['newNet','newKey','firstNet']){createStates[id].busy=false;createStates[id].uncertain=false;enableCreateForm(id,true);$('#'+id).reset();$('#'+id+'Msg').textContent='';$('#'+id+'Inspect').classList.add('hidden');$('#'+id+'Inspect').disabled=false;}}
async function createFromForm(id,path,body){
  const operation=createStates[id];
  if(operation.busy || operation.uncertain || signingOut || !state || !stateFresh)return;
  const generation=viewGeneration;operation.busy=true;enableCreateForm(id,false);$('#'+id+'Msg').textContent='Creating...';
  try{
    const made=await api(path,body);
    if(generation!==viewGeneration || signingOut)return;
    if(id==='newNet')$('#netName').value='';
    else if(id==='newKey'){$('#keyNote').value='';$('#keyTTL').value='';}
    $('#'+id+'Msg').textContent=id==='newNet'?'Network created. Inspect the Networks table.':id==='newKey'?'Auth key created. Inspect the Auth keys table and keep it private.':'';
    const loaded=await load();
    if(id==='firstNet' && loaded===true && generation===viewGeneration && !signingOut)firstNetworkReady('Network '+(typeof made.name==='string'?made.name:body.name)+' created. Add your first device.');
  }catch(error){
    if(generation!==viewGeneration || signingOut)return;
    if(error.responseReceived){$('#'+id+'Msg').textContent='Not created: '+error.message+(id!=='newKey' && error.message==='invalid name'?'. Use 1 to 32 letters, digits or hyphens with no spaces, starting and ending with a letter or digit.':'');}
    else{operation.uncertain=true;$('#'+id+'Inspect').classList.remove('hidden');$('#'+id+'Msg').textContent=id==='firstNet'?'Could not confirm the network was created. Check again before sending the name once more.':'Could not confirm creation. Inspect the result before retrying. Reload this page after checking.';}
  }finally{
    if(generation===viewGeneration && !signingOut){operation.busy=false;if(!operation.uncertain)enableCreateForm(id,true);if(document.activeElement===document.body)$('#'+id+'Msg').focus({preventScroll:true});}
  }
}
for(const id of ['newNet','newKey'])$('#'+id+'Inspect').onclick=async()=>{
  const generation=viewGeneration;$('#'+id+'Inspect').disabled=true;
  const loaded=await load();
  if(generation!==viewGeneration || signingOut)return;
  $('#'+id+'Inspect').disabled=false;
  if(!loaded){$('#'+id+'Msg').textContent='Could not inspect the result. Creation remains unconfirmed. Try inspection again.';return;}
  const table=$(id==='newNet'?'#nets':'#keys');table.focus();table.scrollIntoView({block:'center'});
};
// First run: once the network exists the step is gone, so the result is said
// in the Add a device card and the keyboard is put on its button.
function firstNetworkReady(message){if(noNetworks())return;$('#addDeviceMsg').textContent=message;$('#addDeviceBtn').focus();}
$('#firstNet').onsubmit=e=>{
  e.preventDefault();
  const name=$('#firstNetName').value.trim();
  if(!name){$('#firstNetMsg').textContent='Enter a network name.';$('#firstNetName').focus();return;}
  createFromForm('firstNet','/admin/api/networks',{name});
};
// Checking settles an unanswered creation either way: the network is there
// and Add a device is ready, or it is not and the name can be sent again.
$('#firstNetInspect').onclick=async()=>{
  const generation=viewGeneration;$('#firstNetInspect').disabled=true;
  const loaded=await load();
  if(generation!==viewGeneration || signingOut)return;
  $('#firstNetInspect').disabled=false;
  if(loaded!==true){$('#firstNetMsg').textContent='Could not check. The network may or may not exist. Check again.';return;}
  createStates.firstNet.uncertain=false;$('#firstNetInspect').classList.add('hidden');enableCreateForm('firstNet',true);
  if(noNetworks()){$('#firstNetMsg').textContent='No network was created. You can send the name again.';$('#firstNetName').focus();}
  else{$('#firstNetMsg').textContent='';firstNetworkReady('Your network was created. Add your first device.');}
};
$('#newNet').onsubmit=e=>{
  e.preventDefault();
  const name=$('#netName').value.trim();
  if(!name){$('#newNetMsg').textContent='Enter a network name.';$('#netName').focus();return;}
  createFromForm('newNet','/admin/api/networks',{name});
};
$('#newKey').onsubmit=e=>{
  e.preventDefault();
  const network=$('#keyNet').value,ttl=$('#keyTTL').value===''?0:Number($('#keyTTL').value);
  if(!network){$('#newKeyMsg').textContent='Choose a network first.';$('#keyNet').focus();return;}
  if(!Number.isSafeInteger(ttl) || ttl<0){$('#newKeyMsg').textContent='Enter a whole number of hours,0 or more.';$('#keyTTL').focus();return;}
  createFromForm('newKey','/admin/api/authkeys',{network_id:network,note:$('#keyNote').value,reusable:$('#keyReusable').checked,ttl_hours:ttl});
};
load();
setInterval(()=>{ if(!$('#app').classList.contains('hidden')) load(); }, 10000);
</script>
</body>
</html>`
