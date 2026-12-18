# Screen video (H.264) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A phone that shares its screen sends hardware H.264 video that the iPhone and Android viewers decode in hardware. The bitrate follows the link, and JPEG remains for older apps and computers.

**Architecture:** Video travels in the existing version 2 screen stream (pull request 15): new frame flags, negotiated through a `codecs` hello field. `internal/session` gets a `VideoSource` interface, a host video loop with a bitrate controller, and in-order viewer delivery. `mobile` bridges both to the apps. The apps are Android MediaCodec (encoder and decoder) and iPhone VideoToolbox through `AVSampleBufferDisplayLayer`.

**Tech Stack:** Go 1.26.12 (no cgo), gomobile; Android Java, minSdk 24, MediaCodec; Swift 5 / SwiftUI, iOS 16, AVFoundation/CoreMedia.

**Spec:** `docs/superpowers/specs/2026-12-18-screen-video-design.md`

## Global Constraints

- `protoVersion` stays 1. New JSON fields are `omitempty`. A 0.11.0 peer on either side gets JPEG exactly as in pull request 15.
- Video only for a version 2 viewer whose hello lists `h264`, and only after `StartVideo` succeeded. Otherwise JPEG.
- Through the relay: bitrate ≤ 85% of `ScreenBytesPerSecond() * 8` (about 850 kbit/s at 125 KB/s). Start bitrate 2,000,000 bit/s (or the cap if lower); min 150,000; max 12,000,000.
- Drop mode: oldest unacknowledged video frame older than base acknowledgement delay + 400 ms, or relay pacer out of allowance → discard non-key units, `RequestKeyFrame()` once, halve the bitrate. Leave drop mode on the next keyframe.
- Viewer: never deliver a video unit before the first keyframe of a stream, or after a decode chain break, until the next keyframe.
- No sound, no changes to consent, admission, control scopes or the relay.
- Android minSdk 24: set `MediaFormat.KEY_LATENCY` only on SDK ≥ 30 and `KEY_PRIORITY` only on SDK ≥ 23. iOS deployment target 16.0.
- Free hosting only. The repository is public: no machine, account or other-project names in docs or commits.
- Environment (Windows): Go is at `/c/Users/Crater/sdk/go1.26.12/go/bin` (`export PATH="/c/Users/Crater/sdk/go1.26.12/go/bin:$PATH"`). Files are CRLF in the working tree (autocrlf); gofmt-check with `tr -d '\r'` first. `-race` needs WSL: commit, then `MSYS2_ARG_CONV_EXCL='*' wsl.exe -d Ubuntu-22.04 -- bash /mnt/c/tmp/rt-race.sh <packages>` (it fetches the branch `claude/realtime-video` from the main checkout `C:/Users/Crater/Documents/GitHub/Mnet`, so the commit must exist there: worktree commits do). Java and Swift tests run in hosted CI (`scripts/test-android-framework.sh`, `scripts/test-ios-source.sh`); locally, Java compiles through `android/build.sh` (JDK 17 at `/c/Program Files/Java/jdk-17`, `ANDROID_HOME=$LOCALAPPDATA/Android/Sdk`, `ANDROID_NDK_HOME=$ANDROID_HOME/ndk/27.2.12479018`, gomobile in `/c/Users/Crater/go/bin`).
- Commits: plain-English subject in the repository's style, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A viewer that comes back (resume), or joins while video is running, must start at a keyframe. Host: ask for a keyframe at `StartVideo`. Viewer: hold units until one. (Task 3 test `TestVideoViewerWaitsForKeyframe`, Task 4 test `TestVideoHostAsksForKeyframeAtStart`.)
2. The phone's screen turns off during video: the still notice shows, then video resumes from a keyframe. (Task 3 test `TestVideoStillGoesToOnFrame`; Task 6 test `screenOffSendsStillThenKeyframe`.)
3. The encoder is missing or fails (emulators, odd phones): JPEG fallback without the viewer noticing. (Task 4 test `TestVideoFallsBackToJPEGWhenEncoderFails`.)
4. A viewer that stops acknowledging (app frozen, path stalled) must not build a backlog: drop to a keyframe. (Task 4 test `TestVideoDropsToKeyframeWhenAcksStall`.)
5. The encoder stops or errors mid-session: the session ends like a capture failure today, not a frozen picture. (Task 4 test `TestVideoSourceErrorEndsScreen`.)

