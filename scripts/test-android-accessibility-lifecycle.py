#!/usr/bin/env python3
"""When Android's calls to Mnet's real Accessibility service end remote control.

The framework suite runs a stand-in for MnetAccessibilityService, so this
compiles the real file against small JVM fakes of the Android classes it uses
and calls its lifecycle methods the way Android does. It is not a device or
TalkBack result.

- onInterrupt: Android asks every accessibility service to stop its spoken or
  haptic feedback, for example when TalkBack is cut short or an app calls
  AccessibilityManager.interrupt(). Mnet gives no feedback, so control goes on.
- onUnbind while Mnet is still switched on in Settings: Android stopped the
  service for a while, as a testing tool that reads the screen does (UiAutomation
  suspends every accessibility service). Control goes on and resumes when the
  service is back; a tap that arrives meanwhile is dropped by the host.
- onUnbind after Mnet was switched off, or Accessibility as a whole: control
  ends and the viewer is told that a setting must be turned on first.
- A viewer's finger that is down (the real StrokeEngine) lets go at once when
  control ends and when Android stops the service, and a gesture Android will
  not take from a connected service ends control, never from inside the engine.
- Connecting, and Android giving the service its input method, tell the host
  that what the phone takes may have changed.
- Typing (Android 13 and later) goes into the open field through the input
  connection, and does nothing with no field open or on an older phone.
"""
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
SERVICE = ROOT / 'android/app/src/main/java/au/fintex/mnet/MnetAccessibilityService.java'
ENGINE = [ROOT / 'android/app/src/main/java/au/fintex/mnet/StrokeEngine.java',
          ROOT / 'android/app/src/main/java/au/fintex/mnet/RemoteKeys.java']

