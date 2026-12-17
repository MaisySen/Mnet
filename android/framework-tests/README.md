# Selected Android framework simulation

## Device permissions checkpoint, 18 December 2026

This section is current where it disagrees with the ones below. The selected suite runs 865 cases (3 skipped, as before) and the VPN suite 270; the plain-JVM policy tests add three files.

- `PermissionsUnitsTest` reads the engine's device view (anything missing, malformed or unknown gives nothing), the words for grants, notices and history, what each Home row shows and may do, and the line under View screen.
- `PermissionsPagesTest` runs Home, this phone's page and the Always allow page against a fake `mobile.Sharing`: see-only devices are never openable, nothing shared says so, opening without asking and turning Always allow on or back on need a confirmation first, a phone without a screen lock says so, notices are marked seen, a new device can be removed, and an older server says "Not available yet. Try again later."
- `PermissionsHostTest` covers `StartSharing`, a session that opened without asking, Stop as `EndActiveSession(true)` with sharing kept for Always allow, control that Always allow covers, and a viewer who is away.
- `WorkspaceAutoAcceptTest` keeps view-only auto-accept out of workspace networks: at start, in a running service after joining one, and from a choice the page saved.
- `ViewerResumeTest` covers the verified flag at each dial, leaving the app, coming back with a ticket, a refusal with Ask again, the host's 10 minutes, and a page made again.
- `mobile.Sharing`, `SharingCallbacks` and the new `Node`, `SessionConnect` and `SessionViewer` calls are fakes that record what the pages ask. `UserCheck.fake` stands in for Android's confirmation screen: a test decides whether the person confirmed.
- `HostScreenTest` keeps the sharing phone's screen on only for a viewer let in without asking or one who came back, and lets go when they go away, leave or lose access, on Stop, when Android stops sharing and when the service ends, also after an away report it cannot read; a question with the screen off turns it on for a moment with a lock screen notice that answers nothing; a screen that is off is shown to the viewer as a notice instead of black. `HostingActivityTest` adds Start sharing and the Accessibility card that says when it is on.
- `android/tests` adds `ScreenKeeperTest` (holding, renewing and letting go of the screen, and the Always allow words for each Android version as measured), `AlwaysUntilTest` (when Always allow ends, the 90 day limit, daylight saving, the words) and `VerifiedTest` (60 seconds, only for the dial that asked).

## Mnet for Multies checkpoint, 15 December 2026

This section is current where it disagrees with the ones below. The selected suite now runs 681 cases and the VPN suite 258, all passing locally on JDK 17 with Robolectric 4.18.

- `MainActivityTest` keeps the invite tests; the invite field now opens from Welcome's "Have an invite link?", and the join details wait in memory instead of in the manual form.
- `MultiesFlowTest` covers Welcome, the fallback to the invite when Multies sign-in is off, the sign-in answer (good, wrong state, declined, replayed and malformed links that never reach the Go side), the "Add this phone to a Multies workspace?" question, every row of the plan's states table, the paused and busy answers, Home grouping and order, search above eight devices, the device sheet, the absence of a Connect button, starting by itself, and the notification question at the first Share my screen.
- `SettingsActivityTest` holds the manual setup, technical details, device dialog, privacy notice and leave tests, moved from the home page with the same behaviour, plus the off switch and Sign out.
- `ViewerRequestTest` covers "Asking Sam…" with Cancel, a decline, no answer in 30 seconds and the slim bar.
- `MultiesUnitsTest` covers the link rules, list order, last seen wording, the dark and light palettes and the reconnect after an app update.
- `Pages` holds helpers the page tests share.

`mobile.Mobile` gains fake Multies calls that tests program and record. The Go side itself is tested in `mobile/multies_test.go` against a fake control server.

## Current UI layout checkpoint

The November19 home/setup/sharing implementation adds `AppUi` screen furniture, required setup guidance, peer-address validation and service-owned hosting state. Fresh local functional suites pass168 selected cases plus78VPN cases. These suites still do not validate app resources or pixels. A separate [packaged-resource native-raster layout suite](../../docs/android-ui-layouts.md) renders the actual implemented Views/resources and covers compact/enlarged-text scroll reachability and the fixed Stop/End footers, viewer control states and chat. Its pixels remain simulated Android layout evidence, not phone/emulator/JNI/consent acceptance. Older counts and results below are historical checkpoints.

