#!/bin/sh
# Physical Samsung acceptance pass for an Mnet debug APK, over adb only.
#
#   sh scripts/samsung-device-acceptance.sh [options] /path/to/mnet-debug.apk
#
# What it does to the phone, and nothing else:
#   - installs the given APK, launches au.fintex.mnet, taps inside Mnet's own
#     windows, and uninstalls it again (unless --keep-installed);
#   - for two steps, temporarily changes the rotation lock/rotation and the
#     system font scale, and restores the previous values even when interrupted
#     (--no-settings-changes skips both steps);
#   - everything else is read-only (getprop, settings get, wm, dumpsys, logcat -d).
# It never uses root, never clears data or logs, never grants permissions and
# never taps a system dialog. It never asks for, reads, prints or stores
# enrollment details: screenshots and UI dumps are taken only on the freshly
# installed app, before the operator enters anything, and password-field text
# is redacted from every stored dump as a second guard. The one link it opens
# is a fixed dummy that is nobody's invite, and it answers Mnet's question
# about that link with Not now. It never taps Join.
#
# Every step prints PASS, FAIL or NOT-RUN. NOT-RUN steps are not evidence.
# WARN is an observation about the phone that can explain a later problem. It
# is not a failure of the build.
# Exit status: 0 no step failed, 1 a step failed, 2 the run was refused.
set -u

PACKAGE=au.fintex.mnet
ACTIVITY=au.fintex.mnet/.MainActivity
# Text that is not an invite, and a link that is nobody's invite: its host
# cannot exist and a label stands where a key would be.
DUMMY_TEXT=not-an-invite-link
DUMMY_LINK='mnet://invite?s=https%3A%2F%2Facceptance.invalid&n=acceptance&k=mnet_acceptance-dummy-not-a-key'
ADB=${ADB:-adb}
POLL=${MNET_ACCEPTANCE_POLL_SECONDS:-3}
SETTLE=${MNET_ACCEPTANCE_SETTLE_SECONDS:-2}
STEPS="preflight-single-device preflight-samsung device-info install launch-home screen-home screen-setup-form screen-privacy-dialog screen-hosting hosting-start-without-network rotation-landscape font-scale-1.3 screen-invite-field screen-invite-refused screen-invite-link vpn-foreground-service vpn-notification hosting-notification-stop viewing-request-notification standby-bucket no-crash-or-anr uninstall"

any_device=0
replace_existing=0
keep_installed=0
settings_changes=1
vpn_wait=180
hosting_wait=120
output=
apk=

usage() {
    cat <<'EOF'
usage: sh scripts/samsung-device-acceptance.sh [options] /path/to/mnet-debug.apk
  --any-device           accept a non-Samsung device (the result is then not Samsung evidence)
  --output DIR           evidence directory (default ./samsung-acceptance-<time>)
  --replace-existing     uninstall an installed au.fintex.mnet first; this erases its saved identity
  --keep-installed       leave the APK installed at the end
  --no-settings-changes  skip the rotation and font-scale steps
  --vpn-wait SECONDS     how long to wait for you to connect on the phone (default 180, 0 skips)
  --hosting-wait SECONDS how long to wait for you to start screen sharing on the phone (default 120, 0 skips)
Set ADB to choose the adb executable. Exactly one device must be attached.
EOF
}

refuse() {
    printf 'REFUSED: %s\n' "$1" >&2
    exit 2
}

while [ $# -gt 0 ]; do
    case "$1" in
        --any-device) any_device=1 ;;
        --replace-existing) replace_existing=1 ;;
        --keep-installed) keep_installed=1 ;;
        --no-settings-changes) settings_changes=0 ;;
        --output) [ $# -ge 2 ] || refuse '--output needs a directory'; output=$2; shift ;;
        --vpn-wait) [ $# -ge 2 ] || refuse '--vpn-wait needs seconds'; vpn_wait=$2; shift ;;
        --hosting-wait) [ $# -ge 2 ] || refuse '--hosting-wait needs seconds'; hosting_wait=$2; shift ;;
        -h|--help) usage; exit 0 ;;
        -*) usage >&2; refuse "unknown option $1" ;;
        *) [ -z "$apk" ] || refuse 'give exactly one APK path'; apk=$1 ;;
    esac
    shift
