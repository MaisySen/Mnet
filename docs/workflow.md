# Verification workflow: audit to ship

One path for every change. Each stage names its exact command, what a pass proves and what it does not. A later stage never substitutes for an earlier one, and a skipped stage is reported as not verified.

| Stage | Command | A pass proves | It does not prove |
| --- | --- | --- | --- |
| 1. Audit | Read the code and its owning guide; reproduce the defect by hand. | You can state the failure and how to trigger it. | That a fix works. |
| 2. Failing test | Add the test beside the code, or extend the gate's self-test. Run it and see it fail for the stated reason. | The test detects this defect. | Anything about other paths. |
| 3. Fix | Change the code. Rerun the same test, then the package: `go test -race -count=1 ./internal/NAME`. | The defect is gone on this machine. | No regression elsewhere. |
| 4. Local verify | `sh scripts/verify.sh` | Every step listed as PASS passed here, from this working tree. | Steps listed as SKIPPED, other operating systems, hosted runners, a device. |
| 5. Hosted CI | Push a branch and open a pull request; `.github/workflows/ci.yml` runs. | Linux, Windows, macOS, X11 session and kernel TUN jobs passed for that exact commit. | Android or iOS runtime behavior, signing, deployment. |
| 6. Device acceptance | `sh scripts/verify.sh --device` with exactly one phone attached. | The attached-phone acceptance script passed on that phone. | Other models, OS versions or store review. |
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
| `ci.yml` | Push to main, every pull request | Jobs `go`, `session-validation`, `native-platform` (Windows, macOS), `kernel-vpn`. Read-only token, no secrets. |
| `android-emulator.yml` | Main pushes that touch its paths, manual | Actual APK, JNI and VPN round trip on API 34 and 36 emulators. |
| `android-control-acceptance.yml` | Manual | Attended-control acceptance matrix on emulators. |
| `android-minimal-vpn-baseline.yml`, `android-tracing-capability.yml` | Edits to the workflow file, manual | Engineering baselines, not product acceptance. |
| `ios.yml` | Manual only | The one workflow that reads secrets: archives, signs and uploads to TestFlight. |

`scripts/test-workflows.py` holds the rules every workflow must keep: a `contents: read` token, a timeout on every job, a concurrency group, no automatic trigger on a workflow that reads secrets, every action named by a full commit with its release as a comment, toolchains by version, no swallowed failure, pipelines only under `shell: bash`, no secret or dispatch input pasted into shell text.

## Adding a check so it cannot be forgotten

- A Go test: any `-run` or `-fuzz` selection in a workflow or gate script must match an existing test function in the named package. `go test` exits 0 when a selection matches nothing, so the invariant check fails instead.
- A script self-test: put it in the scripts directory as `test-NAME.py`, `test-NAME.sh` or `NAME.test.mjs`. `scripts/verify.sh` picks it up by name. Add it to `ci.yml`; the invariant check fails until some CI step reaches it.
- An Android or iOS test source: some workflow must compile or run it, directly or through a script, or the invariant check fails.
- A new local gate in `scripts/local-gates.sh`: add the same command to `ci.yml` and to the pinned list in `scripts/test-local-gates.sh`.

## Limits of this path

- `scripts/check-secrets.sh` is a pattern gate over tracked files. It does not read history, untracked files or release artifacts.
- The invariant check reads files. It cannot show that a hosted run passed; read the run for the exact commit.
- Hosted Android and iOS jobs are simulations, emulators or unsigned builds unless the workflow says otherwise. Physical-device support needs stage 6 on that device.
- `scripts/public-validation.sh` is a manual experiment that exposes a temporary control plane through a public tunnel. It is not part of this path.
