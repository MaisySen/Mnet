#!/bin/sh
# One entry point for everything that can be verified on this machine.
#
#   sh scripts/verify.sh                 every step this machine can run
#   sh scripts/verify.sh --only GROUPS   steps or groups, comma separated
#   sh scripts/verify.sh --device        also run the attached-phone acceptance
#   sh scripts/verify.sh --list          print the step names and exit
#
# Every step ends as PASS, FAIL or SKIPPED with a reason. A step is SKIPPED
# only because a named tool or condition is absent, or --only left it out;
# a skipped step is reported as not verified, never as passed. Any FAIL, or
# a run in which no step ran, exits non-zero. All steps run even after a
# failure, so one run shows everything that is broken.
#
# This proves what the listed steps prove on this machine. It is not a
# hosted CI run, and without --device it is not a device result. See
# docs/workflow.md.
set -eu
cd "$(dirname "$0")/.."

usage() {
    sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//' >&2
    exit 2
}

DEVICE=0
LIST=0
ONLY=
while [ "$#" -gt 0 ]; do
    case $1 in
        --device) DEVICE=1 ;;
        --list) LIST=1 ;;
        --only)
            [ "$#" -ge 2 ] || usage
            ONLY=$2
            shift
            ;;
        *) usage ;;
    esac
    shift
done

OWN_LOG_DIR=0
if [ -z "${LOG_DIR:-}" ]; then
    LOG_DIR=$(mktemp -d "${TMPDIR:-/tmp}/mnet-verify.XXXXXX")
    OWN_LOG_DIR=1
fi
mkdir -p "$LOG_DIR"
# A run that verifies nothing (--list, a refused selection) keeps no logs.
discard_logs() {
    if [ "$OWN_LOG_DIR" = 1 ]; then rm -rf "$LOG_DIR"; fi
}
RESULTS=$LOG_DIR/results.tsv
SEEN=$LOG_DIR/steps.txt
: >"$RESULTS"
: >"$SEEN"

# selected NAME: true when --only is absent, names the step, or names its
# group (the part before the first colon).
selected() {
    [ -n "$ONLY" ] || return 0
    case ",$ONLY," in
        *",$1,"*|*",${1%%:*},"*) return 0 ;;
    esac
    return 1
}

record() {
    # record STATUS NAME DETAIL
    printf '%s\t%s\t%s\n' "$1" "$2" "$3" >>"$RESULTS"
}

# skip NAME REASON: the step cannot run here. Never counted as passed.
skip() {
    printf '%s\n' "$1" >>"$SEEN"
    [ "$LIST" = 0 ] || return 0
    if selected "$1"; then
        record SKIPPED "$1" "$2"
    else
        record SKIPPED "$1" 'not selected by --only'
    fi
}

# step NAME COMMAND...: run one command; its exit status alone decides.
# COMMAND must be a program, not a shell function: sh ignores set -e inside
# a function that is called where its status is tested.
step() {
    name=$1
    shift
    printf '%s\n' "$name" >>"$SEEN"
    [ "$LIST" = 0 ] || return 0
    if ! selected "$name"; then
        record SKIPPED "$name" 'not selected by --only'
        return 0
    fi
    log=$LOG_DIR/$(printf '%s' "$name" | tr ':/ ' '___').log
    printf 'RUN      %s\n' "$name"
    started=$(date +%s)
    code=0
    "$@" >"$log" 2>&1 || code=$?
    seconds=$(($(date +%s) - started))
    if [ "$code" -eq 0 ]; then
        printf 'PASS     %s (%ss)\n' "$name" "$seconds"
        record PASS "$name" ''
    else
        printf 'FAIL     %s (exit %s, %ss). Last lines of %s:\n' "$name" "$code" "$seconds" "$log"
        tail -n 40 "$log"
        record FAIL "$name" "exit $code"
    fi
}

# needs "TOOL TOOL..." NAME COMMAND...: skip, naming the first missing
# tool, unless every tool is on PATH.
needs() {
    tools=$1
    shift
    for tool in $tools; do
        if ! command -v "$tool" >/dev/null 2>&1; then
            skip "$1" "$tool not found"
            return 0
        fi
    done
    step "$@"
}

