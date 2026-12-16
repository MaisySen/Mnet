# Mnet for iOS

Mesh VPN client for iPhone and iPad: the same Go node engine as every
other platform, wrapped in a NetworkExtension packet tunnel.

## What is here

- `MnetApp.swift`, `Pages.swift`, `Style.swift`: Welcome, the VPN explanation, Home, the device sheet and Settings.
- `Mesh.swift`: the one owner of joining, the VPN profile and the status.
  **Continue with Multies** uses Apple's sign-in sheet; an `mnet://multies/add`
  link (a Multies QR code) and an `mnet://invite` link each ask first.
- `Viewer.swift`: viewing another device's screen, with a request for control.
- `Team.swift`: the device list and the sentences, with the rules of the Android app.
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

## Status

Not released. Joining needs a Multies release and a control server that accept
the `ios` platform. Not yet tested on an iPhone: the VPN, joining, viewing, the
extension's memory use and reconnecting. Showing the iPhone's own screen to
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

`ios/project.yml` is the XcodeGen spec; its paths are relative to `ios/`. The [unsigned simulator linked-build check](../docs/ios-unsigned-linked-build.md) validates packaging without signing.

## Release

Start the `iOS TestFlight` workflow by hand:

- `check_only`: lists what App Store Connect holds for Mnet. Builds nothing.
- neither box: builds, signs and checks the app. Uploads nothing.
- `upload`: the same, then sends the build to TestFlight. Give a new build number.

The archive is built unsigned and Apple's cloud signing signs the export, so a run does not add a development certificate to the account.

App Store Connect asks the account holder about encryption for each build, on purpose: the answer is a declaration about export rules. Mnet uses WireGuard encryption of its own, so it is not exempt by using only Apple's.
