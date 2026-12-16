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
"""
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
SERVICE = ROOT / 'android/app/src/main/java/au/fintex/mnet/MnetAccessibilityService.java'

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
public class Path { public void moveTo(float x, float y) {} public void lineTo(float x, float y) {} }''',
'android/view/accessibility/AccessibilityEvent.java': 'package android.view.accessibility; public class AccessibilityEvent {}',
'android/accessibilityservice/GestureDescription.java': '''package android.accessibilityservice; import android.graphics.Path;
public final class GestureDescription {
 public static final class StrokeDescription { public StrokeDescription(Path p, long start, long duration) {} }
 public static final class Builder { public Builder addStroke(StrokeDescription s) { return this; } public GestureDescription build() { return new GestureDescription(); } }
}''',
'android/accessibilityservice/AccessibilityService.java': '''package android.accessibilityservice;
import android.content.*; import android.view.accessibility.AccessibilityEvent;
public abstract class AccessibilityService extends Context {
 public static abstract class GestureResultCallback {}
 public void onServiceConnected() {}
 public boolean onUnbind(Intent intent) { return false; }
 public abstract void onAccessibilityEvent(AccessibilityEvent event);
 public abstract void onInterrupt();
 public boolean gestures = true;
 public final boolean dispatchGesture(GestureDescription g, GestureResultCallback c, android.os.Handler h) { return gestures; }
}''',
'android/os/Handler.java': 'package android.os; public class Handler {}',
'org/json/JSONObject.java': '''package org.json;
public class JSONObject {
 public JSONObject(String s) throws JSONException { throw new JSONException("not parsed in this check"); }
 public String optString(String k) { return ""; }
 public double optDouble(String k) { return 0; }
 public double optDouble(String k, double d) { return d; }
}''',
'org/json/JSONException.java': 'package org.json; public class JSONException extends Exception { public JSONException(String m) { super(m); } }',
'au/fintex/mnet/HostSessionService.java': '''package au.fintex.mnet;
public class HostSessionService {
 public static int lost, unavailable;
 static void accessibilityLost() { lost++; }
 static void controlUnavailable() { unavailable++; }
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

  System.out.println("PASS real MnetAccessibilityService lifecycle; JVM fakes only, no device, TalkBack or UiAutomation run");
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
    subprocess.run(['javac', '-d', str(temp / 'classes'), *sources, str(SERVICE)], check=True)
    subprocess.run(['java', '-cp', str(temp / 'classes'), 'au.fintex.mnet.AccessibilityLifecycleCheck'], check=True)