---

### Task 1: Codec negotiation and video frame flags

**Files:**
- Modify: `internal/session/mux.go` (Hello, Mux fields, `AcceptHello`)
- Modify: `internal/session/types.go` (ScreenFrame)
- Modify: `internal/session/screenwire.go`
- Test: `internal/session/screenwire_test.go`

**Interfaces:**
- Produces:
  - `Hello.Codecs []string` with `json:"codecs,omitempty"`;
  - `(*Mux).viewerCodecs []string`, recorded in `AcceptHello` beside `viewerScreenV2`;
  - `func (m *Mux) viewerOffers(codec string) bool`;
  - `ScreenFrame.Video []byte` and `ScreenFrame.Key bool`, both `json:"-"`;
  - constants `screenFlagVideo = 4` and `screenFlagKey = 8`;
  - `encodeScreenFrame` and `decodeScreenFrame` carry video frames (flags `4`, or `4|8` for a keyframe; the payload is the Annex-B bytes).

- [ ] **Step 1: Write failing tests**
  - `TestScreenFrameV2RoundTripVideo`: `{Seq: 9, Video: []byte{0,0,0,1,0x65,1}, Key: true}` round-trips with `Key` true and the same bytes. A non-key unit round-trips with `Key` false.
  - Extend `TestScreenFrameV2RejectsMalformed`: flags `8` alone, flags `4|1`, and video with no payload are rejected.
  - `TestAcceptHelloRecordsViewerCodecs`: `Dial` with `DialHello(..., Hello{Codecs: []string{"h264"}})`; the host mux's `viewerOffers("h264")` is true and `viewerOffers("vp8")` is false.
- [ ] **Step 2: Run them and see them fail.**
  `go test ./internal/session -run 'Video|Codecs|Malformed'` → compile errors or FAIL.
- [ ] **Step 3: Implement.** Keep `FuzzDecodeScreenFrame`'s re-encode property true for video frames.
- [ ] **Step 4: Run the tests and the fuzz for 10 s.**
  `go test ./internal/session` → `ok`;
  `go test -run XXX -fuzz FuzzDecodeScreenFrame -fuzztime 10s ./internal/session` → `PASS`.
- [ ] **Step 5: Commit.** "Let viewers list the video codecs they decode, and carry video in screen frames".

### Task 2: Video bitrate controller

**Files:**
- Create: `internal/session/videorate.go`
- Test: `internal/session/videorate_test.go`

**Interfaces:**
- Produces:
  - `type videoRate struct{...}`;
  - `func newVideoRate(relayCap int) videoRate`, where `relayCap` is bits/s and 0 means none;
  - `func (r *videoRate) observe(now time.Time, queueing time.Duration, relayCap int) (bps int, apply bool)`;
  - `func (r *videoRate) halve(now time.Time) (bps int)`;
  - `func (r *videoRate) current() int`;
  - constants `videoStartBitrate = 2_000_000`, `videoMinBitrate = 150_000`, `videoMaxBitrate = 12_000_000`, `videoRelayShare = 0.85`;
  - `func videoRelayCap(bytesPerSecond int) int` (0 → 0, else `int(float64(bytesPerSecond*8) * 0.85)`).

- [ ] **Step 1: Write failing tests.**
  - `TestVideoRateStartsAtTwoMegabitsOrTheRelayCap`: `newVideoRate(0).current() == 2_000_000`; `newVideoRate(850_000).current() == 850_000`.
  - `TestVideoRateCutsOnQueueing`: `observe(t0, 200ms, 0)` gives 1,400,000 with apply true. A second `observe` 100 ms later with 200 ms gives no further cut; one 600 ms after the first cut does cut again.
  - `TestVideoRateClimbsWhenClear`: from 1,000,000, one `observe` per second with 20 ms queueing grows 8% per second, and a call 200 ms after a raise does not raise. It stops at `videoMaxBitrate`.
  - `TestVideoRateRespectsRelayCap`: with `relayCap = 850_000` it never returns above 850,000, even after many clear seconds. When the cap appears mid-session at 4,000,000, the next `observe` returns ≤ 850,000 with apply true.
  - `TestVideoRateAppliesOnlyFivePercentMoves`: `apply` is false when the new value is within 5% of the last applied one.
  - `TestVideoRateFloor`: repeated cuts and `halve` never go below 150,000.
