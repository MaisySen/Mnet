package au.fintex.mnet;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.GestureDescription;
import android.content.ComponentName;
import android.content.Context;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.provider.Settings;
import android.util.Log;
import android.view.KeyEvent;
import android.view.accessibility.AccessibilityEvent;

import org.json.JSONObject;

import java.util.List;

// MnetAccessibilityService injects viewer input into the device while this phone
// hosts a session: a viewer's fingers (StrokeEngine), Back, Home, Recents and
// Notifications (Android's global actions), and from Android 13 typing into the
// field that is open (RemoteKeys, through the service's input method). The user
// enables it once in system settings; input only runs while HostSessionService
// has control allowed. It never reads what is on the screen.
public class MnetAccessibilityService extends AccessibilityService {

    private static final String TAG = "MnetControl";
    private static volatile MnetAccessibilityService instance;
    private static volatile boolean hosting;
    private static final Handler MAIN = new Handler(Looper.getMainLooper());

    // A viewer's fingers, for as long as Android has the service connected.
    private volatile StrokeEngine engine;
    private final StrokeEngine.Strokes strokes = new StrokeEngine.Strokes();

    // Off, every finger a viewer holds lets go at once: control was revoked or
    // paused, the session ended or the viewer left.
    public static void setHosting(boolean v) {
        hosting = v;
        MnetAccessibilityService service = instance;
        StrokeEngine fingers = service == null ? null : service.engine;
        if (fingers != null) fingers.setEnabled(v);
    }

    // What input maps through changed (the video turned, started or stopped): a
    // stroke must not go on in a screen that turned under it. Every finger lets go.
    static void letGoOfEveryFinger() {
        MnetAccessibilityService service = instance;
        StrokeEngine fingers = service == null ? null : service.engine;
        if (fingers != null) fingers.cancelAll();
    }

    public static boolean available() {
        return instance != null;
    }

    public static MnetAccessibilityService instance() {
        return instance;
    }

    @Override
    public void onServiceConnected() {
        StrokeEngine before = engine;
        if (before != null) before.setEnabled(false);
        StrokeEngine fingers = new StrokeEngine(new Phone(), (ms, task) -> MAIN.postDelayed(task, ms), SystemClock::uptimeMillis, Build.VERSION.SDK_INT >= 26);
        engine = fingers;
        instance = this;
        // setHosting may have come between: the engine follows what it says now.
        fingers.setEnabled(hosting);
        Log.i(TAG, "accessibility service connected");
        HostSessionService.inputsChanged();
    }

    // Android gives the service its input method (Android 13 and later, with
    // flagInputMethodEditor) as it connects: a viewer can type from then on.
    @Override
    public android.accessibilityservice.InputMethod onCreateInputMethod() {
        android.accessibilityservice.InputMethod method = super.onCreateInputMethod();
        HostSessionService.inputsChanged();
        return method;
    }

    // Android stops the service when the person switches it off, and also for
    // a moment while it stays switched on: a testing tool that reads the screen
    // (UiAutomation, as in "uiautomator dump") suspends every accessibility
    // service and Android binds them again when it is done. Control ends only
    // when the service is switched off, and the viewer is told that a setting
    // must be turned on first. In the other case control goes on, input that
    // arrives meanwhile is dropped (HostSessionService.inject), and works
    // again once Android has bound the service again. Either way a finger the
    // viewer holds lets go while Android may still take it.
    @Override
    public boolean onUnbind(android.content.Intent intent) {
        if (instance == this) instance = null;
        release();
        if (switchedOn(this)) {
            Log.i(TAG, "accessibility service stopped for a moment; control continues");
        } else {
            hosting = false;
            Log.i(TAG, "accessibility service switched off; control ended");
            HostSessionService.accessibilityLost();
        }
        HostSessionService.inputsChanged();
        return super.onUnbind(intent);
    }

    @Override
    public void onDestroy() {
        if (instance == this) instance = null;
        release();
        HostSessionService.inputsChanged();
        super.onDestroy();
    }

    private void release() {
        StrokeEngine fingers = engine;
        engine = null;
        if (fingers != null) fingers.setEnabled(false);
    }

    // Whether Mnet's service is switched on in Android's Accessibility
    // settings, whatever Android is doing with it right now.
    static boolean switchedOn(Context context) {
        try {
            if (Settings.Secure.getInt(context.getContentResolver(), Settings.Secure.ACCESSIBILITY_ENABLED, 0) != 1) return false;
            String enabled = Settings.Secure.getString(context.getContentResolver(), Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES);
            if (enabled == null) return false;
            ComponentName self = new ComponentName(context, MnetAccessibilityService.class);
            for (String entry : enabled.split(":")) {
                if (self.equals(ComponentName.unflattenFromString(entry))) return true;
            }
        } catch (RuntimeException unreadable) {
            // Unknown counts as off: control ends.
        }
        return false;
    }

    @Override
    public void onAccessibilityEvent(AccessibilityEvent event) {
    }