done
case "$vpn_wait" in ''|*[!0-9]*) refuse '--vpn-wait needs whole seconds' ;; esac
case "$hosting_wait" in ''|*[!0-9]*) refuse '--hosting-wait needs whole seconds' ;; esac
if [ -z "$apk" ]; then usage >&2; refuse 'no APK path given'; fi
if [ ! -f "$apk" ] || [ ! -r "$apk" ]; then refuse "APK is not a readable file: $apk"; fi

# Preflight: adb, exactly one authorised device, Samsung unless overridden.
"$ADB" version >/dev/null 2>&1 || refuse "adb is not available (tried: $ADB). Install Android platform-tools or set ADB."
attached=$("$ADB" devices 2>/dev/null | tr -d '\r' | sed '1d' | grep -v '^[[:space:]]*$' | grep -v '^\*')
count=$(printf '%s\n' "$attached" | grep -c .)
[ "$count" -ne 0 ] || refuse 'no device attached. Connect the phone by USB and allow USB debugging.'
[ "$count" -eq 1 ] || refuse "more than one device attached ($count). Disconnect the others, emulators included."
SERIAL=$(printf '%s\n' "$attached" | sed 's/[[:space:]].*//')
kind=$(printf '%s\n' "$attached" | sed 's/^[^[:space:]]*[[:space:]]*//;s/[[:space:]].*//')
[ "$kind" = device ] || refuse "the attached device is $kind. Unlock the phone and accept its USB debugging prompt."

a() { "$ADB" -s "$SERIAL" "$@" </dev/null; }
prop() { a shell getprop "$1" 2>/dev/null | tr -d '\r'; }

manufacturer=$(prop ro.product.manufacturer)
samsung=0
case "$(printf '%s' "$manufacturer" | tr '[:upper:]' '[:lower:]')" in samsung) samsung=1 ;; esac
if [ "$samsung" -eq 0 ] && [ "$any_device" -eq 0 ]; then
    refuse "this is not a Samsung device (manufacturer: ${manufacturer:-unknown}). Pass --any-device to run anyway."
fi
installed_before=$(a shell pm list packages 2>/dev/null | tr -d '\r')
already=0
printf '%s\n' "$installed_before" | grep -qx "package:$PACKAGE" && already=1
if [ "$already" -eq 1 ] && [ "$replace_existing" -eq 0 ]; then
    refuse "$PACKAGE is already installed. This run would replace and then remove it, with its saved identity. Uninstall it yourself, or pass --replace-existing if that copy is disposable."
fi

[ -n "$output" ] || output=./samsung-acceptance-$(date +%Y%m%d-%H%M%S)
mkdir -p "$output" || refuse "cannot create $output"
PRIVATE=$(mktemp -d "${TMPDIR:-/tmp}/mnet-samsung-acceptance.XXXXXX") || refuse 'cannot create a private work directory'
RESULTS=$output/results.txt
: > "$RESULTS"
DUMP=$PRIVATE/window.xml

failed=0
installed_by_run=0
restore_rotation=0
restore_font=0
old_accelerometer=
old_user_rotation=
old_font=

record() { # status step detail
    printf '%-7s %-30s %s\n' "$1" "$2" "$3"
    printf '%-7s %-30s %s\n' "$1" "$2" "$3" >> "$RESULTS"
    [ "$1" != FAIL ] || failed=1
}
reached() { grep -q "^[A-Z-]* *$1 " "$RESULTS"; }
pause() { [ "$1" = 0 ] || sleep "$1"; }

# True once the named Mnet service is running in the foreground, or false after
# the given number of seconds. Reads the service list only.
await_foreground() { # service seconds
    deadline=$(($(date +%s) + $2))
    while [ "$(date +%s)" -le "$deadline" ]; do
        if a shell dumpsys activity services "$PACKAGE" 2>/dev/null | tr -d '\r' \
            | awk -v service="/.$1" '/ServiceRecord\{/ { ours = index($0, service) > 0 } ours && /isForeground=true/ { found = 1 } END { exit !found }'; then
            return 0
        fi
        pause "$POLL"
    done
    return 1
}

# True while Android lists Mnet's VPN service at all, foreground or not.
vpn_listed() { a shell dumpsys activity services "$PACKAGE" 2>/dev/null | tr -d '\r' | grep -q '/\.MnetVpnService'; }

