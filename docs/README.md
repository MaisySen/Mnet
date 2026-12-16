# Mnet documentation

- [Three distinct tools: implementation, authority and completion gates](three-tools.md)
- [Mnet read-only native device window](device-window.md)
- [Remote Desktop current-peer native chooser](desktop-peer-chooser.md)
- [Shared Desk offline arrangement inspector](shared-desk-layout-viewer.md)
- [Remote Desktop native view-only viewer](desktop-native-viewer.md) and [separate pointer entry](desktop-pointer-viewer.md)
- [Shared Desk: independent Linux engine slice and remaining gates](shared-desk-engine.md)

These documents describe a development project, not a production-readiness guarantee. Start with the status page before installing or relying on a feature.

| Document | Owns |
| --- | --- |
| [Multies brand and UI recovery](multies-brand-alignment.md) | Current implemented screens, inspected synthetic previews, source provenance and open platform limits. |
| [Project status](STATUS.md) | Source, released artifacts, last deployment verification, evidence and open work. |
| [Verification workflow](workflow.md) | One path from audit to release: failing test, fix, `scripts/verify.sh`, hosted CI, device acceptance and release build, with what each stage proves and does not prove. |
| [Product scope](product-scope.md) | Desired account/device/startup experience and current platform gaps. |
| [Operations](operations.md) | Setup, local state, service operation, authentication, joining through Multies, state held by Multies, routing limits and recovery. |
| [Releasing Mnet for Multies](RELEASE-MULTIES.md) | The order of the Multies, control server and app steps, how to check each and how to undo it. |
| [Multies boundary](multies-boundary.md) | What goes through Multies for real (enrollment, checks, stored state) and the person-scoped parts that remain inactive. |
| [Android screen layouts](android-ui-layouts.md) | The app's pages as built, the pictures of them and what differs from the design prototype. |
| [Architecture](architecture.md) | Components and trust boundaries. |
| [Private native file decision](file-native-decision-ownership.md) | Exact original Go request, successful Done versus cancellation, real-mux tests and absent public/native route. |
| [Export-selection release](file-export-selection-release.md) | Actual receiver ownership from approved selection through pre-open failure and terminal cleanup. |
| [Android document-selection ownership](android-document-selection-ownership.md) | Disabled exact-offer native routing, Activity/grant lifetime, framework evidence and open bridge/UX gates. |
| [Android document-output preparation](android-document-export-preparation.md) | Disabled Java-owned adapter, fake-provider evidence and unresolved integration/provider gates. |
| [Session layer](session-layer.md) | Protocol, host authorization, queue/stream limits and file publication. |
| [Session reliability](session-reliability.md) | Reproduction commands, baseline failures, fixes and loss-test limits. |
| [Native platform validation](native-platform-validation.md) | Exact platform checks and physical-device gaps. |
| [Scale testing](scale-testing.md) | Dated synthetic measurements, methods, raw benchmark references and limits. |
| [Releases and development history](RELEASES.md) | Shipped test versions and historical work, not a current feature guarantee. |
| [Google Play readiness](google-play-readiness.md) | Internal-beta route, source-backed disclosure inventory, the Play Console answers version 17 changes, and unresolved owner decisions. |
| [Owner-internal test scope](owner-internal-test-scope.md) | Restricted development-test boundaries, narrower export route and verified hosting/privacy facts. |
| [Android submission evidence](android-submission-evidence.md) | Actual runtime/signing evidence, declaration drafts, operator-policy gaps and export-route facts. |
| [Privacy-request handling review draft](privacy-request-handling-draft.md) | Proposed identity checks, exact-record effects and operational gaps; no adopted SLA or live deletion. |
| [Android privacy notice review draft](android-privacy-notice-draft.md) | Candidate wording with explicit operator/retention/deletion publication gates; not an adopted policy. |
| [Android privacy evidence](android-privacy-evidence.md) | Android source data paths, backup controls, retention boundaries and unresolved operator-policy facts. |
| [Android store text](PLAY-LISTING.md) | Short and full description and release notes for version 17. |
| [Android installation and Play Protect](android-installation.md) | Current install blocker, minimum permissions, consent and supported review/testing route. |
| [Android emulator integration](../android/instrumentation/README.md) | Actual APK/JNI/VPN with a real peer on disposable API 34 and 36 emulators; fixture controls and physical-device gaps. |
| [Android framework guide](../android/framework-tests/README.md) | Current simulation matrix, run command, explicit fakes and device/JNI gaps. |
| [iOS source guide](../ios/README.md) | Source integration, toolchain and remaining signing/device validation. |

## Keeping documents current alongside code

A feature change must update its owning guide, regression commands and open limitations. A release must also update STATUS and RELEASES with the exact source, artifact version and verification layer. Do not infer deployment from a source push or infer physical-platform support from cross-compilation.

Keep measurements and failures as dated history. Add a correction or a newer result instead of rewriting an old benchmark as though it used the new implementation. Link to evidence when a status changes. Never commit tokens, private keys, enrollment keys, local-state files or raw credential-bearing logs.