    // Android asks every accessibility service to stop its spoken or haptic
    // feedback, for example when TalkBack is cut short or an app calls
    // AccessibilityManager.interrupt(). Mnet gives no feedback, and this is
    // not a sign that the service or its permission has gone: control goes on.
    @Override
    public void onInterrupt() {
    }

    // The engine's way to this phone: gestures and global actions. Called with
    // the engine's lock held.
    private final class Phone implements StrokeEngine.Dispatcher {
        @Override
        public boolean dispatch(List<StrokeEngine.Segment> parts, StrokeEngine.Done done) {
            GestureDescription gesture = strokes.gesture(parts);
            if (gesture == null) return false;
            boolean sent = dispatchGesture(gesture, new GestureResultCallback() {
                @Override public void onCompleted(GestureDescription played) { done.done(true); }
                @Override public void onCancelled(GestureDescription played) { done.done(false); }
            }, null);
            // Android would not take it from a service it has connected: control
            // ends. Never here: what ends control takes the host's lock, and the
            // host calls the engine with that lock held.
            if (!sent && instance == MnetAccessibilityService.this) {
                hosting = false;
                MAIN.post(HostSessionService::controlUnavailable);
            }
            return sent;
        }

        @Override
        public boolean globalAction(int action) {
            return performGlobalAction(action);
        }
    }

    // inject applies one finger's session.InputEvent from the host
    // (HostSessionService.inject): down, move, up and cancel with the finger's
    // id, or an older viewer's whole click or scroll. Coordinates arrive in
    // capture-frame pixels; scale takes them to screen pixels. Letting go
    // (cancel) is never refused.
    public void inject(String evJson, float scale) {
        StrokeEngine fingers = engine;
        if (fingers == null) return;
        try {
            JSONObject ev = new JSONObject(evJson);
            if (!"pointer".equals(ev.optString("kind"))) return;
            String action = ev.optString("action");
            int id = ev.optInt("id");
            if ("cancel".equals(action)) {
                fingers.cancel(id);
                return;
            }
            if (!hosting || !(scale > 0) || Float.isInfinite(scale)) return;
            float x = (float) ev.optDouble("x") * scale;
            float y = (float) ev.optDouble("y") * scale;
            if (Float.isNaN(x) || Float.isInfinite(x) || x < 0
                    || Float.isNaN(y) || Float.isInfinite(y) || y < 0) return;
            long now = SystemClock.uptimeMillis();
            switch (action) {
                case "down": fingers.down(id, x, y, now); break;
                case "move": fingers.move(id, x, y, now); break;
                case "up": fingers.up(id, x, y, now); break;
                case "click": fingers.click(x, y); break;
                case "scroll": fingers.scroll(x, y, (float) ev.optDouble("dy", -300)); break;
                default: break;
            }
        } catch (Exception ignored) {
        }
    }

    // back, home, recents or notifications, while control is allowed.
    public boolean navigate(String key) {
        StrokeEngine fingers = engine;
        return hosting && fingers != null && fingers.navigate(key);
    }

    // Whether a viewer can type: Android 13 and later, once Android has given
    // the service its input method.
    public boolean typingReady() {
        return Build.VERSION.SDK_INT >= 33 && getInputMethod() != null;
    }

    // Text, or the key enter or backspace, into the field open on this phone,
    // while control is allowed. False, doing nothing, below Android 13 or with
    // no field open (no input connection).
    public boolean type(String text, String key) {
        if (!hosting || Build.VERSION.SDK_INT < 33) return false;
        try {
            return Typing.type(this, text, key);
        } catch (RuntimeException gone) {
            return false;
        }
    }

    // Android 13's input method, kept apart so that older phones never load its classes.
    private static final class Typing {
        static boolean type(AccessibilityService service, String text, String key) {
            android.accessibilityservice.InputMethod method = service.getInputMethod();
            if (method == null) return false;
            android.accessibilityservice.InputMethod.AccessibilityInputConnection field = method.getCurrentInputConnection();
            if (field == null) return false;
            android.view.inputmethod.EditorInfo editor = method.getCurrentInputEditorInfo();
            return RemoteKeys.type(new RemoteKeys.Field() {
                @Override public void commit(String typed) { field.commitText(typed, 1, null); }
                @Override public void backspace() { press(field, KeyEvent.KEYCODE_DEL); }
                @Override public void editorAction(int action) { field.performEditorAction(action); }
                @Override public void enter() { press(field, KeyEvent.KEYCODE_ENTER); }
            }, editor == null ? 0 : editor.imeOptions, text, key);
        }

        // A key pressed and let go, as a keyboard sends it: the field does what it does for it.
        private static void press(android.accessibilityservice.InputMethod.AccessibilityInputConnection field, int code) {
            long at = SystemClock.uptimeMillis();
            field.sendKeyEvent(new KeyEvent(at, at, KeyEvent.ACTION_DOWN, code, 0));
            field.sendKeyEvent(new KeyEvent(at, at, KeyEvent.ACTION_UP, code, 0));
        }
    }
}