restore_settings() {
    if [ "$restore_rotation" -eq 1 ]; then
        a shell settings put system user_rotation "$old_user_rotation" >/dev/null 2>&1
        a shell settings put system accelerometer_rotation "$old_accelerometer" >/dev/null 2>&1
        restore_rotation=0
    fi
    if [ "$restore_font" -eq 1 ]; then
        a shell settings put system font_scale "$old_font" >/dev/null 2>&1
        restore_font=0
    fi
}
# shellcheck disable=SC2329,SC2317  # runs from the EXIT trap
cleanup() {
    restore_settings
    if [ "$installed_by_run" -eq 1 ] && [ "$keep_installed" -eq 0 ]; then
        a uninstall "$PACKAGE" >/dev/null 2>&1
        installed_by_run=0
    fi
    rm -rf "$PRIVATE"
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP

# UI helpers. A stored dump never contains password-field text.
refresh() {
    a exec-out uiautomator dump /dev/tty 2>/dev/null | tr -d '\r\n' | sed 's/UI hierchary dumped to:.*//' > "$PRIVATE/raw.xml"
    if ! grep -q '<hierarchy' "$PRIVATE/raw.xml"; then
        # Some builds cannot dump to a terminal. Use a shell-owned temporary file and remove it.
        a shell uiautomator dump /data/local/tmp/mnet-acceptance-window.xml >/dev/null 2>&1
        a shell cat /data/local/tmp/mnet-acceptance-window.xml 2>/dev/null | tr -d '\r\n' > "$PRIVATE/raw.xml"
        a shell rm -f /data/local/tmp/mnet-acceptance-window.xml >/dev/null 2>&1
    fi
    tr '>' '\n' < "$PRIVATE/raw.xml" \
        | sed -e '/password="true"/s/ text="[^"]*"/ text="[redacted]"/' -e '/:id\/auth_key"/s/ text="[^"]*"/ text="[redacted]"/' \
        | tr '\n' '>' > "$DUMP"
    rm -f "$PRIVATE/raw.xml"
    grep -q '<hierarchy' "$DUMP"
}
front_package() { tr '>' '\n' < "$DUMP" | sed -n 's/.*<node .* package="\([^"]*\)".*/\1/p' | sed -n '1p'; }
ours() { [ "$(front_package)" = "$PACKAGE" ]; }
bounds_of() { # fixed text that identifies one Mnet node; prints "left top right bottom"
    tr '>' '\n' < "$DUMP" | grep -F -- "$1" | grep -F "package=\"$PACKAGE\"" | sed -n '1p' \
        | sed -n 's/.*bounds="\[\([0-9]*\),\([0-9]*\)\]\[\([0-9]*\),\([0-9]*\)\]".*/\1 \2 \3 \4/p'
}
shown() { tr '>' '\n' < "$DUMP" | grep -qF -- "$1"; }
# The window in front: the first node with an area, as "left top right bottom". It need not
# start at 0,0: sideways, a phone starts it beside its camera cutout, and then the only node
# at 0,0 can be an empty navigation bar background.
window_bounds() {
    tr '>' '\n' < "$DUMP" | sed -n 's/.*<node .*bounds="\[\([0-9]*\),\([0-9]*\)\]\[\([0-9]*\),\([0-9]*\)\]".*/\1 \2 \3 \4/p' \
        | awk '$3 > $1 && $4 > $2 { print; exit }'
}
# Input is sent only while a Mnet window is in front, and only inside it.
swipe() { # up|down
    ours || return 1
    box=$(window_bounds)
    [ -n "$box" ] || return 1
    # shellcheck disable=SC2086
    set -- "$1" $box
    x=$((($2 + $4) / 2))
    high=$(($3 + ($5 - $3) / 4))
    low=$(($3 + ($5 - $3) * 3 / 4))
    if [ "$1" = up ]; then
        a shell input swipe "$x" "$low" "$x" "$high" 300 >/dev/null 2>&1
    else
        a shell input swipe "$x" "$high" "$x" "$low" 300 >/dev/null 2>&1
    fi
    pause "$SETTLE"
}
find_node() { # scroll Mnet's page until the node is on screen
    refresh && ours || return 1
    [ -z "$(bounds_of "$1")" ] || return 0
    for _ in 1 2 3; do swipe down || return 1; refresh && ours || return 1; done
    for _ in 1 2 3 4 5 6; do
        [ -z "$(bounds_of "$1")" ] || return 0
        swipe up || return 1
        refresh && ours || return 1
    done
    [ -n "$(bounds_of "$1")" ]
}
tap() { # tap the centre of a Mnet node present in the current dump
    ours || return 1
    target=$(bounds_of "$1")
    [ -n "$target" ] || return 1
    # shellcheck disable=SC2086
    set -- $target
    a shell input tap $((($1 + $3) / 2)) $((($2 + $4) / 2)) >/dev/null 2>&1
    pause "$SETTLE"
}
back() { a shell input keyevent 4 >/dev/null 2>&1; pause "$SETTLE"; }
capture() { # name; screenshot plus the current redacted dump
    a exec-out screencap -p > "$output/$1.png" 2>/dev/null
    cp "$DUMP" "$output/$1.xml"
    dd if="$output/$1.png" bs=8 count=1 2>/dev/null | grep -q PNG
}
app_pid() { a shell pidof "$PACKAGE" 2>/dev/null | tr -d '\r' | sed -n '1p'; }
launch() { a shell am start -W -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -n "$ACTIVITY" 2>&1 | tr -d '\r'; }
id() { printf 'resource-id="%s:id/%s"' "$PACKAGE" "$1"; }
missing_controls() {
    missing=
    # The device list, and view_peer_button in it, exist only once connected.
    # host_session_button (Show my screen now) exists only once joined.
    for control in connect_button privacy_support_button; do
        find_node "$(id "$control")" || missing="$missing $control"
    done
    printf '%s' "$missing"
}

record PASS preflight-single-device "one authorised device, serial ending $(printf '%s' "$SERIAL" | sed 's/.*\(....\)$/\1/')"
if [ "$samsung" -eq 1 ]; then
    record PASS preflight-samsung "manufacturer $manufacturer"
else
    record NOT-RUN preflight-samsung "manufacturer ${manufacturer:-unknown}, --any-device given: this run is not Samsung evidence"
fi

# Device facts, read-only.
start_time=$(a shell "date '+%m-%d %H:%M:%S.000'" 2>/dev/null | tr -d '\r')
oneui=$(prop ro.build.version.oneui)
case "$oneui" in
    ''|*[!0-9]*) oneui_text='One UI version not reported' ;;
    *) oneui_text="One UI $((oneui / 10000)).$((oneui / 100 % 100))"
       [ $((oneui % 100)) -eq 0 ] || oneui_text="$oneui_text.$((oneui % 100))" ;;
