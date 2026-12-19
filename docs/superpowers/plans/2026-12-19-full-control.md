# Full remote control Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A viewer can drive the shared Android phone with live touch, pinch, long-press, Back/Home/Recents/Notifications and typing, from both the iPhone and Android viewers, under the existing control consent.

**Architecture:** New input kinds and fields in `internal/session` `InputEvent`. The host advertises its supported inputs in the control status. The mobile guard tracks held pointers by id and cancels them on release. The Android accessibility service gets a stroke engine, global actions and an accessibility input method. The viewers gain touch forwarding, a navigation bar and a keyboard.

**Tech Stack:** Go 1.26.12, gomobile; Android Java (minSdk 24, AccessibilityService); Swift 5 / SwiftUI + UIKit (iOS 16).

**Spec:** `docs/superpowers/specs/2026-12-19-full-control-design.md`

## Global Constraints

- `protoVersion` stays 1 and new JSON fields are `omitempty`. A 0.11.0 host still gets working taps from a new viewer, and a 0.11.0 viewer still works on a new host.
- Input reaches the phone only while its owner has allowed control. The release paths (revoke, pause, end, leave) cancel every held pointer.
- Wire values, verbatim:
  - pointer actions `down`, `move`, `up`, `cancel` (plus the existing `click` and `scroll`);
  - kind `nav` with `Key` one of `back`, `home`, `recents`, `notifications`;
  - kind `key` with `Text`, or with `Key` set to `enter` or `backspace`;
  - `Inputs` values `touch`, `nav`, `text`;
  - fields `id`, `key`, `fw`, `fh` in JSON.
- Viewers coalesce `move` events to at most 60 a second, per pointer.
- Android:
  - live strokes need API 26 (`continueStroke`); on API 24 and 25 a stroke goes whole on `up`;
  - typing only on API 33 and later through `AccessibilityService.InputMethod` (`flagInputMethodEditor`), never by reading window content.
- Consent words on the phone: "{who} will be able to tap, swipe, type and use Back, Home, Recents and the notification shade on this phone for this session. You can stop at any time. Viewing continues if you decline."
- Repository rules:
  - public repository: no machine paths, user names or other-project names in tracked files;
  - `python scripts/check-source.py` forbids en and em dashes.
- Environment for implementers (Windows, Git Bash):
  - Go is under the user's sdk folder: `export PATH="/c/Users/Crater/sdk/go1.26.12/go/bin:$PATH"`;
  - the race detector runs in WSL with `MSYS2_ARG_CONV_EXCL='*' wsl.exe -d Ubuntu-22.04 -- bash /mnt/c/tmp/rt-race-control.sh <pkgs>`;
  - Robolectric runs locally with `RUN="au.fintex.mnet.X" sh /c/tmp/rt-robo-any.sh`, with `ROOT` and `OUT` set;
  - the APK builds with `sh android/build.sh` (JDK 17, `ANDROID_HOME`, `ANDROID_NDK_HOME`); delete `mobile/mnet.aar` first when the exported Go API changes;
  - Swift compiles only in the hosted iOS workflow.
- Commits: a plain-English subject ending with the trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. **Revocation mid-gesture.** Control is revoked while a finger is down. The phone's stroke ends at once and nothing follows. (Task 2 test `TestReleaseCancelsHeldPointersByID`; Task 3 test `revokeMidStrokeCancelsGesture`.)
2. **Older hosts.** A viewer facing a host that sends no `Inputs` falls back to taps and scrolls only. (Task 5 `tapsOnlyWithoutInputs`; Task 6 `ControlInputsTest`.)
3. **A turn mid-gesture.** The phone turns during a gesture. An event whose `FW`/`FH` orientation differs from the current picture is dropped. (Task 3 `orientationMismatchDrops`.)
4. **Typing with nothing focused.** Typing when no text field is focused, or on Android 12, does nothing harmful, and the viewer shows typing as unavailable. (Task 3 `typingWithoutInputConnectionIsIgnored`; Task 4 `textNotAdvertisedBelow33`.)
5. **A flood of moves.** A malicious or broken viewer floods `move` events. The host stays bounded: at most one pending segment per pointer and at most 10 pointers. (Task 3 `moveFloodStaysBounded`.)

