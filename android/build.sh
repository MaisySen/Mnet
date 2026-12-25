#!/bin/sh
# Build the Mnet Android APK without Gradle: gomobile for the Go core,
# then the SDK build-tools directly (aapt2, javac, d8, zipalign,
# apksigner). Produces mnet.apk signed with a debug key.
#
# Usage: android/build.sh [path/to/mnet.aar]
#
# Needs: go, gomobile + gobind in PATH, javac and java (JDK 17), python3,
# and ANDROID_HOME + ANDROID_NDK_HOME set. Runs in Git Bash on Windows too.

set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
APP=$ROOT/android/app
OUT=$ROOT/android/out
SDK=${ANDROID_HOME:?"set ANDROID_HOME"}
# Git Bash on Windows turns a classpath into Windows form only when its parts
# are POSIX paths, so a Windows-form ANDROID_HOME (C:\...) is converted first.
if command -v cygpath >/dev/null 2>&1; then SDK=$(cygpath -u "$SDK"); fi
BT=$SDK/build-tools/${MNET_ANDROID_BUILD_TOOLS:-36.0.0}
AJAR=$SDK/platforms/android-${MNET_ANDROID_COMPILE_API:-36}/android.jar
PKG=au.fintex.mnet

# The SDK ships d8 and apksigner as shell scripts, and on Windows as .bat files
# that sh cannot run; there the jars they wrap are run as the .bat files do.
d8() {
    if [ -f "$BT/d8" ]; then "$BT/d8" "$@"; else java -Xmx1024M -Xss1m -cp "$BT/lib/d8.jar" com.android.tools.r8.D8 "$@"; fi
}
apksigner() {
    if [ -f "$BT/apksigner" ]; then "$BT/apksigner" "$@"; else java -Xmx1024M -Xss1m -jar "$BT/lib/apksigner.jar" "$@"; fi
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

# Resources and manifest. This build is installed by hand, so it may install its
# own updates (Updates.java). The Google Play build (build-aab.sh) may not.
# The test builds write the manifest again in another layout (scripts/android_test_build.py),
# so each line names its own namespace and only the start of the element is looked for.
ns='xmlns:android="http://schemas.android.com/apk/res/android"'
sed "s#<application\(\$\|[[:space:]]\)#<uses-permission $ns android:name=\"android.permission.REQUEST_INSTALL_PACKAGES\" /><uses-permission $ns android:name=\"android.permission.UPDATE_PACKAGES_WITHOUT_USER_ACTION\" />&#" \
    "$APP/src/main/AndroidManifest.xml" > "$OUT/AndroidManifest.xml"
grep -q REQUEST_INSTALL_PACKAGES "$OUT/AndroidManifest.xml"
"$BT/aapt2" compile --dir "$APP/src/main/res" -o "$OUT/res.zip"
"$BT/aapt2" link \
    -o "$OUT/mnet-base.apk" \
    -I "$AJAR" \
    --manifest "$OUT/AndroidManifest.xml" \
    --java "$OUT/gen" \
    "$OUT/res.zip"

# App Java plus the gomobile bindings. javac reads the source list itself, so
# its paths are relative to where it runs: on Windows it cannot open /c/... paths.
(cd "$ROOT" && find android/app/src/main/java android/out/gen -name '*.java') > "$OUT/sources.txt"
(cd "$ROOT" && javac -encoding UTF-8 -source 11 -target 11 \
    -cp "$AJAR:$OUT/aar/classes.jar" \
    -d "$OUT/classes" \
    @android/out/sources.txt)

# Dex everything.
d8 --min-api 24 --lib "$AJAR" --output "$OUT/dex" \
    $(find "$OUT/classes" -name '*.class') \
    "$OUT/aar/classes.jar"

# Assemble: base apk + classes.dex + native libs per ABI. Python adds them,
# compressed, as zip did: Git Bash on Windows has no zip.
cp "$OUT/mnet-base.apk" "$OUT/mnet-unaligned.apk"
mkdir -p "$OUT/apk/lib"
cp "$OUT/dex/classes.dex" "$OUT/apk/"
cp -r "$OUT/aar/jni/"* "$OUT/apk/lib/"
python3 - "$OUT/mnet-unaligned.apk" "$OUT/apk" <<'PY'
import os, sys, zipfile
archive, base = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(archive, 'a', zipfile.ZIP_DEFLATED) as apk:
    for top, dirs, files in os.walk(base):
        dirs.sort()
        for name in sorted(files):
            path = os.path.join(top, name)
            apk.write(path, os.path.relpath(path, base).replace(os.sep, '/'))
PY

"$BT/zipalign" -f 4 "$OUT/mnet-unaligned.apk" "$OUT/mnet-unsigned.apk"

# Signing: release upload key when MNET_RELEASE_KEYSTORE is set, otherwise
# the per-checkout debug key. The release keystore lives outside the repo
# (default ~/keystores/mnet-upload.keystore) and its password is read from
# the file in MNET_RELEASE_PASS_FILE, never hardcoded here.
if [ -n "${MNET_RELEASE_KEYSTORE:-}" ]; then
    KS="$MNET_RELEASE_KEYSTORE"
    ALIAS="${MNET_RELEASE_ALIAS:-mnet-upload}"
    PASS_FILE="${MNET_RELEASE_PASS_FILE:?set MNET_RELEASE_PASS_FILE}"
    test -r "$PASS_FILE"
    PASS_ARG="file:$PASS_FILE"
else
    KS="$ROOT/android/debug.keystore"
    ALIAS="mnet-debug"
    PASS_ARG="pass:android"
    if [ ! -f "$KS" ]; then
        keytool -genkeypair -v -keystore "$KS" -storepass android -keypass android \
            -alias mnet-debug -keyalg RSA -keysize 2048 -validity 10000 \
            -dname "CN=Mnet Debug, O=Fintex Australia" >/dev/null 2>&1
    fi
fi
apksigner sign --ks "$KS" --ks-pass "$PASS_ARG" --key-pass "$PASS_ARG" \
    --ks-key-alias "$ALIAS" \
    --out "$OUT/mnet.apk" "$OUT/mnet-unsigned.apk"
apksigner verify --print-certs "$OUT/mnet.apk" | head -2

echo "OK: $OUT/mnet.apk"
