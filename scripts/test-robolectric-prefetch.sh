#!/bin/sh
# Self-test for scripts/prefetch-robolectric-android.sh with a fake Maven.
# Nothing is downloaded and no Android code runs.
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/mnet-prefetch.XXXXXX")
trap 'rm -rf "$WORK"' EXIT HUP INT TERM
fail() { printf 'FAIL %s\n' "$1"; exit 1; }

# The fake refuses the first $FAKE_REFUSALS calls, then writes the jar the
# real plugin would have fetched.
cat > "$WORK/mvn" <<'FAKE'
#!/bin/sh
set -eu
printf 'call\n' >> "$FAKE_LOG"
calls=$(wc -l < "$FAKE_LOG")
[ "$calls" -gt "$FAKE_REFUSALS" ] || exit 1
repo= artifact=
for word in "$@"; do
    case "$word" in
        -Dmaven.repo.local=*) repo=${word#-Dmaven.repo.local=} ;;
        -Dartifact=org.robolectric:android-all-instrumented:*) artifact=${word#-Dartifact=org.robolectric:android-all-instrumented:} ;;
    esac
done
[ -n "$repo" ] && [ -n "$artifact" ] || exit 2
mkdir -p "$repo/org/robolectric/android-all-instrumented/$artifact"
printf 'jar' > "$repo/org/robolectric/android-all-instrumented/$artifact/android-all-instrumented-$artifact.jar"
FAKE
chmod +x "$WORK/mvn"
prefetch() {
    : > "$WORK/log"
    MVN="$WORK/mvn" MNET_MAVEN_REPO="$1" MNET_PREFETCH_WAIT=0 FAKE_LOG="$WORK/log" FAKE_REFUSALS="$2" \
        sh "$ROOT/scripts/prefetch-robolectric-android.sh" > "$WORK/out" 2>&1 || fail "prefetch ended with a failure: $3"
}
jars() { [ -d "$1" ] || { printf '0\n'; return; }; find "$1" -name 'android-all-instrumented-*.jar' | wc -l | tr -d ' '; }
calls() { wc -l < "$WORK/log" | tr -d ' '; }

# Two refusals, then success: the first release takes three calls, the other five one each.
prefetch "$WORK/repo-a" 2 'two refusals'
[ "$(jars "$WORK/repo-a")" = 7 ] || fail 'seven Android releases are fetched after two refusals'
[ "$(calls)" = 9 ] || fail "a refused download is tried again: $(calls) calls, want 9"

# Everything already present: Maven is not started at all.
prefetch "$WORK/repo-a" 0 'all present'
[ "$(calls)" = 0 ] || fail 'a release already in the local repository is not fetched again'

# The repository keeps refusing: three tries per release, a plain note, and no failure.
prefetch "$WORK/repo-b" 1000 'always refused'
[ "$(calls)" = 21 ] || fail "each release gets three tries and no more: $(calls) calls, want 21"
[ "$(jars "$WORK/repo-b")" = 0 ] || fail 'nothing is invented when the repository refuses'
grep -q 'Robolectric will try once more' "$WORK/out" || fail 'a release that was not fetched is named'

# Both Android suites that start Robolectric fetch ahead of their tests.
for suite in test-android-framework.sh render-android-layouts.sh; do
    prefetch_line=$(grep -n 'prefetch-robolectric-android.sh' "$ROOT/scripts/$suite" | head -1 | cut -d: -f1)
    test_line=$(grep -n 'MVN" .* test$' "$ROOT/scripts/$suite" | head -1 | cut -d: -f1)
    if [ -z "$prefetch_line" ] || [ -z "$test_line" ] || [ "$prefetch_line" -ge "$test_line" ]; then
        fail "$suite fetches the Android releases before its tests"
    fi
done
printf '%s\n' 'PASS Robolectric Android release prefetch: retry, skip when present, never fails the suite, wired into both suites; fake Maven, nothing downloaded'
