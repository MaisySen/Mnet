# Mnet for Multies: clickable prototype

A design simulation of the new Mnet experience: the Android app on Bidur's phone, a second phone (Sam's) for the other side of a screen request, and the Devices page in Multies on a computer. It exists so the experience in the product plan can be tapped through and approved before the build starts.

Nothing here is real. The people (Bidur, Sam, Maya), the workspace (Fintex) and every device are samples. The prototype does not sign in, join a network, ask Android for anything, capture or control a screen, or store anything. Its Android dialogs are drawings. Its QR code is a picture that does not scan. No request leaves the page, and reloading starts again.

## Open it

- **One file, for sharing:** open `prototype/dist/index.html` from disk, on a phone or a computer. Everything is inside it. Its Content-Security-Policy allows only its own inline code and styles and `data:` pictures, so it cannot fetch, send or frame anything.
- **From the source files:** browsers do not load modules from `file://`, so serve the folder on this computer only:

  ```sh
  python3 -m http.server 8080 --directory prototype --bind 127.0.0.1
  ```

  Then open `http://127.0.0.1:8080`. Stop the server when you are done.

## What you see

- **On a phone** (narrower than 720 px) the prototype is the app, full screen. The round button at the right edge opens the review controls; drag it up or down if it covers something.
- **On a computer** Bidur's phone sits in a frame. Beside it is either **Multies on a computer** or **Sam's phone**; it switches to Sam's phone by itself when Sam has something to answer.
- **Review controls** (the Review button, or the round button on a phone) jump to any screen or state, and change the sample: light or dark, one or several workspaces, the team (usual, no devices, 10 devices so search appears), Bidur as admin or member in Multies, signed in to Multies on the phone or not, a good or slow connection, and how someone who is not on screen answers (allows, declines, no answer). "Things that happen" covers going offline, Multies being unreachable, battery saver, Sam asking to see this phone and Bidur losing access to Fintex. "Start again" resets everything.

## Journeys to try

- **From the phone (path A):** Continue with Multies, Allow, Continue, OK.
- **From Multies (path B):** Add a device, click the QR code (that stands in for the phone's camera), Open in Mnet, Add phone, OK.
- **Viewing:** on Home tap Sam's phone, then View screen. Answer on Sam's phone, or wait two seconds on a phone-sized screen and Sam answers by himself. Then Ask for control, which is a separate request.
- **Being viewed:** "Sam asks to see this phone" in the review controls, then Allow, Android's capture prompt, and the "Sam is viewing" banner with Stop.
- **Removal:** in Multies, Remove next to Bidur's Galaxy S23. The phone says it was removed and offers Join again.

## Every state in the plan

| Situation | How to get there |
| --- | --- |
| No internet | Things that happen: Go offline |
| Multies cannot be reached | Things that happen: Multies can't be reached, then Continue with Multies |
| Sign-in cancelled | Close the Multies page (X) or Decline |
| No other devices yet | Team: No devices, then join |
| Device is offline | Sam's laptop or Maya's phone on Home |
| Owner declined | Decline on Sam's phone, or "They decline" |
| No answer in 30 s | "No answer" (a few seconds here), or wait 30 s with Sam's phone on screen |
| Removed from the workspace | Things that happen: Bidur loses access to Fintex |
| Device removed by an admin | Remove in Multies |
| VPN permission refused | Cancel on Android's VPN prompt |
| Battery saver stopping Mnet | Things that happen: Battery saver stops Mnet |

All of them are also under "Jump to a screen".

## How it is built

- `model.mjs` is the state model: pure functions over plain data, with two simulated phones, the Multies device list, view sessions and one-use add codes. Its catalog lists every screen and state as a path of ordinary actions from the start, so the review controls, the tests and the browser check all reach a screen the way a person would. Its copy table holds every sentence the plan fixes.
- `app.mjs` draws every surface from the model and patches the page in place, so typing, focus and scrolling survive updates. It also runs the shortened clocks: answers from people who are not on screen, messages that fade, and the five-minute code.
- `qr.mjs` draws the QR-shaped picture. `style.css` takes its colours, type, corners and motion from `brand/multies/tokens.json`: native values on the phone, web values in Multies, light and dark. Mnet's tile and the tab icon come from the Portal kit in `brand/mnet`; Multies' own pages keep the Multies mark.
- `bundle.mjs` writes `dist/index.html`.

## Check it

```sh
node --test prototype/model.test.mjs
node prototype/verify.mjs
```

The model tests walk every catalog entry, check the plan's sentences word for word, and run seeded random walks over the whole model. Those walks hold the rules that matter: viewing never grants control, a cancelled or unanswered request cannot be approved late, removal ends sessions and blocks new requests, nothing shows Connected without enrolment and the VPN permission, and a code works once.

The browser check needs Node 22 or later and Chrome; `CHROME_BIN` selects the browser. It runs a throwaway headless Chrome profile against a loopback server and against the single file opened from disk. It opens every screen and state through the same jump the review controls use, at 320, 390 and 1280 px in light and dark and at 360, 412, 1024 and 1366 px in light. Each one must have no sideways overflow inside any visible surface, controls at least 48 px, a visible heading, headings in order, no network words on main screens and no em dash. At each size it also opens the review drawer with its button and checks it the same way, jumps through it, opens the Sample data note and checks keyboard focus and Escape. It then taps through the main journeys at 390 and 1280 px, once with reduced motion and once with full motion. A touch pass drags the review button, taps and pulls Home down to refresh, and a last pass checks the shortened clocks. The source may only load its own files and the single file only itself, and the whole run must have no browser errors or policy violations. It also fails if `dist/index.html` is older than the source, so run `node prototype/bundle.mjs` after editing. `SCREENSHOT_DIR=<folder>` saves a picture of every screen; `ONLY=home,viewing` limits the run; `CPU_SLOWDOWN=4` runs the page four times slower, like a busy CI runner.

These checks cover the prototype only. They say nothing about the real app, Multies or the network.

## Where the prototype differs from the plan

- **Taps from the phone:** the plan's target is 3 taps (Continue, Allow, OK), but its own screen list adds the explanation before Android's VPN prompt. As drawn, path A takes 4 taps.
- **"Add this phone to Fintex?"** needs the workspace name before the code is redeemed. Redeeming is one step in the current contract, so the app would need a read-only look at the code first, or the question has to move after redeeming.
- **Screen capture:** Android asks for capture permission every time a phone shares its screen, so being viewed is Allow, then Android's Start now.
- **Notifications:** Android's notifications prompt appears at the first Share my screen, or right after the first incoming request has been answered, so the request itself is never held up.
- **Sentences the plan does not fix** were written for the prototype. Examples are the battery card ("Battery saver is stopping Mnet."), the used or expired code ("This code no longer works."), the control request ("Bidur wants to control your screen"), "Take control" for your own computer, "One last step", "Allow Mnet on this phone?", the share sheet, the Settings sub-pages and the short messages that fade.
- **Time is shortened:** someone off screen answers after about two seconds, and "No answer" arrives after a few seconds instead of 30.
