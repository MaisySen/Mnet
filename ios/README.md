# Mnet for iOS

Mesh VPN client for iPhone and iPad: the same Go node engine as every
other platform, wrapped in a NetworkExtension packet tunnel.

## What is here

- `MnetApp.swift`, `Pages.swift`, `Style.swift`: Welcome, the VPN explanation, Home, the device sheet and Settings.
- `Mesh.swift`: the one owner of joining, the VPN profile and the status.
  **Continue with Multies** uses Apple's sign-in sheet; an `mnet://multies/add`
  link (a Multies QR code) and an `mnet://invite` link each ask first.
- `Viewer.swift`: viewing another device's screen, with a request for control.
  `ViewerFlow.swift` holds its stages without a screen: leaving the app, coming
  back to the same session with the host's ticket, and End as the only goodbye.
  A phone's screen comes as H.264 video: `VideoRenderer.swift` decodes it in
  hardware through `AVSampleBufferDisplayLayer` and asks the host for a fresh
  keyframe when the picture is lost; `H264Stream.swift` turns the engine's
  Annex-B units into the layer's form (`ios-tests/H264StreamTest.swift`).
  While control is allowed, a phone that takes live touch is driven from its
  picture: `ControlOverlay.swift` hands each finger over and holds the
  keyboard's field, and `TouchForwarder.swift` maps the fingers through the
  picture as shown, paces them and builds what is sent, with the Android
  viewer's rules (`ios-tests/TouchForwarderTest.swift`). Zoom keeps the
  fingers on this iPhone to pinch and move the picture; the phone's Back,
  Home, Recents and Notifications and the keyboard show when it takes them.
  A phone that says nothing of its inputs gets taps, as before.
- `Team.swift`, `Access.swift`: the device list and the sentences, with the
  rules of the Android app and the permissions of the workspace.
- `SharingView.swift`, `SharingStore.swift`, `SharingPages.swift`: this
  iPhone's page (who can see it, its name), what my other devices allow it,
  notices and history.
- `Invite.swift`: the invite rules, a Swift copy of
  `internal/invite/invite.go` with the same test cases
  (`ios-tests/InviteTest.swift`; `scripts/test-ios-invite.py` fails if a
  Go case is missing).
- `PacketTunnelProvider.swift`: the `NEPacketTunnelProvider` extension, which
  runs the Go engine.
- `build-go.sh`: builds `Mnet.xcframework` with gomobile.

## How the two parts share the work

The app and the extension have separate private folders, and no app group.

- **Joining happens in the app**, where a problem can be shown. The joined
  identity goes to the extension in the start request (`mobile/handover.go`),
  which keeps its own copy so iOS can start it after a restart. Neither copy is
  backed up.
- **Pictures are received in the app**, because iOS ends an extension that uses
  about 50 MB. The app's connections to other devices go through the tunnel, and
  the extension tells it who is on the network (`mobile/meshviewer.go`).
- **Sharing is asked for by the app** (`mobile/sharing.go`, `Sharing` without an
  engine), on its own folder, straight to the control server, not through the
  tunnel. The extension's engine keeps its own Always allow list and report
  queue in its own folder. The two never write the same file, and the
  extension gains nothing that grows with use. An iPhone can only ever be
  seen, so its Always allow list is empty, and a grant lowered in the app has
  nothing to block in the extension: the extension lets nobody in at all.

## Permissions on an iPhone

- **Home** lists my devices, then what others shared with me, by person, with
  what this iPhone may do with each. A device it may do nothing with is never
  listed; one it may only see has no View button.
- **This iPhone** (tap it on Home): who can see it, Share with someone and Stop
  sharing (See is the only level, and the page says why), its name and, if
  there ever is one, its history. Taking access away works offline.
- **One of my other devices**: what it allows this iPhone, and that it is
  changed on that device or in Multies. A device never changes another
  device's sharing.
- **Viewing a device that opens without asking**: Face ID, Touch ID or the
  passcode first. Only a confirmation from the last 60 seconds, on a clock that
  counts on while the phone sleeps, is sent as `userVerified`. Cancel asks the
  other side, as for any device.
- **Leaving the app while viewing** does not end the session. The picture is
  covered as soon as Mnet is not the active app. In the background Mnet tells
  the other side it is away and holds the connection for as long as iOS
  allows. On return it carries on, or comes back with the host's ticket within
  ten minutes, showing the last picture dimmed with "Coming back…" and End.
  Only "The session ended." stops it, with Ask again; any other error keeps the
  ticket and tries again quietly. When this iPhone itself learns that it may no
  longer view the device, or that the device is gone, it says "The session
  ended." at once. Nothing asks by itself.
- **Notices**: a new device on the account ("It was me", "It wasn't me") and a
  device opened without asking.
- **An older server** answers "Not available yet. Try again later." on these
  pages; my own devices can still be viewed.

## Status

Not released. Joining needs a Multies release and a control server that accept
the `ios` platform. Not yet tested on an iPhone: the VPN, joining, viewing, the
extension's memory use and reconnecting. The permission pages, Face ID before
viewing and coming back to a session after leaving the app have not been
compiled or run on a Mac or an iPhone yet. Showing the iPhone's own screen to
others is not built; it needs a broadcast extension. Nothing can control an
iPhone, because iOS does not allow it.

The app is native, so a change reaches people as a new build, not as an
over-the-air update.

## Build

On a Mac with Xcode installed:

```sh
# Use the x/mobile revision pinned in the project module, not an unreviewed latest.
go install golang.org/x/mobile/cmd/gomobile
go install golang.org/x/mobile/cmd/gobind
gomobile init
sh ios/build-go.sh
```

`ios/project.yml` is the XcodeGen spec; its paths are relative to `ios/`.

The workflow also takes pictures of every page and state in a simulator, light
and dark, and Home and this iPhone's page at the largest accessibility text
size (`build/pages`). A debug build started with `-mnet-preview <page>` shows
one page with sample data from `Pictures.swift`, which exists only in debug
builds; it asks the engine, Multies and the network nothing. Each picture is
taken once the page says it is on the screen, and the step fails for a blank
one (`scripts/check-iphone-pictures.swift`). The [unsigned simulator linked-build check](../docs/ios-unsigned-linked-build.md) validates packaging without signing.

## Release

Start the `iOS TestFlight` workflow by hand:

- `check_only`: lists what App Store Connect holds for Mnet. Builds nothing.
- neither box: builds, signs and checks the app. Uploads nothing.
- `upload`: the same, then sends the build to TestFlight. Give a new build number.

The archive is built unsigned and Apple's cloud signing signs the export, so a run does not add a development certificate to the account.

App Store Connect asks the account holder about encryption for each build, on purpose: the answer is a declaration about export rules. Mnet uses WireGuard encryption of its own, so it is not exempt by using only Apple's.
