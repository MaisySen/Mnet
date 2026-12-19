#!/usr/bin/env python3
"""Source wiring checks only. ViewerGateTest owns the JVM state tests."""
from pathlib import Path
text = (Path(__file__).resolve().parents[1] / 'android/app/src/main/java/au/fintex/mnet/ViewerActivity.java').read_text()
for required in ('ViewerGate<SessionViewer>', 'viewers.begin()', 'viewers.publish(attempt, connected)',
                 'closeViewer(connected)', 'viewers.active(attempt)', 'viewers.end(attempt)',
                 'viewers.close()', 'reconnects.removeCallbacks(retryTask)',
                 'reconnects.postDelayed(retryTask, retryMs)', 'retryPending'):
    assert required in text, required
assert 'removeCallbacksAndMessages' not in text, 'late publication/cleanup must remain queued'
assert 'node.connectSession(peerIp, this)' not in text, 'callbacks need attempt identity'
assert 'viewer = node.connectSession' not in text, 'worker cannot directly publish viewer'
print('PASS Android viewer lifecycle wiring source checks; no Activity/runtime execution')

host = (Path(__file__).resolve().parents[1] / 'android/app/src/main/java/au/fintex/mnet/HostSessionService.java').read_text()
activity = (Path(__file__).resolve().parents[1] / 'android/app/src/main/java/au/fintex/mnet/HostingActivity.java').read_text()
# The sharing phone waits as long as the viewer, which says "No answer from Sam." after 30 seconds.
assert 'static volatile long answerWaitMillis = 30_000;' in text
for required in ('CONSENT.begin(this)', 'static volatile long consentWaitMillis = 30_000;',
                 'CONSENT.await(request, consentWaitMillis, TimeUnit.MILLISECONDS)', 'CONSENT.cancel(this)', 'EXTRA_REQUEST, request.id'):
    assert required in host, required
assert 'pendingLatch' not in host and 'pendingAnswer' not in host
for required in ('EXTRA_REQUEST', 'consentPending(requestId)', 'answerSession(requestId, true)', 'answerSession(requestId, false)'):
    assert required in activity, required
print('PASS Android exact-request consent wiring source checks; no dialog/runtime execution')

assert 'static final AtomicBoolean autoAccept' not in host
assert 'intent.getBooleanExtra(EXTRA_AUTO_ACCEPT, false)' in host
assert 'autoAccept = false;' in host
assert 'HostSessionService.autoAccept' not in activity
assert 'capturePending && pendingAutoAccept' in activity
assert 'autoAccept.setChecked(false)' in activity
assert 'HostSessionService.EXTRA_AUTO_ACCEPT, autoAcceptThisHost' in activity
# In a workspace Always allow is the only way in without asking: no auto-accept at start, in a
# running service, or from a choice the page saved (WorkspaceAutoAcceptTest runs these paths).
assert 'autoAccept = !keep && !inWorkspace(this) && intent.getBooleanExtra(EXTRA_AUTO_ACCEPT, false);' in host
assert 'if (autoAccept && inWorkspace(this)) {' in host
assert 'saved.getBoolean(STATE_PENDING_AUTO_ACCEPT) && !HostSessionService.inWorkspace(this)' in activity
assert 'capturePending && pendingAutoAccept && !HostSessionService.inWorkspace(this)' in activity
print('PASS host-run auto-accept default-false/reset, workspace refusal and capture-request snapshot source checks; no consent/UI runtime proof')

assert 'CaptureEncoder.jpeg(' in host
# One image is held at a time. It is released before the next takes its place,
# after encoding whatever happened, and when sharing ends.
pictures = host[host.index('private final class Pictures'):host.index('// HostCallbacks', host.index('private final class Pictures'))]
assert pictures.count('acquireLatestImage()') == host.count('acquireLatestImage()') - host[:host.index('private final class Pictures')].count('acquireLatestImage()') == 1
assert pictures.index('from.acquireLatestImage()') < pictures.index('release();') < pictures.index('held = img;')
assert pictures.index('CaptureEncoder.jpeg(') < pictures.index('finally {') < pictures.index('release();', pictures.index('finally {'))
assert 'closed = true;\n            release();' in pictures and 'if (closed) return;' in pictures
assert 'if (img != null) img.close();' in host
encoder = (Path(__file__).resolve().parents[1] / 'android/app/src/main/java/au/fintex/mnet/CaptureEncoder.java').read_text()
assert 'finally {' in encoder and 'pixels.duplicate()' in encoder and 'frame.recycle()' in encoder
print('PASS capture acquire/close and temporary bitmap release wiring source checks; not real ImageReader/memory-pressure proof')

assert 'ev.getActionMasked()' in text and 'taps.up(ev.getX(), ev.getY(), slop)' in text
assert 'taps.move(ev.getX(), ev.getY(), slop)' in text and 'ev.getPointerCount() != 1' in text
assert '"down".equals(action)' not in text
print('PASS viewer completed-tap/move/cancel/multitouch wiring source checks; no MotionEvent/device execution')

# Live touch only for a phone that says it takes it, while control is allowed and
# a picture maps it; anything else keeps the completed-tap path above. A finger on
# the picture keeps the page from scrolling under it. Input goes out in order on
# one thread, and nothing is taken once the page has gone. TouchForwarderTest runs these.
assert 'if (liveTouch()) return forward(v, ev);' in text
assert 'return controlAllowed && takesTouch && viewers.current() != null && frameW > 0 && frameH > 0;' in text
assert 'v.getParent().requestDisallowInterceptTouchEvent(true);' in text
assert 'viewer.controlInputs()' in text and 'new Thread(() -> {\n                try {\n                    viewer.sendInputJSON(json);' not in text
assert 'reconnects.removeCallbacks(fingerTick);' in text and 'input.shutdown();' in text
assert text.index('input.shutdown();') > text.index('stopViewing();\n        }', text.index('protected void onDestroy()'))
assert 'protected void onPause() {\n        letGo();' in text
print('PASS viewer live touch, ordered sending and letting go source wiring; no MotionEvent/device execution')