esac
{
    printf 'model: %s\n' "$(prop ro.product.model)"
    printf 'manufacturer: %s\n' "$manufacturer"
    printf 'Android %s (SDK %s)\n' "$(prop ro.build.version.release)" "$(prop ro.build.version.sdk)"
    printf '%s\n' "$oneui_text"
    printf 'font scale: %s\n' "$(a shell settings get system font_scale 2>/dev/null | tr -d '\r')"
    printf 'display size: %s\n' "$(a shell wm size 2>/dev/null | tr -d '\r' | tr '\n' ' ')"
    printf 'display density: %s\n' "$(a shell wm density 2>/dev/null | tr -d '\r' | tr '\n' ' ')"
    printf 'device time at start: %s\n' "$start_time"
} > "$output/device-info.txt"
record PASS device-info "$(sed -n '1p;3p;4p;5p' "$output/device-info.txt" | tr '\n' ';')"

# Install. Android or Play Protect may ask on the phone; the runner does not answer for you.
if [ "$already" -eq 1 ]; then
    printf 'Removing the installed %s first: this erases its saved identity and settings.\n' "$PACKAGE"
    a uninstall "$PACKAGE" >/dev/null 2>&1
fi
printf 'Installing. If the phone shows an install or Play Protect prompt, answer it there.\n'
if a install "$apk" >/dev/null 2>&1; then
    installed_after=$(a shell pm list packages 2>/dev/null | tr -d '\r')
    if printf '%s\n' "$installed_after" | grep -qx "package:$PACKAGE"; then
        installed_by_run=1
        {
            printf 'battery optimisation, as installed and before any user change:\n'
            if a shell dumpsys deviceidle whitelist 2>/dev/null | tr -d '\r' | grep -q ",$PACKAGE,"; then
                printf '  battery: exempt from Doze (on the device-idle allowlist)\n'
            else
                printf '  battery: optimised (not on the device-idle allowlist)\n'
            fi
            printf '  standby bucket: %s\n' "$(a shell am get-standby-bucket "$PACKAGE" 2>/dev/null | tr -d '\r')"
            printf '  background run: %s\n' "$(a shell cmd appops get "$PACKAGE" RUN_ANY_IN_BACKGROUND 2>/dev/null | tr -d '\r' | tr '\n' ' ')"
            printf '  Samsung sleeping/deep-sleeping app lists are not readable over adb; check Settings > Battery by hand.\n'
        } >> "$output/device-info.txt"
        record PASS install "$PACKAGE installed from the given APK"
    else
        # The file was some other app. Remove exactly what this install added.
        for added in $(printf '%s\n' "$installed_after" | sed 's/^package://'); do
            printf '%s\n' "$installed_before" | grep -qx "package:$added" || a uninstall "$added" >/dev/null 2>&1
        done
        record FAIL install "the APK did not install $PACKAGE; what it installed was removed again"
    fi