- [ ] **Step 2: Run and see them fail.**
  `go test ./internal/session -run VideoRate` → FAIL.
- [ ] **Step 3: Implement.** Cut to 70% when `queueing > 150ms` and at least 500 ms since the last cut. Raise by 8% when `queueing < 50ms` and at least 1 s since the last raise. Clamp to `[min, cap or max]`. `apply` is true when `|new - lastApplied| ≥ 5% of lastApplied`.
- [ ] **Step 4: Run.**
  `go test ./internal/session -run VideoRate` → `ok`.
- [ ] **Step 5: Commit.** "Follow the link with the video bitrate, within the relay's allowance".

### Task 3: Viewer delivers video in order

**Files:**
- Modify: `internal/session/viewer.go`
- Test: `internal/session/video_viewer_test.go`

**Interfaces:**
- Consumes: Task 1 (`ScreenFrame.Video`, `ScreenFrame.Key`, flags).
- Produces:
  - `ViewerOptions.OnVideo func(ScreenFrame)`, called on the screen-loop goroutine in arrival order and never coalesced;
  - `ScreenOpen.Codec == "h264"` streams send video frames there, and still JPEG frames (`Full`) to `OnFrame` as today.

- [ ] **Step 1: Write failing tests.** Drive `screenLoop` with hand-made version 2 frames over a `Stream` fed from a channel, as `viewer_backpressure_test.go` does, with `ScreenOpen{Codec: "h264", V2: true}`.
  - `TestVideoViewerWaitsForKeyframe`: non-key units 1 and 2, then key 3, then 4 → `OnVideo` sees exactly seqs 3, 4 in order.
  - `TestVideoViewerDeliversEveryUnitInOrder`: 200 units (the first is key) with a slow `OnVideo` (1 ms sleep each) → all 200 delivered, in order, none dropped.
  - `TestVideoStillGoesToOnFrame`: key 1 (video), a full JPEG at 2, key 3 → `OnVideo` gets 1 and 3, and `OnFrame` gets the JPEG.
  - `TestVideoViewerAcksEveryUnit`: the ack stream receives an ack for every seq, including held non-key units.
- [ ] **Step 2: Run and see them fail.**
  `go test ./internal/session -run VideoViewer` → FAIL.
- [ ] **Step 3: Implement.** For a video stream, decode each frame and send its ack as now (Task 1 decoder). A `Video` frame goes to `OnVideo` once a keyframe has been seen. A `Full` frame goes through the existing pass-through path to `OnFrame`. A malformed frame resets "keyframe seen". If `OnVideo` is nil, video frames are dropped.
- [ ] **Step 4: Run.**
  `go test ./internal/session` → `ok`.
- [ ] **Step 5: Commit.** "Deliver screen video to viewers in order, from the first keyframe".

### Task 4: Host video loop, negotiation and fallback

**Files:**
- Create: `internal/session/hostvideo.go`
- Modify: `internal/session/host.go` (`ServeHostWithOptions`, `ScreenStats` fields)
- Modify: `internal/session/screenstats.go` (add `Codec string`, `Bitrate int`, `Dropped int` and print them)
- Test: `internal/session/hostvideo_test.go`

**Interfaces:**
- Consumes: Tasks 1 to 3 (`viewerOffers`, the video flags, `videoRate`, `OnVideo`).
- Produces:
  - `type VideoUnit struct { Data []byte; Key bool; Still []byte }` (exactly one of Data/Still is set; Still is a JPEG);
  - `type VideoSource interface { StartVideo(codec string, bitrate int) (width, height int, err error); NextVideo(wait time.Duration) (VideoUnit, error); SetBitrate(bitrate int); RequestKeyFrame(); StopVideo() }`;
  - `HostOptions.NoVideo bool`.
  - Video is chosen when `h.screenV2 && m.viewerOffers("h264") && cap is VideoSource && !opts.NoVideo` and `StartVideo` succeeds. `ScreenOpen{Codec:"h264", V2:true, Width, Height}` uses the video size.
  - `Host.Stop` calls `StopVideo` once.