---

### Task 1: Input wire fields and advertised inputs (Go session)

**Files:** modify `internal/session/types.go` (`InputEvent`) and `internal/session/control.go` (`ControlStatus.Inputs`, control message `Inputs`, `HostControl` set/get, `ViewerControl` snapshot). Tests go in `internal/session/control_inputs_test.go`.

**Interfaces:**
- **Produces:**
  - `InputEvent.ID int` (`json:"id,omitempty"`), `Key string` (`json:"key,omitempty"`), `FW int` (`json:"fw,omitempty"`) and `FH int` (`json:"fh,omitempty"`);
  - `ControlStatus.Inputs []string` (`json:"inputs,omitempty"`);
  - `func (c *HostControl) SetInputs(inputs []string)`. The inputs are sent with every status the host sends.
  - The viewer side's `Snapshot()` includes the `Inputs` it last heard.
- **Validation:**
  - Unknown input names are dropped on receipt.
  - The legacy empty scope allows the new kinds.
  - `pointerScopeInput` (desktop pointer-only) still rejects them all.

- [ ] Step 1: Write failing tests:
  - `TestHostInputsReachViewerSnapshot`
  - `TestUnknownInputsDropped`
  - `TestPointerScopeRejectsNewKinds`
  - `TestInputEventJSONOmitsNewFieldsWhenZero` (a 0.11.0-style event encodes byte-identically)
- [ ] Step 2: See them fail.
- [ ] Step 3: Implement.
- [ ] Step 4: Run `go test ./internal/session` and `go vet`.
- [ ] Step 5: Commit "Let a host say which kinds of input it takes, and carry live touch, navigation and keys".

### Task 2: Mobile bridge: inputs and held pointers

**Files:**
- Modify `mobile/hostrun.go`: `authorizedHostCallbacks.Inject` and `release`, and the host control `SetInputs` wiring.
- Modify `mobile/session.go`:
  - the `HostCallbacks.ControlInputs() string` method, comma separated, asked when a connection is served and again on each control decision;
  - `SessionViewer.ControlInputs() string`.
- Update the Go fakes and `android/framework-tests/stubs/mobile/HostCallbacks.java` and `SessionViewer.java`.
- Tests go in `mobile/control_input_test.go`.

**Interfaces:**
- **Consumes:** Task 1.
- **Produces:** held keys are `kind + "#" + id` for pointers (and the old key for others), at most 32. `release` sends `{"kind":"pointer","id":N,"action":"cancel",...}` for each held pointer.

- [ ] Step 1: Write failing tests:
  - `TestReleaseCancelsHeldPointersByID` (two pointers down, revoke, two cancels with their ids);
  - `TestHostInputsFromApp`, where the app returns "touch,nav,text" and the viewer's `ControlInputs()` returns the same.
- [ ] Step 2: See them fail.
- [ ] Step 3: Implement.
- [ ] Step 4: Run `go test ./mobile` and the race run.
- [ ] Step 5: Commit "Release every finger a viewer holds, and tell viewers which input the phone takes".

### Task 3: Android host: live touch, navigation and typing

**Files:**
- Modify `android/app/src/main/java/au/fintex/mnet/MnetAccessibilityService.java`, `HostSessionService.java` (the `supportedPointer` validator becomes an event validator, scaling by `FW`/`FH`, and `controlInputs()`) and `android/app/src/main/res/xml/mnet_accessibility.xml` (add `android:flags="flagInputMethodEditor"`).
- Create `android/app/src/main/java/au/fintex/mnet/StrokeEngine.java`: pure logic over a small `Dispatcher` seam.
- Tests go in `android/framework-tests/tests/au/fintex/mnet/StrokeEngineTest.java`.

**Interfaces:**
- **Consumes:** the JSON from Tasks 1 and 2.
- **`StrokeEngine`:**
  - `down(int id, float x, float y, long t)`, `move(...)`, `up(...)`, `cancel(int id)`, `cancelAll()`;
  - it emits `GestureDescription`s through `Dispatcher.dispatch(GestureDescription, Runnable onDone)`;
  - at most 10 pointers, and one pending segment per pointer;
  - API 24 and 25: whole strokes on `up`.
