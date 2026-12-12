#!/bin/sh
# Self-test of the safety envelope of scripts/public-validation.sh. Fake go,
# ssh, curl, jq and sleep stand in for the real tools, and the "binaries" the
# fake go builds only record how they were started. Nothing is compiled, no
# port is opened and no tunnel or network is used, so this proves the
# envelope only, never that the public validation itself works.
set -eu
cd "$(dirname "$0")/.."

target=scripts/public-validation.sh
scratch=$(mktemp -d "${TMPDIR:-/tmp}/mnet-public-validation-test.XXXXXX")
real_sleep=$(command -v sleep)
bystander=

stop_recorded() {
    [ -f "$scratch/fake/pids" ] || return 0
    while read -r pid; do
        kill "$pid" 2>/dev/null || :
    done <"$scratch/fake/pids"
}
finish() {
    stop_recorded
    [ -z "$bystander" ] || kill "$bystander" 2>/dev/null || :
    rm -rf "$scratch"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

fail() {
    printf 'test-public-validation: %s\n' "$*" >&2
    for stream in out err; do
        [ -f "$scratch/$stream" ] || continue
        printf -- '--- %s\n' "$stream" >&2
        cat "$scratch/$stream" >&2
    done
    if [ -f "$scratch/fake/calls" ]; then
        printf -- '--- tool calls\n' >&2
        cat "$scratch/fake/calls" >&2
    fi
    exit 1
}

# --- Static properties of the script.
sh -n "$target" || fail 'the script is not valid POSIX shell syntax'
sh -n "$0" || fail 'this self-test is not valid POSIX shell syntax'
if command -v shellcheck >/dev/null 2>&1; then
    shellcheck -s sh "$target" "$0" || fail 'shellcheck reported problems'
fi
[ "$(head -n 1 "$target")" = '#!/bin/sh' ] || fail 'the script does not declare /bin/sh'
grep -q -x 'set -eu' "$target" || fail 'the script does not run under set -eu'
if grep -q 'valpass' "$target"; then fail 'the fixed admin password is still in the script'; fi
if grep -q -e '-admin-password' "$target"; then fail 'the admin password is passed on a command line'; fi
if grep -q '"password":"[A-Za-z0-9]' "$target"; then fail 'a literal password is written into the script'; fi
if grep -q '/tmp/pubval' "$target"; then fail 'the script still uses the fixed /tmp/pubval directory'; fi
grep -q 'mktemp -d' "$target" || fail 'the script does not create a private mktemp directory'
if grep -q 'StrictHostKeyChecking=no' "$target"; then fail 'the script accepts any tunnel host key'; fi
grep -q 'a\.pinggy\.io' "$target" || fail 'the script no longer uses the tunnel service this test describes'
if sed -n '1,/^set -eu$/p' "$target" | grep -q -i 'localhost\.run'; then fail 'the header names a tunnel service the script does not use'; fi
sed -n '1,/^set -eu$/p' "$target" | grep -q -i 'pinggy' || fail 'the header does not name the tunnel service the script uses'

# --- Fake tools. Each records its command line; the long-lived ones record
# their process id so the test can tell whether the script stopped them.
mkdir "$scratch/bin" "$scratch/fake" "$scratch/tmp"
fake() {
    cat >"$scratch/bin/$1"
    chmod +x "$scratch/bin/$1"
}
fake go <<'FAKE'
#!/bin/sh
printf 'go %s\n' "$*" >>"$FAKE/calls"
[ "$1" = build ] && [ "$2" = -o ] || exit 2
case $4 in
    ./cmd/mnet-control) cp "$FAKE/../bin/fake-control" "$3" ;;
    ./cmd/mnetd) cp "$FAKE/../bin/fake-mnetd" "$3" ;;
    *) exit 2 ;;
esac
chmod +x "$3"
FAKE
fake fake-control <<'FAKE'
#!/bin/sh
printf 'mnet-control %s\n' "$*" >>"$FAKE/calls"
printf '%s\n' "$$" >>"$FAKE/pids"
printf '%s' "${MNET_ADMIN_PASSWORD-}" >"$FAKE/password"
exec "$REAL_SLEEP" 300
FAKE
fake fake-mnetd <<'FAKE'
#!/bin/sh
printf 'mnetd %s\n' "$*" >>"$FAKE/calls"
printf '%s\n' "$$" >>"$FAKE/pids"
[ -z "${MNET_ADMIN_PASSWORD-}" ] || printf 'mnetd\n' >>"$FAKE/inherited-password"
if [ "${FAKE_MNETD-pass}" = pass ]; then echo 'self-test: PASS'; fi
exec "$REAL_SLEEP" 300
FAKE
fake ssh <<'FAKE'
#!/bin/sh
printf 'ssh %s\n' "$*" >>"$FAKE/calls"
[ -z "${MNET_ADMIN_PASSWORD-}" ] || printf 'ssh\n' >>"$FAKE/inherited-password"
if [ "${FAKE_SSH-ok}" != ok ]; then
    echo 'No ED25519 host key is known for [a.pinggy.io]:443 and you have requested strict checking.' >&2
    exit 255
