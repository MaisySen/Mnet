#!/bin/sh
# Manual public validation. It is not part of any gate and CI never runs it.
#
# What it does: builds mnet-control and mnetd, starts a temporary control
# plane on 127.0.0.1:18080, publishes it through a free pinggy.io tunnel
# (ssh -p 443 -R0:127.0.0.1:18080 a.pinggy.io), then has two mnetd processes
# with in-memory TUNs join over the public https URL and exchange WireGuard
# traffic both ways.
#
# What that exposes: while it runs, the admin sign-in and the node API of
# that temporary control plane are reachable by anyone on the internet who
# learns the tunnel URL, and all of its traffic, including the admin
# sign-in, passes through the tunnel provider, which terminates TLS. Use it
# only from a machine and network where that is acceptable.
#
# The envelope around it (checked by scripts/test-public-validation.sh):
#   - it refuses to run unless MNET_PUBLIC_VALIDATION=1 is set;
#   - the admin password is random for each run, is never printed and is
#     never put on a command line;
#   - all files live in a private mktemp directory that is removed on exit;
#   - on exit, Ctrl-C or termination it stops the processes it started, and
#     only those;
#   - the tunnel host key must already be in your known_hosts. It never
#     accepts an unknown or changed host key by itself.
# The auth key of the throwaway network is passed to mnetd on its command
# line, where other local users can read it until the run ends.
set -eu

me='public-validation'
port=18080
tunnel_host=a.pinggy.io

if [ "${MNET_PUBLIC_VALIDATION-}" != 1 ]; then
    cat >&2 <<EOF
$me: refusing to run.

This script publishes a temporary Mnet control plane on the public internet
through a third-party tunnel ($tunnel_host). While it runs, anyone who learns
the tunnel URL can reach its admin sign-in and node API, and the tunnel
provider can read its traffic. It is a manual experiment, not a gate.

Set MNET_PUBLIC_VALIDATION=1 to confirm that this is what you want:

    MNET_PUBLIC_VALIDATION=1 sh scripts/public-validation.sh
EOF
    exit 2
fi

for tool in go ssh curl jq mktemp od tr sed grep; do
    command -v "$tool" >/dev/null 2>&1 || {
        printf '%s: %s is required and was not found\n' "$me" "$tool" >&2
        exit 2
    }
done

cd "$(dirname "$0")/.."
umask 077

work=''
started=''
password=''
key=''

# Stops the processes this run started, and only those, then removes the
# private directory. Runs on every exit, including Ctrl-C and termination.
cleanup() {
    status=$?
    trap - EXIT
    trap '' HUP INT TERM
    for pid in $started; do
        kill "$pid" 2>/dev/null || :
    done
    waited=0
    while [ "$waited" -lt 5 ]; do
        alive=''
        for pid in $started; do
            if kill -0 "$pid" 2>/dev/null; then alive=1; fi
        done
        [ -n "$alive" ] || break
        sleep 1
        waited=$((waited + 1))
    done
    for pid in $started; do
        kill -s KILL "$pid" 2>/dev/null || :
    done
    if [ -n "$work" ]; then rm -rf "$work"; fi
    exit "$status"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

# Shows the end of a log without the admin password or the auth key.
show_log() {
    [ -f "$work/$1" ] || return 0
    printf -- '--- %s\n' "$1"
    if [ -n "$key" ]; then
        tail -n "${2:-20}" "$work/$1" | sed -e "s/$password/[admin password]/g" -e "s/$key/[auth key]/g"
    else
        tail -n "${2:-20}" "$work/$1" | sed -e "s/$password/[admin password]/g"
    fi
}
die() {
    printf '%s: %s\n' "$me" "$*" >&2
    exit 1
}
running() { kill -0 "$1" 2>/dev/null; }

work=$(mktemp -d "${TMPDIR:-/tmp}/mnet-public-validation.XXXXXX")
mkdir "$work/a" "$work/b"
: >"$work/tunnel.log"
: >"$work/a.log"
: >"$work/b.log"

password=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
case $password in
    *[!0-9a-f]*) die 'could not generate a random admin password' ;;
esac
[ "${#password}" -eq 48 ] || die 'could not generate a random admin password'
# printf is a shell builtin: the password is in no process's arguments.
printf '{"password":"%s"}' "$password" >"$work/login.json"