## Run

Run `sh scripts/test-android-framework.sh` and `sh scripts/test-android-framework.sh vpn` with JDK17, Python3, Maven and network access to Maven Central/Google Maven. `MVN` can name the Maven executable; `MNET_MAVEN_REPO` selects the dependency cache. The script copies current production sources into a fresh temporary project, resolves pinned dependencies, runs tests and removes the temporary project.

CI caches Maven dependencies using the framework POM as its dependency key, reducing repeated downloads. A cache does not skip compilation/tests, change pinned versions or make a network failure a pass.

The harness uses Robolectric4.18. Its AAR extraction is limited to pinned AndroidX monitor1.8.0 and espresso-idling-resource3.7.0 classes jars. It does not change application builds or release outputs.

## Current coverage

136 cases pass in two fresh local suites (88 selected service/activity +48 VPN service). The new accessibility disclosure coverage awaits CI. All five jobs passed in [b09858d CI](https://github.com/MaisySen/Mnet/actions/runs/44003438085) before this follow-up.

| Actual application source | Simulated API levels | Cases | Checks |
| --- | --- | --- | --- |
| HostSessionService, SessionConsent, ProjectionGuard, VpnPlatform, CaptureEncoder |24,25,26,33,34|60 (12 per API)|Notification/channel construction, receiver registration, nonsticky restart/stop, missing-consent cleanup, blocking consent cancellation/exact-answer isolation, instance-local auto-accept/reset, synthetic RGBA-to-JPEG row bounds, host input geometry refusal and pointer validation|
| ViewerActivity, ViewerGate, ViewerTap |24,25,26,33|4 (one per API)|Actual asynchronous connection publication, simulated down/up/cancel/drag dispatch, synthetic JPEG callback, no input before a decoded frame, resize cancellation, disconnect clearing and destruction|
| HostingActivity |24,25,26,33|12 (three per API)|Actual button opens a separate accessibility disclosure; Agree alone opens Settings, decline/cancel do not, hosting button remains enabled|
| MainActivity |24,25,26,33|12 (three per API)|Managed up/joining/waiting disables disconnect and explains Settings, stale handler calls cannot send stop, mode refresh restores manual stop, down keeps Connect available|
| MnetVpnService, VpnAlwaysOn, VpnPlatform |24,25,26,29,33,34|48 (eight per API)|Manual/managed disconnect and revoke, no-node request, preflight/preparation failure and retry, blocked worker stop/ownership/next-run recovery, system revoke/destruction during preparation and cross-instance gate isolation|

The separate `vpn` mode replaces the fake VPN endpoint with actual application source, while system mode is shadowed and Go/resource values remain fake. It now starts the actual worker for preflight/preparation failure and controlled blocked-preparation cancellation. It does not establish a real VPN interface or execute Go JNI, real Settings transitions or pixels. Removing both always-on service/notification conditions fails six cases; restored source passes24.

Service tests use reflection to set capture/running state rather than start a valid projection. The geometry-refusal latch resets in actual capture setup according to source checks; that restart path is not executed here. Pointer checks preserve omitted-zero coordinates and reject malformed/unsupported/out-of-frame values.

## Explicit replacements

`mobile.Node`, `SessionViewer`, `MnetVpnService.currentNode()` and the accessibility endpoint are test fakes. No Go JNI, real VPN or injected accessibility gesture executes. Viewer frame bytes are synthetic JPEGs, not device screen content. Encoder inputs are synthetic RGBA buffers, not an actual ImageReader. MainActivity and HostingActivity use placeholder resource IDs mapped to Android strings, a fake HostingActivity, direct status-receiver invocation and a fake VPN endpoint. No app string/layout/pixel or system always-on query is validated by its tests. Both removal of disabled-state wiring and independent removal of stale-click rejection fail four cases, while restored code passes.

The manifest is disabled, so receiver registration execution is not proof of signature-permission enforcement.

## Known gaps

- API34 Activity creation reports a missing VirtualDeviceManager listener class in Robolectric4.18. Activity tests explicitly omit API34; service/encoder tests retain it.
- No valid projection, real consent dialog, physical display rotation, actual Android UI pixels, device/emulator, reboot or physical network runs.
- Real accessibility finite checks and removal of down/up-as-click have source/build checks only, not runtime dispatch proof.
- Synthetic JPEG decoding confirms code paths and dimensions, not device color, orientation, heap pressure or playback appearance.
- Simulated API coverage does not declare complete application support for those OS versions.

## Build evidence is separate

At `d0afcb6`, a fresh local current-Go Android AAR built with minimum API24 for armeabi-v7a, arm64-v8a, x86 and x86_64. Full Android34 resource generation/application Java and min-api24 dex compilation against that AAR passed. These build checks do not execute JNI or validate a signed APK, installation or device behavior. A signed local0.8.3-dev/code15 APK was later built from b09858d application source plus its version bump, with the same current shared Go bindings. Package/signature/archive/alignment checks passed and restricted owner-requested delivery completed with matching downloaded SHA256. There is no new public release. Installation and phone runtime checks remain open.


Worker fixtures inject a factory-controlled Go fake. Missing saved config refuses before node creation; preparation errors close/reset ownership and allow another attempt. A latched prepare lets an active duplicate start, stop and refused replacement occur in deterministic order; cancellation prevents tunnel start, then worker exit releases ownership for the next attempt. Latches release in finally and worker completion is bounded while pumping the simulated main looper. A first harness run that blocked that looper timed out and was not counted; corrected fresh36-case run passed. These fixtures do not test cancellation at every native call or promise real-phone recovery.


New revoke/destruction fixtures hold the real worker in fake Go preparation, cancel through the actual lifecycle callback, and confirm the process-wide gate rejects a different service instance until the old worker exits. No canceled tunnel start occurs; afterward that other instance can start and recover. Six simulated API levels add12cases. Removing only onRevoke cleanup causes12failures; restored source passes48VPN +76existing cases with no failures/errors/skips. This still uses fake Go/system mode and does not execute real Android revocation, process death or native cancellation.


HostingActivity now uses actual production source instead of a fake in this harness. Button-click tests verify separate disclosure wording and agree/decline/cancel navigation on four simulated API levels. Reverting the button to direct Settings produces12failures. The first affirmative-click harness omitted main-loop draining and failed4cases; corrected fresh88normal+48VPN pass. A local, uncommitted native-graphics preview rendered the actual dialog for visual inspection; this is simulated layout, not physical Android settings/permission or phone-pixel proof. This source fix does not claim to remove Play Protect's installation block.

## Projection-result ownership follow-up,19November

The selected suite now passes200 cases locally. Eight added cases execute the actual hosting Activity callback on API24/25/26/33 and first failed against old source for unrequested/late projection service starts. Pending state is supplied explicitly, not obtained from real OS consent. The new guard consumes one pending result and ignores duplicate/late/unrequested success. See [bounded evidence](../../docs/android-projection-result-ownership.md); this does not clear installed native projection/lifecycle gates.


## Disabled document-output helper

The selected-source list now compiles DocumentExport, which has no production caller. Its52 cases use a registered in-process fake ContentProvider and narrow output faults on APIs24/25/26/33. They cover Java descriptor ownership, exact-byte local completion, open/write/close failure and cancellation, including late returns. Robolectric's createPipe is a temporary-file simulation, not actual pipe/provider acceptance. The JDK17 fixture opens java.io to the test JVM for Robolectric's descriptor interceptor. No app module permissions or runtime reflection policy is changed. See [scope and ownership sources](../../docs/android-document-export-preparation.md).


## Disabled document-selection Activity

The selected suite now includes60 cases executing DocumentSaveActivity lifecycle/Intent/result methods across APIs24/25/26/33, bringing the current selected total to312. The Activity is absent from the manifest and has no app/service/Go launcher. Actual source checks guard that disabled state before every suite. Cases cover one-instance exact-request routing, expiry, recreation, identical offers, duplicate attachment/results and lifetime-owned output cleanup. Temporary-grant enforcement, actual picker/process/provider behavior and user-facing timeout/recovery remain untested. See [routing design, source evidence and limits](../../docs/android-document-selection-ownership.md).
