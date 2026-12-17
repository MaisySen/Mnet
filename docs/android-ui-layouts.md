# Android screen layout checkpoints

19 November 2026. Implemented application screens, not a separate web mockup.

## Who can use this phone, 18 December 2026

This section is current where it disagrees with the ones below. It follows the device permissions contract and the owner's approved permissions prototype (the prototype on the permissions prototype branch, at its "the owner's decisions on permissions" commit), with the owner's five decisions over the prototype.

**Home.** My devices, then **Shared with me**: only what someone shared with this person, one group per person. Each device says what this person may do with it: "Online · See only", "Online · View only" or "Online · Control". A device that may only be seen is listed (the status's `seen` list included), its sheet's View screen is off, and the line under it says "You can see this PC is there. To view it, ask Maya." A device this person may do nothing with is never listed, and in a workspace a missing or unknown value counts as nothing. A network joined with an invite has no permissions and lists every device as before. With nothing shared yet: "Nothing shared with you yet." and "When someone shares a device, it appears here." The button at the foot is **Show my screen now** (the owner's decision 3). Cards at the top: "Always allow is paused" with Turn back on, "Screen sharing has stopped" with Start sharing ("This phone restarted." is added only when Android's own count of starts says so), a session that "Opened without asking" (the owner's decision 4) with See history and a close button that marks it seen, and "Pixel 7 joined your account" with It was me and It wasn't me. This phone's row reads "This phone · Always allow on", "· Always allow paused" or "· Sharing stopped", and opens this phone's own page.

**Viewing something that opens without asking.** Its sheet says "Opens without asking. You only confirm it's you." View screen first asks Android for a fingerprint, face or the screen lock, and only after Android says the person confirmed may the connection say so to the device, within 60 seconds and only for that connection. A phone with no screen lock says "This phone has no screen lock, so someone there has to tap Allow." and asks as usual.

**This phone's page.** The device's name, then "Who can use this phone": My devices, each person or device by name, and Everyone in the workspace, each with "Control · Ask me", "View · Always allow, until 3:00 pm" or "See only", and Share with someone. "Nobody else in Fintex can open this phone." when that is so. "When nobody is there": Always allow, with what it is doing ("Off. Someone here taps Allow each time.", "On for Sam.", "Paused for Sam.", or that the workspace does not allow it), and the plain sentence about Android: screen sharing has to be left on, again after a restart. When the engine has had no clear word from its server for a while it suspends Always allow; the page then says "On hold for Sam. Until Mnet is reachable again, someone here taps Allow.", this phone's row on Home says "Always allow on hold", and the sharing page and its notification say that everyone is asked until Mnet is reachable again. Then History and Details. Share with someone lists People (and Everyone), then One of my devices (and All my devices). Choosing one shows See, View and Control, one sentence about what that allows, and Share. A grant's sheet changes the level, chooses Ask me or Always allow, and has Stop sharing with Sam. Taking access away counts at once, offline too; giving more needs Multies, and offline the page says "You're offline. You can take access away now. Giving more has to wait." Raising a grant that has Always allow asks for the fingerprint, face or PIN again. When a person with Always allow has a device it does not cover, a card says "Sam has a new device" with Include it. When notifications are off and Always allow is on, a card says so, because nothing else would tell the person when someone opens the phone. An older server says "Not available yet. Try again later." with Try again; the device list on Home still works for one's own devices.

**Always allow.** For one person or one of one's own devices, chosen by name. "Sam can view this phone without asking, even when nobody is there." View or Control, and Until: 1 hour, Today, A date (with a Last day picker), and, for one's own devices only, Until I turn it off (the owner's decision 2). A person's last day is the latest day whose end is at most 90 times 24 hours away, which is what the engine accepts; one's own devices can run to a year. Turn on (with a fingerprint picture) asks for notifications once if Android 13 has not been asked, then for the fingerprint, face or screen lock, then Android's own screen sharing prompt when sharing is not on yet, and only then asks Multies. A phone without a screen lock says so and the button stays off.

**History.** "Who used this phone.", a day at a time: the person (or, for one of the owner's own devices, the device), "Viewed · 12 minutes", "Controlled · 5 minutes, stopped here", "Viewing now", the time, and "Opened without asking" for a session nobody here allowed. A new phone whose joining is not yet confirmed on an older one says where to confirm it.

**Being viewed.** Sharing goes through the engine's StartSharing. A session that opened without asking is shown at once: the bar on Home says "Sam is viewing. Opened without asking." with Stop, and an urgent notification says "Sam is viewing this phone", "Opened without asking. Tap Stop to end it and pause Always allow.", with Stop. Stop ends the session with a pause of Always allow (EndActiveSession with pause), also when the viewer is away; sharing that was left on for Always allow stays on for the next one, and sharing started with Show my screen now stops as before. After Stop with Always allow on, a sheet says "Sam was disconnected" with Turn back on and Keep paused. Control that Always allow covers starts allowed by the engine; this phone lets taps through only while Mnet Accessibility is on, and otherwise tells the viewer a setting must be turned on first. A viewer who left without saying goodbye is shown as "Bidur is away. They can come back until 23:45." with Stop, on Home, on the sharing page and in the notification. When Android stops screen sharing that was left on for Always allow, a notification says "Screen sharing has stopped".

**Viewing and coming back.** Leaving the app, locking the phone or rotating it does not end a session: the app tells the other device it is away, and on return either carries on or comes back to the same session with the device's one-use ticket, which lives in memory only. Meanwhile the last picture is dimmed with "Coming back…" and End. Only "The session ended." from the other device is final, with Ask again; any other answer keeps the ticket and is tried again quietly until 10 minutes after the drop, and then the page says "The session ended." too. Nothing asks the other device again by itself. Only End (and Back, which is the same) says goodbye. The picture is kept out of the recent apps view (Android 13 and later: no recents snapshot; earlier: a secure window, which also blocks screenshots of the viewer).

**Settings.** Device name opens a sheet, "Name people see", with Cancel and Save, for a phone in a Multies workspace.

**Checked.** Plain JVM tests for when Always allow ends (hour, today, a date, the 90 day limit, daylight saving, the words) and when a confirmation counts (60 seconds, only for the dial that asked, never after a clock goes back). Robolectric tests for reading the device view (whatever is odd gives nothing), each Home row and sheet line, the cards and their sheets, the device page, the Always allow page, the host's sharing callbacks and Stop, and the viewer's away, back and coming back. The accessibility check now covers this phone's page, a grant sheet, Always allow and History. Pictures in light, dark and large text come from the actual-resource layout render (`permissionsStandard`, `permissionsDark`, `permissionsLargeText` in LayoutRenderTest).

**Seen with real engines.** Two Android 16 (API 36) emulators on one computer, a local control server on loopback and an invite network (not a workspace, so no permission rows), the app and engine of this branch: sharing through StartSharing with Android's screen sharing prompt, asking and allowing, viewing; the viewer leaving the app made the sharing phone say "… is away" with "They can come back until 12:52 am" on its page and in its notification, and coming back carried on without a new question; the recent apps card of the viewer showed no picture; stopping the control server left the viewer on "Coming back…" over the dimmed picture; End ended the session at the other phone at once. Not seen with real engines: anything that needs Multies with permissions (Home with access, this phone's page with real data, Always allow, a session that opened without asking, the fingerprint, face or PIN step).

**Where the app differs from the prototype.** Another of one's own devices has no "Who can use this PC" page or history on the phone: the engine gives this phone only its own list and history, so its sheet says what this phone may do with it. The "left" and "turned off Always allow" notices are not in the device view and are not shown. The workspace's own words for a forbidden Always allow cannot name an admin, so the page says "A workspace admin can change it in Multies." Control is "watch, tap and scroll" on this phone, as Mnet's Accessibility service only taps and scrolls. Show my screen now keeps the app's model, where the viewer asks and this phone allows.

## Mnet's own icons, 18 December 2026

This section is current where it disagrees with the ones below. Mnet now has its own identity, the Portal kit in `brand/mnet`, where it used the Multies mark before. Where a page shows the app's logo (Welcome, the Being viewed page) it is the Mnet mark: charcoal corners and an orange chevron on a light page, white corners in dark mode (`mnet_mark`). The launcher icon is adaptive on Android 8 and later, with a monochrome layer for themed icons, and the kit's rounded tile as PNGs on Android 7. Notifications and the status bar show the white one-colour mark (`mnet_notification`). The vectors are written from the kit's SVG path data by `scripts/render-mnet-brand.py`. Continue with Multies, its blue buttons and every Multies colour are unchanged; orange is only ever inside the mark.

## The approved prototype's look, 16 December 2026

This section is current where it disagrees with the ones below. The pages now follow the approved design prototype. The icons are the prototype's stroke icons as vector drawables, tinted in code; nothing new is bundled and no library was added.

**Welcome.** The Mnet mark, "Mnet", the line "Your team's devices, one tap away" and a small sample list of three devices (Sam's phone, Office laptop, Priya's PC). The sample is a picture: TalkBack skips it and it is never real data. **Continue with Multies** and "Have an invite link?" sit at the foot of the page within reach of a thumb. A small Advanced button at the top right opens Settings, so manual setup is still reachable before joining. With the invite open, the tile and name stay, the card is headed "Join with an invite link", and Continue with Multies becomes a secondary button.

**Home.** A status pill with a dot ("Connected · Fintex", "Connecting…", "Offline · Fintex"), and Refresh and Settings as round icon buttons. My devices and Team are white rounded groups. Each device row has a picture for its platform as the Multies Devices page draws it (a phone for Android and iOS, a laptop for Windows, Mac and Linux, a neutral device for anything else), its name, a dot with Online or "Last seen 2h ago", and a chevron; offline rows are faded. While Mnet is offline, paused, or its map has run out, no row says Online: each says "Status unavailable", and in the device sheet View screen is off with the reason under it. Each person in Team has a heading with their initial in a coloured circle and their device count. A device opens a sheet from the foot of the screen with View screen, Copy address and Details. "Only this phone so far." has a small picture and Add a device, which opens the Multies app's own devices page (`/app/devices`).

**The explanation before Android's VPN prompt.** "One last step", the one sentence, and four short points that carry every fact of the Google Play disclosure. The full wording is one tap away under Details. Not now and Continue sit side by side at the foot. An invite and manual setup now show the same page instead of the old dialog: their details wait in memory, Continue records the disclosure and saves them, and Not now saves nothing and returns to Welcome.

**State pages.** A picture in a soft circle, one sentence and one button at the foot: removed, switched off, the VPN permission, can't reach Multies and the rest of the states listed below. A longer sentence, such as why an invite was refused, is set smaller than a short one. The Settings button stays at the top right, so Sign out is never out of reach. Offline is a line under the status pill on Home, and this phone's row then reads "This phone · not connected".

**Settings.** A back arrow and the page name, then groups: This phone (device name, workspace), Mnet (the on and off switch and notifications, drawn as the prototype's switches), Advanced and Privacy and support, and Sign out in red. Advanced holds Invite link, Manual setup and Technical details. Sign out asks in a sheet at the foot of the screen.

**Viewing.** Asking is a page of its own: the person's initial in a ring, "Asking Sam…", the device's name and Cancel. While viewing, the page is black and the picture fills it under one slim bar that stays at the top: End in red, the device's name with the picture's quality ("Good" in green or "Slow" in amber), and Ask for control. With control allowed the button turns white and the picture gets a green edge. One quiet line under the picture says what control allows, and the session chat opens from a small button below it. The page names the person and the device, never a raw network name.

**Being viewed.** The request is a full page: the Mnet mark at the top, the person's initial in a large circle, "Sam wants to see your screen", the device and workspace, "Sam can see your screen but can't control it.", and Decline and Allow at the foot. While someone is viewing, Home has a blue bar at the top, "Sam is viewing", with Stop. Share my screen has a back arrow, a picture of the state, the one option before starting, remote control and session activity, and Start hosting at the foot. While sharing, the option before starting is gone: the page says "Sam is viewing" (or "Sam has control", or "Sharing is on" before anyone views), one sentence with the person's name, and Stop at the foot.

**A request for control.** When a viewer asks for control, the question opens by itself as a sheet at the foot of the screen: "Sam wants to control your screen", "Sam will be able to tap and scroll on this phone for this session. You can stop at any time. Viewing continues if you decline.", with View only and Allow control. On Home, the sharing page opens and asks. In another app, a notification leads to it. Nothing is decided without a tap, its answers ignore touches through anything drawn over them, and a request the viewer cancels or a session that ends closes the question. Android's Accessibility setting is asked about only when control is allowed and the setting is off; control then stays off until it is on and the viewer asks again.

**Dark mode.** Every page, the viewer and the sharing pages included, follows the system's dark mode with the Multies dark tokens. The status and navigation bar icons follow the page under them: dark on a light page, light on a dark page and on the black viewing page, set with the old flags and, from Android 11, the window's insets controller.

**Checked.** The framework tests and the raster tests (`sh scripts/render-android-layouts.sh`, now with dark pictures of the viewer, the sharing page and the request) pass. The app also ran on an Android 16 (API 36) emulator, built before the last fixes of the day (the request page, the sheets, Settings on state pages and the offline row were checked in the raster tests only): Welcome, Settings, Advanced with Manual setup, the VPN disclosure and Android's prompt, Home connected to a local control server, the device sheet, Share my screen in dark mode, and turning Mnet off and on again from Settings. That run found one fault the raster tests could not: a build with a Windows JDK 17 read the sources in the wrong character set and showed "Connected Â· fintex". The strings now use escapes and the build scripts read sources as UTF-8. The emulator fixtures under android/instrumentation now go through Settings, Advanced and Manual setup, and stop and start with the switch in Settings; their runner only runs on GitHub's Linux machines. After the changes of that day the hosted `android-emulator` run 49762712937 passed with them at API 34 and 36.

**Still different from the prototype.** The prototype shares a screen by picking a person and offering them the screen; the app keeps its model, where the viewer asks and the person sharing allows, because the other way needs changes to the protocol. The prototype's Device name row opens a rename page; the app shows the name only, because a Multies device is named in Multies. The control question keeps the words View only and Allow control rather than the prototype's Decline and Allow, so the answer says what happens to viewing. The prototype's control question says the viewer "will be able to tap and type on this phone"; the app says tap and scroll, because Mnet's Accessibility service only taps and scrolls (the prototype branch itself is unchanged). Share my screen still has a Review remote control button for pausing or taking back control, and an Open accessibility settings button for setting it up ahead of time.

## Mnet for Multies, 15 December 2026

This section is current where it disagrees with the ones below. It describes version 17 (0.10.0).

**Welcome.** The Mnet mark, "Your team's devices, one tap away", one primary button, **Continue with Multies**, and under it a quiet "Have an invite link?" that opens the invite field described below, unchanged. Continue with Multies asks the control server whether Multies sign-in is on, then opens the Multies approval page in the browser. While the server answers, which can take a minute when it was asleep, the card says "Connecting…". When the server does not offer Multies sign-in (an older server answers 404, or it says it is off), the invite field is the way in and Continue with Multies is not shown, so the app is never a dead end.

**Coming back from Multies.** The browser returns to `mnet://multies/callback`. The page uses it only for a sign-in this phone started, and the Go side checks it again. A declined sign-in is back on Welcome with nothing lost. An answer for another sign-in, the same answer twice or a malformed link changes nothing. A QR code from Multies opens `mnet://multies/add`; the page asks "Add this phone to a Multies workspace?" with Add and Not now before anything happens, because any app or web page can open that link.

**One explanation, then Android.** After joining, one card says "Android will ask to set up a VPN. That is how Mnet reaches your team's devices. Nothing else on your phone changes." The VPN data disclosure Google Play asks for is on the same card in smaller text. Continue opens Android's VPN prompt, and once that is allowed the connection starts with no further taps. Not now starts nothing.

**Home.** One line at the top: a green dot and "Connected · Fintex", "Connecting…", or "You're offline. Mnet will reconnect by itself." Tapping the line offers to switch workspace. Then **My devices**, which starts with this phone, and **Team**, one group per person, people with something online first, online devices first in each group, and "Last seen 2h ago" for the rest, greyed. Above eight other devices a search field appears. Pulling the page down refreshes the list; TalkBack offers the same as a Refresh action. Tapping a device opens a sheet with **View screen**, **Copy address** and **Details**; addresses and connection paths are only in Details. **Share my screen** sits at the bottom. There is no Connect button. Mnet starts the connection itself once it may, tries again when the phone's network comes back, and starts again after an app update. A connection that stopped with a reason shows that reason with Try again instead of retrying by itself. The notification's Disconnect switches Mnet off, like the switch in Settings, so it is not started again on the next return. Failure sentences on these pages use no network words.

**States.** Each is one sentence and, where something fixes it, one button: "Can't reach Multies right now." with Try again; "Only this phone so far." with Add a device; "No answer from Sam.", "Sam declined." and "Sam stopped sharing." with Ask again (in the viewer; "stopped sharing" when, after viewing, asking again finds Sam's phone on the network with nothing shared; a session Sam's phone closed while still sharing, or a connection that was lost, is asked again by itself); "Sam needs to turn on a setting first. Viewing continues." under the picture when Sam's phone cannot give control until Mnet's Accessibility service is on; "You no longer have access to Fintex." with Choose another workspace; "This phone was removed from Fintex." with Join again, shown when the control server answers that it no longer knows this phone, never for a pause or an outage; "Mnet needs the VPN permission to work." with Allow; a battery card once, with Open battery settings, after a connection ended without being switched off and only while Android's own Restricted battery setting is on for Mnet (Android 9 and later; the default Optimized setting is not a restriction); and "Mnet is switched off." with Turn on. While the control server cannot check Multies it pauses devices; the page then says "Connecting…" and "Mnet is checking with Multies. Your devices will be back in a moment.", keeps the list as it was, and starts again by itself. While the server is busy the page says "Mnet is busy. Try again in a moment." with Try again.

**Settings.** Device name, workspace with Switch workspace, the switch that turns Mnet off and on, notifications, Advanced (Invite link, Manual setup and Technical details, the last two moved here from the home page with the same behaviour), Privacy and support, and Sign out, which leaves through the existing leave path.

**Viewing and being viewed.** The viewer says "Asking Sam…" with Cancel, and has a slim bar with End, Ask for control and the picture as "Good" or "Slow". The host sees a full-screen request with the person's name and initial, Decline and Allow. While someone is viewing, the sharing page and the notification say "Sam is viewing" with Stop.

**Dark mode and access.** The pages follow the system's dark mode with the Multies dark tokens. Every control has words for TalkBack and is at least 48dp; AccessibilityTest checks each page at 360dp, at 1.3 times text and at 2 times text on a 320dp screen.

These pages were checked with the Robolectric framework tests and the packaged-resource raster tests (`sh scripts/render-android-layouts.sh` writes the pictures, in light and dark, at 390dp, at 320dp with 160% text and in landscape). The emulator run and the reworked fixtures are described in the section above.

## Leaving, the held invite and sharing after joining, 12 December 2026

This section is current where it disagrees with the one below.

**Leave this network.** "View connection details" is now offered on every device that has joined, connected or not, and the details card ends with "Leave this network". It asks once: "Leave NETWORK?", "This phone will stop being part of it. To come back you will need a new invite.", with Leave and Cancel. Leave stops the connection, waits for the engine to close, removes the membership on the server and on the phone, and returns to "Join with an invite". While that runs the card reads "Leaving..." and nothing else can be started. Consent to the VPN disclosure and the battery choice are kept. With Always-on VPN on for Mnet the app changes nothing and says: "Android Settings controls this always-on connection. Turn off Always-on VPN for Mnet in Android Settings, then tap Leave this network again." A leave that fails says so and keeps the membership. An invite for another network opened on a device that has joined now points here: "To move this one, tap View connection details, then Leave this network. After that, open the invite again."

**The invite is held, not shown.** After Paste, or after a valid link is typed, the field shows a summary such as "home on control.example.com" and the link itself is held in memory only. It is not written to the page's saved state, and neither is the key field under Advanced. Editing the summary lets the held link go.

**Share this screen.** The button appears only once the device has joined a network. Before that it could not work.

**Behind the page.** Reviewing, answering and stopping remote control, and starting and stopping hosting, no longer call the engine on the main thread; one worker thread does, in order. The VPN service tells the engine when the phone's own connection changes: a new or lost connection, or a different interface or address. What Android reports about a connection that was already there is not passed on.

Rendered on Robolectric API 33 from the production Views and packaged resources. They are not pictures of a phone. The flows themselves ran by hand on an Android 14 emulator that draws no pixels (see the 12 December entries in [status](STATUS.md)), and never on a phone. The checks for a phone, and what the person at it is asked to tap, are in [Checks on an attached phone](workflow.md#checks-on-an-attached-phone).

- [Details with Leave this network, 390x844](ui/android/invite/390-leave-button.png)
- [Details with Leave this network, 320x720 at 160% text](ui/android/invite/320-large-leave-button.png)
- [The leave question, 390x844](ui/android/invite/390-leave-question.png). Drawn in Robolectric's default theme, so its button colours are not the app's.
- [The leave question, 320x720 at 160% text](ui/android/invite/320-large-leave-question.png)
- [Held invite, 390x844](ui/android/invite/390-invite-held.png)
- [Held invite, 320x720 at 160% text](ui/android/invite/320-large-invite-held.png). At this size the summary wraps to three lines and breaks the host name inside a word.

The first-run, invite-field, Advanced and landscape error pictures listed below were drawn again without "Share this screen".

## Invite and device list, 11 December 2026

The home page now starts from one action and ends in a list of devices. This section describes the current pages. Where an older paragraph below disagrees, this one is current.

**First run.** The status card reads "Not connected" and "Join with an invite to get started." Its one primary button is "Join with an invite". Under the card are three quiet buttons: "Share this screen", "Advanced: set up manually" and "Privacy and support". Nothing else is on the page.

**Invite field.** "Join with an invite" opens one field, "Invite link", with "Paste" and "Continue". Paste reads the clipboard only when it is tapped. A link that is not a Mnet invite puts this sentence on the field, keeps what was typed and starts nothing: "That is not a Mnet invite link. Ask whoever invited you to send it again." The app reads `https://HOST/invite#n=NETWORK&k=KEY` and `mnet://invite?s=...&n=...&k=...` by the same rules as `internal/invite`. `android/tests/au/fintex/mnet/InviteTest.java` holds the Go table, including the hosts both readers refuse because they could mislead (a lookalike letter, a hidden direction mark, a bad port).

**One question.** A good link, typed, pasted or opened from another app, leads to one dialog: "Join NETWORK?", the server's host, the name this device will use, and "Only continue if someone you trust sent you this link." The buttons are "Join" and "Not now". The key is not shown. Nothing is saved until Join, and then the existing VPN disclosure and Android's own VPN request still follow. Declining the disclosure leaves nothing saved. An `mnet://invite` link can come from any app or web page, so opening one only ever asks. A device that has joined another network is told so and nothing changes: "This device is already on NETWORK. A device can be on one network at a time. To move this one, clear Mnet's storage in Android Settings, then open the invite again." The app has no button that leaves a network yet. That is open work. Details left behind by a first join that never worked do not count as a network the device is on: the next invite is asked as a plain "Join NETWORK?".

**A refused invite.** When the server refuses the invite or key of a device that has never joined, the status card says so and the primary button reads "Join with an invite" again, also after the app restarts, because the saved key can only fail again. A device that has joined before keeps "Connect".

**Devices on your network.** While connected, a card lists the other devices by name with "Online" or "Offline". A device that is online has a "View screen" button, which opens the viewer on that device and shows its name there. With no other devices the card says "No other devices yet. Add one from your network's dashboard." "Enter an address instead" opens the dialog for typing a name or address. A status arrives about once a second: the list changes only the rows that differ, so focus and a screen reader's place stay put. On a narrow screen or with large text the button sits under the name.

**Advanced and details.** The server, network, key and device-name form is under "Advanced: set up manually", closed by default, with its own "Connect with these details" button. There is no exit-node field. Addresses, connection paths and the engine's wording are in "Connection details", closed until "View connection details" (or approval or error details) is tapped, and closed again with "Hide details".

Rendered on Robolectric API 33 from the production Views and packaged resources, as described under Inspected pixels below. They are not pictures of a phone.

- [First run, 390x844](ui/android/invite/390-home.png)
- [Invite field open, 390x844](ui/android/invite/390-invite-field.png)
- [Invite field open, 320x720 at 160% text](ui/android/invite/320-large-invite-field.png)
- [The question, 390x844](ui/android/invite/390-invite-question.png). The dialog is drawn in Robolectric's default theme, so its button colours are not the app's.
- [Connected with a device list, 390x844](ui/android/invite/390-devices.png)
- [Device list, 320x720 at 160% text](ui/android/invite/320-large-devices-list.png)
- [Connected with no other devices, 390x844](ui/android/invite/390-devices-empty.png)
- [Advanced open, 390x844](ui/android/invite/390-settings.png)
- [Viewer opened from the list, showing the device's name](ui/android/invite/390-viewer-named.png)

The error text on a refused invite is an Android popup, which this capture does not draw. `MainActivityTest`, `AccessibilityTest` and `LayoutRenderTest` assert it is set.

## Journey and scope

This is the 19 November checkpoint. The home screen put connection state first, then distinct actions to view another device and share this screen, with manual connection settings in an expandable section. The section above replaces that journey. This work does not supply a workspace device registry, entitlement or a new integration policy.

The manual form's own button names a missing detail on its field. It does not save settings, mark the disclosure accepted, request VPN permission or start a service. After required details are present, the existing disclosure and Android VPN consent still apply. Auth-key text is masked. Field labels persist above entered values.

The sharing screen separates viewing from optional remote control and Accessibility. The existing view-only auto-accept option remains off by default and applies to the next hosting start only. Existing exact-request consent and control decisions are unchanged. Start/Stop availability follows service-owned running state. An app-local state notification asks the UI to re-read that state; log messages do not establish whether sharing is active. Stop hosting stays in a fixed footer while the rest scrolls.

## Viewer follow-up

The actual viewer now uses the same native screen/card/button styling. It has explicit connecting, waiting-for-screen, viewing, interrupted and missing-network states, a dark image canvas, an optional expandable chat section and a fixed End viewing footer. Control-request/cancel/allowed/paused/declined/revoked/unavailable states still come through the existing session/control gate. The host remains the control authority; a new appearance does not grant input.

The image canvas retains FIT_CENTER mapping and frame-readiness/gesture gating. A framework regression dispatches a completed tap and a multi-move scroll through the actual nested root: the tap sends one fake remote click, scrolling moves the local viewport without becoming remote input. Existing resize/cancel/revocation/late-publication tests remain passing. The first new scroll fixture contained only one move, which initiated parent interception but did not produce a subsequent drag delta; a realistic multi-move sequence passes. That failed fixture is not a passing scroll result.

The exit-node field has since been removed from the form. `VpnStartupConfig` still refuses a saved exit node, and the app saves an empty one.

## Inspected pixels

These are native Android View rasterizations on Robolectric API33 using actual production Activity/helper source and aapt2-packaged application resources. Go, VPN, Accessibility and service/peer state are isolated test doubles or explicit fixture state. The capture draws the actual scroll content at its measured viewport offset and the actual fixed footer. It does not draw Android system bars, a physical display or a real remote screen.

- [Home,390x844,100% text](ui/android/390-home.png)
- [Inactive sharing,390x844](ui/android/390-host.png)
- [Active sharing fixture,390x844](ui/android/390-host-active.png)
- [Setup bottom,320x720,160% text](ui/android/320-large-settings-bottom.png)
- [Sharing bottom,320x720,160% text](ui/android/320-large-host-bottom.png)
- [Error details,740x360 landscape](ui/android/740-land-error-details.png)
- [Viewer waiting for a screen](ui/android/390-viewer-waiting.png)
- [Viewer pending control](ui/android/390-viewer-pending.png)
- [Viewer allowed control](ui/android/390-viewer-allowed.png)
- [Viewer revoked control,320dp/160% text](ui/android/320-large-viewer-revoked.png)
- [Viewer chat lower controls,320dp/160% text](ui/android/320-large-viewer-chat.png)
- [Viewer without a network connection](ui/android/390-viewer-no-network.png)
- [Viewer paused control,landscape](ui/android/740-land-viewer-paused.png)

Viewer images that contain a picture use an explicitly labelled synthetic test bitmap, not a remote device or captured app. These images do not establish real screen quality, input precision or a working remote session.

Inspected hierarchy, wrapping, field labels, active/disabled states, lower controls and footer placement. The compact enlarged-text tests measure content larger than its viewport, scroll to its bottom and assert lower controls remain reachable. Single-line inputs retain horizontal editing instead of wrapping secrets/URLs across the form. Insets are covered separately by simulated framework tests; these images are not physical edge-to-edge, keyboard, TalkBack, color-calibration or OS permission acceptance.

## Reproduce

With JDK17, Maven, Python3 and Android SDK36/build-tools36.0.0:

```sh
ANDROID_HOME=/path/to/android-sdk MNET_LAYOUT_OUTPUT=/absolute/output sh scripts/render-android-layouts.sh
sh scripts/test-android-framework.sh
sh scripts/test-android-framework.sh vpn
```

`MVN` may select the Maven executable and `MNET_MAVEN_REPO` its dependency cache. The layout script builds a fresh isolated project with generated app resources. As of 11 December it runs 14 tests and writes 101 PNG views of home, invite, device list, setup, approval, managed, error, hosting and viewer states. It creates no APK, installs nothing and does not start a real VPN or contact the example device URL. The functional framework suite continues to use placeholder resources; only the layout suite packages the actual app resources.

At the viewer checkpoint, fresh local results are168 selected Activity/service/helper cases,78 VPN-service cases and nine layout fixtures, all passing. Full production Java compilation, resource packaging and min-API24 dex compilation also pass against a newly built current-Go four-ABI AAR, without APK signing or installation. Local API/always-on/projection/viewer/control-safety/log checks pass. These are not new emulator, physical-device, JNI, screen capture, control or release results.

Initial fixture setup failures were corrected before recording the passing evidence: invalid resource-qualifier order, a ServiceController used as AutoCloseable, scroll capture/focus ordering, and missing main-loop draining for the peer dialog on-show listener. An attempted application compile first used the checkout's stale AAR, which lacked already-existing control symbols; fresh current-Go bindings fixed the mismatch without an engine change. No failed attempt is counted as acceptance.

Normal general CI now runs the isolated actual-resource layout suite and retains only the synthetic PNG output. Passing render tests establish layout generation and measured geometry, not human visual acceptance. The linked images were inspected separately. The previously closed combined native acceptance workflow remains outside this work and is cancelled when app-path pushes trigger it.

## Remaining product work

iOS and desktop UI are separate remaining lanes. An invite link is now the way in on Android. Manual server, network and key setup stays under Advanced. The app cannot yet remove a saved connection, so moving a device to another network still means clearing the app's storage. Workspace integration stays deferred. Native device acceptance, signing, deployment, publication, retention and other policy decisions remain outside this checkpoint.


## Local Multies branding correction

The later19November correction replaces the independently chosen treatment with the actual Multies default identity and components. See multies-brand-alignment.md for pinned source provenance, local verification and remaining platform limits. Earlier images above remain historical layout evidence, not the current brand reference. Engineering-docs publication was subsequently approved. Current source and inspected synthetic pixels are published in the Multies brand/UI checkpoint; earlier images above remain historical. This does not release an app or deploy the hosted control service.
