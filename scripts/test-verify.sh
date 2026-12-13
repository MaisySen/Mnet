#!/bin/sh
# Self-test of scripts/verify.sh. Plans made of fake steps check the
# PASS/FAIL/SKIPPED bookkeeping and the exit status; a fake adb checks when
# the optional device acceptance may run. No real gate, build or device.
set -eu
cd "$(dirname "$0")/.."

scratch=$(mktemp -d "${TMPDIR:-/tmp}/mnet-verify-test.XXXXXX")
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
mkdir "$scratch/bin"

fail() {
    printf 'test-verify: %s\n' "$*" >&2
    printf -- '--- stdout\n' >&2
    cat "$scratch/out" >&2
    printf -- '--- stderr\n' >&2
    cat "$scratch/err" >&2
    exit 1
}

verify() {
    status=0
    rm -rf "$scratch/logs"
    env LOG_DIR="$scratch/logs" "$@" >"$scratch/out" 2>"$scratch/err" || status=$?
}

has() { grep -q -x -e "$1" "$scratch/out" || fail "missing summary line: $1"; }
lacks() { if grep -q -e "$1" "$scratch/out"; then fail "unexpected output matching: $1"; fi; }
exits() { [ "$status" -eq "$1" ] || fail "exit status $status, want $1"; }

# --- 1. Mixed results: a failure does not stop later steps, and decides the exit.
cat >"$scratch/mixed" <<'PLAN'
step alpha true
step group:beta sh -c 'echo PASS but really broken; echo beta-marker; exit 7'
needs "sh mnet-no-such-tool" gamma true
skip epsilon "no display"
step delta sh -c 'echo ran >"$MARK/delta"'
PLAN
mkdir "$scratch/mark"
verify MNET_VERIFY_PLAN="$scratch/mixed" MARK="$scratch/mark" sh scripts/verify.sh
exits 1
has 'PASS     alpha'
has 'FAIL     group:beta (exit 7)'
has 'SKIPPED  gamma (mnet-no-such-tool not found)'
has 'SKIPPED  epsilon (no display)'
has 'PASS     delta'
has '2 passed, 1 failed, 2 skipped'
has 'RESULT: FAIL'
lacks '^PASS .*gamma'
lacks '^PASS .*epsilon'
lacks '^PASS .*beta'
[ -f "$scratch/mark/delta" ] || fail 'the step after a failure did not run'
grep -q beta-marker "$scratch/out" "$scratch/err" || fail 'the failed step output was not shown'
grep -q beta-marker "$scratch/logs/group_beta.log" || fail 'the failed step log was not retained'

# --- 2. Everything ran and passed.
printf 'step one true\nstep two true\n' >"$scratch/pass"
verify MNET_VERIFY_PLAN="$scratch/pass" sh scripts/verify.sh
exits 0
has '2 passed, 0 failed, 0 skipped'
has 'RESULT: PASS'

# --- 3. A skipped step is never part of a PASS result.
printf 'step one true\nskip two "tool missing"\n' >"$scratch/partial"
verify MNET_VERIFY_PLAN="$scratch/partial" sh scripts/verify.sh
exits 0
has 'SKIPPED  two (tool missing)'
has 'RESULT: INCOMPLETE (no failure; 1 skipped step was not verified)'
lacks '^RESULT: PASS'

# --- 4. Nothing verified is not success.
printf 'skip one "a"\nskip two "b"\n' >"$scratch/none"
verify MNET_VERIFY_PLAN="$scratch/none" sh scripts/verify.sh
exits 1
has 'RESULT: FAIL (no step ran)'
: >"$scratch/empty"
verify MNET_VERIFY_PLAN="$scratch/empty" sh scripts/verify.sh
exits 1
has 'RESULT: FAIL (no step ran)'

