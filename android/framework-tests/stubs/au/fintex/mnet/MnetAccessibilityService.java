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
}
