package control

import (
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// inviteCSP lets the page run its own inline script and style and nothing
// else. With no connect, image, form or frame source it cannot send the
// part of its address after '#' anywhere, even if its script were changed.
const inviteCSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"

// handleInvitePage serves the page an invite link opens. The network and
// the one-time key sit after '#' in that link, so they never reach this
// handler, its logs or a proxy in front of it: the page is the same for
// everyone and its script reads them from the address in the browser.
func (s *Server) handleInvitePage(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", inviteCSP)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		writeErr(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	page := s.inviteHTML
	if page == "" {
		page = invitePage
	}
	io.WriteString(w, page)
}

// maxAppURLBytes bounds the app address; it is repeated in two pages.
const maxAppURLBytes = 2048

// cleanAppURL checks the address an operator gives for getting the app. The
// people they invite are told to follow it, so it must be an ordinary https
// address: no other scheme, no missing host and no user name or password.
// The refusal never repeats the value, which may hold a password.
func cleanAppURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	refused := errors.New("the app address (-app-url) must be a full https address with a host, such as https://example.com/mnet, with no user name or password")
	if len(raw) > maxAppURLBytes || strings.TrimSpace(raw) != raw {
		return "", refused
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return "", refused
	}
	return u.String(), nil
}

// The install step is the only part of the invite page that depends on the
// server's settings, and only on the app address. Without one the page is
// invitePage itself, byte for byte. With one, step 1 links to it: a new tab,
// so the invite stays open, and no opener or referrer for the other site.
const inviteInstallStep = `<h2>1. Install Mnet</h2><p>Put the Mnet app on this device. The person who invited you can tell you where to get it. If you already have it, go to step 2.</p>`

func invitePageFor(appURL string) string {
	if appURL == "" {
		return invitePage
	}
	return strings.Replace(invitePage, inviteInstallStep, `<h2>1. Install Mnet</h2><p>Put the Mnet app on this device. If you already have it, go to step 2.</p><a class="button secondary" id="getApp" href="`+html.EscapeString(appURL)+`" target="_blank" rel="noopener noreferrer">Get the app</a>`, 1)
}

// The two patterns in the script are the ones in internal/invite; a test
// compares them with that file. The page rebuilds the link from its own
// origin and the two checked values, so what it hands to the app or shows
// as a command is always in the one form every client reads.
var invitePage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Mnet invite</title><style>` + strings.ReplaceAll(joinPageStyle, "%%", "%") + `h1,h2{overflow-wrap:anywhere}h2{font-size:1.125rem;line-height:1.3;letter-spacing:-.01em;margin:28px 0 4px}button.button{border:0;font:inherit;font-weight:600;cursor:pointer}.button.secondary{background:#e8e8ed;color:#1d1d1f}.actions{display:flex;flex-wrap:wrap;gap:0 12px}#command{user-select:all}[hidden]{display:none!important}footer{font-size:.875rem;color:#5a5a5f;line-height:1.65;margin-top:24px;overflow-wrap:anywhere}@media(forced-colors:active){button.button,.button{border:1px solid ButtonText}:focus-visible{outline-color:Highlight}}</style></head><body><div class="shell"><header><svg aria-hidden="true" width="40" height="40" style="flex-shrink:0;vertical-align:middle;margin-right:12px" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#1D1D1F" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>Mnet</header>
<main class="card"><p class="eyebrow">Invitation</p><h1 id="title">You have been invited to a private network</h1>
<noscript><p>Copy this page's address and paste it into Mnet under Join with an invite.</p></noscript>
<div id="ready" hidden>
` + inviteInstallStep + `
<h2>2. Join the network</h2><a class="button" id="open">Open in Mnet</a><p class="hint">This invite works once. If nothing opens, install Mnet first, then come back to this page.</p>
<h2>On a computer</h2><p>Install Mnet, then run this one command:</p><code id="command"></code>
<div class="actions"><button class="button secondary" id="copyCommand" type="button">Copy command</button><button class="button secondary" id="copyLink" type="button">Copy invite link</button></div>
<p class="hint" id="copied" role="status" aria-live="polite"></p>
</div>
<div id="broken" hidden><p>Part of the link is missing or was changed on the way here. Ask the person who invited you to send a new one.</p></div>
</main><footer>Mnet is provided by Fintex Australia Pty Ltd (ABN 60 688 406 108), New South Wales, Australia.</footer></div>
<script>
(function(){
var networkForm=/^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/,keyForm=/^mnet_[A-Za-z0-9_-]{16,128}$/;
var el=function(id){return document.getElementById(id);},link='';
// Returns the invite this address carries, or null. Nothing here leaves the page.
function read(){
  var origin=location.origin,values;
  if(!/^https?:\/\/[A-Za-z0-9.:\[\]-]+$/.test(origin))return null;
  try{values=new URLSearchParams(location.hash.slice(1));}catch(e){return null;}
  var n=values.getAll('n'),k=values.getAll('k');
  if(n.length!==1||k.length!==1||!networkForm.test(n[0])||!keyForm.test(k[0]))return null;
  var full=origin+'/invite#n='+n[0]+'&k='+k[0];
  if(full.length>512)return null;
  return {origin:origin,network:n[0],key:k[0],link:full};
}
function show(){
  var invite=read();
  el('ready').hidden=!invite;el('broken').hidden=!!invite;el('copied').textContent='';
  if(!invite){link='';el('title').textContent='This invite link is incomplete';el('open').removeAttribute('href');el('command').textContent='';return;}
  link=invite.link;
  el('title').textContent='You have been invited to a private network named '+invite.network;
  el('open').setAttribute('href','mnet://invite?s='+encodeURIComponent(invite.origin)+'&n='+encodeURIComponent(invite.network)+'&k='+encodeURIComponent(invite.key));
  el('command').textContent='mnet up "'+invite.link+'"';
}
function copy(text,done,refused){
  var status=el('copied');status.textContent='';
  if(!text)return;
  if(navigator.clipboard&&navigator.clipboard.writeText)navigator.clipboard.writeText(text).then(function(){status.textContent=done;},refused);else refused();
}
el('copyCommand').addEventListener('click',function(){copy(el('command').textContent,'Command copied.',function(){
  var range=document.createRange(),selection=getSelection();range.selectNodeContents(el('command'));selection.removeAllRanges();selection.addRange(range);
  el('copied').textContent='Could not copy for you. The command is selected, so you can copy it yourself.';
});});
el('copyLink').addEventListener('click',function(){copy(link,'Invite link copied.',function(){
  el('copied').textContent='Could not copy for you. Copy the address of this page from the address bar instead.';
});});
addEventListener('hashchange',show);
show();
})();
</script></body></html>`
