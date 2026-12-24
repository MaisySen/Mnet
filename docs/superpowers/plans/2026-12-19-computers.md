# Windows and Linux computers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Windows computers share their screens (H.264 through ffmpeg, JPEG otherwise) with local approvals for viewing and control. Linux X11 sends H.264. A browser viewer served by `mnet` views any host from Windows, Linux or macOS.

**Architecture:** Five pieces:
- `internal/h264`: splitting the encoded stream.
- `internal/ffvideo`: an ffmpeg `VideoSource`.
- `internal/winscreen`: Windows capture and input.
- `internal/deskhost`: user-session admission and hosting.
- Two new CLI commands: `mnet session host` and `mnet session web`.

A read-only local API capability gives the user-session programs the peer list.

**Tech Stack:** Go 1.26.12 (no cgo), `golang.org/x/sys/windows`, `gorilla/websocket`, `embed`, HTML and JavaScript with WebCodecs.

**Spec:** `docs/superpowers/specs/2026-12-19-computers-design.md`

## Global Constraints

- **Build.** No cgo; `GOOS=windows`, `darwin` and `linux` builds and `go vet` must pass.
- **Wire.** `protoVersion` stays 1. Hosts and viewers use pull request 16's version 2 screen, `codecs` and H.264 flags unchanged.
- **Values, verbatim:**
  - Viewing approval times out after 45 s; control approval after 30 s.
  - Authorization is rechecked every 125 ms.
  - One session at a time. Port 5909 on the mesh IPv4.
  - ffmpeg: a keyframe every 2 s, at most 60 fps, the long side at most 1920.
  - A bitrate change of 30% or more restarts the encoder, at most every 5 s.
  - `RequestKeyFrame` restarts only if no key came in the last 2 s.
  - Encoder order on Windows: `h264_nvenc`, `h264_qsv`, `h264_amf`, `h264_mf`, `libx264`. On Linux: `h264_nvenc`, `libx264`.
  - Capture on Windows: `ddagrab`, then `gdigrab`. On Linux: `x11grab`.
- **The read-only capability** (`local-api-viewer-token`) allows only `GET /localapi/status` and `GET /localapi/session-peers`. On Windows its file ACL adds read for `S-1-5-4` (interactive users).
- **The browser viewer:**
  - binds 127.0.0.1 only, at a random port;
  - puts a one-time token in the URL fragment, never in the query;
  - accepts exactly one WebSocket, with the token as subprotocol;
  - checks `Host` against `127.0.0.1:<port>` and `Origin` against `http://127.0.0.1:<port>`;
  - never sends the daemon token to the page.
- **Do not change** `cmd/mnetd`'s existing hosting modes or the Windows service arguments.
- **Repository rules.** The repository is public: no machine paths or names. `python scripts/check-source.py` must print "clean" (no en or em dashes).
- **Environment.**
  - Go: `export PATH="<go>/bin:$PATH"`.
  - Race detector in WSL: `MSYS2_ARG_CONV_EXCL='*' wsl.exe -d Ubuntu-22.04 -- bash <scripts>/rt-race-computers.sh <pkgs>`.
  - Windows-native tests run directly on this PC; it is Windows 11.
- **Commits.** Plain-English subjects, with the trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. **No ffmpeg.** The host falls back to JPEG without the viewer noticing. (Task 2 `TestMissingFFmpegMeansNoVideo`; Task 5 `TestHostWithoutVideoSourceSendsJPEG`.)
2. **ffmpeg dies mid-session.** `NextVideo` returns an error, the session ends cleanly and no process is left. (Task 2 `TestEncoderExitEndsVideoAndLeavesNoProcess`.)
3. **A browser tab from another site** tries to connect to the viewer's port. It is refused by the Origin, Host and token checks. (Task 7 `TestOtherOriginRefused`, `TestSecondConnectionRefused`, `TestWrongTokenRefused`.)
4. **Access lowered or revoked mid-session.** The session ends within 125 ms, and held keys and buttons are released. (Task 5 `TestRevokedPeerEndsSessionAndReleasesInput`.)
5. **A non-elevated user's `mnet`.** It cannot use the viewer token for anything but status and peers. (Task 4 `TestViewerTokenOnlyReads`.)