fi
printf '%s\n' "$$" >>"$FAKE/pids"
echo 'You are not authenticated. Tunnel: https://fake-12-34.a.free.pinggy.net'
exec "$REAL_SLEEP" 300
FAKE
fake curl <<'FAKE'
#!/bin/sh
printf 'curl %s\n' "$*" >>"$FAKE/calls"
url='' body=''
while [ $# -gt 0 ]; do
    case $1 in
        -d|--data|--data-binary) body=$2; shift ;;
        http://*|https://*) url=$1 ;;
    esac
    shift
done
case $url in
    */admin/api/login)
        case $body in
            @*) ;;
            *) echo 'fake curl: the login body was on the command line' >&2; exit 22 ;;
        esac
        [ "$(cat "${body#@}")" = "{\"password\":\"$(cat "$FAKE/password")\"}" ] || exit 22 ;;
    */admin/api/networks)
        if [ -n "${FAKE_NETWORK_REPLY-}" ]; then printf '%s' "$FAKE_NETWORK_REPLY"; else printf '{"id":"net-0a1b2c","name":"pubval"}'; fi ;;
    */admin/api/authkeys)
        if [ -n "${FAKE_KEY_REPLY-}" ]; then printf '%s' "$FAKE_KEY_REPLY"; else printf '{"id":"key-0a1b2c","key":"mnet_FAKE-auth_key"}'; fi ;;
    *) exit 22 ;;
esac
FAKE
fake jq <<'FAKE'
#!/bin/sh
printf 'jq %s\n' "$*" >>"$FAKE/calls"
[ "${FAKE_JQ-ok}" = ok ] || exit 2
field=''
while [ $# -gt 0 ]; do
    case $1 in
        -n) field=compose ;;
        --arg) id=$3; shift 2 ;;
        .id*) field=id ;;
        .key*) field=key ;;
    esac
    shift
done
case $field in
    compose) printf '{"network_id":"%s","reusable":true}\n' "$id" ;;
    id|key) sed -n "s/.*\"$field\":\"\\([^\"]*\\)\".*/\\1/p" ;;
    *) exit 2 ;;
esac
FAKE
# The script waits with sleep; the fake keeps those waits short.
fake sleep <<'FAKE'
#!/bin/sh
exec "$REAL_SLEEP" "${FAKE_SLEEP-0.1}"
FAKE

"$real_sleep" 300 &
bystander=$!

# A background command of a non-interactive shell starts with SIGINT ignored,
# and an ignored signal cannot be trapped. Start the script with the default
# disposition instead, which is what a terminal gives it. launch replaces the
# calling (sub)shell, so that shell's process id is the script's.
launch() {
    exec env PATH="$scratch/bin:$PATH" FAKE="$scratch/fake" REAL_SLEEP="$real_sleep" TMPDIR="$scratch/tmp" "$@" \
        python3 -c 'import os, signal, sys; signal.signal(signal.SIGINT, signal.SIG_DFL); os.execvp(sys.argv[1], sys.argv[1:])' sh "$target"
}
run() {
    status=0
    stop_recorded
    rm -rf "$scratch/fake" && mkdir "$scratch/fake"
    (launch "$@") >"$scratch/out" 2>"$scratch/err" || status=$?
}
exits() { [ "$status" -eq "$1" ] || fail "exit status $status, want $1"; }
says() { grep -q -e "$1" "$scratch/out" "$scratch/err" || fail "missing output: $1"; }
silent_on() { if grep -q -e "$1" "$scratch/out" "$scratch/err"; then fail "unexpected output: $1"; fi; }
called() { grep -q -e "$1" "$scratch/fake/calls" || fail "expected tool call not made: $1"; }
started() {
    count=0
    [ ! -f "$scratch/fake/pids" ] || count=$(wc -l <"$scratch/fake/pids")
    [ "$count" -eq "$1" ] || fail "$count long-lived processes were started, want $1"
}
cleaned_up() {
    if [ -f "$scratch/fake/pids" ]; then
        while read -r pid; do
            if kill -0 "$pid" 2>/dev/null; then fail "process $pid started by the script is still running"; fi
        done <"$scratch/fake/pids"
    fi
    [ -z "$(ls -A "$scratch/tmp")" ] || fail "the private directory was left behind: $(ls -A "$scratch/tmp")"
    kill -0 "$bystander" 2>/dev/null || fail 'a process the script did not start was stopped'
}
secret_kept() {
    password=$(cat "$scratch/fake/password")
    case $password in
        ''|*[!0-9a-f]*) fail 'the admin password is not random hex' ;;
    esac
    [ "${#password}" -ge 32 ] || fail "the admin password has only ${#password} characters"
    if grep -q -F -e "$password" "$scratch/out" "$scratch/err"; then fail 'the admin password was printed'; fi
    if grep -q -F -e "$password" "$scratch/fake/calls"; then fail 'the admin password was on a command line'; fi
    [ ! -f "$scratch/fake/inherited-password" ] || fail "the admin password was passed on to: $(cat "$scratch/fake/inherited-password")"
}

