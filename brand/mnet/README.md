# Mnet brand: Portal

Mnet's own identity, chosen by the product owner on 17 December 2026. Two opposing device-frame corners and an orange chevron that points from one to the other. The geometry, colours and wordmark are final: the files here are the kit exactly as received (hashes in `provenance.json`), and nothing in the product redraws them.

| Colour | Value | Use |
| --- | --- | --- |
| Charcoal | `#1D1D1F` | The corners on light surfaces, and the icon background |
| White | `#FFFFFF` | The corners on dark surfaces and on the icon |
| Spark | `#FF6A1A` | The chevron, and nothing else |

## Files

- `Mnet-Portal-Mark.svg`, `-Mark-Dark.svg`: the mark on light and on dark surfaces, transparent.
- `Mnet-Portal-Mark-Mono.svg`, `-Monochrome.png`: the one-colour white mark, for notification and themed icons.
- `Mnet-Portal-AppIcon.svg`, `-AppIcon-1024.png`, `-AppIcon-512.png`: the opaque, full-bleed square. The system rounds its corners.
- `Mnet-Portal-Tile.svg`: the same square with rounded corners, for places that do not round it themselves.
- `Mnet-Portal-Adaptive-Foreground.svg`, `-Adaptive-Background.svg` (and PNGs): Android's adaptive icon layers. The foreground is drawn smaller so the mark clears every launcher mask.
- `Mnet-Portal-Logo-Light.svg`, `-Logo-Dark.svg` (and PNGs): the mark with the outlined "Mnet" wordmark.
- `Mnet-Portal-Favicon-16.png`, `-Favicon-32.png`: browser tab icons.
- `Mnet-Portal-Brand-Preview.svg`, `.png`: the kit's overview sheet.
- `store/`: Google Play's 512 px icon and 1024 x 500 feature graphic, made from the kit's own artwork.

## Where it is used

`scripts/render-mnet-brand.py` writes every platform copy from these files: the Android vectors (launcher layers, in-app mark, notification icon) take the SVG path data as written, and pictures are the SVGs rendered by Chrome. Run it after any kit change and commit what it writes; `scripts/test-mnet-brand.py` checks the result.

- Android: adaptive launcher icon with a themed-icon layer, the kit's tile as PNGs for Android 7, the white mark in notifications and the status bar, and the mark (white in dark mode) where the app shows its logo.
- iPhone: the AppIcon set from the opaque square, with iOS 18 dark (transparent background) and tinted (grayscale) styles, and the `MnetMark` image in light and dark.
- Control server pages and the prototype: the mark in page headers and the kit's tab icons.

## Mnet and Multies

Mnet is used with Multies, and Multies stays Multies. "Continue with Multies", Multies' own sign-in pages and the interface colours in `brand/multies/tokens.json` (blue buttons, neutral surfaces) are unchanged. Orange appears only inside the Mnet mark; buttons never turn orange.