- **`MnetAccessibilityService.navigate(String key) boolean`** and **`MnetAccessibilityService.type(String text, String key) boolean`**. `type` returns false with no input connection, or below API 33.
- **`HostSessionService.controlInputs()`** returns "touch,nav" when gestures can be dispatched, plus ",text" on API 33 and later.

- [ ] Step 1: Write failing tests:
  - `liveStrokeContinues`
  - `longPressHolds`
  - `pinchTwoStrokes`
  - `revokeMidStrokeCancelsGesture`
  - `orientationMismatchDrops`
  - `moveFloodStaysBounded`
  - `navMapsToGlobalActions`
  - `typingWithoutInputConnectionIsIgnored`
  - `oldClickAndScrollStillWork`
- [ ] Step 2: See them fail.
- [ ] Step 3: Implement. Also update the accessibility description string and the approval dialog and notification words (Global Constraints), and the privacy and Play declaration drafts under `docs/`.
- [ ] Step 4: Run Robolectric (focused, then the full suite) and build the APK.
- [ ] Step 5: Commit "Drive the shared phone with live touch, Back, Home, Recents and typing".

### Task 4: Android host advertises and gates inputs per SDK

**Files:** `HostSessionService.java` and `ServiceTest.java`, or a new test class.

- [ ] Write failing tests:
  - `textNotAdvertisedBelow33`
  - `touchAndNavAdvertisedWithService`
  - `nothingAdvertisedWithoutService`
- [ ] Implement, run, commit "Offer only the input this phone can take".

(If Task 3's implementer already covers this in full, Task 4 becomes its review only. Say so in the report.)

### Task 5: Android viewer: touch forwarding, navigation bar, keyboard

**Files:**
- Modify `android/app/src/main/java/au/fintex/mnet/ViewerActivity.java`.
- Create `TouchForwarder.java`: pure logic for coalescing, ids and mapping through the video or picture size and letterbox.
- Tests go in `android/framework-tests/tests/au/fintex/mnet/TouchForwarderTest.java`.

- [ ] Write failing tests:
  - `forwardsDownMoveUpWithIds`
  - `coalescesMovesTo60PerSecond`
  - `mapsThroughVideoSize`
  - `tapsOnlyWithoutInputs`
  - `navBarSendsBackHomeRecents`
  - `keyboardSendsTextEnterBackspace`
  - `nothingSentWithoutControl`
- [ ] Implement, run Robolectric and the APK build, commit "Control the phone from Android with live touch, navigation and typing".

### Task 6: iPhone viewer: touch overlay, Zoom/Control toggle, navigation bar, keyboard

**Files:**
- Create `ios/TouchForwarder.swift` (Foundation only: coalescing, ids, mapping) and `ios/ControlOverlay.swift` (a UIKit view that forwards touches, plus the `UIKeyInput` field).
- Modify `ios/Viewer.swift` and `ios/project.yml`.
- Modify `scripts/test-ios-source.sh` to add `ios-tests/TouchForwarderTest.swift`, which includes `ControlInputsTest` cases.

- [ ] Write failing tests:
  - `forwardsDownMoveUpWithIds`
  - `coalescesMoves`
  - `mapsThroughShownSize`
  - `tapsOnlyWithoutInputs`
- [ ] Implement. Leave Swift compile to CI, then commit "Control the phone from iPhone with live touch, navigation and typing".

### Task 7: Documents and pull request

- [ ] Update `docs/session-layer.md` ("Input v1" and a new "Input v2" section) and add a `docs/STATUS.md` entry.
- [ ] Run the full verification:
  - `go vet`;
  - the race run;
  - Robolectric;
  - the APK build;
  - `check-source`;
  - the iOS Python checks;
  - the hosted iOS workflow run without upload.
- [ ] Push and open the pull request into `main`, noting that it includes pull requests 15 and 16 until they merge.
