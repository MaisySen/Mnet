#!/bin/sh
# Self-test of android/build.sh with fake Android tools laid out as Git Bash
# on Windows has them: d8 and apksigner only as .bat files beside the jars
# they run, no zip, and a javac that cannot open an absolute POSIX path named
# in its @file. It checks that the build runs those jars with java, packs the
# dex and native libraries into the APK without zip, and names its sources so
# javac can open them. It compiles nothing and makes no real APK.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)

scratch=$(mktemp -d "${TMPDIR:-/tmp}/mnet-android-build-test.XXXXXX")
trap 'rm -rf "$scratch"' EXIT HUP INT TERM

fail() {
    printf 'test-android-build: %s\n' "$*" >&2
    if [ -f "$scratch/err" ]; then cat "$scratch/err" >&2; fi
    exit 1
}

# A copy of the build script and the app, so nothing in the tree changes. The
# native page check needs real ELF files, so the copy has a passing stand-in.
repo=$scratch/repo
mkdir -p "$repo/android" "$repo/scripts" "$scratch/bin"
cp "$ROOT/android/build.sh" "$repo/android/build.sh"
cp -R "$ROOT/android/app" "$repo/android/app"
printf 'import sys\nsys.exit(0)\n' >"$repo/scripts/check-android-native-pages.py"

sdk=$scratch/sdk
bt=$sdk/build-tools/36.0.0
mkdir -p "$bt/lib" "$sdk/platforms/android-36"
: >"$sdk/platforms/android-36/android.jar"
: >"$bt/lib/d8.jar"
: >"$bt/lib/apksigner.jar"
printf '@echo off\r\n' >"$bt/d8.bat"
printf '@echo off\r\n' >"$bt/apksigner.bat"

cat >"$bt/aapt2" <<'SH'
#!/bin/sh
printf 'aapt2 %s\n' "$1" >>"$CALLS"
mode=$1
shift
while [ "$#" -gt 0 ]; do
    case $1 in
        -o) out=$2 ;;
        --java) gen=$2 ;;
    esac
    shift
done
if [ "$mode" = compile ]; then
    printf 'compiled resources' >"$out"
else
    mkdir -p "$gen/au/fintex/mnet"
    printf 'package au.fintex.mnet;\npublic final class R {}\n' >"$gen/au/fintex/mnet/R.java"
    python3 - "$out" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], 'w') as z:
    z.writestr('AndroidManifest.xml', 'manifest')
    z.writestr('resources.arsc', 'table')
PY
fi
SH

cat >"$bt/zipalign" <<'SH'
#!/bin/sh
# zipalign -f 4 IN OUT
printf 'zipalign\n' >>"$CALLS"
cp "$3" "$4"
SH

cat >"$scratch/bin/java" <<'SH'
#!/bin/sh
printf 'java %s\n' "$*" >>"$CALLS"
case "$*" in
    *"com.android.tools.r8.D8"*)
        while [ "$#" -gt 0 ]; do
            if [ "$1" = --output ]; then out=$2; fi
            shift
        done
        printf 'dex' >"$out/classes.dex"
        ;;
    *"apksigner.jar sign"*)
        while [ "$#" -gt 0 ]; do
            if [ "$1" = --out ]; then out=$2; fi
            last=$1
            shift
        done
        cp "$last" "$out"
        ;;
    *"apksigner.jar verify"*)
        printf 'Signer #1 certificate DN: CN=test\n'
        ;;
    *)
        exit 64
        ;;
esac
SH

cat >"$scratch/bin/javac" <<'SH'
#!/bin/sh
# As javac on Windows: it reads the paths in an @file itself, as Windows paths,
# so a POSIX absolute path there (/c/...) is a file it cannot find.
printf 'javac\n' >>"$CALLS"
out=
for arg in "$@"; do
    case $arg in
        @*)
            while IFS= read -r source || [ -n "$source" ]; do
                case $source in
                    /*) printf 'error: file not found: %s\n' "$source" >&2; exit 2 ;;
                esac
                [ -f "$source" ] || { printf 'error: file not found: %s\n' "$source" >&2; exit 2; }
            done <"${arg#@}"
            ;;
    esac
done
while [ "$#" -gt 0 ]; do
    if [ "$1" = -d ]; then out=$2; fi
    shift
done
mkdir -p "$out/au/fintex/mnet"
printf 'class' >"$out/au/fintex/mnet/MainActivity.class"
SH

cat >"$scratch/bin/keytool" <<'SH'
#!/bin/sh
while [ "$#" -gt 0 ]; do
    if [ "$1" = -keystore ]; then : >"$2"; fi
    shift
done
SH

cat >"$scratch/bin/zip" <<'SH'
#!/bin/sh
printf 'zip %s\n' "$*" >>"$CALLS"
printf 'zip: command not found\n' >&2
exit 127
SH

chmod +x "$bt/aapt2" "$bt/zipalign" "$scratch/bin/java" "$scratch/bin/javac" "$scratch/bin/keytool" "$scratch/bin/zip"

# The engine library: classes and one native library.
python3 - "$scratch/mnet.aar" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], 'w') as z:
    z.writestr('classes.jar', 'jar')
    z.writestr('jni/arm64-v8a/libgojni.so', 'elf')
PY

: >"$scratch/calls"
status=0
env PATH="$scratch/bin:$PATH" ANDROID_HOME="$sdk" CALLS="$scratch/calls" \
    sh "$repo/android/build.sh" "$scratch/mnet.aar" >"$scratch/out" 2>"$scratch/err" || status=$?
[ "$status" -eq 0 ] || fail "the build stopped with status $status"
grep -q "^OK: .*/android/out/mnet.apk$" "$scratch/out" || fail 'the build did not report its APK'

grep -q "^java .*-cp $bt/lib/d8.jar com.android.tools.r8.D8 " "$scratch/calls" \
    || fail 'd8 was not run from its jar where only d8.bat exists'
grep -q "^java .*-jar $bt/lib/apksigner.jar sign " "$scratch/calls" \
    || fail 'apksigner was not run from its jar where only apksigner.bat exists'
if grep -q '^zip ' "$scratch/calls"; then fail 'the build needs zip'; fi

python3 - "$repo/android/out/mnet.apk" <<'PY' || fail 'the APK lacks the dex or the native library'
import sys, zipfile
names = set(zipfile.ZipFile(sys.argv[1]).namelist())
missing = {'AndroidManifest.xml', 'resources.arsc', 'classes.dex', 'lib/arm64-v8a/libgojni.so'} - names
sys.exit(1 if missing else 0)
PY

printf 'Android build with .bat-only d8 and apksigner, no zip and a Windows javac passed.\n'
