# Web member and operator layouts

Updated 19 November 2026, Australia/Sydney. These are implemented Go-served pages, captured in an isolated real Chrome browser against local disposable control/store fixtures. Member sign-in uses a local test identity provider. No user account, production deployment, Multies change or app release is implied.

The earlier independently chosen gray-green/teal treatment connected the landing page, member account, sign-in recovery and operator dashboard to the Android visual system. Member and operator paths remain separate. Device approval, account membership and current connectivity retain their existing meaning. The legal/provider identity text is unchanged.

## Inspected pixels

- [Landing](ui/web/account-landing.png): separate member/operator entry cards and explicit development/manual-setup limits.
- [Member mobile,390px](ui/web/account-mobile.png): approved devices, readable mesh addresses and stacked Refresh/Sign out actions.
- [Empty member list](ui/web/account-empty.png): empty is not confused with failure or online status.
- [Sign-in recovery](ui/web/account-login-failed.png), [320px/200% text](ui/web/account-recovery-320-top.png): no provider errors or private callback parameters echoed; real return-to-sign-in route.
- [Member lower actions,320px/200% text](ui/web/account-320-large-bottom.png): scroll-reachable Refresh and Sign out; browser-session/VPN distinction remains visible.
- [Operator sign-in](ui/web/dashboard-login.png), [overview](ui/web/dashboard-overview.png), [320px top](ui/web/dashboard-320-top.png): persistent labels, larger controls and section navigation.
- [Keyboard-focused table far edge,320px](ui/web/dashboard-320-table-end.png): table overflow stays within the card and has keyboard focus. ArrowRight is tested as actual browser input; the final far-edge screenshot uses scrollLeft, not a claimed End-key shortcut.
- [Policy edit then save,320px/200% text](ui/web/dashboard-320-large-policy-action.png): Save policy follows the editor with spacing. Existing API/authorization behavior is unchanged.

Images with top/overview in their filename are crops of actual browser output. The lower-action images are actual320x720 viewport captures after scrolling. Others are full-page captures. Random network IDs and device names belong to disposable local fixtures, not a real customer's network. Root font-size200% checks enlarged text, not every browser/OS zoom or accessibility combination.

## Reproduce

Chrome (or CHROME_BIN), Node22 and Go are needed. Output directories must exist.

```sh
mkdir -p /tmp/mnet-web-account /tmp/mnet-web-admin
MNET_ACCOUNT_SHOTS=/tmp/mnet-web-account MNET_ACCOUNT_BROWSER=1 go test -race -count=1 -timeout=2m ./internal/control -run '^TestAccountRealChrome$'
MNET_DASHBOARD_SHOTS=/tmp/mnet-web-admin node scripts/dashboard-validation.mjs
go test -race -count=1 ./...
go vet ./...
sh scripts/check-secrets.sh
```

The existing browser regressions retain real sign-in/logout, identity-filtered account reads, empty/error/retry handling, stale/lost responses, reviewed manual grants, removal, HTML-as-text and session-replay checks. New geometry assertions check320px layouts,200% root text, lower action placement, table keyboard scrolling and policy edit/save order. They are regression coverage, not full accessibility certification. Initial enlarged-text failures exposed header/heading overflow and were fixed before these captures. End did not scroll the table horizontally; ArrowRight is the tested key.

This checkpoint does not cover native phone/browser integration, physical-device networking, new Multies enrollment, all assistive technologies or production load. Existing signing, release and native-control gates remain separate. The manual request and verified device-approval success follow-up is described below.

## Device-request and approved-device follow-up

The manual [device-request page](ui/web/approval-request.png) now matches the rest of the UI. It labels the ID as supplied by the link, rather than claiming an unverified device is currently waiting. It takes the operator to the same dashboard pending-row anchor. Missing IDs use the dashboard root, not a fabricated node ID. IDs stay text and are URL-fragment encoded. [320px/200% action viewport](ui/web/approval-request-320-action.png).

The actual [verified OIDC approval success page](ui/web/device-approved.png) now says Device approved, not Device connected/on the mesh. The callback has verified identity and persisted approval, not measured live connectivity. It guides the user back to Mnet to check connection status. Existing provider/legal text and the actual approval mechanism are unchanged. [320px/200% status viewport](ui/web/device-approved-320-status.png).

