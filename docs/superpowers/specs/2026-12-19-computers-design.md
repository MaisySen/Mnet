# Windows and Linux computers: sharing and viewing, design

Date: 19 December 2026. Branch: `claude/realtime-computers`, built on `claude/realtime-video` (pull request 16).

## Why

The owner asked for HD, real-time viewing and control "for all and everything": Android phones, Windows computers and Linux desktops. Phones are done in pull requests 15 to 17 and the control branch. Today:
- a Windows computer cannot share its screen at all;
- there is no viewer on Windows or macOS;
- Linux hosts send JPEG only.

## Goals

- **Windows host.** A Windows computer shares its screen in the signed-in user's session. It sends H.264 video when an encoder is available and JPEG otherwise. The person at the computer approves each viewer and, separately, control (mouse and keyboard).
- **Linux host video.** Linux X11 desktops send H.264 video the same way. Wayland keeps its JPEG paths.
- **Desktop viewer.** One viewer runs on Windows, Linux and macOS: a page in the local browser, served by `mnet` on 127.0.0.1. It decodes H.264 in the browser's hardware decoder (WebCodecs) and forwards mouse, wheel and keyboard. It views phones and computers alike.

## Non-goals

- macOS as a host.
- The Windows secure desktop (UAC prompts, lock screen) and elevated windows, which a user-session process cannot capture or control. The session says so instead of freezing.
- Audio and clipboard.
- Hosting from the Windows service. It runs in session 0 and cannot see the desktop.
- Changing the Linux daemon's existing hosting modes in `cmd/mnetd`. (Changed later, 22 and 23 December 2026: on X11 both modes now take phones' touch and typing, the whole keyboard, and send video, which also changes the last anti-goal below. See `docs/session-layer.md`.)

## Anti-goals

- A page or process on the computer, or a remote viewer, gaining any daemon authority beyond what it had: the browser never sees the daemon's token, and the read-only capability cannot change anything.
- Input before the person at the computer has approved control, or after they stop it.
- An existing Linux hosting mode or test changing behaviour.

## Constraints

- **No cgo.** Releases build with `CGO_ENABLED=0`.
- **Platform calls.** Windows calls go through `golang.org/x/sys/windows`, which is already a dependency.
- **Video encoding.** It uses an `ffmpeg` program found on the computer's PATH. It is not bundled, and is invoked as a separate process. Without it, JPEG.
- **Wire.** `protoVersion` stays 1. Viewers and hosts use the version 2 screen, the `codecs` negotiation and the H.264 flags from pull request 16.
- **Repository rules.** The repository is public. `scripts/check-source.py` forbids en and em dashes.

## Approaches considered

1. **A user-session host in the CLI, ffmpeg for encoding, a browser viewer (chosen).**
   - `mnet session host` runs in the user's session and listens on the mesh address.
   - It reads the peer list through a new read-only local API capability.
   - Approvals are native dialogs.
   - `ffmpeg` captures and encodes (`ddagrab`/`gdigrab` on Windows, `x11grab` on Linux, hardware encoders first). GDI or X11 capture gives the JPEG fallback.
   - `mnet session web` serves the browser viewer.
2. **Native Media Foundation and DXGI through COM syscalls.** Live bitrate and forced keyframes, no ffmpeg. But thousands of lines of COM vtable code without a compiler-checked binding, hard to test on hosted CI.
3. **Native viewer windows per OS.** These need cgo or an H.264 decoder in Go, which the repository lacks.

The owner handed over the how. Approach 1 reaches every goal with the least new platform code and keeps a full JPEG fallback.

## Design

**`internal/h264`.** It splits an Annex-B byte stream into access units at access unit delimiters or at the first slice of a new picture. It marks IDR units as keys and puts the latest SPS and PPS in front of every key.

**`internal/ffvideo`.** A `session.VideoSource` backed by a supervised `ffmpeg` process.
- **Process.** It reads Annex-B from stdout, drains stderr, and kills the process and waits for it on stop.
- **Encoder.** It probes the encoders once: on Windows `h264_nvenc`, `h264_qsv`, `h264_amf`, `h264_mf`, then `libx264`; on Linux `h264_nvenc`, then `libx264`.
- **Capture.** Windows uses `ddagrab`, falling back to `gdigrab`; Linux uses `x11grab` on `$DISPLAY`.
- **Encoding flags.** Low latency: no B-frames, zerolatency for x264, a keyframe every 2 s, at most 60 fps. The long side is scaled to at most 1920.
- **Bitrate.** A change of 30% or more restarts the encoder, at most every 5 s. A restart begins with a keyframe.
- **`RequestKeyFrame`.** It restarts only if no key was produced in the last 2 s. The 2 s keyframe interval covers the rest.

**Windows screen and input (`internal/winscreen`, `//go:build windows`).**
- Process DPI awareness is per monitor.
- A GDI `BitBlt` and `GetDIBits` capturer gives JPEG and `Geometry` for the primary monitor.
- A `SendInput` injector maps picture pixels to the monitor. It handles absolute mouse, buttons, wheel, Unicode text, and Enter and Backspace, and releases everything held on stop or revoke.

**Read-only capability (`internal/daemon`, `internal/localapi`, `internal/privatefs`).**
- The daemon also writes `local-api-viewer-token`, which allows only `GET /localapi/status` and `GET /localapi/session-peers`.
- On Windows its ACL adds read for interactive users (`S-1-5-4`). On Unix it has the same mode as the full token.
- The CLI uses the full token. Only when Windows denies the person access to that file does it use the viewer token; any other failure is an error.

**`internal/deskhost`.** A user-session host.
- It listens on the mesh IPv4 address, port 5909.
- It admits only a current, approved, uniquely matched peer (`daemon.MatchSessionPeer`), one session at a time.
- In workspace networks it respects the viewer's access level: View, or Control for control.
- It asks an `Approver` for viewing (45 s) and, on each control request, for control (30 s).
- It rechecks authorization about every 125 ms through `HostOptions.Authorized`, and ends on denial.
- Full control (mouse and keyboard) is allowed only after the control approval. Revoke and Stop end input at once.

**`mnet session host`.**
- Starts the host with the platform's capturer, injector, optional `ffvideo` source and approver:
  - **Windows:** MessageBox dialogs that time out;
  - **Linux:** zenity when present, otherwise refuses.
- Prints the state.
- Stops on Ctrl+C or when the console is closed.

**`mnet session web <peer>`.**
- Dials the peer as `session connect` does, with `codecs: ["h264"]`, and serves a page on 127.0.0.1 at a random port.
- The page gets a one-time token in the URL fragment and opens one WebSocket with it.
- The server checks `Host` and `Origin`, accepts a single connection, and exits when the page closes or the session ends.
- Units and stills go to the page; input events and the control request come back.
- The page decodes with WebCodecs `VideoDecoder` in Annex-B form and shows JPEG with `createImageBitmap`. It has End, Ask for control and a status line.
- It opens the default browser.

## Left to the builder

Dialog wording beyond the consent sentences, the page's visual layout, and ffmpeg flag details within the stated rules.
