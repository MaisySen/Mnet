# Mnet

A private network for your team's devices, with remote screen viewing. Mnet is the device companion of Multies.

**Mnet for Multies.** On Android, a person in a Multies workspace chooses **Continue with Multies**, allows the phone on the Multies page in the browser, and is connected. They can also scan the QR code that **Add a device** shows on the Multies Devices page. The phone joins its workspace's private network and lists the other devices of that workspace by person, with their names. A teammate's phone screen can be viewed while they share it and once they allow it there, and control is asked for separately. When someone is removed from the workspace in Multies, their devices lose access within about a minute. Nobody types a server address, a network name or a key. How it works and how to run it: [joining through Multies](docs/operations.md#joining-through-multies), [state held by Multies](docs/operations.md#state-held-by-multies) and the [release runbook](docs/RELEASE-MULTIES.md).

**Invite links** remain for computers and for networks outside Multies. Whoever runs such a network clicks **Add a device** on the Mnet dashboard and gets an invite link and a QR code. The other device opens the link, confirms once, and is connected. The manual controls still exist under **Advanced** for the people who want them.

**What is not there yet.** Mnet for Multies passed a test that runs the real Multies server, the real Mnet control server and the app's engine together on one computer, and the app ran on Android emulators; it has not yet run on the live Multies and the hosted control server, or on a real phone against them. Sign-in through Multies exists only in the Android app: the Windows, macOS and Linux programs and the iOS source join with an invite, and sharing or viewing a screen on a computer is a command, not an app (see [Remote sessions](#remote-sessions)). iPhones can view and control, not share. The hosted control server runs on free hosting that sleeps when idle and shares its monthly hours with another free service, so the first connection after a quiet spell waits up to about a minute. All builds are test builds.

**Test builds only. Do not use Mnet for sensitive traffic or important file transfers yet.** It is not complete, independently audited, or a demonstrated replacement for Tailscale or a production remote-desktop service.

## Three distinct tools in development

The current product direction separates Mnet private networking, Remote Desktop screen viewing/control, and Synergy-like Shared Desk keyboard/mouse sharing. Current source includes distinct engineering paths for all three, not one consent switch. See the [three-tool map](docs/three-tools.md) for what is implemented, what remains and why network membership or view approval does not grant raw input. Multies now decides who may join a workspace's network (Android only); viewing and control still use Mnet's own per-session approval, and the installed desktop experience remains unfinished.

## Start here

- [Documentation index](docs/README.md): guides, design, evidence and history.
- [Consumer scope and release gates](docs/product-scope.md): intended journey versus current capability.
- [Project status](docs/STATUS.md): source versus published builds, verified checks and open work.
- [Latest published test build](https://github.com/MaisySen/Mnet/releases/tag/v0.8.2-test.1): update the CLI and daemon together.
- [Operations](docs/operations.md): configuration, credentials, enrollment and security limits.
- [Releasing Mnet for Multies](docs/RELEASE-MULTIES.md): the order of the server and app steps, how to check each and how to undo it.

## Components

| Component | Purpose |
| --- | --- |
| `mnet-control` | Node registry, invite links, approvals, enrollment keys, enrollment through Multies and its checks, maps, OIDC, admin dashboard and encrypted-packet relay. Its registry can be a state file or a sealed copy kept in Multies. |
| `mnetd` | WireGuard device, endpoint discovery, direct/relay selection, Magic DNS and optional session host on Linux. |
| `mnet` | Local authenticated daemon controls, session CLI, the screen host for Windows and the viewer in the browser. |
| `mobile`, `android`, `ios` | Shared Go engine (including sign-in through Multies), Android app and iOS source integration. Platform readiness differs. |

The control-plane operator sees device identities, addresses, endpoints and topology, and for devices that joined through Multies the person's name and workspace. Teammates in the same workspace see each other's device names and names. With its registry kept in Multies, Multies stores a copy sealed with a key it does not hold. A hosting operator can also observe that metadata. The relay sees encrypted WireGuard packets and traffic metadata, not their plaintext. Sessions may use the relay too. A compromised endpoint or control plane is outside a promise of absolute privacy.

## Build and try locally (engineering only)

Use the Go version pinned in [go.mod](go.mod), currently Go 1.26.12. Linux needs `iproute2` and access to `/dev/net/tun`; macOS needs a supported utun interface; Windows needs `wintun.dll` beside the daemon. Interface setup requires root or the appropriate administrative capabilities. Native build/CI does not imply every platform's VPN setup has passed.

```sh
go build -o mnet-control ./cmd/mnet-control
go build -o mnetd ./cmd/mnetd
go build -o mnet ./cmd/mnet

# Loopback-only test control plane. A password is generated if unset.
./mnet-control -listen 127.0.0.1:8080 -base-url http://127.0.0.1:8080
```

Then add this computer to a network:

1. Open the dashboard at `http://127.0.0.1:8080/admin` and sign in. On first run it asks for a network name, already filled in as `home`.
2. Click **Add a device**. The dashboard shows an invite link and a QR code. The link works once, for 24 hours.
3. Start the daemon and hand it the link:

```sh
sudo ./mnetd -state /var/lib/mnet-test
# In another elevated terminal. Keep the double quotes around the link.
sudo ./mnet --state /var/lib/mnet-test up "INVITE-LINK"
```

`mnet up` prints `Connected to home as NAME (ADDRESS)` when the join worked, and says why when it did not. If the server cannot be reached it keeps trying in the background and says so (exit status 75). The device then shows under **Devices** on the dashboard. For each further device, click **Add another device** and open the new link there: on a phone the invite page has an **Open in Mnet** button, on a computer it shows the same one-line command.

For multiple machines, use a reachable control-plane URL behind HTTPS, not loopback; invite links are refused over plain HTTP anywhere else. See [operations](docs/operations.md#invite-links). An invite link is a secret until it has been used. Use a dedicated private state directory consistently for both CLI and daemon. The older flags (`mnet up --server URL --network NAME [--auth-key KEY]`) and dashboard approval of a device that joined without an invite still work.

Addresses come from `100.64.0.0/10`. This range can conflict with an existing VPN or carrier network; check your environment. Desktop Magic DNS uses a mesh-IP listener and requires resolver configuration. Mobile source uses a routed userspace DNS endpoint instead; Android default-network reliability is still a release blocker. See [status](docs/STATUS.md).

## Remote sessions

To see and use another device's screen in this computer's browser:

```sh
mnet --state /path/to/viewer-state session web host-name
```

To share a Windows computer's screen, run this in an ordinary window of the person who is signed in. It asks there before anyone sees the screen, and again before anyone uses the mouse and keyboard:

```powershell
mnet --state C:\MnetState session host
```

Both are explained in [operations](docs/operations.md#sharing-a-windows-computer), with the steps to try them and how to get smooth video with ffmpeg. No real phone or second computer has used them yet.

To share a Linux computer that nobody sits at, start one daemon with hosting enabled, rather than a second daemon sharing its state:

```sh
sudo ./mnetd -state /var/lib/mnet-test -session-host -session-auto-accept -session-allow laptop,phone
# After joining the host and viewer to the mesh:
./mnet --state /path/to/viewer-state session connect host-name
./mnet --state /path/to/viewer-state session send host-name ./test-file.zip
```

The headless host requires explicit auto-accept; the optional allowlist narrows verified peers. Viewer identity is checked against its source mesh address. Those legacy commands remain engineering paths. Separate attended Linux X11 `session view` and `session point` entries now open actual native windows, with host-local view approval and a separate pointer-only request in the latter. They are not a full installed cross-platform desktop app. See the [native viewer](docs/desktop-native-viewer.md) and [pointer entry](docs/desktop-pointer-viewer.md). Where a person sits at the Linux computer, use the [attended host](docs/desktop-attended-host.md) instead. See [session protocol and policies](docs/session-layer.md) and [reliability evidence](docs/session-reliability.md). Physical capture/input and mobile tests remain incomplete.

## Routing, authorization and expiry

Enrollment, approval, OIDC admission policy, network maps and pair-level ACLs are implemented. ACLs are not application-port rules. Known expiry timestamps are enforced locally in newer source; unseen offline admin revocations cannot be learned until reconnection. See [status](docs/STATUS.md) for what is actually shipped.

A subnet a device offers reaches other devices only after the owner approves it on the dashboard; after an upgrade, routes stored earlier start unapproved. With SSO on, a network can narrow who may sign in to add a device. A device leaves a network by itself with `mnet leave`, or **Settings**, then **Sign out** in the Android app, and can then join another.

The daemon rejects exit-node selection and advertisement before enrollment or interface creation. Managed Linux supports a bounded RFC1918 IPv4 subnet-routing path. Kernel fixtures exercise separate-LAN TCP, route withdrawal and preservation of unrelated routes. Other platforms and full-tunnel internet routing remain unsupported. [Operations](docs/operations.md#exit-nodes-and-subnet-routes) tracks the limits.

## Validation

```sh
sh scripts/verify.sh                # everything this machine can run, with PASS/FAIL/SKIPPED per step
sh scripts/local-gates.sh           # the Go core alone: race tests, builds, vet, scans, fuzzing and mesh stress
sh scripts/session-validation.sh    # isolated X11 userspace proof, not a physical desktop
```

`verify.sh` ends with `RESULT: PASS` only when nothing failed and nothing was skipped. The [verification workflow](docs/workflow.md) gives the whole audit, failing test, fix, local verify, hosted CI, device acceptance and release path, and what each stage does not prove.

Native Windows/macOS CI covers private state, local API, expiry and loopback sessions. Windows also has a disposable SCM lifecycle check. Linux CI uses actual kernel TUN interfaces and OS TCP with controlled loss, including a direct-path check with the control/relay process stopped. [Native validation](docs/native-platform-validation.md) defines exactly what these checks prove and what remains untested. [Scale measurements](docs/scale-testing.md) are synthetic engineering measurements, not supported fleet capacity.

## Repository layout

- `cmd/`: control server, daemon and CLI.
- `internal/`: engine, WireGuard transport, control, relay, DNS, local API, private storage and sessions.
- `internal/proofnet/`: attributed proof-only userspace network adapter, not the desktop/mobile OS TCP stack.
- `mobile/`, `android/`, `ios/`: mobile bindings and platform sources.
- `scripts/`: build and disposable validation fixtures.
- `docs/`: maintained guides, status, measurement evidence and historical release notes.

Mnet is provided by Fintex Australia Pty Ltd (ABN 60 688 406 108), New South Wales, Australia. Contact: contact@fintex.au.