The real Chrome fixture follows the local provider authorization redirect, code exchange and actual persisted node approval in a separate disposable network. It verifies that approval does not create member-account access. Existing OIDC signature, identity escape and admission tests are retained. The dashboard browser fixture checks the manual link still requires operator sign-in, ID-as-text/encoded-fragment behavior, missing-ID guidance and enlarged-text layout. A later source change serves refused, expired, stale-link and busy device sign-in responses as a readable page with the unchanged status and escaped reason, and adds an approval confirmation page before sign-in starts. The real Chrome fixture presses that confirmation. The committed images in `ui/web` and `ui/multies` predate those pages and the 44px phone tap-target changes; they were not regenerated.


## Invite links and the simpler operator dashboard

Added 11 December 2026, Australia/Sydney. This section describes source in `internal/control` and what `scripts/dashboard-validation.mjs` drove in headless Chrome for Testing 158 on Linux against disposable local control servers. Nothing here was run on a phone, on a hosted server or in hosted CI. No images were committed for it; the committed images above predate this layout and were not regenerated.

### What the operator sees

The dashboard default view is two cards and one folded group.

- First run, with no network: one card, "Name your network", with a labelled name field already filled with `home` and one button, Create network. Add a device and Devices are not shown, and their chips lead to this step. After the network is created, Add a device is ready without a reload.
- Add a device: one primary button. Pressing it sends `POST /admin/api/invites` and shows the invite link in a read-only field with Copy, the same link as a QR code, and the sentence "Works once, for 24 hours." A network picker appears only when there is more than one network. The QR code is an inline SVG built with `createElementNS` from the module rows the server returns; no server string is written with `innerHTML`. Pressing the button again makes a new invite and does not cancel the earlier one.
- Devices: one card. Devices waiting for approval come first under "Waiting for your approval" and that group is absent when nothing is waiting. Approved devices follow under "On your network" with Name, Status, Last seen and Actions. Status reads "Connected to server" or "Not connected to server". Network, address, sign-in identity, relay connection, reported addresses, key expiry and the Expire key action are in a per-device Details disclosure that stays open across the 10-second refresh.
- Advanced settings: one collapsed `<details id="advancedSettings">` that holds Networks, Auth keys, Account membership grants and ACL policy with their earlier element ids and behaviour. A chip, or an address saved before the change such as `/admin#keySection`, opens it at that section. Invite keys are ordinary one-time keys with the note `invite`, so they are listed under Auth keys and deleting one there cancels the invite.

The three chips are Add a device, Devices and Advanced settings. The landing page section "Adding a device" now tells a newcomer to ask for an invite link.

### The invite endpoint

`POST /admin/api/invites` takes `{"network_id":"..."}` behind the same operator session, same-origin and JSON checks as the other admin writes. It creates a one-time key that expires after 24 hours and answers `{link, expires_at, qr}`, where `qr` is one string of `0` and `1` per row (error correction level M, no quiet zone; the dashboard adds a four-module margin). The audit entry is `invite_create` with the network id and never the key. An unknown network gets the same 400 answer as key creation. When the server's public address is plain http on a host other than loopback, the answer is 409 with a sentence about restarting with an https `-base-url`, because clients refuse such a link.

### The page an invite opens

`GET /invite` is one static page. The network name and key are in the fragment, which browsers do not send, and the inline script reads `location.hash`. It shows the network name, step 1 "Install Mnet", step 2 with the primary button "Open in Mnet" whose address is the `mnet://invite?...` app link, an "On a computer" section with the single command `mnet up "<link>"` and Copy command, and Copy invite link. A missing or malformed fragment shows the heading "This invite link is incomplete", asks the reader to get a new one from the person who invited them, and offers no button; the shapes are the two patterns in `internal/invite/invite.go`, and a Go test fails if they drift. With scripts off the page says "Copy this page's address and paste it into Mnet under Join with an invite."

Step 1 carries no download link because the repository holds no canonical install address. The page answers only GET and HEAD and sends `Cache-Control: no-store`, `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff` and a content security policy of `default-src 'none'` with inline script and style only, `frame-ancestors 'none'`, `form-action 'none'` and `base-uri 'none'`. It has no form and makes no request.

