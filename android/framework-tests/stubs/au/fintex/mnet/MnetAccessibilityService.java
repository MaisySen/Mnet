package au.fintex.mnet;
public class MnetAccessibilityService {
 public static boolean hosting;
 public static MnetAccessibilityService current;
 public int injections;
 public static void setHosting(boolean value){hosting=value;}
 public static MnetAccessibilityService instance(){return current;}
 // Switched on in Android's Accessibility settings, whatever Android is doing with the service right now.
 public static boolean on=true;
 static boolean switchedOn(android.content.Context context){return on;}
 public String lastJson; public float lastScale;
 public void inject(String json,float scale){injections++;lastJson=json;lastScale=scale;}
 // Back, Home, Recents and Notifications, and typing (MnetAccessibilityService.navigate and type), recorded.
 public int navigations,typed; public String lastKey,lastText;
 public boolean navigate(String key){navigations++;lastKey=key;return true;}
 public boolean type(String text,String key){typed++;lastText=text;lastKey=key;return true;}
 // Whether Android gave the service its input method (Android 13 and later, flagInputMethodEditor).
 public static boolean typing=true;
 public boolean typingReady(){return typing;}
 // Every finger a viewer holds let go at once (MnetAccessibilityService.letGoOfEveryFinger), counted.
 public static int letGo;
 static void letGoOfEveryFinger(){letGo++;}
}
