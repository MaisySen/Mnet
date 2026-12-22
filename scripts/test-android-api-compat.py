#!/usr/bin/env python3
"""Compile the real compatibility helper against API-checking JVM fakes.
Not an Android emulator, device test, SDK verifier or full app lifecycle test.
"""
from pathlib import Path
import subprocess
import tempfile
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[1]
APP = ROOT / 'android/app/src/main'
JAVA = APP / 'java/au/fintex/mnet'
A = '{http://schemas.android.com/apk/res/android}'
manifest = ET.parse(APP / 'AndroidManifest.xml').getroot()
permission = 'au.fintex.mnet.permission.PRIVATE_STATUS'
assert any(p.get(A + 'name') == permission and p.get(A + 'protectionLevel') == 'signature'
           for p in manifest.findall('permission')), 'private status permission must be signature-only'
assert any(p.get(A + 'name') == permission for p in manifest.findall('uses-permission'))
for filename in ('MainActivity.java', 'HostingActivity.java'):
    text = (JAVA / filename).read_text()
    assert 'VpnPlatform.registerPrivateReceiver(this,' in text, filename
    assert 'registerReceiver(' not in text.replace('unregisterReceiver(', ''), filename
for filename in ('MnetVpnService.java', 'HostSessionService.java'):
    text = (JAVA / filename).read_text()
    assert 'VpnPlatform.notification(this,' in text, filename
    assert 'new Notification.Builder' not in text and 'new NotificationChannel' not in text, filename

access = ET.parse(APP / 'res/xml/mnet_accessibility.xml').getroot()
assert access.get(A + 'canPerformGestures') == 'true'
assert access.get(A + 'canRetrieveWindowContent') == 'false', 'no window retrieval needed for gestures'
assert access.get(A + 'accessibilityEventTypes') is None, 'no events consumed by gesture-only service'
assert access.get(A + 'isAccessibilityTool') != 'true', 'not a disability-support tool'
# Typing (Android 13 and later) goes through the service's own input method, never by reading the screen.
assert access.get(A + 'accessibilityFlags') == 'flagInputMethodEditor', 'typing needs the input method flag, and nothing more'
service = (JAVA / 'MnetAccessibilityService.java').read_text()
assert 'getRootInActiveWindow' not in service and 'getWindows(' not in service
# Nothing that turns a viewer's input into this phone's reads what a field or
# window holds: not the field's text around the cursor or its selection (also
# not EditorInfo's copy of them), and no input method callback that hears them.
READS = ('getRootInActiveWindow', 'getWindows(', 'getSurroundingText', 'getTextBeforeCursor', 'getTextAfterCursor',
         'getSelectedText', 'getExtractedText', 'getSource(', 'getInitialTextBeforeCursor', 'getInitialSelectedText',
         'getInitialTextAfterCursor', 'getInitialSurroundingText', 'onStartInput', 'onUpdateSelection', 'onFinishInput')
for name in ('MnetAccessibilityService.java', 'StrokeEngine.java', 'RemoteKeys.java'):
    text = (JAVA / name).read_text()
    for reads in READS:
        assert reads not in text, name + ' reads what a field or window holds: ' + reads

# Wording. What a person reads must not use the engine's vocabulary. A literal
# with a space in it is a sentence or a label. Keys, tags and thread names have
# none. Lines that write to logcat are for developers.
import re
JARGON = re.compile(r'\b(mesh|nodes?|daemon|enroll\w*|peers?)\b', re.IGNORECASE)
LITERAL = re.compile(r'"(?:[^"\\\n]|\\.)*"')
jargon = []
for path in sorted(JAVA.glob('*.java')):
    for number, line in enumerate(path.read_text().splitlines(), 1):
        code = line.strip()
        if code.startswith('//') or code.startswith('*') or 'Log.' in code:
            continue
        for literal in LITERAL.findall(code.split(' // ')[0]):
            words = literal[1:-1].replace('\\n', ' ')
            if ' ' in words.strip() and JARGON.search(words):
                jargon.append(f'{path.name}:{number}: {literal}')
