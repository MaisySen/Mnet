# Full remote control of an Android phone: design

Date: 19 December 2026. Branch: `claude/realtime-control`, built on `claude/realtime-video` (pull request 16).

## Why

The owner views and controls their Android phone from their iPhone. Viewing is now smooth (pull requests 15 to 17), but control is limited to single taps and fixed scrolls. The owner asked for "drag, swipe, long-press, Back / Home / Recents, typing text, everything to perfect", and then asked for the entire work to be completed autonomously.

## Goals

- **Live touch.** A finger on the viewer drives a finger on the phone, as it moves: drag, swipe, scroll by dragging, long-press, and two-finger pinch.
- **Navigation.** Back, Home and Recents buttons, plus Notifications.
- **Typing.** Text, Enter and Backspace go into the focused field on the phone. This needs Android 13 or later on the phone. On older phones typing shows as unavailable.
- **After a turn.** Taps map correctly after the phone turns: each input event carries the picture size it was made against.
- **Viewers.** The iPhone and Android viewers both offer all of it.

## Non-goals

- Computers as hosts. That is the next project.
- Clipboard, file drag and drop, and hardware keyboard shortcuts beyond Enter and Backspace.
- Typing on Android 12 and older. That would need the accessibility service to read window content, which widens what it can see.

## Anti-goals

- **Input without consent.** Input reaches the phone only while its owner has allowed control, exactly as today. The approval text says plainly what control now includes.
- **Finger left down.** A gesture must never stay held after control is revoked or paused, the session ends, or the viewer leaves. The phone sees the finger lifted.
- **Older peers.** A 0.11.0 host must keep working for taps. A 0.11.0 viewer must keep working on a new host.

## Constraints

- **Wire.** `protoVersion` stays 1, and all new JSON fields are `omitempty`. The host says which inputs it supports; a viewer offers only those.
- **Android.** minSdk 24. Live strokes need `GestureDescription.StrokeDescription.continueStroke` (API 26). On API 24 and 25, a stroke is sent whole when the finger lifts. Typing uses `AccessibilityService.InputMethod` (API 33, `flagInputMethodEditor`).
- **Privacy.** The accessibility description and the privacy and Play declaration drafts in the repository say what the service now does.

## Approaches considered

1. **Extend the existing control channel and input stream (chosen).**
   - New input kinds and actions in `InputEvent`.
   - The host advertises its supported inputs in the control status.
   - The phone injects through the existing accessibility service.
   - One consent covers control, as today, with updated words.
2. **Separate consents for touch, navigation and typing** (`touch-v1` and `keys-v1` scopes). This is closer to the desktop pointer-only tier, but it means three questions for one person controlling their own phone, and the existing mobile viewers already request full control.
3. **An on-phone helper app with a system input method.** It would type on every Android version, but it means a second app and the owner switching keyboards, a heavy cost for little gain.

The owner handed over the how. Approach 1 keeps the consent model the owner already uses, says clearly what it covers, and reaches every goal.

## Design

**Wire (`internal/session`).** `InputEvent` gains:
- `ID int`, a pointer id;
- `Key string`, either `"enter"` or `"backspace"`;
- `FW` and `FH`, the picture size the viewer saw.

The kinds are:
- `pointer`, with actions `down`, `move`, `up`, `cancel`, plus the existing `click` and `scroll`;
- `nav`, with `Key` set to `back`, `home`, `recents` or `notifications`;
- `key`, with `Text` for typed text, or `Key`.

`ControlStatus` and the control channel's messages gain `Inputs []string`, which the host sends: `touch`, `nav`, `text`. A viewer that hears none offers taps only.

**Held state.** The mobile host guard keys held pointers by kind and ID. On release (revoke, pause, end, leave) it sends `cancel` for each held pointer.

**Android host (`MnetAccessibilityService`, `HostSessionService`).**
- **Live strokes.** A stroke engine turns `down` into a first segment and each `move` into `continueStroke` segments of about 16 to 50 ms. `up` ends the stroke and `cancel` ends it where it is.
- **Pinch.** Two pointer ids at once become two strokes in one gesture.
- **Long-press.** A held `down` without movement becomes a long-press.
- **Navigation.** `nav` maps to `performGlobalAction`.
- **Typing.** Text and keys go through `getInputMethod().getCurrentInputConnection()`: `commitText`, `deleteSurroundingText` and `sendKeyEvent`/`performEditorAction` for Enter.
- **Supported inputs.** The host advertises `touch` and `nav` when the accessibility service can dispatch gestures, and `text` only on API 33 and later with the input method connected.
- **Picture size.** Coordinates are validated against the frame. When `FW`/`FH` differ from the current picture, a same-orientation mismatch is scaled and an orientation mismatch is dropped.
- **Consent words.** The question says the viewer will be able to tap, swipe, type and use Back, Home, Recents and the notification shade on this phone for this session.

**Viewers.**
- **Android.** The touch listener forwards `down`, `move` and `up` with pointer ids in video pixels, with moves coalesced to at most 60 a second. It adds a navigation bar and a keyboard button that opens the soft keyboard on a hidden field and forwards text, Enter and Backspace.
- **iPhone.** A UIKit touch overlay (`UIViewRepresentable`) forwards touches the same way. A Zoom/Control toggle keeps local pinch zoom available. It adds a navigation bar and a keyboard field built on `UIKeyInput`.
- **Both.** Taps still work against 0.11.0 hosts: with no `Inputs`, the viewer sends `click` and `scroll` only.

## Left to the builder

Segment timing within the stated bounds, view layout details, and wording beyond the consent sentence above.
