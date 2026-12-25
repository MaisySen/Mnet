# Operating Mnet test builds

Development only. These setup examples are not production certification. Check [STATUS](STATUS.md) for the source/release/deployment split and [native validation](native-platform-validation.md) before relying on a platform.

## Find the right procedure

| Need | Start here |
| --- | --- |
| Check what is actually shipped or verified | [Current status](STATUS.md) |
| Add a device without typing a server, network or key | [Invite links](#invite-links) |
| Let people in a Multies workspace add their devices | [Joining through Multies](#joining-through-multies) |
| See how a workspace device is shared, and the order to release in | [Device permissions](#device-permissions) |
| Run the control service or a node | [Control plane](#control-plane), [nodes](#nodes) |
| Recover enrollment or inspect startup | [Saved enrollment](#incomplete-saved-enrollment), [save recovery](#enrollment-response-and-local-save-recovery), [readiness wait](#bounded-cli-readiness-wait), [private JSON status](#machine-readable-private-status) |
| Set up read-only member sign-in | [OIDC setup](#sso-login-oidc), [account flow](#account-http-flow), [explicit grants](#operator-membership-management-verified-source) |
| Inspect explicit account grants | [Private operator inspection](#operator-membership-inspection) |
| Understand routes or network limits | [Subnet/exit scope](#exit-nodes-and-subnet-routes), [ingress limits](#reverse-proxies-and-admission-limits) |
| Share a Windows computer's screen | [Sharing a Windows computer](#sharing-a-windows-computer), and [trying it step by step](#trying-the-windows-host-step-by-step) |
| Share a Linux computer's screen | [Controlling a Linux computer](#controlling-a-linux-computer) |
| See and use a shared computer | [From a phone](#using-a-shared-computer-from-a-phone), [from a browser](#viewing-a-screen-in-a-browser) |
| Get smooth video from a computer | [Installing ffmpeg](#smoother-video-installing-ffmpeg) |
| Use Android hosting/control safely | [Current Android session limits](#android-session-operation-and-recovery), [framework coverage](../android/framework-tests/README.md) |
| Check test methods and historical results | [Native/kernel validation](native-platform-validation.md), [release history](RELEASES.md) |

## Invite links

An invite link carries everything a device needs to join one network: the server, the network name and a one-time key. The operator creates it with **Add a device** on the dashboard and sends the link or shows its QR code. Nobody types a server, network or key.

- The link works once and for 24 hours. A second device needs its own invite.
- The key sits after the `#` in the link. Browsers do not send that part to the server, so it stays out of access logs and Referer headers. Treat the whole link as a secret until it is used all the same.
- Links are `https`. Plain `http` is accepted only for a control plane on the same computer (`localhost` or a loopback address), which is what a local trial uses.
- A link never joins by itself. The phone app shows the network and the server and waits for a tap. The command line prints `Joining NETWORK on HOST` before it asks the daemon.

On a computer, with `mnetd` already running:

```bash
mnet --state /var/lib/mnet up "https://control.example.com/invite#n=home&k=mnet_..."
```

Keep the double quotes: the link contains `#` and `&`, which a shell would otherwise cut or run. Add `--name NAME` to choose the device name. The link cannot be combined with `--server`, `--network` or `--auth-key`; it already answers them. This quoting was exercised on Linux only.

The command follows its request for up to eight seconds and says how it ended:

- `Connected to home as laptop (100.64.0.2)`, exit status 0.
- An approval link, when the network wants an operator to approve the device, exit status 0.
- A reason on standard error and exit status 1 when the join was refused. A used or expired invite says so: `this invite has already been used or has expired; ask for a new invite link`.
- ``Can't reach HOST yet. Mnet keeps trying; `mnet status` shows progress and `mnet down` stops it.`` on standard error and exit status 75 when the server could not be reached. See [staying connected](#staying-connected).
- `Still connecting. Check mnet status in a moment.` and exit status 75 when nothing was decided in that time. `mnet wait` is the bounded way to wait longer.

A script that treated any exit status 0 as "request accepted" should now read 0 as connected or waiting for approval, 75 as still under way, and 1 as failed.

For an unattended first start, `mnetd -state /var/lib/mnet -up -invite "LINK"` joins with the link (`-invite` implies `-up`). Prefer `mnet up` whenever a daemon is already running: a link given to `mnetd` stays in that process's command line for as long as it runs. Service definitions never take an invite; after the first join the saved identity is enough and the unit keeps a plain `-up`.

A device that already belongs to a network refuses an invite for a different one and changes nothing. The message names the network and server it belongs to and points at `mnet leave`. Reconnect with a plain `mnet up`, or [leave](#leaving-a-network) first and then open the new invite.

**A link to the app.** There is still no published place to install Mnet from, so the invite page cannot name one by itself. Start `mnet-control` with `-app-url https://...` to add a "Get the app" button to step 1 of the invite page and a "Get the app" link to the dashboard's Add a device card. The address must be `https`; anything else stops startup with the reason. Without the flag both pages are exactly as before (the invite page is byte-identical). There is no environment variable for it.

The older form, `mnet up --server URL --network NAME [--auth-key KEY]`, still works and is described under [nodes](#nodes).

## Leaving a network

A device removes itself. Nobody has to delete it on the dashboard first.

On a computer:

```bash
mnet --state /var/lib/mnet leave
```

It stops the connection, tells the server to remove this device (one request, five seconds at most), and deletes the saved identity: key pair, server, network, device credential, auth key, name and routing roles. The next `mnet up` may join any network, and joins as a new device with a new key. It prints one line and ends with exit status 0:

- `Left home. This device is no longer on it.`
- `Left home on this device, but the server could not be told. Remove this device in the dashboard if it is still listed.` The device has left either way; only the server's list is stale.
- `This device is not on a network.`

On Android the same thing is **Settings**, then **Sign out**. It asks once, in a sheet at the foot of the screen: for a network joined with an invite "Leave NETWORK? This phone will stop being part of it. To come back you will need a new invite." with Leave, and for a workspace joined through Multies "Sign out of WORKSPACE? This phone will be removed from WORKSPACE. To come back, continue with Multies again." with Sign out. It stops the VPN, removes the membership and returns to Welcome. Consent to the VPN disclosure, the notification question and the battery choice are kept. With Always-on VPN switched on for Mnet, Android owns the connection: the app says to turn that off in Android Settings first and changes nothing. iOS has no leave action yet.

On the server, `POST /api/leave` is authenticated like every other device call (the device's ID and token in the request headers, no body). It removes only the caller, wakes the other devices' map polls, and records `node_leave` with the device's name and ID in the audit log. A second call with the same credential is refused as unknown. One client address may make 20 such calls at once and 60 a minute; past that the answer is 429 with `Retry-After` and the device stays.

Checked on Linux with the real kernel interface in disposable network namespaces on 2026-12-12: join, leave (the server listed no device, the interface and the saved identity were gone), join a second network with the same state directory as a new device with a different key, and leave with the server stopped. The Android flow also ran once by hand on an Android 14 emulator (join by invite, Leave this network, the server no longer listed the phone, join a second network), not on a phone.

## Joining through Multies

A person in a Multies workspace can add a device without an invite. On the phone they choose **Continue with Multies** and allow it on the Multies page, or they scan the QR code that **Add a device** shows in Multies. Multies tells this server who approved the device and for which workspace. The device joins that workspace's network and sees the other devices of the same workspace, with their owners' names. Devices of different workspaces never see each other.

**Turning it on.** Start `mnet-control` with both of these:

- `-multies-url https://multies.example`, or `MNET_MULTIES_URL`. It must be `https`. Plain `http` is accepted only for a Multies running on the same computer, for development.
- The service secret in `MNET_MULTIES_SECRET`, or `-multies-secret`. Prefer the environment variable: a flag value can be read in the process list.

Devices that join through Multies live only in the server's registry. On a public server that registry must be the [state held by Multies](#state-held-by-multies) (`-state-store multies`): with the state file, `-multies-url` is accepted only when `-base-url` is `localhost` or a loopback address, for testing on one computer, and otherwise startup stops and says so.

Behind a hosting proxy, set `-trusted-proxies` (or `MNET_TRUSTED_PROXIES`) to the address range that proxy connects from. Otherwise every request seems to come from the proxy, and all devices share the limits kept per client address below.

With only one of them the feature stays off and startup says which one is missing. With an address that is not `https`, or a secret shorter than 16 characters or containing spaces, startup stops with the reason. Startup logs `multies: ON` and the Multies address; it never prints the secret, and neither does `-h`.

**The service secret** is one random value that this server and Multies share. Multies keeps it as `MNET_SERVICE_SECRET`. This server sends it when it asks Multies about a device, and Multies sends it when it asks this server which devices are online or tells it that a device was removed. Use at least 32 random characters, keep it out of tickets and chat, and change it on both sides together. While the two sides disagree, new devices are told "Can't reach Multies right now" and the checks below fail.

**What a device sends.** The app first asks `POST /api/multies/enroll/begin` with its public key and gets a one-use challenge that lasts two minutes. It then sends `POST /api/multies/enroll` with an answer only the holder of the private key can compute, plus what Multies gave it. This server checks the answer, asks Multies, and requires that Multies approved this exact device key. `GET /api/multies/config` tells the app whether the feature is on and where Multies is. Both enroll routes are limited per client address like `/api/join`, and one client address may hold at most 8 begun enrollments at once. Anyone can begin an enrollment, so the calls this server makes to Multies' exchange and redeem routes are limited twice: each client address may cause at most 10 a minute (an office sharing one address still joins about ten phones a minute), and all callers together at most 120 a minute with a burst of 40. The address's own limits are checked first, so a request refused by them, for a wrong proof or as malformed uses none of the shared allowance, and a few addresses cannot block everyone's joins. Over either limit the app is answered 429 "Too many devices are joining right now. Try again in a minute." with `Retry-After`, and its begun enrollment stays good for the retry. When Multies refuses, a sign-in is answered "Multies did not approve this device. Start again." and an add code "This code no longer works. Make a new one in Multies."

**The workspace network.** The first device of a workspace creates its network, named `ws-` and the workspace ID. Later devices of that workspace join the same network, found by the workspace ID. These networks take devices only through Multies: invites, auth keys and approval requests are refused for them. A device enrolled again with the same key keeps its name and address and gets a new device credential; the old one stops working.

**Checks.** Every 60 seconds this server asks Multies about every device that joined through Multies, 200 at a time. A device Multies explicitly no longer allows (removed in Multies, member removed or disabled, workspace suspended) is cut off at once: it gets 401 on its map, its relay connection is closed, and the other devices forget it on their next map. That happens in memory, before and whether or not its removal can be saved; when the save fails the device stays cut off and the removal is tried again every check round, also when Multies does not answer the round. The device is forgotten once the removal is saved, or let back in if a later check allows that enrollment again. An answer that allows a device but names another owner or workspace than it enrolled with removes nothing and counts as a failed check. Multies can also tell this server directly (`POST /api/multies/revoked`), which cuts the device off in the same way without waiting for the next check, and answers 200 once it has, even when the removal itself waits for a later round.

A map for a workspace network says it holds for a day (`valid_for_s: 86400`). A device that gets no newer map for that long drops its peers until it gets one, so a removal reaches it at most a day late even when it cannot hear about it.

**When Multies is down.** A check that gets no usable answer (no connection, a timeout, HTTP 429 or any 5xx, a refused secret, a route that is not there) removes nothing. Devices keep working. If no check has succeeded for 15 minutes, every device that joined through Multies is paused: it gets no map, it cannot use the relay, and other devices stop listing it. They resume by themselves after the next successful check. After a restart the 15 minutes count from startup. Devices that joined with an invite are not affected. New devices cannot join through Multies while it is down; they are told "Can't reach Multies right now" and nothing is saved.

**When a device leaves from the Mnet side.** When such a device leaves, an operator removes it on the dashboard, or its key expires, this server tells Multies in the background, up to three times over about a minute and then again in every check round until Multies accepts it, so the device disappears from the Multies device list. Multies also notices the device is gone the next time it lists the workspace's devices, since it is no longer in presence. Removals that Multies asked for are not reported back.

A device that leaves, or that an operator removes, is gone at once even when its removal cannot be saved, for example while Multies is down: it gets 401 "unknown node or token", no relay, it is in no other device's map, not in presence and not on the dashboard, and the leave or removal is answered 200. The removal is saved by a later check round. A check that still allows the device in the meantime does not bring it back, because Multies lists it until it hears that the device left. The same key can join through Multies again at any time. If the server restarts before the removal is saved, the device comes back from the stored state as one Multies still allows; nobody uses it (the app discarded its credential when it left), so its key is no longer renewed and it is removed, and Multies told, when its key runs out, within 180 days. An operator can remove it sooner. Devices that joined with an invite keep the earlier behaviour: a removal that cannot be saved is refused and the device stays. An operator's **Expire key** removes a Multies device at once, since it can come back only by joining through Multies again. A device's key lasts 180 days. Such a device is not asked to join again every six months while it is in use: a successful check that allows it renews its key for another 180 days once less than 90 days are left, provided it asked for a map within the last 90 days, so the renewal is saved about once every 90 days per device rather than on every check. A device unused for that long is not renewed and has to join again once its key runs out. A check that cannot reach Multies, or whose answer names another owner or workspace, renews nothing, and an expired key is never renewed.

**Dashboard and records.** The dashboard shows the owner of each such device and "joined with Multies", and the workspace name under its network. The audit log records `multies_enroll` (also refusals), `multies_revoked`, `multies_recheck_remove`, `multies_expired_remove`, `multies_hold`, `multies_resume`, failed `multies_left_notify` and failed `multies_service_auth`. `/admin/api/metrics` adds `multies_enabled`, `multies_paused` and counters for enrollments, removals, failed checks and left notices. Everything about these devices is kept in the same registry as other devices: the state file, or the state kept by Multies (see [State held by Multies](#state-held-by-multies)).

**Removing an empty network.** An operator can remove a network that has no devices with **Remove network** in the Networks table under Advanced settings, or `POST /admin/api/networks/delete` with `{"network_id": "..."}`. Its auth keys, sign-in rule and membership grants go with it. A network that still has a device, approved or waiting, is refused with 409 and nothing changes.

## Device permissions

In a workspace network a device is reachable only by those its owner chose. Each device has its own list: what it gives to the owner's other devices, to one of them, to a person, or to everyone in the workspace. The levels are nothing, see (it is in their list), view (watch its screen) and control (watch, tap and type). Multies keeps the lists; this server decides by them who is connected to whom; each device checks again for itself. Networks joined with an invite have none of this and behave as before.

**Release order.** Multies first, then this server, then the apps. This server pairs a workspace device with nobody until Multies has sent what it shares. With a Multies from before permissions every workspace device is therefore alone. Do not move Multies back below that release while this server runs: the server would keep the lists it has and learn of no change. This server can go back by itself: the previous build reads the stored registry, ignores the lists and pairs everyone as it used to, and the new build asks Multies for them again.

**Where the lists come from.** Every answer to the minute check carries what each device shares, and Multies sends a change at once to `POST /api/multies/sharing` with the service secret. A list counts only when all of it is well formed and it is not older than the one held. Anything else is passed over, the one held stays, and the rest of the answer still counts.

**A change counts before it is saved.** When access is taken away the relay and the maps follow at once, in memory, also while a save is under way or fails. An unsaved change is tried again every check round and logged as "in force but not saved". After a hard stop the next check brings it back from Multies.

**Who is connected.** Two devices are connected when either may view the other. One exception: a device that may not be viewed by the other side, and whose app does not say it can refuse, is not connected, because nothing would stop the other side. This does not part one person's own devices when the only reason is that an iPhone cannot be viewed. Apps say so with the header `X-Mnet-Caps: access1` on `/api/map` and `/api/join`. The dashboard's access rules still apply on top and can only take away.

**What a device asks.** `GET` and `POST /api/sharing`, with the device's own credential in the headers, pass the device's questions and changes to Multies, which decides. A device can act only for itself. Limits: 60 requests a minute for one device, 90 for one person, 120 for one workspace and 240 for all together, apart from the calls the checks use. When Multies cannot be reached the answer is 503 with `Retry-After: 5` and nothing changes. A Multies from before permissions has no such route: the answer is then 404, "Not available yet. Try again later."

**How much that carries.** The answer to a question (`GET`) is given again for 5 seconds without asking Multies. Any change made by a device of the workspace, and any word from Multies about the device, ends that at once. All other calls share the 240 a minute, 60 of them at once. A workspace can count on an equal part: with 10 workspaces asking in the same minute 24 calls each, with 60 of them 4 each, with 240 of them one each, and more when the others leave some. The less a workspace asked lately, the sooner it is served, so neither a few busy workspaces nor many quiet ones can shut another out. When many ask in the same moment a call can still be turned away for a few seconds (429 with `Retry-After: 5`). Opening a sharing page takes one call, and so does each change and each report about a session. More than about 60 workspaces active in the same minute need a higher limit, agreed with Multies first.

**On the device.** The engine drops everything from a workspace network that is not an answer to something this device started, or a session from a device that may view it. Folders, printers, ping and other services are closed to the workspace, also on a computer. From a device that has just lost its view nothing it sends gets in. For two minutes only the bare acknowledgements of a connection that was open still count, emptied of any content, so that its app hears that the session is over. A subnet a Linux device serves is reachable through it only when the owner approved the route, only for devices that may view that device and what is behind them, and never at the device's own addresses there.

**Always allow** lets a chosen device or person in without asking. The list exists only on the shared device, in `always.json` in its state directory; this server and Multies hold a copy for display. It covers the devices that were there when it was turned on, by their keys. Which keys belong to a person is what this server's map says at that moment: a server under someone else's control could slip in a key then, and only then. Later nothing can be added to an entry, by the server, by Multies or by an administrator. While the device has no clear and current word from Multies an entry lets nobody in, and it is kept. It is deleted or lowered when Multies clearly says the permission is gone or lower, the workspace forbids Always allow, or the owner stopped it in Multies, when it ends, and when the device leaves. **When this server is silent.** A device uses its last map for up to a day, so it does not hear at once that someone was shut out. What opens without asking therefore needs an answer of this server to the map poll within the last 3 minutes, one that says nothing has changed included. Without it Always allow is suspended and nobody comes back to a session. A device that only slept asks first and waits up to 10 seconds. A running session that began by Always allow ends after 3 minutes without an answer, one a person allowed after 10, on a phone and on a computer. The age of an answer counts from when the device asked. A person at the device can still allow a viewer, and is asked at once when no entry could let that viewer in. Restarting this server ends nothing as long as it answers again within about 80 seconds. A device that cannot reach it tries again after 2 to 3.5 seconds, and at most once a second when something waits for the answer, at moments spread at random, so that a server that comes back does not meet all devices together.

**When only Multies is out of reach.** This server then goes on answering its devices with what Multies said last, and they take that as an answer. Someone shut out in Multies meanwhile keeps the access they had until Multies is reached again, or until this server pauses all workspace devices after 15 minutes without a successful check. This is accepted: otherwise every short outage of Multies would end sessions.

When the same device joins again under a new enrollment, all of this starts anew with the first complete list for it: no entry, nothing that was lowered and no report of the old enrollment is carried over.

`reports.json` holds up to 100 reports about sessions that Multies has not taken yet. A report about a session that is refused is tried five times in about a minute, since the refusal may be for a moment only, and then dropped. Reports about other sessions do not wait for it.

## State held by Multies

A host without a lasting disk loses the state file on every redeploy, restart and idle sleep, and every device then has to join again. With `-state-store multies` the server keeps its whole registry in Multies instead, as one sealed blob that Multies stores and never reads. Nothing here needs a paid resource: Multies keeps the blob in the database it already has.

**Settings.** All of these are needed, and without any of them the server prints one sentence and exits before it listens:

- `-state-store multies`, or `MNET_STATE_STORE=multies`. The default, `file`, is the state file as before.
- `-multies-url` and the service secret in `MNET_MULTIES_SECRET`, as for [joining through Multies](#joining-through-multies).
- `MNET_STATE_KEY`: 32 random bytes written as base64url without padding (43 characters), for example the output of `openssl rand -base64 32 | tr '+/' '-_' | tr -d '='`. It is read from the environment only, set on the control host only, and never sent to Multies. It is not derived from the service secret. Keep a copy where you keep other secrets: without it the stored state cannot be read.
- `-state-scope`, or `MNET_STATE_SCOPE`, names this deployment's state in Multies, for example the control server's host name. It must be given; it is not guessed from `-base-url`, so a changed address can never point the server at another, empty state. It may use lowercase letters, digits, dots and dashes. Multies keeps state for at most four scopes.

`-data` still matters: the file is read once, when Multies holds no state yet, and the audit log is kept beside it. The file is never written. Each audit event is also written as one JSON line to standard output, where the host keeps its logs.

**What is kept.** Everything the state file holds except each device's endpoints: networks, devices and their credentials, auth keys, approvals, sign-in rules, memberships, access rules and last-seen times. Devices report their endpoints again within a minute of a restart. Not kept, as before: admin and account sessions, enrollment challenges, rate limit counters, the map version, the Multies pause, which devices Multies has denied but whose removal is not saved yet (the next check denies them again), and the audit log.

**Starting.** The server listens at once. `/healthz` always answers `ok` and says where the state is in `X-Mnet-State`: `loading`, `ready` or `superseded`. Until it is ready every other route except `/` and `GET /api/multies/config` answers 503 "Mnet is starting. Try again in a moment." with `Retry-After: 5`. No route answers 401, 403 or 404 about a device while the state is not ready, so no device is told it was removed. The server reads the state with a 10 second limit and, after a failure, tries again after 1, 2, 4, 8 and then every 15 seconds. An answer that is not a whole, readable state (no answer, a timeout, HTTP 401, 404, 429 or 5xx, a checksum that does not match, a blob that does not open with the key) keeps it loading; it is never read as "empty" and never causes a write. Each blob is sealed for the generation it is stored as. An older blob stored again as a newer generation, which anyone holding the service secret could do, does not open, so it cannot bring back removed devices or deleted keys: the server stays loading. A key that matches neither key the server holds is logged as "the state key does not match the stored state".

When Multies says it holds no state, the server imports the `-data` file if it exists and reads as a state, otherwise starts empty and creates `-default-network`, and stores that as generation 1 before it serves. When Multies holds no state but devices are enrolled through Multies, it answers `state_missing` and the server stays loading and says so once a minute: the registry those devices belong to is gone, and starting empty would quietly drop them. Setting `MNET_STATE_INIT_FORCE=1` starts empty anyway; those devices then join again. Force never overwrites a stored state, readable or not.

Devices that joined through Multies come back unconfirmed. Before the server is ready it runs one check with Multies, for at most 10 seconds. A device Multies no longer allows is removed then and never gets a map. Until a check succeeds the others get 503 with `Retry-After: 5` on their map and relay and are left out of other devices' maps. The 15 minute pause of [joining through Multies](#joining-through-multies) still counts from startup.

**Saving.** A change that adds, removes or alters anything other than a device's last-seen time and endpoints is stored in Multies before the answer is sent, with a 4 second limit and one retry. If it cannot be stored the change is undone and the caller gets the usual "could not be saved" 500, without any detail from Multies; for 5 seconds after Multies did not answer, further changes fail at once without asking it. Last-seen times and endpoints are not stored on their own: they go with the next stored change, with a save at most every 10 minutes while some are waiting, and with one save on SIGTERM inside the 8 second grace. A hard stop can lose up to 10 minutes of last-seen times and endpoints, never an acknowledged change.

Saves that begin on `POST /api/join` and `POST /api/leave` share a budget of 60, refilled by one every 30 seconds. With the budget spent those routes answer 429 with `Retry-After: 60` and change nothing. Operator changes, enrollment through Multies, removals Multies asks for, check removals and expiry are never budgeted. From those two routes the worst case is about 2,940 saves a day.

A sealed blob over 900,000 characters is not sent to grow the registry; the change is undone and logged. A change that makes the registry smaller, such as a removal, is always sent. A warning is logged from 630,000. Measured with random keys and credentials, which do not compress, a device costs about 190 characters: 18,258 characters for 100 devices, 189,387 for 1,000 and 576,283 for 3,000. A device waiting for approval keeps at most 8 routes and may not report endpoints, so devices nobody has admitted cannot fill the registry.

**Two servers.** A redeploy can run the new server while the old one still answers. Each server claims the stored state before its first change and before it serves its first request, which raises a number Multies keeps (the epoch). The older server's next save is then refused: it undoes that change, answers 503 with `Retry-After: 2`, closes its relay connections, stops its background saves and never merges. If it is still asked 120 seconds later it loads the state again and claims it. A server whose save finds a newer generation than its own (an earlier save of its own was stored but the answer was lost) undoes the change, answers "not saved" and loads the state again, which holds that change.

**Changing the key.** Set the new key as `MNET_STATE_KEY` and the old one as `MNET_STATE_KEY_PREVIOUS`, then restart. The old key is used for reading only; the next save is sealed with the new key. After one save has happened, remove `MNET_STATE_KEY_PREVIOUS`.

**Starting over.** To abandon a stored state, for example after losing the key, choose a new `-state-scope`. Multies keeps the old scope's rows until they are removed there. A stored state that cannot be read is left alone; it is not repaired or overwritten.

**Going back to a kept state.** Multies keeps the newest 5 stored generations and the newest of each of the last 7 UTC days. To go back, stop the control server, then in Multies copy the kept row as a new newest generation with the epoch raised by one and a fresh write id. Because a blob opens only as the generation it was sealed for, start the server once with `MNET_STATE_ACCEPT_GENERATION` set to the generation of the row you copied (the generation sealed inside it). The server loads it, says so in its log, and stores it again at once as the newest generation; remove the setting after that start. The Multies runbook describes the steps; Multies must never delete the newest row.

**Running it on a computer of your own (Windows).** `scripts/windows-control-host` runs the server on a Windows computer that stays on, behind a tunnel such as Cloudflare Tunnel, so no port is opened on the router or in the firewall. The server listens on 127.0.0.1 only and runs as Local Service, without anyone signed in. `X-Forwarded-For` is trusted from 127.0.0.1 only. The devices stay in Multies, sealed, so nothing is copied from the old host except its settings.

1. Build `mnet-control.exe` from the commit to release: `go build -trimpath -ldflags "-s -w -X fintex.au/mnet/internal/version.Revision=<commit>" ./cmd/mnet-control`.
2. In PowerShell as administrator: `install.ps1 -Exe mnet-control.exe`. It makes the folder `MnetControl` in the computer's ProgramData, which only administrators, the system and Local Service can read.
3. Fill in `settings.env` there. `MNET_STATE_SCOPE`, `MNET_STATE_KEY`, `MNET_MULTIES_URL`, `MNET_MULTIES_SECRET` and the admin password are the old host's, unchanged.
4. Make a tunnel with the public name (`mnet.multies.si`) that leads to `http://127.0.0.1:18100`. With Cloudflare: `cloudflared tunnel login`, `tunnel create mnet-control` and `tunnel route dns mnet-control mnet.multies.si`, then `tunnel.ps1` as administrator, which runs the tunnel as a Windows service under Local Service. The name must not be behind a bot check or a login page: the apps cannot answer one.
5. **Stop the old host for good first** (suspend it by hand). Two running servers take the stored state from each other. A host that was stopped for using up its free hours starts again by itself when the month changes, so it has to be suspended by hand as well.
6. `install.ps1 -Start`, then check `/healthz` at the public name: `X-Mnet-State` says `ready`. The log is `data\server.log`.
7. Set `MNET_CONTROL_URL` in Multies to the new address.

Mnet is down while that computer is off, restarting or offline. To go back, run `install.ps1 -Remove`, point the public name at another host and start the server there.

**App updates.** `-app-dir` (or `MNET_APP_DIR`) names a folder with the newest apps. The Windows kit uses `MnetControl\\app`; `install.ps1 -App <folder>` fills it, without a restart. The folder holds the signed Android app and `updates.json`:

    {"android": {"build": 22, "version": "0.13.0", "file": "mnet-0.13.0.apk", "notes": "What is new, in a sentence."},
     "ios": {"build": 24, "version": "0.13.0", "url": "https://testflight.apple.com/join/...", "notes": "..."}}

`build` is Android's version code and the iPhone's build number. The server answers `/api/app/latest` with these and the size and SHA-256 of the Android file, and serves only that file under `/app/`. From 0.13.0 the apps ask at most every six hours while in use and show a card with **Update**. Android downloads the file from its own control server only, checks the sum, and hands it to Android, which refuses an app not signed with the same key and asks the person. When Mnet installed the version before it as well, Android 12 and later may skip its own question. The iPhone opens TestFlight or the App Store. The build for Google Play (`build-aab.sh`) has no permission to install and shows no card; `build.sh` adds that permission. Offer a version only after it was tried on a real phone.

**A new address for the same server.** The old address is built into apps already installed. `internal/daemon/moved.go` lists servers that moved. An app with the entry takes a joined device to the new address without joining again, and only an address built in there counts. An app without it stays at the old address until it is updated.

**Testing with Multies on one computer.** `scripts/multies-rig` runs the real Multies server, the real `mnet-control` and the app's Go layer (package `mobile`) together on one computer, with every server listening on 127.0.0.1 and the phones' public STUN lookups turned off, and checks the joining, removal, state and outage behaviour above end to end. It needs a Multies checkout with its dependencies installed, Node.js, Go, and about 30 minutes. It is not part of the normal test run:

```
MNET_RIG_MULTIES=/path/to/multies go test -tags multiesrig -v -timeout 80m ./scripts/multies-rig
```

Multies offers Mnet only to workspaces whose `mnetEnroll` flag an operator turned on, so the rig's operator turns it on for each test workspace in the console, as an operator would. `TestWorkspaceFlag` checks the flag itself: a workspace with Mnet off offers no joining and the app says "Mnet is not turned on for this workspace.", turning it off later leaves joined devices working and allowed by every check, and a flag Multies cannot read refuses joins as try again and removes nobody. Each run makes its own service secret, state key and passwords and passes them to the servers in their environment only. Multies gets a new database in a temporary folder; a few checks change that database while Multies runs (refusing state writes or enrollments for a while, storing an old state again as a newer one) with the SQLite driver of the Multies checkout, which itself is not changed. Recording proxies sit between the phones and control, control and Multies, and Multies and control, so every request and answer is compared with the agreed shapes; the phones' proxy can also shorten the map lifetime. `MNET_RIG_HOLD=1` adds the 15 minute pause while Multies is down (about 17 minutes more). `MNET_RIG_EVIDENCE=<file>` writes a summary of what was measured, without secrets. The temporary folder holds device credentials while the run lasts and is removed at the end, unless `MNET_RIG_KEEP=1` is set. If the test process itself is killed, the servers it started keep running; their command lines name the `mnet-rig-` folder.

The rig has two more modes for testing with real devices, both run on their own with `-run`. `TestServeForPhones` (set `MNET_RIG_SERVE=<file>`) keeps Multies at `http://127.0.0.1:18090` and control at `http://127.0.0.1:18080` running for up to 6 hours, with a sample workspace, sample people and three rig devices. It writes the sample people and their passwords for this run to that file, which must stay outside any repository; it stops and deletes the file when `<file>.stop` appears. Phones reach both servers with `adb reverse tcp:18080 tcp:18080` and `adb reverse tcp:18090 tcp:18090`, and the app must be a test build whose control server is `http://127.0.0.1:18080`. Multies' pages need its web build (`npm run build:web` in the Multies checkout). `TestDesktopDevice` (set `MNET_RIG_DESKTOP=<prefix>`) joins this computer to that workspace as a Windows device the way a desktop app would: it writes the Allow link to `<prefix>.link` for a person to open in a desktop browser, enrolls through the real client code, runs a userspace node without a driver or service, pings the addresses listed in `<prefix>.ping` and stops when `<prefix>.stop` appears. While `<file>.norelay` exists, the serve mode refuses new relay connections and ends the open ones, so traffic that still flows between devices can only be direct; it logs every endpoint report and relay connection, which shows the route each device offered and used. In serve mode Ada Lim also runs a workspace of her own with Mnet on, so her Allow page offers two workspaces.

**Waking and the free instance hours.** The host puts the server to sleep after 15 minutes without requests. Nothing keeps it awake on a schedule: it shares its free instance hours with another free service in the same workspace. Multies wakes it with a request to `/healthz` when someone starts adding a device, and the app's first call allows 90 seconds for the server to start. `/admin/api/metrics` reports `awake_hours_this_month` (a lower bound, carried across restarts in the stored state and reset when the UTC month changes) together with `state_store`, `state_mode`, `state_generation`, `state_epoch`, `state_last_saved_ms`, `state_save_failures`, `state_blob_chars` and `state_budget_refused`.

**Relay data.** Devices that cannot reach each other directly send their (encrypted) packets through this server, and a free host counts what it sends out against a monthly allowance, which every free service in the workspace shares. Set `MNET_RELAY_MONTHLY_GB` (or `-relay-monthly-gb`) to Mnet's part of it, less than the host's own number: responses and other services count too. The server logs at 80%. From 90% each device may relay 8 KB a second until the next UTC month, which is enough to join, reconnect and find a direct path, not for pictures. A direct connection is never affected. `/admin/api/metrics` reports `relay_month_bytes` (a lower bound, kept like the awake hours), `relay_allowance_bytes` and `relay_saving`. A phone that shares its screen through the relay also holds its pictures to about 1 Mbit/s by itself.

## Staying connected

**When the server cannot be reached.** An explicit `mnet up` used to try once. It now keeps trying, exactly like a service start with `mnetd -up`: after one second, then two, up to once a minute, for as long as the failure is "the server could not be reached". `mnet status` shows the attempt number and the wait under `start_retry`. `mnet down`, `mnet leave` or a newer `mnet up` ends it. A refused key, a denial or a local fault is not retried and fails at once, as before. Checked on Linux with the real kernel interface: with the server stopped, `mnet up` answered in 0.2 seconds with exit status 75; when the server was started again the device was connected one second later with no further command.

A join whose answer is lost on the way back no longer locks the device out. The server has then created the device and spent the key, and the device holds no credential for it. Such a device takes a new key pair and asks once more. A reusable key or an approval then works; a one-time invite is reported as used and the next invite works. The half-created device stays in the server's list until an operator removes it.

**When the network changes.** Moving between Wi-Fi and mobile data, or between two networks, used to be noticed only when a timeout ran out: the control connection could sit dead for about 70 seconds and the relay for about 100. The daemon now treats a change of the machine's addresses as a signal. Two seconds after the last change it abandons the waiting map request, closes the relay connection and the idle connections to the server, and all three dial again. One line is logged per change. Linux listens to the kernel and compares addresses, so a Wi-Fi scan does not count. macOS and Windows compare the address list every five seconds, which misses a move that ends with the same addresses. Android tells the engine itself (see [Android](#android)). A start that is still retrying, and the first join, are not woken by a change.

Measured on Linux with the real kernel interface on 2026-12-12: a device's address was changed (so its old connection to the server was dead) and another device was removed on the server at the same moment. The new build showed the removal 2.0 seconds after the address change. The build before this change had still not shown it after 200 seconds, when the check gave up. The macOS and Windows poller was tested on Linux with a supplied address list, not on those systems.

## Sharing a Windows computer

`mnet session host` shares a Windows computer's screen, and its mouse and keyboard when the person there allows that too. **Nobody has used it with a real phone or a second computer yet.** The whole of it ran, by the steps below, on one Windows computer at GitHub, where a test took the place of the person and of the other device.

It runs in the signed-in person's session, because the mnetd service has no desktop to see. It is for Windows only: on Linux it points to the [attended host](#controlling-a-linux-computer) of mnetd, and elsewhere it says it is not supported.

1. Install and start mnetd as a service and join the network, as described under [Nodes](#nodes). For smooth video, [install ffmpeg](#smoother-video-installing-ffmpeg) too.
2. In an ordinary window, not an Administrator one, name the service's state directory: `mnet --state C:\MnetState session host`. When it says **Ready**, other devices can ask. Keep that window open.
3. On another device of the network, connect to this computer, [from a phone](#using-a-shared-computer-from-a-phone) or [from a browser](#viewing-a-screen-in-a-browser).
4. Answer the box that appears here. The first asks whether that device may see the screen, and waits 45 seconds. When the device asks for control, a second one asks whether it may use the whole mouse and keyboard, and waits 30 seconds.
5. To stop, type a letter in the window, then Enter: `r` takes control back, `e` ends the viewer's session, `q` stops sharing. Ctrl+C, closing the window, signing out and shutting down stop it as well, and let go of keys and buttons that the viewer held down.

**The boxes.** Only **OK** allows anything. **Cancel** is chosen when the box opens. Closing the box or not answering refuses too. Read the box and leave the mouse and the keyboard alone for a second, then press OK: an OK that comes sooner does not count, so that keys meant for another window cannot allow anything. The question then comes again and says so. The box stays above ordinary windows, and does not take the keyboard while Windows keeps it for the program you are working in. A window that also stays on top can lie over it, and Windows may not let the box come back when another program pushes it down: its button in the taskbar is there all the same, and flashes. If a window lies over the box, move it away first: no OK counts while the box is covered, nor in the first second after. Once you have answered, the window you were typing in has the keyboard again, unless you went to another one. Refusing control leaves the viewing on.

What to know:

- **Firewall.** Viewers connect to TCP port 5909 on this computer's mesh address. Windows Firewall blocks that until mnet.exe is allowed: answer its question when it appears, or run as Administrator, with the real path, `New-NetFirewallRule -DisplayName "Mnet screen sharing" -Direction Inbound -Program "C:\Mnet\mnet.exe" -Protocol TCP -LocalPort 5909 -Action Allow`. Mnet does not change the firewall itself.
- **Port 5909 refused.** If the command says that Windows does not let it listen, another program has taken the port for itself alone, or Windows has reserved a range that includes it. `netsh interface ipv4 show excludedportrange protocol=tcp` lists the reserved ranges.
- **Administrator prompts and the lock screen** cannot be seen or used by the viewer. The picture stays as it was, and what the viewer does has no effect until they are gone. Windows also refuses the viewer's mouse and keys for programs that run as Administrator. While such a program's window is in front, nothing the viewer does arrives, not even in other windows. The viewer goes on seeing the screen, and neither side is told why. Click an ordinary window here, and the viewer can go on.
- **Ctrl+Alt+Delete and Windows+L** never go through: Windows takes them from its own keyboard only.
- **One viewer at a time**, and the primary monitor only. When that monitor changes size, sharing starts again by itself and the viewer has to ask again.
- **After a no**, or `e` or `r`, the same viewer has to wait 5 seconds before it can ask for that again, and longer each time, up to 5 minutes. That wait goes on when sharing starts again by itself, and ends when the command does.
- **The daemon is checked.** The command makes sure that the program which tells it about your devices is the `mnetd` service, since another program could name anybody as an approved device. It refuses to share otherwise. `--allow-unverified-daemon` skips this for engineering runs of mnetd outside the service, and prints a warning.

## Controlling a Linux computer

A Linux computer on X11 can be viewed and controlled in both of mnetd's host modes. Start the one daemon of that computer with its usual `-state` and one of these:

- `-session-host -session-attended -session-allow PEER`: a person at the computer answers a question about viewing and another about control. An Allow in the first second of a question does not count, and the question is asked again. It needs the person's own desktop and Zenity; see the [attended host](desktop-attended-host.md).
- `-session-host -session-auto-accept`: nobody is asked. Every allowed viewer gets the mouse and the keyboard as soon as it asks. Use it only for a computer without a person, with `-session-allow`, in a network joined with an invite; in a workspace network it admits nobody.

**Name the devices** that may connect with `-session-allow`, with commas between them. Without it every device of the network may ask, and with `-session-auto-accept` every one gets in.

mnetd also needs the `DISPLAY` and `XAUTHORITY` of the desktop that is shared, and `sudo` often drops them. Stop the mnetd that runs already, then start it from a terminal on that desktop, for example:

```sh
sudo env DISPLAY="$DISPLAY" XAUTHORITY="${XAUTHORITY:-$HOME/.Xauthority}" mnetd -state /var/lib/mnet -up -session-host -session-attended -session-allow PEER
```

What each viewer can do:

| | With a person at the computer | Without one |
| --- | --- | --- |
| [Phone app](#using-a-shared-computer-from-a-phone) | click, drag, scroll and type | the same |
| [Browser](#viewing-a-screen-in-a-browser) | everything: dragging, typing what the keyboard layout there has, every key and shortcuts | everything: dragging, typing, every key and shortcuts |

A computer with a person at it that still has Mnet 0.11 gives the browser moves, clicks and the wheel only.

What to know:

- **Ctrl+Alt+F1 to F12 never go through.** They can switch the computer to another console, where Mnet shows nothing. Ctrl+Alt+Delete and Super+L do go through, and do what the desktop does for them. So does Ctrl+Alt+Backspace, which ends the X server where someone turned that on.
- **A key held down** is pressed again and again, as the viewer repeats it. Text and lists do not notice. A game that wants a key held does.
- **Scrolling** goes one wheel notch at a time.
- **Keys that someone holds at the computer** stay theirs: Mnet neither presses them again nor lets go of them. With a person at the computer, a key does nothing while they hold a Ctrl, Alt, Shift or Super that the viewer did not press too.
- **Typing with a person at the computer** works only when the computer's keyboard layout has every character, plain or with Shift. An emoji or a letter of another alphabet types nothing, and the viewer does not say so. Neither does text typed while someone holds Ctrl, Alt or another such key there. A computer without a person types other characters too, see `MNET_TEXT_MODE` in [the session layer](session-layer.md#pieces).
- **A mouse button that the person holds** wins: the viewer's press of that same button does nothing, and works again once the person lets go. A viewer that was allowed the pointer alone (`mnet session point`) loses the session.
- **A screen that changes size** while a person shares it: control cannot be allowed or resumed until the viewer connects again.
- **When the viewer goes silent** for 2 seconds with a button down, or control ends, or mnetd stops, the computer lets go of the button and of the Ctrl, Alt or Shift that went with it.
- **On Wayland** a phone or a browser can only watch: the input tool there cannot hold a button and move reliably, so the host offers no control. Log in to an X11 session to control the computer.

Tested with stand-in viewers against a private X server that shows nothing, not with a real phone and not on a real desktop.

## Using a shared computer from a phone

Open the computer in the Mnet app and ask to see its screen, then ask for control. Two things have to be right first:

- **The same network.** A computer joins with an [invite link](#invite-links) only, and the network of a Multies workspace takes no invites. So a phone that joined with **Continue with Multies** does not see the computer. Sign out there (**Settings**, then **Sign out**), which takes it out of the workspace's network, and join with an invite link to the computer's network. To go back, sign out again and continue with Multies.
- **A new app.** Touch and typing need an app built from this source. The published one only clicks.

With control allowed:

- tap to click, tap twice to double-click;
- drag to drag, or to select;
- press for half a second or longer and lift for a right click (the menu opens when the finger lifts);
- move two fingers to scroll, up and down or sideways. Pinching does not zoom;
- use the keyboard button to type, with Enter and Backspace. The apps have no other keys and no shortcuts yet.

No real phone has done this yet, so how it feels is open.

## Viewing a screen in a browser

`mnet session web NAME` shows the screen of the device NAME, a phone or a computer, in the browser of the computer where you run it. It works on Windows, macOS and Linux. That computer must be on the same network as NAME, with mnetd running. A computer joins with an [invite link](#invite-links) only, so it does not see a phone that joined through Multies: see [the same network](#using-a-shared-computer-from-a-phone).

- **On Windows**, in an ordinary window: `mnet --state C:\MnetState session web NAME`.
- **On Linux and macOS**, as the account that runs mnetd, usually with `sudo`: `sudo mnet --state /var/lib/mnet session web NAME --no-open`. A browser often does not start as root, so `--no-open` only prints the page's address. Open it yourself in your own browser.

The address works once, within a minute, and only on that computer. Do not pass it on. Closing the page ends the session. To come back, run the command again.

- **Ask for control** in the bar at the top asks the other side. The same button then says **Stop control**. **Full screen** and **End** are beside it.
- **Video.** A browser that says it cannot play H.264 gets pictures, without a message. If it says it can and then fails again and again, the session ends and the page says so: run the command again with `--no-video` to get pictures.

What you can do depends on what is shared:

- **A Windows computer, or a Linux X11 computer with or without a person at it:** the mouse with every button, dragging, the wheel, typing, every key and most shortcuts. Click the picture first. With a person at a Linux computer, typing is limited to [what its keyboard layout has](#controlling-a-linux-computer).
- **A phone:** one finger, its Back, Home, Recents and Notifications buttons, and typing from Android 13.
- **A device with an older Mnet:** a phone, or a Linux computer with a person at it, takes clicks and scrolling, no typing and no dragging. A Linux computer without a person can only be watched: it offers the browser no control until it has the new Mnet.

For the first kind:

- The browser and its system keep some shortcuts, such as Ctrl+T, Ctrl+W, Ctrl+N, Alt+Tab and the Windows key, and Esc in full screen. The page's **Keys** button sends Esc, Tab, Alt+Tab, the Windows key, Ctrl+W, Ctrl+T, Ctrl+N, Alt+F4 and Print Screen.
- Press Ctrl+Alt+Shift together and let go to leave the picture with the keyboard. The page says this below the picture. For the other kinds, Esc does it.
- Ctrl, Alt and Shift go with a click, a drag and the wheel: Ctrl+click selects several, Ctrl and the wheel zooms there and not in your browser. Hold them before you press the button. One that you press or let go in the middle of a drag is not passed on. The Windows key does not go with the mouse.
- Shortcuts with signs go too, such as Ctrl and plus. The shared computer finds the sign on its own keyboard layout, and does nothing if the layout has no key for it, or only with AltGr.
- On a Mac, Cmd works as Ctrl there, with keys and with the mouse. Control+click is a right click, and Control+Option+Shift leaves the picture.
- In Firefox, Shift and the right button open Firefox's own menu.
- Pasting into the page does nothing: the clipboard is not shared.

It was tried in Chrome only, by a program and not by a person.

## Smoother video: installing ffmpeg

Windows and Linux X11 computers use the program ffmpeg to send their screen as video. Mnet does not bring it along. **Without it everything still works**, but the screen goes as single pictures, fewer each second: at most 15 on Windows and 8 on Linux. Only the computer that shares its screen needs it.

- **Windows:** `winget install --id Gyan.FFmpeg -e`. Then open a new window, check with `ffmpeg -version`, and start `mnet session host` again: it looks for ffmpeg only when it starts. That can take up to half a minute, and nobody can connect before it says Ready. If it says "The screen goes as pictures", it found no ffmpeg, or one that cannot make video here, and says which.
- **Debian and Ubuntu:** `sudo apt-get install ffmpeg`. Other systems have a package of the same name or a similar one. It has to be version 4.4 or later, on the PATH of mnetd and not only on yours. There is no need to restart mnetd: when it found no ffmpeg 5 minutes ago or more, the next session has it look again, and the one after that gets video. The log of mnetd says what it uses, or why there is no video.
- To turn video off on Linux, set `MNET_VIDEO=off` in the environment of mnetd. A computer that records its sessions, and one on Wayland, sends pictures too.

The viewer has to play video as well: the browser viewer and the phone apps with video do, older ones get pictures. When two devices reach each other only through the relay, Mnet holds the screen to about 1 Mbit/s, with video and with pictures.

## Trying the Windows host, step by step

You need a Windows computer that may be used for a test, with this repository and Go on it, and a second device. Have nothing important open. The second device is one of these:

- another computer with `mnet` and `mnetd` built from this source (a Windows one by steps 1 to 5 below), for the [browser viewer](#viewing-a-screen-in-a-browser). `mnet session connect` only views, so it does not do for control;
- a phone with an app built from this source. The published app only clicks.

Both devices must join the same network with an [invite link](#invite-links) each. The network of a Multies workspace takes no invites, so a phone that joined with **Continue with Multies** has to [sign out and join with an invite link](#using-a-shared-computer-from-a-phone) first.

**Set up.** In PowerShell as Administrator, in the folder of the repository:

1. Make a folder that only administrators can change. The service runs with the highest rights from there, and in a plain new folder on `C:\` every signed-in account could replace the program:

   ```powershell
   New-Item -ItemType Directory C:\Mnet
   icacls C:\Mnet /reset
   icacls C:\Mnet /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" "*S-1-5-32-545:(OI)(CI)RX"
   icacls C:\Mnet
   Test-Path C:\MnetState
   ```

   The last `icacls` should list three entries and no other: the system and the administrators with `(F)`, and the users with `(RX)`. If it lists more, do not go on.

   The last line should say `False`. Do not make `C:\MnetState` yourself: it will hold this computer's keys, and mnetd makes it closed to other accounts.

   If it says `True`, Mnet is probably set up on this computer already, and that folder holds its keys. Do not delete it: use another computer for this test, or take Mnet off first as under **Undo**, with the paths you installed it with.

   If the first command says that `C:\Mnet` exists already, find out what is in it, remove it, and run all the lines again. Do not go on without that: `go build` would make the folder again, open to every account.
2. `go build -o C:\Mnet\mnet.exe ./cmd/mnet`, then `go build -o C:\Mnet\mnetd.exe ./cmd/mnetd`
3. Copy the 64-bit (amd64) `wintun.dll` from wintun.net into `C:\Mnet`. Copy it and do not move it: a moved file can keep the permissions of its old folder.
4. Join once. Run `C:\Mnet\mnetd.exe -state C:\MnetState` and leave it running. In a second Administrator window run `C:\Mnet\mnet.exe --state C:\MnetState up "INVITE-LINK"`. When it says Connected, press Ctrl+C in the first window.
5. `C:\Mnet\mnetd.exe -state C:\MnetState -service install`, then `sc.exe start mnetd`
6. `New-NetFirewallRule -DisplayName "Mnet screen sharing" -Direction Inbound -Program "C:\Mnet\mnet.exe" -Protocol TCP -LocalPort 5909 -Action Allow`
7. For video, [install ffmpeg](#smoother-video-installing-ffmpeg), in an ordinary window.

**Share.** In a new ordinary window, not an Administrator one:

8. `C:\Mnet\mnet.exe --state C:\MnetState status` should begin with `status:  up`. Just after step 5 that can take a moment. A line `private DNS: not working` may go away by itself, since mnetd tries again, at least once a minute. Until then a device's name cannot be looked up through Mnet; sharing the screen works without that.
9. `C:\Mnet\mnet.exe --state C:\MnetState session host` should say Ready.

**Check.** Each refusal makes the other device wait longer before it can ask again: 5 seconds, then 10, then 20. An OK that counts ends that. For an OK that counts, leave the mouse and the keyboard alone for more than a second before you press it. With the browser viewer, connecting again means running its command again.

10. Connect from the other device. The box should lie above the other windows, with Cancel chosen. If you do not see it, look for Mnet in the taskbar. Press Cancel: the other device is refused, and until the wait is over it is refused without a question.
11. After the wait connect again and do nothing for 45 seconds. The box should close by itself, and the other device is refused.
12. After the wait connect again, and give up on the other device while the box is open. The box should close within a second.
13. After the wait connect again and press OK. The screen should appear there. Ask for control and press Cancel: the picture should go on. After the wait ask again, press OK, and try the mouse and the keyboard, or a phone's fingers.
14. Type `r` and Enter: control ends and the picture stays. Type `e` and Enter: the session ends.
15. After the wait connect again and press OK. Open something that asks for an administrator: the picture should stand still until you have answered. Then lock the screen and unlock it: the same.
16. Ask for control and press OK. Click the title bar of this window here, then hold an arrow key on the other device. While it is held, press Ctrl+C here. Sharing stops, and nothing should stay pressed: the cursor in another window should not move by itself. A phone has no key to hold: drag over the empty desktop instead, leave the finger there, and come back to this window with Alt+Tab before you press Ctrl+C.
17. Start sharing again as in step 9, connect, and allow viewing and control. Hold the key or the finger as before, and close this window with Alt+F4 instead of Ctrl+C. Again nothing should stay pressed.
18. Open an ordinary window and start sharing again. Change the display resolution: the window should say that the screen changed size, and be Ready again. Connect, press OK, and change the resolution back: the session ends, and the window should be Ready again.

**Undo.** Stop sharing with `q` and Enter. Then, in the Administrator window, in the folder of the repository:

1. `C:\Mnet\mnet.exe --state C:\MnetState leave` takes this computer out of the network.
2. `sc.exe stop mnetd`, then `C:\Mnet\mnetd.exe -service remove`
3. `Remove-NetFirewallRule -DisplayName "Mnet screen sharing"`
4. `Remove-Item -Recurse -Force C:\Mnet, C:\MnetState` deletes the programs and this computer's keys. If Windows says that a file is in use, wait a moment and run it again.

## Android session operation and recovery

These behaviors describe newer source, not the older published APK. Check [STATUS](STATUS.md) before selecting an artifact.

1. Connect the mesh before starting hosting or opening a viewer. Projection consent is single-use; start sharing again after Android ends capture. A process restart does not replay consent.
2. Auto-accept applies only to the next explicitly selected hosting run. Otherwise answer the current request; an old dialog cannot approve a replacement request.
3. Viewer touch control starts only after a decoded frame. To a device that takes live touch, fingers go as they move, up to ten at once. To one with an older Mnet, a finger that lifts where it landed sends one click, and dragging does nothing. Canceled or margin touches do not become clicks.
4. While the screen goes as video, it turns with the phone and control goes on. While it goes as pictures, a change of size or rotation stops control: stop and start sharing again, with fresh capture consent, before controlling again.
5. A disconnected viewer clears its old frame and retries with capped backoff while open. Leaving it closes owned connection state. This has source/simulation/native transport evidence, not physical Android reconnect proof.

Malformed, unsupported or out-of-capture-frame pointer events are refused. Go omitted zero coordinates remain valid. Accessibility must be enabled by the user. Earlier permission/gesture fixtures passed on API34/36 at their dated revisions. Newer private DNS and separate-control/revoke fixtures are not a passing matrix; see [current status](STATUS.md). Physical-phone behavior remains a validation gap. See [current Android evidence](android-submission-evidence.md), including prior intermittent startup failures.

For developers: use the [framework guide](../android/framework-tests/README.md) for the simulation scope, replacements and API34 Activity exclusion; counts in historical sections refer to their dated revisions. Java/dex and arm64 binding builds do not execute JNI. Historical implementation notes below are evidence history, not extra setup steps.

## Control plane

Put mnet-control behind HTTPS with any reverse proxy (Caddy is simplest):

```
control.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Then run it as a service:

```ini
# /etc/systemd/system/mnet-control.service
[Unit]
Description=Mnet control plane
After=network.target

[Service]
Environment=MNET_ADMIN_PASSWORD=choose-something-long
ExecStart=/usr/local/bin/mnet-control --listen 127.0.0.1:8080 \
  --base-url https://control.example.com --data /var/lib/mnet/control.json \
  --trusted-proxies 127.0.0.1/32,::1/128
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
```

The dashboard is at https://control.example.com/admin. Back up the private state file and preserve the service configuration and its separately stored secrets. Account/operator sessions are process-local, so they are not restored from the state file. Test restoration before relying on a backup.

## Control API destination

New source refuses every HTTP redirect from the daemon control API, including same-origin redirects and requests made with a supplied HTTP client. Configure the final control base URL directly. An HTTP-to-HTTPS or path redirect is an error, not an automatic credential handoff. This protects node credential headers and enrollment/approval credentials in request bodies or URLs. It does not make plaintext HTTP safe; use HTTPS outside isolated local fixtures. Dashboard browser navigation is separate.

## Enrolled target changes

New source binds a saved node credential to its saved server and network selector. Up and mobile Prepare reject a different non-empty server or network before saving configuration or making a request. The refusal names the network and server host the device is enrolled in, so a person holding only an invite link for another network can tell what happened. A trailing server slash and the letter case of the scheme and host are ignored; network names/IDs are compared exactly, so use the same selector used for enrollment rather than switching aliases. Omitted flags reuse the saved target. Renaming a node at that target is separate. For a different target, use a separate private state directory and enroll a new identity; do not delete the existing identity as a workaround. This is not account switching, automatic migration or remote device removal.

## Enrollment response and local save recovery

New source refuses a join response without both a non-blank node ID and token, before replacing local identity. A valid remote enrollment can still succeed while saving locally fails, including consuming a one-time key. The running daemon keeps the accepted credential in memory for retry; fix local state storage and retry before restarting. It does not publish the new control client before saving. A successful retry is checked by reload in isolated tests. If the process exits before a successful save, the newly accepted credential can be lost and the server may retain the enrollment: inspect the remote device/key state and use an operator recovery path. Do not assume the enrollment was undone or delete the old identity as a workaround. There is no crash-durable distributed transaction.

## Credential-safe diagnostics

New source hides transport-error text when it could contain a complete credential-bearing request URL. Programmatic error matching is retained, but printed status/logs use a generic transport failure. The approval wait log no longer prints its URL, because OIDC approval links contain a device token. Open the approval link from authenticated local status instead. Keep status/identity files private. This does not scrub historical logs, reverse-proxy URL access logs or external service records, and is not an incident report.

## Response size boundary

New source explicitly rejects control responses larger than the existing 4 MiB limit, rather than parsing a silently truncated prefix. Exactly limit-sized valid replies still work. This is not a fleet-capacity claim: a deployment returning larger maps needs a separately designed pagination/size plan. Response-body read failures use credential-safe printed diagnostics and retain their programmatic cause.

## Remote error diagnostics

New source reports the HTTP status for rejected control requests without printing a server/proxy error body that could echo credentials. A 401 remains programmatically unauthorized even when its body is oversized or malformed, preserving rejoin handling. Non-success bodies are closed without being read. Successful JSON decoding failures use a generic printed diagnostic with the typed cause retained for programmatic checks. For server-side detail, inspect private control/proxy logs with care; this client change does not sanitize those logs.

## Incomplete saved enrollment

New source refuses existing enrollment state with only a node ID or token, whitespace-only credentials, or credentials without a saved server/network. It does not generate a replacement identity, erase the original file or treat that state as a fresh install. Keep the original private file and recover a complete backup/operator enrollment record. Fresh key pairs without any node credential remain valid before their first enrollment. This validates presence, not server reachability or the remote validity of the token.

## Received authorization denial

New source withdraws the previous peer map when a map/relay request returns 403 or a successful map explicitly marks this node unapproved. It reports waiting-approval rather than leaving a stale connected state, and path refresh cannot reinstall those withdrawn peers. A later approved map can restore access. A 401 also withdraws authorization before rejoin. Transient transport errors still keep the last received authorization subject to its known expiry. This cannot learn an admin change while every control/relay request is blocked, and does not promise immediate offline revocation.

## Bounded CLI readiness wait

New source adds `mnet wait [--timeout 60s]` for scripts that need a daemon Up observation rather than the asynchronous `mnet up` acknowledgement. Timeout must be positive and at most 30 minutes. Example: `mnet up ...` followed by `mnet wait --timeout 90s` (use the same global `--state DIR` on both if set). Wait only reads authenticated local status. It succeeds with a mesh address when current status is Up; startup failure, expiry, invalid status or unreadable status exits nonzero. Approval/pending/Down without an error waits until the deadline. So does a failed service start that the daemon is still retrying (`start_retry` in JSON status, a `retry:` line in human status): `mnetd -up` tries again, with a wait that doubles from one second to at most one minute, while the only failure is that the control plane was not reached or answered that it cannot serve the request now (a server error or HTTP 429). When that answer carries `Retry-After`, the daemon waits that long instead, up to ten minutes. A refused join shows the control plane's one-line reason in `mnet status`, for example a network whose approval waiting list is full. A refusal, a denied approval or unusable configuration ends it at once, and `mnet down` or an explicit `mnet up` stops the retrying; an explicit `mnet up` is still a single attempt. Timeout does not stop or roll back startup. Inspect `mnet status` for the private approval action.

This observes current state, not completion of a particular Up request: concurrent callers can change the daemon, and an already Up daemon satisfies it. It does not prove peer reachability, a physical boot or background service installation. `mnet up` itself now follows its own request for up to eight seconds and reports a join that connected, needs approval or was refused (see [invite links](#invite-links)); use `mnet wait` when a script needs a longer bound.

## Machine-readable private status

New source adds `mnet status --json`, a single JSON object from authenticated local daemon status without human headings. Default human status output is unchanged; unknown status arguments fail. It includes daemon/peer state and may include the private approval URL during enrollment, so do not publish or paste its output into shared logs. It does not include saved private keys, auth keys or node-token fields. The approval URL can itself carry a token; the absence of a token field does not make this output safe to share. Use the same global `--state DIR` as the daemon. This is diagnostics, not proof of peer reachability or readiness of a particular Up request.

## Nodes

Linux with systemd:

New source offers read-only generation: `/absolute/path/to/mnetd -state /var/lib/mnet -service print-unit > mnetd.service`. It prints a saved-enrollment unit and never installs/enables/starts a service or edits identity. Use a stable final daemon binary path, the same dedicated absolute state directory used during enrollment, and review the generated text before installing it through your host's normal service-management process. Enrollment/routing/session/validation overrides and auth keys are refused rather than silently omitted. Paths use a conservative literal character set; whitespace, systemd expansion characters and non-canonical paths reject. No secrets belong in unit files. Keep the executable and parent directories writable only by trusted administrators. Generated defaults request network-online ordering, private umask and restart on failure; neither boot nor VPN readiness is proven by generation. Generator tests, actual CLI no-state-write checks and `systemd-analyze verify` pass in [c3caba0 CI](https://github.com/MaisySen/Mnet/actions/runs/43846988647), all five jobs passed.

Actual disposable systemd start/stop and forced-crash restart with the generated argv restored saved identity, direct VPN and LAN in [6fc9839 CI](https://github.com/MaisySen/Mnet/actions/runs/43847999930), all five jobs passed. The fixture adds only namespace/hosts isolation, never enables the unit and does not prove OS boot/reboot or a live-host installation.

Verified [9b6c459 CI](https://github.com/MaisySen/Mnet/actions/runs/43849057244) protects one Linux `mnetd` per state directory with a private kernel lock before identity/API setup. A duplicate exits without replacing the active daemon's socket/token. `daemon.lock` is a stable empty regular file, not a PID record; its continued presence after shutdown is normal. Do not delete/replace it while a daemon may be running. Clean exit or process death releases ownership. The CLI still uses the authenticated API normally. Use separate private state directories for truly separate device identities, never to bypass ownership for a copied identity. The macOS extension passed native ownership/process and launchd checks in [0e4d592 CI](https://github.com/MaisySen/Mnet/actions/runs/43854588310). Windows/mobile do not gain this guard.

The manual example below remains supported:

```ini
# /etc/systemd/system/mnetd.service
[Unit]
Description=Mnet node
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
UMask=0077
ExecStart=/usr/local/bin/mnetd -state /var/lib/mnet -ifname mnet0 -up
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

Join once with an [invite link](#invite-links), or with an auth key:

```bash
mnet --state /var/lib/mnet up --server https://control.example.com \
  --network home --auth-key mnet_...
```

or leave the key off and open the private approval link from authenticated
`mnet status`. Do not paste that credential-bearing URL into shared logs.

macOS: run mnetd with sudo or an administrator-reviewed LaunchDaemon. New source adds read-only configuration generation:

```bash
/absolute/path/to/mnetd -state /var/lib/mnet -ifname utun9 -service print-plist > au.fintex.mnet.mnetd.plist
plutil -lint au.fintex.mnet.mnetd.plist
```

New source defaults to automatic `utun` on macOS; the kernel chooses an available `utunN` and the daemon configures the actual returned name, exposed as `interface` in authenticated JSON status. The read-only plist accepts `utun` or an explicit canonical `utunN`. Automatic mode and the explicit-interface regression both passed the full native kernel/peer/recovery/denial/offline-expiry fixtures in [a4eae56 CI](https://github.com/MaisySen/Mnet/actions/runs/43867041361). New source additionally rejects malformed managed utun names before identity loading/enrollment; native early-refusal checks and both valid kernel modes passed in [e1ce7fc CI](https://github.com/MaisySen/Mnet/actions/runs/43868888841), but an older offline teardown test hardcoded Linux mnet0 and failed. Its corrected [43190c8 CI](https://github.com/MaisySen/Mnet/actions/runs/43870595932) passed all five jobs including thirty native teardown repetitions and both full valid kernel modes. New source also prints actual interface in ordinary human status; native CLI/kernel comparisons passed in [60e7adc CI](https://github.com/MaisySen/Mnet/actions/runs/43872470943) for both explicit and automatic modes. `utun9` remains an example, not an availability promise. Use the same dedicated state path for enrollment and service operation; actual automatic names may change across restarts. Linux keeps its `mnet0` default. Generation never creates identity, writes an installed plist, invokes `launchctl`, loads or starts a job. It prints exact saved-state argv, RunAtLoad, failure-only KeepAlive, ten-second restart throttling and decimal Umask 63 (octal 0077). Never add auth keys or credential URLs. Literal absolute paths only; overrides/expansion/XML delimiters reject. Keep the binary, parent directories and any installed system configuration writable only by administrators. Actual native CLI/exact argv/plist keys, plutil lint and no-state-write rejection checks passed in [f2862f7 CI](https://github.com/MaisySen/Mnet/actions/runs/43851053165), all five jobs passed. Actual unique-label launchd offline API start/crash/reload/cleanup passed in [586062e CI](https://github.com/MaisySen/Mnet/actions/runs/43852789042); this is not actual macOS VPN or physical boot verification. One-node actual kernel utun address/MTU/route, Down/Up and saved-process restart/cleanup passed in [310bf59 CI](https://github.com/MaisySen/Mnet/actions/runs/43856374974). Enrolled kernel setup with generated launchd bootstrap/crash/reload recovery and final cleanup passed in [3960f8b CI](https://github.com/MaisySen/Mnet/actions/runs/43858139526). These stages do not prove peer traffic or OS boot. Same-host actual-kernel to proof-userspace encrypted TCP 4MiB receiver hash/ACK passed in [a4ac5de CI](https://github.com/MaisySen/Mnet/actions/runs/43860049583) after setup and recovery; it is not two kernel hosts or public internet. Bidirectional payload/hash ACKs and three fresh transfers after stopping control/relay passed in [e64d449 CI](https://github.com/MaisySen/Mnet/actions/runs/43861794260). Native received-denial withdrawal/reapproval passed in [bbb8bb8 CI](https://github.com/MaisySen/Mnet/actions/runs/43863430835); this is not proof that disconnected devices learn unseen administrator changes. Native known-future-expiry enforcement after control shutdown passed in [7e573f0 CI](https://github.com/MaisySen/Mnet/actions/runs/43865116996). The [Apple launchd format reference](https://github.com/apple-oss-distributions/launchd/blob/main/man/launchd.plist.5) defines these keys; native syntax checks do not prove service behavior.

Windows: run mnetd.exe as
Administrator with wintun.dll next to it. Basic SCM install/start/stop/restart/crash recovery/removal passes on a disposable native runner; actual Wintun/VPN service operation and physical-host verification remain open. Use an explicit
absolute state path consistently, initialize/join it in an elevated console,
then install with `mnetd.exe -state C:\MnetState -service install` and start
with `sc.exe start mnetd`. Never include an auth key in the install command.
Removal: `mnetd.exe -service remove`. Keep the binary and its parent directory
writable only by administrators; LocalSystem executes it at boot. Choose a
dedicated state directory. Current code establishes a protected DACL for its owner, administrators and SYSTEM; do not use a directory owned by another account. One file in it, `local-api-viewer-token`, is also readable by interactive users; see Local daemon API authentication below. Automatic restart recovery is requested at installation. The SCM
Running status means the local API is bound, not that the mesh has joined.

## Sizing

The relay carries only nodes that cannot find a direct path. Each relayed
node is one WebSocket. Relay capacity has not yet been measured; see
docs/scale-testing.md for the narrower local control-plane measurements.
Direct traffic never touches the control plane.

## Public deployment (historical smoke test, 2026-11-15)

mnet-control is one static binary with one state file. On any public host:

    mnet-control -listen 127.0.0.1:8080 \
        -base-url https://control.example.com \
        -data /var/lib/mnet/control.json

Put it behind a TLS-terminating reverse proxy (Caddy, nginx). The binary does not itself implement TLS; exposing its plain HTTP listener publicly is not a secure HTTPS setup. The node API, admin dashboard, and WebSocket relay share the one listener. Set the admin password with MNET_ADMIN_PASSWORD or
-admin-password, then create networks and auth keys in the dashboard at
https://control.example.com/admin.

Smoke tested end to end through a free pinggy tunnel
(ssh -p 443 -R0:127.0.0.1:18080 a.pinggy.io): two mnetd processes joined
over the public https URL and exchanged WireGuard traffic both ways in
about 7 seconds. scripts/public-validation.sh reproduces this as a manual
experiment. It publishes a temporary control plane on the internet, so it
refuses to run unless MNET_PUBLIC_VALIDATION=1 is set, uses a random admin
password for each run, and needs the tunnel host key in known_hosts already.
It was rewritten after that smoke test and has not been run against the real
tunnel since; only its safety envelope is tested, with fake tools.

Nodes join with:

    mnetd -up -server https://control.example.com -network mynet -auth-key mnet_...

A device name uses lowercase letters, digits and dashes, at most 32
characters. A device fits its own name to that before joining: `-name
"Front Desk"` joins as `front-desk`, a machine with no `-name` joins as the
first label of its hostname, and the Android form shows the fitted name
(a phone model such as "Pixel 8 Pro" is offered as `pixel-8-pro`).

## SSO login (OIDC)

Set MNET_OIDC_ISSUER, MNET_OIDC_CLIENT_ID and MNET_OIDC_CLIENT_SECRET
(or the matching flags) on mnet-control. Also set an explicit admission
policy with `MNET_OIDC_ALLOWED_SUBJECTS` (comma-separated exact subject IDs)
and/or `MNET_OIDC_ALLOWED_EMAIL_DOMAINS` (exact domains, requiring the
provider's signed `email_verified: true`). Startup rejects SSO without a
policy. Matching CLI flags are `-oidc-allowed-subjects` and
`-oidc-allowed-email-domains`. Domain entries do not grant subdomains.
With valid configuration, joins switch from manual approval to SSO.
Register <public base>/oidc/callback as the redirect URL at the provider.
Opening an approval link only shows which device is asking and for which
network. The person must press Continue on that page; sign-in starts from
that same-origin request and the callback is accepted only from the browser
that confirmed, so the browser must accept a cookie for `/oidc/`. A
signed-in person who is merely sent the link does not approve the device.
A refused, expired or busy sign-in is answered with a page naming the next
step, not a JSON body. SSO settings given without an issuer are named in
the start-up log and SSO stays off.
The verifier currently supports RS256 ID tokens only.
The current test evidence is a local signed fake provider,
not a live Google, Microsoft Entra, Okta or Keycloak certification. Auth keys
still bypass SSO, so keep issuing them for servers. The identity from
the login (email, else subject) lands in the node's User field and the
dashboard. Set `-base-url` to the externally reachable HTTP(S) origin.
Without it the default follows `-listen` (an empty or wildcard host becomes
`localhost`), which suits loopback testing only.
Approval links and OIDC callbacks always use that configured origin, never
request Host or forwarding headers. Paths, queries, fragments and URL
credentials are rejected in the base URL. Changing a proxy does not change
the callback URL; update the configured origin and provider registration.

**Narrowing sign-in for one network.** The server's policy above decides who
may approve a device on any network. A network can add its own, narrower
rule: a list of email domains and a list of subject IDs. A person must then
pass the server's policy and that network's rule. A network without a rule
behaves as before, and a rule can never admit someone the server's policy
refuses. Signing in to the account pages is not affected. The rule is kept
with the server's state, not in the network record that is sent to devices.
Edit it under **Advanced settings** on the dashboard (shown only when SSO is
on), or with `GET /admin/api/networks/sso?network_id=ID` and
`PUT /admin/api/networks/sso` with
`{"network_id": "...", "allowed_email_domains": [...], "allowed_subjects": [...]}`
(all three fields required; at most 64 domains and 256 subjects). A person
the rule refuses sees "This account is not allowed on the network NAME, so
it did not approve the device." The audit log records `network_sso_set` and
`sso_network_refused`. Tested against the local signed fake provider only.

## STUN and restrictive networks

Endpoint discovery sends STUN binding requests from the WireGuard sockets
themselves, over IPv4 and, where the device has it, IPv6, so the
discovered mapping is the one WireGuard can use. On networks that filter
outbound UDP (some sandboxes and corp networks), STUN simply finds
nothing; the daemon falls back to relay-only operation and keeps retrying
on a 45 s cycle. No configuration is needed either way.

**Direct paths through NATs.** Two devices whose traffic goes through the
relay are asked, at the same moment and over their map polls, to try each
other's direct addresses (coordinated hole punching, see
[architecture](architecture.md#node-mnetd-and-mnet)). The server keeps
this in memory only: no save and no map version. A pair that stays on the
relay is asked again after 30 seconds and then less often, up to every 10
minutes, so a long relayed session wakes its two devices about ten times
an hour at most. Devices from before this, such as 0.11.0, are never asked.

**Router port mapping.** A device behind a home router that offers PCP,
NAT-PMP or UPnP asks it to forward the device's WireGuard UDP port while
Mnet runs, and releases it when Mnet stops. The mapping is named "Mnet"
on the router. Where that is not wanted, turn UPnP and NAT-PMP off on the
router; Mnet then uses STUN, hole punching and the relay as before.

## Exit nodes and subnet routes

Status: incomplete. Do not rely on exit-node internet routing or subnet routing yet.

The CLI and maps carry `--advertise-exit-node`, `--advertise-routes` and `--exit-node`. WireGuard allowed-IP tests cover advertised CIDRs and selected exit defaults. Those are crypto-routing configuration tests, not complete OS routing evidence.

**Offered routes need the owner's approval.** A device may offer subnets when it joins. Nothing it offers reaches another device until the owner approves it. The dashboard's device row says "Wants to share 192.168.1.0/24" with **Approve**; an approved route reads "Sharing ..." with **Stop**. The API is `POST /admin/api/nodes/routes` with `{"node_id": "...", "route": "192.168.1.0/24", "approve": true}` (404 for an unknown device, 400 for a route the device does not offer); it records `route_approve` or `route_stop`. Peers, access rules and the relay see approved routes only. An approval is kept only while the device still offers that route, and a removed device leaves none behind. A device's own view of itself still lists what it offers. A claim to be an exit node is never handed to peers.

Upgrading fails closed: routes a server stored before this change start unapproved, so a subnet that was reachable through Mnet stops being reachable until the owner approves it on the dashboard. Do that right after upgrading a server that has subnet routers. Any route of length 0 and anything that overlaps the mesh range, including IPv4-mapped IPv6 forms, is refused outright.

The kernel VPN fixture checks this against the real routing table: while the route is unapproved the other device has no route for the subnet and cannot reach a host in it; after approval the later stages pass as before.

Current limitations from source review:

- Advertised routes that overlap the mesh range `100.64.0.0/10`, including `0.0.0.0/0`, are dropped: by the control plane at join, and again by each device before a peer's routes become WireGuard allowed IPs. A device also drops an unparseable route rather than refusing the whole map. One device may self-report at most 256 routes (8 while it waits for approval) and 16 endpoints, each a literal address and port; a device waiting for approval may not report endpoints at all (403). Routes a control plane persisted before this filter stay in its state until that device joins again; the device-side filter covers that interval. Any approved device can still advertise any other route and peers install it without operator approval of the route itself.
- Both daemon Up and mobile Prepare reject selected or advertised exit routing, and unsupported subnet serving, before generating identity, enrolling or creating a device. A role asked for with `mnet up` or an `mnetd` flag is refused without being saved, so the next plain `mnet up` is an ordinary start; `mnetd` exits with the reason. A role saved earlier, or through the mobile setter, still blocks every start until it is cleared: the refusal names `mnet up --reset-routing`. Ownership-safe full-tunnel routing remains future work. The earlier daemon Up regression passed in [fcbddd1 CI](https://github.com/MaisySen/Mnet/actions/runs/43771745649).
- Newer Linux source installs owned RFC1918 IPv4 subnet routes from permitted peer maps. It refuses overlap with existing non-default routes, uses add rather than replace, tags its own routes with protocol 242 and a per-instance metric, caps owned routes at 256 and input entries at 1024, bounds each command to five seconds, rolls back failed additions, and removes owned routes on map withdrawal/expiry/Down. The bounded kernel fixture passes installation, peer-loopback reachability, saved lifecycle and unrelated-route preservation; no general routing-readiness claim. Non-Linux and public/IPv6 subnet OS routes remain unsupported. An allowed IP alone is not OS routing.
- New source removes the broad unowned MASQUERADE setup. Managed Linux subnet serving accepts at most 256 RFC1918 IPv4 routes, requires operator-enabled IPv4 forwarding, adds uniquely tagged source/destination-scoped MASQUERADE rules that exclude output back into its TUN, and removes only its own exact rules on Down or setup rollback. Shared forwarding settings and unrelated firewall/NAT policy are never changed. Setup failure now fails Up rather than silently leaving an advertised-but-unconfigured node. Local ownership/rollback tests and three fresh separate-LAN kernel fixtures passed in [6735500 CI](https://github.com/MaisySen/Mnet/actions/runs/43770289687). The disabled-forwarding failure path passed three fresh [fcbddd1 fixtures](https://github.com/MaisySen/Mnet/actions/runs/43771745649), including retry after the fixture enables forwarding. Automatic exit serving and non-managed/mobile serving are rejected; macOS/Windows serving is unsupported without modifying their forwarding settings. Existing broad rules from older binaries are not adopted or deleted automatically.
- The old host/default-split replacement helpers have been removed. Safe rollback, control/relay reachability, endpoint changes, selected-peer removal and existing-route preservation need tests before enabling these paths as supported behavior.
- Mobile VPN APIs own their interface routes, but end-to-end exit/subnet operation on physical mobile devices has not been verified.

The established Linux kernel result covers mesh addresses and mesh-route removal. The newer advertised-subnet reachability, lifecycle cleanup and unrelated-route preservation fixture passes; STATUS links its result. Route-only ACL withdrawal/restoration also passed once, including peer and unrelated-route preservation; three fresh full-kernel repetitions passed. Admin expiry with actual route teardown/reapproval and corrected local up status passed three fresh e6ab28d fixtures. Three 6735500 fixtures additionally passed control-off TCP to a separate LAN host without a mesh return route, with owned NAT removal/recreation and preserved unrelated NAT/operator LAN route/forwarding. No exit internet-routing proof is established. Do not apply manual forwarding/firewall changes to a primary machine based on the old routing claims.

## Android

android/build.sh builds android/out/mnet.apk without Gradle: gomobile
for the Go core (all four ABIs), then aapt2 + javac + d8 + zipalign +
apksigner directly. It needs ANDROID_HOME and ANDROID_NDK_HOME set,
JDK 17, and gomobile + gobind in PATH. Regenerate the AAR explicitly for the source revision before both APK and AAB builds; the scripts reuse an existing AAR. The app now calls two engine functions that an older AAR lacks (leave and network changed), so an AAR built before 2026-12-12 no longer compiles with it.

The app declares one more permission, `ACCESS_NETWORK_STATE`. It is used for one thing: the VPN service listens for the phone's own (non-VPN) connection changing and tells the engine, which reconnects at once. A phone that refuses the listener still connects. Set MNET_RELEASE_KEYSTORE and MNET_RELEASE_PASS_FILE for the existing upload identity. Without release configuration, a per-checkout debug key is used. Never commit signing secrets.

## iOS

See [ios/README.md](../ios/README.md): source integration and the gomobile build script are present;
the xcframework build, signing and on-device testing need macOS, Xcode
and an Apple Developer account.


## Reverse proxies and admission limits

By default the control plane uses the TCP peer address for IP rate limits
and audit events. It ignores `X-Forwarded-For`: a direct caller must not be
able to choose its bucket or falsify the audit source.

Behind a reverse proxy, set `-trusted-proxies` or `MNET_TRUSTED_PROXIES` to
an explicit comma-separated list of the proxy's source CIDRs. Configure
only ranges you control or have verified with the hosting provider, and
ensure the proxy sanitizes or appends the real caller address. Do not use
`0.0.0.0/0` or `::/0`. A misconfigured trust list can reintroduce spoofing.
No proxy ranges are inferred from hosting-provider names.

For trusted direct peers, forwarding chains are read right to left to the
first untrusted address. Earlier caller-supplied entries cannot choose the
source. Invalid inspected hops, oversized headers and chains longer than
32 hops fall back to the TCP peer. IPv4 and IPv6 are supported. Without
proxy configuration, callers behind a proxy share its rate-limit bucket;
configure this deliberately before production use. Malformed CIDRs stop
startup rather than silently widening trust.

Each limiter retains at most 10,000 IP buckets and sweeps hourly-idle
entries at most once per minute. A full table rejects new addresses until
capacity expires; it does not evict active callers to reset their budgets.
These in-process limits are defense in depth, not a distributed DDoS
service. Use network edge limits for public deployments.

Endpoint reports are limited per device, not per address. A device reports
its endpoints every 45 seconds and when its network changes; a report that
repeats the stored list is always accepted. Each real change saves the whole
state file, so one device may make 8 changes at once and then 4 per minute.
Further changes get HTTP 429 with `Retry-After: 60`, the last accepted
endpoints stay in force, and the refusal counts in the `rate_limited` metric.

### Pending approval requests

A join without an auth key needs only a network name and waits for
approval. Two `mnet-control` flags bound those requests:

- `-max-pending-per-network` (default `100`): how many never-approved
  requests one network keeps. While a network is at the limit a further join
  without an auth key is refused with 429, a `Retry-After` header and a JSON
  reason. Auth-key joins are approved at once and are never refused by it,
  and a device that is already waiting can still refresh its own request.
  `0` removes the limit.
- `-pending-max-age` (default `168h`, seven days): a request nobody approved
  is removed after this long, and its mesh address and name are released.
  The waiting device's status poll then gets 401, which `mnetd` reports as
  "approval request was denied or removed on the control plane; start again
  to submit a new request". `0` keeps requests until approved or denied.

A negative value stops startup. Both bounds count only requests that were
never approved. A device that was approved before, expired and is waiting
for renewal is neither counted nor removed. Requests found in a state file
written by an earlier version are adopted at their creation time when they
were provably never approved (still unapproved, no approving identity, first
key expiry), so an existing backlog older than the age is removed at the
first sweep after upgrading.

Each refusal is written to the audit log as a failed `join` whose detail
names the network and the reason, and each removal as `pending_expire` with
the device name, network and node ID. `/admin/api/metrics` counts them as
`joins_refused_pending_full` and `pending_expired`. The dashboard's Pending
approvals section states the removal age and names every network whose
waiting list is full. Expiry is checked every minute, and also when a join
meets a full list. A full list is a way for someone who knows a network name
to delay other keyless joins until an operator approves or denies requests
or they expire; deny unwanted requests, lower the age, or enroll with auth
keys.


### OIDC token validation limits

The verifier requires an exact, case-sensitive configured issuer, an ASCII
subject up to 255 bytes, future expiration, and issued-at no more than one
minute ahead of the server clock (and before expiration). Audience must be
this client alone, either a string or a single-element array; additional
audiences are rejected because no additional-audience trust is configured.
If `azp` is present, it must be this client. RS256 signatures are checked
against the discovered JWKS. Signed negative-claim tests cover these rules.
The reference is OpenID Connect Core 1.0 sections 2 and 3.1.3.7:
https://openid.net/specs/openid-connect-core-1_0.html

SSO admits only identities matching the configured subject or verified
email-domain policy. Both the signed token and the per-login nonce must
validate before approval. The nonce is bound to the one-use login state.
Email policy trusts the configured issuer's email-verification claim; use
exact issuer-local subject IDs when that assurance is insufficient. Keep
SSO disabled and use manual approvals or scoped auth keys if no suitable
policy is known. This implementation has not had an independent security
review.


OIDC discovery must return the exact configured issuer. Provider discovery,
token and JWKS calls have a 15-second total timeout, honor request
cancellation, and never follow redirects. A redirect at the token endpoint
cannot forward the client secret to another destination. Provider error
bodies are not echoed to the browser. Production issuer/endpoints require
HTTPS; plain HTTP is accepted only for loopback local integration tests.


### HTTP ingress bounds

The control listener applies a 5-second header timeout, 30-second request
read timeout, 65-second response write timeout, 90-second keep-alive idle
timeout, and 32KiB header limit (Go's HTTP parser has a small additional
read buffer allowance). The write timeout leaves room for 50-second map
polls. WebSocket relay connections have their own deadlines after upgrade;
TCP tests verify they continue beyond an artificially shortened HTTP
deadline. Slow-header, slow-body and oversized-header tests also run.

On SIGTERM or Ctrl-C `mnet-control` stops accepting connections, answers
the requests already in flight, releases waiting map polls after 0.8
seconds, and exits with status 0, at most 8 seconds after the signal.
Requests still open then are closed, and relay connections end with the
process; devices reconnect by themselves. A second signal ends the process
at once. Every acknowledged change is on disk before its response, so a
stop has nothing left to flush.


### Authenticated rejoin and expiration

Existing node identities require their saved node ID and token on join;
a public WireGuard key alone is never an identity-recovery credential.
Clients send these in `X-Node-ID` and `X-Node-Token`, not the join JSON.
Even a valid network enrollment key cannot take over a known identity
without its saved node credential. If local credentials are lost, an
administrator must remove the stale node before reenrollment, then approve
it again or supply a valid enrollment key.

Expiration also removes approval on rejoin unless a valid enrollment key
authorizes renewal. The saved node token preserves identity, not perpetual
approval. Updated daemons preserve and present their node credentials;
older clients that relied on public-key-only rejoin must be updated.


### State-save failure behavior

Administrative and join changes roll back their changed in-memory entries
if persistence fails. A failed approval cannot leave live authorization
behind an error response; failed enrollment does not consume its one-use
key or retain a new node/address. SSO approval and identity are one save
and one map-version update. Rollback records only changed entries, not a
second full copy of the store.

Every route answers a failed save with a generic 500 and a fixed message;
the cause, which can name the state path, is written to the server log
only. The admin routes used to answer 400 or 404 with the operating-system
error text. The dashboard treats a 5xx as an unknown outcome and asks the
operator to inspect before retrying; because of the rollback, inspection
shows the change was not applied.

State writes use a private, unpredictable temporary file in the same
directory, sync and close it before rename, and remove temporary files on
failure. This avoids following the old predictable `.tmp` path. It is not
a database transaction across hosts and does not claim directory-entry
power-loss durability on every filesystem. The entire JSON store is still
rewritten for each real change; the measured scale limitation remains.


### Relay scope and revocation

Relay connections and destinations are scoped to a network, including when
the same public key exists in more than one network. Each forwarded packet
rechecks both nodes' current approval/expiry and the current pair-level ACL.
The destination index is rebuilt after identity changes; routine packet
checks do not scan the whole fleet. Admin expiration detaches the node's
current relay connection. Expired peers are omitted from subsequent maps.
The relay route authorizes a device before the WebSocket upgrade and checks
it again once the connection is registered, so a device removed or expired
during the upgrade is disconnected instead of staying listed as connected.

Updated daemons remove missing peers from both WireGuard and the path
selection table, and clear peers before waiting for reauthorization after
an unauthorized control response. Older daemons did not fully apply peer
removals and must be updated for direct-path revocation. Relay-only server
updates cannot remove a key retained by an old client. Already established
direct paths on offline/outdated clients are not instantaneously revoked
by the control plane; online updated clients apply a new map. Updated
daemons also enforce self and peer expiry timestamps already received in
their map using a local deadline guard, independent of subsequent control
responses. Self expiry removes all peers and reports `key-expired`; peer
expiry removes that peer from WireGuard, path selection, status and DNS.
A newly authorized map can restore renewed keys. This relies on the local
clock and process being scheduled, and does not discover an unseen admin
change while offline. Maps with no expiry retain their legacy behavior.
This is not per-packet application-port enforcement. Existing ACLs operate at
peer-pair and advertised-route visibility level.

The relay hub pings each connection every 45 seconds. A daemon's relay
reader now ends a connection on which nothing at all, ping or packet, has
arrived for 100 seconds (two ping intervals plus the hub's write deadline)
and reconnects, instead of waiting for TCP keepalive to notice a path that
went silent. A proxy in front of the relay must pass WebSocket pings and
must not have an idle timeout shorter than the ping interval.


### Local daemon API authentication

The daemon's local control API requires a random capability stored as
`local-api-token` in its state directory. The CLI reads it from the same
`--state` directory and supplies it in a request header. Reads are protected
as well as up/down controls; browser-origin requests are rejected. The CLI
does not follow API redirects or send this credential to arbitrary hosts.
Malformed or oversized up requests fail before starting work.

Unix sockets still use owner-only permissions. Windows uses loopback TCP
plus the capability, so the state directory must have an administrator/
SYSTEM-only Windows ACL as described above; Unix mode bits do not set a
Windows ACL. Native tests inspect the actual protected DACL; separate-user and physical-host checks remain open. Existing CLI
and daemon binaries must be updated together for capability authentication.
Do not put the token in browser pages, command arguments or logs. Capability authentication and Windows DACL protection are included in v0.8.2-test.1. Later local-expiry/direct-discovery fixes are source-only until a newer release.

New source adds a second, read-only capability, `local-api-viewer-token`, beside the first. It is 32 random bytes and their HMAC-SHA256 under the full capability, so it belongs to one full capability: removing `local-api-token` and restarting mnetd makes a new full capability, and the old viewer value is then recognised as not belonging to it and replaced. Removing only the viewer file makes a new viewer value at the next start (or within a minute if none is currently accepted). With the viewer capability only `GET /localapi/status` and `GET /localapi/session-peers` succeed, with the path spelled exactly (a query string is allowed). Every other route, method or spelling, such as HEAD, a trailing slash, a dot segment or an escaped character, is refused with 403 before any route handler runs, so a route added later is refused to it as well. Browser requests are refused with either capability.

Nothing about the viewer file stops the local API or a rotation of the full capability. Any program in a signed-in session can open the file and hold it, even with no sharing at all. While mnetd cannot read, check or replace the file, it accepts no viewer capability, so whatever the file holds opens nothing, and it tries again every minute until it can. These tries run beside the local API, so a file operation that blocks never delays the daemon's start, and its stop by at most two seconds. It replaces the file only when it has read the content and found it not to be the current full capability's viewer value. It reads the content while the file is private, and makes the file readable to the session only once the value is found right, so a value left by an earlier full capability, or a copy of the full one, is never made readable. A person who holds the file open can therefore keep the viewer capability from everyone in the session for as long as they hold it; administrators and the full capability are not affected. A link or directory at that path is left alone and keeps the viewer capability away until an operator removes it.

On Windows the viewer file's DACL adds read (FILE_GENERIC_READ) for INTERACTIVE (S-1-5-4) to the private grants, so programs in a signed-in person's session, such as `mnet session host`, read the peer list, and how long ago the control server last answered (the `X-Mnet-Confirmed-For` response header, in seconds), without an elevated console. The state directory keeps its private DACL: opening a file by its full path needs only traverse, which Windows grants to everyone by default. A native test reads the file with this account's own SID and Administrators made deny-only, and finds the directory listing and the full capability closed to that token; a second real account and a SYSTEM-owned service directory have not been checked. On Unix the viewer file has the same owner and mode as the full one, so it gives nobody new access there, and the CLI never uses it.

The CLI uses the full capability. Only on Windows, and only when Windows denies the person access to that file, it uses the viewer one instead. In the private state directory Windows does not let such a person look at the file at all, so it does not matter whether it is a link or held open by another program. For a person who has access to it, a full capability file that is a link or not a regular file, or that another program holds open with no sharing, is refused, and the viewer one is not tried. One that is missing is refused for everybody, as is one that on Unix is readable by other users or owned by another account. One exception: on older versions of Windows, and on some file systems, a file that is being deleted while another program still holds it reports access denied too, and then the viewer one is used. With the viewer capability a command that needs more, such as `mnet up`, `down` or `leave`, then stops with "this needs an administrator: run the command elevated" without contacting the daemon. A full capability file that can be read but is damaged is reported as damaged, with the file to remove, and the viewer one is not tried. Status read with the viewer capability leaves out the approval link, which can carry the device's enrollment token, and `mnet status` then says "Run mnet status as an administrator to see the approval link."

Everyone signed in to a Windows computer can read, with the viewer capability, everything else that status and the session peers hold:

- this device: its status, the mnetd version, name, mesh address, public key, interface, the control server URL, the network and workspace names, its owner ID and name, device name and platform as the map names them, start retries, `last_error`, `warning`, `dns_error`, DNS readiness, the DNS failure category and packet diagnostics, and whether it is paused or removed;
- every peer it may do something with: name, mesh address and DNS name, a shortened public key, its endpoint (often the other device's public IP address and port), whether it goes through the relay, the last handshake and its state, bytes received and sent, whether it is online, its owner ID and name, device name, platform, device ID, when the control plane last saw it, and the access each way including Always allow;
- every seen device: its device ID and name, owner ID and name, platform, whether it is online, when it was last seen, and this device's access to it;
- the session peers: name, mesh address and full public key of each approved peer, with device and owner IDs and names and the access each way in a workspace network.

Treat all of this as visible to every local user.

## Routing reset and retry status

A later local regression reproduced stale last_error after a successful retry. New source clears errors when a fresh Up attempt starts, preserving errors raised during that attempt. The stronger kernel retry assertion and native regression passed all five jobs and three fresh [4127209 fixtures](https://github.com/MaisySen/Mnet/actions/runs/43772484156), including 140/186/158 later loss-profile drops.

New source adds `mnet up --reset-routing` (while down) to clear saved serving/exit roles without deleting identity. Ordinary saved-state Up keeps its previous routing configuration. Reset cannot be combined with new routing roles. A local API regression reproduced the missing recovery path before this change; local API tests pass, including 20 race-detector repetitions. A bounded 30-second startup reachability assertion and explicit saved-identity comparison passed all five jobs and three fresh [85c2f79 fixtures](https://github.com/MaisySen/Mnet/actions/runs/43774062502), including 123/157/150 observed later loss-profile drops. This is bounded startup convergence, not arbitrary network readiness.

A newer kernel extension gracefully stops the serving daemon process and starts a fresh process with saved state and `-up`, asserting unchanged identity and restored direct VPN/LAN. The first fresh-process restart passed, but the later one-shot LAN ping after ACL restoration failed in [b4046ed CI](https://github.com/MaisySen/Mnet/actions/runs/43774744281). Diagnostics also exposed a candidate inside an advertised subnet, which can route the tunnel endpoint back into itself. New source filters mesh/advertised-prefix endpoint candidates and uses bounded LAN convergence after route restoration; the kernel job passed three fresh full fixtures in [c33c6c5 CI](https://github.com/MaisySen/Mnet/actions/runs/43775496938), including fresh-process saved-state startup and 141/129/123 later loss-profile drops. The overall run was not green: the Go job failed one-second local API readiness and safe-file receive timeouts during the parallel race suite. Test-only readiness/receive budgets are now ten seconds; protocol/content/cleanup assertions and production timeouts are unchanged. All five jobs and three fresh full fixtures passed in [64eb696 CI](https://github.com/MaisySen/Mnet/actions/runs/43776218766), including 124/123/152 later loss-profile drops. The bounded process-startup batch is independently green. This is not a real reboot, systemd/launchd boot or forced-crash cleanup proof.

## Mobile preparation lifecycle (new source)

A fresh regression found that mobile Prepare still reported Down while enrollment was running, allowing other lifecycle operations to overlap. New source serializes Prepare with Up/Down, reports preparing, publishes initial and joined identity under the status lock, and returns independent routing slices from State/SetRouting. Prepare/API regressions passed 20 local race-detector repetitions and the full race suite passed locally. All five jobs passed in [718f74e CI](https://github.com/MaisySen/Mnet/actions/runs/43776983336), including native Windows/macOS preparation regressions and three full kernel fixtures with 152/152/152 later loss-profile drops. This is not physical mobile or automatic boot proof.

Preparation cancellation follow-up: the first serialization regression deliberately released a blocked join before Down could finish. A new regression showed Down could instead wait for the full preparation timeout. Prepare now publishes its cancellation function while entering preparing, so Down cancels blocked enrollment before joining the lifecycle lock. Blocked-Prepare cancellation and identity/status regressions passed 20 local race-detector repetitions; the full race suite/build/vet pass. All five jobs passed in [973a7e1 CI](https://github.com/MaisySen/Mnet/actions/runs/43777723099), including native cancellation regressions and three full kernel fixtures with 152/132/152 later loss-profile drops.

## Three-device kernel mesh

A new fixture adds a third independently keyed kernel VPN device to the same network, requires unique keys/IPs, two visible peers per device, all six directed mesh pings and third-device OS TCP 3 x 4MiB hash/ACK. It then removes that device and requires the original direct mesh to recover before the existing ACL/reapproval/control-off tests. All five jobs and three fresh fixtures passed in [799f3a1 CI](https://github.com/MaisySen/Mnet/actions/runs/43778473220), with 130/150/164 later loss-profile drops. Third-device transfers used an available control service; only later original-pair/LAN transfers were control-off. This does not implement a single-account ownership/login model or establish fleet capacity.

## Cross-network kernel isolation

A fresh identity joins a second network on the same disposable control service. The new fixture requires no original peers on that device, no outsider in the original pair maps, and failed access to distinct original mesh IPs. Independent network address spaces can overlap, so the isolated device's own IP is not treated as a cross-network target. The first run passed those assertions but failed a later reapproval helper in [b650b3e CI](https://github.com/MaisySen/Mnet/actions/runs/43779251604). The extended fixture repeatedly logged in instead of reusing its session; the observed failure is consistent with its login burst exceeding the existing limiter. The fixture now reuses its private temporary admin cookie rather than weakening the production limit. All five jobs and three complete fixtures then passed in [e0a8f84 CI](https://github.com/MaisySen/Mnet/actions/runs/43780009817), including the three-device mesh, cross-network isolation and later control-off profiles with 135/140/168 drops. Network-scoped transport isolation is not account ownership, organization membership or a multi-tenant security certification.

## OIDC approval provenance

Verified OIDC approval now stores issuer and subject separately from the display email in private control state. No principal is inferred for historical email-only approvals. Identity provenance persists atomically with approval, rolls back on save failure and is removed with the device. It is not added to peer-facing node maps. Local persistence, legacy-unknown, issuer-distinction, non-disclosure and failed-write regressions pass. This is account groundwork, not account ownership, membership, authorization based on email, a login dashboard or automatic device grouping. All five jobs passed in [c2fe64c CI](https://github.com/MaisySen/Mnet/actions/runs/43780929040), including three complete kernel fixtures with 131/144/138 later loss-profile drops. A further signed-provider callback regression now asserts the private issuer/subject was recorded and excluded from the returned map; the extra assertion passed all five jobs in [471f537 CI](https://github.com/MaisySen/Mnet/actions/runs/43781793743), with 149/143/176 later kernel loss-profile drops.

## Private identity-device query (verified source)

An internal helper can list approved, unexpired device summaries for an exact network + verified issuer + subject. It excludes same-email/different-subject identities, identical subjects at other issuers, other networks, legacy email-only approvals and expired devices. Returned summaries contain no keys/tokens/endpoints and do not alias stored state. Local race regressions cover persistence, scope, unknown inputs and expiry. All five jobs passed in [11198e8 CI](https://github.com/MaisySen/Mnet/actions/runs/43782589045), including three full kernel fixtures with 135/145/156 later loss-profile drops. This helper originally had no HTTP route; the later separate account flow below authenticates the principal and requires explicit membership before exposing summaries. The helper alone is not ownership, membership or an authorization grant.

## Explicit network membership gate (verified source)

Private control-state membership now binds an exact network/issuer/subject tuple by an explicit internal operator/admin method. Verified approval alone never grants membership. A separate gated device query denies missing/revoked/wrong-network/wrong-issuer/wrong-subject membership and returns only that principal's approved, unexpired devices, not everyone in the network. Grant/revoke persist with rollback on save failure; tests cover restart, tuple collisions, unknown scope and no cross-principal disclosure. The verified membership model was internal-only; a newer admin-only management endpoint is described below. The later account flow below now provides the authenticated account-query route and read-only login page. Member is the only access shape; owner/admin roles remain unfinished. Revoking this membership only closes the account-query gate, not device transport credentials; explicit device expiry is still required to revoke mesh traffic. All five jobs passed in [7e458a3 CI](https://github.com/MaisySen/Mnet/actions/runs/43783449695), including three full kernel fixtures with 139/143/140 later loss-profile drops.

## Operator membership management (verified source)

`POST /admin/api/memberships` accepts `network_id`, `issuer`, `subject` and an explicit boolean `allow`. New source requires each of those exact case-sensitive fields once; duplicates, mixed/alternate-case keys and unknown fields reject before mutation. It requires an unexpired admin session, JSON content type, a 4KiB bounded strict body and no trailing JSON. Browser requests must have the configured same origin when Origin is present and cannot claim cross-site or sibling-site fetch metadata. Non-browser operator clients may omit those browser headers. The principal in the body is the grant target, never the caller's authentication. A later GET/list extension is documented under operator membership inspection, and the separate account login/query below requires explicit membership. There is no self-service membership or owner role. The target principal must be selected from trustworthy identity evidence, not an email guess. Grant/revoke auditing records the network and outcome, not issuer/subject. A failed persistence attempt returns a generic error and rolls back the live membership. Local race tests cover those HTTP boundaries, expired/forged/absent sessions, persisted grants/revokes and snapshot/audit non-disclosure. All five jobs passed in [f42cb58 CI](https://github.com/MaisySen/Mnet/actions/runs/43784350674), including three full kernel fixtures with 167/136/134 later loss-profile drops. This endpoint is not yet in published downloads or the hosted deployment last verified above.

## Consistent admin request guard (verified source)

All existing admin mutations and login now require JSON and the same browser-origin checks used for membership management. Authenticated state/metrics and later membership inspection reads accept GET, ACL accepts GET/PUT, and mutations accept POST only; GET/HEAD/other methods cannot approve, delete, expire or change policy. Headerless non-browser JSON clients remain supported. HTTPS-configured servers now issue the admin cookie with Secure as well as HttpOnly and SameSite=Lax. Local race regressions exercise every registered admin endpoint/method combination, rejected cross-origin requests without state changes, login rejection without sessions, accepted same-origin/script writes and HTTP-versus-HTTPS cookie flags. All five jobs passed in [1614abd CI](https://github.com/MaisySen/Mnet/actions/runs/43785399011), including three complete kernel fixtures with 172/138/158 later loss-profile drops. This does not add user login, device management UI or transport revocation through membership.

## Bounded OIDC round trips (verified source)

Pending OIDC login state is capped at 1,024 entries. Expired states are reclaimed before capacity is checked; a full live table returns 429 with Retry-After rather than evicting active logins or growing without bound. Each state binds the provider instance that started it, so replacing the configured provider cannot finish an earlier provider's pending approval. Expiry equality is rejected. Start/callback support GET only and reject other methods before allocating/consuming state. Callback state remains one-use, including provider denials. Local race regressions cover capacity, reclamation, method restrictions, provider mismatch, unbound/expired states and replay; the existing signed-provider round trip still passes. All five jobs passed in [720e53d CI](https://github.com/MaisySen/Mnet/actions/runs/43786272564), including three complete kernel fixtures with 142/168/128 later loss-profile drops. This is bounded login-state handling, not browser-session account login or a whole-service denial-of-service guarantee.

## Bounded admin sessions and logout (verified source)

The in-memory admin session table is capped at 1,024 entries. Successful password checks reclaim expired entries before allocation; a full live table rejects a new session with 429 rather than evicting active users. Signing in with an existing valid session rotates that token without increasing the table size, and the old token stops working. `POST /admin/api/logout` requires the same session/JSON/origin guard as other mutations, deletes the server-side token and clears the protected cookie. Replaying the old cookie is unauthorized. Expired authorization lookups also remove the stale entry. Local race regressions cover capacity/reclamation, rotation at capacity, failed-password non-revocation, cross-site logout refusal, cookie clearing and old-token replay. All five jobs passed in [9460300 CI](https://github.com/MaisySen/Mnet/actions/runs/43787156366), including three complete kernel fixtures with 153/123/137 later loss-profile drops. Sessions remain process-local and disappear on restart; logout does not revoke device credentials or change mesh transport.

## Dashboard sign-out and real-browser regression (verified source)

The operator dashboard now has Sign out, clears rendered private state after logout and ignores a delayed pre-logout state/ACL response instead of reopening the dashboard. A CSS specificity bug that left the sign-in form visible while signed in is fixed. An isolated real-Chrome fixture runs the actual Go control service with disposable state/profile: signs in, sees its fixture network, signs out, releases an intentionally delayed valid refresh and checks the private UI stays cleared. It also verifies cookie removal and 401 when the old token is replayed. The local fixture passed and signed-in/signed-out screenshots were visually inspected. All five jobs passed in [0c61bcc CI](https://github.com/MaisySen/Mnet/actions/runs/43788090621), including the real-Chrome fixture, corrected unsupported-exit help and three full kernel fixtures with 166/146/156 later loss-profile drops. It uses no live account, user profile or hosted control state and is desktop Chrome proof only.

## Dashboard expiry truth and populated cleanup (verified source)

Key and device expiry display now distinguishes positive time remaining, expired at/before the deadline, no expiry and an invalid timestamp. It no longer converts a future timestamp into a negative "seconds left" value. The new-key dialog no longer claims the credential is shown only once while the admin table still exposes it. The real-Chrome fixture now creates an actual one-hour enrollment key through the dashboard, verifies the populated expiry row and checks exact formatter boundaries. It then signs out with that private row populated and releases the held old state response, asserting the key table and network selectors stay empty. No fixture credentials are printed or captured in screenshots. All five jobs passed in [10c8c1c CI](https://github.com/MaisySen/Mnet/actions/runs/43788935254), including the populated real-Chrome fixture and three full kernel fixtures with 155/158/132 later loss-profile drops. Admin access to stored keys remains an explicit trust boundary, not a one-time-secret design.

## Node-scoped relay presence (verified source)

The admin state now adds `online_by_node`, keyed by node ID rather than public key. The dashboard uses this map for each device's status, "Connected to server" or "Not connected to server", and repeats it as "Relay connection" under the device's Details. A missing relay connection is not proof that a direct-connected device is offline. Identical keys in different networks can no longer make another node appear connected or collapse the current relay node count. The legacy public-key `online` map remains for compatibility; it is not a network-scoped presence source. Real WebSocket regressions connect two same-key nodes in different networks, inspect authenticated state/count, disconnect them independently and check snapshot copy safety. All five jobs passed in [a08a67c CI](https://github.com/MaisySen/Mnet/actions/runs/43789815773), including the real-Chrome fixture and three full kernel fixtures with 138/134/139 later loss-profile drops.

## Bounded multi-device collision names (verified source)

Repeated device names now keep the automatic numeric suffix inside the same 32-character validated name bound. A maximum-length request previously grew beyond that bound when another device already used the name. Truncation handles suffix growth past nine collisions and trims an exposed trailing hyphen before appending the suffix. Regression tests enroll fifteen distinct keys with the same maximum-length name, check uniqueness and valid length, keep another network independent, preserve the original name across saved-credential rejoin/reload, and verify failed persistence leaves names/identity/IP allocation unchanged. All five jobs passed in [38bb26f CI](https://github.com/MaisySen/Mnet/actions/runs/43790701519), including the real-Chrome fixture and three complete kernel fixtures with 116/127/145 later loss-profile drops. This is bounded enrollment name correctness, not a fifteen-device running VPN or capacity claim.

## Mesh address allocator bounds (verified source)

New device allocation stays inside usable `100.64.0.0/10` host addresses, excludes the prefix network/broadcast address and wraps a stale, negative or excessive saved cursor without moving existing devices. It skips addresses already used in that network and fails if the bounded pool is exhausted rather than overflowing outside the mesh prefix. Tests cover extreme cursors, a small isolated chooser's full-pool behavior, wrap/collision skipping, persistence/reload and exact failed-write rollback. Small-pool exhaustion tests do not prove millions of enrolled or connected devices. All five jobs passed in [3bc3dca CI](https://github.com/MaisySen/Mnet/actions/runs/43792404527), including the real-Chrome fixture and three complete kernel fixtures with 173/132/154 later loss-profile drops. Existing saved addresses are not migrated or repaired by this change.

## Fail-closed persisted-state shape (verified source)

An existing empty/non-object state file, explicit null required map or null network/node/enrollment-key record now refuses startup with a generic diagnostic instead of behaving like empty state or reaching a later panic. Rejection does not rewrite or delete the original file. Older object-format files with omitted fields still use initialized defaults; tests confirm network creation, enrollment, saved credentials and reload work without inferring identity. This is a narrow shape check, not full semantic validation, corruption repair or durable-host recovery. Tests verify rejection, unchanged file bytes and no record identifiers in the diagnostic. All five jobs passed in [c129350 CI](https://github.com/MaisySen/Mnet/actions/runs/43793287906), including three complete kernel fixtures with 136/146/121 later loss-profile drops. Missing files still start a new empty store, so operators must distinguish a missing ephemeral volume from a verified recovery.

## Private control-state file boundary (verified source)

Control startup now rejects a symlink/non-regular state file before reading it and restricts an existing regular file through the platform-private-file helper. Saves reject a linked/non-regular destination and apply that helper to the unpredictable temporary file before writing secret bytes. Unlike the daemon's dedicated-directory workflow, control does not tighten an arbitrary shared parent folder. Local tests cover existing permissive files, unchanged shared-parent modes, linked read/write refusal, untouched outside targets and failed-write state rollback. All five jobs passed in [da2ab34 CI](https://github.com/MaisySen/Mnet/actions/runs/43794111765), including native Windows/macOS private-file/shape regressions and three full kernel fixtures with 138/145/152 later loss-profile drops. This is not race-free defense against a malicious local administrator swapping path components; trusted private directory placement and OS access control remain necessary.

### Audit log file

The audit log is `<state file>.audit.jsonl`, one JSON event per line. It
names devices, networks and client addresses, so it gets the state file's
protection: a log the server creates is private from its first byte, and an
existing log (an older build, a restore, an outside rotation tool) is
tightened to owner-only at startup and again before each event. A link or
anything else that is not a regular file at that path stops startup; if one
appears while the server runs, the event is not written and the reason goes
to standard error. To keep the log elsewhere, place the state file there or
copy the log, rather than linking it. The Unix mode checks run locally; the
Windows DACL test for this file compiles here and has not run on Windows.

The log no longer grows without bound. When the next event would take it
past `-audit-max-bytes` (default 10 MiB), the log is renamed to
`<state file>.audit.jsonl.1`, replacing the previous file of that name, and
a new private log is started. So at most about twice the limit is kept.
`-audit-max-bytes 0` turns rotation off; a negative value stops startup. A
single event larger than the limit is still written. The rotated file gets
the same checks as the log: if something that is not a regular file sits at
the `.1` path, startup is refused, and while running the rotation is skipped
and the event is still written. Refused joins are unauthenticated and are
logged, which is why a limit is the default.

## Direct Windows control-state DACL assertion (verified native source)

A Windows-specific control regression starts with an Everyone-readable state file, opens it, checks that inheritance is disabled and grants are limited to its owner, LocalSystem and local administrators, then repeats the check after two actual atomic store replacements and reload. It also verifies the shared parent's security descriptor is unchanged and temporary files are gone. All five jobs passed in [bd9dcf7 CI](https://github.com/MaisySen/Mnet/actions/runs/43794863230), including execution of this assertion on native Windows and three complete kernel fixtures with 126/141/129 later loss-profile drops. This checks descriptors and owner access, not an actual second-user access attempt or malicious-administrator resistance.

## Reject broken saved device identities (verified source)

Daemon state loading rejects non-object files, malformed/half key pairs, mismatched private/public keys and saved control credentials without a key pair. EnsureKey also validates existing in-memory material before deciding whether first-run generation is allowed. It never silently replaces those broken identities. Valid saved pairs reload without regeneration/rewrite, while metadata-only legacy state can still generate its first pair. Tests check unchanged rejected file bytes, in-memory refusal without writing, generated-pair reload and metadata compatibility. All five jobs passed in [841d3a6 CI](https://github.com/MaisySen/Mnet/actions/runs/43795711303), including native Windows/macOS identity assertions and three full kernel fixtures with 146/140/144 later loss-profile drops. This does not repair corruption, rotate an identity or prove physical reboot recovery.

## Daemon failed-save rollback (verified source)

If the first identity save fails, EnsureKey now removes the unpublished in-memory pair so a retry cannot mistake it for a durable identity and skip saving. A successful retry is reloaded and checked against the generated pair. Routing-setting save failure also restores the previous live exit/routes/selection exactly, leaving the saved file intact; a later valid change persists correctly. All five jobs passed in [ba15a1d CI](https://github.com/MaisySen/Mnet/actions/runs/43796613946), including native Windows/macOS rollback regressions and three full kernel fixtures with 162/155/150 later loss-profile drops. These changes do not enable exit routing or repair/migrate existing identities.

## Startup configuration save rollback (verified source)

Up and mobile Prepare now restore the prior server/network/device-name settings if initial validation or saving the replacement configuration fails. A failed call cannot leave a different unsaved destination in memory for a later retry. A successfully saved first key pair is kept; this change does not discard a durable identity. Local race tests exercise both entry points with an existing pair and a failing destination, checking prior live configuration, unchanged disk bytes/keys and Down status. All five jobs passed in [086e99c CI](https://github.com/MaisySen/Mnet/actions/runs/43797515391), including native Windows/macOS startup rollback regressions and three full kernel fixtures with 140/123/128 later loss-profile drops. Enrollment that has already changed remote control state is outside this narrow rollback boundary.

## Account HTTP flow

New source adds separate account endpoints, not an admin-session or device-token shortcut. The service landing page links to the member view at `/account/` separately from the operator dashboard; it explains that login neither enrolls a device nor grants membership. All five jobs passed in [302e0a6 CI](https://github.com/MaisySen/Mnet/actions/runs/43826840257), including real-Chrome entry navigation:


1. On the configured origin, POST JSON `{"network_id":"exact-network-id"}` (exactly this one case-sensitive field; duplicate/alternate-case selectors are rejected in new source) to `/account/api/login`. OIDC must already be configured. The response supplies `authorization_url`; open it in the same browser, retaining the private login cookie. Unknown networks are not distinguished at start.
2. Register `/account/oidc/callback` as an additional redirect URI with the existing provider before using the flow. The callback validates state, originating browser proof, provider/nonce and explicit network membership. Approval provenance alone is not membership. Operator membership setup remains separate.
3. The callback sets a private account cookie and redirects to `/account/`, the private member page. `/account/api/devices` returns a JSON list of only that principal's approved/unexpired devices. New source also returns `network_id` from the same authorized session and shows it in the member page, not from the login form or request query. It is cleared with private rows on denial/sign-out. Query parameters cannot select another principal/network. Every read rechecks membership. POST JSON to `/account/api/logout` to revoke the current account session.

Login/logout require same-origin browser headers and JSON; methods are fixed. Cookies are HttpOnly, SameSite=Lax, scoped to `/account/`, Secure on HTTPS. Responses use no-store/no-referrer. Pending logins are capped at 1,024 for ten minutes; account sessions at 1,024 for eight hours. Sessions are process-local and disappear on restart. Provider replacement invalidates old sessions. New source also permanently discards all account sessions and pending account logins when a provider is changed/disabled, so restoring the old provider cannot revive them. This does not create membership, approve/enroll devices, revoke mesh traffic when membership is removed, or offer owner/admin roles. New source provides the `/account/` member page: enter the exact network ID, continue through the configured provider, then inspect only your approved/unexpired devices or sign out. It has no device-management or enrollment controls. These are new-source endpoints, not a live deployment/configuration change. Do not put account cookies or login URLs in shared logs.

Account callback failures now offer a generic return-to-sign-in page. Start again in the same browser, then ask the operator to check membership/provider setup if refused again. Failure does not claim to log out an older session; use Sign out on the account page when needed. The rejection status remains non-success and private callback parameters are not echoed.

## Operator membership inspection

New source supports GET `/admin/api/memberships?network_id=EXACT_ID` with a valid operator/admin session. Exactly one case-sensitive query field is accepted; duplicates, unknown/alternate-case fields and malformed query encoding reject rather than selecting a partial/first value. It lists explicit issuer/subject grants for only that network in sorted order; it does not infer grants from approval/email. Unknown/missing networks fail. The response is private no-store principal data, not suitable for member/device routes or shared logs. Account cookies and node tokens are not operator authentication. Guarded POST grant/revoke still requires an explicit allow decision and same-origin JSON; listing does not change any grant or mesh traffic. The dashboard now has a read-only Account membership grants section: choose a network and Inspect grants. Changing networks/signing out clears the private rows; delayed results cannot repaint a different selection or a signed-out view. New source adds a confirmed Remove membership button for a row already loaded from that exact network. It shows issuer/subject and warns that account queries, not VPN connections, are affected. Cancellation leaves the grant intact. The page rereads the actual list after a successful removal; an uncertain response says to inspect again rather than claiming success. New source adds an explicit grant form: select the network, enter the exact issuer/subject from trusted identity-provider records, acknowledge checking that principal and review the full target before confirming. Never infer subject from email/name/device approval. This gives read-only account-summary access, not operator privileges, enrollment or VPN connectivity. Cancellation writes nothing; success reloads grants, and an uncertain response requires inspection before retry. All five jobs passed in [618d602 CI](https://github.com/MaisySen/Mnet/actions/runs/43841705310), including actual dashboard Chrome. All five jobs passed in [52e2c38 CI](https://github.com/MaisySen/Mnet/actions/runs/43823084397), including actual-Chrome removal/cancellation/uncertain-response recovery. Browser tests use actual operator HTTP grants and reads, plus held responses; the HTML-like subject is rendered as text. All five jobs passed in [e25b70d CI](https://github.com/MaisySen/Mnet/actions/runs/43819448319), including real-Chrome inspection, Windows/macOS operator credential-separation tests and three full kernel regressions with 163/127/153 later loss-profile drops. This is disposable fixture evidence, not live account management.

The inspection UI also validates every returned row against the selected network and required non-empty issuer/subject strings. Failed/invalid reads clear old rows and offer a generic retry message rather than transport details. A local browser extension tests failure/retry, malformed responses and reverse completion of two reads of the same network. Those edge responses are browser-local fixtures, not live service behavior; all five jobs passed in [c834830 CI](https://github.com/MaisySen/Mnet/actions/runs/43820460941).

Removal uncertainty includes a committed POST whose response is lost. Inspect grants again to establish current server state before another write. New local browser coverage deliberately commits the real disposable removal then drops only its response, checks the uncertain message, and confirms a new actual GET shows no grant. Stale row callbacks and a selection invalidated during confirmation cannot send a removal. All five jobs passed in [3fd47cf CI](https://github.com/MaisySen/Mnet/actions/runs/43824315289), including this actual-Chrome fixture and three complete kernel regressions with 138/156/161 later loss-profile drops.

### Android startup configuration boundary (new source)

The VPN worker checks saved server/network before creating a node and refuses legacy nonempty exit-node settings, since exit routing is unsupported. Clear the saved exit-node field and reconnect for mesh-only access. The source no longer adds a default internet route. A refused Android VPN establish enters common cleanup. Local JVM policy and Android34 resource/Java compilation pass; actual runtime/always-on/reboot behavior remains unverified. Android always-on startup should be system-managed, not an added boot receiver; see [startup scope and source references](product-scope.md). This is newer source, not in the published APK.

### Android VPN log privacy (new source)

General VPN logs use fixed lifecycle/failure messages; detailed status JSON, configuration and exception text stay in the private app status flow rather than logcat. Source checks and Android34 Java compilation pass; actual runtime log capture remains unverified. This does not audit other Android service logs or shipped test APKs.

### Android worker ownership (new source)

A canceled worker retains its process-wide startup ticket until it exits. A second connect while it unwinds is refused with a retry-after-exit message rather than sharing the identity concurrently. This is source/JVM-tested behavior, not physical reconnect verification; a stronger cross-language cancellation boundary is still needed for stop just before a blocking Go call. Android JVM config/log policies passed all-five [d4ba818 CI](https://github.com/MaisySen/Mnet/actions/runs/43876328009).

### Permanent mobile disposal (new source)

Use Node.Close when disposing a canceled Android worker; it permanently rejects later startup on that object. Stop/Down remain reusable for callers that intentionally restart the same node. A new node object is required after Close. Android source now uses Close in stop/final cleanup. Fresh arm64 Go binding/full Java compile and repeated local cancellation tests pass; native cancellation passed in [3932c31 CI](https://github.com/MaisySen/Mnet/actions/runs/43880900442); physical Android runtime remains unverified. No new APK/AAB published.

### Pending tunnel ownership (new source)

SetTUN now owns at most one unconsumed injected tunnel. Call Down before replacing it; nil and silent replacement are refused. Down/Close close a pending tunnel even when Up has not consumed it, and device creation transfers that ownership to WireGuard. A rejected SetTUN leaves the offered tunnel owned by its caller. Local repeated race tests/full suite pass; all five jobs passed in [7ddee3f CI](https://github.com/MaisySen/Mnet/actions/runs/43883114265), including ten native macOS/Windows repetitions and kernel loss runs159/139/125.

### Android API-level compatibility (verified JVM/source policy)

Notification channels are used only on API26+; API24/25 use the legacy low-priority builder. Both private status receivers require the Mnet signature permission; API33+ also requests non-exported registration. JVM fakes/source checks and a fresh arm64 AAR/full Java/resource/min-api24 dex build pass locally. These checks do not establish actual Android-version startup, VPN, session or boot support. No new APK/AAB published.

### Screen capture termination (verified JVM/source policy)

Session-host source registers projection onStop before creating a virtual display. Android stop/lock or setup failure ends hosting, clears retained frames, disables input and releases capture/foreground state. Duplicate starts are refused and projection hosting is non-sticky; start hosting again for fresh Android consent after termination. Local callback-helper fake tests/source checks and Java/min-api24 dex compilation pass; actual Android capture/stop/lock and Go teardown remain unverified. The shipped APK is unchanged.

### Mobile session-host owner (verified native loopback)

StopSessionHost affects only the calling node's current host. Node Stop/Close stop that owned host too; Close refuses a later host. Pending accepted connections are closed during stop, and late consent/old cleanup cannot take over a replacement. An already blocked application consent callback returns on its application's schedule; the transport is closed immediately. Local loopback/race and fresh arm64 AAR/Java/dex checks pass, native ownership checks passed in [5647bf6 CI](https://github.com/MaisySen/Mnet/actions/runs/43890650925). This does not verify the Android framework/consent/capture teardown.

### Refusing a viewer (verified native loopback)

Refusing a viewer or receiving a malformed peer handshake should close that connection without ending hosting. Local loopback regression now covers refused/malformed/approved sequence on one listener; native extension pending. There is not yet a handshake deadline for a connected silent peer. Framework/physical Android behavior is unverified; published APK unchanged.

### Mobile hello timeout (verified native loopback)

Accepted mobile-host connections get15 seconds for their hello and then70 seconds for consent/reply transport I/O. The active-session deadline is cleared after approval. Timeout closes the peer, not the listener. The Android consent prompt waits 30 seconds, the same time the viewer waits before it says "No answer from Sam." (60 seconds until the device fixes of 16 December 2026); arbitrary blocked callbacks cannot be forcibly interrupted. Local short-deadline loopback/race tests pass, native extension pending. Public-internet load and physical Android are unverified.

### Mobile viewer stop (verified native in-memory transport)

Node Stop/Close now close their pending and active viewer transports. Close refuses future viewer publication. TCP dial remains bounded by its existing10-second timeout; after connect the reply window is70 seconds, cleared on acceptance. Failure closes the transport. Local in-memory transport/race tests and fresh Android arm64 build checks pass; native viewer extension and actual Android Activity/reconnect lifecycle remain unverified. Published APK unchanged.

### Leaving the Android viewer (new source)

Activity source now closes its current viewer and permanently invalidates the attempt on destruction. Late connection results are closed, stale callbacks ignored and reconnect timers deduplicated. An in-flight connect can wait for the Go handshake deadline before returning; Activity destruction alone does not interrupt that call. Local JVM/source/Java/dex checks pass; Android runtime and physical reconnect remain unverified. Published APK unchanged.

### Session consent request identity (new source)

Each Android host prompt now carries its own request ID. Allow/refuse/cancel affects only that pending request; stale dialogs cannot answer a newer peer and stopped workers cannot clear its prompt. No dialog response still refuses, now after 30 seconds (it was 60). Explicit auto-accept behavior is unchanged. JVM/source/Java/dex checks pass locally; real Android dialogs and physical consent/capture remain unverified. Published APK unchanged.

### Auto-accept is per hosting run (new source)

The switch configures the next hosting start only, and resets after the capture-consent result. Default is false and stop clears the run's setting. Changing the switch does not revoke auto-accept for a running host: stop hosting, then start again with the desired setting. Source/Java/dex checks pass; actual Android label/layout, recreation and consent runtime remain unverified. Published APK unchanged.

### Selected Android framework check

Run both `sh scripts/test-android-framework.sh` and `sh scripts/test-android-framework.sh vpn` with JDK17, Python3 and Maven. Current fresh suites total136cases:88selected service/activity and48VPN lifecycle/worker cases, with Go/system-mode/accessibility fakes and no manifest. New accessibility disclosure coverage awaits CI. This is not an emulator/device, live VPN, valid capture, permission-enforcement or UI proof. See [harness limits](../android/framework-tests/README.md).

### Capture frame temporary storage (new source)

Capture source now protects image acquisition/close and explicitly recycles temporary encoding Bitmaps. Unsupported row layouts/short frames are dropped rather than published. Simulated encode dimensions/error tests and Java/dex checks pass; actual ImageReader/native-memory pressure/color/orientation and physical capture remain unverified. Published APK unchanged.

### Capture row buffers (new source)

Encoding copies only visible RGBA row bytes, without requiring final-row padding or changing the plane buffer cursor. Synthetic direct-buffer tests pass omitted padding/nonzero offsets; physical ImageReader/color/crop/orientation is unverified. Published APK unchanged.

### Android viewer taps (new source)

A completed stationary single-finger tap now emits one host click, not one on down plus another on up. Canceled/multitouch/drag/letterbox gestures are suppressed. Drag/scroll forwarding is not implemented by this change. JVM/source/build checks pass; physical remote-control gesture behavior remains unverified. Published APK unchanged.

### Viewer event simulation

The framework test script also exercises actual ViewerActivity touch dispatch on simulated API24/25/26/33 with a fake Go viewer. API34 Activity creation is excluded for the documented simulation class mismatch. This is not an emulator/device, UI pixel, JNI or real accessibility-input test. Total49 cases passed904a1af CI; the frame-boundary follow-up below is local only.

## Viewer frame input boundaries (2420ae9 all-five CI verified)

The viewer no longer assumes a fictional1x1 frame before receiving screen content. It suppresses input until a decoded frame gives valid dimensions. A frame-size change cancels a pending tap so it cannot release in a different coordinate system. Disconnect clears frame dimensions, displayed content and pending tap before retrying.

Expanded Activity regressions failed on each of simulated API24/25/26/33 before the initial-frame fix, then failed separately on the resize check before its fix. All49 cases pass in all-five [2420ae9 CI](https://github.com/MaisySen/Mnet/actions/runs/43922014681), including synthetic JPEG frame delivery through the actual callback, resize cancellation and disconnect clearing. Full Android34 Java/min-api24 dex compilation passes against current-Go arm64 bindings. These are simulated events and synthetic frames with fake Go transport, not actual capture pixels, physical input, JNI or emulator/device proof. API34 Activity simulation remains excluded as documented. No new APK/AAB, release or live deployment.

## Host capture/display geometry input refusal (a1b761c all-five CI verified)

The Android host now refuses input when frame dimensions are uninitialized or the current display width, height or rotation differs from capture setup. A detected geometry change latches remote input off and logs a notice to restart hosting. It does not dynamically resize/restart capture or claim rotation support. Fresh capture setup resets the latch in source; a real projection restart is still unverified.

Two added service tests across simulated API24/25/26/33/34 use reflected capture state and an explicit fake accessibility sink. Initial-dimension and display-width mismatch assertions each failed before the guard. The fixed tests cover width/height/rotation refusal and the refusal latch.59 framework cases pass in all-five [a1b761c CI](https://github.com/MaisySen/Mnet/actions/runs/43924405581) (55 service/helper,4 Activity); API34 Activity exclusion remains. Full Android34 resources/Java and min-api24 dex compile against current-Go arm64 bindings. No physical display rotation, injected gesture, real projection or JNI executes, and no actual Android UI pixels were inspected. Published APK/AAB and live service are unchanged.

## Android host pointer validation (fa9ec75 all-five CI verified)

The host now checks pointer payloads before forwarding to the accessibility endpoint: only completed click and fixed scroll actions with integer, finite, nonnegative coordinates inside the capture frame are accepted. Missing x/y remain zero for Go omitempty compatibility. Malformed JSON, non-pointer input, string/null/fractional/out-of-frame coordinates and unsupported down/up/move are refused. The accessibility source no longer converts down/up into separate clicks and also checks scale/coordinate finiteness. Older senders relying on that incorrect behavior must send completed clicks instead; held-pointer forwarding is still unsupported.

One added service test across simulated API24/25/26/33/34 failed before validation, then passed its invalid/valid payload assertions after the fix.64 framework cases pass in all-five [fa9ec75 CI](https://github.com/MaisySen/Mnet/actions/runs/43926681146) (60 service/helper,4 Activity), with a fake accessibility sink. Full Android34 resource/Java/min-api24 dex compilation passes against current-Go arm64 bindings. The real accessibility-service changes have source/build checks only, not gesture runtime or physical input proof. API34 Activity simulation remains excluded. No release artifacts or deployment changed.

## Go viewer invalid-frame and tile bounds (3ef11c8 all-five CI verified)

The Go viewer rejects undecodable full JPEGs and clears its old composition base. A failed delta also clears the base; subsequent deltas wait for a valid keyframe rather than mixing stale state. Tile rectangles must be positive, inside the base using overflow-safe comparisons and exactly match JPEG header dimensions before decoding/painting. This prevents unbounded rectangle loops and silent clipping/mismatched tile dimensions. It is not a general image-memory cap or a full untrusted-codec audit.

New stale-keyframe and invalid-tile regressions failed before fixing. Recovery, malformed-delta, nil-base, out-of-bounds/overflow and header/rectangle mismatch tests pass. Targeted race checks passed30 repeats; fresh session/mobile and full-repository race tests pass. All-five [3ef11c8 CI](https://github.com/MaisySen/Mnet/actions/runs/43929346383) passes. Three pre-existing transport tests had placeholder image bytes, now replaced with real synthetic JPEGs; the TCP case retains120000-byte payloads using trailing padding to test segmentation. These are local Go tests, not physical screen capture or GUI pixels. No fresh Android bindings, APK/AAB, release or live deployment were produced for this change; prior Java/dex checks apply only to their named earlier source.

## Recorder invalid-chain and close cleanup (3b959e2 all-five CI verified)

Session recording now clears the composition base after an empty/invalid keyframe or failed delta, matching the viewer's wait-for-valid-keyframe recovery. Close releases retained frame pixels, and late frame callbacks return without decoding or changing recorder state. Frame/close ownership remains under the recorder mutex.

Before-fix tests reproduced stale-base/delta recording and retained pixels after close. All recorder tests, including concurrent close/frame callbacks and valid-keyframe recovery, pass30 race-enabled repetitions. A fresh full-repository race test run also passes, and all-five [3b959e2 CI](https://github.com/MaisySen/Mnet/actions/runs/43931473995) is green. This is Go file/codec/concurrency evidence, not actual device recording or playback UI proof. No new Android bindings, APK/AAB, published release or live deployment.

## Current-source Android build refresh (3b959e2 source)

A fresh Android arm64 AAR from current Go3b959e2 source built with minimum API24. SHA256: `23cd2ba5860558715aa65cea64e0e951013dad65985d5aff30c6ae8b870b81c1`. Full Android34 resources/application Java and min-api24 dex compile against those bindings. The selected framework simulation reran64 cases successfully; the harness guide is consolidated into current coverage, explicit replacements and known gaps rather than stale pending extensions.

This supersedes the earlier current-binding build gap for3ef11c8/3b959e2. It is arm64 build evidence only, not all-ABI packaging, JNI execution, install/boot, valid projection, real input, actual Android UI pixels or device/emulator proof. The64 simulation cases still use fake Go/VPN/accessibility endpoints and synthetic frames. No APK/AAB was signed or published and the existing release/live deployment is unchanged.

## JPEG pixel-allocation policy (48fcffc all-five CI verified)

Go viewers and recorders check JPEG headers before full-image decoding. Each dimension must be positive and at most8192, and their product must be at most16,777,216 pixels. The division-based check avoids integer overflow.4K3840x2160 fits;8K7680x4320 does not. Tile headers and the composition base use the same dimension policy. An oversized keyframe is rejected and invalidates its old delta chain.

A tiny JPEG fixture with rewritten65535x65535 header dimensions tests refusal without allocating that pixel image. Boundary/overflow tests, viewer/recorder rejection and existing recovery tests pass30 race-enabled repetitions. A fresh full-repository race run and all-five [48fcffc CI](https://github.com/MaisySen/Mnet/actions/runs/43937696893) pass. This bounds a decoded image's pixel dimensions, not codec CPU, all decoder overhead, concurrent sessions or aggregate heap; compositing/callbacks can keep multiple images. No current-source Android binding rebuild, APK/AAB publication, device/capture/UI/JNI proof or live deployment for this change.

## Aggregate delta tile work (13fa2e2 retry verified)

A delta is limited to4096 tiles and at most the base frame's pixel count summed across all tile rectangles, before pixel decoding or composition. Regular nonoverlapping64x64 updates fit the budget; repeated overlapping rectangles that exceed one frame's work are refused. This adds a per-delta count/pixel-work limit to the existing individual geometry/JPEG checks, not a general CPU or total memory guarantee.

The aggregate-overlap regression failed before the guard. Tests accept exact four-quadrant coverage and reject excess aggregate pixels or tile count. Targeted frame/recorder/composition race checks pass30 repeats; a fresh full-repository race run passes. [13fa2e2 CI attempt2](https://github.com/MaisySen/Mnet/actions/runs/43939827797) passed after the first dependency-download failure. Synthetic Go codec data only, not physical capture/UI/JNI proof. No current-source Android AAR, release APK/AAB or live deployment produced for this change.

## Four-ABI current-source Android binding build (b581b89 source)

Fresh current-source Go bindings built at minimum Android API24 for armeabi-v7a, arm64-v8a, x86 and x86_64. Archive inspection confirms all four native libraries; ELF inspection confirms their architecture classes. AAR SHA256: `0b5b52659366e345d338d9db2916f057e3b93fdc8fcbc878fefa0cd25a5f60a8`. Full Android34 resources/application Java and min-api24 dex compile against the new bindings.

This closes the binding-build gap after the JPEG/delta work changes and extends earlier arm64-only compilation. It is not installation, linker/loading on Android, JNI execution, hardware capture/input, UI pixels, boot or package-store validation. No APK/AAB signed or published and no live service change. Maven cache save is confirmed by b581b89 CI; cache restore needs a later run.

## Session truncated-write error detection (4bce9b8 all-five CI verified)

Session framing now returns io.ErrShortWrite if a writer reports fewer header or payload bytes without an error. It does not claim success or continue with a payload after an incomplete header; existing transport errors remain unchanged. The mux's existing write-error path closes the session. This protects framing at its io.Writer boundary, including custom adapters that violate the usual short-write error contract; it is not automatic retry or a reproduced kernel TCP failure.

A short-header regression failed before the fix. Header/payload truncation and transport-error preservation tests pass100 race-enabled repetitions; fresh full-repository race tests pass. All-five [4bce9b8 CI](https://github.com/MaisySen/Mnet/actions/runs/43946082516) passes. Synthetic writer evidence only, no live network/device/runtime claim. No new bindings, release APK/AAB or deployment. Separately, [905a401 all-five CI](https://github.com/MaisySen/Mnet/actions/runs/43944038163) confirms Maven cache restoration and64 passing framework cases.

## CLI session handshake deadline (4f93413 all-five CI verified)

CLI session connect/reconnect and file-send now allow70 seconds for hello/host consent after TCP connects, rather than waiting indefinitely for a silent host. The existing TCP connect limit remains10 seconds. A successful handshake clears its deadline before active use; a failure closes the connection through Dial ownership. Expiry can terminate a delayed consent response and requires another attempt; it does not change authorization policy.

Short-budget silent-host and successful deadline-clear net.Pipe tests pass30 race repetitions. Fresh full-repository race tests pass. These use an accelerated fixture timeout, not an elapsed70-second real host/device test. All-five [4f93413 CI](https://github.com/MaisySen/Mnet/actions/runs/43950358961) passes. No mobile source, bindings, release artifacts or live deployment changed.

## Headless desktop host hello budget (d55f4d3 all-five CI verified)

The desktop session host bounds accepted-socket hello/reply I/O to15 seconds, then clears the deadline before starting capture. A silent peer no longer occupies the serial accept/hello loop indefinitely. Headless authorization remains immediate and unchanged; mobile's separate consent allowance is unchanged. This is a deadline, not a per-peer admission/connection-rate limit.

An accelerated40ms real OS-loopback test accepts a silent connection, verifies timeout, accepts a subsequent approved viewer and measures a successful keepalive round trip after the original handshake deadline.30 race repetitions and a fresh full-repository race run pass. No physical host, public-internet timing,15-second elapsed run, capture/input or device proof. All-five [d55f4d3 CI](https://github.com/MaisySen/Mnet/actions/runs/43952410300) passes. No bindings, release artifacts or live deployment changed.

## File receiver idle cleanup (5ff8e90 all-five CI verified)

Incoming file reception now allows60 seconds between data/FIN frames by default. A silent incomplete stream returns, closes/removes its private temporary file and releases its stream entry without closing unrelated session channels. FileReceiver.IdleTimeout can select a different positive budget; nonpositive uses the default. Active progress restarts the per-receive wait, so this is not a total-transfer deadline or resumable-transfer feature. A sender paused past the budget must retry the file.

A short40ms net.Pipe test sends a partial file, waits for idle cleanup and checks empty destination directory, stream release and a still-open mux. Idle/safe-file/reset tests pass30 race repetitions; a fresh full-repository race run passes. All-five [5ff8e90 CI](https://github.com/MaisySen/Mnet/actions/runs/43954473611) passes. No elapsed60-second real network test, device/runtime, new bindings, release APK/AAB or live deployment proof.

## File idle budget requires byte progress (061eecb all-five CI verified)

Only a successfully written nonempty data chunk restarts the incoming file idle budget. Empty data or unrelated frame types cannot retain a partial file indefinitely. A FIN still completes an empty offered file. Real chunk progress can continue beyond one budget duration, so this remains an idle timeout, not a total-transfer cap.

The empty-frame regression failed before fixing. Empty-frame refusal, partial cleanup and a progressing transfer lasting longer than its configured budget pass20 race repetitions, followed by fresh full-repository race tests. All-five [061eecb CI](https://github.com/MaisySen/Mnet/actions/runs/43956537225) passes. Accelerated net.Pipe fixtures only, not60-second real-network/device evidence. No new bindings, release artifacts or live deployment.

## Idle transfer stream-reset notification (new source, CI pending)

An incoming file idle expiry now sends a reset on that stream before releasing its local state. The sender sees ErrStreamReset instead of waiting for a later ACK timeout. Peer resets and mux closure do not trigger a reset echo. The reset uses the existing bounded outbound queue; delivery is not guaranteed when the connection is broken or blocked, and this does not add transport cancellation of already queued chunks.

A sender-notification regression failed before the change. Idle/reset/progress tests pass20 race repetitions, followed by fresh full-repository race tests. They also check partial cleanup, stream release and a still-open unrelated mux. These are accelerated net.Pipe fixtures, not60-second real-network or device proof. No fresh bindings, release artifacts or deployment.


### Recording destination collisions

New source requires an unused recording path. Existing files and final symlinks are refused without overwriting their bytes or permissions. The daemon's timestamp-based naming can collide if the same viewer starts twice within one second; recording then reports unavailable while hosting continues. Choose a private, trusted recording directory. This final-path check does not secure attacker-controlled parent directories, guarantee disk space or repair a failed recording. Source/local tests only at this checkpoint; published downloads have not changed.


### Recording output errors

New source stops recording after an output error and keeps any partial file for inspection. The first error remains available from Close; the daemon logs recording incomplete when the hosted session ends, followed by its existing recorded-frame count. Hosting continues. This is not an immediate warning, automatic retry, file repair or durability guarantee. Do not infer a complete recording from the presence of a file or a nonzero frame count. Published downloads have not changed.


### Android always-on and worker recovery

On API29+ new source omits managed notification disconnect, disables connected main-screen disconnect and ignores stale disconnect requests. Use Android Settings to change the system-owned connection. The app changes no always-on/lockdown settings. API24-28 detection remains open. Status refresh updates the UI, without a verified immediate Settings-toggle timing guarantee.

Selected worker failure/cancellation/ownership and disconnect/revoke branches now run in framework simulation with fake Go/system mode and placeholder resources. Both suites total136passes. These do not prove actual Settings/notification pixels, interface/JNI, physical reconnect or reboot. A previous worker must exit before another can start; retry after cleanup if the app reports it is still stopping. Current published downloads are unchanged. [032dbc2 CI](https://github.com/MaisySen/Mnet/actions/runs/44005635066) passed all five jobs before the new accessibility disclosure coverage.