# --- 5. --only runs the selection and reports the rest as skipped, not passed.
rm -f "$scratch/mark/delta"
verify MNET_VERIFY_PLAN="$scratch/mixed" MARK="$scratch/mark" sh scripts/verify.sh --only alpha
exits 0
has 'PASS     alpha'
has 'SKIPPED  group:beta (not selected by --only)'
has 'SKIPPED  delta (not selected by --only)'
has 'RESULT: INCOMPLETE (no failure; 4 skipped steps were not verified)'
[ ! -e "$scratch/mark/delta" ] || fail 'an unselected step ran'
verify MNET_VERIFY_PLAN="$scratch/mixed" MARK="$scratch/mark" sh scripts/verify.sh --only group,delta
exits 1
has 'FAIL     group:beta (exit 7)'
has 'PASS     delta'
has 'SKIPPED  alpha (not selected by --only)'
verify MNET_VERIFY_PLAN="$scratch/mixed" MARK="$scratch/mark" sh scripts/verify.sh --only alpha,no-such-step
exits 2
lacks '^RESULT: PASS'
grep -q 'no-such-step' "$scratch/err" || fail 'an unknown --only name was not reported'

# --- 6. --list names the steps and runs none; bad usage is an error.
rm -f "$scratch/mark/delta"
verify MNET_VERIFY_PLAN="$scratch/mixed" MARK="$scratch/mark" sh scripts/verify.sh --list
exits 0
has 'alpha'
has 'group:beta'
has 'gamma'
has 'delta'
lacks '^RESULT'
[ ! -e "$scratch/mark/delta" ] || fail '--list ran a step'
# Listing, or refusing a selection, leaves no log directory behind.
mkdir "$scratch/tmp"
status=0
env TMPDIR="$scratch/tmp" MNET_VERIFY_PLAN="$scratch/mixed" sh scripts/verify.sh --list >"$scratch/out" 2>"$scratch/err" || status=$?
exits 0
status=0
env TMPDIR="$scratch/tmp" MNET_VERIFY_PLAN="$scratch/mixed" sh scripts/verify.sh --only no-such-step >"$scratch/out" 2>"$scratch/err" || status=$?
exits 2
[ -z "$(ls -A "$scratch/tmp")" ] || fail 'a run that verified nothing left a log directory'
verify sh scripts/verify.sh --no-such-option
exits 2
verify sh scripts/verify.sh --only
exits 2

# --- 7. The real plan names the gates the workflow guide promises.
verify sh scripts/verify.sh --list
exits 0
for name in workflow:invariants selftest:test-local-gates.sh selftest:test-source-gate.py \
    node:model.test.mjs native:systemd-unit native:status-evidence \
    android:jvm-policy android:framework android:framework-vpn \
    go:local-gates go:trace-race-30x x11:session release:build-matrix device:acceptance; do
    has "$name"
done
lacks '^selftest:test-verify.sh$'

# --- 8. Device acceptance: only on request, with the script present and
# exactly one attached device in state "device".
device() {
    # device LISTING [verify.sh arguments...]; the fake adb prints LISTING.
    listing=$1
    shift
    printf '%s\n' "$listing" >"$scratch/adb-listing"
    rm -f "$scratch/mark/device"
    verify MNET_VERIFY_ADB="$scratch/bin/adb" MNET_DEVICE_ACCEPTANCE="$scratch/acceptance.sh" \
        MNET_DEVICE_APK="$scratch/app.apk" \
        ADB_LISTING="$scratch/adb-listing" MARK="$scratch/mark" sh scripts/verify.sh --only device "$@"
}
cat >"$scratch/bin/adb" <<'SH'
#!/bin/sh
[ "$1" = devices ] || exit 64
printf 'List of devices attached\n'
cat "$ADB_LISTING"
SH
chmod +x "$scratch/bin/adb"
one='R58M000001	device'
two='R58M000001	device
emulator-5554	device'

device "$one"
exits 1
has 'SKIPPED  device:acceptance (not requested; pass --device with exactly one phone attached)'

device "$one" --device
exits 1
has "SKIPPED  device:acceptance ($scratch/acceptance.sh is not in this tree)"

