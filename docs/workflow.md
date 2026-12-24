# Verification workflow: audit to ship

One path for every change. Each stage names its exact command, what a pass proves and what it does not. A later stage never substitutes for an earlier one, and a skipped stage is reported as not verified.

| Stage | Command | A pass proves | It does not prove |
| --- | --- | --- | --- |
| 1. Audit | Read the code and its owning guide; reproduce the defect by hand. | You can state the failure and how to trigger it. | That a fix works. |
| 2. Failing test | Add the test beside the code, or extend the gate's self-test. Run it and see it fail for the stated reason. | The test detects this defect. | Anything about other paths. |
| 3. Fix | Change the code. Rerun the same test, then the package: `go test -race -count=1 ./internal/NAME`. | The defect is gone on this machine. | No regression elsewhere. |
| 4. Local verify | `sh scripts/verify.sh` | Every step listed as PASS passed here, from this working tree. | Steps listed as SKIPPED, other operating systems, hosted runners, a device. |
| 5. Hosted CI | Push a branch and open a pull request; `.github/workflows/ci.yml` runs. | Linux, Windows, macOS, X11 session and kernel TUN jobs passed for that exact commit. | Android or iOS runtime behavior, signing, deployment. |
| 6. Device acceptance | `sh android/build.sh`, then `sh scripts/verify.sh --device`, then `python3 scripts/phone-connected-journey.py`, with exactly one phone attached and a person at it. See [Checks on an attached phone](#checks-on-an-attached-phone). | The steps each script lists as PASS passed on that phone. | Steps listed as NOT-RUN, TLS, a real network or server, other models, OS versions or store review. |
| 7. Release build | `sh scripts/release-build.sh` on the verified commit. | Twelve binaries and `dist/SHA256SUMS` were built from exactly that commit. | That they were tested, signed, uploaded or deployed. |

After stage 7, record the exact source, artifact version and verification layer in STATUS and RELEASES, as the [documentation index](README.md) requires.

## Local verify

```sh
sh scripts/verify.sh                 # everything this machine can run
sh scripts/verify.sh --list          # step names, nothing runs
sh scripts/verify.sh --only workflow,selftest,node,source   # seconds
sh scripts/verify.sh --only go       # the Go gates, minutes
sh scripts/verify.sh --device        # also the attached-phone acceptance; build the app first
```

Every step ends as `PASS`, `FAIL` or `SKIPPED (reason)`. All steps run even after a failure. The last line is `RESULT: PASS` only when nothing failed and nothing was skipped; with skipped steps it is `RESULT: INCOMPLETE` and names how many were not verified. Any `FAIL`, or a run in which no step ran, exits non-zero. Logs stay in the directory printed in the summary.

| Group | Steps | Needs |
| --- | --- | --- |
| `workflow` | `python3 scripts/test-workflows.py`: workflow, gate-script and index invariants. | python3 |
| `selftest` | Every `scripts/test-*.py` and gate self-test (`scripts/test-local-gates.sh`, `scripts/test-fuzz-gates.sh`, `scripts/test-release-build.sh`). | python3; javac for three Android policy matrices |
| `node` | Every `scripts/*.test.mjs` and `prototype/*.test.mjs`. | node |
| `source` | Android viewer-lifecycle and VPN-log source checks, Shared Desk flag refusal. | python3, go |
| `native` | The generated systemd unit under `systemd-analyze verify`, daemon state ownership, and CLI peer-status evidence from built binaries. | go, python3; Linux with systemd-analyze for the unit |
| `android` | `scripts/test-android-policy.sh`, both modes of `scripts/test-android-framework.sh`, layout rendering. | javac; mvn; `ANDROID_HOME` for rendering |
| `go` | `scripts/local-gates.sh` and the 30 repetition trace race isolation. | go, network access to the Go vulnerability database |
| `release` | The release matrix compiles (stamped `-dirty` when the tree is not a commit). | go, git, sha256sum |
| `chrome` | Prototype, dashboard and account sign-in in real headless Chrome against local fixtures. | node, go, `google-chrome` or `CHROME_BIN` |
| `x11` | `scripts/session-validation.sh` on a disposable display. | Linux, Xvfb, xsetroot, curl, jq |
| `ios` | `scripts/test-ios-source.sh`, `scripts/test-ios-linked-build.sh`. | macOS with Xcode |
| `device` | `scripts/samsung-device-acceptance.sh`, only with `--device`, the script present, `adb devices` showing exactly one device in state `device`, and an app file to install: `MNET_DEVICE_APK`, else `android/out/mnet.apk` from `sh android/build.sh`. The phone script's own options, such as `--replace-existing`, go in `MNET_DEVICE_OPTIONS`. | adb, one phone, a built app |

`scripts/test-verify.sh` tests this entry point itself with fake steps and a fake adb; CI runs it.

The Android steps download their test libraries with Maven on first use, from Maven Central and `dl.google.com`. Robolectric would fetch each simulated Android release itself at test time, once and with no second try, so a single 429 from the repository failed a test that never ran (seen on a hosted run on 2026-12-12). `scripts/prefetch-robolectric-android.sh` now fetches those six releases through Maven first, with up to three tries, and does nothing when they are already in the local repository. Behind an HTTPS proxy Maven does not read `HTTPS_PROXY`; give it a settings file that names the proxy, for example `MAVEN_ARGS="-s /path/to/settings.xml" sh scripts/verify.sh --only android`. Layout rendering also needs `ANDROID_HOME` to hold platform 36 and build-tools 36.0.0 (`sdkmanager "platforms;android-36" "build-tools;36.0.0"`).

`sh scripts/local-gates.sh` alone is the Go core: workflow invariants, build, Windows and Darwin cross-builds, vet, `govulncheck`, the uncached race suite, bounded fuzzing, both mesh stress runs, the source-gate self-test and the tracked-source credential gate. It stops at the first failure. CI runs each of these with the same command; `scripts/test-workflows.py` fails if one diverges.

## Hosted workflows

| Workflow | Starts on | Purpose |
| --- | --- | --- |
| `ci.yml` | Push to main, every pull request | Jobs `go`, `session-validation`, `native-platform` (Windows, and macOS in two halves), `kernel-vpn`. Read-only token, no secrets. |
| `android-emulator.yml` | Main pushes that touch its paths, manual | Actual APK, JNI and VPN round trip on API 34 and 36 emulators. |
| `android-control-acceptance.yml` | Manual | Attended-control acceptance matrix on emulators. |
| `android-minimal-vpn-baseline.yml`, `android-tracing-capability.yml` | Edits to the workflow file, manual | Engineering baselines, not product acceptance. |
| `ios.yml` | Manual only | The one workflow that reads secrets: archives, signs and uploads to TestFlight. |

`scripts/test-workflows.py` holds the rules every workflow must keep: a `contents: read` token, a timeout on every job, a concurrency group, no automatic trigger on a workflow that reads secrets, every action named by a full commit with its release as a comment, toolchains by version, no swallowed failure, pipelines only under `shell: bash`, no secret or dispatch input pasted into shell text.

macOS is split into two jobs that run at the same time, `packages` and `system`, because one Mac came close to the 30 minute limit. `packages` builds everything and runs the Go package checks and the iOS source typecheck. `system` links the unsigned iOS app and runs what needs a Mac's own launchd, `utun` interfaces and daemon files; it builds its binaries itself. Both check out and set up Go, and every other macOS step runs in exactly one of them: `scripts/test-workflows.py` evaluates the conditions and fails if a step would run in both or in neither. A new step for Windows alone has to be named there.

The `native-platform` job on Windows runs the `TestRealDesktop` tests of `cmd/mnet`, `internal/winscreen` and `internal/ffvideo`. They show the real consent box and answer it, look whether the keyboard then goes back to the window that had it, capture the screen as pictures and as ffmpeg's video, and send real mouse and keyboard input, on the runner's own desktop. Every named key and a few shortcuts are checked by their virtual key, scan code and extended mark; the Windows key and Print Screen are stopped as they enter Windows, before the desktop answers them, so whether the Start menu opens is not checked. They take over the computer they run on, so they skip unless `GITHUB_ACTIONS=true`, `RUNNER_ENVIRONMENT=github-hosted` and `MNET_REAL_DESKTOP=1` are all set; never set those on a computer somebody uses. Without them no ffmpeg is found on the PATH in the test binaries of these packages, the copy from the screen panics in those of `internal/winscreen`, and the dialog in those of `cmd/mnet`. `cmd/mnet` could still capture through `internal/winscreen`; there a test only checks that no other test file names what leads to it. The step fails if one of them was skipped, and keeps the pictures as the artifact `windows-real-desktop` for a week. It says nothing about graphics cards, several monitors, scaled displays, UAC prompts or the lock screen, which the runner does not have.

After them `TestWholeHost` of `cmd/mnet` runs the whole `mnet session host`, with the commands of [the steps for the owner](operations.md#trying-the-windows-host-step-by-step): `mnetd` as the service on a real Wintun adapter, joined with an invite to a control server on the runner, and the firewall rule. Windows has to refuse an IPv4 packet of more than Mnet's 1280 bytes for the adapter. The service's private DNS has to get ready, and Windows has to find the second device's name when it asks that resolver by its address. `mnet.exe` runs with the rights of an ordinary window, for which the test takes the administrator's rights out of its own token; if that does not work on the runner, it runs as Administrator and the log says `UNPROVEN`. A second device, which is Mnet's engine inside the test with a network stack of its own, connects over Mnet; the test answers the real questions, decodes the video with ffmpeg, and looks whether a click, a drag, a text and a shortcut arrive in a window. Before the input the test clicks in that window, as a person there would: while an administrator's window such as the runner's terminal is in front, Windows can refuse all that the viewer sends. The log says what Windows does then. The viewer leaves with a key down, a second session ends with Ctrl+C in the middle of a drag, and nothing may stay pressed. The log ends with the measured times and whatever else stayed unproven. The test has the same guard as the others, and also refuses a computer that has a service called `mnetd`, an adapter `mnet0`, `C:\Mnet` or `C:\MnetState`. It removes everything again; `scripts/windows-whole-host-cleanup.ps1` does so when the test was cut off. Wintun comes from wintun.net at a fixed version and is checked against its SHA-256; it is not in the repository.

Both devices are on one computer there. So this says nothing about the path between two computers, their firewalls and routers included, nor about speed over a real network, and the times are those of a runner without a graphics card.

## Checks on an attached phone

Two scripts, both for exactly one phone attached by USB with USB debugging allowed. Both refuse a phone that is not a Samsung unless `--any-device` is given, and refuse to touch an installed copy of Mnet unless `--replace-existing` is given, because replacing it erases its saved identity. Neither uses root. Both end with every step as `PASS`, `FAIL` or `NOT-RUN`; a `NOT-RUN` step is not evidence.

The computer needs `adb`, Python 3, Go, JDK 17, an Android SDK with platform 36 and build-tools 36.0.0, NDK 27.2.12479018, and `gomobile` with `gobind` on `PATH`, with `ANDROID_HOME` and `ANDROID_NDK_HOME` set, as `android/build.sh` says.

```sh
sh android/build.sh
MNET_DEVICE_OPTIONS="--replace-existing --vpn-wait 0 --hosting-wait 0" sh scripts/verify.sh --device
python3 scripts/phone-connected-journey.py --replace-existing
```

**Before joining: `scripts/samsung-device-acceptance.sh`**, run by `verify.sh --device`. It installs the normal build from `android/out/mnet.apk`, taps through Mnet's own pages before anything is joined (first page, invite field, a refused link, the privacy dialog, the sharing page), turns the phone sideways and enlarges the text, and removes the build. The two waits are set to 0 above because the next script covers the connected part.

**Connected: `scripts/phone-connected-journey.py`.** It starts a throwaway server and one test device on the computer, and the phone reaches them through the cable (`adb reverse`), so no network, account or deployed server is involved. It installs a test build of the committed source that may talk plain HTTP to the computer, which the normal build may not. It taps nothing. Run it in a terminal you can see: it asks for each tap on a line that starts with `ON THE PHONE`, and waits up to five minutes for each (`--step-wait`).

| Step | You, on the phone | What is checked |
| --- | --- | --- |
| `install` | nothing | The test build installs and Mnet comes to the front. |
| `join` | Join, Agree, allow the VPN request, allow notifications | The server lists the phone as approved and connected, the VPN service runs in the foreground, and the phone has the address the server gave it. |
| `tunnel` | nothing | Pings from the phone to the test device are answered over the tunnel. |
| `share` | Show my screen now, Start sharing, allow the capture, Allow viewing | Sharing runs in the foreground, its notification offers Stop sharing, and the test device decodes a picture of the screen. |
| `leave` | View connection details, Leave this network, Leave | The server no longer lists the phone, its tunnel address is gone, and the audit log has one leave record. |
| `qr-join` | Camera at the QR code in the terminal, open the link, Open in Mnet, Join | The phone joins a second network with an invite that was only ever shown as that QR code. Skipped with `--no-camera`. |
| `second-network` | Join | Only when the QR step did not join: the same, with the link opened over adb. |
| `clean-log` | nothing | No crash or not-responding report for Mnet since the start, and none of this run's invite keys in the phone's log. |
| `cleanup` | nothing | The test build and the port forward are removed, the server and test device stopped. |

The results go to `phone-journey-<time>/results.txt` and `summary.json`, with the phone's model and Android version and no key. Nothing in this run shows that Mnet works over TLS, over Wi-Fi or mobile data, against a deployed server, after a change of network, or over hours on battery.

## Adding a check so it cannot be forgotten

- A Go test: any `-run` or `-fuzz` selection in a workflow or gate script must match an existing test function in the named package. `go test` exits 0 when a selection matches nothing, so the invariant check fails instead.
- A script self-test: put it in the scripts directory as `test-NAME.py`, `test-NAME.sh` or `NAME.test.mjs`. `scripts/verify.sh` picks it up by name. Add it to `ci.yml`; the invariant check fails until some CI step reaches it.
- An Android or iOS test source: some workflow must compile or run it, directly or through a script, or the invariant check fails.
- A new local gate in `scripts/local-gates.sh`: add the same command to `ci.yml` and to the pinned list in `scripts/test-local-gates.sh`.

## Limits of this path

- `scripts/check-secrets.sh` is a pattern gate over tracked files. It does not read history, untracked files or release artifacts.
- The invariant check reads files. It cannot show that a hosted run passed; read the run for the exact commit.
- Hosted Android and iOS jobs are simulations, emulators or unsigned builds unless the workflow says otherwise. Physical-device support needs stage 6 on that device. Stage 6 itself goes through the USB cable to a server on the same computer: it is not a test of a network.
- `scripts/public-validation.sh` is a manual experiment that exposes a temporary control plane through a public tunnel. It is not part of this path.
