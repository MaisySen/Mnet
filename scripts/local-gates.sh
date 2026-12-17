#!/bin/sh
# Fail closed: no success-filtering pipelines, no cached test results.
# LOG_DIR retains the complete output and each stage's exit status.
set -eu
cd "$(dirname "$0")/.."
# go test -count=0 exits 0 without running a test. Refuse it and anything
# else that is not a positive count before a gate can pass on it.
case ${TEST_COUNT:-1} in
    ''|*[!0-9]*|0*) printf 'FAIL TEST_COUNT must be a positive integer, got "%s"\n' "${TEST_COUNT:-}" >&2; exit 2 ;;
esac
LOG_DIR=${LOG_DIR:-$(mktemp -d /tmp/mnet-gates.XXXXXX)}
mkdir -p "$LOG_DIR"
run() {
    name=$1; shift
    printf 'RUN %s\n' "$name"
    if "$@" >"$LOG_DIR/$name.log" 2>&1; then
        printf 'PASS %s\n' "$name"
    else
        rc=$?
        cat "$LOG_DIR/$name.log"
        printf 'FAIL %s (exit %s). Logs: %s\n' "$name" "$rc" "$LOG_DIR" >&2
        exit "$rc"
    fi
}
printf 'Logs: %s\n' "$LOG_DIR"
run workflow-invariants python3 scripts/test-workflows.py
run build go build ./...
run windows env GOOS=windows go build ./...
run darwin env GOOS=darwin go build ./...
run vet go vet ./...
run vulnerabilities go tool govulncheck ./...
run race go test -race -count="${TEST_COUNT:-1}" -timeout="${TEST_TIMEOUT:-12m}" ./...
run fuzz-gate-tests sh scripts/test-fuzz-gates.sh
run fuzz sh scripts/fuzz-gates.sh
run mesh-file-stress env MNET_MESH_STRESS=1 go test -race -count=1 -timeout=2m ./cmd/mnetd -run ^TestMeshFileStress$
run mesh-burst-recovery env MNET_MESH_STRESS=1 MNET_MESH_LOSS=burst go test -race -count=1 -timeout=2m ./cmd/mnetd -run ^TestMeshFileStress$
run source-gate-tests python3 scripts/test-source-gate.py
run secrets sh scripts/check-secrets.sh
printf 'All local gates passed. This does not certify live platforms or scale.\n'
