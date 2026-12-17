#!/bin/sh
# Self-test of scripts/local-gates.sh with recording fakes for go and
# python3. It pins the exact gate commands and proves that a failed command
# stops the gate with that command's status. It runs no real build or test.
set -eu
cd "$(dirname "$0")/.."

scratch=$(mktemp -d "${TMPDIR:-/tmp}/mnet-local-gates-test.XXXXXX")
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
mkdir "$scratch/bin"
for tool in go python3; do
    cat >"$scratch/bin/$tool" <<SH
#!/bin/sh
# GOOS is part of the cross-build gates, so record it with the command.
printf '%s\n' "\${GOOS:+GOOS=\$GOOS }\${MNET_MESH_STRESS:+MNET_MESH_STRESS=\$MNET_MESH_STRESS }\${MNET_MESH_LOSS:+MNET_MESH_LOSS=\$MNET_MESH_LOSS }$tool \$*" >>"\$GATE_CALLS"
if [ "\$(wc -l <"\$GATE_CALLS")" -eq "\${GATE_FAIL_AT:-0}" ]; then exit 23; fi
SH
    chmod +x "$scratch/bin/$tool"
done

# The gate also runs scripts/test-fuzz-gates.sh. That script puts its own
# fake go first on PATH, so its commands are not recorded here.
cat >"$scratch/expected" <<'EXPECTED'
python3 scripts/test-workflows.py
go build ./...
GOOS=windows go build ./...
GOOS=darwin go build ./...
go vet ./...
go tool govulncheck ./...
go test -race -count=1 -timeout=12m ./...
go test -run ^$ -fuzz ^FuzzFrameDecoder$ -fuzztime=550000x -parallel=2 -timeout=5m ./internal/session
go test -run ^$ -fuzz ^FuzzParseResponse$ -fuzztime=1000000x -parallel=2 -timeout=5m ./internal/stun
go test -run ^$ -fuzz ^FuzzInbound$ -fuzztime=500000x -parallel=2 -timeout=5m ./internal/meshfilter
MNET_MESH_STRESS=1 go test -race -count=1 -timeout=2m ./cmd/mnetd -run ^TestMeshFileStress$
MNET_MESH_STRESS=1 MNET_MESH_LOSS=burst go test -race -count=1 -timeout=2m ./cmd/mnetd -run ^TestMeshFileStress$
python3 scripts/test-source-gate.py
python3 scripts/check-source.py
EXPECTED
total=$(wc -l <"$scratch/expected")

fail() {
    printf 'test-local-gates: %s\n' "$*" >&2
    exit 1
}

gate() {
    # Runs the gate with the fakes first on PATH; prints nothing itself.
    : >"$scratch/calls"
    status=0
    env PATH="$scratch/bin:$PATH" GATE_CALLS="$scratch/calls" LOG_DIR="$scratch/logs" \
        "$@" sh scripts/local-gates.sh >"$scratch/out" 2>"$scratch/err" || status=$?
}

# 1. Every gate runs once, in order, with exactly the pinned command.
gate GATE_FAIL_AT=0
[ "$status" -eq 0 ] || { cat "$scratch/out" "$scratch/err" >&2; fail "all-pass run exited $status"; }
diff -u "$scratch/expected" "$scratch/calls" || fail 'gate commands differ from the pinned list'
grep -q '^All local gates passed' "$scratch/out" || fail 'all-pass run did not report success'
[ -f "$scratch/logs/race.log" ] || fail 'the race log was not retained'

# 2. A failure at any position stops the gate with that command's status.
position=1
while [ "$position" -le "$total" ]; do
    gate GATE_FAIL_AT="$position"
    [ "$status" -eq 23 ] || fail "failure of command $position exited $status, want 23"
    [ "$(wc -l <"$scratch/calls")" -eq "$position" ] || fail "commands ran after failed command $position"
    grep -q '^FAIL ' "$scratch/err" || fail "failure of command $position was not reported"
    if grep -q '^All local gates passed' "$scratch/out"; then fail "failure of command $position still reported success"; fi
    position=$((position + 1))
done

# 3. A repetition count that would run zero tests is refused before any gate.
for count in 0 00 -1 two 1x; do
    gate TEST_COUNT="$count"
    [ "$status" -ne 0 ] || fail "TEST_COUNT='$count' was accepted"
    [ ! -s "$scratch/calls" ] || fail "TEST_COUNT='$count' still ran a gate"
done
gate TEST_COUNT=3
[ "$status" -eq 0 ] || fail "TEST_COUNT=3 exited $status"
grep -qx 'go test -race -count=3 -timeout=12m ./...' "$scratch/calls" || fail 'TEST_COUNT=3 was not passed to the race gate'

printf 'Local gate commands, order, failure propagation and count validation passed.\n'