files = {
'android/content/Context.java': '''package android.content;
public class Context {
 public final ContentResolver resolver = new ContentResolver();
 public ContentResolver getContentResolver() { return resolver; }
 public String getPackageName() { return "au.fintex.mnet"; }
}''',
'android/content/ContentResolver.java': '''package android.content;
public class ContentResolver { public final java.util.Map<String,String> secure = new java.util.HashMap<>(); }''',
'android/content/ComponentName.java': '''package android.content;
public final class ComponentName {
 private final String pkg, cls;
 public ComponentName(String pkg, String cls) { this.pkg = pkg; this.cls = cls; }
 public ComponentName(Context c, Class<?> k) { this(c.getPackageName(), k.getName()); }
 public static ComponentName unflattenFromString(String s) {
  int slash = s.indexOf('/'); if (slash < 0) return null;
  String p = s.substring(0, slash), c = s.substring(slash + 1);
  return new ComponentName(p, c.startsWith(".") ? p + c : c);
 }
 @Override public boolean equals(Object o) { return o instanceof ComponentName && ((ComponentName) o).pkg.equals(pkg) && ((ComponentName) o).cls.equals(cls); }
 @Override public int hashCode() { return pkg.hashCode() * 31 + cls.hashCode(); }
}''',
'android/content/Intent.java': 'package android.content; public class Intent {}',
'android/provider/Settings.java': '''package android.provider; import android.content.ContentResolver;
public final class Settings {
 public static final class Secure {
  public static final String ENABLED_ACCESSIBILITY_SERVICES = "enabled_accessibility_services";
  public static final String ACCESSIBILITY_ENABLED = "accessibility_enabled";
  public static String getString(ContentResolver r, String name) { return r.secure.get(name); }
  public static int getInt(ContentResolver r, String name, int missing) { String v = r.secure.get(name); return v == null ? missing : Integer.parseInt(v); }
 }
}''',
'android/util/Log.java': '''package android.util;
public final class Log { public static int i(String tag, String msg) { return 0; } public static int w(String tag, String msg) { return 0; } }''',
'android/graphics/Path.java': '''package android.graphics;
public class Path { public final java.util.List<Float> points = new java.util.ArrayList<>(); public void moveTo(float x, float y) { points.add(x); points.add(y); } public void lineTo(float x, float y) { points.add(x); points.add(y); } }''',
'android/os/Build.java': '''package android.os; public final class Build { public static final class VERSION { public static int SDK_INT = 33; } }''',
'android/os/Looper.java': '''package android.os; public final class Looper { public static Looper getMainLooper() { return new Looper(); } }''',
'android/os/SystemClock.java': '''package android.os; public final class SystemClock { public static long now; public static long uptimeMillis() { return now; } }''',
'android/view/KeyEvent.java': '''package android.view;
public class KeyEvent {
 public static final int ACTION_DOWN = 0, ACTION_UP = 1, KEYCODE_ENTER = 66, KEYCODE_DEL = 67;
 public final int action, code;
 public KeyEvent(long down, long at, int action, int code, int repeat) { this.action = action; this.code = code; }
}''',
'android/view/inputmethod/EditorInfo.java': '''package android.view.inputmethod;
public class EditorInfo {
 public static final int IME_MASK_ACTION = 0xff, IME_ACTION_UNSPECIFIED = 0, IME_ACTION_NONE = 1, IME_ACTION_SEARCH = 3, IME_FLAG_NO_ENTER_ACTION = 0x40000000;
 public int imeOptions;
}''',
'android/view/inputmethod/TextAttribute.java': 'package android.view.inputmethod; public final class TextAttribute {}',
'android/accessibilityservice/InputMethod.java': '''package android.accessibilityservice;
import android.view.KeyEvent; import android.view.inputmethod.*;
public class InputMethod {
 public InputMethod(AccessibilityService service) {}
 public final java.util.List<String> did = new java.util.ArrayList<>();
 public boolean open; public final EditorInfo editor = new EditorInfo();
 public final AccessibilityInputConnection getCurrentInputConnection() { return open ? new AccessibilityInputConnection() : null; }
 public final EditorInfo getCurrentInputEditorInfo() { return open ? editor : null; }
 public final class AccessibilityInputConnection {
  public void commitText(CharSequence text, int cursor, TextAttribute attribute) { did.add("commit " + text); }
  public void deleteSurroundingText(int before, int after) { did.add("delete " + before); }
  public void sendKeyEvent(KeyEvent e) { did.add((e.action == KeyEvent.ACTION_DOWN ? "down " : "up ") + e.code); }
  public void performEditorAction(int action) { did.add("action " + action); }
 }
}''',
'android/view/accessibility/AccessibilityEvent.java': 'package android.view.accessibility; public class AccessibilityEvent {}',
'android/accessibilityservice/GestureDescription.java': '''package android.accessibilityservice; import android.graphics.Path;
public final class GestureDescription {
 public final java.util.List<StrokeDescription> strokes = new java.util.ArrayList<>();
 public static final class StrokeDescription {
  public final Path path; public final long start, duration; public final boolean willContinue; public final StrokeDescription after;
  public StrokeDescription(Path p, long start, long duration) { this(p, start, duration, false, null); }
  public StrokeDescription(Path p, long start, long duration, boolean willContinue) { this(p, start, duration, willContinue, null); }
  private StrokeDescription(Path p, long start, long duration, boolean willContinue, StrokeDescription after) { path = p; this.start = start; this.duration = duration; this.willContinue = willContinue; this.after = after; }
  public StrokeDescription continueStroke(Path p, long start, long duration, boolean willContinue) {
   if (!this.willContinue) throw new IllegalStateException("Only strokes marked willContinue can be continued");
   return new StrokeDescription(p, start, duration, willContinue, this);
  }
 }
 public static final class Builder { private final GestureDescription g = new GestureDescription(); public Builder addStroke(StrokeDescription s) { g.strokes.add(s); return this; } public GestureDescription build() { return g; } }
}''',
'android/accessibilityservice/AccessibilityService.java': '''package android.accessibilityservice;
import android.content.*; import android.view.accessibility.AccessibilityEvent;
public abstract class AccessibilityService extends Context {
 public static final int GLOBAL_ACTION_BACK = 1, GLOBAL_ACTION_HOME = 2, GLOBAL_ACTION_RECENTS = 3, GLOBAL_ACTION_NOTIFICATIONS = 4;
 public static abstract class GestureResultCallback { public void onCompleted(GestureDescription g) {} public void onCancelled(GestureDescription g) {} }
 public void onServiceConnected() {}
 public boolean onUnbind(Intent intent) { return false; }
 public void onDestroy() {}
 public abstract void onAccessibilityEvent(AccessibilityEvent event);
 public abstract void onInterrupt();
 public boolean gestures = true;
 public final java.util.List<GestureDescription> sent = new java.util.ArrayList<>();
 public final java.util.List<GestureResultCallback> answers = new java.util.ArrayList<>();
 public final boolean dispatchGesture(GestureDescription g, GestureResultCallback c, android.os.Handler h) {
  if (!gestures) return false; sent.add(g); answers.add(c); return true;
 }
 public final java.util.List<Integer> actions = new java.util.ArrayList<>();
 public final boolean performGlobalAction(int action) { actions.add(action); return true; }
 private InputMethod method;
 public InputMethod onCreateInputMethod() { return new InputMethod(this); }
 // As Android 13 does for a service with flagInputMethodEditor, before onServiceConnected.
 public void connectInputMethod() { method = onCreateInputMethod(); }
 public final InputMethod getInputMethod() { return method; }
}''',
'android/os/Handler.java': '''package android.os;
public class Handler {
 public static final java.util.List<Runnable> posted = new java.util.ArrayList<>();
 public Handler(Looper l) {}
 public final boolean post(Runnable r) { posted.add(r); return true; }
 public final boolean postDelayed(Runnable r, long ms) { return true; }
 public static void runPosted() { java.util.List<Runnable> now = new java.util.ArrayList<>(posted); posted.clear(); for (Runnable r : now) r.run(); }
}''',
'org/json/JSONObject.java': '''package org.json;
public class JSONObject {
 public JSONObject(String s) throws JSONException { throw new JSONException("not parsed in this check"); }
 public String optString(String k) { return ""; }
 public double optDouble(String k) { return 0; }
 public double optDouble(String k, double d) { return d; }
 public int optInt(String k) { return 0; }
}''',
'org/json/JSONException.java': 'package org.json; public class JSONException extends Exception { public JSONException(String m) { super(m); } }',
'au/fintex/mnet/HostSessionService.java': '''package au.fintex.mnet;
public class HostSessionService {
 public static int lost, unavailable, inputs;
 static void accessibilityLost() { lost++; }
 static void controlUnavailable() { unavailable++; MnetAccessibilityService.setHosting(false); }
 static void inputsChanged() { inputs++; }
}''',
'au/fintex/mnet/AccessibilityLifecycleCheck.java': '''package au.fintex.mnet;
import android.provider.Settings;
public class AccessibilityLifecycleCheck {
 static final String ON = "com.google.android.marvin.talkback/.TalkBackService:au.fintex.mnet/au.fintex.mnet.MnetAccessibilityService";
 static void check(boolean ok, String what) { if (!ok) throw new AssertionError(what); }
 static MnetAccessibilityService controlling(String enabled) {
  HostSessionService.lost = HostSessionService.unavailable = 0;
  MnetAccessibilityService s = new MnetAccessibilityService();
  s.getContentResolver().secure.put(Settings.Secure.ACCESSIBILITY_ENABLED, "1");
  s.getContentResolver().secure.put(Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES, enabled);
  s.onServiceConnected();
  MnetAccessibilityService.setHosting(true);
  check(MnetAccessibilityService.available(), "the service did not say it was connected");
  return s;
 }
 static StrokeEngine engine(MnetAccessibilityService s) throws Exception {
  java.lang.reflect.Field f = MnetAccessibilityService.class.getDeclaredField("engine"); f.setAccessible(true); return (StrokeEngine) f.get(s);
 }
 static boolean hosting() throws Exception {
  java.lang.reflect.Field f = MnetAccessibilityService.class.getDeclaredField("hosting"); f.setAccessible(true); return f.getBoolean(null);
 }
 public static void main(String[] args) throws Exception {
  // TalkBack cut short, or any app interrupting spoken feedback.
  MnetAccessibilityService s = controlling(ON);
  s.onInterrupt(); s.onInterrupt();
  check(hosting(), "an interruption of spoken feedback turned control off");
  check(HostSessionService.lost == 0 && HostSessionService.unavailable == 0, "an interruption of spoken feedback ended control");
  System.out.println("PASS an interruption of feedback (TalkBack, AccessibilityManager.interrupt) leaves control on");

  // A testing tool reading the screen: Android stops every accessibility service for a while.
  s = controlling(ON);
  s.onUnbind(null);
  check(!MnetAccessibilityService.available(), "a stopped service still says it is connected");
  check(HostSessionService.lost == 0 && HostSessionService.unavailable == 0, "a service Android stopped for a while ended control");
  check(hosting(), "a service Android stopped for a while turned control off");
  s.onServiceConnected();
  check(MnetAccessibilityService.available() && hosting(), "control did not resume when the service came back");
  // The short form Settings may also store.
  s = controlling("au.fintex.mnet/.MnetAccessibilityService");
  s.onUnbind(null);
  check(HostSessionService.lost == 0, "the short form of the setting was read as switched off");
  System.out.println("PASS a service Android stops while it is still switched on keeps control, which resumes when it is back");

  // Switched off in Settings: the setting no longer lists Mnet when Android stops the service.
  s = controlling(ON);
  s.getContentResolver().secure.put(Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES, "com.google.android.marvin.talkback/.TalkBackService");
  s.onUnbind(null);
  check(!hosting(), "control stayed on after Mnet was switched off");
  check(HostSessionService.lost == 1, "switching Mnet off did not end control with its reason");
  // Accessibility as a whole switched off.
  s = controlling(ON);
  s.getContentResolver().secure.put(Settings.Secure.ACCESSIBILITY_ENABLED, "0");
  s.onUnbind(null);
  check(!hosting() && HostSessionService.lost == 1, "control stayed on after Accessibility was switched off");
  // Nothing stored at all.
  s = controlling(ON);
  s.getContentResolver().secure.remove(Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES);
  s.onUnbind(null);
  check(!hosting() && HostSessionService.lost == 1, "control stayed on with no Accessibility setting stored");
  System.out.println("PASS switching Mnet or Accessibility off ends control and says a setting must be turned on");

  // Connecting tells the host what the phone takes may have changed; so does Android giving the service its input method.
  HostSessionService.inputs = 0;
  s = controlling(ON);
  check(HostSessionService.inputs == 1, "connecting did not tell the host");
  s.connectInputMethod();
  check(HostSessionService.inputs == 2, "the input method did not tell the host");
  s.onUnbind(null);
  check(HostSessionService.inputs == 3, "going did not tell the host");
  System.out.println("PASS connecting, the input method and going tell the host what the phone takes");

  // A finger is down when control ends: it lets go at once, by a gesture that goes on from the held stroke and lifts it.
  s = controlling(ON);
  StrokeEngine fingers = engine(s);
  fingers.down(1, 100, 200, 0);
  check(s.sent.size() == 1 && s.sent.get(0).strokes.get(0).willContinue, "a finger did not go down and stay down");
  s.answers.get(0).onCompleted(s.sent.get(0));
  MnetAccessibilityService.setHosting(false);
  check(s.sent.size() == 2, "control ended and the finger stayed down");
  android.accessibilityservice.GestureDescription.StrokeDescription off = s.sent.get(1).strokes.get(0);
  check(off.after == s.sent.get(0).strokes.get(0) && !off.willContinue, "the release did not go on from the held stroke and lift it");
  check(off.path.points.get(0) != 100f || off.path.points.get(1) != 200f, "the release started where the finger is, which Android would lift as a tap");
  fingers.down(2, 10, 10, 10);
  check(s.sent.size() == 2, "a finger went down after control ended");
  // What input maps through changed (the video turned): the finger lets go, and control goes on.
  s = controlling(ON);
  fingers = engine(s);
  fingers.down(1, 100, 200, 0);
  s.answers.get(0).onCompleted(s.sent.get(0));
  MnetAccessibilityService.letGoOfEveryFinger();
  check(s.sent.size() == 2 && !s.sent.get(1).strokes.get(0).willContinue && fingers.held() == 0, "a turn left the finger down");
  check(hosting(), "a turn ended control");
  System.out.println("PASS a finger that is down lets go at once when control ends or the screen turns, and nothing goes down after control ends");

  // Android stops the service for a moment while a finger is down: it lets go, and control goes on even if Android takes nothing then.
  s = controlling(ON);
  fingers = engine(s);
  fingers.down(1, 50, 60, 0);
  s.gestures = false;
  s.onUnbind(null);
  android.os.Handler.runPosted();
  check(HostSessionService.unavailable == 0 && hosting(), "a gesture refused while Android stopped the service ended control");
  check(engine(s) == null, "a stopped service kept its fingers");
  // Connected, a gesture Android will not take ends control, posted to the main thread, never from inside the engine.
  s = controlling(ON);
  s.gestures = false;
  engine(s).down(1, 50, 60, 0);
  check(HostSessionService.unavailable == 0, "control ended from inside the engine, which the host's lock waits on");
  android.os.Handler.runPosted();
  check(HostSessionService.unavailable == 1 && !hosting(), "a gesture Android would not take left control on");
  System.out.println("PASS stopping lets a finger go without ending control; a refused gesture ends control from the main thread");

  // Back, Home, Recents and Notifications while control is allowed, nothing else.
  s = controlling(ON);
  check(s.navigate("back") && s.navigate("recents") && !s.navigate("power"), "navigation");
  check(s.actions.equals(java.util.Arrays.asList(1, 3)), "navigation went to other actions: " + s.actions);
  MnetAccessibilityService.setHosting(false);
  check(!s.navigate("home") && s.actions.size() == 2, "Home after control ended");
  System.out.println("PASS Back, Home, Recents and Notifications only while control is allowed");

  // Typing: Android 13 and later, into the open field only, never read.
  s = controlling(ON);
  s.connectInputMethod();
  android.accessibilityservice.InputMethod method = s.getInputMethod();
  check(s.typingReady(), "typing is not ready with the input method there");
  check(!s.type("secret", null) && method.did.isEmpty(), "typed with no field open");
  method.open = true;
  check(s.type("hi", null) && s.type(null, "backspace") && s.type(null, "enter"), "typing into the open field failed");
  method.editor.imeOptions = android.view.inputmethod.EditorInfo.IME_ACTION_SEARCH;
  check(s.type(null, "enter"), "Enter in a search field");
  check(method.did.equals(java.util.Arrays.asList("commit hi", "down 67", "up 67", "down 66", "up 66", "action 3")), "typed: " + method.did);
  check(!s.type(null, "tab") && method.did.size() == 6, "a key that is not one was typed");
  MnetAccessibilityService.setHosting(false);
  check(!s.type("after", null) && method.did.size() == 6, "typed after control ended");
  android.os.Build.VERSION.SDK_INT = 32;
  MnetAccessibilityService.setHosting(true);
  check(!s.typingReady() && !s.type("old", null) && method.did.size() == 6, "typed on Android 12");
  android.os.Build.VERSION.SDK_INT = 33;
  System.out.println("PASS typing goes into the open field from Android 13, and nowhere without one");

  System.out.println("PASS real MnetAccessibilityService lifecycle and input glue; JVM fakes only, no device, TalkBack or UiAutomation run");
 }
}''',
}

with tempfile.TemporaryDirectory(prefix='mnet-accessibility-') as directory:
    temp = Path(directory)
    sources = []
    for name, text in files.items():
        path = temp / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
        sources.append(str(path))
    subprocess.run(['javac', '-d', str(temp / 'classes'), *sources, str(SERVICE), *map(str, ENGINE)], check=True)
    subprocess.run(['java', '-cp', str(temp / 'classes'), 'au.fintex.mnet.AccessibilityLifecycleCheck'], check=True)