# --- 1. Without the explicit opt-in nothing runs at all.
for setting in '' MNET_PUBLIC_VALIDATION= MNET_PUBLIC_VALIDATION=0 MNET_PUBLIC_VALIDATION=yes; do
    run ${setting:+"$setting"}
    exits 2
    says 'MNET_PUBLIC_VALIDATION=1'
    says 'public'
    [ ! -f "$scratch/fake/calls" ] || fail "a tool ran without the opt-in ($setting)"
    cleaned_up
done

# --- 2. A complete run: passes, hides the password, leaves nothing behind.
run MNET_PUBLIC_VALIDATION=1
exits 0
says '^PUBLIC_VALIDATION_PASS$'
started 4
secret_kept
cleaned_up
called '^ssh .*StrictHostKeyChecking=yes.* a\.pinggy\.io$'
called '^mnetd .*-server https://fake-12-34\.a\.free\.pinggy\.net -network pubval -name val-a '
called '^mnetd .*-server https://fake-12-34\.a\.free\.pinggy\.net -network pubval -name val-b '
called '^curl .*https://fake-12-34\.a\.free\.pinggy\.net/admin/api/authkeys.*"network_id":"net-0a1b2c"'
silent_on 'mnet_FAKE-auth_key'
first=$(cat "$scratch/fake/password")

run MNET_PUBLIC_VALIDATION=1
exits 0
[ "$(cat "$scratch/fake/password")" != "$first" ] || fail 'two runs used the same admin password'

# --- 3. The daemons never pass: the result is a failure, with cleanup.
# (The fake sleep makes the two-minute wait take seconds.)
run MNET_PUBLIC_VALIDATION=1 FAKE_MNETD=hang
exits 1
says '^PUBLIC_VALIDATION_FAIL$'
silent_on 'PUBLIC_VALIDATION_PASS'
started 4
secret_kept
cleaned_up

# --- 4. Ctrl-C and termination stop every process the script started. Slower
# fake waits keep the script waiting for its daemons while the signal arrives.
for signal in INT TERM; do
    stop_recorded
    rm -rf "$scratch/fake" && mkdir "$scratch/fake"
    (launch MNET_PUBLIC_VALIDATION=1 FAKE_MNETD=hang FAKE_SLEEP=0.5) >"$scratch/out" 2>"$scratch/err" &
    script=$!
    tries=0
    until [ -f "$scratch/fake/pids" ] && [ "$(wc -l <"$scratch/fake/pids")" -eq 4 ]; do
        tries=$((tries + 1))
        [ "$tries" -lt 200 ] || fail "the script did not start its four processes before SIG$signal"
        "$real_sleep" 0.05
    done
    kill -s "$signal" "$script"
    status=0
    wait "$script" || status=$?
    case $signal in
        INT) exits 130 ;;
        TERM) exits 143 ;;
    esac
    silent_on 'PUBLIC_VALIDATION_PASS'
    secret_kept
    cleaned_up
done

# --- 5. Replies that carry no id or key stop the run instead of going on
# with an empty or literal "null" value.
run MNET_PUBLIC_VALIDATION=1 FAKE_NETWORK_REPLY='{"error":"name already in use"}'
exits 1
says 'network'
started 2
cleaned_up
if grep -q '/admin/api/authkeys' "$scratch/fake/calls"; then fail 'an auth key was requested without a network id'; fi

run MNET_PUBLIC_VALIDATION=1 FAKE_NETWORK_REPLY='{"id":"net 1; rm"}'
exits 1
started 2
cleaned_up

run MNET_PUBLIC_VALIDATION=1 FAKE_KEY_REPLY='{"error":"network not found"}'
exits 1
says 'auth key'
started 2
cleaned_up
if grep -q '^mnetd ' "$scratch/fake/calls"; then fail 'a daemon was started without an auth key'; fi

run MNET_PUBLIC_VALIDATION=1 FAKE_JQ=broken
exits 1
started 2
cleaned_up

# --- 6. A tunnel that does not come up stops the run and the control plane.
run MNET_PUBLIC_VALIDATION=1 FAKE_SSH=refused
exits 1
says 'known_hosts'
started 1
secret_kept
cleaned_up

echo 'test-public-validation: PASS (envelope only: fake tools, no tunnel, no network)'
