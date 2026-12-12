# Registrar activation plan (local working document, 2026-12-09)

Status: planning + wiring in progress on local branch `registrar-mvp` (base
`agent/mnet-paired-release` ee85163, full Go suite green at base). No route,
push or deployment. This document is also the resume point: if the working
sandbox is lost, re-clone, check out ee85163, recreate branch `registrar-mvp`,
and continue from "Wiring steps".

## Inventory: what already exists (all currently caller-less outside tests)

Server side (internal/control):
- `registrar_workflow.go`: `beginRegistrarEnrollment` (only challenge producer;
  admission checks, dedup, capacity bounds, source reservation) and
  `submitRegistrarEnrollment` (verifies proof, performs ONE Store publication).
- `registrar_workflow_config.go`: explicit development policy parsed from an
  operator-installed file `<store>.registrar-workflow-v1.json` plus
  `<store>.registrar-sources-v1.json`. No env/default/startup loader.
- `registrar_state.go`: persisted registrar records; deliberately no
  constructor, permit issuer or commit method.
- `registrar_credential.go`, `registrar_current_operations.go`,
  `registrar_receipt_history.go`, `registrar_relay.go`: credential-scoped map,
  receipt history and relay reference for enrolled nodes.
- Tests: adversarial, ingress, relay, source, credential, receipt-history,
  current-operations, workflow and a 1272-line Multies fixture suite.

Client side:
- `internal/controlclient/registrar.go`: dedicated registrar-node transport
  (INACTIVE; no daemon entrypoint, no registered server endpoint; denial never
  falls back to legacy rejoin).
- `internal/enrollmentregistrar/*`: experimental exact-origin bootstrap
  transports (no caller).
- `internal/keypossession`: X25519/HKDF/HMAC possession experiment (no caller).

## Wiring steps

1. Server routes on the control server, off unless the operator-installed
   workflow config files exist and validate (same off-by-default philosophy as
   the Multies bridge flag):
   - `POST /api/registrar/enrollment/begin` -> beginRegistrarEnrollment.
   - `POST /api/registrar/enrollment/submit` -> submitRegistrarEnrollment.
   - Both behind the existing rate limiter; no cookies/Origin (native only),
     matching the Multies bridge token/check routes. Bodies bounded like the
     bridge's 8192-byte ceiling.
2. Registrar state commit: add the deliberately missing constructor + commit
   method in registrar_state.go, invoked only from submitRegistrarEnrollment's
   single publication; restart recovery must not double-enroll (attempt
   reconciliation uses existing receipt history).
3. Daemon entrypoint: `mnet enroll` (or daemon bootstrap) driving
   controlclient.RegistrarClient with owner/policy/pending enforcement;
   installs the issued node credential privately (never in logs/URLs), then
   ordinary mesh join with that credential. Legacy Join stays separate.
4. Revocation fence: durable generation per device record so a revoked device
   cannot rejoin or resurrect an approval; relay + map withdrawal on revoke;
   stale connected peers dropped within a stated maximum delay.
5. Evidence gates from docs/multies-registration-boundary.md: valid/wrong key
   proof, low-order keys, transcript/nonce alteration, replay, concurrent
   redemption, mapping/membership races, logout mid-approval, transaction
   rollback, interrupted credential save, revoke/rejoin, relay withdrawal,
   stale peers. Many exist; close the remainder, then an exact installed
   native journey against a real local registrar + local Multies.

## Out of scope (standing rules)

No push without Bidur's explicit say-so. No deployment. No spending. Multies
side stays branch-only. Public-relay fallback, if ever added, is visible and
opt-in (Bidur guardrail, 2026-12-09).

## Progress log

- 2026-12-09 (registrar-mvp): Step 1 done. Routes POST /api/registrar/enrollment/begin and /submit added in internal/control/registrar_http.go, registered in server.go behind registrarLim (30/min, burst 10), native-only (Cookie/Origin refused), POST only, 16KB body ceiling, all-zero MAC refused pre-store, secrets only in X-Registrar-Bootstrap header (never audited). Route tests in registrar_http_test.go: off-without-config 404, browser shapes refused, full native journey through the real mux (begin/wrong-proof/commit/exact-retry), restart no-double-enroll. Full control package green.
- Correction to step 2 below: the state constructor and single-publication commit ALREADY exist inside submitRegistrarEnrollment (candidate registrarState v2 + guarded publish + rollback + freeze-on-uncertain, registrar_workflow.go ~303-425). registrar_state.go's "no constructor" comment refers to standalone record construction, which stays absent by design. Step 2 narrows to: confirm no other path constructs records (verified: grep for registrarRecord{ outside workflow/tests) and keep it that way.