else
    record FAIL install 'adb install failed (see the phone for a Play Protect or storage message)'
fi

if [ "$installed_by_run" -eq 1 ]; then
    started=$(launch)
    pause "$SETTLE"
    if printf '%s\n' "$started" | grep -q 'Status: ok' && refresh && ours; then
        record PASS launch-home 'MainActivity is in front'
    else
        record FAIL launch-home 'Mnet is not in front. Unlock the phone, keep the screen on and run again.'
    fi
fi

if reached launch-home && grep -q '^PASS *launch-home ' "$RESULTS"; then
    pid=$(app_pid)

    missing=$(missing_controls)
    # Sharing cannot work before this phone has joined a network, so the first
    # page must not offer it. Looked for the same way as the other controls.
    share_offered=0
    find_node "$(id host_session_button)" && share_offered=1
    for _ in 1 2 3; do swipe down; refresh; done
    if [ "$share_offered" -eq 1 ]; then
        record FAIL screen-home 'Show my screen now is offered before this phone has joined a network; it was not tapped'
    elif [ -z "$missing" ] && capture 01-home; then
        record PASS screen-home 'Join with an invite and Privacy are reachable, and Show my screen now is not offered before joining (01-home)'
    else
        record FAIL screen-home "not reachable or not captured:${missing:- screenshot}"
    fi

    if find_node 'text="Advanced: set up manually"' && tap 'text="Advanced: set up manually"' \
        && find_node "$(id server_url)" && capture 02-setup-form; then
        record PASS screen-setup-form 'manual setup form opens (02-setup-form)'
    else
        record FAIL screen-setup-form 'the setup form did not open'
    fi

    if find_node "$(id privacy_support_button)" && tap "$(id privacy_support_button)" && refresh && ours \
        && shown 'text="Privacy and support"' && shown 'resource-id="android:id/button2"' && capture 03-privacy-dialog; then
        record PASS screen-privacy-dialog 'privacy dialog opens (03-privacy-dialog)'
    else
        record FAIL screen-privacy-dialog 'the privacy dialog did not open'
    fi
    refresh && ours && shown 'resource-id="android:id/alertTitle"' && back

    # The sharing page opens from Show my screen now, which a phone that has
    # not joined a network does not show. This run never joins, and takes no
    # screenshot once the operator has. Both steps are for a person to check.
    record NOT-RUN screen-hosting 'Show my screen now appears only after this phone has joined a network, and this run never joins; open the sharing page by hand after connecting'
    record NOT-RUN hosting-start-without-network 'needs the sharing page; after joining, check by hand that starting to share while disconnected is explained by Mnet and not asked of Android'

    if [ "$settings_changes" -eq 1 ]; then
        launch >/dev/null
        pause "$SETTLE"
        pid=$(app_pid)
        old_accelerometer=$(a shell settings get system accelerometer_rotation 2>/dev/null | tr -d '\r')
        old_user_rotation=$(a shell settings get system user_rotation 2>/dev/null | tr -d '\r')
        case "$old_accelerometer$old_user_rotation" in
            ''|*[!0-9]*) record NOT-RUN rotation-landscape 'the current rotation settings could not be read, so they were not changed' ;;
            *)
                restore_rotation=1
                a shell settings put system accelerometer_rotation 0 >/dev/null 2>&1
                a shell settings put system user_rotation 1 >/dev/null 2>&1
                pause "$SETTLE"
                missing=$(missing_controls)
                if [ -n "$pid" ] && [ "$(app_pid)" = "$pid" ] && [ -z "$missing" ] && capture 06-rotation-landscape; then
                    record PASS rotation-landscape 'home survived landscape in the same process, controls reachable (06-rotation-landscape)'
                else
                    record FAIL rotation-landscape "after rotating: process changed or not reachable:${missing:- none}"
                fi
                restore_settings
                pause "$SETTLE"
                ;;
        esac

        old_font=$(a shell settings get system font_scale 2>/dev/null | tr -d '\r')
        case "$old_font" in
            ''|null|*[!0-9.]*) record NOT-RUN font-scale-1.3 'the current font scale could not be read, so it was not changed' ;;
            *)
                restore_font=1
                a shell settings put system font_scale 1.3 >/dev/null 2>&1
                pause "$SETTLE"
                launch >/dev/null
                pause "$SETTLE"
                missing=$(missing_controls)
                for _ in 1 2 3; do swipe down; refresh; done
                if [ -z "$missing" ] && capture 07-font-scale-1.3; then
                    record PASS font-scale-1.3 'relaunched at font scale 1.3, controls reachable; judge text fit from 07-font-scale-1.3.png'
                else
                    record FAIL font-scale-1.3 "at font scale 1.3 not reachable or not captured:${missing:- screenshot}"
                fi
                restore_settings
                pause "$SETTLE"
                ;;
        esac
    else
        record NOT-RUN rotation-landscape '--no-settings-changes given'
        record NOT-RUN font-scale-1.3 '--no-settings-changes given'
    fi

    # Invite links, last of the scripted steps: the invite field stays open
    # once it is asked for, and the earlier steps look for the button it replaces.
    launch >/dev/null
    pause "$SETTLE"
    pid=$(app_pid)
    invite_open=0
    if find_node "$(id connect_button)" && tap "$(id connect_button)" && find_node "$(id invite_link)" \
        && find_node "$(id invite_continue_button)" && capture 08-invite-field; then
        invite_open=1
        record PASS screen-invite-field 'Join with an invite opens the invite field (08-invite-field)'
    else
        record FAIL screen-invite-field 'the invite field did not open'
    fi
    if [ "$invite_open" -eq 1 ]; then
        if find_node "$(id invite_link)" && tap "$(id invite_link)" && ours && a shell input text "$DUMMY_TEXT" >/dev/null 2>&1 \
            && pause "$SETTLE" && find_node "$(id invite_continue_button)" && tap "$(id invite_continue_button)" && refresh && ours \
            && ! shown 'resource-id="android:id/alertTitle"' && find_node "$(id invite_link)" && [ "$(app_pid)" = "$pid" ] \
            && capture 09-invite-refused; then
            record PASS screen-invite-refused 'text that is not an invite opened nothing and the field is still there; read the message in 09-invite-refused.png'
        else
            record FAIL screen-invite-refused "text that is not an invite did not stay on the invite field (in front: $(front_package))"
        fi
        refresh && ours && shown 'resource-id="android:id/alertTitle"' && back
    fi
    # Any app or web page can send this link. Mnet must ask, and Not now must
    # leave it as it was: no Android VPN request and no VPN service.
    vpn_before=0
    vpn_listed && vpn_before=1
    opened=$(a shell "am start -W -a android.intent.action.VIEW -d '$DUMMY_LINK' -p $PACKAGE" 2>&1 | tr -d '\r')
    pause "$SETTLE"
    if ! printf '%s\n' "$opened" | grep -q 'Status: ok'; then
        record FAIL screen-invite-link 'Android found nothing in Mnet to open an mnet://invite link'
    elif ! refresh || ! ours; then
        record FAIL screen-invite-link "the link left Mnet for $(front_package) without asking; nothing there was tapped"
        back
    elif shown 'text="Join acceptance?"' && shown 'resource-id="android:id/button2"' && capture 10-invite-question \
        && tap 'resource-id="android:id/button2"' && refresh && ours && ! shown 'resource-id="android:id/alertTitle"' \
        && [ "$(app_pid)" = "$pid" ] && { [ "$vpn_before" -eq 1 ] || ! vpn_listed; }; then
        record PASS screen-invite-link 'the link only asked, and Not now started nothing (10-invite-question)'
    else
        record FAIL screen-invite-link 'the link did not ask first, or something was started after Not now'
        refresh && ours && shown 'resource-id="android:id/alertTitle"' && back
    fi

    # Operator-attended. From here on nothing is captured and nothing is tapped.
    if [ "$vpn_wait" -gt 0 ]; then
        launch >/dev/null
        cat <<EOF

