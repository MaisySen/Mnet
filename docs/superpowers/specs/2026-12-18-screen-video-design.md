# Screen video (H.264) design

Date: 18 December 2026. Branch: `claude/realtime-video`, built on `claude/realtime-screen` (pull request 15).

## Why

The owner viewed and controlled their Android phone from their iPhone with the two on different networks. It was slow and far from HD. Each screen update is a whole JPEG, so even with the backlog fixed in pull request 15, a relayed session (about 1 Mbit/s) gets a few pictures a second. Hardware video sends only what changed between pictures, so the same link carries a sharp, smooth screen. The owner wants "full on definition, real-time device control and viewing", asked to work autonomously, and keeps Mnet on free hosting.

## Goals

- A phone sharing its screen sends H.264 video from its hardware encoder, fed straight from the screen. It uses the screen's own size, up to what the encoder supports, at up to 60 pictures a second.
- The iPhone and Android apps show it through their hardware decoders.
- Video adapts its bitrate to the link, from the viewer's acknowledgements. Through the relay it stays within 85% of the relay's allowance, about 850 kbit/s at 125 KB/s.
- Lag never builds up. When acknowledgements fall behind, the host drops encoded pictures until the next keyframe and asks for one.
- The picture turns with the phone, and control keeps working after rotation.

## Non-goals

- Sound.
- Computers as hosts or viewers of video: they keep JPEG until the computers project.
- Changes to consent, admission, control scopes or the relay.
- A new transport. Video goes over the existing session connection.

## Anti-goals (failure even if video plays)

- An older app (0.11.0) on either side loses the picture. It must still get JPEG.
- A viewer sees a frozen or garbled picture after a reconnect, a screen-off period or a rotation. Decoding always restarts from a keyframe.
- Video starts before the same admission and consent JPEG viewing needs.

## Constraints

- Wire: `protoVersion` stays 1. A viewer lists the codecs it decodes in its hello (`codecs`). A host uses video only for a version 2 viewer that lists `h264` and only if its encoder starts; otherwise JPEG as in pull request 15.
- Free hosting only. The relay cap comes from `HostOptions.ScreenBytesPerSecond`.
- Android minSdk 24: newer MediaCodec keys are set only where the SDK level has them. iOS deployment target 16.0.
- The repository is public: no machine or account details in docs.

## Approaches considered

1. **H.264 over the existing session connection (chosen).** The hardware encoder on the phone, frames in the version 2 screen stream with keyframe flags, bitrate from the acknowledgements, VideoToolbox on iPhone and MediaCodec on Android. It keeps every consent, return and presence rule as it is. It trades away the loss recovery and forward error correction real-time media stacks have: on a lossy mobile path a TCP retransmission can stall a moment.
2. **WebRTC media (Google's library on both phones).** A mature congestion control and loss recovery stack. But it replaces the transport, so admission, presence and return would need rebuilding around it. It adds 10 to 20 MB to each app and repeats encryption and NAT traversal the mesh already does.
3. **Smarter JPEG (changed regions only, lower size).** A small change, but with no compression between pictures it cannot reach HD within about 1 Mbit/s.

The owner handed over the how ("be autonomous"). Approach 1 was chosen as the one that keeps every existing authority boundary and reaches HD.

## Design

- **Negotiation.** `Hello.Codecs []string`. The mux records the accepted viewer's codecs.
  - `ServeHostWithOptions` tries `VideoSource.StartVideo("h264", startBitrate)` when the viewer is version 2 and lists h264, and the capturer implements `VideoSource`.
  - On success, `ScreenOpen.Codec = "h264"` and the geometry is the video size. On failure, JPEG.
- **Wire (version 2 frame flags).** `4` means video (an access unit of `ScreenOpen.Codec`, Annex-B) and `8` means keyframe (its SPS and PPS are in front, and decoding can start there). Flag `1` (a whole JPEG) may appear in a video stream as a still to show until the next keyframe: the "screen is off" notice.
- **Host video loop.** It pulls units from the source in order and never skips except in drop mode.
  - Drop mode starts when the oldest unacknowledged frame is older than the shortest acknowledgement delay plus 400 ms, or when the relay pacer is out of allowance.
  - In drop mode the loop discards units until a keyframe, asks for one once, and halves the bitrate.
- **Bitrate.**
  - Start at 2 Mbit/s, or at the relay cap if that is lower. The range is 150 kbit/s to 12 Mbit/s.
  - When acknowledgements show more than 150 ms of queueing: cut to 70%, at most every 500 ms.
  - Below 50 ms of queueing: raise by 8%, at most every second.
  - Applied when it moves 5% or more.
- **Viewer.** Video units go to `ViewerOptions.OnVideo` in order, never coalesced. Units before the first keyframe are not delivered. JPEG stills go to `OnFrame`.
- **Mobile bridge.**
  - The viewer app says what it decodes (`VideoCodecs()`) and receives `OnVideo(data, key)`.
  - The host app implements `StartVideo`, `NextVideo`, `SetVideoBitrate`, `RequestKeyFrame` and `StopVideo`. It hands units as bytes: a kind byte (1 video, 2 still JPEG), a flags byte (1 keyframe), then the data.
- **Android host.**
  - A MediaCodec AVC encoder with an input surface. The virtual display draws into it (`setSurface`, `resize`).
  - The size fits the encoder's capabilities, in multiples of 16.
  - Settings:
    - `KEY_REPEAT_PREVIOUS_FRAME_AFTER` (100 ms), so a still screen sharpens;
    - a 10-second keyframe interval;
    - realtime priority, and `KEY_LATENCY` where present.
  - Parameter sets go in front of every keyframe.
  - Back to the image reader when video stops.
  - While the screen is off, it sends the dark notice as a still, and asks for a keyframe when the screen comes on.
  - On rotation it rebuilds the encoder at the turned size, updates the input geometry so control keeps working, and starts with a keyframe.
- **Android viewer.** A MediaCodec decoder into a `SurfaceView`, configured from the first keyframe's SPS/PPS, and rebuilt when they change. The view keeps the video's aspect. Taps map through the video size.
- **iPhone viewer.**
  - `H264Stream` (Foundation only) splits Annex-B, extracts SPS/PPS and makes AVCC data.
  - `VideoRenderer` builds format descriptions and sample buffers (displayed at once) for an `AVSampleBufferDisplayLayer` shown through `UIViewRepresentable`.
  - Zoom, pan and taps use the video size.

## Left to the builder

The exact MediaCodec output thread structure, view layout details, and log wording. Error handling follows each file's existing patterns.