- [ ] **Step 1: Write failing tests** with a `fakeVideo` source. It produces a key unit then non-key units on a ticker (default 30/s, 2 KB each), records `SetBitrate`/`RequestKeyFrame`/`StopVideo` calls, and can be told to fail `StartVideo` or return an error from `NextVideo`. Hosts and viewers are joined over `net.Pipe` or `slowLink` (from `screenlag_test.go`), with the viewer dialled through `DialHello` with `Codecs: []string{"h264"}`.
  - `TestVideoNegotiatedForAViewerThatOffersIt`: the viewer's geometry has `Codec == "h264"` and the source's size. `OnVideo` receives units.
  - `TestVideoNotOfferedGetsJPEG`: a viewer without codecs gets `Codec == "jpeg"` and `OnFrame` JPEGs. `StartVideo` was never called.
  - `TestVideoFallsBackToJPEGWhenEncoderFails`: `StartVideo` returns an error → `Codec == "jpeg"`, and JPEG frames arrive from the same capturer's `Capture`.
  - `TestVideoHostAsksForKeyframeAtStart`: the first unit sent is a keyframe. If the source's first unit is not key, it is dropped and `RequestKeyFrame` was called.
  - `TestVideoDropsToKeyframeWhenAcksStall`: the viewer's ack channel is blocked (`slowLink` at 20 KB/s, source at 60 KB/s). Over 3 s, the age of the units delivered in the last second stays under 1.5 s. `RequestKeyFrame` was called. `SetBitrate` was called with values below the start.
  - `TestVideoBitrateRespectsRelayCap`: with `ScreenBytesPerSecond` returning 125,000, every `SetBitrate` value is ≤ 850,000, and the first is ≤ 850,000.
  - `TestVideoSourceErrorEndsScreen`: `NextVideo` returning an error closes the mux (as a capture error does today), and `StopVideo` is called once on `Stop`.
- [ ] **Step 2: Run and see them fail.**
  `go test ./internal/session -run 'Video'` → FAIL.
- [ ] **Step 3: Implement** `func (h *Host) videoLoop(vs VideoSource, rate videoRate)` in `hostvideo.go`:
  - Pull with `NextVideo(100ms)` until stop or close.
  - Keep `flight` bookkeeping (add/ack) but never gate on its window.
  - Compute queueing as `flight.last - flight.base` after acks.
  - Drop mode as in Global Constraints. Pacer bytes are recorded per sent unit; a not-ready pacer starts drop mode.
  - Stills are sent as `Full` frames.
  - Apply `videoRate.observe` results via `SetBitrate` when `apply`.
  - Report `ScreenStats` (Codec, Bitrate, Dropped).
  - Errors from `NextVideo` end the loop and close the mux.
  - Wire negotiation into `ServeHostWithOptions` before the `ScreenOpen` is sent.
- [ ] **Step 4: Run.**
  `go test ./internal/session` → `ok`. Then commit and run `rt-race.sh ./internal/session/` in WSL → `ok`.
- [ ] **Step 5: Commit.** "Send phone screens as video to viewers that decode it, with JPEG as the fallback".

### Task 5: Mobile bridge for video

**Files:**
- Create: `mobile/video.go`
- Modify: `mobile/session.go` (`HostCallbacks`, `ViewerCallbacks`, `connectVerifiedSession`, `authorizedViewerCallbacks`)
- Modify: the Go fakes that implement those interfaces in `mobile/*_test.go`
- Modify: `android/framework-tests/stubs/mobile/HostCallbacks.java` and `ViewerCallbacks.java`
- Test: `mobile/video_test.go`

**Interfaces:**
- Consumes: Task 4 (`session.VideoSource`, `session.VideoUnit`); Task 3 (`ViewerOptions.OnVideo`).
- Produces:
  - `HostCallbacks` gains:
    - `StartVideo(codec string, bitrate int) string` ("WxH", or "" when it cannot);
    - `NextVideo(waitMs int) []byte`: an app unit, or nil;
    - `SetVideoBitrate(bitrate int)`, `RequestKeyFrame()`, `StopVideo()`.
  - `ViewerCallbacks` gains `VideoCodecs() string` (comma-separated, "" for none) and `OnVideo(data []byte, key bool)`.
  - App unit bytes: `[kind][flags][data...]`. Kind 1 is video, kind 2 is a still JPEG. Flags bit 0 is keyframe. Anything else is an error.
  - `func parseAppUnit(b []byte) (session.VideoUnit, error)`.
  - `appCapturer` implements `session.VideoSource` by delegating to its callbacks.

