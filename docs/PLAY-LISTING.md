# Android store text, version 17

Updated 16 December 2026. Text for the Play Console store listing and the version 17 release (0.10.0, version code 17). Mnet is still a test release on the internal track; this text does not widen the audience. The answers the forms need are in [Google Play readiness](google-play-readiness.md#version-17-play-console-answers).

Play's limits: app name 30 characters, short description 80, full description 4000, release notes 500 per language. The counts below were checked against the text as written here.

## App name

Mnet

## Short description (66 characters)

Your team's devices, one tap away. Connect with your Multies team.

## Full description

Mnet connects the phones and computers of your team, so you can reach them, and see a teammate's phone screen when they share it and allow you.

Sign in with Multies
Choose Continue with Multies, allow this phone on the Multies page, and you are connected to your workspace. Or scan the QR code that Add a device shows on the Devices page in Multies. There is nothing to type: no server, no network name, no key.

Your team in one list
Your own devices come first, then your teammates' devices under their names, with who is online and when the others were last seen. Devices of other workspaces never appear.

See a screen, with permission
When a teammate shares their phone's screen with Share my screen, tap their phone and choose View screen. They are asked on their phone and decide. Viewing never gives control: control is asked for separately, and the person sharing can take it back or stop at any time. You can share your own screen the same way. Screens of computers cannot be viewed in this version.

Private by design
Traffic between your devices is encrypted with WireGuard. Mnet carries only traffic for your team's devices, plus name lookups, which it answers for your team's devices and passes on to your usual resolver for everything else. The rest of your internet is left alone. Nothing is used for advertising. Before Android asks to set up the VPN, Mnet explains in plain words what it does.

When someone leaves the team
If a person is removed from your workspace in Multies, their devices lose access within about a minute.

Good to know
- You need a Multies workspace, or an invite link from whoever runs your network.
- Sign-in with Multies is on Android. Computers join with an invite link.
- After a quiet spell the first connection can take up to a minute while the service wakes.
- This is a test release. Do not use it for sensitive traffic or important files yet.

Mnet is provided by Fintex Australia Pty Ltd (ABN 60 688 406 108), New South Wales, Australia. Contact: contact@fintex.au.

## Release notes, version 17 (431 characters)

Sign in with Multies: choose Continue with Multies, allow this phone, and you are connected to your team. Or scan the QR code from Devices in Multies.
See your team's devices by person, with who is online.
When a teammate shares their phone's screen, ask to see it; they allow it on their phone. Control is asked for separately.
A new look with dark mode, and Settings for switching Mnet off or signing out.
This is a test release.

## For the release with full remote control

Not part of the version 17 text above, whose claims are about version 17. When the listing is next updated for the release that brings full remote control, the paragraph "See a screen, with permission" says what control is, after "control is asked for separately": "With control, a teammate can tap, swipe, long-press and pinch on your phone, use Back, Home, Recents and the notification shade, and type into the field that is open (Android 13 or later). Any finger they hold down is let go the moment you take control back; on Android 7, where a gesture plays once they lift, one already playing finishes within two seconds." Count the description again against Play's 4000 characters, and check each claim against that release as built.

## Before using this text

- Screenshots must come from version 17: Welcome, Home with a team, the device sheet, the request to see a screen, and Settings. The layout pictures come from `sh scripts/render-android-layouts.sh`, and the [layouts guide](android-ui-layouts.md) describes the emulator screenshots. Do not show real names, addresses or keys.
- Every claim above is true of version 17 as built, tested on emulators and covered by the code's tests, including a one-computer test with the real Multies and control servers that passed on 16 December 2026. The live Multies and hosted control server have not run it yet; do not publish this text beyond the internal track until they have.
- The Play icon (512 x 512) and feature graphic (1024 x 500) are in `brand/mnet/store`, made from Mnet's Portal kit; the old blue graphics in `store-assets` were removed. Screenshots taken before 18 December 2026 show the Multies mark as Mnet's logo and need taking again.
- The older text (Android 0.8.2 and 0.8.3-dev, an operator-managed mesh VPN) is in the history of this file.