# The stand-in refuses what the real runner refuses: a run with no readable
# app file as its last word.
cat >"$scratch/acceptance.sh" <<'SH'
#!/bin/sh
for last in "$@"; do :; done
if [ $# -eq 0 ] || [ ! -r "$last" ]; then
    printf 'REFUSED: no APK path given\n' >&2
    exit 2
fi
printf '%s\n' "$ANDROID_SERIAL" >"$MARK/device"
printf '%s\n' "$*" >"$MARK/device-arguments"
exit "${ACCEPTANCE_STATUS:-0}"
SH
: >"$scratch/app.apk"

verify MNET_VERIFY_ADB="$scratch/bin/mnet-no-such-adb" MNET_DEVICE_ACCEPTANCE="$scratch/acceptance.sh" \
    MARK="$scratch/mark" sh scripts/verify.sh --only device --device
exits 1
has "SKIPPED  device:acceptance ($scratch/bin/mnet-no-such-adb not found)"

device '' --device
exits 1
has 'SKIPPED  device:acceptance (need exactly one attached device in state "device"; adb shows 0, and 0 in another state)'
[ ! -e "$scratch/mark/device" ] || fail 'acceptance ran with no device'

device "$two" --device
exits 1
has 'SKIPPED  device:acceptance (need exactly one attached device in state "device"; adb shows 2, and 0 in another state)'
[ ! -e "$scratch/mark/device" ] || fail 'acceptance ran with two devices'

device 'R58M000001	unauthorized' --device
exits 1
has 'SKIPPED  device:acceptance (need exactly one attached device in state "device"; adb shows 0, and 1 in another state)'

device "$one" --device
exits 0
has 'PASS     device:acceptance'
[ "$(cat "$scratch/mark/device")" = R58M000001 ] || fail 'the attached serial was not passed as ANDROID_SERIAL'
[ "$(cat "$scratch/mark/device-arguments")" = "$scratch/app.apk" ] || fail 'the app file was not passed to the acceptance script'

# adb.exe on Windows ends each line with CR LF and adds a blank line.
cat >"$scratch/bin/adb-windows" <<'SH'
#!/bin/sh
[ "$1" = devices ] || exit 64
printf 'List of devices attached\r\nR58M000001\tdevice\r\n\r\n'
SH
chmod +x "$scratch/bin/adb-windows"
rm -f "$scratch/mark/device"
verify MNET_VERIFY_ADB="$scratch/bin/adb-windows" MNET_DEVICE_ACCEPTANCE="$scratch/acceptance.sh" \
    MNET_DEVICE_APK="$scratch/app.apk" MARK="$scratch/mark" sh scripts/verify.sh --only device --device
exits 0
has 'PASS     device:acceptance'
[ "$(cat "$scratch/mark/device")" = R58M000001 ] || fail 'with CR LF line ends the serial was not passed alone as ANDROID_SERIAL'

# The runner's own options go before the app file.
printf '%s\n' "$one" >"$scratch/adb-listing"
verify MNET_VERIFY_ADB="$scratch/bin/adb" MNET_DEVICE_ACCEPTANCE="$scratch/acceptance.sh" \
    MNET_DEVICE_APK="$scratch/app.apk" MNET_DEVICE_OPTIONS='--replace-existing --vpn-wait 0' \
    ADB_LISTING="$scratch/adb-listing" MARK="$scratch/mark" sh scripts/verify.sh --only device --device
exits 0
[ "$(cat "$scratch/mark/device-arguments")" = "--replace-existing --vpn-wait 0 $scratch/app.apk" ] || fail 'MNET_DEVICE_OPTIONS did not reach the acceptance script before the app file'

# No app file: nothing to install, so nothing is verified, and the reason says how to get one.
rm -f "$scratch/mark/device"
verify MNET_VERIFY_ADB="$scratch/bin/adb" MNET_DEVICE_ACCEPTANCE="$scratch/acceptance.sh" \
    MNET_DEVICE_APK="$scratch/no-such.apk" \
    ADB_LISTING="$scratch/adb-listing" MARK="$scratch/mark" sh scripts/verify.sh --only device --device
exits 1
has "SKIPPED  device:acceptance (no app file at $scratch/no-such.apk; build one with sh android/build.sh or set MNET_DEVICE_APK)"
[ ! -e "$scratch/mark/device" ] || fail 'acceptance ran with no app file'

printf '%s\n' "$one" >"$scratch/adb-listing"
verify MNET_VERIFY_ADB="$scratch/bin/adb" MNET_DEVICE_ACCEPTANCE="$scratch/acceptance.sh" ACCEPTANCE_STATUS=9 \
    MNET_DEVICE_APK="$scratch/app.apk" \
    ADB_LISTING="$scratch/adb-listing" MARK="$scratch/mark" sh scripts/verify.sh --only device --device
exits 1
has 'FAIL     device:acceptance (exit 9)'

printf 'Verify summary, exit status, selection and device preconditions passed.\n'