# The optional attached-phone acceptance. Another script owns the phone
# steps; this only decides whether it may run, and hands it the app file to
# install: MNET_DEVICE_APK, or the one android/build.sh leaves behind.
device_step() {
    name=device:acceptance
    script=${MNET_DEVICE_ACCEPTANCE:-scripts/samsung-device-acceptance.sh}
    adb=${MNET_VERIFY_ADB:-adb}
    if [ "$LIST" = 1 ] || ! selected "$name"; then
        skip "$name" ''
        return 0
    fi
    if [ "$DEVICE" != 1 ]; then
        skip "$name" 'not requested; pass --device with exactly one phone attached'
        return 0
    fi
    if [ ! -f "$script" ]; then
        skip "$name" "$script is not in this tree"
        return 0
    fi
    if ! command -v "$adb" >/dev/null 2>&1; then
        skip "$name" "$adb not found"
        return 0
    fi
    if ! "$adb" devices >"$LOG_DIR/adb-devices.txt" 2>&1; then
        skip "$name" "$adb devices failed; see $LOG_DIR/adb-devices.txt"
        return 0
    fi
    ready=0
    other=0
    serial=
    while read -r id state rest; do
        case $id in ''|List|'*') continue ;; esac
        if [ "$state" = device ]; then
            ready=$((ready + 1))
            serial=$id
        else
            other=$((other + 1))
        fi
    done <<EOF
$(tr -d '\r' <"$LOG_DIR/adb-devices.txt")
EOF
    if [ "$ready" -ne 1 ]; then
        skip "$name" "need exactly one attached device in state \"device\"; adb shows $ready, and $other in another state"
        return 0
    fi
    apk=${MNET_DEVICE_APK:-android/out/mnet.apk}
    if [ ! -r "$apk" ]; then
        skip "$name" "no app file at $apk; build one with sh android/build.sh or set MNET_DEVICE_APK"
        return 0
    fi
    # MNET_DEVICE_OPTIONS holds the phone script's own options, split on spaces.
    # shellcheck disable=SC2086
    step "$name" env ANDROID_SERIAL="$serial" sh "$script" ${MNET_DEVICE_OPTIONS:-} "$apk"
}

chrome_tool() {
    # The browser proofs use CHROME_BIN when set, else google-chrome.
    printf '%s' "${CHROME_BIN:-google-chrome}"
}

plan() {
    # Seconds: the workflow's own invariants and the gate scripts' self-tests.
    needs python3 workflow:invariants python3 scripts/test-workflows.py
    for file in scripts/test-*.sh; do
        case ${file##*/} in
            test-verify.sh) ;; # the caller of this plan; CI and the guide run it directly
            test-android-framework.sh|test-android-policy.sh) ;; # the android: steps below
            test-ios-source.sh|test-ios-linked-build.sh)
                needs "xcrun xcodebuild" "ios:${file##*/}" sh "$file" ;;
            test-release-build.sh)
                needs "git sha256sum" "selftest:${file##*/}" sh "$file" ;;
            *) step "selftest:${file##*/}" sh "$file" ;;
        esac
    done
    for file in scripts/test-*.py; do
        if [ "$file" = scripts/test-workflows.py ]; then
            continue # workflow:invariants above
        fi
        if grep -q javac "$file"; then
            needs "python3 javac java" "selftest:${file##*/}" python3 "$file"
        else
            needs python3 "selftest:${file##*/}" python3 "$file"
        fi
    done
    for file in scripts/*.test.mjs prototype/*.test.mjs; do
        needs node "node:${file##*/}" node --test "$file"
    done
    needs python3 source:android-viewer-lifecycle python3 scripts/check-android-viewer-lifecycle.py
    needs python3 source:android-vpn-logs python3 scripts/check-android-vpn-logs.py
    needs "python3 go" source:desk-flags python3 scripts/desk-flags-validation.py

    # Built binaries against local fixtures only, with the same commands as
    # the CI go job: the generated systemd unit, and CLI peer-status evidence.
    if [ "$(uname -s)" != Linux ]; then
        skip native:systemd-unit 'needs Linux with systemd-analyze'
    else
        # shellcheck disable=SC2016 # $1 belongs to the inner sh
        needs "go python3 systemd-analyze" native:systemd-unit sh -c '
            set -eu
            go test -race -count=3 ./cmd/mnetd -run "TestLinuxService|TestUnixDaemonState"
            go build -o "$1/mnetd-unit" ./cmd/mnetd
            "$1/mnetd-unit" -state /var/lib/mnet-fixture -service print-unit >"$1/mnetd.service"
            systemd-analyze verify "$1/mnetd.service"
            python3 scripts/check-linux-unit.py "$1/mnetd-unit"
            python3 scripts/check-daemon-ownership.py "$1/mnetd-unit"
        ' sh "$LOG_DIR"
    fi
    # shellcheck disable=SC2016 # $1 belongs to the inner sh
    needs "go python3" native:status-evidence sh -c '
        set -eu
        go build -o "$1/mnet-status-evidence" ./cmd/mnet
        python3 scripts/status-evidence-validation.py "$1/mnet-status-evidence"
    ' sh "$LOG_DIR"

    # Android without a device: plain JVM, then Robolectric simulations.
    needs "javac java" android:jvm-policy sh scripts/test-android-policy.sh
    needs "mvn java python3" android:framework sh scripts/test-android-framework.sh
    needs "mvn java python3" android:framework-vpn sh scripts/test-android-framework.sh vpn
    if [ -z "${ANDROID_HOME:-}" ]; then
        skip android:layout-render 'ANDROID_HOME is not set (needs the Android SDK platform 36 and build-tools 36.0.0)'
    else
        needs "mvn java python3" android:layout-render env MNET_LAYOUT_OUTPUT="$LOG_DIR/layout-pixels" sh scripts/render-android-layouts.sh
    fi

    # Minutes: the Go gates CI repeats, and the repeated race isolation.
    needs "go python3" go:local-gates env LOG_DIR="$LOG_DIR/local-gates" sh scripts/local-gates.sh
    needs go go:trace-race-30x go test -race -count=30 -timeout=3m ./internal/session -run 'TestFrameTraceBoundedMetadataOnly|TestTrace|TestSessionOverTCP'
    needs "go git sha256sum" release:build-matrix env MNET_RELEASE_ALLOW_DIRTY=1 sh scripts/release-build.sh

    # Real Chrome against local fixtures only.
    needs "node $(chrome_tool)" chrome:prototype node prototype/verify.mjs
    needs "node go $(chrome_tool)" chrome:dashboard node scripts/dashboard-validation.mjs
    needs "node go $(chrome_tool)" chrome:account env MNET_ACCOUNT_BROWSER=1 go test -race -count=1 -timeout=2m ./internal/control -run '^TestAccountRealChrome$'

    # A disposable X display. The attended and Shared Desk matrices that
    # also need zenity and xdotool run only in the hosted session job.
    if [ "$(uname -s)" != Linux ]; then
        skip x11:session 'needs Linux with X11'
    else
        needs "go python3 curl jq Xvfb xsetroot" x11:session sh scripts/session-validation.sh
    fi

    device_step
}