---

### Task 1: Annex-B access-unit splitter (`internal/h264`)

**Files:** create `internal/h264/split.go` and `internal/h264/split_test.go`.

**Interfaces:** `type Splitter struct{...}`; `func NewSplitter(r io.Reader) *Splitter`; `func (s *Splitter) Next() (unit []byte, key bool, err error)`.
- Units are Annex-B with 4-byte start codes.
- The latest SPS and PPS are put in front of every key unit.
- A unit is cut at an AUD (type 9), or at a slice whose `first_mb_in_slice` is 0 after a slice.
- `Next` returns `io.EOF` at the end.

- [ ] Write failing tests:
  - `TestSplitsAtAUD`
  - `TestSplitsAtFirstSlice`
  - `TestKeyGetsParameterSets`
  - `TestThreeByteStartCodes`
  - `FuzzSplitter` (never panics; every unit starts with a start code)
- [ ] Implement, run, and commit "Split an H.264 stream into pictures for screen video".

### Task 2: ffmpeg VideoSource (`internal/ffvideo`)

**Files:** create `internal/ffvideo/source.go`, `internal/ffvideo/args.go`, `internal/ffvideo/source_test.go` and `internal/ffvideo/testdata/fakeffmpeg/main.go`. The fake ffmpeg is built in tests with `go build` into `t.TempDir()`: it prints a canned encoder list for `-encoders` and writes a canned Annex-B stream for capture.

**Interfaces:**
- `func New(opts Options) (*Source, error)`, where `Options{FFmpeg string; Platform string; Display string; ScreenW, ScreenH int}` and `Platform` is `windows` or `linux`.
- `*Source` implements `session.VideoSource`.
- `func Available(ffmpeg string) (encoder string, ok bool)`.
- `func Args(platform, encoder string, w, h, bitrate int, display string) []string`, a pure function.

- [ ] Write failing tests:
  - `TestArgsLowLatencyPerEncoder`
  - `TestEncoderOrderPerPlatform`
  - `TestMissingFFmpegMeansNoVideo`
  - `TestUnitsFlowAndFirstIsKey`
  - `TestBitrateRestartPolicy` (30% and 5 s)
  - `TestKeyRequestPolicy` (2 s)
  - `TestEncoderExitEndsVideoAndLeavesNoProcess`
  - `TestNextVideoReturnsWithinWait`
- [ ] Implement, run, and commit "Encode a computer screen as H.264 with ffmpeg when it is installed".

### Task 3: Windows screen capture and input (`internal/winscreen`)

**Files:** create `internal/winscreen/capture_windows.go`, `inject_windows.go`, `map.go` (pure, every build: picture to screen mapping and the key and button state machine), `map_test.go` and `windows_test.go` (`//go:build windows`, with tests that need a desktop skipped when there is none).

**Interfaces:**
- `func NewCapturer() (*Capturer, error)`, which implements `session.Capturer` (JPEG, primary monitor).
- `func NewInjector(frameW, frameH int) (*Injector, error)`, which implements `session.Injector` and `io.Closer` (Close releases everything held).
- `func SetDPIAware()`.

- [ ] Write failing tests:
  - `TestMapPictureToScreen`
  - `TestHeldButtonsReleasedOnClose`
  - `TestUnicodeTextEvents`
  - `TestEnterBackspaceKeys`
  - `TestCaptureProducesJPEG` (Windows; skipped without a desktop)
- [ ] Implement, then run `go test ./internal/winscreen` natively on Windows and `GOOS=linux go vet ./internal/winscreen`. Commit "Capture and control a Windows screen".

### Task 4: Read-only viewer capability

**Files:** `internal/daemon/api.go`, `internal/localapi/auth.go`, `internal/privatefs/private_windows.go` (and the Unix file if needed), `cmd/mnet/main.go` (fallback client), with tests in `internal/localapi` and `internal/daemon`.