- [ ] **Step 1: Write failing tests.**
  - `TestParseAppUnit`: `{1,1,0,0,0,1,0x65}` → video key; `{1,0,...}` → non-key; `{2,0,0xff,0xd8}` → `Still`. `nil` → empty unit with no error. `{3,0,1}`, `{1}` and `{1,0}` → errors.
  - `TestAppCapturerStartVideoParsesSize`: "720x1600" → 720, 1600. "" → an error. "x", "0x10" and "abcx1" → errors.
  - `TestViewerHelloListsAppCodecs`: a viewer whose callbacks return "h264" dials with `Hello.Codecs == ["h264"]`, observed by a test host's accept callback. One returning "" sends no codecs.
  - `TestAuthorizedViewerVideoNeedsAccess`: `OnVideo` is not forwarded once access is denied, as `OnFrame` today.
- [ ] **Step 2: Run and see them fail.**
  `go test ./mobile -run 'AppUnit|StartVideo|ListsAppCodecs|VideoNeedsAccess'` → FAIL.
- [ ] **Step 3: Implement.** Wire `ViewerOptions.OnVideo` in `connectVerifiedSession` to `cb.OnVideo(fr.Video, fr.Key)` behind the same `closing` check as `OnFrame`. Update every Go fake and both Java stubs (`void setVideoBitrate(long b)`, `String startVideo(String codec,long bitrate)`, `byte[] nextVideo(long waitMs)`, `void requestKeyFrame()`, `void stopVideo()`, `String videoCodecs()`, `void onVideo(byte[] data,boolean key)`).
- [ ] **Step 4: Run.**
  `go test ./mobile` → `ok`, and `go vet ./mobile ./internal/session` is clean.
- [ ] **Step 5: Commit.** "Bridge screen video between the engine and the apps".

### Task 6: Android host encoder

**Files:**
- Create: `android/app/src/main/java/au/fintex/mnet/VideoEncoder.java`
- Modify: `android/app/src/main/java/au/fintex/mnet/HostSessionService.java` (implement the Task 5 host methods; screen-off still; stop on session end)
- Test: `android/framework-tests/tests/au/fintex/mnet/VideoEncoderTest.java` (new file, same style as `ServiceTest.java`)

**Interfaces:**
- Consumes: Task 5's Java method names and the app unit bytes.
- Produces:
  - `final class VideoEncoder`:
    - `static int[] fit(int w, int h, int maxW, int maxH)`: the largest size with the same aspect within the limits, both sides multiples of 16, rounded down, at least 16;
    - `static MediaFormat format(int w, int h, int bitrate, int sdk)`;
    - `static byte[] unit(int kind, boolean key, byte[] config, java.nio.ByteBuffer data)`, which puts `config` in front of a key unit's data;
    - `boolean start(int w, int h, int bitrate)`, `Surface surface()`, `byte[] next(long waitMs)`, `void setBitrate(int bps)`, `void requestKeyFrame()`, `void queueStill(byte[] jpeg)`, `void stop()`.
- The format sets:
  - `KEY_COLOR_FORMAT` to `COLOR_FormatSurface`;
  - `KEY_BIT_RATE` and `KEY_FRAME_RATE = 60`;
  - `KEY_I_FRAME_INTERVAL = 10`;
  - `KEY_REPEAT_PREVIOUS_FRAME_AFTER = 100_000` µs;
  - `KEY_PRIORITY = 0` on SDK ≥ 23, `KEY_LATENCY = 1` on SDK ≥ 30;
  - `KEY_BITRATE_MODE = BITRATE_MODE_VBR`.
- The output queue holds at most 120 units. On overflow it drops the oldest non-key units and asks for a keyframe.

