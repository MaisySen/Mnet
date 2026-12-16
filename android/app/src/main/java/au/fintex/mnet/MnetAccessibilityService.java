package au.fintex.mnet;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.GestureDescription;
import android.content.ComponentName;
import android.content.Context;
import android.graphics.Path;
import android.provider.Settings;
import android.util.Log;
import android.view.accessibility.AccessibilityEvent;

import org.json.JSONObject;

// MnetAccessibilityService injects viewer input into the device while
// this phone hosts a session. The user enables it once in system
// settings; gestures only run while HostSessionService is active.
public class MnetAccessibilityService extends AccessibilityService {

    private static final String TAG = "MnetControl";
    private static MnetAccessibilityService instance;
    private static volatile boolean hosting;

    public static void setHosting(boolean v) {
        hosting = v;
    }

    public static boolean available() {
        return instance != null;
    }

    public static MnetAccessibilityService instance() {
        return instance;
    }

    @Override
    public void onServiceConnected() {
        instance = this;
        Log.i(TAG, "accessibility service connected");
    }

    // Android stops the service when the person switches it off, and also for
    // a moment while it stays switched on: a testing tool that reads the screen
    // (UiAutomation, as in "uiautomator dump") suspends every accessibility
    // service and Android binds them again when it is done. Control ends only
    // when the service is switched off, and the viewer is told that a setting
    // must be turned on first. In the other case control goes on, a tap that
    // arrives meanwhile is dropped (HostSessionService.inject), and taps work
    // again once Android has bound the service again.
    @Override
    public boolean onUnbind(android.content.Intent intent) {
        instance = null;
        if (switchedOn(this)) {
            Log.i(TAG, "accessibility service stopped for a moment; control continues");
        } else {
            hosting = false;
            Log.i(TAG, "accessibility service switched off; control ended");
            HostSessionService.accessibilityLost();
        }
        return super.onUnbind(intent);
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

    // inject applies one session.InputEvent JSON from the Go engine.
    // Coordinates arrive in capture-frame pixels; the caller scales
    // them to device pixels before this call.
    public void inject(String evJson, float scale) {
        if (!hosting || !(scale > 0) || Float.isInfinite(scale)) {
            return;
        }
        try {
            JSONObject ev = new JSONObject(evJson);
            String kind = ev.optString("kind");
            if (!"pointer".equals(kind)) {
                return; // key text stays on the host's own keyboard in v1
            }
            float x = (float) ev.optDouble("x") * scale;
            float y = (float) ev.optDouble("y") * scale;
            if (Float.isNaN(x) || Float.isInfinite(x) || x < 0
                    || Float.isNaN(y) || Float.isInfinite(y) || y < 0) return;
            String action = ev.optString("action");
            Path p = new Path();
            p.moveTo(x, y);
            GestureDescription.Builder b = new GestureDescription.Builder();
            switch (action) {
                case "click":
                    b.addStroke(new GestureDescription.StrokeDescription(p, 0, 50));
                    break;
                case "scroll": {
                    float dy = (float) ev.optDouble("dy", -300);
                    p.lineTo(x, y + (dy < 0 ? -300 : 300));
                    b.addStroke(new GestureDescription.StrokeDescription(p, 0, 300));
                    break;
                }
                default:
                    return; // move needs no gesture
            }
            if(!dispatchGesture(b.build(), null, null)){hosting=false;HostSessionService.controlUnavailable();}
        } catch (Exception ignored) {
        }
    }
}