- 2026-12-09 (later): ARCHITECTURE CORRECTION. The repo already contains the intended native transport surface and dedicated clients; my /api/registrar/enrollment/* routes duplicate it with a different ad-hoc wire. The designed surface: POST /api/mnet-enrollment-workflow-experimental-v1/{begin,submit} (contract.WorkflowBeginWire/WorkflowSubmitWire in, ChallengeWire v4 / WorkflowReceiptWire out, Authorization: "Mnet-Enrollment-Workflow-V1 <secret>"), POST /api/mnet-enrollment-history-experimental-v1/receipt (HistoryRequestWire in, HistoryReceiptWire out, "Mnet-Enrollment-History-V1 <secret>"), POST /api/mnet-node-experimental-v1/{map,endpoints} (registrarNodeRequest shapes from internal/controlclient/registrar.go, "Mnet-Node-Credential-V1 <secret>"). All behind the finite development middleware registrar_ingress.go (newRegistrarDevelopmentIngress, one per Store lifecycle, TLS-only, strict header/body/shape gates) which delegates to an inner mux of purpose handlers that DO NOT EXIST YET - that is the real missing server piece. Clients that already exist: enrollmentregistrar.WorkflowClient (used by daemon proveNativeEnrollment), enrollmentregistrar.HistoryClient, controlclient.RegistrarClient. PLAN CHANGE: replace my routes with inner handlers conforming to the designed wire; port registrar_http_test.go coverage (off-without-config, browser-shape refusal, full journey, restart no-double-enroll) to TLS servers through the ingress. Wiring decision: Server installs the ingress on the registrar paths only when operator workflow config validates (off otherwise, same 404); created once per Store lifecycle (sync.Once), limits: MaxRequests 4096, MaxConcurrent 4, MaxBodyBytes 16384, MaxStateBytes from workflow policy, MaxEntries 4096, Timeout 10s. Inner handler notes: begin needs DecodeWorkflowBeginWire(raw, policy.ServiceID); map/endpoints must build the credential reference from the SERVER-SIDE record (look up by receipt digest), never from wire fields; responses need exactly Content-Type application/json + Cache-Control no-store (clients reject anything else). Then daemon entrypoint = small driver wiring proveNativeEnrollment + FinalizeWorkflow + private credential install; legacy Join stays untouched. Revocation fence still open after that.

- 2026-12-09 (later still): DONE - native transport wired (6bf4a16) replacing the ad-hoc routes (registrar_http.go deleted): inner purpose handlers registrar_native_http.go behind newRegistrarDevelopmentIngress, installed lazily once per store via Server.serveRegistrarNative; limits MaxRequests 4096 / MaxConcurrent 4 / MaxBody 16384 / MaxState 16MB / MaxEntries 4096 / Timeout 10s. Ingress creation fails closed on a store whose owned file does not exist yet (fresh unsaved store) - tests create a network first; production control servers always have a state file. Tests ported to TLS through the real ingress: off-without-config, browser/plain-HTTP refusal, full journey (begin/wrong-proof/commit/retry/history/map/endpoints/restart). DONE - revocation journey (746fdc3): one-way phase, map/endpoints 403 after ExpireNode/DeleteNode, immutable receipt still readable, no re-enroll, restart-persistent. Revocation mechanics pre-existed (ExpireNode/DeleteNode mark the claim revoked atomically; map/relay reads consult registrarAccessDeniedLocked); only the proof through the new surface was missing. REMAINING: (1) relay WS route /api/mnet-node-relay-experimental-v1/ws via newRegistrarDevelopmentRelayIngress not mounted in Server; (2) exact installed native journey vs REAL local registrar + real local Multies service (boundary doc evidence gate; fixture-only so far; the tagged driver is RunDisposableEnrollment under build tag mnet_enrollment_development, internal/daemon/enrollment_development.go); (3) then the OpenUU-informed Android bugs and installers per the work order.

- 2026-12-09 (wrap): DONE - relay WS route mounted on the shared ingress (afb45af), relay dial covered in the revocation journey (accept before revoke, 403 after). Review bundle for Bidur delivered to main (diff 964 lines vs ee85163, status, full test log: 163 PASS / 0 FAIL, all fixture-labelled). FINDINGS on the real-local journey: (a) the Go side already has an orchestrated multi-process fixture e2e: control-side TestActualMultiesRegistrarWorkflowFixture (tagged multies_native_fixture) spawns the daemon-side TestActualMultiesNativeWorkflowFixture binary via MNET_NATIVE_WORKFLOW_BINARY, and supports the INSTALLED mnet-setup-development binary via MNET_DEVELOPMENT_SETUP_BINARY (success mode); run that next for installed-binary evidence. (b) The docs' cross-repo harness (docs/enrollment-actual-multies-native-fixture.md) expects Multies-side tests/mnet-native-cross-app.test.ts and an authenticated reserve-evidence-v2 app handler; NEITHER exists in public MaisySen/multies main (79ab508, cloned read-only 2026-12-09, verified by grep). Public multies has only the device-bridge handoff routes behind MNET_DEVICE_BRIDGE. So the real-local-Multies journey is blocked on the Multies-side harness/endpoint, presumably only in Bidur's local multies working copy from Nov 28. NEXT RUN: 1) run the installed-binary fixture e2e (build tagged daemon test binary + mnet-setup-development, run tagged control fixture, record exact commands + results); 2) report the multies-side gap to main (needs Bidur's local harness or approval to build the endpoint fresh on a local multies branch).

- 2026-12-09 (installed-binary run, per Bidur's step-1-only instruction 11:41): DONE. cmd/mnet-control gained opt-in -tls-cert/-tls-key flags (serve TLS when both given; plain HTTP otherwise - required because the native ingress refuses plaintext behind a TLS-terminating proxy by design, r.TLS check). New internal/control/registrar_installed_binary_test.go: TestInstalledControlNativeJourney runs the REAL installed mnet-control binary as a subprocess over its own loopback TLS (disposable self-signed 127.0.0.1 cert, client verifies properly, no InsecureSkipVerify) against the fixture source stand-in: begin/challenge/wrong-proof-404/submit/receipt-confirmation/history/map, committed record verified in the binary's own state file on disk, operator admin login + POST /admin/api/nodes/expire (separate cookie-jar client; the ingress refuses Cookie headers by design), native map 403 after revocation, revoked phase durable on disk. Two bugs found and fixed during the run: admin expire body key is node_id (test sent id); admin session cookie must never ride the native client. Full control package green: 164 PASS / 0 FAIL. Fixture-only per boundary: the fixture source stand-in is in-process; no real Multies endpoint, service, route, config, schema or migration touched.

- 2026-12-09 (adversarial batch, fixture-only per 11:41 boundary): TestRegistrarNativeAdversarialRefusals added (child-process pattern, live TLS fixture source): cross-path scheme confusion on all five endpoints (403 before any store op), wrong-secret begin (404, endpoint never confirmed), wire version confusion (400), unknown JSON fields + truncated JSON (400), bad digest grammar (400), unknown digests on map/endpoints (403), unknown submit attempt (404); asserts no store mutation after all refusals. Journey test extended: tampered retry (same attempt, flipped MAC) refused 404, enrollment untouched. Findings recorded: the workflow surface deliberately answers 404 (not 403) for unknown secrets/attempts; registrar state pointer is lazily created on first commitment. Full control package green.

- 2026-12-09 (matrix audit + daemon suite): Verified the remaining journey-matrix cases already exist rather than duplicating: interrupted credential save (daemon enrollment_prepared_recovery_test.go), legacy revoke/rejoin authority (legacy_rejoin_authority_test.go), native revoke/no-re-enroll (registrar_http_test.go revocation journey), relay withdrawal mid-session (internal/relay: Detach interrupts queue waits, queued packets recheck revocation, replacement while forwarding), stale peers (daemon peer_status_evidence, stun_expiry). Ran the Go-only daemon development-enrollment suite: go test -tags mnet_enrollment_development ./internal/daemon/ green (40s). The daemon-side INSTALLED success journey (mnet-setup-development success mode) remains blocked on the Multies vitest coordinator (MNET_WORKFLOW_FIXTURE_DIR) - same blocker as the cross-app harness, no Go-only seam without it.

- 2026-12-10 (Android track opened, work-order item 3): Local toolchain built from scratch (JDK 17 + Android SDK platform-36/build-tools/NDK 27 + gomobile + Maven; rebuild script ~/android-sdk-setup.sh, ~3 min). android/build.sh produces a signed debug mnet.apk (33.6MB, 16KiB-aligned native libs). Host framework suites green on this branch: scripts/test-android-framework.sh 312 cases, vpn mode 78 cases, 0 failures (Robolectric simulated APIs 24-34; Go/VPN/system fakes per harness design). EMULATOR BLOCKED: this sandbox has 1 CPU core; QEMU refuses all Android 14 (API 34) x86_64 images ("requires 2 CPU cores"), google_apis and default alike - the Android-14 connect failure cannot be reproduced by emulator here. NEXT: attack the three known Android bugs host-side (DNS/reconnect path in internal/dns + MnetVpnService worker, file-transfer timeout) with failing framework/Go tests first; real-device/Android-14 validation stays on Bidur's side (already his blocker list).

- 2026-12-12 (relay churn through the native route): TestRegistrarNativeRelayChurn added - replacement dial with the same credential closes the prior socket (hub replacement observable end-to-end), and operator revocation via the admin API (login + POST /admin/api/nodes/expire, separate cookie-jar client) drops the OPEN relay socket immediately (hub.Detach wiring through the full Server) plus refuses new dials 403. This was the last uncovered relay behavior on the native surface; the relay suite now covers dial auth, replacement, mid-session revocation drop, queued revocation, busy-dial 503, and the two-node destination denial matrix. Full control package green.

- 2026-12-12 (installed pair, fixture only): TestInstalledControlAndSetupFixture runs freshly built mnet-control and mnet-setup-development as separate processes, with a local TLS source stand-in and a simulated approval callback. It verifies one exchange and one reservation, owned-device proof, matching receipt and native credential on disk, and current map retrieval without connecting a tunnel. This is separate from the absent real Multies coordinator and does not close the real-product or device acceptance gates.
