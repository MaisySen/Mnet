# Android store text, version 23

Updated 25 December 2026. Text for the Play Console store listing and the version 23 release (0.13.1, version code 23). Mnet is still a test release on the internal track; this text does not widen the audience. The answers the forms need are in [Google Play readiness](google-play-readiness.md): the version 17 answers, with what versions 20 and 21 change.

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
When a teammate shares their screen, tap their device and choose View screen. They are asked and decide. Viewing never gives control: control is asked for separately. With control, a teammate can tap, swipe, long-press and pinch on your phone, use Back, Home, Recents and the notification shade, and type into the field that is open (Android 13 or later). You can take control back or stop at any time. For a device or person you trust you can turn on Always allow, after your fingerprint, face or PIN.

Private by design
Traffic between your devices is encrypted with WireGuard. Mnet carries only traffic for your team's devices, plus name lookups, which it answers for your team's devices and passes on to your usual resolver for everything else. The rest of your internet is left alone. Nothing is used for advertising. Before Android asks to set up the VPN, Mnet explains in plain words what it does.

When someone leaves the team
If a person is removed from your workspace in Multies, their devices lose access within about a minute.

Good to know
- You need a Multies workspace, or an invite link from whoever runs your network.
- Sign-in with Multies is on phones. Computers join with an invite link.
- This is a test release. Do not use it for sensitive traffic or important files yet.

Mnet is provided by Fintex Australia Pty Ltd (ABN 60 688 406 108), New South Wales, Australia. Contact: contact@fintex.au.

## Release notes, version 23 (418 characters)

Shared screens are sent as video now, for a sharper and smoother picture.
Full control when you allow it: tap, swipe, long-press, pinch, Back, Home, Recents and typing (Android 13 or later).
Choose who may see or control each device, and use Always allow for those you trust.
Phones connect directly to each other more often, which is faster.
Someone you refuse has to wait before asking again.
This is a test release.

## Before using this text

- Screenshots must come from version 23: Welcome, Home with a team, the device sheet, the request to see a screen, and Settings. The layout pictures come from `sh scripts/render-android-layouts.sh`, and the [layouts guide](android-ui-layouts.md) describes the emulator screenshots. Do not show real names, addresses or keys.
- The claims were checked against version 23's source and tests. Smooth video and direct connections depend on the phones and networks in use. Version 22 runs on a real phone; version 23 has not yet.
- The Play icon (512 x 512) and feature graphic (1024 x 500) are in `brand/mnet/store`, made from Mnet's Portal kit; the old blue graphics in `store-assets` were removed. Screenshots taken before 18 December 2026 show the Multies mark as Mnet's logo and need taking again.
- The older text (Android 0.8.2 and 0.8.3-dev, an operator-managed mesh VPN) is in the history of this file.
