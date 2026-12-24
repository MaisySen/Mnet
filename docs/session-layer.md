# Mnet session layer

Remote-desktop-style sessions between two Mnet peers, built on the mesh
that already exists. This is the layer TeamViewer's product adds on top
of its networking: screen, input, chat and file transfer as typed
streams over one connection.

## Readiness and security boundary

Implementation is not physical-platform certification. [STATUS](STATUS.md), [native validation](native-platform-validation.md) and [reliability](session-reliability.md) define the checks and remaining gaps.

WireGuard encrypts the mesh path, including relay traffic. The session protocol adds no second encryption layer. That does not remove its parser, consent, file and capture/input attack surfaces; independent review remains open. Pair-level ACLs and source-IP/name binding authorize the connection, not arbitrary application-port policy.

## Design

One TCP connection per session, dialed to the host's mesh IP on port
5909. Typed streams are multiplexed over it with priority classes, with bounded queues and weighted scheduling.

Priorities (0 is most urgent):

| Class | Use |
| --- | --- |
| 0 | Input events, session control: interactivity lives here |
| 1 | Screen frames |
| 2 | Chat, clipboard, capability messages |
| 3 | File transfer bulk data |

Weighted scheduling favors higher classes while giving bulk traffic progress. This is not a latency guarantee under every network or workload.

## Streams

| ID | Type | Direction | Payload |
| --- | --- | --- | --- |
| 0 | control | both | JSON: hello, capabilities, accept/refuse, end |
| 1 | screen | host to viewer | frame messages (codec, rects) |
| 2 | input | viewer to host | JSON pointer, key and nav events |
| 3 | chat | both | UTF-8 text |
| 4+ | file | both | offer, accept, chunks, acks |

Audio, shell and port forwarding are not implemented session capabilities. Adding them requires protocol, authorization and compatibility review.

## Wire format

Handshake on the control stream, then framed messages:

    header (12 bytes, big endian):
      u32 stream id
      u8  message type: 1=OPEN 2=DATA 3=FIN 4=RST 5=PING 6=PONG
      u8  priority class (0-3)
      u16 flags (reserved, zero)
      u32 payload length (max 1 MiB DATA, 16 KiB OPEN)
    payload

OPEN carries a JSON object describing the stream (codec, dimensions,
file name and size, ...). DATA on screen/input/chat/file carries the
payloads above. FIN half-closes, RST aborts. PING/PONG keep the path
warm and measure latency.

Current source caps active stream-table entries at 256, per-stream inbound queues at 16 frames, aggregate queued inbound DATA at 16 MiB, and individual OPEN metadata at 16 KiB before allocation/read. Inbound overflow closes the session. Queue credits return on consumption or stream release, including completion after FIN. These are separate retention limits, not a total session/process memory guarantee or protection from one blocked stream delaying the shared decoder. Decoded images and application-held copies have separate limits/lifetimes. The wire framing remains version 1; peers sending oversized OPEN metadata are now refused. Dynamic stream ids are split by side (viewer 4, 6, 8..., host 5, 7, 9...): an OPEN for an id in the receiver's own range that the receiver has not allocated ends the session, and a late OPEN echo for a stream the receiver already released is ignored.

## Screen v1

JPEG frames and 64x64 changed-tile deltas with periodic keyframes are implemented. Backend capture size, frame rate and quality vary; the desktop host typically requests 8fps and can adjust supported capture quality with observed RTT. Deltas are composited onto a previous frame. These are implementation choices, not measured physical-platform frame-rate guarantees.

Capture backends include Android MediaProjection, Linux X11/Wayland paths and Windows GDI. The Windows host asks for up to 15 pictures a second. X11 proof runs under Xvfb, and the Windows capture ran on the desktop of a GitHub runner; real GNOME portal/PipeWire and physical mobile capture remain open.

A screen-production failure now ends the host session transport instead of leaving a keepalive-connected frozen screen. That also ends its chat/file traffic; reconnect requires capture to work again. Recording-only output failure remains separate and does not end hosting. Full/delta/keyframe-fallback failure coverage and all-five CI pass at 0396795. A mobile owner-level callback/listener reuse test passes locally, not physical Android capture proof.

## Screen v2: binary frames and acknowledgements (18 December 2026)

A viewer built on this package says `screen_v2` in its hello. A host that hears it adds `v2` (and `deltas` when its capturer can send tile deltas) to the screen stream's OPEN, and from then on:

- **Frames are binary.** One version byte (2), one flags byte (1 a whole picture, 2 tiles), the sequence number, the capture time in Unix nanoseconds on the host's clock, then the picture's own bytes; tiles carry a count and, for each, x, y, w, h, a length and the bytes. JSON carried each picture as base64, a third larger.
- **The viewer acknowledges each frame** on a channel it opens with `{"kind":"mnet-screen-ack-v1"}`, four bytes per acknowledgement. One acknowledgement covers every earlier frame, so the viewer never waits for room to send one.
- **The host keeps no more frames on their way than the link delivers.** It makes a new picture only while fewer frames than its window are unacknowledged. The window starts at 2, grows slowly to at most 8 while acknowledgements come back about as fast as the fastest one lately, and halves (at most once a round trip, never below 1) when they come back more than 100 ms slower: a queue is building. A frame unacknowledged for 3 seconds is given up and the window goes to 1. Before this, a host made pictures at its own pace and queued up to 16 MiB of them, so on a slow link the viewer watched pictures seconds old and the delay kept growing.
- **A host without deltas** (phones) lets the viewer pass each JPEG on without decoding it in Go: the header is checked against the image limits and the application decodes it.

A host without `screen_v2` from the viewer sends JSON frames as before, and gates only on its own queue: it makes no picture while one is still waiting there. A viewer opens the acknowledgement channel only when the OPEN says `v2`, because an older host would take any stream the viewer opens for a file offer. `protoVersion` stays 1.

JPEG quality now follows how often pictures are held back, by the link or by the relay's allowance: it goes down by 10 when more than half the chances to send in a second were held, and up by 5 when fewer than a tenth were, between 35 and the round-trip band (70, 55 above 120 ms, 40 above 250 ms). A phone sends up to 20 pictures a second (12 before) and encodes a new one only once the last was taken or is 150 ms old.

`HostOptions.OnScreenStats` hears every five seconds what went: pictures and kilobits a second, how often pictures were held, the quality, whether the relay allowance applied, the window, frames in flight, the latest and shortest acknowledgement delay, and the round trip. The phone logs it as one `screen:` line. These figures say nothing about what the pictures show.

Measured on a simulated link of about 300 KB/s behind a 512 KB send buffer, at 60 pictures a second asked: pictures arrived about 2.15 s old with JSON frames and about 0.31 s old with version 2, with more of them a second (`TestScreenDoesNotQueueOnASlowLink`, `TestScreenLegacyQueuesOnASlowLink`). This is a fixture, not a phone or the relay.

## Screen video (H.264, 19 December 2026)