run_plan() {
    if [ -n "${MNET_VERIFY_PLAN:-}" ]; then
        # Self-test hook: scripts/test-verify.sh supplies a plan of fake steps.
        # shellcheck disable=SC1090
        . "$MNET_VERIFY_PLAN"
    else
        plan
    fi
}

if [ "$LIST" = 1 ]; then
    run_plan
    cat "$SEEN"
    discard_logs
    exit 0
fi

# A misspelled --only name must not look like a clean, smaller run. Name
# the steps first without running any, and refuse an unknown selection.
if [ -n "$ONLY" ]; then
    LIST=1
    run_plan
    LIST=0
    unknown=
    old_ifs=$IFS
    IFS=,
    for wanted in $ONLY; do
        found=0
        while read -r known; do
            if [ "$known" = "$wanted" ] || [ "${known%%:*}" = "$wanted" ]; then found=1; fi
        done <"$SEEN"
        [ "$found" = 1 ] || unknown="$unknown $wanted"
    done
    IFS=$old_ifs
    if [ -n "$unknown" ]; then
        printf 'unknown --only name:%s. Names: sh scripts/verify.sh --list\n' "$unknown" >&2
        discard_logs
        exit 2
    fi
    : >"$SEEN"
fi
run_plan

passed=0
failed=0
skipped=0
printf '\nVERIFY SUMMARY (logs: %s)\n' "$LOG_DIR"
while IFS='	' read -r state name detail; do
    case $state in
        PASS)
            passed=$((passed + 1))
            printf 'PASS     %s\n' "$name"
            ;;
        FAIL)
            failed=$((failed + 1))
            printf 'FAIL     %s (%s)\n' "$name" "$detail"
            ;;
        SKIPPED)
            skipped=$((skipped + 1))
            printf 'SKIPPED  %s (%s)\n' "$name" "$detail"
            ;;
    esac
done <"$RESULTS"
printf '%s passed, %s failed, %s skipped\n' "$passed" "$failed" "$skipped"

if [ "$failed" -gt 0 ]; then
    printf 'RESULT: FAIL\n'
    exit 1
fi
if [ "$passed" -eq 0 ]; then
    printf 'RESULT: FAIL (no step ran)\n'
    exit 1
fi
if [ "$skipped" -eq 1 ]; then
    printf 'RESULT: INCOMPLETE (no failure; 1 skipped step was not verified)\n'
elif [ "$skipped" -gt 1 ]; then
    printf 'RESULT: INCOMPLETE (no failure; %s skipped steps were not verified)\n' "$skipped"
else
    printf 'RESULT: PASS\n'
fi
