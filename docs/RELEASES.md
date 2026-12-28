# Releases

## 0.13.1, build 23 on Android: Always allow says why, a pause after a no

In preparation, not released.

- Always allow shows that it is working, and says what stopped it.
- A viewer that was not allowed waits before it can ask a phone again: 5 seconds, doubling to 5 minutes, as on computers. A yes ends that.

## 0.13.0, build 22 on Android: app updates

In preparation, not released.

- The apps say when a newer version is ready. On Android, Update downloads and installs it; on an iPhone it opens TestFlight. An Android app from Google Play is updated by Google Play and shows no card.
- The control server needs this release and a folder with the newest apps (**App updates** in [operations](operations.md#state-held-by-multies)).

## 0.12.0, build 21 on Android: video, full control, direct connections, computers

Merged as #15 to #19 and #21 to #23. The control server moved to https://mnet.multies.si on 25 December 2026; apps before this version stay at the old address until they are updated.

- A shared Android phone sends its screen as H.264 video that follows the link, and lag no longer builds up. Older apps keep getting pictures.
- Control of an Android phone is live touch with several fingers, Back, Home, Recents and the notification shade, and typing on Android 13 or later.
- An Always allow with Control from before is View until its owner allows control again at the phone.
- Devices on different networks try a direct connection: IPv6, tries at the same moment from both sides, and a port opened on the home router. This needs the control server of this release as well.
- Windows and Linux computers share their screen from the command line, and a browser can be the viewer. This is not part of the phone apps and is not offered yet.
- Release order: the privacy policy at https://multies.si/mnet/privacy, the control server, then the apps.

## 0.11.0, build 20 (Android and iPhone): device permissions, coming back to a session, Portal logo

18 December 2026. Merged as #10.

- Each device decides who may see, view or control it, and for how long. Always allow opens a device without anyone there; it is turned on only at that device, after a fingerprint, face or PIN check. The control server pairs workspace devices only when one may view the other, and each device checks again itself.
- Leaving the viewing app for up to 10 minutes keeps the session; only End, or Stop at the other device, ends it.
- Android keeps the screen on while a viewer let in by Always allow watches. From Android 15 (December 2024 update) Android ends screen sharing when the phone locks.
- The Portal logo and icons on both phones, the web pages and the Play graphics.
- iPhone builds use the newest Xcode (27.3 for build 20) and refuse an upload with an older SDK.
- Security: three independent review rounds of the server and engine; the last found nothing that lets anyone in without a grant.
- iPhone build 19 could close the viewer at once; build 20 opens it only after the device card has closed.
- Needs Multies with device permissions (multies #128) live before this control server.

## 69cc original hosted checkpoint accounted, installed removal refused

Original69cc5605a454af23d9d645b06183556c336ee224 CI failed only session-validation: https://github.com/MaisySen/Mnet/actions/runs/44801276238 . Its final installed-prefix removal encountered a same-user process whose executable could not be inspected and refused before deleting anything. The exact hosted process/cause is unknown. Diagnostics: https://github.com/MaisySen/Mnet/actions/runs/44801276238/artifacts/14661578012 . The final device-window step was skipped. No rerun or relaxed safety check counts as repair of that original attempt.

The actual original session logs passed the font prerequisite correction, native home routes, both-size complete home-pointer journeys, silent15second first-screen terminal cleanup, and equal/mixed generated Shared Desk run/native cleanup. Other four original jobs passed. Go Chrome157.0.8103.78/Node22.23.5 passed84screen checks; unchanged10second frame/STUN fuzz gates passed331481/622694executions. macOS passed14checker fixtures normal/optimized and unsigned arm64 simulator app/extension linking, not launch/sign/device/entitlement acceptance. Pages all3jobs passed https://github.com/MaisySen/Mnet/actions/runs/44801274472 and all13intended markdown/PNG resources exactly matched69cc before newer publication. No automatic native workflow dispatched.

An independent failing-first local uninspectable process reproduces the removal refusal. The corrected source uses Linux kernel text-busy guards on the two exact installed executable inodes instead of scanning unrelated processes. Actual acceptance checks running CLI/daemon refusal, guards preventing later exec, unchanged bytes, unrelated uninspectable-process survival and final unchanged removal. This correction needs its own original hosted checkpoint. Earlier4b3/c988/9a62/blank-canvas/447c/0838/c96dfailures and held daemon/release/Multies boundaries remain separate.

## 4b3 original hosted checkpoint accounted, home font prerequisite failed

Original4b3c6e5cae6463a72c38d8b15eb63d5ee104e5a7 general CI failed session-validation at the first new home launch: https://github.com/MaisySen/Mnet/actions/runs/44790918679 . The app explicitly refused because its readable core fonts were unavailable. Home routing, pointer-from-home and silent first-screen steps therefore did not complete in this original run; later Desk steps were skipped. Failed diagnostics were retained: https://github.com/MaisySen/Mnet/actions/runs/44790918679/artifacts/14656712754 . This is a concrete prerequisite failure, separate from the unknown earlier blank canvases and Chrome startup failures. No rerun or relaxed UI requirement is counted as repair of that original attempt.

The four other original jobs passed. Go Chrome157.0.8103.78/Node22.23.5 passed84screen checks, first response under5seconds; unchanged10second frame/STUN gates passed271074/434560executions. This does not repair originalc988/9a62. Actual macOS logs passed14checker fixtures normal/optimized and unsigned arm64 simulator app/extension linking, not launch/sign/device/entitlement acceptance. Original Pages passed all3jobs: https://github.com/MaisySen/Mnet/actions/runs/44790917172 . All10intended markdown/PNG resources were fetched and exactly matched4b3 before any newer source publication. No automatic native workflow dispatched.

The independently corrected source declares `xfonts-base` in the disposable X11 CI prerequisites. Local package ownership shows it supplies the required6x13/9x15/10x20core fonts. A new actual built-ins-only X server reproduces the same home-font refusal; a normal X server with the declared fonts opens the real home and closes without daemon/state. Missing fonts still fail, with no tiny-font fallback or extended deadline. This correction and the installed/setup work above need their own exact hosted checkpoint. Held daemon publication, release and Multies boundaries remain unchanged.

## Private installed journey and explicit Desk drafts, hosted verification pending

The installed Remote Desktop journey now distinguishes missing local setup, unreachable daemon, refused capability and an actually disconnected local device with fixed safe guidance. An actual installed daemon in an explicit disposable in-memory-TUN down-state fixture supplies the status, then stopped-daemon recovery is checked while preserving its state. A down snapshot no longer requests session-peer evidence. Full uncached race/vet/build/cross gates and complete adversarial chooser acceptance pass locally. No production setup, connection or identity is inferred.

The [private Linux engineering installer](linux-local-installation.md) now builds an opt-in new prefix, launches the actual installed home through a real desktop entry and removes only unchanged fixed installation files. It does not alter menus, PATH, startup, services, accounts or enrollment, and does not start a daemon. Actual acceptance verifies the installed executable, empty Mnet state, window close, changed/extra/running/link refusals and unchanged removal. A percent-path Gio refusal and fixture session-bus autolaunch were found in intermediate attempts and recorded rather than counted as passes. Final source passes full uncached race, vet/build, Windows/Darwin cross-build and source gates locally. This is not a signed release or completed consumer first run.

[Shared Desk preparation](shared-desk-engine.md#prepare-a-one-run-pair-without-hand-assembling-bindings) now turns explicitly supplied local public inspections and local identity paths into matching fresh one-run drafts in a new private directory. It reads/copies no private keys and creates no approval, listener, capture or replay reservation. Actual equal/mixed-size generated configurations pass both local reviews, native input, joined SIGTERM cleanup and consumed-run refusal. Supplied inspections are not authenticated trust; saved pairing remains open.

The selected-device and first-screen-wait screens are clearer, but neither typography nor local installation closes identity/workspace eligibility. The [proposed Multies handoff contract](multies-boundary.md#original-handoff-proposal) records the exact missing verifier, scoped one-use exchange and revocation work without adding a fake verifier or changing Multies. Held daemon publication, original hosted failures, physical/platform gates and all signing/release/account/device/live-infrastructure boundaries remain unchanged. These independent local commits still require their own original hosted accounting; the earlier home checkpoint is not silently replaced.

## Native entry and first-screen recovery, hosted verification pending

The new [local engineering home](desktop-home.md) opens the actual device snapshot, attended peer chooser or supplied offline arrangement inspector, and returns after the selected child closes. It makes no daemon calls itself and carries no prior peer/mode/approval into a new journey. The screen explicitly states that Multies setup is not connected. This is useful engineering entry, not installed consumer setup or integrated Shared Desk pairing.

The viewer now ends an admitted session if no usable first screen arrives within15seconds. This starts after host approval, not while the host is deciding, and disarms after a complete frame. Actual silent-capture acceptance shows the old viewer/host close and a fresh home failure message. Full actual home/chooser/view/pointer/decline/revoke/End passes with exact native counts and joined owners. Fresh full uncached race/vet/build passes. The two earlier concurrent blank canvases did not reproduce with the bounded capture diagnostics; their cause remains unknown. This timeout bounds indefinite waiting, it does not explain or repair those failures or the Chrome startup failures. Physical/platform/identity gates remain open.

## 9a62 original hosted checkpoint accounted, Chrome startup failed

Original9a62b863a468b87be70373bdc1793ee8a30b078a general CI failed in the Go job's first Chrome Target.getTargets request: https://github.com/MaisySen/Mnet/actions/runs/44777852403 . The unchanged15second bound expired with zero response bytes, completed write callback, Chrome157.0.8103.78/Node22.23.5 alive, uninterruptible/I/O-wait samples and no known sandbox/profile-lock/crash/debug-pipe signature. Cause unknown, no browser screen checks completed, no rerun or later-pass repair claim.

The four other original jobs succeeded. Actual session logs pass both-size native viewer/chooser and the equal/mixed Shared Desk status-unmap/transient cleanup journeys. Actual macOS logs pass14checker fixtures normal/optimized and unsigned arm64 simulator app/extension linking, not launch/signing/device/entitlement acceptance. Unchanged10second frame/STUN fuzz gates passed516860/1000393executions before Chrome failed.

Original Pages passed all three jobs: https://github.com/MaisySen/Mnet/actions/runs/44777850324 . All3intended served markdown resources exactly matched9a62: RELEASES, STATUS and shared-desk-engine. No automatic native workflow dispatched. The newer local source above remains independent and needs its own hosted accounting. Originalc988/447c/0838/c96dfailures, held daemon publication and all release/Multies/account boundaries remain unchanged.

## New local image and fixture checkpoint, hosted verification pending

A failing-first downscale test reproduced a nonzero-origin RGBA panic. The source now includes the rectangle origin when averaging blocks; independent deterministic/fuzz oracles cover signed origins and padded strides. Current native capture creates zero-origin images, so this is not a cause established for blank canvases. Actual large-host view-only/pointer journeys pass. More [native pointer gesture checks](desktop-pointer-viewer.md#actual-canceled-mouse-gestures-stay-local), isolated loopback fixture hosts, bounded first-capture evidence, [transport admission checks](shared-desk-engine.md#transport-admission-needs-more-than-a-familiar-key) and no-successor-ACK checks add separate engineering coverage.

Two concurrent local pointer cancellation journeys timed out with empty canvases before native input. A concurrent large view-only attempt also lost its screenshot window and hit the outer shell limit. Causes remain unresolved. Later complete journeys passed unchanged, but those passes are separate evidence, not repairs. Fixed first-capture/pressure categories add bounded diagnostics without extending assertions/timeouts or logging desktop content. Local Chrome156passes84screen checks; this does not diagnose originalc988Chrome157failure.

Fresh uncached race/vet/build, Windows/Darwin cross-builds, vulnerability/source gates and34JS tests pass. Downscale10second fuzz55034executions and30focused races pass; unchanged frame/STUN10second gates pass165601/365908executions. The independent local source still needs its own exact hosted accounting. Held daemon publication, original failures, no Multies writes and no signing/release/account/device/live infrastructure changes remain unchanged.

## c988 original hosted checkpoint accounted, Chrome check failed

Originalc988a37e28e632e0614d4d19fbc4e66b866ee491 general CI failed in the Go job's actual Chrome prototype verification: https://github.com/MaisySen/Mnet/actions/runs/44767381965 . The first Target.getTargets request timed out after the unchanged15second bound with no response bytes. Chrome157.0.8103.78/Node22.23.5 remained alive; diagnostics recorded an uninterruptible child and I/O-wait sample, a completed request-write callback and no known sandbox/profile-lock/crash/debug-pipe signature. The cause remains unresolved. No browser screen checks completed, no hosted rerun was used and no later local pass repairs this original failure.

The other four original jobs passed, including full actual session validation and macOS. The session log includes both-size viewer geometry retirement, exact completed-click pointer cancellation and native Desk/launcher journeys. Actual macOS logs pass14checker fixtures normal/optimized and unsigned arm64 simulator app/extension linking, not launch/signing/device/entitlement acceptance. Unchanged10second frame/STUN gates passed509635/1007187executions before the Chrome failure.

Original Pages passed all three jobs: https://github.com/MaisySen/Mnet/actions/runs/44767380581 . Five intended served markdown resources exactly matchedc988: RELEASES, STATUS, desktop-native-viewer, desktop-pointer-viewer and shared-desk-engine. The independent local Desk followups below still need their own hosted checkpoint. No automatic native workflow dispatched. Original447c/0838/c96dfailures and held daemon publication remain separate; no release, Multies or account change.

## New local Shared Desk source, hosted verification pending

The next separated source adds terminal retirement when the local status is hidden, including immediate unmap/remap, and retains failed-release evidence in later refused recipient calls. Failing-first regressions reproduced both omissions. Complete equal/mixed actual native/TLS and launcher journeys pass, including nineteen malformed/stalled/input cases, eight hidden-status cases and foreign native-state ownership. Fragmented frame, malformed ACK and special-file/replay-object tests add bounded model/filesystem evidence. Details and limits are in [the Shared Desk engineering record](shared-desk-engine.md#hidden-status-is-terminal-not-background-permission).

Fresh uncached race/vet/build, CLI cross-builds, source scans and bounded recipient-ownership fuzz pass. Unchanged10second frame/STUN gates pass303671/662595executions. The combined mixed native-plus-launcher shell exceeded its outer limit after native completion; the full mixed launcher was rerun separately and passed. No interrupted journey is counted as completion. These are disposable X11/TLS fixtures, not physical-device or production identity evidence. Hidden/minimized status intentionally ends a Desk run; ordinary Remote Desktop view-only repaint behavior is unchanged.

The daemon path-selection change remains excluded and unpublished. No workflow trigger, Multies write, release, signing, TestFlight, account or live infrastructure change is included. Existing original hosted failures and injector-SIGKILL limitations remain separate. These followups still need their own exact hosted checkpoint.

## 5afa original hosted checkpoint accounted

Original5afa0d82a90127d0760cfdfeb780bf1cb049150a passed all five original general CI jobs: https://github.com/MaisySen/Mnet/actions/runs/44756690699 . The actual session log passes live view-only SIGTERM at both display sizes, completed-click pointer SIGTERM and the existing native Desk/device/chooser journeys. This is the cancellation-ordering correction's own checkpoint; original447c remains failed and no original run was rerun.

Original Pages passed all three jobs: https://github.com/MaisySen/Mnet/actions/runs/44756687871 . All seven intended served markdown resources exactly matched5afa. Actual macOS logs passed14checker fixtures normal/optimized and unsigned arm64 simulator app/extension linking. No launch, signing, physical-device or entitlement readiness is inferred. Go frame/STUN10second fuzz gates passed379536/631901executions. Chrome157.0.8103.78/Node22.23.5 passed84screen/width checks, first response under5seconds. The newer separated local source below still needs its own hosted accounting.

## Current local source checkpoint, hosted verification pending

The current source adds a [viewer local-desktop geometry guard](desktop-native-viewer.md#a-changed-local-desktop-retires-the-viewer), [all-direction native Shared Desk entry and mapped return checks](shared-desk-engine.md#native-armed-entry-from-every-layout-direction), and [retained cleanup uncertainty after input-authority loss](shared-desk-engine.md#refused-input-retains-an-unconfirmed-cleanup-result). Independent received-pixel strip and pointer mapping oracles add bounded offline coverage. Exact refusal diagnostics and actual consumed-run replay checks remain required after invalid or stalled Desk input.

A separately assembled source tree excludes an unrelated daemon path-selection change. Every included changed file was compared to its original local revision, and all non-general workflow path filters were checked for zero matches. That exact tree passes a fresh full uncached race suite, vet/build, vulnerability scan with no findings, CLI cross-builds, equal/mixed actual Desk native and launcher journeys, both-size view-only root-change cases, and direct/chooser pointer/view journeys. These are local synthetic identities, userspace processes and disposable X servers. Hosted results for a new publication are still pending; local checks are not a release, physical-device acceptance or real Multies identity evidence.

Original447c session validation failed its actual live view-only SIGTERM check. The later cancellation-ordering correction has its own source checkpoint; no later result changes the original failure. Original0838 frame-fuzz deadline, c96d fixture race and prior injector-death/native limitations also remain recorded. No release, signing, production account, Multies write or live deployment change is made.

## e454 original hosted checkpoint accounted

Original e45475b2b98963b6584aca1c9d99d38080513bc6 general CI passed all five jobs: https://github.com/MaisySen/Mnet/actions/runs/44728731888 . Original Pages passed: https://github.com/MaisySen/Mnet/actions/runs/44728733550 . All eight changed markdown/PNG resources were fetched and exactly matched that source revision. Both-size actual offline diagram selection passed with zero daemon calls, alongside existing native attended, Shared Desk, chooser and device suites. The actual unsigned arm64 simulator app and embedded extension passed the exact platform7 checker; this is linkage, not launch/signing/device/entitlement readiness. The following MH_EXECUTE/nonassert package checker remains a newer revision needing its own hosted run.

Unchanged frame/STUN fuzz gates passed508,798/992,601executions. Browser checks passed Chrome157.0.8103.78/Node22.23.4 with84screen/width checks and first response under15seconds. Original0838 frame-fuzz deadline and c96d fixture-race failures stay failed, not repaired by this independent checkpoint. Newer local slices still require their own hosted accounting. No release, signing, Multies or account change.

Latest local Remote Desktop correction: [absolute dirty-tile canvas coordinates](session-reliability.md#absolute-dirty-tile-canvas-coordinates). Failing-first Go image test reproduced zero-origin tile rectangles for offset canvases. Positive/negative origins and parent-stride subimages now retain exact absolute bounds; nil/empty/invalid step refuses tiles and maximal step clamps. Thirty focused races/full gates and both-size actual view/pointer journeys pass; current delta pixels inspected. Offset correctness is Go image evidence, not new physical monitor acceptance; hosted accounting pending.

Latest local Mnet device freshness correction: [read-start age and late-response cancellation](device-window.md#read-start-age-and-late-response-cancellation). Delayed responses cannot add another30seconds to telemetry age, and canceled late success cannot publish. Actual two-second response delay expires by31.2seconds from request start with zero extra reads. Thirty model races, actual full device window, full uncached race/vet/build and CLI cross-builds pass; current populated/last/focus/expired pixels inspected. No daemon mutation or new authority; hosted source accounting pending.

Latest local Shared Desk acceptance: [first-connection refusal and pending TLS Stop](shared-desk-engine.md#actual-first-connection-refusal-and-pending-tls-stop). Actual plaintext, wrong-role certificate, correct-key/wrong-run and stalled-ClientHello local Stop each fail terminally, close listener/status and consume replay. Both complete equal/mixed launcher/native suites and full uncached race/vet/build pass; guard display-loss cancellation/reader join also passes. Both pending-TLS Stop windows inspected. Existing gates unchanged, no new authority or physical/production acceptance; fresh hosted accounting pending.

Latest local Remote Desktop keyboard usability: [Home/End peer endpoints](desktop-peer-chooser.md#keyboard-list-endpoints). They select and focus exact first/last current rows across local pages, cancel pending gestures and cannot connect or borrow an old mode focus. Empty/expired snapshots refuse. Thirty model races, actual chooser, both-size attended view/pointer journeys, full uncached race/vet/build and CLI cross-builds pass. Current actual endpoint pixels inspected; hosted accounting remains per exact source revision.

Latest local Remote Desktop chooser correction: [oldest-read freshness and canceled evidence](desktop-peer-chooser.md#oldest-read-freshness-and-canceled-evidence). Snapshot age begins before the first local request, and canceled late successful responses cannot publish evidence. Deterministic request-stage cancellation/age tests,30model races, actual chooser journey, full uncached race/vet/build and CLI cross-builds pass; current selected/expired pixels inspected. No UI layout or session/approval behavior changed. Hosted source accounting pending, no release/Multies change.

Original7645b5afd77386175f8329cc3b96b632753d9df7 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44720154625), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44720153834), all3intended served resources matched, and actual Go/session/macOS logs were inspected. Both native sizes and actual launcher waiting-recipient resize/transient retirement passed. Unchanged10-second frame/STUN fuzz gates passed385,148/623,309executions; this does not explain or repair original0838timeout, which remains failed below. Chrome157.0.8103.50/Node22.23.4 passed84checks, first response under15seconds. Actual unsigned Apple app/extension packaging passed with the preceding checker, not the new exact-platform gate.

Latest local Apple proof hardening: [exact simulator platform gate](ios-unsigned-linked-build.md#exact-simulator-platform-gate), six synthetic parser cases normal/optimized plus existing Apple source-safety suites, full uncached race/vet/build and unchanged bounded fuzz gates pass. Device/macOS/Catalyst confusion, malformed/truncated commands and signatures refuse parser acceptance. Fresh actual macOS linked-product check pending. No team, entitlement, account, release or Multies changes; containing-app signing alignment remains open.

Latest local Shared Desk inspector usability: [direct diagram selection](shared-desk-layout-viewer.md#direct-diagram-selection-evidence). Matching same-rectangle mouse release selects only an unambiguous44px-or-larger projected display; outside/cross-display/focus/keyboard gestures cannot borrow a selection. Tiny/merged targets refuse mouse selection while all32displays retain Previous/Next access. Both actual native sizes,30model races, full uncached race/vet/build and CLI cross-builds pass; selected/tiny pixels inspected, file unchanged, zero daemon calls. Offline geometry only, no edit/pairing/input. Fresh source hosted accounting pending;7645is accounted above.

Original0838c32709737842d1cdc6461b63473495483216 is fully accounted, [overall original CI failed](https://github.com/MaisySen/Mnet/actions/runs/44710829348). Go stopped at the unchanged10-second FuzzFrameDecoder gate with context deadline exceeded after272,036executions, without a reported failing input. Cause remains unknown; no hosted rerun, fuzz limit/timeout change or repair claim. Later browser checks were not reached. The original session, macOS, Windows and kernel jobs succeeded. Actual session/macOS logs inspected: both native sizes and actual launcher source/recipient root/map retirement passed, including the separate-process geometry fixture. Originalc96d remains failed independently. [Exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44710828789), all3intended served resources matched. An unchanged local10-second fuzz check passed255,294executions; that does not repair the hosted failure. No release or Multies change.


Latest local Shared Desk fix: [reviewed waiting-recipient geometry lifetime](shared-desk-engine.md#reviewed-waiting-recipient-geometry-lifetime). Old actual root resize left its approved listener/status alive before input. An exact root guard after review and before listen now retires changed/unavailable geometry, joins its reader and preserves an error. Actual equal/mixed resize/transient restore cases close status/listener without native child and keep the run consumed;50race guard repetitions, full native suites and uncached race/vet/build/cross-builds pass. Current waiting/retired pixels inspected. Fresh hosted accounting pending; original0838failure is recorded above; no release/Multies/authority change.

Original c96d33570d3404c03ca9b17c62982c80b37bfb04 is fully accounted, [overall original CI failed](https://github.com/MaisySen/Mnet/actions/runs/44701495528). The mixed armed-geometry fixture hit a race between in-process RANDR decoder-map registration and an XGB safety reader. Four other original jobs succeeded. Actual Go/session/macOS logs were inspected; chooser, supported-visual refusals, both offline diagrams and source geometry retirement passed before the fixture race. Later launcher steps were not reached. [Exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44701494641) and all13changed served docs/images matched source. Chrome157.0.8103.50/Node22.23.4 passed84checks, first response in5to15seconds. No hosted rerun, relaxed race check, release or Multies change.

Latest local fixture correction: [separate-process geometry resize](shared-desk-engine.md#geometry-fixture-decoder-map-race) removes in-process RANDR decoder-map mutation while retaining real root-size and teardown assertions. Full equal/mixed native and actual launcher suites,20race-enabled repetitions each armed/active/transient geometry path and full uncached race/vet/build pass. Product behavior unchanged. Original c96d remains failed; fresh hosted accounting pending.


Latest local Shared Desk acceptance: [actual launcher root/map retirement](shared-desk-engine.md#actual-launcher-root-and-map-retirement) now changes source and recipient roots/maps independently while native key/right-button are held. Both launchers end; ledger release precedes source key-up/map restoration, grabs reclaim, status/listener close and old geometry/map cannot reactivate the run. Complete equal/mixed launcher suites and full uncached race/vet/build pass. An initial reused fixture run was correctly refused, then given its own ID. Product behavior unchanged; physical/platform gates remain open. Fresh hosted accounting pending; prior c96d failure is recorded above.

Original ed142b1f458c84e47011620812b7af3b62f633b4 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44693693113), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44693691516), all ten intended served chooser/docs/image resources matched source and actual Go/session/macOS logs were inspected. Hosted native chooser negative checks and both-size attended view/pointer entry passed. Chrome157.0.8103.78/Node22.23.5 passed84checks with first response under1second. Earlier startup failures remain failed and cause unknown; no rerun, root-cause or reliability claim. No release or Multies change.


Latest local Shared Desk correction: [active source-root geometry retirement](shared-desk-engine.md#active-source-display-geometry-retirement). Old actual source resize left the held-input capture active. Root-change events plus a50ms local backup now retire it, release source grabs, join recipient key/button cleanup and preserve a geometry error. Equal/mixed native resize and immediate resize/restore journeys pass; armed loss creates no recipient. Ten native race repetitions, original equal/mixed actual-launcher regressions and full uncached race/vet/build/cross-builds pass; resized/released fixture pixels inspected. Physical topology/DPI/hotplug and injector-itself SIGKILL remain open. New source hosted accounting pending; no release or Multies change.

Latest local Shared Desk acceptance: source keyboard-map changes while armed or while actually forwarding held key/button now have explicit normal native coverage. Armed loss creates no recipient and cannot reactivate after map restoration. An unchanged map preserves exact native routing; a changed map joins held-input release/source reclaim and retires the board. Both full equal/mixed journeys and ten race-enabled native repetitions pass, plus full uncached race/vet/build. No product bug found or behavior change; injector-itself SIGKILL and physical acceptance remain open. Its prior ed142 checkpoint is accounted above; new source hosted accounting is pending.

Latest local native-control correction: literal RGB windows now reject unsupported root depth/visual/masks before painting controls or reading local daemon evidence. Actual old-source8-bit device pixels lost the intended control colors; new built devices/chooser/offline-inspector8/16-bit tests reject before a window and record zero daemon calls. Complete supported24-bit native journeys, thirty model races, full uncached race/vet/build and CLI cross-builds pass; current pixels inspected. No raw viewer format, authority, release or Multies change. New source hosted accounting pending.

Latest local Shared Desk source: [offline native arrangement inspector](shared-desk-layout-viewer.md), `mnet desk layout-view FILE`. Actual aspect-preserving diagram, full selected labels, all32 displays and original-geometry/native-pixel edge queries remain file-only. No daemon, file mutation, pairing, approval or input. Both-size actual X11 fixtures pass unequal/offset mapping, dead corners/reverse edge, exact gestures/focus cancellation, immutable opened snapshot,32-label/tiny-paint coverage, resize/display loss and zero daemon calls. Thirty model races plus full uncached race/vet/build and CLI cross-builds pass; current native pixels inspected. An initial display-loss wording fixture failure is preserved in the guide. Hosted accounting pending; no release or Multies change.

Latest local Remote Desktop implementation: [current-peer native chooser](desktop-peer-chooser.md), `mnet session browse`. Exact authorized daemon peers require explicit row and View Only/Pointer View choice; selected name/address/full key is rechecked before TCP. No implicit input, saved trust or reconnect. Actual13-peer window checks pagination, mismatch/focus/Tab cancellation, empty/error/expiry clearing and changed-key refusal before a listening TCP socket. Both-size chooser-to-view/pointer host/native journeys pass with existing separate consent, zero view injector and pointer two-click/one-scroll/zero-key checks. Thirty focused model races and full uncached race/vet/build/CLI cross-builds pass. Final native pixels inspected; fixture JSON-field and keyboard-count mistakes are preserved in the guide. Fresh hosted accounting pending. Installed setup, physical mixed-platform acceptance and real Multies identity remain open.

Originalfe92f1461d8e18a6eefef924cf61e96703c7a81b is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44683848674), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44683847909), three intended served resources matched and actual Go/session/macOS logs were inspected. Hosted equal/mixed actual launcher return and both launcher-SIGKILL cleanup journeys passed. Chrome157.0.8103.50/Node22.23.4 passed84checks, first response under1second. The native-injector-itself SIGKILL limitation remains unsolved. Earlier88b/40c/7da startup failures remain failed and cause unknown. No rerun, relaxed browser check, release or Multies change.

Earlier local Shared Desk acceptance expansion: [actual launcher return and abrupt-loss checks](shared-desk-engine.md#actual-launcher-return-and-abrupt-loss-acceptance) now run held-edge refusal, released return to exact local pixels, joined source/recipient cleanup and no automatic reactivation through both real finite launchers. Equal/mixed runs also kill each launcher while key38/right-button are held, require native release and child exit, and preserve peer loss as an error. This does not kill or fix the native injector itself. Initial leader-thread-only child observation failed; corrected per-thread observation and scoped fixture reaping pass. Full uncached race/vet/build passes; current status pixels inspected. This changes test/guide evidence only, not app behavior or authority. Its original hosted checkpoint is accounted above.

Original4431f5477f8cd6035e761db6de9663699e6995e0 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44676710168), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44676709092), three intended served resources matched and actual Go/session/macOS logs were inspected. The new exact matched mouse/focus/expiry/snapshot native device-window journey passed. Chrome157.0.8103.78/Node22.23.5 passed84checks, first response under1second. Older88b/40c/7da failures remain failed and startup cause unknown; no rerun or browser argument/transport/timeout/assertion change. No release or Multies change.

Earlier local Mnet correction: [exact mouse gesture ownership](device-window.md#exact-mouse-gesture-ownership) requires matching left press/release inside one enabled control. Old built source fails an outside-press/inside-Next-release test. Current actual19-peer native journey rejects cross-target/outside releases and retires pending mouse actions on focus loss, keyboard gestures, expiry and new snapshots. Held Refresh cannot become a fresh read after expiry/refresh; pagination never reads the daemon. Thirty focused races, full uncached race/vet/build and Darwin/Windows CLI builds pass; final populated/expired pixels inspected. No peer selection, network/session/enrollment authority or consumer setup change. Its original hosted checkpoint is accounted above.

Original c0ceede0fc2f68d694ae7f4917b6b9a2482f160a is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44669706859), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44669705519), six intended served resources matched the commit and actual Go/session/macOS logs were inspected. Hosted equal/mixed keyboard Stop checks joined held native key/right-button release and source reclaim. Chrome157.0.8103.78/Node22.23.5 passed84checks with first response in the5-to15second bucket. Earlier88b/40c/7da failures remain failed and startup cause unknown. No rerun or release/Multies change.

Earlier local Shared Desk usability slice: [keyboard-focused Stop](shared-desk-engine.md#keyboard-focused-local-stop) uses visible Tab/Shift+Tab focus and matching Enter/Space release. Unpressed/mismatched releases, Tab, focus loss and a different gesture cannot activate an old pending key. Old built source fails the actual focus-pixel check; current equal/mixed launchers pass waiting and receiving Stop, native held-key/right-button release, source reclaim and existing mouse/shortcut/deadline checks. Final pixels inspected;30focused races, full uncached race/vet/build and Darwin/Windows daemon builds pass. No new approval, trust or reconnect authority; the source-grab/local-stop limitation remains explicit. Its original hosted checkpoint is accounted above.

The [three-tool engineering map](three-tools.md) now separates implemented networking, attended view/pointer and raw-input journeys from the remaining real Multies bridge, installed setup, persistent trusted pairing and physical mixed-platform gates. These are engineering paths, not a finished consumer product.

Original c2c0788686f7916932239b6c533030f7ea574358 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44661155984), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44661156190), three intended served resources matched the commit, and actual Go/session/macOS logs were inspected. Hosted Chrome157.0.8103.78/Node22.23.5 passed84checks, first response in the5-to15second bucket, main wait poll and four direct-child samples. This is a successful diagnostic checkpoint, not a root cause or repair of original88b/40c/7da failures. No rerun, browser argument/transport/timeout/assertion change, release or Multies change.

Latest local startup diagnostic follow-up: [bounded wait categories](chrome-pipe-startup-evidence.md#bounded-wait-category-follow-up) for the main process and at most32direct children at result/timeout reporting. Only fixed categories/counts are emitted; no raw symbols, PIDs, names, argv, paths or payloads. Exact/unknown/oversize/disappearing-source tests, real local84check journeys and the unchanged15s silent-child timeout pass. Full local race/vet/build passes. This is evidence collection, not a root-cause fix: original88b and earlier failures remain failed and unretried. No browser launch/transport/timeout/assertion change, Multies or release change. The original hosted checkpoint is accounted below.

Originald22647cceae07c75a36549261b9e8c8350733597 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44659923281), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44659922289), eight deployed Shared Desk guide/status/releases/evidence/status-image resources matched, and actual Go/session/macOS logs were inspected. The expanded actual44px Stop/mismatched-gesture/focus-loss and held-input cleanup journeys passed. Chrome157.0.8103.50/Node22.23.4 passed84checks with first response under1second; this does not repair original88b or earlier zero-response failures. No rerun, release, Multies or production-authority change.

Earlier local Shared Desk correction: [exact local Stop gesture](shared-desk-engine.md#exact-local-stop-gesture). The target is44px high and requires a matching inside left press/release; outside-to-inside, inside-to-outside and focus-loss gestures do not end the run. Old source fails the actual mismatched-gesture regression; current equal/mixed actual launchers pass it and cancel from the new top edge. Held key/right-button release/source reclaim,30focused races, full uncached race/vet/build and daemon cross-builds pass. Current role-specific pixels inspected. Existing source-grab/local-stop limitations remain explicit. Fresh hosted accounting pending; no approval/trust/reconnect, release or Multies change.

Original88b38a32d5204466fcaa680dab8d1ab0124a144e is fully accounted, [overall CI failed](https://github.com/MaisySen/Mnet/actions/runs/44658616186). Original Go failed at the unchanged firstChrome15secondTarget.getTargets command: one write, zero response bytes, live Chrome157.0.8103.50 main process in uninterruptible state, Node22.23.4 and no known stderr category. That same version pair previously passed, so version alone is not the cause. No retry or assertion/timeout/transport relaxation. The other four original jobs succeeded; actual new keyboard-toolbar/native session and explicit/default macOS lifecycle logs inspected. [Exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44658615024) and seven viewer guide/status/releases/new-image resources matched. Independent Shared Desk Stop work does not repair this failure or establish startup reliability.

Earlier local Remote Desktop usability slice: native header keyboard focus. Tab/Shift+Tab skips disabled actions and draws visible focus; matching Enter/Space release activates only that local target. View-only has End only; pointer Ask still requires host approval, Release preserves viewing, and no key is forwarded. Focus loss/resize/gesture changes cancel pending actions; input-increasing actions retain exact revision checks. Old viewer fails actual keyboard Ask; final equal/large pointer and view-only journeys pass with actual ring-pixel waits, no remote keys and joined cleanup. An immediate-capture timing failure is preserved in the guides. Final pixels inspected;30focused races and full uncached race/vet/build plus CLI cross-builds pass. Fresh hosted accounting pending. No Multies, release or production-authority change.

Original061d0dab4c25bb83476b0f2e42a9d5a26e24c4a0 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44657007043), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44657006447), seven deployed device-window guide/status/releases/images matched, and actual Go/session/macOS logs were inspected. Actual hosted new keyboard pagination/Refresh/Close/focus-loss checks passed. Chrome157.0.8103.78/Node22.23.5 passed84checks with first response in the5-to15second bucket; this does not establish startup reliability or repair older failed runs. No release or production pairing change.

Earlier local Mnet usability slice: [keyboard focus in the read-only device window](device-window.md#keyboard-focus-and-activation). Tab/Shift+Tab skips disabled controls and shows an actual focus ring; Enter/Space activates only on a matching release. Focus/snapshot/expiry/refresh changes cancel pending activation. Keyboard pagination stays local, Refresh stays authenticated GET-only, and Close ends only this window. Old UI fails the actual keyboard journey; new model/device30race, full uncached race/vet/build and CLI cross-builds pass. Actual complete native19-peer/expiry/lifecycle journey and Tab/focus-loss negative checks pass. Final populated/loading/focus pixels inspected. No peer selection, input/network authority, consumer setup, release or Multies change. Fresh hosted accounting pending.

Original0b6f562904711c98bd028a427cfcd467b8f4a50d is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44655485503), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44655484257), seven deployed arrangement/status/releases/Chrome-evidence resources matched the original source, and actual Go/session/macOS logs were inspected. The actual built-daemon finite Desk argument check passed in normal Go CI. Chrome157.0.8103.50 on Node22.23.4 passed84checks with first response in the5-to15second bucket. Earlier zero-response failures remain failed and unretried; startup cause remains unknown. No release or production pairing change.

Earlier local Shared Desk slice: empty/repeated engineering file selectors now fail during parsing. An explicit empty `-desk-run` or `-desk-inspect` cannot silently select another mode or start a daemon; repeated selectors cannot pick the last path. Single exact paths, absent Desk mode and standalone version behavior remain unchanged. Failing-first old-main reproduction, 30 parser race repetitions, actual built-daemon refusal checks, full uncached race/vet/build, daemon cross-builds and actual equal/mixed launcher input/Stop/replay/decline/deadline journeys pass. Current native review pixels inspected. The finite actual-CLI check is in normal Go CI. Fresh hosted accounting is pending; no release or production pairing change.

Original46787898e6bad91992d528d3e601f15f7e0d0184 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44654019144), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44654018884), all six deployed arrangement guide/status/releases/images matched that commit, and actual Go/session/macOS explicit+default lifecycle logs were inspected. The actual equal/mixed launcher review/input/Stop journeys passed. Chrome157.0.8103.78 on Node22.23.5 passed84checks with first response in the5-to15second bucket, despite the same version pair failing at40c. Version alone does not explain the earlier zero-response failures, which remain failed and unretried. No root-cause, reliability, release or production pairing claim.

Earlier local Shared Desk slice: [exact arrangement inside real review](shared-desk-engine.md). Both finite launcher dialogs now present source/recipient display layout origins/sizes, native pixel dimensions and exact shared edge/span alongside independent keys/run/layout hash. This is immutable compiled evidence, not layout editing, enrollment or trust creation. Extra/wrong-role displays refuse instead of being truncated. Failing-first omitted-evidence, all-edge/offset/mixed-size and immutable-copy regressions pass30race; full uncached local race/vet/build and daemon cross-builds pass. Actual equal/mixed launcher input/Stop/replay/decline/deadline journeys pass. Final actual primary/recipient pixels inspected, including layout-unit/native-pixel distinction and visible default-decline controls. The driver waits for painted pixels before answering because one prior capture was black immediately after window discovery. Fresh hosted accounting remains pending. Production identity/pairing/physical-platform gates are unchanged.

Original5bcef2513e76e8e078685a28ac6c4b3b07059a96 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44652292310), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44652291310), eight deployed guide/status/releases/toolbar-images matched, and actual Go/session/toolbar/current-image-cache/new device-window/macOS explicit+default lifecycle logs were inspected. Chrome157.0.8103.50 passed84checks with first response in the5-to15s bucket on Node22.23.4. Passing does not establish startup reliability or explain older40c/7da zero-response failures, which remain failed and unretried. No release, Multies or production-authority change.

Earlier local Remote Desktop slice: [visible native End](desktop-native-viewer.md) in view-only and pointer windows, with separate [Ask Pointer/Release buttons](desktop-pointer-viewer.md) only in the narrow pointer entry.44px local targets use existing host-gated actions, preserve view-only separation, reject cross-target/revision/focus/resize presses and never forward header gestures. Final actual equal/large pointer and view-only journeys pass with clicked End during pending approval/live viewing, host-only permission, exact click/scroll/key counts and joined cleanup. Repeated resize failures led to one bounded current-image/native-pixmap cache with actual-X11 reuse/replacement/free checks; faster pixel preparation alone was insufficient. Final actual pixels inspected. Local same-session request and larger resize failures are preserved in the guides; no timeout/assertion relaxation, transport retry or physical responsiveness claim. Pixel-equivalence and30race repetitions plus full uncached local race/vet/build and Darwin/Windows CLI cross-builds pass. Fresh hosted accounting for this slice remains pending.

Originalb954e4942eee8ea10815e536df15b5ee8bd1c104 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44648809624), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44648808934), six deployed guide/status/releases/images matched, and actual Go/session/new native device-window/macOS explicit+default lifecycle logs were inspected. Chrome157.0.8103.50 passed84browser checks, first response under5s on Node22.23.4. Older40c/7da Chrome157.0.8103.78 failures remain failed, unretried, and unexplained. No Multies, release, live account/device or production authority change.

Earlier local Mnet UI slice: [read-only native device window](device-window.md). The actual built `mnet devices` Linux/X11 window reads authenticated local status, not prototype data. It shows reported readiness and paginated peer telemetry without enabling networking, enrolling, selecting a session recipient or granting input. Manual refresh clears old rows, coalesces requests, expires snapshots after30s and joins cancellation. Actual private-Unix/disposable-X11 acceptance verifies19 peers/three pages, GET-only/no polling, clear row pixels through loading/Down/approval/error/malformed/expiry, missing-capability no-request and unsupported resize. Actual final pixels inspected. Focused30race and full uncached local race/vet/build plus Darwin/Windows CLI cross-builds pass. Hosted results for this new slice remain pending. No Multies integration, production authority, physical/mixed-OS acceptance or release claim.

Originalddec6cf9ecdd47ac07848dbd48dba156c754ace8 is fully accounted: [all five original CI jobs succeeded](https://github.com/MaisySen/Mnet/actions/runs/44646646142), [exact-SHA Pages succeeded](https://github.com/MaisySen/Mnet/actions/runs/44646644037), and three deployed guide/status/releases resources matched. Actual Go built-CLI ping plus84browser checks, native session/Stop and explicit/default macOS lifecycle logs inspected. Successful Chrome157.0.8103.50 returned its first response under1s on Node22.23.4; prior failed40c/7da used157.0.8103.78. This version difference is not an established cause or repair. Prior checkpoints remain failed, unchanged and unretried.

Earlier local Mnet slice: [unambiguous ping target selection](ping-target-selection.md) fixes a failing-first duplicate-name case that silently chose the last map peer. Ping now requires one exact selector, current local Up state, a unique map row/address and a canonical IPv4 executable target. Offline/unknown peer telemetry remains diagnosable. Actual built CLI/private-Unix status plus a local ping stub verifies unique name/FQDN/address dispatch and no subprocess for ambiguous/down/invalid/extra targets. This fixture performs no ICMP/network operation. Thirty focused race repetitions, full uncached local race/vet/build and Darwin/Windows CLI builds pass. No routing, enrollment, input authority or Chrome startup behavior changes.

Original7da8bb9d3ceb3126baa459cb2435b80cc1ab2114 is fully accounted but [overall CI failed](https://github.com/MaisySen/Mnet/actions/runs/44644697013): kernel, Windows, macOS and session succeeded; Go repeated the unchanged first Chrome `Target.getTargets`15-second timeout. One write completed, zero response bytes arrived, Chrome157 remained alive/sleeping and known stderr categories stayed false. Node22.23.4 matches local diagnostics, so a Node patch difference is not a sufficient explanation. Root cause remains unknown. No retry or weakened check. Actual hosted new Shared Desk Stop/right-button+key-release/source-reclaim/window-resize/deadline journeys and explicit/default macOS lifecycle logs inspected. Exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44644695396) and fourteen served guide/status/releases/images match. The independent ping slice does not repair or erase this failure.

Earlier local Shared Desk slice: the actual one-run launcher now has an [exact-run local status/Stop window](shared-desk-engine.md#exact-run-local-status-and-stop). It shows real role stages and the reviewed run/key, without approving, reconnecting or saving trust. Actual equal/mixed-size two-command journeys verify recipient Stop with an independently held key and right button, source input reacquisition, waiting Stop/listener closure, armed-source window close, unsupported resize cancellation and deadline/window teardown. The primary source grab can block its window button while sending; its UI directs the person to the existing local shortcut. Unavailable release acknowledgement remains an error. Final native pixels inspected; full uncached local race/vet/build and daemon cross-builds pass. This does not repair or erase the preceding Chrome failure.

Original40c0dcce02fc102eb26255e7c245f70c43662170 is fully accounted but [overall CI failed](https://github.com/MaisySen/Mnet/actions/runs/44642829819): Windows, kernel, macOS and session succeeded; Go failed at the unchanged first Chrome `Target.getTargets`15-second timeout, after Go race/build/vet and status-CLI steps. The recorded Chrome157 process was running, one pipe write completed, zero response bytes arrived and no known sandbox/profile/crash/debug-pipe marker appeared. Cause remains unknown. No rerun or weakened check. Actual hosted scoped-pointer/older-view/Desk/launcher logs and explicit/default macOS lifecycle logs inspected; exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44642829080) and six served pointer resources match. Later local Chrome156 success is not a diagnosis or an all-five pass. Independently validated source work continues with this failure retained.

Earlier local Remote Desktop slice: [host-enforced pointer-only approval](desktop-pointer-viewer.md) now binds the local dialog, request and accepted statuses to a negotiated narrow scope. The attended host refuses raw key/button-hold/mixed/oversized-wheel input under it, not just this viewer UI. Older/generic-only hosts stay view-only for this entry; mobile/generic constructors do not opt in, and the explicit legacy generic request stays available separately. A larger native run also exposed in-flight wheel withdrawal incorrectly ending viewing despite clean child release. Its typed-retirement correction joins cleanup before preserving viewing; unknown errors, still-live retirement and unconfirmed release remain terminal. Failing-first regressions, repeated races, actual subprocess cancellation, both native pointer sizes, both old view-only sizes, full uncached race/vet/build and Darwin/Windows CLI builds pass locally. Actual approval/allowed/revoked pixels re-inspected. No new hosted success or consumer/physical-device readiness is implied.

Verified preceding3985470cc0ba49e369294da0a19e1271bd86d122: all five original [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44639898817) and exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44639896869) succeeded. Actual Go built-CLI status, both-size session/launcher and explicit/default macOS lifecycle logs inspected; three status guide/status/releases resources served byte-for-byte from that commit. The automatic Android run was cancelled under the existing boundary. These results do not certify the later local pointer tier.

Earlier local Mnet slice: [peer-status evidence](peer-status-evidence.md) fixes two failing-first defects: missing device statistics no longer look like a zero-second handshake, and malformed short map keys no longer panic private status. Additive JSON handshake states distinguish unavailable, never, clock-skew, recent and stale; endpoint absence is unknown rather than invented direct routing. Existing 180-second online heuristic is explicit, not a reachability or authorization proof. Node/peer map identity stays together while device counters remain later observations. Full uncached local race suite, vet/build, CLI Darwin/Windows cross-builds, 30-repeat focused race checks and an actual built CLI against an authenticated private Unix fixture pass. The fixture is synthetic. No transport/routing, Multies, release, account or physical-device expansion; hosted results for this slice remain pending.

Verified preceding1f1c525a8066dbee101811638037acc902751938: all five original [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44638351893) and exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44638351402) succeeded. Actual hosted pointer, previous view-only and two-command Shared Desk journeys inspected at both sizes; explicit/default macOS kernel lifecycle logs inspected. Six pointer guide/status/releases/image resources served byte-for-byte from that commit. These results do not certify the later local peer-status slice.

Earlier local Remote Desktop slice: [explicit native pointer viewing](desktop-pointer-viewer.md) adds a separate `mnet session point` entry. Existing `session view` remains view-only. F8 requests a separate host-local control answer; only the exact allowed session/request/revision enables image-mapped movement, atomic clicks and wheel steps. F9/focus loss withdraws control while keeping viewing. No keyboard or dragging. Actual built CLI/host/recipient-child tests on1024/2048displays observe native target clicks/scroll and no local-key/declined/revoked input, checked cleanup and joined End. Queued pre-pause input cannot bind to a resumed revision. Final title/pixel ordering was fixed after visual inspection. Engineering command, not full consumer Remote Desktop or a narrower host-enforced pointer permission tier. Fresh hosted verification required.

Verified preceding4fb869194b74072d724017619c49cdd17c967e37: all five original [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44636140395) and exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44636139783) succeeded. Actual hosted two-command Shared Desk launcher and macOS lifecycle logs inspected; ten served resources exact. Those checks do not certify this later pointer-viewer slice.

Earlier local Shared Desk slice: an [explicit one-run engineering launcher](shared-desk-engine.md#explicit-one-run-engineering-launcher) now reaches both local dialogs, armed entry and actual TLS/native input through two real daemon commands, not only test runtime calls. Separate read-only inspection exposes local public evidence without granting approval. Exact config, owner-only key/replay storage, consumed-run markers, fixed deadline and local waiting-stop are enforced. The actual command test queries held recipient input, requests SIGTERM, verifies native release and reclaims source keyboard/pointer; replay, decline, waiting stop and deadline/listener closure are tested. It exposed and corrected cleanup-only stop after local revocation. This is not consumer enrollment, Multies sign-in, background service, release or physical-computer acceptance. Fresh hosted verification required.

Verified preceding82c263183ddf5212dfeb720d9fb9ee1e7c15c984: all five original [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44633040750) and exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44633040043) succeeded. Hosted two-size reviewed-entry/decline/withdraw and actual macOS lifecycle logs inspected; eight served resources exact. Those checks do not certify this later launcher slice.

Earlier local Shared Desk slice: [native local run review](shared-desk-engine.md#native-local-run-review) gates both recipient approval and primary armed entry with real default-decline dialogs. Full key pins/run/layout/keyboard evidence, selected source edge, scope and X11 limits are visible. Native tests approve both separate-display dialogs before input, decline via default Return and withdraw authority while a prompt is visible. Late successful answers are rejected. This does not implement Multies verification, persistent pairing or normal app launch wiring. Final local race/vet/build and native equal/unequal-size journeys pass; fresh hosted verification required.

Verified preceding2b8d474: all five original [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44631156745) and exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44631155575) succeeded. Actual hosted armed-entry/cancel and macOS lifecycle logs inspected; six deployed resources exact. These results do not certify the later local review slice or physical/consumer readiness.

Earlier local Shared Desk slice: [explicitly armed native edge entry](shared-desk-engine.md#explicitly-armed-edge-entry). For an independently approved one-shot pair/layout, input stays local until a fresh interior-to-selected-edge arrival with no held keys/buttons. Native tests refuse resting-edge and held-button arrivals, then run actual source/recipient input after an unheld arrival. Canceled arms never create recipients and release native ownership. Context cancellation remains capture liveness. Default/unequal-size native journeys, full race/vet/build and daemon cross-builds pass locally. This is harness-accessible native engine work, not consumer pairing/enable UI. Fresh hosted verification required.

Verified preceding6d6e4bc: all five original [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44628798134) and exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44628797475) succeeded. Hosted equal/unequal edge-return and actual macOS lifecycle logs inspected; six deployed resources exact. These results do not certify the later armed-entry slice or physical/consumer readiness.

Earlier local Shared Desk slice: [native edge return](shared-desk-engine.md#native-edge-return) connects actual source motion to the approved local neighbor. Held keys/buttons block the crossing. An unheld crossing drops source grabs before awaiting recipient cleanup, then restores the exact mapped local pointer only after release acknowledgement. The previous clamped adapter fails the new native test. Default and unequal-size dual-X11 journeys, pure ownership races, full race/vet/build and daemon cross-builds pass locally. Initial automatic enable, cross-recipient routing, persistent pairing UI and physical-device acceptance remain open. Fresh hosted verification required.

Verified precedingb1b7228: all five original [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44626955505) and exact-SHA [Pages](https://github.com/MaisySen/Mnet/actions/runs/44626953658) succeeded. Hosted idle-recipient-child-loss and macOS lifecycle logs inspected, deployed guide/status/releases/images exact. This does not certify the later edge-return slice; killed-injector recipient held-state recovery remains unsolved.

Earlier local Shared Desk correction: [idle recipient-backend death now ends its TLS run](shared-desk-engine.md#idle-recipient-backend-death-correction), so source capture reclaims input without another event. A separate failing-first wire test exposed the remaining gap after5fa0479. Native acceptance kills the recipient child and verifies source keyboard reacquisition, while explicitly retaining the recipient stuck-button negative. Intentional clean Stop still acknowledges joined release. Thirty focused race repetitions, full uncached race/vet/build, native dual-display cases and daemon cross-builds pass locally. Fresh hosted verification required for this correction.

Verified preceding5fa0479 source: all five original [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44624563627) succeeded, including hosted idle-peer-loss acceptance. [Pages build](https://github.com/MaisySen/Mnet/actions/runs/44624560381/job/135914820674) checked out5fa0479 and deployed exact guide/status/releases/images, despite its run cover reporting preceding9c. Original macOS lifecycle log inspected. This does not certify the later recipient-child-death fix or physical/consumer readiness.

Earlier local Shared Desk correction: [idle transport loss now reclaims source capture](shared-desk-engine.md#idle-transport-loss-correction). A native failing-first regression exposed that9c7e36d could leave the source keyboard grabbed after an idle TLS backend retired. Exact-backend terminal propagation now disables source capture without another input; old-backend completion cannot stop a successor, already-terminal backends are refused, and missing release acknowledgement remains an error. Full uncached race/vet/build, dual-display native acceptance and Darwin/Windows cross-builds pass locally. Fresh hosted verification required for this correction.

Verified preceding9c7e36d source: all five original [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44622351724) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44622350607) passed. Hosted Desk pairing/capture/map-change/stop/cleanup and macOS lifecycle logs were inspected; deployed guide/status/releases/images matched exact bytes before this correction. This does not certify the later idle-loss fix, physical devices, consumer pairing or cross-platform Desk runtime.

Earlier Shared Desk follow-up: [independent Linux engine slice](shared-desk-engine.md) adds strict offline geometry/CLI, exact one-use pinned TLS 1.3 pair transport over loopback TCP, raw physical key/button recipient, separate leased native child and source keyboard/mouse capture. Dual disposable X11 tests observe recipient key/button/pointer state, joined stop, source keyboard reclaim, changed-map refusal and surviving-child coordinator-loss cleanup. This is not two-physical-computer acceptance or consumer pairing UI. Automatic edge activation, persistent trust/workspace authority, secure-input/physical-overlap and cross-platform runtime remain open. No video/text/clipboard/file/recording authority is inherited. Fresh hosted verification required for this checkpoint.

Verified preceding52eaf5c source: all five original [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44616128588) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44616127852) passed. Actual hosted dual-size native received-pixel1:1/pan/fit and lifecycle logs were inspected and deployed resources verified. These results do not certify this later Shared Desk follow-up.

Earlier viewer follow-up: [received-pixel1:1 and bounded pan](desktop-native-viewer.md#received-pixel11-acceptance) adds local1/arrows/Home/End/F controls. A native failing-first pixel check showed the prior fit-only window could not display this crop. Exact region/resize/frame-change tests and both actual host display journeys pass locally. It removes extra client fit shrinking, not host downscaling or JPEG loss; no remote input/control or full-fidelity claim. Fresh hosted verification required.

Verified preceding46a67ff source: all five original [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44613320451) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44613318541) passed. Actual macOS CLI cancellation/expiry and hosted1024/2048 native viewer logs inspected; exact deployed guide/status/releases/images verified. Originalcd0socket fixture failure and699unknown Chrome startup failure remain recorded. These results do not certify the later viewport follow-up or consumer/physical/mixed-OS readiness.

Latest test-only correction: native-viewer local API cancellation uses a private short Unix socket fixture, with0700/full-path bounds and a forced-long-default-TMPDIR regression. The original [cd0 macOS job](https://github.com/MaisySen/Mnet/actions/runs/44611723454/job/135869799218) failed because its new test used the long per-test temporary path and could not bind `mnetd.sock`; no product code, timeout or assertion was weakened. Thirty focused race repetitions, three full CLI repetitions and whole-source race/vet/build plus Darwin test crosscompile pass locally. Fresh hosted correction verification required.

Originalcd0 native-viewer source accounting: four [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44611723454) succeeded (Go, Windows, kernel and session); macOS failed as above, not all five. Hosted actual viewer/host1024/2048 approval/delta/fit/resize/expose/negative cases passed and logs were inspected. [Pages](https://github.com/MaisySen/Mnet/actions/runs/44611721378) and exact guide/status/releases/4images were verified. Later Chrome startup success does not diagnose the preserved699 startup timeout.

Latest local capability: [native Linux view-only client](desktop-native-viewer.md) adds explicit `mnet session view`, current exact-peer authorization, required attended-view negotiation and a real X11 screen window. Legacy terminal/headless paths remain unchanged. Actual two-display1024/2048 native tests cover blank preapproval, real local approval, captured/delta desktop, decline/pending/local/host/authority/display loss, plus fit/resize/expose and16-bit refusal. No control, input forwarding, files, recording or clipboard. Failing-first pending approval retirement now cancels stale prompts on peer/authority loss. Local checks are bounded evidence; fresh hosted verification required, not consumer/physical/mixed-OS acceptance.

Preceding69901ba checkpoint: [normal CI](https://github.com/MaisySen/Mnet/actions/runs/44607671345) ended with four jobs successful, including macOS expiry/restart plus the deterministic snapshot barrier test. Go failed at the unchanged15s first Chrome `Target.getTargets` response timeout after build/race/mesh/model checks passed. Diagnostics showed successful request write, zero received bytes and a live uninterruptible child, without a recognized sandbox/profile/crash marker. Root cause remains unknown; no retry or timeout/assertion weakening. [Pages](https://github.com/MaisySen/Mnet/actions/runs/44607667707) and exact deployed docs succeeded. This is not an all-five pass.

Latest source correction: daemon status now takes the map-application barrier before reading authorization status. A failing-first deterministic barrier test confirmed the old implementation could wait for completed peer removal but return its earlier cached `up` state. The original f59 [macOS job](https://github.com/MaisySen/Mnet/actions/runs/44605546428/job/135848132527) failed in `TestDaemonExpiryWithBlockedControlAndRestart`; its other four normal jobs and Pages succeeded, not all five. No retry, expiry delay or assertion weakening. The new barrier test and existing expiry/restart tests pass thirty race repetitions locally; whole-source race, vet, build and Darwin/Windows cross-build pass. Fresh hosted correction verification is still required. This changes status observation order, not authorization removal, OS permissions or release state.

Latest source correction: [idle attended child-death retirement](attended-recipient-owner.md#idle-child-death-grant-retirement) ends the session when its current injector dies even without another remote input event. The actual-child regression failed before correction; exact backend-lifetime watchers now retire with their grant, and late old-child exit cannot end a resumed backend. Startup failure returns a real nil backend, not a typed-nil interface. Twenty focused race runs, whole-source build/cross-build/vet/vulnerability/race/mesh gates and both native display journeys pass locally; fresh hosted verification required. This is grant/session truth, not recovery of input held by a dead child.

Verified preceding b608 recipient-owner source: all five [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44602232022) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44602231481) passed. Hosted dual-size/actual-child and coordinator-loss cases inspected; required helper-death negative and foreign-preheld refusal retained, exact deployed docs verified. This does not certify the later idle-death correction.

Latest attended engineering work: [recipient-local injector owner](attended-recipient-owner.md) separates the approved-grant injector from its coordinator. The actual child executable releases recorded input after coordinator SIGKILL or expiry of its independent2s local lease; it keeps its own cooperating-owner selection through cleanup and refuses foreign preheld buttons. Injector SIGKILL remains a measured stuck-button negative, and X11 cannot distinguish overlapping physical/synthetic ownership. No OS-wide, crash-proof or consumer-safe claim. Both native display journeys use the actual child. Current build/cross-build/vet/vulnerability/full-race/ordinary-burst mesh gates, twenty focused race repetitions and both actual native display sizes pass locally; fresh hosted verification remains required. Legacy explicit injection, Multies, accounts/devices and releases untouched.

Verified preceding22294c7 exact-input checkpoint: all five [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44597680222) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44597679940) passed. Hosted text/safety/bounds preflight and1024/2048 native journeys inspected; exact input/attended guides, STATUS and RELEASES byte-verified deployed. These results do not verify the later child-process owner.

Latest source exact-input follow-up: [attended logical-text ownership](attended-text-ownership.md) removes legacy global keymap remapping/clipboard fallback from the new attended backend and adds exact event-bound cancellation between bounded text strokes. Actual-X11 regression first failed on a changed desktop keymap; no-remap, interrupted text, Shift release and all-or-nothing preflight tests pass locally. Protocol tests cover retired request and local End during an in-flight event. Existing logical text is limited to already available base-group level0/Shift characters, not full Unicode/IME/physical-key or Shared Desk support. The separate injector now matches capture scaling and refuses mismatched geometry/invalid pointer coordinates. Both1024px and2048px actual-X11 journeys pass locally. Current-source full build/cross-build/vet/vulnerability/race and ordinary/burst mesh gates pass; fresh hosted verification pending.

Verified preceding Remote Desktop source7ef7d3a: [attended live-stop and cooperative input ownership](desktop-attended-host.md) reserves checked Ctrl+Alt+Shift+F12 before capture, without focusing the Mnet window. Conflicts refuse; selection/mapping loss ends the session; checked server-side teardown precedes owner reuse. Exact grant and local-owner liveness are both checked during input. Disposable X11 proof covers held XTEST button, another mapped window focused and Caps Lock; this is not an always-available emergency stop, physical-input distinction, crash recovery or active-keyboard-grab acceptance. Legacy explicit engineering injection is unchanged; Shared Desk and arbitrary X programs are not excluded by this cooperative guard. All five [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44594539145) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44594537966) passed; deployed guide/status/releases/active-image matched exact source. This does not verify the later text/coordinate follow-up or establish consumer-safe reclaim.

Preceding fixture correction148d7ba: all five [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44590061063) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44590060251) passed, deployed guide/STATUS/RELEASES byte-verified. Its actual attended GUI proof included focused Escape with held XTEST button. Originalc6b9caf [session-validation](https://github.com/MaisySen/Mnet/actions/runs/44587709286/job/135785042473) failed because its driver clicked below the hosted Pause button; original failure/artifact preserved, no retry or product-assertion weakening. These results do not verify the later exact-input follow-up. Files/recording remain disabled in attended mode; Multies, devices and releases untouched.

Verified preceding current-source instrumentation checkpoint870feef: all five [normal CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44574893306) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44574892235) succeeded. Diagnostic guide/STATUS/RELEASES matched source. Prior875/bb startup failures remain preserved with unknown root cause, not retrospectively resolved.

Latest verification instrumentation: [Chrome debugging-pipe startup evidence](chrome-pipe-startup-evidence.md) adds fixed-field write/receive/pipe-state/version diagnostics after a repeated first-command startup timeout. Original875 and bb failures remain preserved, with unknown root cause; bb has four normal jobs successful and Go failed, not an all-five pass. Launch arguments, timeout and browser assertions are unchanged. Local sanitization/real-pipe/silent-child checks and complete journeys pass; fresh hosted diagnostic verification pending. No product/native/release change.

Verified preceding session checkpoint97efc87: all five normal [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44562081863) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44562080878) succeeded. Deployed keepalive guide, STATUS and RELEASES matched exact97 bytes. This supersedes its earlier pending phrasing below, not the current image-conversion checkpoint; no product/device/release acceptance is implied.

Latest source-only screen correction: [bulk image conversion](screen-image-bulk-conversion.md) removes measured per-pixel color boxing from decoded JPEG conversion while preserving exact pixels, normalized bounds and ownership. Original-source allocation regression fails; twenty focused race repetitions and full race/vet pass locally. Repeated conversion benchmarks and bounded same-workload profiles reduce allocation/CPU samples, not a display/fleet performance or leak claim. Hosted checks pending. No protocol/default, device, Multies or release change.

Verified corrective checkpoint642d736: all five normal [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44556308710) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44556308030) succeeded. Deployed fixture/endpoint guides, STATUS and RELEASES matched exact642 source bytes; the automatic Android workflow was immediately canceled with terminal cancellation confirmed. This supplies fresh actual Windows/macOS regression evidence after the preserved d6 Windows fixture failure, not product/device/release acceptance or a diagnosis of the runner port denial.

Latest local session correction: [keepalive backpressure](session-keepalive-backpressure.md) prevents a full outbound queue from parking the watchdog before its next dead-peer deadline check. A real socket/enqueue regression fails old source. Best-effort probes preserve the existing timeout and queue bound; active inbound traffic stays live and probes resume after capacity returns. Twenty focused race repetitions and full race/vet pass locally; hosted checks pending. No protocol/default, consent, device, Multies or release change.

Latest local fixture correction: [DNS companion-port allocation](dns-companion-port-fixture.md) narrowly retries a rejected candidate when a nested UDP/listen Windows10013 error occurs after TCP ephemeral allocation, retaining eight-attempt bounds and partial-listener closure. Generic permission/TCP/dial errors still fail immediately. Two old-helper regressions fail;30focused race repetitions, five forwarded-DNS repetitions, full race/vet pass locally. Actual Windows verification pending. Originald6 Windows failure is preserved; no production DNS retry, budget, assertion or default change.

Verified preceding checkpoints: CLI78dcfca has all five normal [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44546883006) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44546882617) successful, with its deployed guide/STATUS/RELEASES exact at01:48AEDT. Canonical admission4e92c1a independently has all five normal [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44547704640) and [Pages](https://github.com/MaisySen/Mnet/actions/runs/44547703316) successful, with its guide/STATUS/RELEASES exact at01:53AEDT. This supersedes their earlier pending phrasing below, not the current endpoint-filter checkpoint. Neither is production/device/release acceptance.

Latest local source-only scale correction: [map endpoint filtering](map-endpoint-filter-scale.md) builds the recursive-route safety index once per map rather than rebuilding all routes per peer. The same synthetic 10,000-peer filter batch dropped from 8.37-8.46 seconds/14.7GB cumulative allocation to 3.26-3.51ms/1.73MB in three short samples. This is not full map/device/traffic capacity. Original-policy equivalence, current-map replacement, 20 focused race repetitions and full race/vet pass. Hosted checks pending; safety policy, defaults, devices, Multies and releases unchanged.

Latest source-only enrollment correction: [canonical key identity](join-key-canonical-identity.md) rejects alternate base64 spellings of one WireGuard public key before a join can allocate another saved node. Three actual HTTP old-source cases failed; canonical clients and existing saved-credential/expiry rules remain supported. Twenty focused race repetitions, full race/vet/source checks pass locally; fresh hosted checks pending. Historical noncanonical records are not migrated or repaired. No production, device, Multies, default or release change.

Latest source-only diagnostic correction: [CLI current mesh address](cli-current-mesh-address.md) makes mnet ip require current Up, rather than returning a retained old address while Down, starting, approval-required or key-expired. Five actual CLI subprocess failures reproduced old behavior over the authenticated Unix API. Twenty race-enabled repetitions preserve genuine Up output and reject unknown/missing-address states. Full local race/vet/source checks pass; fresh hosted checks pending. Private status history, traffic-readiness limits, defaults, devices, Multies and releases are unchanged.
Latest source-only session correction: [control callback reentry](control-callback-reentry.md) lets application status callbacks cancel their own pending request or end their own gate without deadlocking. Two old-source regressions failed; a bounded latest-state drain preserves serial callbacks and idempotent End. Blocked-callback tests prove1,000terminal calls do not stall control operations, overlap callbacks or replay stale queued states. Twenty focused race repetitions, full race/vet and source checks pass locally. Fresh hosted checks pending; no consent/grant rule, protocol/default, native, Multies or release change.
Latest source-only reconnect correction: [relay client socket ownership](relay-client-socket-ownership.md) closes the reader-owned WebSocket/TCP connection before Done permits reconnect. Oversized-packet and ordinary remote-Close regressions failed old source by retaining sockets after Done. Independent healthy packet exchange and repeated/explicit Close still work. Twenty full control-client race repetitions, full repository race/vet and source checks pass locally; fresh hosted verification pending. No protocol/default, native/device, production, Multies or release change.
Latest source-only policy correction: [exact ACL request admission](acl-request-admission.md) refuses missing/misspelled, duplicate, case-conflicting, trailing and unknown rule fields before a malformed operator request can clear/broaden a restrictive policy. Ten actual HTTP regressions prove saved bytes, map version and current/reopened peer visibility remain unchanged. Explicit empty/null clearing and policy defaults remain supported. Twenty focused race repetitions, full race/vet and an expanded real-Chrome rejected-draft/stored-policy recovery journey pass locally; desktop/enlarged320px pixels inspected. Fresh hosted checks pending. No production service, device, Multies or release change.

Latest verified lifecycle checkpoint:c2f4c28 passes all five normal [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44537428630). [Pages](https://github.com/MaisySen/Mnet/actions/runs/44537427602) succeeded and deployed lifecycle guide/STATUS/RELEASES bytes matched source. The automatic Android workflow was immediately canceled and terminal cancellation confirmed; no native acceptance is inferred. This supersedes pending hosted phrasing for the lifecycle/disposal correction below.
Latest source-only lifecycle correction: [local Up/Down ordering](local-up-down-ordering.md) retires acknowledged background startup when Down intervenes, before it can create identity, reset/replace routing or write a late error. Three real authenticated-handler regressions failed old behavior. Current workers retain bounded cancellation and fresh attempts remain usable. Twenty focused race repetitions, full race/vet and source checks pass locally. Hosted checks pending; no default, endpoint, device, Multies or release change.
Latest verified checkpoint:2870c59 passes all five normal [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44533182631), including corrected macOS socket/lifecycle fixtures and forwarded-DNS coverage. Its [Pages deployment](https://github.com/MaisySen/Mnet/actions/runs/44533180654) succeeded and deployed local-Up guide/STATUS/RELEASES bytes matched source. The automatic Android workflow finished failed before cancellation, not canceled and not native acceptance. No rerun or native failure investigation.

New source-only correction: a permanently closed daemon can no longer replace or reset saved routing through SetRouting or a delayed authenticated local Up request. Ordinary Down remains editable. Direct and real Unix-HTTP regressions failed against the old source, including showing a fresh node inherited the unwanted saved change. Twenty focused race repetitions, full repository race tests, vet and source checks pass locally; this correction still needs fresh hosted verification. No routing-default, installed-app, device, Multies or release change.

Latest source-only local API fix: [exact Up request admission](local-up-request-admission.md) refuses ambiguous JSON before asynchronous startup. Empty-object saved-state Up and explicit routing reset remain supported. Old-source HTTP failures,20focused race repetitions and full local race/vet pass. Native CI coverage explicitly includes recent account/provider/DNS and local request regressions. No live node, release, native entry point or default change.

Latest source-only account-page fix: [sign-in response ownership](account-signin-response-ownership.md) retires late navigation/error/cleanup after sign-out and preserves a newer pending attempt. Real-Chrome old-source failure, three fresh complete browser repetitions and inspected retry pixels support the change. Full local race/vet pass. No control-service deployment, app release, Multies, provider or design/legal change.

Latest source-only resolver fix: [forwarded-query TCP recovery](dns-forwarded-tcp-recovery.md) prevents repeated incomplete replies when upstream UDP requires TCP. Real local UDP/TCP socket regressions, response sizing, failure/deadline checks,20focused race repetitions and full local race/vet pass. Existing upstream choice, OS settings, app releases and native/device acceptance are unchanged.

Latest source-only approval fix: [provider-retirement ownership](oidc-provider-retirement-ownership.md) makes node approval serialize with provider replacement and keeps active exchanges revocable. Four failing old-source HTTP cases now pass, alongside duplicate/replay, same-provider idempotence and fresh-current-provider persistence tests. Focused20race repetitions, full local race/vet and isolated Chrome pass. Hosted CI, live deployment and native/device acceptance are separate.

Latest source-only account fix: [browser sign-out callback ownership](account-signout-callback-ownership.md) prevents pending, blocked-exchange and superseded callbacks from restoring a signed-out session. Focused race tests include20,000 issuance/sign-out interleavings; full local race/vet and isolated Chrome account regression pass. All five normal [CI jobs](https://github.com/MaisySen/Mnet/actions/runs/44526912507) pass at0459762 and deployed docs match source. No live deployment, Multies integration or app release.

Test releases and engineering history. Historical entries record what was claimed at the time, not a current readiness guarantee. Older builds have known security/reliability gaps. Use [STATUS](STATUS.md) for source versus shipped/deployed state.

## Unreleased after v0.8.2-test.1

All entries before the v0.8.2-test.1 heading below describe newer source or fixture work, not shipped test assets. The [current status](STATUS.md) summarizes the latest independently verified revision.

- New source prevents unanswered STUN discovery transactions accumulating on offline/blocked-server networks by pruning before each new probe, not only after responses. Four focused regressions,20race repetitions and fresh uncached full-repository race tests pass locally; removing pre-probe cleanup produces two failures. CI remains pending. This is separate from the preserved signed owner-test AAB and does not change a hosted deployment.
- The Free Mnet Play app and internal draft now exist, with only the approved one-person owner list selected. No bundle upload or release succeeded: supported chooser dispatch timed out after bounded recovery. The exact upload-signed0.8.3-dev/code15 AAB is preserved for manual selection. Automatic Play app signing differs from the earlier sideload signer. This is not a usable Play install link or clearance of the earlier APK's warning.
- Test-only dialog capture now waits for visible actions and stable compositor frames; animations are disabled only on disposable emulators. Some earlier captures were incomplete and are not counted as final layout proof. The shipping candidate is unchanged.

- Source-only subnet serving safety change: replace broad unowned NAT/global-forwarding mutation with unique destination-scoped Linux NAT ownership and an explicit operator-enabled forwarding prerequisite. Setup errors fail Up; unsupported automatic exit/mobile serving is rejected. Local tests and three fresh separate-LAN/control-off TCP fixtures passed in [6735500 CI](https://github.com/MaisySen/Mnet/actions/runs/43770289687). The disabled-forwarding failure path passed three fresh [fcbddd1 fixtures](https://github.com/MaisySen/Mnet/actions/runs/43771745649), including retry after the fixture enables forwarding. Older broad NAT rules are not adopted or removed.

- Bounded Linux RFC1918 subnet-route ownership implementation in progress: tagged add-only routes, conflict refusal, failed-batch rollback and scoped deletion. Unit regressions and actual kernel subnet/route-preservation extension pass in [8fcaf91 CI](https://github.com/MaisySen/Mnet/actions/runs/43764310572). Route-only ACL withdrawal/restoration passed once in [7a72378 CI](https://github.com/MaisySen/Mnet/actions/runs/43765437995); three fresh full-kernel runs passed in [2d23b6a CI](https://github.com/MaisySen/Mnet/actions/runs/43765976816). Admin expiry/reapproval with route teardown and corrected local up status passed three fresh [e6ab28d fixtures](https://github.com/MaisySen/Mnet/actions/runs/43767516777). Invalid additions no longer prevent withdrawal cleanup, and route counts/command duration are bounded. Exit routing remains separate and incomplete.

- Local enforcement of received self/peer expiry timestamps, independent of blocked control polls. WireGuard IPC, renewal/stale-map protection and repeated lifecycle regressions pass on Linux and native Windows/macOS. This cannot learn an unseen offline admin revocation.
- Direct-path fixes: healthy relay handshakes no longer suppress bounded direct retry; the node's own overlay IP is not advertised as an underlay candidate.
- Native Windows SCM install/start/stop/restart/crash recovery/remove passes on a disposable runner with an offline fixture. Wintun remains unverified.
- Linux kernel namespace fixture passes actual TUN/address/ping, direct UDP verification, then OS TCP transfers with the control/relay process stopped: 3 x 4MiB normal and 3 x 4MiB with 1% loss/20ms delay, receiver hash and sender ACK. Actual drops and Down interface/mesh-route removal checked. [Exact c4a1bcd CI](https://github.com/MaisySen/Mnet/actions/runs/43760903768).
- Documentation reorganized around status, operational limits and evidence. Exit/subnet OS routing is not declared working; subnet forwarding now has bounded Linux kernel proof; exit routing remains unsupported.
- These source changes are not in the v0.8.2 artifacts or the last verified hosted deployment.

A later local regression reproduced stale last_error after a successful retry. New source clears errors when a fresh Up attempt starts, preserving errors raised during that attempt. The stronger kernel retry assertion and native regression passed all five jobs and three fresh [4127209 fixtures](https://github.com/MaisySen/Mnet/actions/runs/43772484156), including 140/186/158 later loss-profile drops.

New source adds `mnet up --reset-routing` (while down) to clear saved serving/exit roles without deleting identity. Ordinary saved-state Up keeps its previous routing configuration. Reset cannot be combined with new routing roles. A local API regression reproduced the missing recovery path before this change; local API tests pass, including 20 race-detector repetitions. A bounded 30-second startup reachability assertion and explicit saved-identity comparison passed all five jobs and three fresh [85c2f79 fixtures](https://github.com/MaisySen/Mnet/actions/runs/43774062502), including 123/157/150 observed later loss-profile drops. This is bounded startup convergence, not arbitrary network readiness.

## Mobile preparation lifecycle (new source)

A fresh regression found that mobile Prepare still reported Down while enrollment was running, allowing other lifecycle operations to overlap. New source serializes Prepare with Up/Down, reports preparing, publishes initial and joined identity under the status lock, and returns independent routing slices from State/SetRouting. Prepare/API regressions passed 20 local race-detector repetitions and the full race suite passed locally. All five jobs passed in [718f74e CI](https://github.com/MaisySen/Mnet/actions/runs/43776983336), including native Windows/macOS preparation regressions and three full kernel fixtures with 152/152/152 later loss-profile drops. This is not physical mobile or automatic boot proof.

Preparation cancellation follow-up: the first serialization regression deliberately released a blocked join before Down could finish. A new regression showed Down could instead wait for the full preparation timeout. Prepare now publishes its cancellation function while entering preparing, so Down cancels blocked enrollment before joining the lifecycle lock. Blocked-Prepare cancellation and identity/status regressions passed 20 local race-detector repetitions; the full race suite/build/vet pass. All five jobs passed in [973a7e1 CI](https://github.com/MaisySen/Mnet/actions/runs/43777723099), including native cancellation regressions and three full kernel fixtures with 152/132/152 later loss-profile drops.


## Three-device kernel mesh

A new fixture adds a third independently keyed kernel VPN device to the same network, requires unique keys/IPs, two visible peers per device, all six directed mesh pings and third-device OS TCP 3 x 4MiB hash/ACK. It then removes that device and requires the original direct mesh to recover before the existing ACL/reapproval/control-off tests. All five jobs and three fresh fixtures passed in [799f3a1 CI](https://github.com/MaisySen/Mnet/actions/runs/43778473220), with 130/150/164 later loss-profile drops. Third-device transfers used an available control service; only later original-pair/LAN transfers were control-off. This does not implement a single-account ownership/login model or establish fleet capacity.


## Cross-network kernel isolation

A fresh identity joins a second network on the same disposable control service. The new fixture requires no original peers on that device, no outsider in the original pair maps, and failed access to distinct original mesh IPs. Independent network address spaces can overlap, so the isolated device's own IP is not treated as a cross-network target. The first run passed those assertions but failed a later reapproval helper in [b650b3e CI](https://github.com/MaisySen/Mnet/actions/runs/43779251604). The extended fixture repeatedly logged in instead of reusing its session; the observed failure is consistent with its login burst exceeding the existing limiter. The fixture now reuses its private temporary admin cookie rather than weakening the production limit. All five jobs and three complete fixtures then passed in [e0a8f84 CI](https://github.com/MaisySen/Mnet/actions/runs/43780009817), including the three-device mesh, cross-network isolation and later control-off profiles with 135/140/168 drops. Network-scoped transport isolation is not account ownership, organization membership or a multi-tenant security certification.


## OIDC approval provenance

Verified OIDC approval now stores issuer and subject separately from the display email in private control state. No principal is inferred for historical email-only approvals. Identity provenance persists atomically with approval, rolls back on save failure and is removed with the device. It is not added to peer-facing node maps. Local persistence, legacy-unknown, issuer-distinction, non-disclosure and failed-write regressions pass. This is account groundwork, not account ownership, membership, authorization based on email, a login dashboard or automatic device grouping. All five jobs passed in [c2fe64c CI](https://github.com/MaisySen/Mnet/actions/runs/43780929040), including three complete kernel fixtures with 131/144/138 later loss-profile drops. A further signed-provider callback regression now asserts the private issuer/subject was recorded and excluded from the returned map; the extra assertion passed all five jobs in [471f537 CI](https://github.com/MaisySen/Mnet/actions/runs/43781793743), with 149/143/176 later kernel loss-profile drops.


### Process startup history

A newer kernel extension gracefully stops the serving daemon process and starts a fresh process with saved state and `-up`, asserting unchanged identity and restored direct VPN/LAN. The first fresh-process restart passed, but the later one-shot LAN ping after ACL restoration failed in [b4046ed CI](https://github.com/MaisySen/Mnet/actions/runs/43774744281). Diagnostics also exposed a candidate inside an advertised subnet, which can route the tunnel endpoint back into itself. New source filters mesh/advertised-prefix endpoint candidates and uses bounded LAN convergence after route restoration; the kernel job passed three fresh full fixtures in [c33c6c5 CI](https://github.com/MaisySen/Mnet/actions/runs/43775496938), including fresh-process saved-state startup and 141/129/123 later loss-profile drops. The overall run was not green: the Go job failed one-second local API readiness and safe-file receive timeouts during the parallel race suite. Test-only readiness/receive budgets are now ten seconds; protocol/content/cleanup assertions and production timeouts are unchanged. All five jobs and three fresh full fixtures passed in [64eb696 CI](https://github.com/MaisySen/Mnet/actions/runs/43776218766), including 124/123/152 later loss-profile drops. The bounded process-startup batch is independently green. This is not a real reboot, systemd/launchd boot or forced-crash cleanup proof.


## Private identity-device query (verified source)

An internal helper can list approved, unexpired device summaries for an exact network + verified issuer + subject. It excludes same-email/different-subject identities, identical subjects at other issuers, other networks, legacy email-only approvals and expired devices. Returned summaries contain no keys/tokens/endpoints and do not alias stored state. Local race regressions cover persistence, scope, unknown inputs and expiry. All five jobs passed in [11198e8 CI](https://github.com/MaisySen/Mnet/actions/runs/43782589045), including three full kernel fixtures with 135/145/156 later loss-profile drops. No HTTP route exposes this helper; any future caller must authenticate the principal and separately authorize network access. This is not ownership, membership, a login UI or an authorization grant.

## Explicit network membership gate (verified source)

Private control-state membership now binds an exact network/issuer/subject tuple by an explicit internal operator/admin method. Verified approval alone never grants membership. A separate gated device query denies missing/revoked/wrong-network/wrong-issuer/wrong-subject membership and returns only that principal's approved, unexpired devices, not everyone in the network. Grant/revoke persist with rollback on save failure; tests cover restart, tuple collisions, unknown scope and no cross-principal disclosure. The verified membership model was internal-only; a newer admin-only management endpoint is described below. There is still no HTTP account-query route. Member is the only access shape; owner/admin roles and a user-facing login remain unfinished. Revoking this membership only closes the account-query gate, not device transport credentials; explicit device expiry is still required to revoke mesh traffic. All five jobs passed in [7e458a3 CI](https://github.com/MaisySen/Mnet/actions/runs/43783449695), including three full kernel fixtures with 139/143/140 later loss-profile drops.

## Operator membership management (verified source)

`POST /admin/api/memberships` accepts `network_id`, `issuer`, `subject` and an explicit boolean `allow`. It requires an unexpired admin session, JSON content type, a 4KiB bounded strict body and no trailing JSON. Browser requests must have the configured same origin when Origin is present and cannot claim cross-site or sibling-site fetch metadata. Non-browser operator clients may omit those browser headers. The principal in the body is the grant target, never the caller's authentication. There is no GET/list route, self-service membership, owner role, account login or device-query endpoint. The target principal must be selected from trustworthy identity evidence, not an email guess. Grant/revoke auditing records the network and outcome, not issuer/subject. A failed persistence attempt returns a generic error and rolls back the live membership. Local race tests cover those HTTP boundaries, expired/forged/absent sessions, persisted grants/revokes and snapshot/audit non-disclosure. All five jobs passed in [f42cb58 CI](https://github.com/MaisySen/Mnet/actions/runs/43784350674), including three full kernel fixtures with 167/136/134 later loss-profile drops. This endpoint is not yet in published downloads or the hosted deployment last verified above.

## Consistent admin request guard (verified source)

All existing admin mutations and login now require JSON and the same browser-origin checks used for membership management. Authenticated state/metrics reads accept GET, ACL accepts GET/PUT, and other management actions accept POST only; GET/HEAD/other methods cannot approve, delete, expire or change policy. Headerless non-browser JSON clients remain supported. HTTPS-configured servers now issue the admin cookie with Secure as well as HttpOnly and SameSite=Lax. Local race regressions exercise every registered admin endpoint/method combination, rejected cross-origin requests without state changes, login rejection without sessions, accepted same-origin/script writes and HTTP-versus-HTTPS cookie flags. All five jobs passed in [1614abd CI](https://github.com/MaisySen/Mnet/actions/runs/43785399011), including three complete kernel fixtures with 172/138/158 later loss-profile drops. This does not add user login, device management UI or transport revocation through membership.

## Bounded OIDC round trips (verified source)

Pending OIDC login state is capped at 1,024 entries. Expired states are reclaimed before capacity is checked; a full live table returns 429 with Retry-After rather than evicting active logins or growing without bound. Each state binds the provider instance that started it, so replacing the configured provider cannot finish an earlier provider's pending approval. Expiry equality is rejected. Start/callback support GET only and reject other methods before allocating/consuming state. Callback state remains one-use, including provider denials. Local race regressions cover capacity, reclamation, method restrictions, provider mismatch, unbound/expired states and replay; the existing signed-provider round trip still passes. All five jobs passed in [720e53d CI](https://github.com/MaisySen/Mnet/actions/runs/43786272564), including three complete kernel fixtures with 142/168/128 later loss-profile drops. This is bounded login-state handling, not browser-session account login or a whole-service denial-of-service guarantee.

## Bounded admin sessions and logout (verified source)

The in-memory admin session table is capped at 1,024 entries. Successful password checks reclaim expired entries before allocation; a full live table rejects a new session with 429 rather than evicting active users. Signing in with an existing valid session rotates that token without increasing the table size, and the old token stops working. `POST /admin/api/logout` requires the same session/JSON/origin guard as other mutations, deletes the server-side token and clears the protected cookie. Replaying the old cookie is unauthorized. Expired authorization lookups also remove the stale entry. Local race regressions cover capacity/reclamation, rotation at capacity, failed-password non-revocation, cross-site logout refusal, cookie clearing and old-token replay. All five jobs passed in [9460300 CI](https://github.com/MaisySen/Mnet/actions/runs/43787156366), including three complete kernel fixtures with 153/123/137 later loss-profile drops. Sessions remain process-local and disappear on restart; logout does not revoke device credentials or change mesh transport.

## Dashboard sign-out and real-browser regression (verified source)

The operator dashboard now has Sign out, clears rendered private state after logout and ignores a delayed pre-logout state/ACL response instead of reopening the dashboard. A CSS specificity bug that left the sign-in form visible while signed in is fixed. An isolated real-Chrome fixture runs the actual Go control service with disposable state/profile: signs in, sees its fixture network, signs out, releases an intentionally delayed valid refresh and checks the private UI stays cleared. It also verifies cookie removal and 401 when the old token is replayed. The local fixture passed and signed-in/signed-out screenshots were visually inspected. All five jobs passed in [0c61bcc CI](https://github.com/MaisySen/Mnet/actions/runs/43788090621), including the real-Chrome fixture, corrected unsupported-exit help and three full kernel fixtures with 166/146/156 later loss-profile drops. It uses no live account, user profile or hosted control state and is desktop Chrome proof only.

## Dashboard expiry truth and populated cleanup (verified source)

Key and device expiry display now distinguishes positive time remaining, expired at/before the deadline, no expiry and an invalid timestamp. It no longer converts a future timestamp into a negative "seconds left" value. The new-key dialog no longer claims the credential is shown only once while the admin table still exposes it. The real-Chrome fixture now creates an actual one-hour enrollment key through the dashboard, verifies the populated expiry row and checks exact formatter boundaries. It then signs out with that private row populated and releases the held old state response, asserting the key table and network selectors stay empty. No fixture credentials are printed or captured in screenshots. All five jobs passed in [10c8c1c CI](https://github.com/MaisySen/Mnet/actions/runs/43788935254), including the populated real-Chrome fixture and three full kernel fixtures with 155/158/132 later loss-profile drops. Admin access to stored keys remains an explicit trust boundary, not a one-time-secret design.

## Node-scoped relay presence (verified source)

The admin state now adds `online_by_node`, keyed by node ID rather than public key. The dashboard uses this map and calls the column "Relay connection", with "connected" / "not connected" labels. A missing relay connection is not proof that a direct-connected device is offline. Identical keys in different networks can no longer make another node appear connected or collapse the current relay node count. The legacy public-key `online` map remains for compatibility; it is not a network-scoped presence source. Real WebSocket regressions connect two same-key nodes in different networks, inspect authenticated state/count, disconnect them independently and check snapshot copy safety. All five jobs passed in [a08a67c CI](https://github.com/MaisySen/Mnet/actions/runs/43789815773), including the real-Chrome fixture and three full kernel fixtures with 138/134/139 later loss-profile drops.

## Bounded multi-device collision names (verified source)

Repeated device names now keep the automatic numeric suffix inside the same 32-character validated name bound. A maximum-length request previously grew beyond that bound when another device already used the name. Truncation handles suffix growth past nine collisions and trims an exposed trailing hyphen before appending the suffix. Regression tests enroll fifteen distinct keys with the same maximum-length name, check uniqueness and valid length, keep another network independent, preserve the original name across saved-credential rejoin/reload, and verify failed persistence leaves names/identity/IP allocation unchanged. All five jobs passed in [38bb26f CI](https://github.com/MaisySen/Mnet/actions/runs/43790701519), including the real-Chrome fixture and three complete kernel fixtures with 116/127/145 later loss-profile drops. This is bounded enrollment name correctness, not a fifteen-device running VPN or capacity claim.

## Mesh address allocator bounds (verified source)

New device allocation stays inside usable `100.64.0.0/10` host addresses, excludes the prefix network/broadcast address and wraps a stale, negative or excessive saved cursor without moving existing devices. It skips addresses already used in that network and fails if the bounded pool is exhausted rather than overflowing outside the mesh prefix. Tests cover extreme cursors, a small isolated chooser's full-pool behavior, wrap/collision skipping, persistence/reload and exact failed-write rollback. Small-pool exhaustion tests do not prove millions of enrolled or connected devices. All five jobs passed in [3bc3dca CI](https://github.com/MaisySen/Mnet/actions/runs/43792404527), including the real-Chrome fixture and three complete kernel fixtures with 173/132/154 later loss-profile drops. Existing saved addresses are not migrated or repaired by this change.

## Fail-closed persisted-state shape (verified source)

An existing empty/non-object state file, explicit null required map or null network/node/enrollment-key record now refuses startup with a generic diagnostic instead of behaving like empty state or reaching a later panic. Rejection does not rewrite or delete the original file. Older object-format files with omitted fields still use initialized defaults; tests confirm network creation, enrollment, saved credentials and reload work without inferring identity. This is a narrow shape check, not full semantic validation, corruption repair or durable-host recovery. Tests verify rejection, unchanged file bytes and no record identifiers in the diagnostic. All five jobs passed in [c129350 CI](https://github.com/MaisySen/Mnet/actions/runs/43793287906), including three complete kernel fixtures with 136/146/121 later loss-profile drops. Missing files still start a new empty store, so operators must distinguish a missing ephemeral volume from a verified recovery.

## Private control-state file boundary (verified source)

Control startup now rejects a symlink/non-regular state file before reading it and restricts an existing regular file through the platform-private-file helper. Saves reject a linked/non-regular destination and apply that helper to the unpredictable temporary file before writing secret bytes. Unlike the daemon's dedicated-directory workflow, control does not tighten an arbitrary shared parent folder. Local tests cover existing permissive files, unchanged shared-parent modes, linked read/write refusal, untouched outside targets and failed-write state rollback. All five jobs passed in [da2ab34 CI](https://github.com/MaisySen/Mnet/actions/runs/43794111765), including native Windows/macOS private-file/shape regressions and three full kernel fixtures with 138/145/152 later loss-profile drops. This is not race-free defense against a malicious local administrator swapping path components; trusted private directory placement and OS access control remain necessary.

## Direct Windows control-state DACL assertion (verified native source)

A Windows-specific control regression starts with an Everyone-readable state file, opens it, checks that inheritance is disabled and grants are limited to its owner, LocalSystem and local administrators, then repeats the check after two actual atomic store replacements and reload. It also verifies the shared parent's security descriptor is unchanged and temporary files are gone. All five jobs passed in [bd9dcf7 CI](https://github.com/MaisySen/Mnet/actions/runs/43794863230), including execution of this assertion on native Windows and three complete kernel fixtures with 126/141/129 later loss-profile drops. This checks descriptors and owner access, not an actual second-user access attempt or malicious-administrator resistance.

## Reject broken saved device identities (verified source)

Daemon state loading rejects non-object files, malformed/half key pairs, mismatched private/public keys and saved control credentials without a key pair. EnsureKey also validates existing in-memory material before deciding whether first-run generation is allowed. It never silently replaces those broken identities. Valid saved pairs reload without regeneration/rewrite, while metadata-only legacy state can still generate its first pair. Tests check unchanged rejected file bytes, in-memory refusal without writing, generated-pair reload and metadata compatibility. All five jobs passed in [841d3a6 CI](https://github.com/MaisySen/Mnet/actions/runs/43795711303), including native Windows/macOS identity assertions and three full kernel fixtures with 146/140/144 later loss-profile drops. This does not repair corruption, rotate an identity or prove physical reboot recovery.

## Daemon failed-save rollback (verified source)

If the first identity save fails, EnsureKey now removes the unpublished in-memory pair so a retry cannot mistake it for a durable identity and skip saving. A successful retry is reloaded and checked against the generated pair. Routing-setting save failure also restores the previous live exit/routes/selection exactly, leaving the saved file intact; a later valid change persists correctly. All five jobs passed in [ba15a1d CI](https://github.com/MaisySen/Mnet/actions/runs/43796613946), including native Windows/macOS rollback regressions and three full kernel fixtures with 162/155/150 later loss-profile drops. These changes do not enable exit routing or repair/migrate existing identities.

## Startup configuration save rollback (verified source)

Up and mobile Prepare now restore the prior server/network/device-name settings if initial validation or saving the replacement configuration fails. A failed call cannot leave a different unsaved destination in memory for a later retry. A successfully saved first key pair is kept; this change does not discard a durable identity. Local race tests exercise both entry points with an existing pair and a failing destination, checking prior live configuration, unchanged disk bytes/keys and Down status. All five jobs passed in [086e99c CI](https://github.com/MaisySen/Mnet/actions/runs/43797515391), including native Windows/macOS startup rollback regressions and three full kernel fixtures with 140/123/128 later loss-profile drops. Enrollment that has already changed remote control state is outside this narrow rollback boundary.

## Control API redirect refusal (new source)

The daemon HTTP control client no longer follows redirects. A two-server regression reproduced the old behavior forwarding custom node credential headers and, for 307/308, replaying the enrollment body. New local race tests cover 301/302/303/307/308, same-origin/cross-origin destinations, default/supplied clients, zero requests to redirect destinations, preservation of supplied client configuration and successful direct requests. All redirects now fail, so operators must set the final base URL directly. This is a source finding, not evidence of a live attack. All five jobs passed in [9d6c03d CI](https://github.com/MaisySen/Mnet/actions/runs/43799181639), including native Windows/macOS and three full kernel fixtures with 141/144/167 later loss-profile drops. Downloads and hosted deployment are unchanged.

## Enrolled target binding (new source)

Up and mobile Prepare now reject server/network changes for an existing saved node credential, before configuration writes or network requests. This prevents startup flags from transferring the old credential to a newly selected control server or silently moving the enrolled device. Local race tests cover both entry points, changed server/network/both, unchanged live/disk identity, no requests to either server on rejection and a retry reaching the original server. Fresh unenrolled state may still select its target; server trailing slashes are equivalent, but network selectors compare exactly. Use a separate state directory for another identity. All five jobs passed in [c632d45 CI](https://github.com/MaisySen/Mnet/actions/runs/43799335015), including native Windows/macOS and three full kernel fixtures with 151/143/143 later loss-profile drops. No live changes, downloads or remote enrollment migration.

## Enrollment-response boundary and save recovery (new source)

The control client rejects missing/blank node ID or token in successful join responses before the daemon can overwrite an existing credential. A daemon regression checks unchanged live/disk identity and no published control client after a malformed response. A separate failed-save regression verifies valid remote acceptance remains in memory, no new control client is published before persistence, the old disk state is unchanged and a same-process retry sends the accepted credential and saves/reloads it without rotating the key pair. The save error now explains that enrollment was accepted and storage must be fixed before retry/restart. This does not roll back remote state or guarantee recovery after process exit. All five jobs passed in [c8ff4bb CI](https://github.com/MaisySen/Mnet/actions/runs/43800305333), including native Windows/macOS and three full kernel fixtures with 152/145/136 later loss-profile drops. This is same-process recovery, not a crash-durable transaction.

## Credential-safe diagnostics (new source)

Printable transport failures no longer include request URLs or the underlying transport text that can contain approval/relay credentials. Error cause matching remains available for cancellation and retry classification. The approval wait log points to authenticated local status rather than printing its token-bearing URL. Local tests cover maliciously verbose transport errors, cancellation matching and a real pending join whose local status still offers the approval link without logging its token. All five jobs passed in [c9f1197 CI](https://github.com/MaisySen/Mnet/actions/runs/43801230914), including native Windows/macOS and three full kernel fixtures with 154/142/140 later loss-profile drops. This does not sanitize historical or reverse-proxy logs; no live credential exposure is established.

## Bounded response read (new source)

The control client now reads one byte beyond its existing 4 MiB body bound and explicitly rejects oversized replies instead of silently truncating a valid JSON prefix followed by more bytes. Tests cover an exactly limit-sized valid reply and oversized replies, including trailing whitespace. Response-body read failures use the credential-safe printable error while retaining programmatic cause matching; a failing-reader test also checks body cleanup. All five jobs passed in [8fb969a CI](https://github.com/MaisySen/Mnet/actions/runs/43802190586), including native Windows/macOS and three full kernel fixtures with 131/149/132 later loss-profile drops. The 4 MiB bound already existed; this makes enforcement explicit and does not increase supported fleet size or validate every network-map field.

## Remote error privacy and authorization classification (new source)

Non-success HTTP responses now become status-only errors rather than echoing arbitrary control/proxy JSON messages into daemon logs. Classification occurs before reading a response body, preserving the unauthorized sentinel for malformed or oversized 401 replies. Successful response JSON errors also use a generic printable wrapper while preserving their typed cause. Local tests cover redirect/client/rate-limit/server statuses with credential-echoing and oversized bodies, unauthorized matching and typed decode-error matching. All five jobs passed in [4821002 CI](https://github.com/MaisySen/Mnet/actions/runs/43803217307), including native Windows/macOS and three full kernel fixtures with 137/119/140 later loss-profile drops. This trades remote-body diagnostic detail for safer logs; private server logs remain separate and historical logs are not scrubbed.

## Incomplete saved-enrollment refusal (new source)

Saved credentials now require a non-blank node ID, token, server and network together. Loading or ensuring keys refuses partial/blank enrollment instead of contacting a target with a broken identity. Rejection keeps file bytes and the existing key pair unchanged; valid complete enrollment reloads, and an unenrolled pair remains allowed. Local race tests cover each missing field and blank credentials. All five jobs passed in [929b744 CI](https://github.com/MaisySen/Mnet/actions/runs/43804190569), including native Windows/macOS and three full kernel fixtures with 147/149/143 later loss-profile drops. This is not corruption repair, remote token validation or automatic reenrollment.

## Received authorization-denial withdrawal (new source)

Map/relay 403 is now a separate authorization-denied signal. The daemon withdraws the prior map and changes Up to waiting-approval; a received unapproved map also discards any peers instead of leaving old authorization in place. The existing 401 rejoin path now uses the same withdrawal status handling. Local actual WireGuard IPC regressions cover 403 and unapproved-map responses, peer removal, path-refresh non-restoration and later approved-map/status recovery. HTTP/relay sentinel matching is tested. All five jobs passed in [0aaf471 CI](https://github.com/MaisySen/Mnet/actions/runs/43805223887), including native Windows/macOS denial/recovery IPC tests and three full kernel regression fixtures with 135/128/125 later loss-profile drops. These fixtures did not yet directly inject the new denial case. This does not infer unseen offline revocations or turn transient transport errors into denials.

<a id="kernel-received-denial-extension-fixture-pending"></a>

## Kernel received-denial extension (verified fixture)

The disposable Linux fixture now stops its private control process, marks only its test node b unapproved in the stopped fixture file and restarts the same control endpoint. It requires the running kernel VPN to enter waiting-approval with no peers, fail mesh and LAN reachability, then recover direct access after authenticated reapproval without changing saved identity. This is a fixture-only state injection, not a production unapprove API or a live account change. All five jobs passed in [efaf16e CI](https://github.com/MaisySen/Mnet/actions/runs/43806151062), including three complete kernel fixtures that each directly observed denial/recovery and continued through control-off TCP/loss/cleanup with 141/155/131 later loss-profile drops. Existing IPC denial tests remain verified separately.

## Bounded CLI readiness wait (new source)

`mnet wait [--timeout 60s]` observes authenticated local daemon status until Up with an address, a terminal failure or a bounded deadline. It does not mutate daemon state or change asynchronous Up defaults. Unit tests cover Down/joining/approval/Up transitions, failure/expiry/unknown status, missing address, blocked-request cancellation, approval timeout, HTTP/JSON errors and timeout flag bounds. All five jobs passed in [7b6e9ad CI](https://github.com/MaisySen/Mnet/actions/runs/43808113962), including native Windows/macOS CLI tests and three actual kernel fixture CLI success/failed-startup checks, followed by denial/reapproval, control-off TCP/loss/cleanup with 135/138/140 later loss-profile drops. This is a current-state observation, not per-request completion, peer reachability or physical boot proof.

<a id="cli-approval-timeout-kernel-extension-pending-fixture"></a>

## CLI approval-timeout kernel extension (verified fixture)

The kernel fixture now runs the actual wait command during denied authorization, requires nonzero timeout without changing waiting-approval state or saved identity, then requires success after authenticated reapproval. All five jobs passed in [e15f818 CI](https://github.com/MaisySen/Mnet/actions/runs/43809073253), including three fresh full kernel fixtures with the actual CLI timeout/recovery assertion and 131/143/123 later loss-profile drops. This keeps timeout separate from cancellation of startup or enrollment.

## Machine-readable status (new source)

`mnet status --json` emits one authenticated local status object without human text, preserving the default human output otherwise. Tests cover escaped names, peers, pending approval, standalone JSON decoding, write failures and argument validation. The kernel fixture now parses the actual CLI output and checks readiness fields plus absence of saved secret fields. All five jobs passed in [fcf0605 CI](https://github.com/MaisySen/Mnet/actions/runs/43810178477), including native Windows/macOS CLI tests and three full kernel JSON-status fixtures with 153/160/149 later loss-profile drops. Status can contain a private token-bearing approval URL, so the output is not a share-safe diagnostic bundle.

## Separate account-session boundary (new internal source)

Internal account sessions bind a verified OIDC provider/issuer/subject to one explicit network membership and expose only that principal's approved/unexpired summaries through the existing store query. Every read rechecks membership; provider replacement, expiry and logout deny use. Sessions are capped at 1,024 with expired reclamation and are separate from operator/device credentials. Local tests cover scope, same-email isolation, another member seeing no owned devices, snapshot copies, revocation, logout replay, provider replacement, expiry equality and capacity. All five jobs passed in [661c77a CI](https://github.com/MaisySen/Mnet/actions/runs/43811262859), including native Windows/macOS session tests and full kernel regression fixtures with 138/142/150 later loss-profile drops. No HTTP route used these tokens at that verified revision; newer HTTP plumbing follows.

## Browser-bound account HTTP flow (new source)

Separate account login/logout/own-device endpoints use OIDC state bound to a private browser cookie, exact provider, nonce and requested network. Matching callbacks are one-use, expiring and capped. Verified callbacks require existing explicit membership before issuing a private eight-hour account cookie. Every device-list read rechecks membership and returns only the verified principal's approved/unexpired summaries. Device approval, email labels, admin cookies, device tokens and query parameters cannot create or widen an account session. Logout revokes the server token. Signed-provider HTTP tests cover no-membership denial, wrong-browser/replay, scope, revocation and logout; internal tests cover expiry/provider/capacity and cookie flags. All five jobs passed in [c86ac3b CI](https://github.com/MaisySen/Mnet/actions/runs/43812377082), including native signed-provider account HTTP checks and three full kernel regression fixtures with 155/128/145 later loss-profile drops. At that revision there was no account page; a newer page follows.

## Member account page (new source)

`/account/` provides a separate network-ID sign-in form, own approved/unexpired device table, refresh and server-side sign-out. The table uses text nodes, not HTML from device names. Sign-out clears private rows/input immediately and generation checks prevent a delayed pre-logout response restoring them. The page explains membership setup, that approval is not live connectivity and that sign-out does not disconnect VPN devices. Local real Chrome exercised the signed-provider browser flow, explicit member device render, populated sign-out, delayed-response suppression and logged-out cookie replay denial. Screenshots were inspected. All five jobs passed in [031be71 CI](https://github.com/MaisySen/Mnet/actions/runs/43813517063), including the isolated real-Chrome account proof and three full kernel regression fixtures with 159/153/173 later loss-profile drops. This is not device enrollment, network creation, account/device management or live deployment.

<a id="member-page-edge-state-browser-checks-pending-extension"></a>

## Member page edge-state browser checks (verified extension)

The Chrome fixture now verifies HTML-like device names stay literal text, empty-list messaging, a denied session clears private rows, a failed logout does not claim success or restore rows, and a 390px viewport has no horizontal overflow. It then finishes the real server logout/replay test. All five jobs passed in [229c0a3 CI](https://github.com/MaisySen/Mnet/actions/runs/43814532649), including the actual Chrome edge-state step and full kernel regression fixtures with 138/142/127 later loss-profile drops. Narrow/empty screenshots were inspected. Rendering/denied/empty responses are browser-local fixtures, while initial OIDC login and final logout still use the real isolated server. This is not physical mobile proof.

## Provider replacement account revocation (new source)

Replacing or disabling the configured OIDC provider now clears all account sessions and pending account logins. Restoring the old provider object cannot revive them. Account issuance, pending-login creation and reads serialize against provider changes. Keeping the identical provider pointer leaves valid sessions alone. Local tests cover disable/restore, pending/live removal, no revival, scope and existing flow checks. All five jobs passed in [b455910 CI](https://github.com/MaisySen/Mnet/actions/runs/43815622508), including native account checks, real Chrome member proof and full kernel regression fixtures with 135/136/153 later loss-profile drops. This is source behavior only; no live provider configuration was changed.

## Account sign-in recovery page (new source)

Failed/expired account callbacks now return a generic browser recovery page with a same-site return link, retaining the appropriate rejection status. It does not echo provider errors, codes, state, principal or membership details. It warns that an older account session may remain active and that retrying does not grant membership/enroll devices. Local HTTP and real Chrome checks verify the private recovery text and return navigation; the screenshot was inspected. All five jobs passed in [fa00aca CI](https://github.com/MaisySen/Mnet/actions/runs/43816760633), including native checks, real Chrome recovery navigation and three kernel regression fixtures with 118/108/144 later loss-profile drops. No live provider/account was changed.

<a id="two-device-account-scope-browser-extension-pending"></a>

## Two-device account scope browser extension (verified)

The real signed-provider fixture now includes two owned devices plus same-email/different-subject, different-network, different-issuer and expired records. The actual account JSON and rendered table must contain exactly the two owned approved/unexpired devices, even with attempted scope-widening query parameters. All five jobs passed in [7299060 CI](https://github.com/MaisySen/Mnet/actions/runs/43817883961), including real Chrome scope checks and full kernel regression fixtures with 155/123/147 later loss-profile drops. Desktop/390px screenshots were inspected. This is authenticated account-summary scope proof, not two new physical running VPN devices or fleet capacity.

## Operator membership inspection (new source)

GET `/admin/api/memberships?network_id=...` now returns only explicit grants for an exact existing network to an authenticated operator session. The response is sorted and copied, no-store and contains private issuer/subject identifiers. It does not expose approval provenance or infer membership, and account/device tokens cannot use it. Existing guarded POST grant/revoke behavior remains separate. Local tests cover network scoping, stable order, copies, authentication and revoked grant removal. All five implementation jobs passed in [c5afa77 CI](https://github.com/MaisySen/Mnet/actions/runs/43819097518). A later source change adds read-only dashboard inspection, not grant/revoke controls. Actual local Chrome tests cover scoped reads, empty grants, HTML-as-text and stale-response suppression across network change/logout; all five jobs passed in [e25b70d CI](https://github.com/MaisySen/Mnet/actions/runs/43819448319), including actual Chrome and native credential separation; kernel fixture loss-profile drops were 163/127/153.

## Membership inspection response checks (new source)

Reject malformed/null list or row data and wrong-network rows before rendering. Failure removes old rows and shows only a generic retry message. Local Chrome checks include failure then actual-server retry, invalid responses and reversed same-network request completion. Edge responses are browser-local fixtures; all five jobs passed in [c834830 CI](https://github.com/MaisySen/Mnet/actions/runs/43820460941), with 157/134/143 kernel loss-profile drops. The initial 90f633b run failed a separate global trace-test race, tracked below. No membership writes or live changes.

## Trace test isolation (verified source)

[90f633b CI](https://github.com/MaisySen/Mnet/actions/runs/43820313703) detected a global tracing flag write in a test overlapping a prior TCP session writer. A later green full run does not close it. Each new mux now captures its tracing option before its loops start; unit fixtures set only their own unstarted mux. Thirty local trace/TCP race repetitions, the full race suite and vet pass. All five jobs passed in [03b55a6 CI](https://github.com/MaisySen/Mnet/actions/runs/43821694030) and [b3f313d CI](https://github.com/MaisySen/Mnet/actions/runs/43821716633), the latter including 30 Linux trace/TCP race repetitions and native three-repetition trace/TCP tests. Three complete kernel regressions passed with 152/185/158 later loss-profile drops. Opt-in bounded metadata-only tracing remains unchanged in purpose; no live service or transport change is claimed.

## Confirmed operator membership removal (new source)

The dashboard can now remove only a previously inspected exact membership tuple after a target/scope confirmation. This closes account queries, not device credentials or mesh traffic. Cancel does not write. Success rereads the actual list; an uncertain response does not claim success and asks for another inspection before retry. Local real Chrome tests actual removal, cancellation and simulated uncertain-response recovery. All five jobs passed in [52e2c38 CI](https://github.com/MaisySen/Mnet/actions/runs/43823084397), including actual Chrome and three complete kernel regressions with 131/133/139 later loss-profile drops. No create-grant control, identity inference or live membership changes.

## Membership removal uncertain-commit proof (fixture extension)

Local real Chrome now commits the actual disposable POST but drops its response, then requires an uncertain message and an actual GET showing the grant absent. No automatic retry write is made. Extra checks invalidate a retained old row callback and the selection during confirmation; neither can revoke membership. All five jobs passed in [3fd47cf CI](https://github.com/MaisySen/Mnet/actions/runs/43824315289), including the actual-Chrome extension and three complete kernel regressions with 138/156/161 later loss-profile drops. No live changes.

## Operator removal account/node boundary (fixture extension)

A signed-provider HTTP test now checks the actual operator removal endpoint: rejected cross-origin removal leaves an active account query usable; accepted removal denies it without changing the original approved node's map authentication. Local focused three-repetition and full race/vet checks pass. All five jobs passed in [f81b124 CI](https://github.com/MaisySen/Mnet/actions/runs/43825558997), including native account HTTP cases and three kernel regressions with 129/123/150 later loss-profile drops. No production API or live membership changes.

## Member entry from the landing page (new source)

The service landing page now separates the member account link from operator administration and explains that login neither enrolls a device nor grants membership or proves connectivity. The local real-Chrome fixture starts at the landing page, follows its actual member link and completes signed-provider login. All five jobs passed in [302e0a6 CI](https://github.com/MaisySen/Mnet/actions/runs/43826840257), including actual-Chrome entry navigation and three complete kernel regressions with 157/157/150 later loss-profile drops. No provider/deployment changes.

## Member response validation (new source)

Validate the complete device-summary list and ID/name/address types before rendering. Malformed/null rows cannot create partial output or false empty success. Local Chrome tests browser-local malformed responses and reversed refresh completion, keeping the latest result. Actual OIDC login and initial device reads stay server-backed. Full race/vet checks pass. [3089c84 CI](https://github.com/MaisySen/Mnet/actions/runs/43828177972) failed dashboard Chrome startup before the account step, while native/session/kernel jobs passed. A harness-only follow-up retains bounded startup diagnostics, avoids shared-memory dependence and allows 30 seconds for discovery. Both local browser fixtures pass. All five jobs passed in [f1e98c1 CI](https://github.com/MaisySen/Mnet/actions/runs/43829486186), including both actual browser steps and three kernel regressions with 135/134/142 later loss-profile drops. The original Chrome startup cause remains unknown. No live changes.

## Account logout uncertain-commit proof (browser extension)

Local actual Chrome now signs in again, commits the real fixture logout but drops its response, then checks private rows stay cleared without a false confirmation. Old-token replay fails and an idempotent actual logout retry confirms sign-out. All five jobs passed in [ec2892d CI](https://github.com/MaisySen/Mnet/actions/runs/43830783982), including the actual account browser step and three complete kernel regressions with 139/155/142 later loss-profile drops. No production logout or live account changes.

## Account login rejected-input allocation proof (fixture extension)

Local repeated handler tests verify malformed/missing/null/wrong-type/unknown-field/trailing/oversized input allocates no pending flow, session or cookie. Valid-shaped known/unknown network IDs share start behavior and create only pending flows, not account sessions. All five jobs passed in [371c558 CI](https://github.com/MaisySen/Mnet/actions/runs/43832312077), including native account cases and three kernel regressions with 163/141/169 later loss-profile drops. No production/live account changes.

## Unambiguous account login selector (new source)

Require exactly one case-sensitive `network_id` field rather than accepting JSON duplicate or alternate-case selectors. Reject before any state/cookie/session allocation. All five jobs passed in [43538fc CI](https://github.com/MaisySen/Mnet/actions/runs/43833820901), including native account/state tests and three kernel regressions with 155/172/141 later loss-profile drops. No live/provider changes.

## Unambiguous membership mutation selectors (new source)

Require the four exact case-sensitive membership POST fields once each. Reject duplicate or alternate-case principal/network/decision input before mutation, keeping existing type/body-size/trailing checks. All five jobs passed in [4804938 CI](https://github.com/MaisySen/Mnet/actions/runs/43835322107), including native membership cases and three complete kernel regressions with 140/172/149 later loss-profile drops. No live membership changes or new authority.

## Unambiguous private membership query (new source)

Require one exact `network_id` query field for private operator grant reads. Reject duplicate/unknown/alternate-case selectors and malformed encoding before listing grants. All five jobs passed in [8d6727d CI](https://github.com/MaisySen/Mnet/actions/runs/43836834052), including native cases and three kernel regressions with 132/121/138 later loss-profile drops. No live changes.

## Member network context (new source)

Show the authenticated session's exact network ID beside its device list and include it in the same authorized summary response. It is not chosen from query/form input and clears on denial/sign-out. Tests cover query widening, revoked credentials revealing no context and actual browser display/cleanup. All five jobs passed in [a19afcf CI](https://github.com/MaisySen/Mnet/actions/runs/43838497515), including native account tests, actual Chrome and three kernel regressions with 141/135/152 later loss-profile drops. No principal/role disclosure or live changes.

## Member context cleanup edge checks (fixture extension)

Check network context clears with private rows on denied/malformed responses and uncertain logout, and missing/null/wrong-type/empty network IDs cannot render a signed-in member view. All five jobs passed in [fe97e6c CI](https://github.com/MaisySen/Mnet/actions/runs/43840039637), including actual Chrome and three full kernel regressions with 143/153/155 later loss-profile drops. Edge responses are browser-local fixtures, not a live account change.

## Explicit operator membership grant form (new source)

Manual exact issuer/subject entry from trusted provider records, required acknowledgement and full target confirmation before the existing guarded POST. No email/approval inference. Actual local Chrome checks cancellation, unchecked acknowledgement rejection, confirmed grant/list refresh and cleared private fields. All five jobs passed in [618d602 CI](https://github.com/MaisySen/Mnet/actions/runs/43841705310), including actual dashboard Chrome and three kernel regressions with 183/162/136 later loss-profile drops. No live grant or new operator privilege model.

## Explicit grant uncertain-response proof (fixture extension)

Actual local Chrome checks network-context invalidation prevents a grant after confirmation, a committed grant with a lost response is settled by inspection without another write, and private draft inputs/acknowledgement clear on sign-out. All five jobs passed in [50646a5 CI](https://github.com/MaisySen/Mnet/actions/runs/43843273639), including actual dashboard Chrome and three kernel regressions with 131/146/132 later loss-profile drops. Test-only, no live grant.

## Reviewed account setup/removal browser journey (fixture extension)

Start without membership, create it through the reviewed operator form, follow the landing member link, complete signed-provider login and verify two owned summaries. Remove the grant through the actual operator UI, require 401 for the active member query and a cleared sign-in page. All five jobs passed in [5e6e406 CI](https://github.com/MaisySen/Mnet/actions/runs/43844911937), including the actual journey and three full kernel regressions with 149/131/174 later loss-profile drops. Disposable records only, no live grant or physical-device proof.

## Read-only Linux saved-state service unit (new source)

Add `mnetd -service print-unit` on Linux: generate only a reviewed systemd unit from a stable executable path, explicit dedicated absolute state directory and literal interface name. Reject unsafe expansion/paths and enrollment/secret/routing/session overrides; no install/enable/start or identity writes. Local repeated generator tests, actual CLI output plus `systemd-analyze verify`, full race/vet and cross-builds pass. All five jobs passed in [c3caba0 CI](https://github.com/MaisySen/Mnet/actions/runs/43846988647), with three full kernel regressions (117/139/135 loss-profile drops). Not boot/reboot or actual systemd VPN proof.

## Linux systemd saved-state VPN lifecycle (verified)

The first kernel CI repetition opts into a unique runtime systemd test unit generated from the saved enrollment. Require authenticated readiness, unchanged identity/IP, direct VPN and separate LAN reachability after start, clean stop/start and forced-crash recovery. Production ExecStart stays unchanged; network namespace and hosts-file mounts are fixture-only. Unit cleanup precedes namespace teardown. All five jobs passed in [6fc9839 CI](https://github.com/MaisySen/Mnet/actions/runs/43847999930), with both actual systemd stages and three full kernel regressions (141/134/136 later loss-profile drops). No boot/reboot or enabled/live-host installation claim.

### Clean process shutdown listener completion (new source)

Preparing actual systemd validation reproduced a clean-exit ordering bug: a stopped offline daemon returned zero but left its Unix socket file in 30/30 fresh-process checks. The new in-process regression failed before the fix. Console/service shutdown now waits for the local API goroutine after cancellation and Down. Thirty race-test repetitions (ten lifecycles each) and 30 fresh actual process checks pass locally with no socket remnants; full source/native checks passed in [6fc9839 CI](https://github.com/MaisySen/Mnet/actions/runs/43847999930), including 30 macOS repetitions and Windows SCM lifecycle. This is clean process shutdown proof, not forced-crash file cleanup or physical boot proof.


## Linux daemon state ownership (verified)

Reject duplicate Linux `mnetd` processes for the same private state directory before identity/API setup. Stable private no-follow regular-file flock rejects aliases; descriptor close/crash releases ownership without deleting the lock inode. Repeated race and actual-process checks preserve the first API/socket/token and allow clean/crash restart; all five jobs passed in [9b6c459 CI](https://github.com/MaisySen/Mnet/actions/runs/43849057244), including actual process/active API preservation and systemd VPN recovery, plus three full kernel regressions (158/157/148 drops). Other platforms/mobile do not gain the guard. No live device state changed.

## Read-only macOS launchd configuration (verified)

Add `-service print-plist` on Darwin, generating exact saved-state argv with an explicit canonical `utunN`, RunAtLoad, failure-only KeepAlive, throttling and decimal umask 63. Shared conservative path/override validation keeps secrets/enrollment/routing/session arguments out of both generated service formats. Repeated local XML/generator tests, full race/vet/cross-builds pass. All five jobs passed in [f2862f7 CI](https://github.com/MaisySen/Mnet/actions/runs/43851053165), including actual native CLI/exact plist/plutil/no-state-write checks and three full kernel regressions (170/142/156 loss drops). No install/load/start effects, no actual launchd/VPN/boot proof.

## Actual macOS launchd offline lifecycle (verified)

Disposable native root CI generates a unique-label system job with unchanged production argv/settings, then checks actual launchd offline authenticated API startup, automatic SIGKILL recovery/new PID/same token, unload/reload/final process/socket/job cleanup. No production label or persistent enable/disable configuration touched. All five jobs passed in [586062e CI](https://github.com/MaisySen/Mnet/actions/runs/43852789042), with explicit native lifecycle logs and three full Linux kernel regressions (152/133/129 later drops). This is offline service-manager proof only, not enrollment, actual VPN or OS boot/reboot.

## macOS daemon state ownership (verified)

Extend the stable private no-follow regular-file flock guard from Linux to macOS before console/service identity/API setup. Native repeated lock/alias and actual-process duplicate/API-preservation/crash-release tests added, followed by launchd lifecycle with the guard. Full local race/vet/cross-builds and Linux process script pass. All five jobs passed in [0e4d592 CI](https://github.com/MaisySen/Mnet/actions/runs/43854588310), including native ownership/process and actual launchd lifecycle; three full Linux kernel regressions176/154/159 later drops. Windows/mobile unaffected.

## Actual macOS kernel utun setup (verified test extension)

One fresh real utun node against a disposable loopback control plane: assert assigned kernel address/MTU/mesh route, authenticated Up, Down/Up, saved-state process restart and final interface/route/socket cleanup. Absent interface and no preexisting mesh-range route required; defaults unchanged. All five jobs passed in [310bf59 CI](https://github.com/MaisySen/Mnet/actions/runs/43856374974), including explicit native kernel setup/teardown and three full Linux kernel regressions (135/137/143 loss-profile drops). Not peer VPN traffic, actual two-host networking or OS reboot proof.

## Enrolled macOS launchd kernel lifecycle (verified fixture extension)

Extend real single-node utun validation through the generated saved-state launchd job: bootstrap, forced-crash automatic recovery/new PID, unload/reload, stable kernel address/MTU/route/node/key/token/IP and final job/process/socket/interface/route teardown. No persistent host installation/enablement. Strengthen fixture preflight to refuse all parsed overlapping non-default IPv4 mesh routes. All five jobs passed in [3960f8b CI](https://github.com/MaisySen/Mnet/actions/runs/43858139526), including native kernel/launchd recovery and three Linux kernel regressions (172/124/148 drops). No encrypted peer traffic or OS boot/reboot claim.

## macOS kernel peer TCP (verified fixture extension)

Add a proof-only userspace WireGuard peer with no OS TCP listener. Native OS TCP through real utun must deliver 4MiB with receiver SHA256 ACK initially and after Down/Up, saved process restart and launchd bootstrap/crash/reload. Same-host hybrid fixture only; no two-kernel-host/public-internet/physical-boot or direct/offline-control claim. All five jobs passed in [a4ac5de CI](https://github.com/MaisySen/Mnet/actions/runs/43860049583), with native kernel peer TCP and full Linux regressions (150/144/137 drops).

## macOS bidirectional direct TCP (verified fixture extension)

Require 4MiB both ways with both receiver SHA256 ACKs at every recovery stage. Assert a live non-relay endpoint, stop/await disposable control/relay and require three fresh bidirectional TCP transfers without it. All five jobs passed in [e64d449 CI](https://github.com/MaisySen/Mnet/actions/runs/43861794260), including native bidirectional/offline-control transfer logs and three Linux kernel regressions (134/142/133 drops). Same-host hybrid kernel/userspace only, not two kernel hosts/public internet/NAT traversal/long-offline or boot proof.

## macOS received denial and reapproval (verified fixture extension)

Force received authorization denial using only a stopped disposable control snapshot. Running kernel daemon must withdraw peers, report waiting-approval and fail three fresh TCP connects. Reapproval must restore bidirectional 4MiB hash/ACK, same identity/IP/API token and no stale approval link. All five jobs passed in [bbb8bb8 CI](https://github.com/MaisySen/Mnet/actions/runs/43863430835), including native denial/reapproval and three Linux kernel regressions (145/127/159 drops). Not unseen offline revocation or two physical hosts.

## macOS known expiry offline enforcement (verified fixture extension)

Fresh generated launchd Up consumes a 45-second future key expiry from its disposable control. Require direct bidirectional traffic before the deadline after control/relay stops, then local key-expired/no peers and three failed fresh TCP connects without control returning or saved identity changes. All five jobs passed in [7e573f0 CI](https://github.com/MaisySen/Mnet/actions/runs/43865116996), including native offline expiry and three Linux kernel regressions (141/142/133 drops). Not unseen offline revocation, long-duration or two-kernel-host proof.

## Automatic macOS utun startup (verified source)

Use Darwin default utun, resolve/validate the actual assigned kernel name before configuring it, expose/clear status interface, and allow automatic utun in generated launchd argv. Keep explicit-interface and non-Darwin behavior. Add native CLI default checks and a second full kernel/peer/recovery/denial/expiry fixture omitting ifname flags. Repeated local name/status/generator race tests, full race/vet and cross-builds pass; all five jobs passed in [a4eae56 CI](https://github.com/MaisySen/Mnet/actions/runs/43867041361), with both explicit/automatic full native kernel/peer/recovery/denial/expiry fixtures and three Linux regressions (153/147/163 drops). Not physical boot or two kernel hosts.

## Invalid managed macOS interface early refusal (verified source)

Reject malformed managed utun requests in the constructor before saved identity loading or enrollment. Keep unmanaged mobile/proof and non-Darwin behavior. Repeated local validation race tests/full race/vet/cross-builds pass. Native constructor and actual process tests require no identity/token/socket creation; [e1ce7fc CI](https://github.com/MaisySen/Mnet/actions/runs/43868888841) passed new native refusal checks and both valid kernel modes but failed the old offline teardown test due to hardcoded Linux mnet0 on Darwin. Correct that test to the platform default and surface early exits; thirty local race repetitions pass. Corrected [43190c8 CI](https://github.com/MaisySen/Mnet/actions/runs/43870595932) passed all five jobs, including thirty native clean-stop repetitions and both full kernel modes; Linux regressions135/156/150 drops. The earlier run remains failed.

## Human status actual interface (verified source)

Show actual managed interface in ordinary status without inventing one for older daemons or Down. Preserve JSON actual name. Repeated local CLI cases/full race/vet/cross-builds pass; native fixtures now compare actual human/JSON CLI with live kernel name/address after startup/recovery. All five jobs passed in [60e7adc CI](https://github.com/MaisySen/Mnet/actions/runs/43872470943), including both native kernel modes and three Linux regressions (123/141/128 drops). Interface existence alone is not peer readiness.

## Android startup configuration preflight (verified JVM policy)

Validate an immutable saved configuration before node creation: refuse missing server/network and unsupported legacy exit selection with safe fixed errors. Remove dormant default-route setup. A refused VPN establish now uses full failure cleanup. Local JVM policy tests and Android34 resource/full Java compile against existing bindings pass; [5105980 CI](https://github.com/MaisySen/Mnet/actions/runs/43874486837) passed all five jobs; actual Android runtime/always-on/reboot unverified. No new APK/AAB published.

## Android VPN fixed general logs (verified source policy)

Remove private server/network/IP, full status JSON and exception stacks from general VPN logs. Preserve fixed lifecycle logs and detailed private app status. Source-only log policy regression and full Android34 Java compile pass locally; [d4ba818 CI](https://github.com/MaisySen/Mnet/actions/runs/43876328009) passed all five jobs, including Android policies and kernel regressions140/126/154. Not runtime log capture. Preceding5105980 also completed all five. No new APK/AAB published.

## Android single-worker ownership (verified JVM policy)

Keep a process-wide worker ticket through cancellation until actual exit. Refuse overlapping replacement, check canceled publication/prepare/establish checkpoints, keep local node references and compare shared-node identity on cleanup. Local JVM stale/canceled ownership plus100 x16 contender tests and Android34 Java compile pass. Cross-language cancellation before a blocking Go call remains open; no physical runtime/always-on claim. All five jobs passed in [9c05393 CI](https://github.com/MaisySen/Mnet/actions/runs/43878415619), including JVM worker policy and three Linux regressions154/161/128. No APK/AAB published.

## Permanent node disposal (verified native source)

Add shared/mobile Close that cannot be revived by later Prepare/Up/tunnel injection; recheck disposal before Up context publication. Android worker stop/finally uses Close; rejected mobile start paths close consumed tunnel adapters. Repeated local cancellation/restart/FD tests and fresh arm64 AAR/full Android34 Java compile pass, not published artifacts or physical runtime. All five jobs passed in [3932c31 CI](https://github.com/MaisySen/Mnet/actions/runs/43880900442), including native cancellation and kernel regressions120/138/154. Stop/Down remain reusable.

## Pending injected tunnel ownership (verified native source)

Fix two reproduced leaks: Close before Up left an injected tunnel open, and another injection silently replaced it. Serialize with lifecycle, refuse nil/pending replacement, transfer ownership at device creation, close pending on Down/Close and allow a new injection after Down. Repeated local race/full suite/vet/cross-builds pass; all five jobs passed in [7ddee3f CI](https://github.com/MaisySen/Mnet/actions/runs/43883114265), including ten native macOS/Windows repetitions and kernel loss runs159/139/125. No APK/AAB published.


## Android API-level entry points (verified JVM/source policy)

The app declares minSdk24 but used API26 notification-channel calls and the flags receiver overload without lower-version paths. A shared helper now uses legacy low-priority notifications on API24/25 and creates/reuses channels on API26+. Both VPN and session-host notifications use it. Both activity status receivers use a signature-only app permission on every version; API33+ additionally uses RECEIVER_NOT_EXPORTED. The legacy path is not an unprotected receiver.

The real helper passes an API24-36 branch matrix compiled against API-checking JVM fakes. Source checks require both receiver/notification call sites and the manifest permission. This is fake/source coverage, not framework execution. All five jobs passed in [d09bf3f CI](https://github.com/MaisySen/Mnet/actions/runs/43885644442), including the JVM-fake matrix. A freshly rebuilt current-source arm64 Go AAR, every Java source/resource against Android34, and min-api24 dex compilation pass locally. Other ABIs, actual Android24/25 startup, current Android VPN/session behavior, consent, always-on and reboot remain unverified. No APK/AAB published.

API basis: [Notification.Builder constructors](https://developer.android.com/reference/android/app/Notification.Builder), [Context receiver overloads](https://developer.android.com/reference/android/content/Context) and [signature permissions](https://developer.android.com/guide/topics/permissions/defining).


## Android projection-stop lifecycle (verified JVM/source policy)

Target34 session hosting lacked the MediaProjection onStop callback required before virtual-display creation. A ProjectionGuard registers first and handles app/system stop once, unregistering without recursive notifications. System capture stop now stops the host, disables session input, drops retained frames and releases display/reader/projection/thread/foreground state. Setup failures use the same cleanup. Duplicate starts do not consume another consent token; the service is non-sticky because projection consent cannot be replayed. The host worker checks cancellation under a lock shared with teardown; teardown releases that lock before waiting for Go workers. Only a successfully started host is stopped. The hosting activity also uses the legacy startService entry point below API26.

All five jobs passed in [841b83b CI](https://github.com/MaisySen/Mnet/actions/runs/43887988825). JVM fakes cover callback-before-display, null refusal, external/app-stop idempotence and100 concurrent stop races. Source checks cover service callback order, release paths, non-sticky/duplicate-start policy and retained-frame gates. All Java sources compile against Android34 with the recently rebuilt current-Go arm64 AAR; min-api24 dex compilation passes. These checks do not run Android, grant consent, capture a screen or exercise the actual Java/Go host teardown. Rotation/resizing, system stop/lock, repeated consent/start/failure and physical session/VPN tests remain open. No new APK/AAB published.

API basis: [Android projection lifecycle](https://developer.android.com/media/grow/media-projection), [MediaProjection callback requirement](https://developer.android.com/reference/android/media/projection/MediaProjection) and [Context service entry points](https://developer.android.com/reference/android/content/Context).


## Mobile host ownership and late consent (verified native loopback)

A fresh regression failed before the fix: StopSessionHost on an unrelated Node closed another node's process-global listener. A host run now owns its listener, pending accepted connection and active session under an explicit Node identity. Only that owner can stop it. Stop closes accepted connections even while handshake/consent blocks; a late consent response cannot publish a session. An old worker's cleanup cannot remove a replacement run. Stopping active host workers happens outside the shared mutex. Node Stop/Close also stop their owned host; Close permanently refuses later host publication. This remains one process-wide mobile host, not one simultaneous host per node.

Thirty local race repetitions cover wrong-node stop isolation, a real loopback session handshake blocked on consent, immediate accepted-connection closure, late consent/old-run exit with replacement survival, disposed-node refusal and active session capture/mux/worker shutdown. Full fresh race suite/vet/Darwin/Windows builds pass; all five jobs passed in [5647bf6 CI](https://github.com/MaisySen/Mnet/actions/runs/43890650925), including30 native macOS/Windows loopback repetitions. A freshly rebuilt current-source arm64 Android AAR compiles all app Java and min-api24 dex. These are engine loopback/build checks, not Android VPN/capture/consent or physical Java/Go teardown proof. App callbacks already blocked in user code cannot be forcibly canceled; the pending transport is closed and the old worker exits when the callback returns. No APK/AAB published.


## Mobile host continues after peer refusal (verified native loopback)

A fresh real-loopback regression reproduced an ordinary-use failure: refusing one session terminated the host listener, preventing a later approved viewer. A failed accepted-peer handshake is now distinguished from a listener failure. The accepted connection is closed and the owner keeps accepting unless it was stopped; true listener errors still end that run. A malformed peer follows the same cleanup path.

Thirty local race repetitions pass a refused peer, malformed peer, then approved session on one listener, plus previous owner/late-consent/active-stop cases. Full fresh race/vet/cross-build and current-source arm64 AAR/full Java/min-api24 dex checks are recorded locally; all five jobs passed in [d721025 CI](https://github.com/MaisySen/Mnet/actions/runs/43892895603), including30 native macOS/Windows mobile repetitions. No Android framework, physical capture, public-internet load or malicious-peer resilience claim. This does not add a handshake timeout or prevent a connected silent peer from waiting for its first frame. No APK/AAB published.


## Mobile host hello deadline (verified native loopback)

Mobile accepted connections now have a15-second initial hello deadline. A valid hello switches to a70-second consent/reply transport window, allowing the Android prompt's existing60-second wait. After an accepted handshake, the deadline is cleared before active-host setup. A silent peer no longer occupies the initial read forever; timeout closes that accepted connection and hosting continues. This bounds transport I/O, not the duration of an already-blocked application callback.

Thirty local real-loopback race repetitions use a short injected hello deadline to require server-side silent-peer closure, later approved-peer recovery and an active mux surviving beyond the short hello deadline. Removing deadline enforcement makes the regression fail. Full fresh race/vet/Darwin/Windows cross-builds pass, with current-source arm64 AAR/full Java/min-api24 dex build checks. All five jobs passed in [d5522ed CI](https://github.com/MaisySen/Mnet/actions/runs/43895158992), including30 native macOS/Windows mobile repetitions. This is not public-internet denial-of-service, concurrent-client fairness or Android framework/capture proof. No new APK/AAB published.


## Mobile viewer transport ownership (verified native in-memory transport)

After its existing10-second TCP dial, a mobile viewer now gets a70-second session hello/reply I/O deadline. Failure closes the connection and removes its ownership entry. Acceptance clears the deadline before active viewing. A Node tracks its pending and active viewer connections; Stop closes them without permanently disposing the node, while Close also prevents later viewer publication. Another node's stop does not close them. Callback delivery follows mux closure and removes the entry. This does not interrupt a TCP dial already in progress; its existing10-second limit still applies, and a disposed node refuses the returned connection.

Thirty local race repetitions use in-memory full-duplex net.Pipe transports for silent-host timeout/closure, Close during a blocked reply, disposed-node refusal, active deadline clearing, unrelated-node isolation and owner-stop/one close callback. Earlier mobile host tests continue using actual OS loopback TCP. Full fresh race/vet/Darwin/Windows builds and a newly rebuilt current-source arm64 AAR/full Java/min-api24 dex build pass. All five jobs passed in [e12ce56 CI](https://github.com/MaisySen/Mnet/actions/runs/43897494731), including30 native macOS/Windows mobile repetitions. This does not test Android Activity destruction/reconnect callbacks, physical viewing, screen decode or framework/VPN lifecycle. No new APK/AAB published.


## Android viewer attempt lifecycle (verified JVM/source policy)

An Activity-local attempt gate refuses overlapping connects and scopes callbacks/publication to one attempt. A viewer returned after destruction or after an earlier close is rejected and closed, rather than published into the dead Activity. Main-thread transitions deduplicate reconnect timers; stale frame/chat/closed callbacks cannot affect a replacement. Send workers keep the selected viewer reference rather than reading a later replacement. Destruction permanently closes the gate, closes its current viewer and removes only the retry runnable, leaving late queued publication cleanup able to close its returned handle.

Local JVM tests cover exclusivity, stale callbacks/publication, replacement isolation, permanent close and1000 concurrent publish/destroy races. Source checks require Activity wiring and reject removing every queued handler callback. Every Java source compiles against Android34 with the current-Go arm64 AAR, and min-api24 dex compilation passes. [7a560ee CI](https://github.com/MaisySen/Mnet/actions/runs/43899740458) passed all five jobs, including the JVM gate/source logs. These are JVM policy/source/build checks, not Android Activity execution, reconnect/screen-decode/rotation or physical viewing proof. A connect already waiting on the Go handshake is not canceled by Activity destruction alone; its returned handle is discarded, with the Go reply timeout as the bound. No new APK/AAB published.


## Android exact-request host consent (new source, CI pending)

The old process-global pending answer/latch let a stale dialog answer a later peer request, and an old worker could read a replacement latch. A consent broker now creates an immutable request ID and owner for each prompt. The dialog sends that exact ID for allow/refuse/cancel; expired, canceled or already answered IDs are ignored. A worker waits on its own request. Stop cancels only its service's request, and an old waiter's final cleanup cannot clear a replacement. Missing/stale request broadcasts do not show a new dialog. Existing explicit auto-accept behavior is unchanged.

Local JVM tests cover overlapping-prompt refusal, stale dialog/stop/worker isolation, exact first answer, timeout and 1000 concurrent answer/cancel races. Source checks require ID wiring at every dialog answer and owner-scoped cancellation; full Android34 Java/min-api24 dex compilation passes against current-Go arm64 bindings. [e86a1bc CI](https://github.com/MaisySen/Mnet/actions/runs/43901980153) has four successful jobs; native macOS was canceled before any steps/log and the run is not all-five verified. This does not execute an Android dialog, verify user identity or establish physical capture/consent behavior. A missing UI still times out closed after 60 seconds. No new APK/AAB published.


## Android host-run auto-accept scope (verified source/build policy)

Auto-accept was a process-global flag, which could remain true after a host run and disagree with a newly created unchecked switch. It is now an instance setting defaulting false, carried only by the explicit start intent and cleared on stop. HostingActivity snapshots the switch when requesting screen consent, prevents overlapping capture requests and resets it after the result. A recreated Activity without that pending snapshot defaults false. The switch now says "Auto-accept viewers on next hosting start"; changing it does not change an already running host. Use Stop hosting to revoke the current run, then start again with the desired setting.

Source checks require default-false intent handling, stop/reset and request snapshot wiring. Full Android34 Java/min-api24 dex compilation and existing JVM consent/viewer/projection policies pass. All five jobs passed in [aa728e6 CI](https://github.com/MaisySen/Mnet/actions/runs/43904383406). At that revision the auto-accept wiring had source coverage, not its own executed Activity/service test. The changed switch label/layout is not inspected in an actual Android UI. Physical consent, rotation/recreation, live UI and capture remain unverified. No APK/AAB published.


## Selected Android service framework simulation (verified30 cases)

A repeatable Maven/Robolectric4.18 harness now executes the real selected HostSessionService/SessionConsent/ProjectionGuard/VpnPlatform Java sources on simulated API24/25/26/33/34. Twenty cases passed locally and in all-five [e2d03a6 CI](https://github.com/MaisySen/Mnet/actions/runs/43907146698): notification/channel construction plus receiver registration, non-sticky restart/stop, invalid capture-consent setup cleanup and an actual service consent wait canceled by stop. CI runs the same script; dependencies are pinned and temporary test sources are copied from the current checkout rather than maintained duplicates.

This is framework simulation, not an Android emulator/device. Go Node, VPN entry and accessibility are explicit fakes; manifest processing is disabled. It does not prove real signature-permission enforcement, valid projection capture, Go JNI teardown, Activity dialogs/pixels, auto-accept UI flow, rotation, always-on or physical boot. The auto-accept label/layout remains visually unverified in Android. See [harness setup and exact limits](../android/framework-tests/README.md). No production source, APK/AAB or live service is changed by this test harness.


## Service consent framework extension (verified simulation)

The same framework simulation passed30 cases locally and in all-five [5db95ec CI](https://github.com/MaisySen/Mnet/actions/runs/43909538787). Two added tests per API execute actual host service consent broadcasts and answers: refusing one request then trying its old ID against a new peer leaves the second pending until its own ID is allowed; auto-accept is instance-local and service stop clears it. These tests use reflected running/auto-accept state to isolate the service logic. They do not execute the Activity switch, valid projection start or system consent flow, and are not visual checks. Existing fake Go/VPN/accessibility and disabled-manifest limits still apply. No production source or published artifact changed.


## Capture frame resource cleanup (verified simulation/build)

The ImageReader callback now acquires inside its protected try/finally and closes every acquired Image, including stopped/failed frames. A capture encoder owns and releases padded/cropped temporary Bitmaps explicitly, avoiding accumulating temporary native frame allocations until garbage collection. It avoids recycling the same Bitmap twice when crop returns the original. Unsupported pixel/row layouts reject safely, compression failure is an error and failed frames are not published.

Forty simulated-framework cases pass locally and in all-five [8c6478e CI](https://github.com/MaisySen/Mnet/actions/runs/43911955470) across five API levels. Added encode cases cover padded/exact RGBA rows, decoded JPEG dimensions and invalid/short buffers. Acquisition/Bitmap-release paths also have source wiring checks. Full Android34 Java/min-api24 dex compilation passes against current-Go arm64 bindings. These checks do not measure native Android heap pressure, execute a real ImageReader/capture callback, validate color/orientation from a device, or inspect actual capture pixels. Physical capture, projection size changes and Activity UI remain unverified. No new APK/AAB published.


## Capture visible-row buffer boundary (new source, CI pending)

[Android Image.Plane](https://developer.android.com/reference/android/media/Image.Plane) guarantees bytes only through the last pixel, not trailing padding after the final row. A new direct-buffer regression failed on all five simulated APIs before this fix because whole padded-bitmap copying demanded those extra bytes. The encoder now copies visible row bytes into one exact-size frame, skips padding without reading beyond the final pixel and preserves the source buffer position/limit through a duplicate. Exact rows avoid the packing allocation. Arithmetic/remaining-byte validation rejects truncated or unsupported layouts.

Forty-five local framework-simulation cases pass, including omitted final-row padding and a nonzero source-buffer offset. Full Android34 Java/min-api24 dex and source cleanup checks pass. This verifies synthetic buffers/framework simulation, not actual device ImageReader colors, stride variants, crop/orientation or memory-pressure behavior. No real capture pixels were inspected. [44be5db CI](https://github.com/MaisySen/Mnet/actions/runs/43914849207) has four successful jobs including45 simulated cases; native macOS was canceled before steps and the run is not all-five verified. Published APK/AAB unchanged.


## Android viewer completed taps (4a98e99 all-five CI verified)

The viewer previously translated both finger-down and finger-up into separate clicks, so one tap could activate a host control twice. It now sends one click only on a completed stationary release. Canceled, multi-touch, dragged or letterbox-margin gestures clear the pending tap. A drag that returns to its start is still suppressed. This does not implement drag/scroll/multi-touch forwarding; unsupported gestures must not turn into unintended taps.

Local JVM policy tests pass1000 completed taps with duplicate-up suppression plus cancellation/movement cases. Source checks cover MotionEvent wiring; full Android34 Java/min-api24 dex compiles. No real MotionEvent, accessibility gesture or physical remote-control action is tested here, and no UI layout changes are made. Published APK/AAB unchanged.


## Viewer Activity MotionEvent simulation (904a1af all-five CI verified)

The framework harness now copies the actual ViewerActivity/ViewerGate/ViewerTap and uses an explicit fake Go viewer transport. Its real asynchronous connection publication path runs, then simulated MotionEvents pass through the actual screen touch listener. Four local Activity cases on simulated API24/25/26/33 require zero clicks on down, one on up, no duplicate-up/cancel/drag clicks and viewer closure on Activity destruction. Together with45 service/encoder cases,49 passed all-five [904a1af CI](https://github.com/MaisySen/Mnet/actions/runs/43919715270).

API34 Activity creation failed with a Robolectric VirtualDeviceManager listener class mismatch before touch execution, so it is explicitly excluded from this Activity test, not reported as tested. Service/encoder simulation still includes API34. The test uses reflection only to inspect its screen/gate/frame state, not to replace lifecycle state. No actual UI pixels were inspected, no real accessibility input or JNI runs, and these are not emulator/device tests. The existing physical/UI/capture limits remain. No production source or published artifact changed.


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


## Framework dependency rate-limit recovery (b581b89 all-five CI verified)

The first [13fa2e2 CI attempt](https://github.com/MaisySen/Mnet/actions/runs/43939827797) passed native Windows/macOS, kernel and session jobs, but Go ended during dependency resolution: Maven Central returned429 for Robolectric native runtime1.0.20 before framework tests ran. This is not an all-five pass. One failed-job retry passed on attempt2.

CI now enables setup-java's Maven dependency cache keyed by the pinned framework POM. It reduces repeated downloads without skipping tests or swallowing errors. The existing local cache ran all64 framework cases successfully. [b581b89 all-five CI](https://github.com/MaisySen/Mnet/actions/runs/43941974846) passed and its Go log confirms the Maven cache saved. Restore is not yet verified; cold-cache/network failures remain possible. No production source, artifact or live deployment changed.


## Four-ABI current-source Android binding build (b581b89 source)

Fresh current-source Go bindings built at minimum Android API24 for armeabi-v7a, arm64-v8a, x86 and x86_64. Archive inspection confirms all four native libraries; ELF inspection confirms their architecture classes. AAR SHA256: `0b5b52659366e345d338d9db2916f057e3b93fdc8fcbc878fefa0cd25a5f60a8`. Full Android34 resources/application Java and min-api24 dex compile against the new bindings.

This closes the binding-build gap after the JPEG/delta work changes and extends earlier arm64-only compilation. It is not installation, linker/loading on Android, JNI execution, hardware capture/input, UI pixels, boot or package-store validation. No APK/AAB signed or published and no live service change. Maven cache save is confirmed by b581b89 CI; cache restore needs a later run.


## Session truncated-write error detection (4bce9b8 all-five CI verified)

Session framing now returns io.ErrShortWrite if a writer reports fewer header or payload bytes without an error. It does not claim success or continue with a payload after an incomplete header; existing transport errors remain unchanged. The mux's existing write-error path closes the session. This protects framing at its io.Writer boundary, including custom adapters that violate the usual short-write error contract; it is not automatic retry or a reproduced kernel TCP failure.

A short-header regression failed before the fix. Header/payload truncation and transport-error preservation tests pass100 race-enabled repetitions; fresh full-repository race tests pass. All-five [4bce9b8 CI](https://github.com/MaisySen/Mnet/actions/runs/43946082516) passes. Synthetic writer evidence only, no live network/device/runtime claim. No new bindings, release APK/AAB or deployment. Separately, [905a401 all-five CI](https://github.com/MaisySen/Mnet/actions/runs/43944038163) confirms Maven cache restoration and64 passing framework cases.


## Session Dial transport ownership (2e87ce6 all-five CI verified)

Dial now explicitly owns its supplied connection: a failed hello write, reply read/parse, unexpected frame/version or refusal closes it. Success transfers ownership to the returned mux, which closes it later. Callers still supply handshake deadlines; this does not add a timeout or change consent rules. Existing caller-side error cleanup may close an already-closed connection, which net.Conn permits.

Counted net.Pipe regressions failed before the change for bad reply/frame/version/refusal and failed hello write. Error closure and successful mux ownership pass30 race repetitions; fresh full-repository race tests pass. All-five [2e87ce6 CI](https://github.com/MaisySen/Mnet/actions/runs/43948329722) passes. These are local synthetic transport tests, not a reproduced live descriptor leak or device/OS-network proof. No fresh bindings, release APK/AAB or deployment.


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

## v0.8.2-test.1 - 2026-11-16

Source `2bb55f4be60969a855b37fbb6d607f0831542e45`, Go 1.26.11, Android 0.8.2/code 14. [Release and 16 assets](https://github.com/MaisySen/Mnet/releases/tag/v0.8.2-test.1), [exact-source CI](https://github.com/MaisySen/Mnet/actions/runs/43756253912).

- Bounded relay queue drain wait and writer-side reauthorization; WireGuard counter parsing corrected against actual IPC.
- Proof isolation/diagnostics and sender ACK plus receiver hash required. Small attributed proof-only classic-SACK adapter; no production gVisor fork or timer-root-cause claim.
- Native Windows protected-DACL state/token protection, linked-path rejection and synced private replacement. Native Windows/macOS state/local-API/loopback-session checks passed.
- Android AAR regenerated before APK/AAB, existing upload certificate retained; upload hashes and anonymous APK/checksum download bytes verified at publication. Source/native/Android-arm64 vulnerability scans and known-secret artifact scan passed at build time, not a security certification.
- Same test service last verified at this source at 07:12 AEDT. Test-only; no important files, physical-platform or long-session guarantee.

## v0.8.1-test.1 and v0.8.0-test.1 - superseded test builds

[0.8.1](https://github.com/MaisySen/Mnet/releases/tag/v0.8.1-test.1) and [0.8.0](https://github.com/MaisySen/Mnet/releases/tag/v0.8.0-test.1) precede the consolidated 0.8.2 relay/storage updates. Their published warnings remain relevant to those versions. Do not use GitHub's older non-prerelease "latest" badge as the recommended test download.

## Development history through v0.8.2 (historical notes)

The following chronological engineering notes were previously grouped under a stale "0.7.1 draft" heading. They are preserved as history, not an unreleased inventory. Version-specific statements such as "newer than 0.8.0" or "Windows compile-only" describe that earlier checkpoint; the versioned entries above and STATUS supersede them.

Live proofs and the fixes they exposed.

- Local daemon controls now require a state-directory capability, including
  status reads; browser-origin requests are rejected. The CLI supplies it
  only to the local endpoint and refuses redirects. Malformed/oversized
  controls fail before launch. New CLI/daemon must be updated together;
  this source follow-up is newer than 0.8.0-test.1 downloads. Windows
  state-directory ACL and live-machine validation are still required.

- Relay forwarding is network-scoped and rechecks approval, expiry and
  pair-level ACL on every packet; expiration detaches current sockets.
  Expired nodes disappear from new peer maps. Updated daemons now remove
  revoked WireGuard peers, clear peers on unauthorized control responses,
  and prevent path refreshes from reinstalling an older map. Both client
  and server updates are required for the corresponding direct/relay
  protections; offline/outdated direct clients are not instantly revoked.

- Persistence failures roll back changed live state and enrollment-key
  use. Ten operation-level negative fixtures reproduced old partial-state
  behavior. SSO identity/approval persist together. State saves use private
  unpredictable temp files, file sync before rename, and failure cleanup;
  tests cover old predictable-temp symlink safety and rename failures.

- Security: authenticated rejoin now requires the saved node credential;
  the public WireGuard key can no longer recover a known identity token.
  Expired nodes no longer retain approval merely by rejoining. Current
  daemons supply saved credentials, and fresh enrollment authorization or
  admin reapproval is required after expiration. All previously published
  releases precede this fix and must not be treated as production-safe.

- Control listener has bounded header/body reads, writes and idle time,
  plus a smaller header limit. Map polls retain time to finish; a real TCP
  WebSocket echo test verifies upgrade traffic is not cut off by HTTP
  deadlines. Slow-header/body and oversized-header tests cover rejection.

- OIDC transport: bounded provider requests, no redirect following (a
  reproduced 307 credential-forwarding regression), exact discovery issuer,
  TLS endpoint policy with loopback-only HTTP for local tests, no upstream
  error-body echo. Authorization endpoints retain existing query values.

- SSO is deny-by-default: configuring an issuer also requires exact subject
  IDs or verified-email domains. Unlisted identities never approve nodes.
  Per-login nonce binding rejects tokens from a different login. Signed
  and end-to-end rejection tests cover these cases. Existing SSO operators
  must add an explicit policy; this is an intentional safe-default change.

- OIDC verification now requires exact issuer, subject, expiry and issued-at
  claims; rejects additional/untyped audiences and a mismatched authorized
  party. Signed negative fixtures reproduced the former acceptance gaps.
  Fake-provider end-to-end tests remain distinct from live issuer testing;
  admission policy is handled by a separate follow-up change.

- Approval and OIDC callback URLs now use the validated configured base
  origin, not caller-controlled Host or forwarding-protocol headers.
  Signed identity strings are HTML-escaped on the success page. Origin
  spoof and markup regressions cover both paths.

- Control ingress: ignore arbitrary forwarding headers by default; explicit
  trusted-proxy CIDRs enable right-to-left source resolution for both rate
  limits and audit events. Header-spoof bypass is covered by a regression
  that failed before the fix. Bound each IP table and amortize cleanup.
  Operators behind proxies must configure verified proxy ranges.

- Source gate: replaced shell-specific dash matching and broad directory
  exclusions with a portable tracked-source scanner. High-signal private
  key, provider credential and Mnet-token patterns include docs/tests/
  workflows; failures print only locations/types, not credential values.
  Positive/negative fixtures run locally and in CI. This is a narrow
  safeguard, not a replacement for history/artifact audits or Gitleaks.

- Daemon/API readiness: local API binding errors now fail the daemon
  instead of logging while it looks ready. The HTTP listener is context
  scoped and closes during shutdown. Windows SCM waits for that readiness
  before reporting Running, stores an absolute state path, preserves the
  interface name and installs restart recovery. Service installation
  refuses command-line auth keys; initialize saved state first. Local API
  cancellation is regression-tested; Windows remains compile-verified,
  pending a real-machine SCM/tunnel test.

- Session stream lifecycle: cap each side at 256 active streams, release
  completed transfer channel/open-marker entries and distinguish reset
  from successful end-of-stream so an aborted file cannot publish.
  Regression sends more than 256 files sequentially, checks state cleanup,
  enforces the active-stream cap and resets a complete-length transfer.

- Startup ordering: host/viewer option constructors install file paths,
  recording and callbacks before dispatching streams already queued by an
  eager peer. Desktop incoming files now land under the daemon state
  directory, not its working directory. The local session proof uses
  synchronized frame counters and requires both initial and changed frames.
  Regression tests queue a file and screen frame before host/viewer setup.
  This fixes a concrete setup race; the earlier isolated ACK timeout is
  still not conclusively attributed to it.

- Owned control-map snapshots: copy mutable node and policy state under
  the store lock, then filter/sort outside it; preallocate and compact the
  peer array. Repeated/reordered identical endpoint reports no longer
  rewrite the store or wake readers. Tests cover snapshot isolation and
  no-op behavior. Repeated synthetic benchmarks cut 10,000-node map
  allocations from ~11.1MB to ~2.32MB; mixed-load latency is not uniformly
  improved and changed-endpoint persistence remains the main bottleneck.
  Both before/after results are retained in docs/benchmarks.

- Opt-in sustained HTTP mixed-load harness: map reads, changing endpoint
  updates, real registration attempts with admission limits left enabled,
  cancellable polls and connection churn. Committed 10-second local
  measurements at 1,000 and 10,000 seeded nodes with 16 HTTP workers,
  including per-operation p50/p95/p99 and explicit failure/cancel/429 counts.
  These are synthetic closed-loop measurements, not a production capacity
  claim or an overload/soak test.

- Session backpressure: at most 16MiB of outbound frames can queue before
  sends wait for capacity; close wakes blocked senders. Weighted scheduling
  favors input/screen while allowing chat and bulk completion to progress.
- Safe file reception: incoming transfers default to a 1GiB per-file cap,
  reject unsafe names/invalid sizes and existing targets, write private
  temporary files, check every write/length/digest, then publish atomically
  without replacing a destination. Failed/partial files are removed. The
  sender checks receiver offsets and final digest. Regression tests cover
  acceptance/refusal, traversal, truncation, overflow, existing files,
  private permissions, queue limits and bulk fairness.

- Scale baseline: reproducible map/HTTP/persistence benchmarks at 100,
  1,000 and 10,000 synthetic nodes, plus a race-tested 1,000-watcher
  cancellation regression. Full results and measurement limits are in
  docs/scale-testing.md. This identifies single-lock/whole-file-store
  bottlenecks; it does not claim production fleet capacity.

- Lifecycle hardening: daemon Down cancels and joins its background loops
  before clearing the device and DNS; endpoint reports honor cancellation.
  Map snapshots and device stats use locks. Fresh race testing found the
  shutdown/map race and a separate relay ping/data concurrent-writer race.
  Relay ping and packets now share one writer; disconnect/replacement stops
  that writer, unblocks the reader and removes stale presence records.
  Regression tests exercise status during rejoin/shutdown and relay
  replacement during active forwarding.

- Portal wire hardening: subscribe to Response signals before making
  portal calls, preserve object-path argument types, bound method calls,
  and close sessions after failed setup. A real private D-Bus test enforces
  method signatures, sends responses before method replies, parses real
  structured streams, and transfers a Unix descriptor. This is protocol
  testing, not a GNOME screen-capture pass. Portal host shutdown now kills
  the helper and unblocks capture, closes descriptors and ends the portal
  session; restore tokens are replaced atomically with private permissions.

- Queue payload ownership: asynchronous session sends copy caller buffers
  before returning. A deterministic regression reproduced corruption when
  SendFile reused its chunk buffer; the TCP test now uses random bytes
  instead of a repeating pattern that hid this bug. Oversized payloads
  fail at enqueue time. Mux shutdown wakes its writer under the condition
  lock and interrupts a blocked handshake before taking that lock.
- scripts/local-gates.sh fails on the actual command status and retains
  complete logs. Race tests use explicit -count to bypass cached results.
  Local gates do not certify live desktop platforms or production scale.

- Android live mesh proof: Firebase Test Lab run (virtual Medium
  Phone, API 36) drove the app to State: up with mesh IP 100.64.0.3
  and a populated peer list against the hosted control plane, on
  video and in logcat. Three Android bugs fixed to get there:
  one-time auth keys were presented twice (prepare then Up) and
  rejected on the second join, with the error hidden by a bare down
  broadcast (the daemon now retries keyless as a known node and
  broadcasts the real error); the VpnService lacked the
  BIND_VPN_SERVICE declaration API 30 enforces; wireguard's
  CreateTUNFromFile needs netlink and tun ioctls Android never
  grants apps, replaced by a minimal fd-backed tun device. Plus a
  pre-existing dns Serve/Close data race caught by the new
  regression test under -race.
- Live session proof: mnetd -session-proof joins two in-process
  nodes to any control plane on userspace netstack tunnels (no root,
  no kernel TUN; reuses the Prepare/SetTUN flow built for Android)
  and runs a full session between them through the encrypted mesh:
  real X11 capture from an Xvfb display, dirty-rect delta delivery
  of a mid-run wallpaper swap, nonce-verified chat, a hash-checked
  256 KiB file transfer, and injected text observed reaching the X
  server. Artifacts (frames, summary.json) land in -proof-dir.
- File transfer: incoming files were refused when the receive
  directory did not exist yet; the receiver now creates it.
- Control plane hardening: per-IP rate limits on admin login and
  node join (429 with Retry-After), security headers on every
  response (API responses deny content loading and caching), and an
  append-only audit log at <store>.audit.jsonl covering logins,
  joins, approvals, key and node administration.
- Session authorization: hosts bind the viewer's claimed node name
  to the source mesh IP against the network map, mnetd
  -session-allow restricts hosting to named nodes, and every
  accept, refusal and session end lands in <state>/sessions.jsonl.
- Metrics: GET /admin/api/metrics reports uptime, join and login
  outcomes, rate-limit hits, fleet size and live node count.
- Session resilience: the mux runs an active keepalive (ping every
  15 s, close after 45 s of silence) on both host and viewer, so
  NAT reboots and dead relays no longer leave a session looking
  open; the CLI viewer reconnects on a drop with capped exponential
  backoff and the picture resumes from the host's fresh keyframe.
- Adaptive streaming: keepalive pings now carry a timestamp so both
  sides measure the path round trip; hosts with a tuneable capturer
  (the X11 backend) step JPEG quality between 70, 55 and 40 as the
  RTT crosses 120 ms and 250 ms, reviewed every 5 s.
- Android viewer auto-reconnect: a dropped session redials with
  capped backoff (1 s to 15 s) until the user leaves, and the host's
  fresh keyframe restores the picture.
- Roaming: on Linux the daemon subscribes to rtnetlink link and
  address events and re-resolves its endpoints within seconds of a
  network change (2 s settle debounce), instead of waiting out the
  45 s discovery tick; other platforms keep the interval.
- Host-side session recording: mnetd -session-record DIR writes each
  hosted session as a standalone MJPEG video with 0600 permissions,
  deltas composited so the file is complete; audit lines name it.
- GNOME Wayland capture: new portal backend (internal/portal).
  mnetd negotiates a monitor stream over the XDG ScreenCast portal
  in pure Go (godbus; CreateSession, SelectSources, Start,
  OpenPipeWireRemote behind a testable bus interface) and pumps
  frames out of the granted PipeWire node with a gst-launch helper
  that decodes and scales to raw BGRA. Backend selection: grim
  stays the default on wlroots compositors, the portal takes over
  on compositors without wlr-screencopy (GNOME), MNET_CAPTURE=portal
  forces it; ydotool keeps input on every Wayland path. The
  capturer is tuneable, so adaptive quality applies, and implements
  dirty-rect deltas: GNOME sessions send changed 64x64 tiles instead
  of full frames under the same 60% rule as X11. The grant persists:
  the compositor's restore token is stored 0600 in the state
  directory and later daemon starts restore the selection without
  re-showing the consent dialog while the grant lasts. Negotiation,
  parsing, pump framing, change detection, delta tiling and token
  persistence unit tested; live verification on a real GNOME session
  is still pending (no GNOME in CI or the dev sandbox).
- mnet session log prints the node's hosted-session audit from
  <state>/sessions.jsonl: accept/refuse/end, viewer, mesh IP,
  duration, recording path.
- Windows service mode: mnetd -service install registers the daemon
  with the Service Control Manager (autostart, LocalSystem so it can
  manage the tunnel interface, joins from saved state on every boot),
  -service remove takes it back out, and an unflagged service session
  is detected and routed the same way. Service lifecycle events land
  in the Windows event log. The console path is unchanged: one boot
  path now serves the terminal and the SCM handler. CI cross-compiles
  the Windows and Darwin daemons on every push so the service code
  cannot rot; live verification on a Windows machine is pending.
- CI: GitHub Actions build, vet, race-enabled tests, the secrets
  gate, and the live session proof on every push and PR.

## 0.7.0 - 2026-11-15

Session layer performance and platform coverage.

- Dirty-rect screen deltas: hosts with raw frame access (X11 backend)
  diff frames into 64x64 tiles and send only changed tiles as JPEGs,
  with a full keyframe every 100 frames. Viewers composite tiles onto
  the stored base frame and always surface complete JPEGs, so apps
  need no changes. Deltas arriving before the first keyframe are
  skipped. Diff, encode, composite and viewer resolution unit tested,
  pixel assertions validated against JPEG chroma subsampling.
- Wayland backend: mnetd captures with grim (wlroots screencopy) and
  injects with ydotool (evdev level, compositor agnostic) when
  WAYLAND_DISPLAY is set; X11 path unchanged otherwise. GNOME and
  other compositors without wlr-screencopy still need the
  portal-native D-Bus + PipeWire backend (later).
- Selectable text injection (MNET_TEXT_MODE): keysym typing (X11
  default) now remaps a spare keycode for characters outside the
  current keyboard layout, so arbitrary Unicode types on X11;
  clipboard mode sets the clipboard via xclip/xsel or wl-copy and
  injects Ctrl-V. Falls back to the backend default when the
  clipboard tool is missing.
- README gained a remote desktop quick start.

Known limits unchanged: Android session UI compiled but not
device-tested; Android key text injection out of scope; iOS session
support parked with the Apple account work.

## 0.6.0 - 2026-11-15

The session layer: TeamViewer-style remote desktop over the mesh.
Spec in docs/session-layer.md: typed streams (screen/input/chat/file)
with priority classes multiplexed over one TCP connection between mesh
IPs on port 5909, no second crypto stack (WireGuard already encrypts
end to end), host-side consent.

- internal/session: framing, priority-draining mux, handshake, host and
  viewer logic, sha256-verified file transfer with resume. End to end
  tested over net.Pipe with -race.
- mnetd -session-host -session-auto-accept: Linux desktop hosting via
  X11 capture (JPEG, 1280 long edge) and XTEST input injection.
- mnet session connect / send: terminal viewer with chat, frame saving
  and file push.
- Android: HostSessionService (MediaProjection, consent dialog or
  auto-accept), MnetAccessibilityService (gesture injection while
  hosting), ViewerActivity (frames, touch input, chat), MainActivity
  entries. Key text injection is intentionally out of v1.
- Full Go suite green; release APK (versionCode 8) and AAB rebuilt.

Known limits: X11 backend not yet exercised on a live desktop; Android
session UI compiled but not device-tested; Wayland capture needs a
portal backend; iOS session support is parked with the Apple work.

## 0.5.2 - 2026-11-15

Commit: 0d3639b. Android: stable view ids (R.id.server_url, network_name,
auth_key, device_name, exit_node, connect_button) so Firebase Test Lab
robo scripts can drive a real join; the server field now defaults to the
hosted control plane (https://mnet-control.onrender.com). Play store
graphics in store-assets/. Full Go suite green; release APK (versionCode
7) and AAB rebuilt.

Firebase Test Lab (project mnet-testlab, robo + seeded robo script):
- Pixel 9, API 34, matrix-1zjis8j9p8pi4: PASSED, 3m29s, 9 of 9 script
  actions. The script filled the join form, accepted the VPN consent
  dialog, and the device registered with the LIVE control plane: node
  "robo-test-device" approved in network roboproof, mesh IP 100.64.0.1,
  at 06:19:13 UTC (admin state record kept with the run evidence). The
  one-time auth key was deleted right after the run. Open check: the
  crawl wandered after the script, so no screenshot caught the "up"
  state; next run ends the script with a screenshot + terminate.

## 0.5.1 - 2026-11-15

Firebase Test Lab robo (release APK, matrix-1hOudyo5gvsiv): PASSED 2/2.
Pixel 9 API 34 (1m7s) and Pixel 5 API 30 (1m14s), 10 actions, 3 screens
each: install, launch, UI render, and the connect flow reaches the
Android VPN consent dialog on both.

Commit: see tag v0.5.1. Self-healing rejoin: a node the control plane
forgot (server state wipe, admin delete) re-registers itself with its
saved auth key instead of retrying forever. Relay WebSocket is dropped
when its node is deleted, relay dial failures are logged, and the
control server answers /healthz for hosting platforms. Android release
signing support and an App Bundle build (android/build-aab.sh).

## 0.5.0 - 2026-11-15

Commit: see tag v0.5.0. SSO/OIDC login for joins (authorization code
flow, RS256 ID tokens verified against the issuer JWKS, user identity
recorded on the node), key expiry (180 days, rejoin renews, admin
Expire key), iOS sources no longer need an app group.

## 0.4.0 - 2026-11-15

Commit: 0a444e1, tag v0.4.0. Network ACL policies: rules in the admin
dashboard or GET/PUT /admin/api/acl, enforced per node at map build.

## 0.3.0 - 2026-11-15

Commit: 219a36d, tag v0.3.0. Exit nodes and subnet routing, mobile
exit-node field on Android and iOS, release-build.sh.

## 0.2.0 - 2026-11-15

Tag v0.2.0. Android APK (Gradle-free build, debug signed), iOS sources,
public deployment validation over a pinggy tunnel, STUN endpoint
discovery confirmed live.

## 0.1.0 - 2026-11-15

Tag v0.1.0. First working mesh: control plane, daemon, CLI, relay,
Magic DNS, end-to-end tests green.

## b34fddb original hosted accounting, 21 November 2026

Exact source b34fddba5f0fce980c9a5c464cf61e337fe7749f passed all five original general CI jobs: https://github.com/MaisySen/Mnet/actions/runs/44737305223 . Original Pages build/status/deploy passed: https://github.com/MaisySen/Mnet/actions/runs/44737303121 . Sixteen changed served documentation/image resources matched this exact source byte-for-byte at the bounded hourly check. No rerun or later source is substituted.

Actual session logs include delayed chooser expiry at30.80seconds from request start versus28.78seconds since receipt, all six changed-peer refusals before TCP, both-size offline diagram selection with zero daemon calls, and equal/mixed Shared Desk launch journeys. The macOS job linked the unsigned arm64 simulator app and embedded extension under the MH_EXECUTE and nonassert checker. The newer exact-text-symbol checker remains pending its own published macOS run. No simulator launch, signing, entitlement or physical-device acceptance follows from linking.

Original Go frame/STUN ten-second fuzz runs completed456843/785918executions. Chrome157.0.8103.50 with Node22.23.4 completed84screen/width checks with its first response under15seconds. These successful original runs do not explain or repair the preserved0838frame-fuzz deadline or older browser startup failures. No release, account, Multies or service change.

## 447c3ef original accounting, 21 November 2026

Exact447c3ef196143d27e287b948be1a75a64ed72683 original general CI failed: https://github.com/MaisySen/Mnet/actions/runs/44746492797 . Go, kernel VPN, Windows and macOS passed. Session validation failed in the actual live view-only SIGTERM case with exit1and host/path closure. Earlier pending-SIGTERM cases passed; later steps were not reached. This original run remains failed. Failure artifact: https://github.com/MaisySen/Mnet/actions/runs/44746492797/artifacts/14633723820 .

Actual macOS linking passed the stricter exact defined-text-symbol checker for the unsigned simulator app/extension. It is not launch/signing/entitlement/physical acceptance. Go frame/STUN fuzz492052/999194executions and Chrome157.0.8103.78/Node22.23.5 all84screen checks passed. Original Pages build/deploy/status succeeded and19changed served resources matched exact source: https://github.com/MaisySen/Mnet/actions/runs/44746254080 . No earlier fuzz/browser failure is repaired by those passes.

Follow-on independent mesh file/burst-loss stress, complete Desk package race, vulnerability scan, cross-builds and source/Apple fixture checks passed locally. Later cancellation-order source work and local native acceptance are separately documented, not substituted for this failed checkpoint. No release, signing, account, Multies or live service change.