for string in ET.parse(APP / 'res/values/strings.xml').getroot().findall('string'):
    if JARGON.search(string.text or ''):
        jargon.append(f'strings.xml:{string.get("name")}: {string.text}')
assert not jargon, 'engine vocabulary in text a person reads:\n' + '\n'.join(jargon)

files = {
'android/os/Build.java': '''package android.os; public final class Build {
 public static final class VERSION { public static int SDK_INT; }
}''',
'android/os/Handler.java': 'package android.os; public class Handler {}',
'android/content/Intent.java': 'package android.content; public class Intent {}',
'android/content/IntentFilter.java': 'package android.content; public class IntentFilter {}',
'android/content/BroadcastReceiver.java': 'package android.content; public class BroadcastReceiver {}',
'android/content/Context.java': '''package android.content;
import android.os.*; import android.app.*;
public class Context {
 public static final int RECEIVER_NOT_EXPORTED = 4;
 public int oldCalls, newCalls; public String permission; public int flags;
 public final NotificationManager manager = new NotificationManager();
 public String getPackageName() { return "au.fintex.mnet"; }
 public final ContentResolver resolver = new ContentResolver();
 public ContentResolver getContentResolver() { return resolver; }
 public <T> T getSystemService(Class<T> kind) { return kind.cast(manager); }
 public Intent registerReceiver(BroadcastReceiver r, IntentFilter f, String p, Handler h) {
  if (Build.VERSION.SDK_INT >= 33) throw new AssertionError("modern receiver missing flags");
  oldCalls++; permission=p; return null;
 }
 public Intent registerReceiver(BroadcastReceiver r, IntentFilter f, String p, Handler h, int g) {
  if (Build.VERSION.SDK_INT < 33) throw new AssertionError("modern receiver on legacy API");
  newCalls++; permission=p; flags=g; return null;
 }
}''',
'android/content/ContentResolver.java': 'package android.content; public class ContentResolver { public int boots; }',
'android/provider/Settings.java': '''package android.provider; import android.content.ContentResolver;
public final class Settings {
 public static final class Global {
  public static final String BOOT_COUNT = "boot_count";
  public static int getInt(ContentResolver r, String name, int missing) {
   if (!BOOT_COUNT.equals(name)) throw new AssertionError("unexpected setting " + name);
   return r.boots == 0 ? missing : r.boots;
  }
 }
}''',
'android/app/NotificationChannel.java': '''package android.app; import android.os.Build;
public class NotificationChannel {
 public final String id; public final int importance; private final CharSequence name;
 public NotificationChannel(String id, CharSequence name, int priority) {
  if (Build.VERSION.SDK_INT < 26) throw new AssertionError("channel on legacy API");
  this.id=id; importance=priority; this.name=name;
 }
 public CharSequence getName() { return name; }
}''',
'android/app/NotificationManager.java': '''package android.app; import android.os.Build;
public class NotificationManager {
 public static final int IMPORTANCE_LOW=2, IMPORTANCE_HIGH=4; public int creates;
 public final java.util.Map<String,NotificationChannel> channels = new java.util.HashMap<>();
 public NotificationChannel getNotificationChannel(String id) {
  if (Build.VERSION.SDK_INT < 26) throw new AssertionError("channel lookup on legacy API");
  return channels.get(id);
 }
 public void createNotificationChannel(NotificationChannel c) { channels.put(c.id,c); creates++; }
}''',
'android/app/Notification.java': '''package android.app; import android.content.Context; import android.os.Build;
public class Notification {
 public static final int PRIORITY_LOW=-1, PRIORITY_HIGH=1, DEFAULT_ALL=-1;
 public static class Builder {
  public boolean modern; public int priority, defaults;
  public Builder(Context c) { if (Build.VERSION.SDK_INT >= 26) throw new AssertionError("missing channel"); }
  public Builder(Context c, String id) {
   if (Build.VERSION.SDK_INT < 26) throw new AssertionError("channel builder on legacy API"); modern=true;
  }
  public Builder setPriority(int p) { priority=p; return this; }
  public Builder setDefaults(int d) {
   if (Build.VERSION.SDK_INT >= 26) throw new AssertionError("per-notification alert on a channel API");
   defaults=d; return this;
  }
 }
}''',
'au/fintex/mnet/VpnPlatformTest.java': '''package au.fintex.mnet;
import android.app.*; import android.content.*; import android.os.Build;
public class VpnPlatformTest {
 public static void main(String[] args) {
  for (int sdk : new int[]{24,25,26,28,29,32,33,34,35,36}) {
   Build.VERSION.SDK_INT=sdk; Context c=new Context();
   Notification.Builder b=VpnPlatform.notification(c,"mesh","Mnet");
   VpnPlatform.notification(c,"mesh","Mnet");
   if (b.modern != (sdk>=26) || c.manager.creates != (sdk>=26 ? 1 : 0)) throw new AssertionError("channel policy");
   if (sdk<26 && (b.priority != Notification.PRIORITY_LOW || b.defaults != 0)) throw new AssertionError("legacy priority");
   if (sdk>=26 && c.manager.channels.get("mesh").importance != NotificationManager.IMPORTANCE_LOW) throw new AssertionError("status channel must stay quiet");
   // A viewing request must be able to appear over the app being shared.
   Notification.Builder urgent=VpnPlatform.notification(c,"session_request","Viewing requests",true);
   VpnPlatform.notification(c,"session_request","Viewing requests",true);
   if (urgent.modern != (sdk>=26) || c.manager.creates != (sdk>=26 ? 2 : 0)) throw new AssertionError("urgent channel policy");
   if (sdk>=26 && c.manager.channels.get("session_request").importance != NotificationManager.IMPORTANCE_HIGH) throw new AssertionError("request channel importance");
   if (sdk<26 && (urgent.priority != Notification.PRIORITY_HIGH || urgent.defaults != Notification.DEFAULT_ALL)) throw new AssertionError("legacy heads-up needs priority and an alert");
   VpnPlatform.registerPrivateReceiver(c,new BroadcastReceiver(),new IntentFilter());
   if (!"au.fintex.mnet.permission.PRIVATE_STATUS".equals(c.permission)) throw new AssertionError("receiver permission");
   // Android keeps a channel's first name. An update that words it better must say so again.
   VpnPlatform.notification(c,"mesh","Connection status");
   if (sdk>=26 && !"Connection status".contentEquals(c.manager.channels.get("mesh").getName())) throw new AssertionError("renamed channel kept its old name");
   if (sdk>=26 && c.manager.channels.get("mesh").importance != NotificationManager.IMPORTANCE_LOW) throw new AssertionError("renaming changed importance");
   if (c.oldCalls!=(sdk<33?1:0) || c.newCalls!=(sdk>=33?1:0)) throw new AssertionError("receiver branch");
   if (sdk>=33 && c.flags!=Context.RECEIVER_NOT_EXPORTED) throw new AssertionError("export flag");
   if (VpnPlatform.bootCount(c) != 0) throw new AssertionError("a phone that does not count its starts must read as unknown");
   c.resolver.boots=7; if (VpnPlatform.bootCount(c) != 7) throw new AssertionError("boot count");
  }
  System.out.println("PASS Android API24-36 branch matrix, channel reuse, receiver signature permission/modern non-export flag; JVM fakes only");
 }
}'''
}
with tempfile.TemporaryDirectory(prefix='mnet-android-api-') as directory:
    temp = Path(directory)
    sources = []
    for name, text in files.items():
        path = temp / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
        sources.append(str(path))
    subprocess.run(['javac', '-d', str(temp / 'classes'), *sources, str(JAVA / 'VpnPlatform.java')], check=True)
    subprocess.run(['java', '-cp', str(temp / 'classes'), 'au.fintex.mnet.VpnPlatformTest'], check=True)
print('PASS Android compatibility call-site and manifest source checks; not device/runtime proof')
