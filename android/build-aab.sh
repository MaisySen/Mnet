#!/bin/sh
# Build the Mnet Android App Bundle (.aab) without Gradle: gomobile for the
# Go core, aapt2 --proto-format for the base module, bundletool for the
# bundle, jarsigner for release signing.
#
# Usage: android/build-aab.sh [path/to/mnet.aar]
#
# Needs: go, gomobile + gobind in PATH, JDK 17, python3, ANDROID_HOME set,
# and bundletool.jar at $ANDROID_HOME/bundletool.jar. Runs in Git Bash on
# Windows too.
# Release signing: set MNET_RELEASE_KEYSTORE and MNET_RELEASE_PASS_FILE
# (defaults: ~/keystores/mnet-upload.keystore). Without them the bundle is
# signed with the per-checkout debug key so the pipeline can be tested.

set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
APP=$ROOT/android/app
OUT=$ROOT/android/out-aab
SDK=${ANDROID_HOME:?"set ANDROID_HOME"}
# Git Bash on Windows turns a classpath into Windows form only when its parts
# are POSIX paths, so a Windows-form ANDROID_HOME (C:\...) is converted first.
if command -v cygpath >/dev/null 2>&1; then SDK=$(cygpath -u "$SDK"); fi
BT=$SDK/build-tools/${MNET_ANDROID_BUILD_TOOLS:-36.0.0}
AJAR=$SDK/platforms/android-${MNET_ANDROID_COMPILE_API:-36}/android.jar
BUNDLETOOL=${BUNDLETOOL_JAR:-$SDK/bundletool.jar}

# The SDK ships d8 as a shell script, and on Windows as a .bat file that sh
# cannot run; there the jar it wraps is run as the .bat file does.
d8() {
    if [ -f "$BT/d8" ]; then "$BT/d8" "$@"; else java -Xmx1024M -Xss1m -cp "$BT/lib/d8.jar" com.android.tools.r8.D8 "$@"; fi
}

AAR=${1:-$ROOT/mobile/mnet.aar}
# An engine older than its source is built again: a reused one would ship old code.
if [ -z "${1:-}" ] && [ -f "$AAR" ] && [ -n "$(find "$ROOT/mobile" "$ROOT/internal" "$ROOT/go.mod" "$ROOT/go.sum" \( -name '*.go' -o -name 'go.*' \) -newer "$AAR" | head -1)" ]; then
    rm -f "$AAR"
fi
if [ ! -f "$AAR" ]; then
    echo "building mnet.aar with gomobile"
    (cd "$ROOT" && CGO_LDFLAGS="${CGO_LDFLAGS:-} -Wl,-z,max-page-size=16384 -Wl,-z,common-page-size=16384" gomobile bind -target android -androidapi 24 -o mobile/mnet.aar fintex.au/mnet/mobile)
fi

python3 "$ROOT/scripts/check-android-native-pages.py" "$AAR"

rm -rf "$OUT"
mkdir -p "$OUT/aar" "$OUT/classes" "$OUT/dex"
unzip -q -o "$AAR" -d "$OUT/aar"

# Resources and manifest in proto format (the App Bundle module format).
"$BT/aapt2" compile --dir "$APP/src/main/res" -o "$OUT/res.zip"
"$BT/aapt2" link \
    --proto-format \
    -o "$OUT/base.zip" \
    -I "$AJAR" \
    --manifest "$APP/src/main/AndroidManifest.xml" \
    --java "$OUT/gen" \
    "$OUT/res.zip"

# App Java plus the gomobile bindings. javac reads the source list itself, so
# its paths are relative to where it runs: on Windows it cannot open /c/... paths.
(cd "$ROOT" && find android/app/src/main/java android/out-aab/gen -name '*.java') > "$OUT/sources.txt"
(cd "$ROOT" && javac -encoding UTF-8 -source 11 -target 11 \
    -cp "$AJAR:$OUT/aar/classes.jar" \
    -d "$OUT/classes" \
    @android/out-aab/sources.txt)

d8 --min-api 24 --lib "$AJAR" --output "$OUT/dex" \
    $(find "$OUT/classes" -name '*.class') \
    "$OUT/aar/classes.jar"

# Add dex and native libs into the base module zip, and move the proto
# manifest under manifest/ where bundletool expects it. Python rewrites the
# module, as zip did: Git Bash on Windows has no zip.
mkdir -p "$OUT/module/lib" "$OUT/module/dex"
cp -r "$OUT/aar/jni/"* "$OUT/module/lib/"
cp "$OUT/dex/classes.dex" "$OUT/module/dex/"
python3 - "$OUT/base.zip" "$OUT/module" <<'PY'
import os, sys, zipfile
module, extra = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(module) as old:
    entries = [(info, old.read(info)) for info in old.infolist()]
with zipfile.ZipFile(module, 'w', zipfile.ZIP_DEFLATED) as new:
    for info, data in entries:
        name = 'manifest/AndroidManifest.xml' if info.filename == 'AndroidManifest.xml' else info.filename
        new.writestr(name, data, compress_type=info.compress_type)
    for top, dirs, files in os.walk(extra):
        dirs.sort()
        for name in sorted(files):
            path = os.path.join(top, name)
            new.write(path, os.path.relpath(path, extra).replace(os.sep, '/'))
PY

# Build the bundle. modules are module zips; base is the base module.
java -jar "$BUNDLETOOL" build-bundle \
    --modules="$OUT/base.zip" \
    --output="$OUT/mnet.aab"

# Sign. Upload key by default; debug key if no release keystore is set.
if [ -n "${MNET_RELEASE_KEYSTORE:-}" ]; then
    KS="$MNET_RELEASE_KEYSTORE"
    ALIAS="${MNET_RELEASE_ALIAS:-mnet-upload}"
    PASS_FILE="${MNET_RELEASE_PASS_FILE:?set MNET_RELEASE_PASS_FILE}"
    test -r "$PASS_FILE"
else
    KS="$ROOT/android/debug.keystore"
    ALIAS="mnet-debug"
    PASS_FILE="$OUT/debug-pass"
    (umask 077; printf '%s\n' android > "$PASS_FILE")
    if [ ! -f "$KS" ]; then
        keytool -genkeypair -v -keystore "$KS" -storepass android -keypass android \
            -alias mnet-debug -keyalg RSA -keysize 2048 -validity 10000 \
            -dname "CN=Mnet Debug, O=Fintex Australia" >/dev/null 2>&1
    fi
fi
jarsigner -keystore "$KS" -storepass:file "$PASS_FILE" -keypass:file "$PASS_FILE" \
    "$OUT/mnet.aab" "$ALIAS"
# Fail on verifier errors and unsigned archives, not the status of a pipe.
sh "$ROOT/scripts/verify-android-aab.sh" "$OUT/mnet.aab" "$OUT/signature-verification.txt"

echo "OK: $OUT/mnet.aab"