assert 'private volatile int frameW, frameH;' in text
assert 'viewer == null || frameW <= 0 || frameH <= 0' in text
assert 'frameW = frameH = 0;' in text and 'screen.setImageDrawable(null)' in text
# A resized picture ends a pending tap and lets go of every finger (letGo cancels both).
assert 'if (frameW != bmp.getWidth() || frameH != bmp.getHeight()) letGo();' in text
assert 'private void letGo() {\n        taps.cancel();\n        fingers.cancel(' in text
print('PASS frame-readiness/reset/resize-cancellation source wiring; no physical frame/input proof')

assert 'inputGeometryInvalid || frameW <= 0 || frameH <= 0' in host
assert 'captureDisplayW = devW;' in host and 'captureDisplayH = devH;' in host
assert 'captureRotation = wm.getDefaultDisplay().getRotation();' in host
assert 'inputGeometryInvalid = false;' in host and 'inputGeometryInvalid = true;' in host
assert 'dm.widthPixels != captureDisplayW || dm.heightPixels != captureDisplayH' in host
assert 'wm.getDefaultDisplay().getRotation() != captureRotation' in host
print('PASS host capture/display mismatch refusal/reset source wiring; no physical rotation/input proof')

# Live touch: letting go comes before every gate (Go lets go of each finger after
# control ended), anything else waits for control, coordinates are whole pixels
# in the picture the viewer saw, a turned picture is dropped, and a finger whose
# move or up cannot be used lets go. StrokeEngineTest and ServiceTest run these.
inject = host[host.index('    public void inject(String evJson) {'):host.index('    // A whole number in the event')]
assert inject.index('"cancel".equals(action)') < inject.index('if (!running || !control.allowed() || inputGeometryInvalid || frameW <= 0 || frameH <= 0) return;')
assert 'value != Math.floor(value)' in host
assert 'if ((w > h) != (frameW > frameH)) {' in host and 'if (held) letGo(finger);' in host
assert 'if (Build.VERSION.SDK_INT < 33) return;' in host and 'RemoteKeys.valid(typed, named)' in host
accessibility = (Path(__file__).resolve().parents[1] / 'android/app/src/main/java/au/fintex/mnet/MnetAccessibilityService.java').read_text()
assert accessibility.index('if ("cancel".equals(action)) {') < accessibility.index('if (!hosting || !(scale > 0) || Float.isInfinite(scale)) return;')
assert 'Float.isNaN(x)' in accessibility and 'Float.isInfinite(scale)' in accessibility
# Control ending lets every finger go; a refused gesture ends control off the engine's lock.
assert 'if (fingers != null) fingers.setEnabled(v);' in accessibility
assert 'MAIN.post(HostSessionService::controlUnavailable);' in accessibility
print('PASS host input boundary and finger release source checks; real accessibility dispatch not executed')

assert 'node.newSessionConnect()' in text
# A dial says "user verified" only as Verified decides, at each dial (60 seconds after a real confirmation).
assert 'connecting.connectSessionVerified(peerIp, verified, callbacks(attempt)' in text
assert 'final boolean verified = Verified.forDial(askedToVerify, android.os.SystemClock.elapsedRealtime());' in text
assert 'connectWithControl(' not in text, 'a dial that cannot say whether the person was confirmed'
# Coming back to the same session with the host's ticket never asks the host again.
assert 'connecting.resumeSession(peerIp, t, callbacks(attempt)' in text
assert 'new Thread(v::away, "session-away")' in text and 'v.back();' in text
# Failure, terminal teardown, the end of an unanswered request (no answer in
# 30 seconds) and a page made again each cancel their own pending attempt.
assert text.count('pendingConnect.cancel()') == 4, 'failure, unanswered request, terminal teardown and a page made again cancel their own pending attempt'
assert 'if(pendingConnect==connecting)pendingConnect=null;' in text
# The remote picture is kept out of the recent apps view.
assert 'setRecentsScreenshotEnabled(false)' in text and 'FLAG_SECURE' in text
print('PASS per-attempt pending connect cancellation, verified dials and coming back wiring; Go ownership tests and framework fakes are separate evidence')

# Recreating the viewer ends the session: the host must approve viewing and
# control again. Rotation, folding and window resizing are handled in place.
import xml.etree.ElementTree as ET
ANDROID = '{http://schemas.android.com/apk/res/android}'
manifest = ET.parse(Path(__file__).resolve().parents[1] / 'android/app/src/main/AndroidManifest.xml').getroot()
viewer = [node for node in manifest.iter('activity') if node.get(ANDROID + 'name') == '.ViewerActivity']
assert len(viewer) == 1, 'one ViewerActivity declaration'
handled = set((viewer[0].get(ANDROID + 'configChanges') or '').split('|'))
for change in ('orientation', 'screenSize', 'screenLayout', 'smallestScreenSize', 'keyboard', 'keyboardHidden'):
    assert change in handled, 'ViewerActivity is recreated on ' + change
# Sizes are computed from density and font scale once: those changes must still recreate.
assert not handled & {'density', 'fontScale', 'uiMode', 'locale'}, 'unsupported in-place configuration change'
assert viewer[0].get(ANDROID + 'exported') == 'false'
assert 'public void onConfigurationChanged(android.content.res.Configuration' in text
assert 'config.screenHeightDp' in text and 'closeViewer(viewers.close())' in text
print('PASS viewer survives rotation/resize in place by manifest and source wiring; no physical rotation or fold proof')
