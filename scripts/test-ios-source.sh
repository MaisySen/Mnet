#!/bin/sh
# Compile-only app API check and host Swift policy tests. No simulator launch,
# preferences access, VPN operation, signing, provisioning or account changes.
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
OUT=$(mktemp -d "${TMPDIR:-/tmp}/mnet-ios-source.XXXXXX")
trap 'rm -rf "$OUT"' EXIT HUP INT TERM
python3 "$ROOT/scripts/test-ios-app-wiring.py"
python3 "$ROOT/scripts/test-ios-provider-wiring.py"
python3 "$ROOT/scripts/test-ios-invite.py"
xcrun swiftc -swift-version 5 "$ROOT/ios/Invite.swift" "$ROOT/ios-tests/InviteTest.swift" -o "$OUT/invite-test"
"$OUT/invite-test"
xcrun swiftc -swift-version 5 "$ROOT/ios/TunnelManagerPolicy.swift" "$ROOT/ios-tests/TunnelManagerPolicyTest.swift" -o "$OUT/policy-test"
"$OUT/policy-test"
xcrun swiftc -swift-version 5 -parse-as-library "$ROOT/ios/Team.swift" "$ROOT/ios/Access.swift" "$ROOT/ios-tests/TeamTest.swift" -o "$OUT/team-test"
"$OUT/team-test"
xcrun swiftc -swift-version 5 -parse-as-library "$ROOT/ios/Team.swift" "$ROOT/ios/Access.swift" "$ROOT/ios/SharingView.swift" "$ROOT/ios-tests/SharingViewTest.swift" -o "$OUT/sharing-test"
"$OUT/sharing-test"
xcrun swiftc -swift-version 5 -parse-as-library "$ROOT/ios/Team.swift" "$ROOT/ios/Access.swift" "$ROOT/ios/ViewerFlow.swift" "$ROOT/ios-tests/ViewerFlowTest.swift" -o "$OUT/viewer-flow-test"
"$OUT/viewer-flow-test"
xcrun swiftc -swift-version 5 -parse-as-library "$ROOT/ios/H264Stream.swift" "$ROOT/ios-tests/H264StreamTest.swift" -o "$OUT/h264-stream-test"
"$OUT/h264-stream-test"
xcrun swiftc -swift-version 5 -parse-as-library "$ROOT/ios/TouchForwarder.swift" "$ROOT/ios-tests/TouchForwarderTest.swift" -o "$OUT/touch-forwarder-test"
"$OUT/touch-forwarder-test"
SDK=$(xcrun --sdk iphonesimulator --show-sdk-path)

xcrun swiftc -swift-version 5 "$ROOT/ios/PacketFlowBuffer.swift" "$ROOT/ios-tests/PacketFlowBufferTest.swift" -o "$OUT/flow-test"
"$OUT/flow-test"
# Generate the actual current Objective-C API, without building/linking a Go
# framework or signing anything. Swift imports it for extension API typecheck.
(cd "$ROOT" && go run golang.org/x/mobile/cmd/gobind -lang=objc -outdir="$OUT/objc" fintex.au/mnet/mobile)
printf '%s\n' 'module Mnet { header "Mobile.objc.h" export * }' > "$OUT/objc/src/gobind/module.modulemap"
xcrun swiftc -swift-version 5 -typecheck -target arm64-apple-ios16.0-simulator -sdk "$SDK" \
    -I "$OUT/objc/src/gobind" "$ROOT/ios/PacketFlowBuffer.swift" "$ROOT/ios/Flow.swift"
printf '%s\n' 'PASS current generated Objective-C PacketFlow API and actual Swift flow SDK typecheck; no binary linkage/device proof'

xcrun swiftc -swift-version 5 "$ROOT/ios/TunnelLifecycle.swift" "$ROOT/ios-tests/TunnelLifecycleTest.swift" -o "$OUT/lifecycle-test"
"$OUT/lifecycle-test"
xcrun swiftc -swift-version 5 -typecheck -target arm64-apple-ios16.0-simulator -sdk "$SDK" \
    -I "$OUT/objc/src/gobind" "$ROOT/ios/TunnelLifecycle.swift" "$ROOT/ios/PacketFlowBuffer.swift" \
    "$ROOT/ios/Flow.swift" "$ROOT/ios/PacketTunnelProvider.swift"
printf '%s\n' 'PASS actual packet-tunnel provider generated-bridge/iOS SDK source typecheck; no linked extension or device acceptance'

xcrun swiftc -swift-version 5 -typecheck -parse-as-library -module-name MnetApp -target arm64-apple-ios16.0-simulator -sdk "$SDK" \
    -I "$OUT/objc/src/gobind" "$ROOT/ios/MnetApp.swift" "$ROOT/ios/Mesh.swift" "$ROOT/ios/Team.swift" "$ROOT/ios/Pages.swift" \
    "$ROOT/ios/Viewer.swift" "$ROOT/ios/ViewerFlow.swift" "$ROOT/ios/Access.swift" "$ROOT/ios/SharingView.swift" \
    "$ROOT/ios/SharingStore.swift" "$ROOT/ios/SharingPages.swift" "$ROOT/ios/Pictures.swift" \
    "$ROOT/ios/Style.swift" "$ROOT/ios/Updates.swift" "$ROOT/ios/Invite.swift" "$ROOT/ios/TunnelManagerPolicy.swift" \
    "$ROOT/ios/VideoRenderer.swift" "$ROOT/ios/H264Stream.swift" "$ROOT/ios/TouchForwarder.swift" "$ROOT/ios/ControlOverlay.swift"
printf '%s\n' 'PASS actual iOS app source typecheck against the generated engine API; no signature or runtime acceptance'
# Again as a debug build, with the code for the simulator pictures (Pictures.swift).
xcrun swiftc -swift-version 5 -typecheck -parse-as-library -D DEBUG -module-name MnetApp -target arm64-apple-ios16.0-simulator -sdk "$SDK" \
    -I "$OUT/objc/src/gobind" "$ROOT"/ios/MnetApp.swift "$ROOT"/ios/Mesh.swift "$ROOT"/ios/Team.swift "$ROOT"/ios/Pages.swift \
    "$ROOT"/ios/Viewer.swift "$ROOT"/ios/ViewerFlow.swift "$ROOT"/ios/Access.swift "$ROOT"/ios/SharingView.swift \
    "$ROOT"/ios/SharingStore.swift "$ROOT"/ios/SharingPages.swift "$ROOT"/ios/Pictures.swift \
    "$ROOT"/ios/Style.swift "$ROOT"/ios/Updates.swift "$ROOT"/ios/Invite.swift "$ROOT"/ios/TunnelManagerPolicy.swift \
    "$ROOT"/ios/VideoRenderer.swift "$ROOT"/ios/H264Stream.swift "$ROOT"/ios/TouchForwarder.swift "$ROOT"/ios/ControlOverlay.swift
printf '%s\n' 'PASS iOS app source typecheck as a debug build, with the picture pages'
