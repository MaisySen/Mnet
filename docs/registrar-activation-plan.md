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
