#!/bin/sh
# Self-test of scripts/release-build.sh in a throwaway repository with a
# recording fake go. It checks the build matrix, the stamped revision, the
# checksum file and the refusal of sources that are not a commit. It
# compiles nothing and says nothing about the real binaries.
set -eu
ROOT=$(cd "$(dirname "$0")/.." && pwd)

scratch=$(mktemp -d "${TMPDIR:-/tmp}/mnet-release-test.XXXXXX")
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
repo=$scratch/repo
mkdir -p "$scratch/bin" "$repo/scripts" "$repo/internal/version" "$repo/cmd/mnet"
cp "$ROOT/scripts/release-build.sh" "$repo/scripts/release-build.sh"
cp "$ROOT/internal/version/version.go" "$repo/internal/version/version.go"
printf 'package main\n' >"$repo/cmd/mnet/main.go"
printf '/dist/\n' >"$repo/.gitignore"
git init -q "$repo"
git -C "$repo" add .
git -C "$repo" -c user.name=test -c user.email=test@example.invalid -c commit.gpgsign=false commit -q -m fixture
head=$(git -C "$repo" rev-parse HEAD)

cat >"$scratch/bin/go" <<'SH'
#!/bin/sh
printf '%s %s cgo=%s go %s\n' "$GOOS" "$GOARCH" "$CGO_ENABLED" "$*" >>"$RELEASE_CALLS"
if [ "$(wc -l <"$RELEASE_CALLS")" -eq "${RELEASE_FAIL_AT:-0}" ]; then exit 23; fi
out=
while [ "$#" -gt 0 ]; do
    if [ "$1" = -o ]; then out=$2; fi
    shift
done
printf 'binary %s %s\n' "$GOOS" "$GOARCH" >"$out"
SH
chmod +x "$scratch/bin/go"

fail() {
    printf 'test-release-build: %s\n' "$*" >&2
    exit 1
}

build() {
    : >"$scratch/calls"
    status=0
    env PATH="$scratch/bin:$PATH" RELEASE_CALLS="$scratch/calls" "$@" \
        sh "$repo/scripts/release-build.sh" >"$scratch/out" 2>"$scratch/err" || status=$?
}

expected() {
    # One line per binary, in build order, for the given revision stamp.
    for target in linux-amd64 linux-arm64 darwin-arm64 windows-amd64; do
        ext=
        [ "${target%-*}" = windows ] && ext=.exe
        for bin in mnet mnetd mnet-control; do
            printf '%s %s cgo=0 go build -trimpath -ldflags -s -w -X fintex.au/mnet/internal/version.Revision=%s -o dist/%s-%s%s ./cmd/%s\n' \
                "${target%-*}" "${target#*-}" "$1" "$bin" "$target" "$ext" "$bin"
        done
    done
}

# 1. A committed tree builds the whole matrix, stamped with that commit.
mkdir -p "$repo/dist"
printf 'stale\n' >"$repo/dist/mnet-old-target"
build
[ "$status" -eq 0 ] || { cat "$scratch/out" "$scratch/err" >&2; fail "clean build exited $status"; }
expected "$head" >"$scratch/expected"
diff -u "$scratch/expected" "$scratch/calls" || fail 'build commands differ from the release matrix'
[ ! -e "$repo/dist/mnet-old-target" ] || fail 'a stale artifact survived a new build'
[ "$(wc -l <"$repo/dist/SHA256SUMS")" -eq 12 ] || fail 'SHA256SUMS does not list twelve binaries'
(cd "$repo/dist" && sha256sum -c SHA256SUMS >/dev/null) || fail 'SHA256SUMS does not verify'
grep -q "release 0\.[0-9.]* binaries in dist/ from $head" "$scratch/out" || fail 'the summary does not name the version and revision'

# 2. Sources that are not exactly a commit are refused before any build.
printf '// edited\n' >>"$repo/cmd/mnet/main.go"
build
[ "$status" -ne 0 ] || fail 'a modified tracked file was built as a release'
[ ! -s "$scratch/calls" ] || fail 'a modified tree still ran a build'
[ ! -e "$repo/dist/SHA256SUMS" ] || fail 'a refused build left an earlier checksum file in place'
git -C "$repo" checkout -q -- cmd/mnet/main.go
printf 'package main\n' >"$repo/cmd/mnet/extra.go"
build
[ "$status" -ne 0 ] || fail 'an untracked source file was built as a release'
[ ! -s "$scratch/calls" ] || fail 'a tree with an untracked file still ran a build'

# 3. The explicit development override builds, and says so in the stamp.
build MNET_RELEASE_ALLOW_DIRTY=1
[ "$status" -eq 0 ] || fail "override build exited $status"
expected "$head-dirty" >"$scratch/expected"
diff -u "$scratch/expected" "$scratch/calls" || fail 'the override build is not stamped as dirty'
rm "$repo/cmd/mnet/extra.go"

# 4. A failed compile fails the build and leaves no checksum file behind.
build RELEASE_FAIL_AT=5
[ "$status" -eq 23 ] || fail "a failed compile exited $status, want 23"
[ "$(wc -l <"$scratch/calls")" -eq 5 ] || fail 'builds continued after a failed compile'
[ ! -e "$repo/dist/SHA256SUMS" ] || fail 'a failed build left a checksum file'

# 5. An unreadable version fails instead of releasing an unnamed build.
printf 'package version\n' >"$repo/internal/version/version.go"
git -C "$repo" -c user.name=test -c user.email=test@example.invalid -c commit.gpgsign=false commit -q -am 'no version'
build
[ "$status" -ne 0 ] || fail 'a build without a readable version succeeded'
[ ! -s "$scratch/calls" ] || fail 'a build without a readable version still compiled'

printf 'Release build matrix, revision stamp, checksums and refusals passed.\n'