- [ ] **Step 1: Write failing Robolectric tests.**
  - `fitKeepsAspectInSixteens`: `fit(720,1600,1920,1920)` → `{720,1600}`; `fit(1080,2400,1920,1088)` → both multiples of 16, ≤ limits, aspect within 2%; `fit(1080,2340,4096,4096)` → `{1072,2336}`.
  - `formatHasLowLatencyKeys`: `format(720,1600,2000000,33)` has every key above, including `KEY_LATENCY`. With sdk 24, `KEY_PRIORITY` is present and `KEY_LATENCY` is absent.
  - `unitFramesKeyWithConfig`: `unit(1,true,{0,0,0,1,0x67},{0,0,0,1,0x65})` → `{1,1,0,0,0,1,0x67,0,0,0,1,0x65}`; non-key leaves config off; a still `unit(2,false,null,jpeg)` → `{2,0,jpeg...}`.
  - `screenOffSendsStillThenKeyframe`: with a started fake encoder seam (package-private constructor taking a `Codec` interface wrapping `MediaCodec` calls), `queueStill(jpeg)` makes the next `next()` return kind 2, and `requestKeyFrame()` reached the codec seam.
- [ ] **Step 2: Compile and see them fail** in hosted CI or locally where Maven is available. Locally, `android/build.sh` must at least compile the main sources.
- [ ] **Step 3: Implement.**
  - In `VideoEncoder`, an output thread drains `dequeueOutputBuffer`. A `BUFFER_FLAG_CODEC_CONFIG` buffer is kept as `config`; `BUFFER_FLAG_KEY_FRAME` marks key units.
  - In `HostSessionService`:
    - `startVideo` picks the size with `fit` from the AVC encoder's `VideoCapabilities` (largest supported up to `CaptureEncoder.size` of the screen), starts the encoder, then `display.setSurface(encoder.surface())` and `display.resize(w,h,dpi)` on the capture thread;
    - it sets `frameW`/`frameH` to the video size, so `supportedPointer` and the input scale use it;
    - it returns "WxH", or "" on any failure (leaving the image reader in place);
    - `stopVideo` restores the reader surface and size;
    - `publish` sends the dark notice through `queueStill` while video runs, and the `SCREEN_ON` path calls `requestKeyFrame`.
- [ ] **Step 4: Build.**
  The `android/build.sh` APK builds; Robolectric passes in CI.
- [ ] **Step 5: Commit.** "Encode a shared phone screen with the hardware H.264 encoder".

### Task 7: Android viewer decoder

**Files:**
- Create: `android/app/src/main/java/au/fintex/mnet/VideoDecoder.java`
- Modify: `android/app/src/main/java/au/fintex/mnet/ViewerActivity.java`
- Test: `android/framework-tests/tests/au/fintex/mnet/VideoDecoderTest.java`

**Interfaces:**
- Consumes: Task 5 (`videoCodecs()`, `onVideo(byte[] data, boolean key)`).
- Produces:
  - `final class VideoDecoder`:
    - `static java.util.List<byte[]> nals(byte[] annexB)`: splits on 3- and 4-byte start codes and returns the units without start codes;
    - `static byte[][] parameterSets(byte[] annexB)`: `{sps, pps}` or null;
    - `static String codecs()`: "h264" when `MediaCodecList` has an AVC decoder, else "";
    - `void attach(Surface s)`, `void queue(byte[] unit, boolean key)`, `void release()`;
    - a listener `onSize(int w, int h)`.
  - The decoder is configured (`csd-0`/`csd-1`) at the first keyframe, and rebuilt when the SPS bytes change.

