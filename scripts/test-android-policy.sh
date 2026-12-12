#!/bin/sh
# Plain-JVM Android policy tests. Every android/tests/.../NameTest.java is
# compiled with the app source Name.java it tests and its main is run. No
# Android framework, emulator, device or JNI is involved.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)
OUT=$(mktemp -d "${TMPDIR:-/tmp}/mnet-android-policy.XXXXXX")
trap 'rm -rf "$OUT"' EXIT HUP INT TERM
APP=$ROOT/android/app/src/main/java/au/fintex/mnet
count=0
for test in "$ROOT"/android/tests/au/fintex/mnet/*Test.java; do
    [ -f "$test" ] || { echo 'no Android policy test found' >&2; exit 1; }
    name=$(basename "$test" .java)
    javac -d "$OUT" "$APP/${name%Test}.java" "$test"
    java -cp "$OUT" "au.fintex.mnet.$name"
    count=$((count + 1))
done
printf 'PASS %s plain-JVM Android policy tests; no framework, device or JNI proof\n' "$count"