- [ ] Write failing tests:
  - `TestViewerTokenOnlyReads` (status and session-peers return 200; up, down, leave and others return 403)
  - `TestViewerTokenFileReadableByInteractiveUsers` (Windows: the DACL contains `S-1-5-4` read)
  - `TestCLIFallsBackToViewerToken`
- [ ] Implement, run on Windows and in WSL, and commit "Let programs in the user's session read who may view, and nothing more".

### Task 5: User-session host (`internal/deskhost`)

**Files:** create `internal/deskhost/host.go`, `approver.go` (the interface) and `host_test.go`.

**Interfaces:**
- `type Approver interface { AskView(peer string, timeout time.Duration) bool; AskControl(peer string, timeout time.Duration) bool; Tell(state string) }`
- `type Options struct { MeshIP string; Peers func() ([]daemon.SessionPeer, error); Capturer session.Capturer; Injector session.Injector; Video session.VideoSource; Approver Approver; Log io.Writer }`
- `func Serve(ctx context.Context, opts Options) error`

- [ ] Write failing tests:
  - `TestOnlyACurrentMatchedPeerIsAdmitted`
  - `TestViewApprovalTimesOutAt45s` (with an injectable clock)
  - `TestControlNeedsItsOwnApproval`
  - `TestRevokedPeerEndsSessionAndReleasesInput`
  - `TestOneSessionAtATime`
  - `TestHostWithoutVideoSourceSendsJPEG`
  - `TestVideoWhenViewerOffersH264`
  - `TestWorkspaceViewLevelGetsNoControl`
- [ ] Implement, run, race, and commit "Host a computer's screen from the signed-in user's session".

### Task 6: `mnet session host`

**Files:** create `cmd/mnet/host.go`, `host_windows.go` (MessageBox approver, winscreen, ffvideo with gdigrab/ddagrab), `host_linux.go` (zenity approver, the existing X11 capture through a small adapter if reachable from `cmd/mnet`, otherwise x11grab ffvideo plus a minimal X11 JPEG capturer; or refuse with a clear message) and `host_other.go` (a clear "not supported" error). Modify `cmd/mnet/session.go` (usage, dispatch), with tests in `cmd/mnet/host_test.go`.

- [ ] Write failing tests:
  - `TestHostCommandUsage`
  - `TestHostCommandRefusesWithoutDaemon`
  - `TestApproverTimeoutDefaultsToNo`
- [ ] Implement, build for all three OSes, and commit "Share this computer's screen with mnet session host".

### Task 7: `mnet session web` browser viewer

**Files:** create `cmd/mnet/web.go`, `cmd/mnet/web/index.html` and `cmd/mnet/web/viewer.js` (embedded) and `cmd/mnet/web_test.go`. Modify `cmd/mnet/session.go`.

- [ ] Write failing tests:
  - `TestOtherOriginRefused`
  - `TestWrongTokenRefused`
  - `TestSecondConnectionRefused`
  - `TestUnitsRelayedInOrder`
  - `TestInputFromPageReachesViewer`
  - `TestServerExitsWhenPageCloses`
  - `TestTokenOnlyInFragment`
- [ ] Implement the page: WebCodecs H.264 (Annex-B, keyframe first, reset on error, and a keyframe request through the session's Task 11 request), JPEG stills, End, Ask for control, mouse, wheel and keyboard.
- [ ] Run, then commit "View any device's screen in the browser with mnet session web".

### Task 8: Documents, verification and pull request

- [ ] Docs: add "Desktop hosting and viewing" to `docs/session-layer.md`, update `docs/three-tools.md` (Windows host, browser viewer, still engineering) and `docs/operations.md` (installing ffmpeg, the viewer token), and add a `docs/STATUS.md` entry.
- [ ] Verify:
  - `go vet` for windows, darwin and linux;
  - native Windows tests;
  - the WSL race run;
  - `check-source`.
- [ ] Push and open the pull request into `main`.