- [ ] **Step 1: Write failing Robolectric tests.**
  - `nalsSplitsThreeAndFourByteStartCodes`;
  - `parameterSetsFindSpsAndPps`, including null when absent;
  - `codecsEmptyWithoutDecoder` (Robolectric's empty codec list → "");
  - `viewerShowsVideoSurfaceAfterKeyframe`: on `ViewerActivity`, `videoCodecs()` is called on the callbacks, and after `onVideo(key)` with a stub decoder seam the surface view is visible and the image view hidden. A following `onFrame(jpeg)` (a still) shows the image view over it.
  - `tapUsesVideoSize`: after `onSize(720,1600)`, a tap at the view centre sends x=360, y=800.
- [ ] **Step 2: Compile and see them fail.**
- [ ] **Step 3: Implement.** Use a `SurfaceView` above the existing `ImageView`, sized to the video's aspect within the same area as `FIT_CENTER`. `frameW`/`frameH` come from `onSize`. Decode output renders to the surface (`releaseOutputBuffer(i, true)`). Call `release()` on session end and `onDestroy`.
- [ ] **Step 4: Build.**
  The APK builds; Robolectric passes in CI.
- [ ] **Step 5: Commit.** "Show screen video on Android with the hardware decoder".

### Task 8: iPhone viewer decoder

**Files:**
- Create: `ios/H264Stream.swift` (Foundation only)
- Create: `ios/VideoRenderer.swift` (AVFoundation/CoreMedia/UIKit/SwiftUI)
- Modify: `ios/Viewer.swift` (`ViewerEvents`, the model, `screen(in:)`, `tap`)
- Modify: `ios/project.yml` (add both files to the Mnet target)
- Modify: `scripts/test-ios-source.sh` (compile and run the new test)
- Test: `ios-tests/H264StreamTest.swift` (same `@main` style as `ViewerFlowTest.swift`)

**Interfaces:**
- Consumes: Task 5 (`videoCodecs() -> String`, `onVideo(_ data: Data?, key: Bool)` as gomobile generates them on `MobileViewerCallbacksProtocol`).
- Produces:
  - `enum H264Stream`:
    - `static func units(_ annexB: Data) -> [Data]`;
    - `static func parameterSets(_ units: [Data]) -> (sps: Data, pps: Data)?`;
    - `static func avcc(_ units: [Data]) -> Data`: 4-byte big-endian lengths, SPS/PPS/AUD (types 7, 8, 9) left out.
  - `final class VideoRenderer: ObservableObject` with `@Published private(set) var size: CGSize?`, `func enqueue(_ data: Data, key: Bool)`, `let layer: AVSampleBufferDisplayLayer`, and `func flush()`.
  - `struct VideoLayerView: UIViewRepresentable`.

- [ ] **Step 1: Write the failing test.** `H264StreamTest`:
  - splits 3- and 4-byte start codes;
  - finds SPS and PPS (nil when either is missing);
  - `avcc` of `[sps, pps, idr(5 bytes)]` is `[0,0,0,5] + idr`.
- [ ] **Step 2: Run** `sh scripts/test-ios-source.sh` in hosted CI (macOS). Locally on Windows the Swift files cannot compile: say so in the report.
- [ ] **Step 3: Implement.**
  - **`VideoRenderer`.** On a key unit, build the format description with `CMVideoFormatDescriptionCreateFromH264ParameterSets` (NAL length 4) when the SPS/PPS changed. Build `CMBlockBuffer` and `CMSampleBuffer` with `kCMSampleAttachmentKey_DisplayImmediately`. Call `layer.enqueue`, `flush` when the layer reports failure, and set `size` from `CMVideoFormatDescriptionGetDimensions` on the main queue.
  - **`ViewerEvents`.** `videoCodecs()` returns "h264", and `onVideo` hands to the renderer.
  - **The model.** It owns a renderer for each run. `show` and `slow` are updated on video too. `screen(in:)` shows `VideoLayerView` when `renderer.size` is set and no still is newer than the last keyframe, otherwise the `Image`. `tap` maps through the shown size. Zoom and pan apply to either.
- [ ] **Step 4: Run.** CI: `scripts/test-ios-source.sh` prints the new PASS line, and the hosted iOS build compiles.
- [ ] **Step 5: Commit.** "Show screen video on iPhone through VideoToolbox".

### Task 9: Rotation keeps video and control (Android host)

**Files:**
- Modify: `android/app/src/main/java/au/fintex/mnet/HostSessionService.java`
- Modify: `android/app/src/main/java/au/fintex/mnet/VideoEncoder.java` (only if a restart helper is needed)
- Test: `android/framework-tests/tests/au/fintex/mnet/VideoEncoderTest.java`

**Interfaces:**
- Consumes: Task 6.
- Produces: `static int[] turned(int w, int h, int rotation)`, which swaps the sides for 90° and 270°. While video runs, a display change rebuilds the encoder at the turned size and updates `frameW`/`frameH`, `captureDisplayW`/`captureDisplayH` and `captureRotation`. The first unit after it is a keyframe. `inputGeometryInvalid` stays false.

- [ ] **Step 1: Write failing tests.** `turnedSwapsForQuarterTurns`. Then `rotationDuringVideoKeepsControl`: a simulated display change on the service (Robolectric `ShadowDisplay` rotation) with a fake encoder seam leaves `inputGeometryInvalid` false and restarts the encoder at the swapped size.
- [ ] **Step 2: Compile and see them fail.**
- [ ] **Step 3: Implement** with a `DisplayManager.DisplayListener` registered while video runs and removed in `stopVideo`.
- [ ] **Step 4: Build.** The APK builds; Robolectric passes in CI.
- [ ] **Step 5: Commit.** "Turn the shared video with the phone and keep control working".

### Task 10: Documents, full verification and pull request

**Files:**
- Modify: `docs/session-layer.md` (a "Screen video" section after "Screen v2")
- Modify: `docs/STATUS.md` (a dated entry)
- Modify: `docs/android-ui-layouts.md` only if the viewer layout description changed

- [ ] **Step 1: Write the docs.** Cover the wire flags, negotiation, bitrate rules, drop mode, the fallbacks, what was tested and what was not (any phone, the live relay, the TestFlight build).
- [ ] **Step 2: Run everything.**
  - `go vet ./...` and `go test ./internal/session ./mobile` on Windows;
  - `rt-race.sh ./...` in WSL → every package `ok`;
  - `android/build.sh` → `OK: .../mnet.apk`.
- [ ] **Step 3: Push and open the pull request** into `main`. Say it includes pull request 15's commits until that merges. Record the hosted CI results.
- [ ] **Step 4: Commit any doc fixes.**

### Task 11: Viewer asks for a keyframe (runs after Task 7, before Task 8)

Added during execution: without it, a viewer whose decoder fails, overflows or is rebuilt freezes until the host's next periodic keyframe (up to 10 s), against the spec's anti-goal of a frozen picture.

**Files:**
- Modify: `internal/session/screenwire.go` (encode/decode a keyframe request on the ack channel)
- Modify: `internal/session/viewer.go` (`func (v *Viewer) RequestKeyFrame() error`)
- Modify: `internal/session/hostvideo.go` (the ack loop or the video loop handles the request)
- Modify: `mobile/session.go` (`func (v *SessionViewer) RequestKeyFrame() error`, exported to the apps)
- Modify: `android/framework-tests/stubs/mobile/SessionViewer.java` (add `void requestKeyFrame() throws Exception` in the stub's style)
- Modify: `android/app/src/main/java/au/fintex/mnet/ViewerActivity.java` and/or `VideoDecoder.java` (call it on decoder error, queue overflow, failed configure, and a new decoder waiting for a key)
- Test: `internal/session/screenwire_test.go`, `internal/session/hostvideo_test.go`, `mobile/video_test.go`, `android/framework-tests/tests/au/fintex/mnet/VideoDecoderTest.java`

**Interfaces:**
- Wire: on the ack channel, a 1-byte payload `{1}` means "send a keyframe". Acks stay 4 bytes. `decodeScreenAck` keeps rejecting other lengths, so a version 2 JPEG host (pull request 15) ignores the request.
- Host: a request reaches `VideoSource.RequestKeyFrame()` through the existing guard, at most once per 500 ms. It is ignored while drop mode already waits for a key, since drop mode asks on its own.
- `Viewer.RequestKeyFrame()` returns an error when the stream has no ack channel (not version 2 video). It never waits for outbound room.

- [ ] **Step 1: Write failing tests.**
  - `TestScreenKeyRequestRoundTrip`.
  - `TestVideoViewerKeyRequestReachesSource`: the host's source sees `RequestKeyFrame`, and two requests 100 ms apart reach it once.
  - `TestKeyRequestIgnoredByJPEGHost`: a JPEG v2 host keeps working.
  - A mobile test that `SessionViewer.RequestKeyFrame` reaches the session.
  - A Robolectric test: a decoder error makes the activity call `requestKeyFrame()` on its viewer.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run the tests.**
  - `go test ./internal/session ./mobile`;
  - the WSL race run;
  - `RUN=... sh /c/tmp/rt-robo.sh`;
  - `sh android/build.sh`.
- [ ] **Step 5: Commit.** "Let a viewer ask the sharing phone for a fresh keyframe".