A host can send H.264 video instead of JPEG pictures, to a viewer that decodes it. A phone makes it with its hardware encoder, a Windows or Linux X11 computer with ffmpeg. This section holds for all of them, and tells how a phone does it; [Computers as hosts](#computers-as-hosts-and-the-browser-viewer-23-december-2026) tells the rest. Video sends only what changed between pictures, so the same link carries a sharper, smoother screen. `protoVersion` stays 1.

**Negotiation.**
- A viewer lists the codecs it decodes in its hello (`codecs`, for example `["h264"]`; the match is exact and lower case). The Android viewer lists `h264` when the phone has an AVC decoder of any kind (the one it uses is the one MediaCodec picks for the type, on a phone its hardware decoder; telling hardware from software needs Android 10), unless that device's video already failed on it (below). The iPhone viewer always lists it. The browser viewer lists it when the browser says that it decodes H.264 at 1920x1080, unless `--no-video` was given.
- A host uses video only for a viewer that says `screen_v2` and lists `h264`, only when its capturer can make video, and only after the encoder has started. The screen stream's OPEN then says `codec: "h264"` and carries the video's size. Its `fps` is the host's configured picture rate (20 on a phone, 15 on Windows, 8 on Linux), as for pictures; it is not the video's rate, which is up to 60 a second (30 at a size the encoder cannot run at 60).
- Anything else gets JPEG exactly as in Screen v2: an older app, a computer without a usable ffmpeg, a Wayland host, an encoder that will not start, a session whose video never started (below), and a phone with Send screen as video turned off. A session that has a recorder stays JPEG, because the recorder is MJPEG.

**Frames.** Flags in the version 2 frame header: 4 means video, an Annex-B access unit of the stream's codec; 8 means a keyframe, with its parameter sets (SPS and PPS) in front, where decoding can start. Flag 1 (a whole JPEG) may still appear in a video stream as a still: the "screen is off" notice, shown until the next keyframe. A viewer hands video units to the application in order, never joined or skipped, and none before the first keyframe. A still reaches the application in order with the video around it. The viewer writes into each keyframe's SPS that no picture is reordered (`h264.NoReorder`), which holds for everything Mnet sends, and for every viewer, phones included. A decoder that is not told waits for several pictures before it shows the first.

**The viewer asks for a keyframe.** When its decoder fails, falls behind or loses the surface, the viewer sends one byte, `{1}`, on the acknowledgement channel (acknowledgements stay four bytes). The engine's viewer does the same by itself when a video frame cannot be read, since the units after it are dropped until a keyframe. The host asks its encoder for a keyframe, at most about once in half a second; a request that comes too early is held, not lost. A host that is older, or sends JPEG, ignores it. The viewer asks again every second while it still waits for a keyframe. Before the first keyframe it asks for nothing: the host starts with one.

**Bitrate.** From the viewer's acknowledgements:
- start at 2 Mbit/s, or at the relay cap if that is lower; range 150 kbit/s to 12 Mbit/s;
- cut to 70% when acknowledgements show more than 150 ms of queueing, at most every 500 ms;
- raise by 8% when they show less than 50 ms, at most every second;
- a change is sent to the encoder only if it moves the rate by 5% or more, except that the relay cap always applies: the rate never exceeds 85% of `HostOptions.ScreenBytesPerSecond` (about 850 kbit/s at 125 KB/s), however small the trim;
- queueing measured on a keyframe's acknowledgement, or on that of a unit sent while a keyframe was still on its way, may raise the rate but never cuts it. A keyframe is several times the size of the units around it, and the units behind it wait for it to cross: without this, every periodic keyframe cut the rate by 30%. A link that is really behind still shows as lateness, and drop mode still starts.

**Drop mode.** The host never lets lag build up. It enters drop mode when the oldest unacknowledged unit is older than the shortest acknowledgement delay plus 400 ms, or when the relay's allowance is spent. In drop mode it halves the bitrate (once per episode, and a clear acknowledgement cannot undo the halving at once), discards every video unit it pulls (stills still go: they need no keyframe), and waits until all units already sent are acknowledged and about a second of relay allowance has built up. Only then does it ask the encoder for one keyframe and resume from it. Leaving at the next keyframe, as first planned, would put a stalled link straight back into drop mode with a flood of keyframes. If the keyframe does not come within a second it asks once more. Before the first acknowledgement after a start or a resume the host is patient: 2 seconds, not 400 ms, so a slow first round trip is not mistaken for a backlog. An oversized unit is dropped the same way.

**Access and pause.** Video goes through the same checks as pictures: no unit leaves unless the viewer's access allows the screen. While the viewer is paused (away) nothing is asked of the encoder, and each pull waits out its time (about 100 ms) instead of returning at once; the host's video loop also waits out the rest of that time whenever its source answers early with nothing, so it never spins. When the viewer is back the host asks for a keyframe and discards delta units until one arrives, all in the same pull, so the viewer never decodes new frames against pictures it did not see.

**One encoder, one owner (phones).** A phone has one encoder, and starting video releases whatever an earlier start left running, whether or not the new start succeeds. The phone bridge keeps one owner per host run: the connection whose start reached the app last. A connection that is not the owner reaches the encoder no more: its stop, bitrate and keyframe requests go nowhere, and its next pull ends its screen. This matters when a viewer comes back while its old connection is still ending: that connection's late stop would otherwise release the new encoder and end the new screen. The owner check and the call to the app are one step, so a stop already in the app ends before a newer start reaches it. The engine stops each connection's video itself, on every way a connection ends, so the Android app no longer stops video when it hears that a session ended: that can be heard after the next session's video started.

**Video that never starts.** An encoder that starts and makes neither a keyframe nor a still within 3 seconds, the viewer's time away not counted, ends the screen. The session is marked, its viewer comes back as after any lost connection, and the session goes on as pictures for the rest of its life. The time is measured on what the encoder hands over, not on what the viewer acknowledges, so a keyframe the relay takes long to carry is on time. A still counts, because a phone whose screen is off holds video until it comes on; an encoder that fails while the screen is off at the start is therefore not caught this way, and Send screen as video (below) covers it.

**Android host (`VideoEncoder`).** A MediaCodec AVC encoder with an input surface; the virtual display draws straight into it, and the picture reader returns when video stops.
- Size: the screen's shape fitted to the encoder's capabilities, in multiples of 16 (the screen is letterboxed into it, and taps are mapped through the bars). A size must be one the encoder runs at 30 a second at least (`areSizeAndRateSupported`); it runs at 60 when the encoder takes that at the size, else at 30, and is told which.
- Settings: repeat the previous frame after 100 ms, so a still screen sharpens; a keyframe every 10 seconds; no B-frames on Android 10 (SDK 29) and later; realtime priority and `KEY_LATENCY` where the SDK has them (minSdk 24 stays). Parameter sets are put in front of every keyframe.
- Queue: at most 120 units wait. A keyframe replaces everything queued before it, apart from the newest still. When it fills, the deltas are dropped and a keyframe is requested.
- Screen off: the notice is sent as a still, video (keyframes included) is held until the screen is on again, and then a keyframe is requested.
- A failed encoder ends the screen cleanly, so the viewer's resume makes a new session.
- Settings, Advanced, **Send screen as video**: on by default. Off, every start of video gives pictures, for a viewer that sees a black screen. It is on the sharing phone only, since the host decides video; it covers iPhone viewers too.

**Rotation.** When the phone turns, the host rebuilds the encoder at the turned size, swaps it in atomically, starts with a keyframe and updates the input geometry, so taps keep landing where they should. A phone that cannot run two hardware encoders at once releases the old one and starts again; during that swap it sends empty units, and if the second start also fails it tries once more at the old size, and then ends the session so a resume makes a fresh one. A tap sent just before a turn may land in the old orientation; live touch now carries the frame size ([Input v2](#input-v2-full-control-of-a-shared-phone-22-december-2026)), a whole click still does not.

**Android viewer (`VideoDecoder`).** A MediaCodec decoder (the one picked for the type, on a phone its hardware decoder) into a `SurfaceView` under the picture, configured from the first keyframe's parameter sets and rebuilt when they change. It refuses sizes beyond the Android viewer's limits and bounds its input buffer from the picture size, so a hostile parameter set cannot ask for a huge buffer. Waiting units are capped in count (120) and in bytes (about 16 MiB); past that it drops until a keyframe and asks for one. Any decoder error, a surface change or a unit that does not fit restarts decoding at the next keyframe and asks for it. The surface is released before a reconnect takes it. When the phone cannot decode a device's video three times in one session (a keyframe that opens no decoder, or a decoder that fails while decoding; a surface going, a full queue or a buffer to enlarge do not count), it asks that device for pictures from its next connection on, for as long as the app runs. The count starts again at 0 in each new session, and the connection that failed is left as it is: it keeps showing what it can and is never dropped or reconnected for this, so the pictures begin only when the next connection is made.

**iPhone viewer.** `H264Stream` splits Annex-B, extracts SPS and PPS and makes AVCC data; `VideoRenderer` builds the format description and sample buffers for an `AVSampleBufferDisplayLayer` (VideoToolbox decodes in hardware). It keeps to the same size limit as Android, and asks for a keyframe when a format cannot be made or the layer fails. What waits on its queue is bounded as on Android, 120 units and 16 MiB; past that, or when the layer has no room for a delta, it drops until the next keyframe and asks for one, and a keyframe makes whatever waits before it unnecessary. Video goes on, and its size is told, only once a keyframe's picture is enqueued: parameter sets alone ask for a keyframe instead. Bytes with no start code also lose the picture. It has no fallback to pictures of its own; Send screen as video on the sharing phone covers a stream it cannot show.

**Tested.**
- Go: unit and end-to-end tests for the wire flags and their encoder rules, the codec negotiation (an older viewer or host gets JPEG, a recorder keeps JPEG), the bitrate rules (periodic keyframes on a steady link keep the rate), drop mode and its stall recovery, the patience before the first acknowledgement, the idle source and the paused viewer (no spinning), the access and pause guard, the encoder's one owner (an older connection's late stop leaves the newer encoder running), the keyframe request both ways and in the phone bridge, the viewer's request after a broken frame, and video that never starts (the session comes back as pictures, over the mesh test network). `go test ./internal/session` and `go test ./mobile` pass, and both pass under the race detector on Linux.
- Android: the framework (Robolectric) suite, 1007 cases, passes locally; it covers the encoder (and its 30 a second fallback), the decoder, the viewer page and its fallback to pictures, the service's start, stop and rotation, a late session end that leaves the next video running, Send screen as video, and the one-encoder fallback with a fake MediaCodec. The APK builds (`android/build.sh`).

**Not tested.**
- Any phone: no real encoder or decoder has run, so device behaviour is open. That includes vendor codec quirks, how 120 Hz panels and variable-rate encoders behave, and what a phone does when the display refuses the switch to the encoder's surface.
- Two encoders at once, and rotation, on real devices.
- The live relay: the bitrate rules have run against a simulated link only.
- The iPhone app and its Swift tests: they compile only in hosted CI (there is no Swift compiler here), so the Swift code is unproven until CI and a TestFlight build run it.

## Input v1

New Android source makes session admission view-only, including its auto-accept option. The host can use **Remote control** to approve taps/scrolling separately for that viewer, or revoke input while viewing continues. Session end/hosting stop clears the approval. Each new control dialog and answer rotates a one-use handle, so stale dialogs cannot approve a later viewer or restore control after a newer same-viewer decision. Opening control management pauses remote input before the dialog appears; Keep explicitly resumes, while Revoke/cancel stays off. Android's actual input callback and accessibility-hosting gate enforce that decision. This is a local attended control boundary, not Multies authentication, a viewer-side request/status protocol or cross-platform separate consent. Disposable API34/36 native runs have exercised separate approval, real taps, revoke preserving viewing and stop closing the peer, with inspected revoke screenshots. Same-viewer stale-answer rejection has framework simulation coverage; physical/OEM behavior is unverified. Native DNS reliability still fails intermittently and is tracked separately in STATUS. A gesture already dispatched to Android may finish when control is revoked.

JSON events, one per DATA message on the input stream: {"kind":"pointer","x":..,"y":..,"button":..,"action":..}
and {"kind":"key","text":..} in host coordinates. A whole tap is `action` `click`. A scroll is `scroll` with `dy`. Linux hosts inject with XTEST or ydotool, the Windows host with SendInput. An Android host injects accessibility gestures. Each event also carries `control_session` and `control_request`, and the host applies it only while that exact request is allowed. Input v1 is what older viewers use. Live touch, navigation and typing are Input v2, which phones, Windows computers and Linux X11 computers take.

## Input v2: full control of a shared phone (22 December 2026)

**Events.** The same JSON and stream as v1. `protoVersion` stays 1.

| Field | Meaning |
| --- | --- |
| `kind` | `pointer`, `key` or `nav` |
| `action` | pointer: `down`, `move`, `up`, `cancel`, `click`, `scroll`. key: `down` and `up` for a key that is held; left out for a whole press |
| `id` | the finger, 0 or more; left out when 0 |
| `x`, `y` | a point in the picture's own pixels; left out when 0 |
| `fw`, `fh` | the size of the picture the viewer was looking at; both or neither |
| `dx`, `dy` | how far a scroll goes, sideways and up or down; a phone takes only the direction of `dy` |
| `key` | for `nav`: `back`, `home`, `recents`, `notifications`. For `key`: `enter`, `backspace`, and for a host that takes `keys` the names in [the whole keyboard](#the-whole-keyboard) |
| `mods` | for a host that takes `keys`. For `key` with a name: the modifiers of a shortcut, any of `ctrl`, `alt`, `shift`, `meta`. For `pointer` with `down`, `click` or `scroll`: any of `ctrl`, `alt`, `shift` |
| `text` | for `key`: the typed text. An event has `text` or `key`, never both |
| `clock` | when the viewer sent the event, in milliseconds by its own clock since its session began, 1 or more. `session.Viewer` sets it, so no viewer does it itself. Anything there but a whole number counts as left out |

Fingers also carry `button` `left`. The limits are ten fingers, and 1,000 UTF-16 units of `text` in one event. The viewers split longer text without cutting a character. A line break typed on the iPhone goes as `enter`.

**What a host takes.** The control status has an `inputs` list, of `touch`, `nav`, `text` and `keys`. Computers list `touch`, `text` and `keys`, and what they make of them is in [Computers as hosts](#computers-as-hosts-and-the-browser-viewer-23-december-2026). An Android host lists `touch` and `nav` while Mnet's Accessibility service is connected, and `text` too from Android 13 once Android has given the service its input method. The list is read when a viewer is served and at each control decision, and again when the service connects or goes (`RefreshControlInputs`); a change is sent as a new status revision. Unknown names are dropped. `SessionViewer.ControlInputs` gives the viewer the list, comma separated.

**Older apps.** An older host sends no `inputs`, so a new viewer's touch becomes whole clicks, as before. Linux Wayland hosts and pointer-only grants send none either. An older viewer ignores the field and sends what it always did; a new phone still takes its click and its fixed scroll. A pointer-only grant refuses `id`, `key`, `mods`, `fw`, `fh`, text and button holds; it takes `clock`. Hosts of 0.10 and 0.11 do not know `clock` and `mods` and skip them; `mods` is never sent to them.

**Coalescing and timing.** Each viewer sends at most one move every 17 ms for each finger, and the newest point wins. An `up` carries the final point. While 32 events wait to be sent, further moves are dropped; nothing else is. A finger held still is sent again each second. The phone lets every finger go when it has heard nothing about any finger for 2 seconds; it checks twice a second. A computer does the same with a button.

**What the phone checks.** Numbers must be whole. A new finger outside the picture is refused; a finger dragged past the edge stays on the edge. An event made against a picture of the other orientation is dropped and that finger lets go. The same shape at another size is scaled into the current picture.

**What each Android version does.**
- Android 8 and later: live strokes (`continueStroke`). Each part lasts 16 to 50 ms. Android plays one gesture at a time, so while one plays each finger keeps only its newest point. All fingers go in one gesture, so two can pinch.
- Android 7: no live strokes. The phone keeps each finger's path and sends one whole gesture when the last finger lifts. The gesture is played within two seconds; a longer one is played faster.
- `back`, `home`, `recents` and `notifications` are Android's global actions, on every supported version.
- Typing needs Android 13 and an open text field. Text is committed into the field and Backspace is a key press. Enter does the field's own action (search, go, send, next, done), or presses Enter when it has none. The phone does not read what the field holds.

**Letting go and the end of control.** Control ends when the phone revokes or pauses it, opens its control question, ends the session or stops sharing, when the viewer withdraws the request, when its permission no longer covers control, or when the Accessibility service is switched off. Android refusing a gesture ends it too, as does a change of screen size or rotation while pictures (not video) are sent. Held fingers then let go without a tap: the phone cancels them, and the Go host sends `cancel` for every finger still down when control is not allowed, the viewer is away or the connection ends. It holds only pointers, at most 32, and passes on no further `down` while 32 are held; a `key` or `nav` event is never sent again. A `cancel` is never refused, and on the phone it lets go of the whole gesture, so of every finger. Fingers also let go when the video turns, starts or stops, and when Android cancels a gesture because someone touched the phone. On Android 7 a gesture already playing ends within two seconds. The viewers lift their fingers when control ends, when the page goes behind another and when the picture's place on the screen changes.

On the iPhone, fingers on the picture go to the phone while it takes touch; Zoom turns that off, so a pinch moves the picture and a tap goes as a click.

## Computers as hosts, and the browser viewer (23 December 2026)

A computer shares its screen with one of three hosts. The wire format is the one above.

| Host | System | Who allows it | Sessions at once | Lists |
| --- | --- | --- | --- | --- |
| `mnet session host` | Windows, in the signed-in person's session | that person, once for viewing and once for control | 1 | `touch`, `text`, `keys` |
| `mnetd -session-host -session-attended` | Linux X11 | the person at the computer, once for each | 1 | the same, while a grant for the whole mouse and keyboard is on |
| `mnetd -session-host -session-auto-accept` | Linux X11 or Wayland | nobody | 4 | the same on X11, once the viewer has control; nothing on Wayland |

None of them lists `nav`, and all drop it.

### The Windows host

The mnetd service has no desktop to see, so `mnet session host` runs as an ordinary program of the person (`internal/deskhost`, with `internal/winscreen` for capture and input). It asks the service who the approved devices are, with the [read-only capability](operations.md#local-daemon-api-authentication) when Windows denies the full one, and first checks that the program which answers is the process of the `mnetd` service.

- **Access** is asked again eight times a second. A no ends the session at once, and so does a service that refuses the question. An answer that does not come is asked for again; when the service has given no fresh answer for a second, the session ends. A service that has just started again answers with an empty list until it is on its network, and that is a no. A session is therefore not meant to outlast a sleep of the shared computer: the viewer asks again after it.
- **The two questions** wait 45 seconds for viewing and 30 for control. Only OK allows. An OK counts only after the box was visible, with the computer unlocked and no window over the box, for a second in which nobody used the keyboard or the mouse; one that comes earlier brings the question back. The box stays above ordinary windows. A window that lies over it all the same makes that second start again. After the answer the window that had the keyboard before has it again, unless the person went to another one.
- **After a no**, an unanswered question, a request the viewer withdrew, or a session ended from here, that viewer has to wait 5 seconds, doubled each time up to 5 minutes. After control was refused or taken back the same holds for control. A yes that counts clears it.
- **The secure desktop** (UAC, the lock screen) can be neither captured nor controlled. The last picture stays and input is dropped until it is gone. While the window of a program that runs as Administrator is in front, Windows refuses all input of the host, not only for that window. It does not say so to the host, so neither the viewer nor the person is told.
- **The primary monitor** only. When its size changes, sharing starts again and the viewer has to ask again.
- Windows gives Ctrl+Alt+Delete and Windows+L to no program, so those two are refused with nothing pressed.
- It takes no files and keeps no audit log; it writes what happens to its console.

### Video from a computer

`internal/ffvideo` runs `ffmpeg`, found on the PATH, and passes its H.264 on. Without a usable one the screen goes as pictures.

- **Capture:** `ddagrab`, else `gdigrab`, on Windows; `x11grab` on Linux X11. At most 1920 pixels on the long side and 60 pictures a second. `ddagrab` takes the first output of the first graphics card. By Microsoft's documentation of `EnumAdapters1` and `EnumOutputs` that is the primary monitor; no computer with several monitors has tried it.
- **Encoder:** the first that works in a trial, of `h264_nvenc`, `h264_qsv`, `h264_amf`, `h264_mf` (hardware only) and `libx264` on Windows, and of `h264_nvenc` and `libx264` on Linux. A keyframe comes every 2 seconds.
- **When it is tried:** on Windows each time sharing starts, also after a change of the screen's size, before the host says Ready and for up to 30 seconds; after installing ffmpeg, start the command again. On Linux in the background when hosting starts: sessions before the answer go as pictures, and when the trial failed 5 minutes ago or more, the next session has it tried again.
- **Bitrate:** ffmpeg cannot change it while it runs. A change of 30% or more starts a second ffmpeg, at most every 5 seconds, which takes over at its first keyframe.
- **An encoder that runs only once at a time** is found by trying, not from a list: when two such restarts in a row fail beside the running ffmpeg, restarts stop the old one first, for 5 minutes or until the video starts again. The video then stands still at each restart for as long as the encoder takes to open, so there are few:
  - A cut goes as before: 30% or more, 5 seconds after the last start.
  - A raise waits until the bitrate asked for has not risen for 5 seconds, 15 seconds after the last start and a minute after a cut. It goes to 80% of the bitrate asked for, in two steps at most: halfway by ratio, then the rest.
  - For 5 minutes after a cut, a raise stays at 70% or less of the bitrate that was too much: the one before the first of the cuts that come within a minute of each other. That time doubles with each cut that comes within a minute of a raise, up to 80 minutes.
  - It starts at 2 Mbit/s like any other: at the start nobody knows yet that the encoder runs only once.
- **Keyframes on request:** ffmpeg is started again only when no keyframe came in the last 2 seconds, or 4 where the encoder runs only once at a time.
- **On Linux** version 4.4 or later is needed, `MNET_VIDEO=off` in mnetd's environment keeps every session in pictures, and a host that records uses pictures too. The log names the capture and the encoder, or says once for each reason why there is no video.
- While video runs, the viewer's positions are in the video's pixels, and the host maps them to the whole screen.
- A viewer reached through the relay, or by an unknown path, is held to the relay's allowance, with video and with pictures.

### The whole keyboard

A host that lists `keys` takes every key and shortcut. The names and rules are in `internal/session/keys.go`, once for all hosts and viewers.
- Keys with a name: `enter`, `backspace`, `tab`, `escape`, `insert`, `delete`, `home`, `end`, `pageup`, `pagedown`, `up`, `down`, `left`, `right`, `f1` to `f12`, `printscreen`, and `meta` (the Windows key).
- `a` to `z`, `0` to `9`, `space` and the signs `plus`, `minus`, `equals`, `comma`, `period`, `slash`, `backslash`, `semicolon`, `quote`, `bracketleft`, `bracketright` and `backquote` are keys only together with `ctrl`, `alt` or `meta`. What a person types goes as `text`.
- A sign means the sign, not a place on a keyboard. The host presses the key that has it in the layout of the shared computer, with Shift if it needs that there, and refuses one that the layout has not, or has only with AltGr. The viewer sends `shift` with a sign only when it was held on top of what the viewer's own keyboard needs.
- A key with `mods` is a shortcut, and always a whole press: the host presses the modifiers in the order `ctrl`, `alt`, `shift`, `meta`, then the key, and lets go in reverse. It lets go of all of them even when a part is refused.
- A key without `mods` may be held with `down` and `up`. A `down` for a key that is down already is a repeat: the viewer decides when a key repeats. `printscreen` and `meta` are only pressed whole, and `meta` never has `mods`.
- `mods` with the mouse: the host presses them for a `click` or a `scroll` and lets them go with it. With a `down` they stay down until that button is let go, in whatever way, and the button goes first. Neither `move` nor `up` has `mods`, and `meta` never goes with the mouse. So a modifier that is pressed or let go in the middle of a drag is not passed on: Ctrl just before a file is dropped does not turn the move into a copy.
- A `key` event has no field of a pointer: one with `x`, `y`, `button`, `dx`, `dy`, `id`, `fw` or `fh` is refused.
- A held key that is not heard of for 2 seconds is let go, each by its own time, while the rest goes on. A lift that could not be injected does not count: the key stays held, and falls silent. A viewer holds 32 keys at most, and an `up` for a key it does not hold does nothing. What lets go of a held button lets go of held keys too.
- A name or modifier that is not listed is refused, never guessed. Everything here is refused under a pointer-only grant.
- A host that does not list `keys` gets text, `enter` and `backspace` only: a new viewer sends it nothing else, and a new host refuses it.

### Fingers on a computer

A phone's fingers become one mouse, by the same code on Windows and Linux X11 (`internal/fingers`).

- One finger works the mouse. It does nothing when it lands, since the computer cannot know yet what it will be:
  - **Tap** (lifts within half a second): a left click where it landed. A second tap close by and within half a second lands on the same spot, as a double click must.
  - **Drag** (moves away, at once or after a rest): the left button goes down where the finger landed, and follows it until it lifts. It goes down 80 ms after the finger landed at the earliest, since a second finger may be on its way; what the finger did until then is made up for. When the finger stops dead within those 80 ms, its next word can be the repeat a second later, and the drag begins only then.
  - **Long press** (rests for half a second or more, then lifts): a right click. It comes when the finger lifts, not before.
  - **Two fingers**: they scroll, up and down or sideways, and the content follows them. Nothing is clicked until both are up, even when they never move.
- A finger may roll by a hundredth of the picture's long side and still count as resting.
- Two fingers scroll by the movement of the middle between them, so a pinch scrolls little or nothing. There is no zoom. A swipe over the picture's height is 12 wheel notches, about a screenful, on Windows in steps smaller than a notch. A scroll keeps the way it set out in. One finger can lift and land again, and the two go on. A third finger does nothing.
- A second finger that lands after the button went down does nothing.
- A `cancel` before the button is down clicks nothing. During a drag it lets the button go where the mouse is, and that can still click: neither system can call a press off.
- An event against a picture of another size is dropped. An `up` against one counts as a `cancel`. An event without `fw` and `fh` is taken as before.
- When nothing at all is heard for 2 seconds while a finger is down, the finger is forgotten: a held button is let go, and what was still waiting never clicks. That does not apply to a viewer that sends no `fw`, `fh` or `id`, which says nothing while its button is held still. A press with `mods` is no such case: it is let go after 2 seconds like any other, and one that comes under a button of such a viewer does nothing.
- How long a finger rested, and how soon it tapped again, goes by the difference of the two events' `clock` when both have one, so that a lift which the network held up does not turn a tap into a right click. Two times that run backwards, or differ from the times of arrival by more than 2 seconds, are not believed, and the times of arrival count. A viewer can write any number there, so nothing else uses it: not the 2 seconds of silence, not the 80 ms, and no permission.
- A tap, a long press or a drag takes the `mods` of the `down` it began with. A scroll with two fingers has none.
- A viewer with a mouse shows it by moving with no button held, or by using another button than the left. Its buttons go down and up at once, and its wheel turns by whole notches. The same holds for a viewer that sends no `fw`, `fh` or `id`.
- Every click and every turn of the wheel needs control to be allowed at that moment, not only when the finger landed.

### What differs on Linux

An X11 host of mnetd takes fingers and keys by the rules above, with these differences:
- **Scrolling goes by whole notches**, since X11 has no smaller ones. Up and down are the buttons 4 and 5, sideways 6 and 7. One event turns at most 50 notches each way.
- **Keys** are found by their X symbol in the map that the keyboard of XTEST has at that moment, and nothing in that map is changed or borrowed for one. It is XTEST that presses them, and programs read a key by the keyboard it comes from. The keyboard that someone at the computer types on can have another layout.
  - A sign is looked for in the layout in use, plain and with Shift. In a third or fourth layout every sign is refused: the server's list does not say where the symbols of those begin.
  - A letter or a digit is the key that has it in the layout in use, or else in another one, as programs look for shortcuts themselves. With one layout, a letter that needs AltGr there does not count. A keyboard without Latin letters uses the place of the key on a US keyboard. In a third or fourth layout a letter that two of the layouts have on different keys is refused, since it could be the wrong one.
  - Each `down` of a key is a whole press, and `up` does nothing. X repeats a key that is down by itself, and would go on while the viewer's line stands still. So a program that wants to see a key held, such as a game, sees it pressed again and again.
  - Ctrl+Alt with F1 to F12 is refused, whoever holds the Ctrl or the Alt: it can switch to another console, away from X. Ctrl+Alt+Delete and Super+L do what the desktop does for them.
  - A modifier that the keyboard does not have refuses the whole event.
- **Letting go.** Buttons, and after them the modifiers they were pressed with, are let go, before anything else ends, when the viewer has said nothing for 2 seconds, when control is revoked, paused or withdrawn, when the viewer or its access goes, when the picture changes size, and when the host stops. A release that the X server refuses is tried again eight times a second on a headless host, over a new connection when the old one is lost. An attended host ends the session instead, and its input process lets go as it ends. If that process is killed, mnetd lets go of what it held. A text that is still being typed stops when control ends, on both. The time it takes to type is not silence of the viewer, whose next events wait behind it: the 2 seconds go on after it. So a button that is held while a text is typed stays down for the rest of that text, and of the texts already on their way. When the connection is lost meanwhile, this ends within about a minute. Control that ends lets go at once.
- **Someone at the computer.** A key that is down there already is refused, and a modifier that is down there is neither pressed again nor let go. An attended host also refuses a key while a modifier is down that the viewer did not ask for: Delete with someone's Shift would be another command. On an attended host a press, click or wheel notch of a button that is already down there is refused, and so is the release that belongs to it. The finger that made it does nothing until it lands again. Under a grant for the whole mouse and keyboard the session goes on; a pointer-only grant ends it. The input process also refuses to start when the screen is not the size that is captured, so control is declined.
- **An attended host** (`-session-attended`) lists the inputs only while a grant for the whole mouse and keyboard is on. Its question says that the viewer will use the pointer and the whole keyboard, with shortcuts. An Allow in the first second of a question, for viewing or for control, does not count, and the question is asked again. A pointer-only grant lists nothing and works as before: moves, whole clicks and the wheel. The phone apps and the browser viewer ask for the whole grant, `mnet session point` for the pointer alone. Of these only the browser viewer sends keys other than `enter` and `backspace`, and shortcuts. Text goes only as far as the [attended text path](attended-text-ownership.md) does: characters that the keyboard layout has, plain or with Shift. Text with any other character is refused whole. The viewer is not told, and control goes on.
- **A headless host** (`-session-auto-accept`) offers a control channel to a viewer that says it knows control (`control_v1`) and may control. A request is allowed at once, without a question, as nobody is there to answer; the viewer's access is asked again for each event, and control ends when that access does. From its first request on, only events that carry the grant count. What the viewer still held from before is let go then. A viewer that never asks keeps the input it had before there was a channel: its events go to the mouse as they are, it gets no keys but `enter` and `backspace` and no modifiers, and each of its wheel events is one notch, up for a `dy` below 0 and down for any other.
- **Wayland hosts list nothing** and offer no channel. Viewers that send input without asking for control are taken as before; phone apps ask, so they can only watch. `ydotool` cannot place the pointer: it sends it to the top left corner and then moves it from there, through the desktop's pointer acceleration. A button held during that would drag across the screen. The wheel does not work there either: in `ydotool` 1 the codes the host gives it are extra buttons of the mouse.

### The browser viewer

`mnet session web <peer>` shows the screen of a phone or a computer in a page of this computer's browser, and sends the mouse and the keyboard back. The command is the viewer: it dials the host and serves the page (`cmd/mnet/web*.go`, `cmd/mnet/web/`). It runs on Windows, macOS and Linux.

- **Who can reach the page.** It is served on 127.0.0.1 only, to requests made to that address and from the page itself, and only with a one-use token from the address. The token stands after the `#`, which browsers send to nobody. It is good for a minute; when somebody uses it a second time, the session ends. The page never sees the daemon's token or the grant.
- **One page, one session.** Closing the page ends the session. Nothing connects again by itself, since that would ask the person there again.
- **Access** is asked of this computer's own daemon every second, by every `mnet session` viewer. A no ends the session at once. An answer that does not come is asked for again; when none comes within 2 seconds, 3 after the last one, the session ends ([details](cli-session-authorization.md)).
- **Video** is decoded by the browser (WebCodecs), pictures are JPEG. The page confirms each unit when its decoder has taken it. When the page falls behind, what waits is dropped and a keyframe is asked for. A decoder that fails again and again ends the session, and so does video of which the page has made no picture 15 seconds after the host said yes. The page then says to use `--no-video`.
- **Input** follows what the host lists. A computer that lists `touch`, `text` and `keys` gets every button, drags, the wheel, typed text, keys and shortcuts. A phone gets one finger, its four buttons and text. A pointer-only grant gets whole clicks and single wheel steps. A phone with Mnet 0.11 lists nothing and gets whole clicks and single scrolls too. A press that drags goes to it as `down`, `move` and `up`, which it ignores, so dragging does nothing there. A headless Linux host with Mnet 0.11 opens no control channel, so the page can only show its screen.
- **An attended Linux host** is asked for the whole grant. One with Mnet 0.11 lists nothing under it, and ends the session at an event that it cannot do, such as a character that its keyboard layout does not have. The page sends it moves, whole clicks and single wheel steps only, and says that only the pointer works there. A click or a wheel step still ends the session when the person there holds that same button down.
- **Keys:** a key alone is held for as long as the person holds it, a shortcut goes whole, and characters go as text. The page's **Keys** button sends the ones a browser keeps for itself. Ctrl+Alt+Shift, let go together, leaves the picture.
- **Letting go.** The page repeats a held button every second. When the page says nothing of a held button or key for 3 seconds, loses the focus or gets another grant, what is held is let go. While the link stands still, moves and repeats are dropped, not played back later.

### Tested

- **The whole `mnet session host` on GitHub's Windows runner**, one computer without a graphics card: `mnetd` as the service on a real Wintun adapter, joined with an invite, the firewall rule, the host with an ordinary person's rights, both questions answered, H.264 video, a tap, the mouse, a drag, text and Ctrl+S, a second session, and Ctrl+C with a button and a key down. The viewer was a second device in a process of its own beside the host, not the browser page or a phone.
- **The parts of that host by themselves**, on the same kind of runner: capture, video of its 1024x768 screen with `gdigrab` and `libx264` at about 32 pictures a second, mouse, wheel, drags, Unicode text, a phone's tap, long press and two-finger scroll sent as events, every named key, shortcuts with letters and signs, Ctrl+click, Shift+drag, letting go, and the question answered with mouse and keyboard.
- **Under Xvfb in WSL**, a private X server that shows nothing: the same input on both Linux modes with stand-in viewers, video with ffmpeg 4.4.2 and `libx264`, and what is let go when either side ends or is killed.
- **In headless Chrome 159** against a stand-in host on the same computer: video at 1920x1080, clicks, typing, shortcuts, a change of size and recovery. The page's rules for input and decoding have tests that run in Node.
- The numbers are in [STATUS](STATUS.md).

### Not tested

- The whole Windows host between two computers and over a real network, or with the browser page or a phone app as its viewer.
- A real phone, a second computer or a person with any of this, and a real Linux desktop.
- UAC prompts and the lock screen, several monitors, scaled displays, two people signed in to one computer, and the live relay.
- `h264_nvenc` and `h264_amf`. `h264_qsv` ran on one PC with an Intel graphics card.
- Safari and Firefox, Chrome on macOS and Linux, input methods for Chinese, Japanese and Korean, and real keyboards of other layouts.
- How the finger rules feel, and Wayland with any of the new viewers.

## Chat v1

UTF-8 text, one DATA message per line.

## File v1

Offer (name, size, sha256), acceptance, 256KiB chunks and final digest ACK. Priority class 3. Receiver acceptance starts from offset zero; resumable transfers are not implemented. Reception requires an explicit configured destination. An empty destination refuses before storage rather than writing into the process working directory; mobile-host and viewer defaults therefore cannot currently receive files. Configured desktop reception is not per-file user consent. Names use a shared portable basename rejection policy, and completed files are published atomically without overwrite after length/digest validation.

## Security model

The mesh authenticates and encrypts the path; the host decides consent:
an accept prompt/app policy or explicit auto-accept on the headless daemon, optionally narrowed by an allowlist. The Linux desktop host records accept/refuse/end in its state-directory audit log; the Windows host keeps none. A symmetric audit on every viewer/platform is not guaranteed. No
passwords on top of the mesh.

## Who may open a session in a workspace network

In a workspace network admission depends on what the host's owner gave the viewer, and it is asked again for as long as the session lasts:

- The viewer needs view. The host looks at this before it asks anyone, after the answer, and eight times a second during the session. A session whose viewer may no longer view ends, and nothing it sent afterwards is applied.
- Every tap and key needs control at that moment. When control is taken away the host revokes it and the picture goes on. A request for control from a viewer that has view only is declined without asking anyone.
- What counts is the lower of what the map says and what the host's own list says, so a permission the owner lowers on the device counts before the server has heard of it.

The greeting (`Hello`) has a field `user_verified`: the viewer's app confirmed its user by face, fingerprint or passcode in the last 60 seconds. It is the app's word. It opens nothing by itself; it is one more condition for a viewer the owner always allows.

**Without asking.** A host started with `StartSharing` lets a viewer in without asking when an Always allow entry covers the viewer's WireGuard key, the entry is not paused, ended or suspended, the greeting says the user was confirmed, and the permission still reaches view. The app is told before the first picture (`OnUnattended`). The level is the lower of the entry and the permission. With control, the host marks the control channel as granted when it opens it; the viewer then requests control by itself and the host allows it. Once someone at the host revokes or pauses control, later requests in that session are asked about. The session ends when the entry is cleared, paused or over, but not because Multies cannot be reached.

`StartSessionHost` and `StartSessionHostWithControl` never let anyone in without asking. The desktop host's `-session-auto-accept` admits nobody in a workspace network. A desktop session in a workspace network ends, like one on a phone, when the server has been silent for 10 minutes. In a network joined with an invite it does not depend on the server.

**Coming back.** A viewer that disappears without a goodbye, because its app is in the background or its network was lost, may return to the same session for ten minutes, and for at most eight hours after the session was admitted. Nobody is asked.

- A viewer offers this in its hello (`resume_v1`). The host answers with a ticket of 256 random bits, kept in memory only on both sides. `ResumeTicket` gives it to the app.
- A returning viewer sends the ticket in its hello (`resume`). The host takes it only from the same WireGuard key, for the session it belongs to, while the viewer may still view and, for a session that began without asking, while Always allow still covers it. Any refusal reads "session ended", asks nobody, and leaves a connection that still lives alone.
- A host whose server has been silent for 3 minutes asks it first and, without an answer, refuses with "not confirmed". The ticket stays good and the app tries again. The wait is up to 10 seconds, longer than a hello otherwise may take.
- A return gives a new ticket. The one shown is used up when the viewer says it has the new one; until then it works again, from the same device. A connection that fails on the way back therefore does not lock the viewer out.
- When the old connection still looks alive the new one replaces it at once.
- Control that was on comes back, as far as access still reaches. Control that was declined, revoked or paused, also while the viewer was away, stays off.
- While the viewer is away no picture is sent and no input counts, and what it held down is let go. On return the host sends its latest picture again even if the screen has not changed.
- Stop, a goodbye (`Close`), access lost, sharing stopped, Always allow paused or over, and another admitted viewer end the session and the way back together. The app hears of the end once, and the history has one entry.
- On a connection that lives on, `Away` and `Back` do the same over a small presence channel that the host opens.
- A returning hello also asks for attended viewing, which a phone host from before refuses without asking. Hosts that give no tickets refuse it as well.

**Access taken away.** The host ends the session by itself within a fraction of a second and resets the connection, so pictures still waiting to be sent are thrown away. The viewer hears of it at once, also when its own map has not changed because Multies cannot be told yet.

**Reports.** The host tells Multies when a session starts, first reaches control and ends, and who ended it: the viewer, the host, a permission that ended, or a lost connection. Reports wait in order in a queue on disk and never hold up a session.

## Pieces

- internal/session: framing, mux, stream types, handshake, host and
  viewer logic, file transfer (implemented with race-tested local regressions)
- mnetd -session-host -session-auto-accept: desktop host on Linux.
  X11 sessions capture with XGetImage and inject with XTEST. Wayland
  sessions capture with grim on wlroots compositors, or through the
  XDG ScreenCast portal (D-Bus negotiation in pure Go, frames pumped
  out of PipeWire by a gst-launch helper) on compositors without
  wlr-screencopy, GNOME above all; MNET_CAPTURE=portal forces the
  portal path. Input injects with ydotool (evdev level, compositor
  agnostic) on every Wayland backend.
- mnetd -session-host -session-attended: the same on X11, with a person
  who is asked ([attended host](desktop-attended-host.md)).
- mnet session host: desktop host on Windows (internal/deskhost,
  internal/winscreen).
- internal/ffvideo (H.264 from ffmpeg), internal/h264 (its units and
  parameter sets), internal/fingers (fingers to a mouse): shared by the
  computer hosts, see
  [Computers as hosts](#computers-as-hosts-and-the-browser-viewer-23-december-2026).
- mnet session web: viewer in this computer's browser.
- mnet session connect / mnet session send: terminal viewer with
  chat, frame saving, file push (implemented; see platform validation)
- Android: HostSessionService (MediaProjection capture, consent
  dialog or auto-accept), MnetAccessibilityService (gesture
  injection while hosting), ViewerActivity (frames, touch input,
  chat) (source implemented; live touch, navigation and typing in Input v2, physical validation pending)
- iOS: viewer only; hosting needs ReplayKit and is parked with the
  Apple account work

Text injection on Linux hosts is selectable with MNET_TEXT_MODE:
auto (default) types per rune via keysyms on X11 and via ydotool type on
Wayland. On X11 it presses the layout's own key with the Shift level a
symbol needs, presses Return and Tab for line break and tab, and binds
spare keycodes for characters outside the current layout. A session holds
at most eight spare keycodes. Each distinct such character in a text event
gets its own, and a keycode is rebound only 150 ms after the last key typed
from it, because clients read the keyboard map some time after it changes.
A text event may need at most 32 such rounds (about five seconds, and at
least 256 distinct out-of-layout characters where eight keycodes are
spare); one that needs more is refused whole, with nothing typed. A client
that takes longer than 150 ms to read its events can still misread a
rebound keycode. Closing the session interrupts the pacing and returns the
keycodes. MNET_TEXT_MODE=clipboard instead
sets the clipboard (xclip/xsel on X11, wl-copy on Wayland) and
injects Ctrl+V, which pastes any text the tool accepts but clobbers
the user's clipboard. Frames stream as dirty-tile deltas (64x64 JPEG
tiles) when only part of the screen changes, with a full keyframe
every 100 frames; viewers composite tiles onto the base frame.


## File reception policy and backpressure

Incoming files are limited to 1GiB each by default (FileReceiver.MaxBytes
can set a different limit). A destination that already exists is refused;
rename the source before resending. Path separators, traversal, invalid
sizes and malformed supplied hashes are refused. Partial transfers stay
in private temporary files and are removed on failure. Verified complete
files publish without replacing an existing destination. New files use mode 0600 on Unix and a protected Windows DACL scoped to the creating user, LocalSystem and local administrators.
The receive filesystem must support hard links for atomic publication;
an unsupported filesystem fails the transfer instead of falling back to
an unsafe overwrite. This is not a resumable-transfer implementation.

The headless desktop host also bounds what `<state>/received-files` may
hold in total: 4GiB and 10000 entries by default, across every session of
that host. `MNET_RECEIVE_QUOTA_MIB` (whole mebibytes, 1 to 1048576) sets a
different size; a value that is not such a number is logged and the default
stays in force. The measure is the directory as it is when an offer arrives
plus what already admitted transfers have yet to write, so an offer that
would cross the limit is refused before anything is staged and removing
received files makes room again. Other receivers keep only the per-file
limit unless they are given a quota.

Outbound frames have a 16MiB queue cap, excluding one in-flight write.
Senders wait for capacity and wake on close. Weighted round-robin drains
input, screen, chat and file classes so a busy screen cannot indefinitely
starve file completion. Each side also caps active streams at 256, including well-known channels;
excess incoming streams end the session and excess local opens fail.
Completed file-transfer entries are released, and a reset is distinct
from a successful FIN. These limits bound selected queues and tables,
not all per-session memory or process-wide concurrent connections.

The Linux desktop host (`mnetd -session-host`) bounds admission separately. Each
accepted connection reads its hello on its own, under its own 15 second
deadline, so a connection that says nothing delays no other viewer. At most
32 connections may be waiting to finish their hello, two per source
address; one beyond that is closed unanswered. A headless host serves at
most four sessions at once and refuses a further one with that reason,
which a terminal viewer reports and does not retry; a place returns when a
session's capture and input are released. The attended host serves one
session and refuses a second request while one is being answered or served.
The Windows host serves one session too. It lets 16 connections wait to
finish their hello, four per source address, for 15 seconds each.


## Screen decode recovery and Android input limits

Go viewers and recorders reject invalid full JPEGs and failed deltas, discard the composition base and wait for a valid keyframe. Tile rectangles must fit the base and match decoded JPEG header dimensions. These checks bound rectangle work, not all image-decoder or per-session memory. Closing a recorder clears retained base pixels; late frames are ignored.

To a phone that does not list `touch`, the Android viewer sends one click on a completed stationary release after a decoded frame is available. Live touch is described in [Input v2](#input-v2-full-control-of-a-shared-phone-22-december-2026). Host-side validation takes whole-number coordinates inside the picture, preserving Go omitted-zero coordinates. While pictures (not video) are sent, a host display width, height or rotation mismatch disables input until capture is restarted. Video turns with the screen instead.

See [current framework coverage](../android/framework-tests/README.md) for source versus fake endpoints and simulated API limits. No physical capture/input or JNI runtime proof is implied.

## Image limits and viewer lifecycle

JPEG headers are checked before full decoding: each side is at most 8,192 pixels and the product at most 16,777,216 pixels. A 3,840 x 2,160 image fits; 7,680 x 4,320 does not. A delta has at most 4,096 tiles, and summed tile rectangle pixels cannot exceed the base frame's pixel count. These are per-image/per-delta checks, not codec CPU, aggregate heap or concurrent-session limits.

Malformed viewer screen JSON also invalidates the old delta base. The viewer waits for a valid keyframe instead of composing subsequent deltas on stale pixels. When the screen loop exits after FIN/reset/mux closure, it releases its decoded base. Callback-retained copies and callbacks that block are outside that cleanup. No sequence-gap detector is added.

## Transport ownership and handshake budgets

Dial takes ownership of its connection: failures close it, success transfers it to the mux. Callers set handshake deadlines. CLI connect/reconnect and file-send allow 70 seconds for hello/consent after a 10-second TCP connection budget. The desktop headless host allows 15 seconds for accepted hello/reply I/O. Success clears these deadlines before active use. Mobile consent uses its separate existing allowance. These are timeouts, not admission/rate limits or changes to authorization.

Framing rejects silent short header/payload writes with io.ErrShortWrite. Unsupported v1 types, priorities outside 0-3 and nonzero reserved bits reject before payload allocation/read. All six defined types remain supported. Future extensions need explicit format/compatibility work; this is not complete message-body validation.

## File idle cleanup and stream release

The default incoming file idle budget is 60 seconds. FileReceiver.IdleTimeout can set a positive override. Only successfully written nonempty bytes restart it; empty/unrelated frames cannot retain a partial transfer. Actual progress may continue beyond one budget, so this is not a total-transfer cap. FIN can complete an empty offered file.

Idle expiry attempts a best-effort stream reset, then closes/removes the private partial file and releases its stream. If outbound capacity is full, notification is skipped rather than waiting for the peer to drain. A reachable sender can observe ErrStreamReset, but reset delivery is not guaranteed and already queued outgoing chunks are not canceled. A paused sender must retry, not resume. Filesystem/scheduler timing has no hard wall-clock guarantee.

Local stream release interrupts an in-flight read-loop DATA/reset delivery into that stream's full queue. The loop can then process unrelated streams. The read loop alone closes frame queues. Ordinary head-of-line blocking still exists for an unreleased slow consumer.

## Session recording

Recordings use concatenated JPEG frames. Keyframes are validated; deltas are composited and re-encoded. Broken chains wait for a valid keyframe. NewRecorder exclusively creates a destination with private permissions, including a protected DACL at creation on Windows. Existing files and final symlinks are refused. The daemon's viewer/timestamp paths can collide within one second, so recording can report unavailable while hosting continues. Parent directories must be trusted.

The first output error stops recording, closes the writer and releases pixels; completed frames remain counted. Close retains the first write error, or a close error when no earlier write failed, across repeated calls. The daemon logs recording incomplete at session end. It keeps partial bytes and does not retry, repair, fsync or promise durability. A file or nonzero frame count alone does not establish a complete recording. Late callbacks after close/failure are ignored.

## Validation and version boundaries

The behavior above is newer source, not a claim about unchanged v0.8.2-test.1 downloads or the last dated hosted deployment. [STATUS](STATUS.md) owns current source/build/release/deployment state. [Native validation](native-platform-validation.md) owns exact regression history, CI URLs and fixture limits, so this guide does not repeat stale per-commit pending/build notes.

At d0afcb6, all five CI jobs passed. Fresh local full gates and four-ABI Android binding/resource/Java/min-api-24 dex checks passed, plus 64 framework simulation cases. This does not execute JNI, physical capture/input, Android UI pixels, install or boot. No signed APK/AAB or release/deployment followed these checks.


## CLI saved-screen snapshots

Source writes latest.jpg through a private same-directory temporary file and rename. The previous frame remains until a complete new frame is written and closed. New folders request mode 0700 on Unix. Temporary files use mode 0600 on Unix and a protected DACL from creation on Windows. The operation preserves the existing folder's permissions and does not promise rename atomicity on non-Unix filesystems. Trusted parent directories remain required. Errors leave the previous destination alone when replacement fails, remove the temporary file and keep the viewer open. This path provides no fsync guarantee and does not migrate earlier snapshots.


## CLI connect option validation

New source validates optional arguments before connecting. Only --save-frames DIR and --send-file PATH are accepted, each at most once. Unknown options, missing/empty values, repeated options and trailing positional text reject rather than being silently ignored. Options may appear in either order. A path beginning with -- must be written with a ./ prefix so it is not mistaken for another option. Values with spaces are preserved when shell-quoted. This does not change peer lookup, file-send retry policy or other subcommands.


## Desktop dirty-tile canvas changes

Source treats different prior/current capture bounds as a full refresh rather than comparing pixels against the older canvas. X11 and portal capture discard the old delta base before their full-versus-tile choice, so a size change goes through full-frame encoding. This prevents the reproduced local image-growth slice panic and stale shrink comparisons. Synthetic unit tests and compilation do not certify physical display resize, portal renegotiation or input-coordinate safety. Android's separate geometry-refusal policy remains unchanged.


## Tile encoder request bounds

Source rejects a nil source, empty/negative tile dimensions and rectangles outside the source before encoding any output. The old SubImage clipping could encode smaller bytes while advertising the original rectangle. Valid offset-origin source rectangles are preserved by this encoder. This does not extend DiffTiles to offset-origin capture canvases or validate arbitrary malformed pixel buffers.


## Composite base row layout

Source copies valid RGBA bases row by row using their actual stride. A subimage can retain a larger parent row stride; a flat Pix copy would shift padding/neighbor pixels into later rows. Composite output remains independent of the base. This handles valid image layout, not malformed Pix/Stride buffers or a new desktop capture mode.

## Revocation integration boundary (18 November 2026)

Current mobile admission binds the TCP source, unique current peer name and full key,
then repeats that lookup after host consent. Local tests cover map removal, key
replacement, rename and duplicate identity during pending consent. Daemon admission
snapshots require up state, approved/unexpired self and approved/unexpired peers.
These checks protect admission, not a new Multies grant lifecycle.

After admission, the mobile host waits for mux closure. It does not subscribe to
peer-map changes as an explicit capture/input teardown event. Daemon expiry/map
updates remove WireGuard peers, but transport removal is not by itself a measured
session/capture stop contract. Node Stop/Close explicitly closes viewers and host
before daemon shutdown. Do not equate these different paths.

Before workspace-native enabling, the proposed integration must test:
- durable revoke reaching both direct and relay sessions, including a lost event;
- admission, control upgrade and continued-use checks against the exact grant;
- removal during blocked capture/consent/input, with no late callback revival;
- local capture/input teardown independent of TCP keepalive timeout;
- disconnected grant expiry, sleep/resume/restart and stale-map recovery;
- view/control expiry independence and no claim to recall an OS-dispatched gesture.

No revocation time guarantee or final capability policy is set by this checklist.
Multies changes and deployment remain separate approval gates.