On the phone, within $vpn_wait seconds: tap Join with an invite (the field may
already be open), tap Paste to put your invite link in it, tap Continue, then
Join, agree to the disclosure and allow Android's VPN request. Without an
invite link: open Advanced: set up manually, enter your details and tap
Connect with these details. Do not type them here. No screenshot or UI dump
is taken from now on.
EOF
        foreground=0
        # Only the VPN service's own record counts, not another Mnet service.
        await_foreground MnetVpnService "$vpn_wait" && foreground=1
        if [ "$foreground" -eq 1 ]; then
            record PASS vpn-foreground-service 'MnetVpnService is running in the foreground'
            pause "$SETTLE"
            permission=$(a shell dumpsys package "$PACKAGE" 2>/dev/null | tr -d '\r' | grep 'android.permission.POST_NOTIFICATIONS: granted=' | sed -n '1p')
            posted=$(a shell dumpsys notification 2>/dev/null | grep -c "NotificationRecord.*pkg=$PACKAGE")
            case "$permission" in
                *granted=false*) record NOT-RUN vpn-notification 'notifications were not allowed on the phone, so Android hides the status notification' ;;
                *) if [ "$posted" -ge 1 ]; then
                       record PASS vpn-notification 'a Mnet status notification is posted'
                   else
                       record FAIL vpn-notification 'the VPN service is in the foreground but no Mnet notification is posted'
                   fi ;;
            esac
        else
            record NOT-RUN vpn-foreground-service "no VPN start was observed within $vpn_wait seconds"
        fi
    else
        foreground=0
        record NOT-RUN vpn-foreground-service '--vpn-wait 0 given'
    fi

    # Screen sharing, also operator-attended: Android's capture prompt is the
    # operator's to answer. Only the notification's action titles are read, as
    # one word. Its text is never printed or stored.
    if [ "$hosting_wait" -eq 0 ]; then
        record NOT-RUN hosting-notification-stop '--hosting-wait 0 given'
    elif [ "$foreground" -ne 1 ]; then
        record NOT-RUN hosting-notification-stop 'screen sharing needs the connection, and no VPN start was observed'
    else
        cat <<EOF

