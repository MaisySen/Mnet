#!/bin/sh
# Builds the release binaries into dist/. Usage: scripts/release-build.sh
# Builds only: it does not test, sign, upload or deploy anything. Run
# scripts/verify.sh on the same commit first.
set -eu
cd "$(dirname "$0")/.."
V=$(sed -n 's/^const Version = "\([0-9][0-9.]*\)"$/\1/p' internal/version/version.go)
case $V in
    ''|*[!0-9.]*) echo 'cannot read one Version from internal/version/version.go' >&2; exit 1 ;;
esac
REVISION=$(git rev-parse HEAD)
mkdir -p dist
# Remove every earlier artifact first, so a refused or failed build can
# never leave an older checksum file that looks like this build's result.
rm -f dist/mnet* dist/SHA256SUMS
# The stamped revision is what deployment verification compares. A tree
# with modified or untracked files is not that commit, so refuse it. The
# override is for development builds only and marks the stamp.
if [ -n "$(git status --porcelain)" ]; then
    if [ "${MNET_RELEASE_ALLOW_DIRTY:-}" != 1 ]; then
        echo 'refusing a release build: the working tree differs from HEAD' >&2
        git status --short >&2
        echo 'commit or remove the changes; MNET_RELEASE_ALLOW_DIRTY=1 builds a development copy stamped -dirty' >&2
        exit 1
    fi
    REVISION=$REVISION-dirty
fi
for target in linux-amd64 linux-arm64 darwin-arm64 windows-amd64; do
    GOOS=${target%-*}
    GOARCH=${target#*-}
    ext=""
    [ "$GOOS" = windows ] && ext=".exe"
    for bin in mnet mnetd mnet-control; do
        echo "building $bin $target"
        GOOS=$GOOS GOARCH=$GOARCH CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X fintex.au/mnet/internal/version.Revision=$REVISION" \
            -o "dist/${bin}-${target}${ext}" "./cmd/$bin"
    done
done
(cd dist && sha256sum mnet* > SHA256SUMS)
echo "release $V binaries in dist/ from $REVISION"
