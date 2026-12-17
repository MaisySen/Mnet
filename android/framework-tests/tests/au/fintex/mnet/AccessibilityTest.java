package au.fintex.mnet;

import android.app.Activity;
import android.content.BroadcastReceiver;
import android.content.Intent;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.TextView;
import java.lang.reflect.Field;
import java.util.ArrayList;
import java.util.List;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import org.robolectric.annotation.GraphicsMode;
import static org.junit.Assert.*;

// What a person using TalkBack, a switch, large text or an unsteady hand meets
// on each page. Real Views and real text measurement on a simulated Android.
// Not a TalkBack session and not a device.
@RunWith(RobolectricTestRunner.class)
@Config(manifest=Config.NONE,sdk=33,qualifiers="w360dp-h740dp-mdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
public class AccessibilityTest {
 private static final int TOUCH=48; // dp, and px at mdpi
 private final List<ActivityController<?>> open=new ArrayList<>();
 @Before public void fakes(){Pages.prepareFakes();}
 @After public void close(){
  for(ActivityController<?> c:open)c.pause().stop().destroy();
  Pages.resetFakes();
 }
 private static Object field(Object o,String name)throws Exception{Field f=o.getClass().getDeclaredField(name);f.setAccessible(true);return f.get(o);}
 private static void idle(){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();}
 private static View root(Activity a){return ((ViewGroup)a.findViewById(android.R.id.content)).getChildAt(0);}
 private static void layout(Activity a,int width,int height){
  View v=root(a);
  v.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(height,View.MeasureSpec.EXACTLY));
  v.layout(0,0,width,height);idle();
 }
 private static void scale(float fontScale){
  android.content.res.Resources resources=RuntimeEnvironment.getApplication().getResources();
  android.content.res.Configuration config=resources.getConfiguration();config.fontScale=fontScale;
  resources.updateConfiguration(config,null);
 }
 private static void shown(View view,List<View> out){
  if(view.getVisibility()!=View.VISIBLE)return;
  out.add(view);
  if(view instanceof ViewGroup){ViewGroup g=(ViewGroup)view;for(int i=0;i<g.getChildCount();i++)shown(g.getChildAt(i),out);}
 }
 private static List<View> shown(Activity a){List<View> all=new ArrayList<>();shown(root(a),all);return all;}
 private static String name(View v){
  String text=v instanceof TextView?String.valueOf(((TextView)v).getText()):"";
  return text.isEmpty()?v.getClass().getSimpleName():"\""+(text.length()>40?text.substring(0,40):text)+"\"";
 }
 // Something a person operates: not text that can merely be selected for copying.
 private static boolean control(View v){
  if(v instanceof EditText||v instanceof android.widget.CompoundButton)return true;
  if(v instanceof TextView&&((TextView)v).isTextSelectable())return false;
  return v.isClickable();
 }
 private static boolean labelled(Activity a,View v){
  if(v.getContentDescription()!=null&&v.getContentDescription().length()>0)return true;
  if(v instanceof EditText){
   CharSequence hint=((EditText)v).getHint();
   if(hint!=null&&hint.length()>0)return true;
   for(View other:shown(a))if(v.getId()!=View.NO_ID&&other.getLabelFor()==v.getId())return true;
   return false;
  }
  return v instanceof TextView&&((TextView)v).getText().toString().trim().length()>0;
 }
 private static int labelOf(Activity a,String label){
  for(View v:shown(a))if(v instanceof TextView&&!(v instanceof EditText)&&label.contentEquals(((TextView)v).getText()))return v.getLabelFor();
  return View.NO_ID;
 }
 private static int count(Activity a,String text){
  int n=0;for(View v:shown(a))if(v instanceof TextView&&text.contentEquals(((TextView)v).getText()))n++;return n;
 }
 private static void check(String where,Activity a,int width,int height){
  layout(a,width,height);
  int controls=0,texts=0;
  for(View v:shown(a)){
   if(control(v)){
    controls++;
    assertTrue(where+": "+name(v)+" has nothing for a screen reader to say",labelled(a,v));
    assertTrue(where+": "+name(v)+" is "+v.getWidth()+"x"+v.getHeight()+", smaller than a "+TOUCH+"dp touch target",v.getWidth()>=TOUCH&&v.getHeight()>=TOUCH);
   }
   if(v instanceof TextView&&!(v instanceof EditText)){
    TextView t=(TextView)v;android.text.Layout lines=t.getLayout();
    if(lines==null||t.getText().length()==0)continue;
    texts++;
    for(int i=0;i<lines.getLineCount();i++)assertEquals(where+": "+name(v)+" is cut short with an ellipsis",0,lines.getEllipsisCount(i));
    assertTrue(where+": "+name(v)+" needs "+lines.getHeight()+"px for its text and has "+(t.getHeight()-t.getCompoundPaddingTop()-t.getCompoundPaddingBottom()),
     lines.getHeight()<=t.getHeight()-t.getCompoundPaddingTop()-t.getCompoundPaddingBottom());
   }
  }
  // A states-table page is a picture, one sentence and one button by design, so one of each is a real page.
  assertTrue(where+": nothing was looked at ("+controls+" controls, "+texts+" texts)",controls>=1&&texts>=1);
 }
 private <T extends Activity> T start(Class<T> type,Intent intent){
  ActivityController<T> c=Robolectric.buildActivity(type,intent).create().start().resume();open.add(c);idle();return c.get();
 }
 private static void status(MainActivity a,String json)throws Exception{
  ((BroadcastReceiver)field(a,"statusReceiver")).onReceive(a,new Intent(MnetVpnService.ACTION_STATUS).putExtra(MnetVpnService.EXTRA_STATUS,json));
 }
 private void everyPage(String size,int width,int height)throws Exception{
  MainActivity home=start(MainActivity.class,null);
  check(size+" welcome",home,width,height);
  home.findViewById(R.id.have_invite_button).performClick();idle();check(size+" welcome, invite field open",home,width,height);
  assertEquals("the invite field has no lasting label for a screen reader",R.id.invite_link,labelOf(home,"Invite link"));
  ((EditText)home.findViewById(R.id.invite_link)).setText("https://example.invalid/not-an-invite");
  home.findViewById(R.id.invite_continue_button).performClick();idle();check(size+" welcome, invite refused",home,width,height);
  assertNotNull(((EditText)home.findViewById(R.id.invite_link)).getError());
  mobile.Mobile.configError="multies-unreachable";
  MainActivity unreachable=start(MainActivity.class,null);
  unreachable.findViewById(R.id.continue_multies_button).performClick();idle();check(size+" welcome, Multies cannot be reached",unreachable,width,height);
  mobile.Mobile.configError=null;

  // A phone that joined through Multies: the explanation, then Home.
  home.getSharedPreferences("mnet",0).edit().putString("server","https://control.example.com").putString("network","net_fixture").putString("name","fixture-phone")
   .putBoolean(MultiesClient.MULTIES_KEY,true).putString(MultiesClient.WORKSPACE_KEY,"A workspace with quite a long name").putString(MultiesClient.LABEL_KEY,"Priya's Galaxy S23")
   .putBoolean(MnetVpnService.JOINED_KEY,true).commit();
  MainActivity explain=start(MainActivity.class,null);
  check(size+" explanation before Android's prompt",explain,width,height);
  home.getSharedPreferences("mnet",0).edit().putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).commit();
  org.robolectric.shadows.ShadowVpnService.setPrepareResult(null);
  MainActivity joined=start(MainActivity.class,null);
  status(joined,"{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"self\":{\"owner_id\":\"u1\"}}");
  check(size+" home, connected with only this phone",joined,width,height);
  assertEquals(1,count(joined,"Only this phone so far."));
  status(joined,"{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"self\":{\"owner_id\":\"u1\"},\"peers\":["
   +"{\"name\":\"office-laptop\",\"device_name\":\"Office laptop\",\"owner_id\":\"u1\",\"ipv4\":\"100.64.0.3\",\"online\":true,\"device_id\":\"e1\",\"your_access\":\"control\"},"
   +"{\"name\":\"a-device-with-quite-a-long-name-on-this-network\",\"device_name\":\"A device with quite a long name on this network\",\"owner_id\":\"u2\",\"owner_name\":\"Someone with a long name\",\"ipv4\":\"100.127.255.254\",\"online\":true,\"relay\":true,\"device_id\":\"e2\",\"your_access\":\"view\"},"
   +"{\"name\":\"old-phone\",\"owner_id\":\"u2\",\"owner_name\":\"Someone with a long name\",\"ipv4\":\"100.64.0.9\",\"online\":false,\"device_id\":\"e3\",\"your_access\":\"see\"}]}");
  check(size+" home, connected with a device list",joined,width,height);
  for(View v:shown(joined))if(v.isClickable()&&v instanceof android.widget.LinearLayout)
   assertTrue("a device row has nothing for a screen reader to say",v.getContentDescription()!=null&&v.getContentDescription().length()>0);
  status(joined,"{\"status\":\"down\",\"failure\":\"server-error\",\"last_error\":\"fixture engine wording\"}");check(size+" home, failed with Try again",joined,width,height);
  status(joined,"{\"status\":\"up\",\"removed\":true}");check(size+" removed, Join again",joined,width,height);
  home.getSharedPreferences("mnet",0).edit().remove(MultiesClient.REMOVED_KEY).putBoolean(MultiesClient.OFF_KEY,true).commit();
  check(size+" switched off",start(MainActivity.class,null),width,height);

  SettingsActivity settings=start(SettingsActivity.class,null);
  check(size+" settings",settings,width,height);
  settings.findViewById(R.id.manual_setup_button).performClick();settings.findViewById(R.id.technical_details_button).performClick();idle();
  check(size+" settings, manual setup and details open",settings,width,height);
  home.getSharedPreferences("mnet",0).edit().clear().commit();
  // The invite field once it holds an invite: a summary, with the same lasting label.
  MainActivity fresh=start(MainActivity.class,null);
  fresh.findViewById(R.id.have_invite_button).performClick();idle();
  ((EditText)fresh.findViewById(R.id.invite_link)).setText("https://control.example.com/invite#n=home&k=mnet_AbC-123_xyzAbC-123_xyzAbC-123_x");
  assertEquals("home on control.example.com",((EditText)fresh.findViewById(R.id.invite_link)).getText().toString());
  check(size+" welcome, invite field holding an invite",fresh,width,height);assertEquals(R.id.invite_link,labelOf(fresh,"Invite link"));

  check(size+" hosting",start(HostingActivity.class,null),width,height);

  // Who can use this phone, Always allow and History, with sample sharing.
  SharingStore.worker=Runnable::run;SharingStore.forget();MnetVpnService.node=new mobile.Node();
  home.getSharedPreferences("mnet",0).edit().putBoolean(MultiesClient.MULTIES_KEY,true).putString(MultiesClient.WORKSPACE_KEY,"A workspace with quite a long name").putString(MultiesClient.OWNER_KEY,"Priya").commit();
  long now=System.currentTimeMillis();
  mobile.Mobile.sharing.view="{\"device\":{\"id\":\"e0\",\"name\":\"Priya's Galaxy S23 with a long name\",\"platform\":\"android\"},"
   +"\"grants\":[{\"kind\":\"mine\",\"id\":\"\",\"name\":\"\",\"level\":\"control\"},{\"kind\":\"person\",\"id\":\"u2\",\"name\":\"Someone with a long name\",\"level\":\"view\"}],"
   +"\"people\":[{\"id\":\"u2\",\"name\":\"Someone with a long name\"}],\"devices\":[{\"id\":\"e1\",\"name\":\"Office laptop\",\"platform\":\"windows\"}],"
   +"\"policy\":{\"always_allowed\":true},\"always_stop\":0,\"notices\":[],"
   +"\"history\":[{\"id\":\"s1\",\"viewer\":\"Someone with a long name\",\"viewer_device\":\"A phone\",\"level\":\"control\",\"unattended\":true,\"started_ms\":"+(now-3_600_000L)+",\"ended_ms\":"+(now-3_000_000L)+",\"ended_by\":\"host\"}],"
   +"\"always\":[{\"kind\":\"person\",\"id\":\"u2\",\"name\":\"Someone with a long name\",\"level\":\"view\",\"until\":"+(now+3_600_000L)+",\"new_device\":true}],\"paused\":true,\"stale\":false,\"suspended\":false}";
  DeviceActivity device=start(DeviceActivity.class,null);
  check(size+" who can use this phone",device,width,height);
  for(View v:shown(device))if("grant-person:u2".equals(v.getTag())){v.performClick();break;}
  idle();
  android.app.Dialog grant=(android.app.Dialog)field(device,"sheet");View sheetRoot=grant.getWindow().getDecorView();
  sheetRoot.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(height,View.MeasureSpec.AT_MOST));sheetRoot.layout(0,0,width,sheetRoot.getMeasuredHeight());
  for(View v:Pages.all(sheetRoot))if(v.getVisibility()==View.VISIBLE&&control(v)){
   assertTrue(size+" grant sheet: "+name(v)+" has nothing for a screen reader to say",labelled(device,v));
   assertTrue(size+" grant sheet: "+name(v)+" is "+v.getWidth()+"x"+v.getHeight(),v.getWidth()>=TOUCH&&v.getHeight()>=TOUCH);
  }
  grant.dismiss();
  check(size+" Always allow",start(AlwaysActivity.class,new Intent().putExtra(AlwaysActivity.EXTRA_KIND,"person").putExtra(AlwaysActivity.EXTRA_ID,"u2")
   .putExtra(AlwaysActivity.EXTRA_NAME,"Someone with a long name").putExtra(AlwaysActivity.EXTRA_LEVEL,"view")),width,height);
  check(size+" history",start(HistoryActivity.class,null),width,height);
  home.getSharedPreferences("mnet",0).edit().clear().commit();MnetVpnService.node=null;

  MnetVpnService.node=null;
  check(size+" viewer, not connected",start(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.3")),width,height);
  check(size+" viewer, device chosen by name",start(ViewerActivity.class,new Intent().putExtra("peer_ip","100.127.255.254").putExtra("peer_name","a-device-with-quite-a-long-name-on-this-network")),width,height);
  mobile.SessionViewer session=new mobile.SessionViewer();
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks callback,mobile.ControlCallbacks control){return session;}};
  ViewerActivity viewer=start(ViewerActivity.class,new Intent().putExtra("peer_ip","100.127.255.254"));
  @SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate=(ViewerGate<mobile.SessionViewer>)field(viewer,"viewers");
  long until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(gate.current()==null&&System.nanoTime()<until){idle();Thread.sleep(1);}
  assertSame(session,gate.current());
  check(size+" viewer, connected",viewer,width,height);
  for(View v:shown(viewer))if(v instanceof Button&&"Open session chat".contentEquals(((Button)v).getText())){v.performClick();break;}
  check(size+" viewer, chat open",viewer,width,height);
 }
 @Test public void controlsAreNamedAndLargeEnoughAndTextIsWhole()throws Exception{everyPage("360dp",360,740);}
 @Test public void sameAtLargeText()throws Exception{scale(1.3f);everyPage("360dp at 1.3",360,740);}
 @Test @Config(qualifiers="w320dp-h640dp-mdpi") public void sameAtLargestTextOnASmallPhone()throws Exception{scale(2.0f);everyPage("320dp at 2.0",320,640);}

 // Text follows the size the person chose in Android Settings.
 @Test public void textSizesFollowTheSystemFontSize()throws Exception{
  List<Float> normal=new ArrayList<>();
  for(View v:shown(start(MainActivity.class,null)))if(v instanceof TextView)normal.add(((TextView)v).getTextSize());
  for(View v:shown(start(HostingActivity.class,null)))if(v instanceof TextView)normal.add(((TextView)v).getTextSize());
  scale(2.0f);
  List<Float> large=new ArrayList<>();
  for(View v:shown(start(MainActivity.class,null)))if(v instanceof TextView)large.add(((TextView)v).getTextSize());
  for(View v:shown(start(HostingActivity.class,null)))if(v instanceof TextView)large.add(((TextView)v).getTextSize());
  assertEquals(normal.size(),large.size());assertTrue(normal.size()>10);
  for(int i=0;i<normal.size();i++)assertEquals("text "+i+" does not follow the system font size",normal.get(i)*2,large.get(i),0.51f);
 }

 // A screen reader says a change only if the view that changed asks for it.
 @Test public void connectionAndSharingStateChangesAreAnnounced()throws Exception{
  MainActivity home=start(MainActivity.class,null);
  assertEquals("Connected, Connecting and the offline sentence are not announced",
   View.ACCESSIBILITY_LIVE_REGION_POLITE,((View)field(home,"statusTitle")).getAccessibilityLiveRegion());
  assertEquals("what to do next is not announced",View.ACCESSIBILITY_LIVE_REGION_POLITE,((View)field(home,"statusHint")).getAccessibilityLiveRegion());
  assertEquals("a problem on Welcome is not announced",View.ACCESSIBILITY_LIVE_REGION_POLITE,((View)field(home,"welcomeNote")).getAccessibilityLiveRegion());
  assertEquals("a state such as removed is not announced",View.ACCESSIBILITY_LIVE_REGION_POLITE,((View)field(home,"problemText")).getAccessibilityLiveRegion());
  HostingActivity hosting=start(HostingActivity.class,null);
  assertEquals("sharing started or stopped is not announced",View.ACCESSIBILITY_LIVE_REGION_POLITE,((View)field(hosting,"hostStatus")).getAccessibilityLiveRegion());
  ViewerActivity viewer=start(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.3"));
  assertEquals(View.ACCESSIBILITY_LIVE_REGION_POLITE,((View)field(viewer,"sessionStatus")).getAccessibilityLiveRegion());
  assertEquals(View.ACCESSIBILITY_LIVE_REGION_POLITE,((View)field(viewer,"controlStatus")).getAccessibilityLiveRegion());
 }

 // The activity list grows by a line at a time. Reading the whole list again
 // for each line would bury the news, so only the new line is spoken.
 @Test public void newSessionActivityIsSpokenOneLineAtATime()throws Exception{
  Shadows.shadowOf((android.view.accessibility.AccessibilityManager)RuntimeEnvironment.getApplication().getSystemService(android.content.Context.ACCESSIBILITY_SERVICE)).setEnabled(true);
  HostingActivity hosting=start(HostingActivity.class,null);layout(hosting,360,740);
  List<String> spoken=new ArrayList<>();
  ((View)root(hosting).getParent()).setAccessibilityDelegate(new View.AccessibilityDelegate(){
   @Override public boolean onRequestSendAccessibilityEvent(ViewGroup host,View child,android.view.accessibility.AccessibilityEvent event){
    if(event.getEventType()==android.view.accessibility.AccessibilityEvent.TYPE_ANNOUNCEMENT)spoken.add(String.valueOf(event.getText()));
    return true;
   }
  });
  BroadcastReceiver receiver=(BroadcastReceiver)field(hosting,"receiver");
  HostSessionService.record("viewing approved; remote control is off");
  receiver.onReceive(hosting,new Intent(HostSessionService.ACTION_LOG));idle();
  assertEquals(spoken.toString(),1,spoken.size());assertTrue(spoken.get(0),spoken.get(0).contains("viewing approved; remote control is off"));
  // Read again with nothing new: nothing is said twice.
  receiver.onReceive(hosting,new Intent(HostSessionService.ACTION_LOG));idle();
  assertEquals(spoken.toString(),1,spoken.size());
  HostSessionService.record("session ended");
  receiver.onReceive(hosting,new Intent(HostSessionService.ACTION_LOG));idle();
  assertEquals(spoken.toString(),2,spoken.size());assertTrue(spoken.get(1).contains("session ended"));assertFalse(spoken.get(1).contains("viewing approved"));
 }
}