On the phone, within $hosting_wait seconds: go back to Mnet's first page, tap Show
my screen now, tap Start sharing and allow Android's screen sharing request.
Leave it sharing until this step reports. Nothing is captured.
EOF
        if await_foreground HostSessionService "$hosting_wait"; then
            pause "$SETTLE"
            permission=$(a shell dumpsys package "$PACKAGE" 2>/dev/null | tr -d '\r' | grep 'android.permission.POST_NOTIFICATIONS: granted=' | sed -n '1p')
            actions=$(a shell dumpsys notification 2>/dev/null | tr -d '\r' | awk -v mark="pkg=$PACKAGE " '
                /NotificationRecord\(/ { ours = index($0, mark) > 0 }
                ours && /^ *\[[0-9]+\] "/ { listed = 1; if (index($0, "\"Stop sharing\"") > 0) stop = 1 }
                END { print stop ? "stop" : listed ? "other" : "none" }')
            case "$permission" in
                *granted=false*) record NOT-RUN hosting-notification-stop 'notifications were not allowed on the phone, so Android hides the sharing notification' ;;
                *) case "$actions" in
                       stop) record PASS hosting-notification-stop 'while sharing, a Mnet notification offers Stop sharing (tap it by hand to confirm it ends sharing)' ;;
                       other) record FAIL hosting-notification-stop 'Mnet is sharing and its notifications list their actions, but none is Stop sharing' ;;
                       *) record NOT-RUN hosting-notification-stop 'this Android build does not list notification actions over adb; check the sharing notification by hand' ;;
                   esac ;;
            esac
        else
            record NOT-RUN hosting-notification-stop "no screen sharing start was observed within $hosting_wait seconds"
        fi
    fi
    record NOT-RUN viewing-request-notification 'needs a second device on the same network to ask to view this phone; one phone over adb cannot make that request'

    # Android limits background work, network and foreground-service starts for
    # an app it has put in the restricted bucket. One UI puts "deep sleeping"
    # apps there. Read at the end, after the app has been used.
    bucket=$(a shell am get-standby-bucket "$PACKAGE" 2>/dev/null | tr -d '\r' | sed -n '1p')
    case "$bucket" in
        ''|*[!0-9]*) record NOT-RUN standby-bucket 'the standby bucket could not be read' ;;
        45|50) record WARN standby-bucket "bucket $bucket (restricted): Android can stop Mnet in the background on this phone, and the VPN with it. Check Settings > Battery > Background usage limits" ;;
        *) record PASS standby-bucket "bucket $bucket, not restricted (5 exempt, 10 active, 20 working set, 30 frequent, 40 rare)" ;;
    esac

    # Crashes and ANRs of this package since the run started. Other apps' lines are not kept.
    case "$start_time" in
        [0-9][0-9]-[0-9][0-9]\ [0-9][0-9]:[0-9][0-9]:[0-9][0-9].000)
            a logcat -d -b crash -T "$start_time" 2>/dev/null | tr -d '\r' > "$PRIVATE/crash.txt"
            a logcat -d -b events -T "$start_time" 2>/dev/null | tr -d '\r' | grep 'am_anr' | grep -F "$PACKAGE" > "$PRIVATE/anr.txt"
            : > "$output/crash-and-anr-lines.txt"
            sed -n "s/.* Process: $PACKAGE, PID: \([0-9]*\).*/\1/p" "$PRIVATE/crash.txt" | sort -u | while read -r crashed; do
                awk -v pid="$crashed" '$3 == pid' "$PRIVATE/crash.txt" >> "$output/crash-and-anr-lines.txt"
            done
            # Native aborts, which is how the Go engine dies: the signal line and the tombstone header.
            grep -F -e "Fatal signal" "$PRIVATE/crash.txt" | grep -F "($PACKAGE)" >> "$output/crash-and-anr-lines.txt"
            grep -F -e ">>> $PACKAGE <<<" "$PRIVATE/crash.txt" >> "$output/crash-and-anr-lines.txt"
            cat "$PRIVATE/anr.txt" >> "$output/crash-and-anr-lines.txt"
            if [ -s "$output/crash-and-anr-lines.txt" ]; then
                record FAIL no-crash-or-anr "$(grep -c . "$output/crash-and-anr-lines.txt") crash or ANR lines for $PACKAGE (crash-and-anr-lines.txt)"
            else
                record PASS no-crash-or-anr "no crash or ANR recorded for $PACKAGE since the run started"
            fi
            ;;
        *) record NOT-RUN no-crash-or-anr 'the device time could not be read, so the log could not be bounded to this run' ;;
    esac
fi

if [ "$installed_by_run" -eq 1 ]; then
    if [ "$keep_installed" -eq 1 ]; then
        record NOT-RUN uninstall '--keep-installed given'
    elif a uninstall "$PACKAGE" >/dev/null 2>&1; then
        installed_by_run=0
        record PASS uninstall "$PACKAGE removed; any device it enrolled stays registered on the control server"
    else
        record FAIL uninstall "could not remove $PACKAGE"
    fi
fi

for step in $STEPS; do
    reached "$step" || record NOT-RUN "$step" 'not reached'
done

printf '\nEvidence: %s\n' "$output"
printf 'NOT-RUN steps are not evidence: nothing was observed for them.\n'
if grep -q '^WARN ' "$RESULTS"; then printf 'WARN lines describe this phone, not the build. They can explain a connection that stops by itself.\n'; fi
printf 'PASS means the listed check held on this one device and build; screenshots still need a person to look at them.\n'
[ "$samsung" -eq 1 ] || printf 'This device is not a Samsung phone: the whole run is not Samsung evidence.\n'
exit "$failed"
