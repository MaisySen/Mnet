# Google Play internal beta readiness

Updated 2026-12-16 (version 17 section); the rest as of 2026-11-17. This is an engineering and submission-preparation checklist, not a compliance certification or permission to publish. Keep account identifiers, tester addresses, credentials and private artifacts out of this document.

## Full remote control: what changes in the Play answers

Added 19 December 2026 for the release that brings full remote control of a shared phone, which is version 21 (0.12.0). Enter these with that release, not before: earlier builds only tap and scroll.

- **Accessibility declaration:** the description to enter changes (see [Accessibility API declaration](#accessibility-api-declaration) below). A viewer with control can now tap, swipe, long-press and pinch with two fingers (live from Android 8; on Android 7 a gesture plays once the viewer lifts, at most two seconds of it), use Back, Home, Recents and the notification shade, and on Android 13 and later type into the text field that is open. The service gains `flagInputMethodEditor` (Android's input method for accessibility services, used only to type) and keeps `canRetrieveWindowContent="false"`: it does not read window content, receive accessibility events or read what a field holds.
- **Prominent disclosure and consent:** the in-app disclosure, the control question and its notification say what control now includes, in one sentence: "NAME will be able to tap, swipe, type and use Back, Home, Recents and the notification shade on this phone for this session. You can stop at any time. Viewing continues if you decline." The notification shade is named because opening it shows the person's notifications to the viewer.
- **Privacy policy:** the published policy at https://multies.si/mnet/privacy has its source in the Multies repository (`src/shared/legal-mnet-privacy.ts`). Until it is updated it says that the service only taps and scrolls and does not type text. The updated page has to be live before this release reaches testers. `docs/index.html` here is an earlier draft that is not published.
- **Data safety:** no new data type. What a viewer types goes from their device to the shared phone over the team's network and into the open field; Mnet does not keep it.
- **Demonstration video:** add a drag, a long-press, Back and Home, and typing into a field, after Allow control.

## Version 20 (0.11.0): what changes in the Play answers

Added 18 December 2026. Version 20 brings device permissions (who may see, view or control each device, Always allow) and returning to a session after leaving the app.

- **Privacy policy URL:** https://multies.si/mnet/privacy (a page of the Multies website, decided by the owner on 18 December 2026).
- **Data safety, App activity: App interactions (new, Yes).** A device that shares its screen reports each session to Multies: who viewed or controlled it, from which device, when it started and ended, the level, and whether it opened without asking. Collected: Yes. Shared: No (Multies keeps it on Fintex's behalf, and only the device's owner reads it). Processed ephemerally: No. Required. Purposes: App functionality; Fraud prevention, security and compliance. Kept 90 days.
- **Personal info: User IDs** and the other rows stay as below.
- **Permissions:** `USE_BIOMETRIC` (confirm it's you before Always allow and before opening a device that opens without asking) and `WAKE_LOCK` (keep the screen on while someone views a phone let in by Always allow). Neither needs a declaration form.
- **Accessibility declaration:** unchanged in purpose; a viewer with Always allow at Control can tap and scroll without a second question, only after the owner set that up at the phone.

## Version 17: Play Console answers

Added 16 December 2026 for version 17 (0.10.0, version code 17), the first release with sign-in through Multies. Each form below says what changes from the version 15 and 16 internal releases and gives the answer to enter. Internal-only testing is exempt from the Data safety section today, and no Data safety form was completed for the earlier internal releases. The answers are given in full so that they are ready when the audience widens; enter them now if Play Console asks. Where Play's definitions leave a choice, the answer discloses more rather than less. Answers this repository has no record of are marked "confirm in Play Console".

**What version 17 does with data that earlier versions did not**, read from the code:

- **Device name.** The phone's name comes from Android's device-name setting (`Settings.Global.DEVICE_NAME`), else its model, at most 40 characters (`MultiesClient.deviceLabel`). It goes to the Multies approval page in the browser (`deviceName`), to the Mnet control service at enrollment (`device_name`), into the control registry, onto the Multies Devices page of that workspace, and into the network map of the other devices of the workspace. It can contain the person's own name ("Sam's phone").
- **The person's name and workspace.** Multies answers each enrollment with the user's ID and name, the workspace's ID and name and an enrollment ID. The control service keeps them with the device. The other devices of the same workspace receive the owner's ID and name, the device name and the platform in their map and show them on Home. The phone saves its own workspace name, owner name, device name and the Multies address in app-private settings. Devices of other workspaces never receive them.
- **Sign-in through Multies.** The approval page opens in the browser; Mnet never receives a Multies password, cookie or token. The page gets the device name, a SHA-256 fingerprint of the device's public key, a PKCE challenge, a random state and `platform=android`. The browser returns a one-use code to `mnet://multies/callback`; the app sends it to the control service with its public key, device name, platform and a proof that it holds the private key, and the control service exchanges it with Multies. A QR add code takes the same route. A sign-in record (state, verifier, challenge, public key, device name and, after Allow, the one-use code) stays in app-private files for at most 15 minutes; it is removed at once when the sign-in finishes, is refused or is cancelled, and kept for Try again when a server cannot be reached. Every 60 seconds the control service asks Multies whether each enrolled device is still allowed, and tells Multies when one leaves or is removed.
- **The encrypted copy of the registry kept in Multies.** With `-state-store multies` the control service stores its whole registry (everything except connection endpoints: networks, devices and their credentials, names, owners, workspaces, keys, approvals and last-seen times) in Multies' database as one blob sealed with AES-256-GCM under `MNET_STATE_KEY`, which only the control host holds and which is never sent to Multies. Multies keeps the newest 5 generations and the newest of each of the last 7 days. Multies cannot read it.
- **The phone's local network addresses** (added in the device fixes after the 16 December device test). The phone now gives the engine its own IPv4 addresses on its Wi-Fi, Ethernet and mobile connections, read from Android (VPN connections, Mnet's own included, are left out), so that a computer on the same Wi-Fi can reach it directly instead of through the relay. They go to the control service with the public address STUN finds, and the control service gives them only to the devices of the same workspace. They are not stored in the sealed copy kept in Multies. The Data safety answers below do not change for them: Mnet uses them only to connect devices and never to work out where the phone is.
- **Direct connections between networks** (19 December 2026, not released). The engine also reports the phone's global IPv6 address, found with STUN over IPv6, and on a home network asks the router to forward its port (PCP, NAT-PMP or UPnP) and reports the forwarded address. Like the local addresses these go only to the devices of the same workspace and are used only to connect them; the Data safety answers do not change for them.
- Unchanged: STUN to Google and Cloudflare, DNS forwarding to the system resolver or 1.1.1.1, screen frames, gestures, chat and files sent device to device over WireGuard, no advertising or analytics SDK, Android backup off (`allowBackup="false"` with exclusion rules).

### Data safety

The full set of proposed answers. What version 17 adds is marked **new** or **changed**; the other rows are true of earlier versions as well.

| Question | Answer |
| --- | --- |
| Does your app collect or share any of the required user data types? | Yes |
| Is all of the user data collected by your app encrypted in transit? | Yes. HTTPS to the control service and Multies; WireGuard between devices. |
| Do you provide a way for users to request that their data is deleted? | Yes. In the app, Settings, then Sign out removes the device from the registry; anything else by email to contact@fintex.au. |

| Data type | Collected | Shared | Processed ephemerally | Required or optional | Purposes |
| --- | --- | --- | --- | --- | --- |
| Personal info: Name (**new**) | Yes | No | No | Required for joining through Multies; not used for an invite join | App functionality; Account management |
| Personal info: User IDs (**new**: the Multies user ID and enrollment ID kept with the device) | Yes | No | No | Required for joining through Multies | App functionality; Account management; Fraud prevention, security and compliance |
| Device or other IDs (**changed**: now also the device name and the fingerprint of the device key sent to Multies) | Yes | No | No | Required | App functionality; Fraud prevention, security and compliance |
| Location, Financial info, Health, Contacts, Calendar, Audio, Photos and videos, Files and docs, Messages, Web browsing, App activity, App info and performance | No | No | | | |

Why "Shared: No". The device name and the person's name reach other members of the same workspace because the person joined that workspace's network; Play does not count a transfer the user starts and expects as sharing. The registry copy in Multies is sealed with a key Multies does not hold, and Multies stores it on the operator's behalf. Multies is the source of the person's name and workspace, not a recipient. If Fintex does not operate the Multies service, record Multies as a service provider in the privacy policy (it is named there already). Screen frames, gestures, chat and files go from device to device encrypted with WireGuard, through the relay at most, and are not readable by the operator, so they are not listed as collected; revisit this if the operator ever stores session content.

### App access

Changed. Version 17 opens on Welcome and needs a Multies workspace or an invite before any page beyond Welcome and Settings is reachable.

- Answer: **All or some functionality is restricted.**
- Instructions to enter: "Mnet connects devices of one team. To review it, tap Have an invite link? on the first page, paste the invite link below and tap Continue, then Join, then Continue on the page that explains the VPN, and OK on Android's prompt. Home then lists a second test device, whose screen you can ask to see. To review sign-in with Multies instead, tap Continue with Multies and sign in with the review account below."
- Credentials: a reusable review invite link for a dedicated review network with one always-on test device, and a review Multies account in a review workspace. Create both just before submitting and enter them only in Play Console, never in this repository.

### Store listing and release notes

Changed: the short description, the full description and the release notes in [the store text](PLAY-LISTING.md), and new screenshots from version 17. App name unchanged (Mnet). Category: confirm in Play Console; this repository has no record of the one chosen.

### Privacy policy

URL from version 19 (0.11.0): https://multies.si/mnet/privacy, a page of the Multies website (decided by the owner on 18 December 2026). Earlier versions linked https://maisysen.github.io/Mnet/, which is not published. The text below describes `docs/index.html`, the earlier draft. Its content changes in version 17: the new section "Joining through Multies" and new sentences on the sign-in record, what teammates see, the sealed registry copy in Multies, signing out and Multies' own records. Publish the updated page before the version 17 release reaches testers; it says version 17 and is dated 16 December 2026. The [archived review draft](android-privacy-notice-draft.md) is not used.

### VPN service declaration

Changed only in the description; the answers are the same.

- Does the app use the VpnService API? **Yes.**
- Is VPN the core functionality of the app? **Yes.**
- Description to enter: "Mnet uses VpnService to connect the devices of one team on a private network. A person joins their team's network by signing in with Multies or with an invite link. The VPN routes only the team's private addresses (100.64.0.0/10) and the address of Mnet's own DNS resolver, which it sets as the phone's DNS server while connected. That resolver answers the team's device names and passes every other name lookup, including other apps' lookups, to the phone's usual resolver, or to Cloudflare 1.1.1.1 when there is none, which then sees those names. All other traffic of other apps is not routed through Mnet. Traffic between the team's devices is encrypted with WireGuard, directly or through Mnet's relay, and includes screen sessions the person allows. Mnet does not use any traffic or lookups for advertising or monetisation and does not store browsing data. Before Android's VPN prompt the app shows a page explaining this, with Not now and Continue."

### Accessibility API declaration

Changed in when the app asks and in the demonstration, and for full remote control (19 December 2026) in what the service does.

- Is the app an accessibility tool? **No.**
- Description to enter, from the full remote control release: "Mnet's accessibility service lets a person who shares their screen allow a teammate to control it. It is used only while the phone is sharing its screen and the person has allowed control for that session. When a viewer asks for control, a question opens on the shared phone: 'NAME wants to control your screen', saying 'NAME will be able to tap, swipe, type and use Back, Home, Recents and the notification shade on this phone for this session', with View only and Allow control. Only when the person taps Allow control and the service is off does Mnet explain the service and offer to open Android's Accessibility settings. The service dispatches the teammate's touches as gestures (tap, swipe, long-press, two-finger pinch; on Android 7 a gesture plays once the teammate lifts, at most two seconds of it), performs Back, Home, Recents and opening the notification shade, and on Android 13 and later types the teammate's text into the field that is open, through the input method Android gives accessibility services. It does not read window content, receive accessibility events or read what a field holds. Screen images come from Android's separate screen capture permission. Declining keeps the VPN, viewing and screen sharing working without remote control. The person can take control back or stop sharing at any time; any finger the teammate holds down is let go at once, and on Android 7 a gesture already playing finishes within two seconds."
- Description for builds before that release (tap and scroll only): "Mnet's accessibility service lets a person who shares their screen allow a teammate to tap and scroll on it. It is used only while the phone is sharing its screen and the person has allowed control for that session. When a viewer asks for control, a question opens on the shared phone: 'NAME wants to control your screen', with View only and Allow control. Only when the person taps Allow control and the service is off does Mnet explain the service and offer to open Android's Accessibility settings. The service dispatches tap and scroll gestures only. It does not read window content, receive accessibility events or type text. Screen images come from Android's separate screen capture permission. Declining keeps the VPN, viewing and screen sharing working without remote gestures. The person can take control back or stop sharing at any time."
- Demonstration video: record the release showing sharing started, a viewer asking for control, the question, Allow control, the explanation, Android's Accessibility settings, a remote tap, a drag and a long-press, Back and Home, typing into a field (Android 13 or later), taking control back and Stop. Use a review network with no real names or keys.

### Foreground service permissions

No change. `FOREGROUND_SERVICE_SPECIAL_USE` for the VPN service (`MnetVpnService`, keeps the team network running) and `FOREGROUND_SERVICE_MEDIA_PROJECTION` for screen sharing (`HostSessionService`, only while the person shares). Re-enter the same answers if Play Console asks for the new release.

### Forms that do not change

Ads: **No ads.** Advertising ID: **not used** (no `AD_ID` permission). Target audience and content rating: version 17 changes nothing they ask about except that people in a workspace now see each other's names; confirm the current answers in Play Console, as this repository has no record of them, and if the content rating questionnaire asks whether users can exchange content or see each other's personal information, answer yes (chat, screen sharing and names within a workspace). News, government, financial features and health apps: **No.** Account deletion: no in-app account creation; Mnet signs in with an existing Multies account, which is created and deleted in Multies. If Play Console asks for a deletion link, use the privacy policy's deletion section.

## Intended route

Mnet is Free in the intended existing account. The preserved signed code15 bundle was manually uploaded by the owner, then validated and published to the restricted internal track at22:27 Australia/Sydney on2026-11-17. Console shows Active and Available to internal testers. Only the single approved owner list is selected, containing one account. The test link was delivered privately; the invited account's opt-in and installation remain unverified. No service-account key, alternate account or API-write workaround was used.

Internal testing can begin before full store setup and supports up to100 testers, but this plan authorizes only one. It may not receive ordinary policy/security review and is not proof of Play Protect clearance. The12-testers/14-days closed-test rule concerns production access for qualifying personal accounts, not this initial internal test.

## Owner-internal upload/release path

The immediate path is supported Create app certifications, a valid upload-signed bundle, Play App Signing, the single approved internal tester and the actual console release validation. Internal testing can start before full app setup. A production listing, production-access closed-test requirements, physical/OEM/soak completion and a precisely known provider-log duration are not automatically owner-test upload gates. Those wider checks continue independently. A real console validation error or unsupported factual certification remains a gate.

The privacy policy is https://multies.si/mnet/privacy from version 19 (0.11.0). Earlier versions linked https://maisysen.github.io/Mnet/, which is not published. It states actual handling and manual-request/provider-retention limits without inventing a duration.

## Evidence and remaining work

| Gate | Verified state | Remaining work |
| --- | --- | --- |
| Account/app | Mnet exists as Free; code15 restricted internal release is active | Do not change unrelated apps or expand audience |
| Candidate | Upload-signed0.8.3-dev/code15 AAB validates; SHA256 b8abf192457c4a02bd652e347024d764869ae1fb6aaa3105afe7c34d436aeae3; all4ABIs have16KiB ELF LOAD alignment | Play processed the upload and reports16KB support; this is not16KiB-device runtime proof |
| Signing | Automatic Play app-signing key differs from earlier sideload signer | Do not change keys or promise in-place sideload upgrade |
| Runtime | Actual target36 API34/36 matrices pass at8def887 and2ddb11e, including independent-app traffic, reconnect, capture/control and stop | Earlier intermittent failures, physical/OEM/radio/reboot/soak remain open; some screenshot frames are not final visual proof |
| VPN/privacy | Separate first-connect disclosure, decline/save refusal and background service acceptance gate; published policy and explicit in-app link | Apply truthful declarations if Console requires them; no exact provider-log duration invented |
| Export | Owner confirmed bounded Australian private-sector internal-development facts; narrow route assessed before Create app | Preserve owner-only purpose and restrictions; not general worldwide clearance |
| Audience | Only the approved owner list with one account is saved and selected | No additional testers or public launch |
| Upload/release | Owner upload completed; Console validation passed with two optional symbol/deobfuscation warnings; restricted release available to internal testers | Owner-account opt-in/install, propagation and physical-device behavior remain unverified |

## Source-backed disclosure inventory

This inventory guides review; it is not a completed Data safety form. Internal-only tests are exempt from the Data safety section under current help, but privacy obligations and truthful app declarations remain.

- `android/.../MainActivity.java` and `MultiesClient.java` store the control server, network, enrollment key (invite and manual joins), device name and, for a Multies join, the Multies address, workspace name, owner name and device name in private SharedPreferences. The exit-node value is always saved empty: that feature does not exist. `MnetVpnService.java` reads these for connection. Private app storage is not a claim of hardware encryption or absence of data.
- `mobile/mobile.go` and `internal/daemon/state.go` store private node key/join identity under the app-private state directory. Never publish those files or logs containing them.
- The control plane handles device names, public keys, assigned and underlay IPs/endpoints, node credentials, approval and network topology. OIDC paths can handle email, subject and display name. Review `internal/control/store.go`, `oidc.go` and actual operator configuration.
- NAT traversal sends STUN binding requests to configured public Google/Cloudflare STUN servers. Those providers can observe source IP/port and discovery metadata; they are additional data recipients, not hidden by mesh payload encryption.
- WireGuard encrypts payloads between endpoints, including when relayed. The operator/relay can still observe traffic and connection metadata. Do not claim that encryption hides all metadata or protects a compromised endpoint.
- Hosted sessions transmit screen frames and accept remote gestures after the applicable permissions/consent. Viewer endpoints can see shared content. Session chat/files and optional recording/storage differ by platform; verify enabled Android code paths before making any universal retention claim.
- The AccessibilityService is not a disability-support tool. It ignores accessibility events/window contents, dispatches gestures and global actions (Back, Home, Recents, Notifications), and from the full remote control release types into the open field through its input method on Android 13 and later, without reading what the field holds. Screen frames come through separate MediaProjection consent, not accessibility text extraction. These distinctions must remain clear in listing, disclosure, video and declarations.

The detailed [Android privacy evidence](android-privacy-evidence.md) separates current platform data paths, new backup exclusions, operator retention/deletion gaps and unverified features.

See the [submission evidence pack](android-submission-evidence.md) for current runtime/signing results, draft declaration basis and the restricted-binary export decision table.

## Declaration preparation

Before Create app, the console requires a Developer Program Policies confirmation and an export-law certification, including software with encryption functions. Do not treat draft creation as legally empty preparation. Record a supported factual basis first.

For accessibility, use the non-accessibility-tool route, describe actual remote-control gestures, separate disclosure and decline effects. Do not set the disability-tool flag to avoid review. For VpnService, describe the mesh VPN/network tool purpose and actual encryption path. A demonstration video must show the real app flow and complete disclosure, not a simulation presented as device evidence.

Export research established that the2021 rule removed notification for standard-crypto public-source/beta software, with non-standard cryptography retaining notification. Public-source availability alone does not answer every restricted-binary question. The alternative740.9(c) beta exception has importer statements, transfer restrictions and post-test disposal conditions. No filing, tester obligation or final legal classification has been made.

## Wider validation work, alongside the internal release

1. Repeat final target36 candidate runtime proof, including consent/capture/input. Preserve the earlier intermittent TCP failure and physical-device gaps rather than treating one green matrix as universal reliability.
2. Finish final-binary data-flow/policy/export evidence, privacy text and declaration/video drafts. Escalate only an unresolved substantive certification, not routine preparation.
3. Free pricing and the exact sole tester are already resolved. Do not ask them again.
4. Create the intended app draft only with supported declarations. Inspect signing/enrollment and final AAB before upload.
5. Configure only the approved internal tester audience and release. Verify final console state and tester link without claiming production publication or security clearance.

## Current sources

- https://support.google.com/googleplay/android-developer/answer/9845334?hl=en
- https://support.google.com/googleplay/android-developer/answer/14151465?hl=en
- https://support.google.com/googleplay/android-developer/answer/11926878?hl=en
- https://support.google.com/googleplay/android-developer/answer/10964491?hl=en
- https://support.google.com/googleplay/android-developer/answer/12564964
- https://support.google.com/googleplay/android-developer/answer/113770?hl=en
- https://developer.android.com/guide/practices/page-sizes
- https://www.ecfr.gov/current/title-15/subtitle-B/chapter-VII/subchapter-C/part-742/section-742.15
- https://www.ecfr.gov/current/title-15/subtitle-B/chapter-VII/subchapter-C/part-734/section-734.7
- https://www.ecfr.gov/current/title-15/subtitle-B/chapter-VII/subchapter-C/part-740/section-740.9
- https://www.federalregister.gov/documents/2021/03/29/2021-05481/wassenaar-arrangement-2019-plenary-decisions-implementation-of-other-changes-to-the-commerce-control
- https://bestpractices.linuxfoundation.org/regulatory/export/non-standard-cryptography.html