### What the browser check drives

```sh
mkdir -p /tmp/mnet-web-admin
MNET_DASHBOARD_SHOTS=/tmp/mnet-web-admin node scripts/dashboard-validation.mjs
```

The pictures for this section are named `add-device-*.png`, `invite-page-*.png` and `dashboard-simple-*.png`. In that run the script:

- starts a server with no network, checks the single first-run step at 360, 412 and 320 px with 200% text, creates `home`, presses Add a device and checks the link parses back to that network;
- reads the real request for the invite on the wire: same-origin `Origin`, `Sec-Fetch-Site: same-origin`, no `Referer`;
- compares the drawn SVG with the rows the server sent, module by module, and checks the three finder patterns;
- joins a device once with the key from the link through the real `/api/join`, then checks a second join with the same key is refused;
- copies the link through the real clipboard and checks the refusal message when clipboard access is denied;
- checks no horizontal overflow at 320, 360 and 412 px and at 320 px with 200% text, 44 px tap targets on the new controls, and visible borders in forced colours;
- checks the default view shows none of the moved controls and none of the words auth key, ACL, node, policy, membership, issuer or JSON, and opens Advanced settings before using anything inside it;
- opens `/invite` with a valid fragment, a malformed one and with script execution disabled, checks the app link, command, copy buttons and keyboard order, and checks that every request the page caused was a GET for `/invite` carrying no fragment, network name or key.

Outside that script, a scratch run decoded the QR pictures at each width with a separate reader (zxing-cpp) and got the link shown beside them. That decoder is not part of the repository or its gates.

Not covered: scanning the code with a phone camera, opening the `mnet://` link in an installed app, any assistive technology beyond the accessibility tree Chrome reports, and browsers other than Chrome.


## Route approval, sign-in per network and the app link

Added 12 December 2026, Australia/Sydney. Source in `internal/control`. Driven in headless Chrome on Linux against disposable local control servers by `scripts/dashboard-validation.mjs` and, for the sign-in editor, by `scripts/account-validation.mjs` through `MNET_ACCOUNT_BROWSER=1 go test -run TestAccountRealChrome ./internal/control`. No images were committed for it.

- **A device that offers a subnet.** Its row in Devices gains a line, "Wants to share 192.168.1.0/24", with an Approve button. Approve asks once in the browser's own confirm box, naming the route, the device, its address and its network, and saying that other devices in the network will be able to reach those addresses through this device. After approval the line reads "Sharing 192.168.1.0/24" with Stop. The route text is written with escaping and carried on the button as `data-route`. A device that offers nothing has no such line.
- **Get the app.** With `-app-url` set, step 1 of the invite page has a "Get the app" button (`#getApp`) and the Add a device card has a "Get the app" link (`#appLink` in `#appLinkRow`). Both open the configured `https` address in a new tab. Without the flag neither exists, and the paragraph above about step 1 carrying no link still describes the page.
- **Who can sign in to add a device.** Inside Advanced settings, and only when SSO is on, a section (`#signInSection`) holds a network picker, one field for email domains, one for subject IDs, Save and Reload, and a status line. Switching networks or reloading with unsaved edits asks before discarding them.

What the browser checks add: the offered route is shown and not shared, Approve changes the row and the stored state, Stop changes it back, the app link is present with the flag and absent without it, and the sign-in editor is absent without SSO. The account check drives the editor against the local signed fake provider and reads the refusal page a person outside the rule gets. Checking the route section and the app link by breaking the code made the script fail; the editor section was not checked that way.

Not covered: any browser other than Chrome, a hosted server, and a live identity provider.

## Local Multies branding correction

The later19November correction replaces the independently chosen treatment with the actual Multies default identity and components. See multies-brand-alignment.md for pinned source provenance, local verification and remaining platform limits. Earlier images above remain historical layout evidence, not the current brand reference. Engineering-docs publication was subsequently approved. Current source and inspected synthetic pixels are published in the Multies brand/UI checkpoint; earlier images above remain historical. This does not release an app or deploy the hosted control service.
