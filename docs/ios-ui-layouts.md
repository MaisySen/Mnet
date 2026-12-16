# iPhone pages

The pages are in `ios/Pages.swift` and `ios/Viewer.swift`, and follow the words and order of the Android app. Colours come from `brand/multies/tokens.json` in light and dark.

The `iOS TestFlight` workflow builds them for a simulator and keeps pictures of Welcome, the VPN explanation and Home in both looks (artifact `iphone-pages`). A simulator cannot run a packet tunnel, so those pictures use sample devices that exist only in debug builds. They are not proof of a connection, large text or VoiceOver on a phone.

The earlier shared connection panel, its macOS renderer and its pictures were removed on 17 December 2026 with the page they described.