go build -o "$work/mnet-control" ./cmd/mnet-control
go build -o "$work/mnetd" ./cmd/mnetd

MNET_ADMIN_PASSWORD=$password "$work/mnet-control" -listen "127.0.0.1:$port" -data "$work/control.json" -base-url "http://127.0.0.1:$port" >"$work/control.log" 2>&1 &
control=$!
started="$started $control"

login() {
    curl -sf --max-time 10 "$1/admin/api/login" -X POST -H 'Content-Type: application/json' --data-binary "@$work/login.json" -c "$work/cookies.txt" -o /dev/null
}

tries=0
until login "http://127.0.0.1:$port"; do
    if ! running "$control"; then
        show_log control.log
        die "mnet-control stopped during startup; is 127.0.0.1:$port already in use?"
    fi
    tries=$((tries + 1))
    if [ "$tries" -ge 10 ]; then
        show_log control.log
        die 'could not sign in to the local control plane'
    fi
    sleep 1
done
echo 'control up locally'

# Public tunnel. The host key is checked against known_hosts.
ssh -o StrictHostKeyChecking=yes -o ExitOnForwardFailure=yes -p 443 "-R0:127.0.0.1:$port" "$tunnel_host" >"$work/tunnel.log" 2>&1 &
tunnel=$!
started="$started $tunnel"

public=''
tries=0
while [ "$tries" -lt 25 ]; do
    public=$(grep -E -o 'https://[a-z0-9.-]*(free\.pinggy\.net|run\.pinggy-free\.link)' "$work/tunnel.log" | head -n 1) || :
    [ -z "$public" ] || break
    running "$tunnel" || break
    tries=$((tries + 1))
    sleep 1
done
if [ -z "$public" ]; then
    show_log tunnel.log
    die "the tunnel did not come up. If ssh reports an unknown host key, connect once by hand (ssh -p 443 $tunnel_host), compare the fingerprint with the one the provider publishes, and accept it into known_hosts; this script never accepts a host key by itself."
fi
echo "public URL: $public"
login "$public" || die 'could not sign in over the public URL'
echo 'control reachable over public URL'

# Network and reusable auth key through the public URL. Every reply is
# checked: a missing or malformed value stops the run.
reply=$(curl -sf --max-time 10 -b "$work/cookies.txt" "$public/admin/api/networks" -X POST -H 'Content-Type: application/json' -d '{"name":"pubval"}') || die 'the network could not be created'
network=$(printf '%s' "$reply" | jq -r '.id // empty') || die 'the network reply could not be read'
case $network in
    ''|*[!A-Za-z0-9_-]*) die 'the network reply carried no usable network id' ;;
esac
request=$(jq -n --arg id "$network" '{network_id: $id, reusable: true}') || die 'the auth key request could not be built'
reply=$(curl -sf --max-time 10 -b "$work/cookies.txt" "$public/admin/api/authkeys" -X POST -H 'Content-Type: application/json' -d "$request") || die 'the auth key could not be created'
key=$(printf '%s' "$reply" | jq -r '.key // empty') || die 'the auth key reply could not be read'
case $key in
    ''|*[!A-Za-z0-9_-]*) key=''; die 'the auth key reply carried no usable auth key' ;;
esac
echo "network $network, auth key created"

# Two real daemons join over the public URL. The first node gets
# 100.64.0.1, the second 100.64.0.2.
"$work/mnetd" -state "$work/a" -fake-tun -self-test 100.64.0.2 -server "$public" -network pubval -name val-a -auth-key "$key" >"$work/a.log" 2>&1 &
started="$started $!"
sleep 2
"$work/mnetd" -state "$work/b" -fake-tun -self-test 100.64.0.1 -server "$public" -network pubval -name val-b -auth-key "$key" >"$work/b.log" 2>&1 &
started="$started $!"

passed() { grep -q 'self-test: PASS' "$work/a.log" && grep -q 'self-test: PASS' "$work/b.log"; }
tries=0
until passed; do
    tries=$((tries + 1))
    [ "$tries" -lt 24 ] || break
    sleep 5
done
show_log a.log 3
show_log b.log 3
if passed; then
    echo PUBLIC_VALIDATION_PASS
else
    echo PUBLIC_VALIDATION_FAIL
    exit 1
fi
