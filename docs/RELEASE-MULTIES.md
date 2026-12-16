# Releasing Mnet for Multies

Written 16 December 2026 for the first release of Mnet for Multies: the control server with joining through Multies and its registry kept in Multies, and the Android app version 17 (0.10.0-dev). This page names settings, never their values. Keep values in the owner's secret store and in the hosts' secret settings only, never in a ticket, a chat or this repository.

Do the steps in this order. Each leaves a working service on its own, so the release can stop after any step.

1. Multies.
2. The two secrets on the control host.
3. The control server's new package and command line.
4. The trusted-proxy check on its first start.
5. The Android app.

**Why this order.** The control server with `-state-store multies` reads its registry from Multies before it serves anything else. Started before Multies has its state and service routes, it stays loading and answers 503 to every device. The secrets must be on the host before the command line that needs them, or the server prints one sentence and exits. The app's Continue with Multies works only once both servers are ready; before that it says "Can't reach Multies right now" or offers the invite instead.

## 1. Multies

Follow the "Release" section of `docs/mnet-enrollment.md` in the Multies repository: migrations first, then its two settings, then its code, staging before production. Its two settings are `MNET_SERVICE_SECRET`, a new random value of at least 32 characters that the control host gets in step 2 as well, and `MNET_CONTROL_URL`, the control server's https address. Multies needs its device-list switch `MNET_DEVICE_BRIDGE` on as before.

**Check.** The checks in that section: no migration left to apply, the release number on the version page, the service check route answering 401 (not 404) without the secret, and a signed-in member's configuration answering `mnetEnroll: true` with Devices in the menu. Until step 3, Multies shows the workspace's devices without their online state and new joins are refused by the control server, which does not offer them yet. That is expected.

**Undo.** Before step 3: delete Multies' two settings as that section describes. Its service routes then answer 404, Devices and Add a device disappear, and no device can join. Its new tables stay and do no harm. A full code rollback follows Multies' own rollback runbook.

After step 3 the control server keeps its registry in Multies through those same service routes, so never delete them first: undo step 3, then this step. With the routes gone, the control server could not save any change, and after its next sleep or restart it would stay loading and answer 503 to every device, those joined with an invite included.

## 2. The two secrets on the control host

Add two secret environment settings to the control server's host:

- `MNET_MULTIES_SECRET`: the same value as Multies' `MNET_SERVICE_SECRET` from step 1. At least 16 characters, no spaces; use the 32 or more of step 1.
- `MNET_STATE_KEY`: a new value of 32 random bytes written as base64url without padding (43 characters). Create it with the command in [operations](operations.md#state-held-by-multies) on a computer you trust, and keep a copy in the owner's secret store before anything else. Without it the registry kept in Multies cannot be read, ever. It is never sent to Multies and is not derived from the service secret.

The server that is running reads its settings only when it starts, so adding them changes nothing yet. Do not set `MNET_STATE_INIT_FORCE` or `MNET_STATE_ACCEPT_GENERATION`; they are for recovery only.

**Check.** The host lists both names among its secret settings. Nothing prints their values. `MNET_ADMIN_PASSWORD` is still there.

**Undo.** Remove the two settings, but only after step 3 has been undone; a server started with `-state-store multies` needs both. Removing `MNET_STATE_KEY` while a registry is stored in Multies makes that registry unreadable unless the copy in the secret store survives.

## 3. The control server's new package and command line

Build and deploy the control server from the release commit, the same way as the current hosted service (one Docker instance on free hosting). Its command line gains the settings below. Their meaning, defaults and limits are in [operations](operations.md): [joining through Multies](operations.md#joining-through-multies), [state held by Multies](operations.md#state-held-by-multies) and [reverse proxies](operations.md#reverse-proxies-and-admission-limits).

```
mnet-control \
  -listen <the port the host gives> \
  -base-url <the control server's https address> \
  -data <a path on the host's temporary disk>/control.json \
  -default-network <the network created when no state exists> \
  -multies-url <Multies' https address> \
  -state-store multies \
  -state-scope <a name for this deployment's state, for example the host name> \
  -trusted-proxies <the address ranges the host's proxy connects from>
```

`MNET_ADMIN_PASSWORD`, `MNET_MULTIES_SECRET` and `MNET_STATE_KEY` come from the host's secret settings, never from the command line. Each flag also has an environment form (`MNET_MULTIES_URL`, `MNET_STATE_STORE`, `MNET_STATE_SCOPE`, `MNET_TRUSTED_PROXIES`); use one form per setting. Keep `-state-scope` fixed from now on: a new scope starts an empty registry and every device would have to join again.

What happens on the first start: Multies holds no state yet, so the server imports the `-data` file if one exists, or starts empty and creates `-default-network`, and stores that in Multies as generation 1 before it serves. On this host the file does not survive a deploy, so devices that joined the old hosted network with an invite join again with a new invite, as they already must after every restart of the free host.

**Check.**

- The start log shows `state: kept in Multies at ...` and `multies: ON, devices can join through ...`, and no line printing a secret.
- `GET /healthz` answers `ok` with the header `X-Mnet-State: ready` within about a minute. `loading` that does not change means Multies does not answer its state route or the key does not match; the log says which.
- `GET /api/multies/config` answers `"enabled": true` and the Multies address.
- Signed in to the dashboard, `/admin/api/metrics` shows `state_store` `multies`, `state_mode` `ready`, `state_generation` 1 or more and `multies_enabled` true.
- In Multies, Add a device on the Devices page shows a QR code, and the Devices page shows online states.
- The host sleeps after 15 minutes without requests; Multies wakes it when someone starts adding a device. `awake_hours_this_month` in the metrics shows how much of the free monthly hours it uses.

**Undo.** Redeploy the previous package with its previous command line (the state file on the host's temporary disk). The server then holds no registry from Multies. Devices that joined through Multies are unknown to it: their app says "This phone was removed" and offers Join again, which works again only once this step is redone. Devices that joined with an invite join again with a new invite, as after any restart of the free host. The registry stays in Multies, untouched; deploying this step again later with the same scope and the same key loads it. There is no way back that keeps the Multies devices connected, because only this server can read their registry. Undo step 1 only after this.

## 4. The trusted-proxy check on the first start

Behind the host's proxy every request seems to come from the proxy unless `-trusted-proxies` names the ranges it connects from. Then all devices share the limits kept per client address: 8 open enrollments at once and 10 calls a minute to Multies' exchange and redeem routes, so a few people joining from different places at the same time can be told to try again in a minute.

**Check.** Sign in to the dashboard once from a computer whose public address you know. With the registry in Multies every audit event is also one JSON line in the host's log. Find the `admin_login` event of that sign-in: its `ip` must be your computer's public address. If it is an address of the host's own network, the trusted ranges are missing or wrong.

**Fix.** Take the proxy's ranges from the host's documentation. The `ip` seen above is one address inside them. Set `-trusted-proxies` to those ranges, never `0.0.0.0/0` or `::/0`, deploy again and repeat the check.

**Undo.** Remove `-trusted-proxies`. Requests are then counted by the proxy's address again; nothing else changes.

## 5. The Android app

1. On the release commit, check that `server_default` in `android/app/src/main/res/values/strings.xml` is the hosted control server's address from step 3, and that `AndroidManifest.xml` says version code 17 and version name 0.10.0-dev. Dropping `-dev` from the name is a code change to make, and test, before this step, not during it.
2. Build the signed bundle with `android/build-aab.sh`, with `MNET_RELEASE_KEYSTORE` and `MNET_RELEASE_PASS_FILE` naming the upload key and its password file outside the repository. Without them the script signs with the debug key, which is not the upload key Play expects.
3. Publish the updated privacy policy (`docs/index.html`, dated 16 December 2026) before the release reaches testers.
4. In Play Console, upload the bundle to the internal track, enter the release notes from [the store text](PLAY-LISTING.md), and change the forms listed in [Google Play readiness](google-play-readiness.md#version-17-play-console-answers): store listing, data safety, app access (with a review invite and a review Multies account created for it, entered only in Play Console), the VPN and Accessibility declarations.

**Check.** On a test phone, install version 17 from the internal track, then:

- Continue with Multies opens the Multies page; after Allow the app shows "Connected · WORKSPACE", and the phone appears on the Multies Devices page with its name.
- A QR code from Add a device in Multies, opened with the phone's camera, joins the same way after its question.
- A second device of the workspace shows on Home under its person's name; View screen asks that person, and the picture appears after Allow.
- Removing the phone in Multies makes the app say "This phone was removed from WORKSPACE." within about a minute.
- Settings, then Sign out removes the phone from the Multies Devices page.

**Undo.** Play never installs a lower version code over a higher one. To withdraw version 17, release version 18 built from the previous source with its version code raised to 18, or remove the testers from the internal track. Phones that joined through Multies keep their access until step 1 or 3 is undone.

## After the release

Record the release in [status](STATUS.md) and [releases](RELEASES.md): the commits deployed, the generation and scope (not the key), the time of each step and the result of each check.
