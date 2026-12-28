package au.fintex.mnet;
import android.content.*;
import android.widget.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static au.fintex.mnet.Pages.*;

// The permission pages as a person uses them: what Home lists and offers, the
// fingerprint, face or PIN before anything opens without asking or Always allow
// is turned on or back on, the cards, the device page and the Always allow
// page. The engine's Sharing is a fake that records every call.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={26,33})
public class PermissionsPagesTest {
 private ActivityController<MainActivity> home;
 private final java.util.List<String> asked=new java.util.ArrayList<>();
 private volatile boolean confirms=true;
 @Before public void fakes(){
  prepareFakes();
  UserCheck.fake=(page,why,then)->{asked.add(why);if(confirms)then.confirmed();};
  MnetVpnService.node=new mobile.Node();
  SharedPreferences prefs=RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0);
  prefs.edit().putString("server","https://control.example").putString("network","net_fixture").putString("name","fixture-phone").putString("authkey","")
   .putBoolean(MultiesClient.MULTIES_KEY,true).putString(MultiesClient.WORKSPACE_KEY,"Fintex").putString(MultiesClient.LABEL_KEY,"Bidur's Galaxy S23")
   .putString(MultiesClient.OWNER_KEY,"Bidur").putBoolean(MnetVpnService.JOINED_KEY,true).putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).commit();
  org.robolectric.shadows.ShadowVpnService.setPrepareResult(null);
  Shadows.shadowOf(RuntimeEnvironment.getApplication()).grantPermissions(android.Manifest.permission.POST_NOTIFICATIONS);
 }
 @After public void reset(){if(home!=null)home.pause().stop().destroy();RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().clear().commit();resetFakes();}

 static String view(String always,boolean paused,String notices){
  return "{\"device\":{\"id\":\"enr_s23\",\"name\":\"Bidur's Galaxy S23\",\"platform\":\"android\"},"
   +"\"grants\":[{\"kind\":\"mine\",\"id\":\"\",\"name\":\"\",\"level\":\"control\"},{\"kind\":\"person\",\"id\":\"usr_sam\",\"name\":\"Sam\",\"level\":\"view\"}],"
   +"\"people\":[{\"id\":\"usr_sam\",\"name\":\"Sam\"},{\"id\":\"usr_maya\",\"name\":\"Maya\"}],"
   +"\"devices\":[{\"id\":\"enr_pc\",\"name\":\"Bidur's PC\",\"platform\":\"windows\"}],"
   +"\"policy\":{\"always_allowed\":true},\"always_stop\":0,\"history\":[],\"notices\":"+notices+",\"always\":"+always+",\"paused\":"+paused+",\"stale\":false,\"suspended\":false}";
 }
 static final String SAM_ALWAYS="[{\"kind\":\"person\",\"id\":\"usr_sam\",\"name\":\"Sam\",\"level\":\"view\",\"until\":"+(System.currentTimeMillis()+3_600_000L)+",\"new_device\":false}]";

 private MainActivity open(String status)throws Exception{
  home=Robolectric.buildActivity(MainActivity.class).create().start().resume();idle();
  MainActivity a=home.get();
  ((BroadcastReceiver)field(a,"statusReceiver")).onReceive(a,new Intent(MnetVpnService.ACTION_STATUS).putExtra(MnetVpnService.EXTRA_STATUS,status));idle();
  return a;
 }
 private static String up(String peers,String seen){
  return "{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"workspace_name\":\"Fintex\",\"self\":{\"owner_id\":\"usr_bidur\",\"owner_name\":\"Bidur\"},\"peers\":["+peers+"],\"seen\":["+seen+"]}";
 }
 private static String peer(String name,String label,String owner,String ownerName,String ip,String yours,String always){
  return "{\"name\":\""+name+"\",\"device_name\":\""+label+"\",\"owner_id\":\""+owner+"\",\"owner_name\":\""+ownerName+"\",\"online\":true,\"ipv4\":\""+ip+"\",\"platform\":\"windows\",\"device_id\":\"enr-"+name+"\",\"your_access\":\""+yours+"\",\"their_access\":\"view\",\"always_for_me\":\""+always+"\"}";
 }
 private static android.view.View row(android.app.Activity a,String label){
  for(android.view.View v:all(a.findViewById(android.R.id.content)))if(MainActivity.ROW_TAG.equals(v.getTag())){
   StringBuilder t=new StringBuilder();collectShownText(v,t);if(t.toString().startsWith(label+"\n"))return v;
  }
  return null;
 }
 private static String rowLine(android.app.Activity a,String label){StringBuilder t=new StringBuilder();collectShownText(row(a,label),t);return t.toString().trim().replace('\n','|');}
 private android.app.Dialog sheet(MainActivity a)throws Exception{return (android.app.Dialog)field(a,"sheet");}

 // Home: what others shared with this person and what they may do; see-only is never openable; nothing shared says so.
 @Test public void homeListsWhatIsSharedWithWhatEachMayDo()throws Exception{
  MainActivity a=open(up(peer("sams-phone","Sam's phone","usr_sam","Sam","100.64.0.5","view","none")+","+peer("hidden","Hidden","usr_maya","Maya","100.64.0.6","none","none"),
   "{\"device_id\":\"enr_meet\",\"device_name\":\"Meeting room PC\",\"owner_id\":\"usr_maya\",\"owner_name\":\"Maya\",\"platform\":\"windows\",\"online\":true,\"your_access\":\"see\"}"));
  assertEquals("Sam's phone|Online · View only",rowLine(a,"Sam's phone"));
  assertEquals("Meeting room PC|Online · See only",rowLine(a,"Meeting room PC"));
  assertNull("a device with nothing for this person was listed",row(a,"Hidden"));
  assertFalse(shownText(a).contains("Hidden"));
  assertFalse(visible(a.findViewById(R.id.none_shared)));
  row(a,"Meeting room PC").performClick();idle();
  assertFalse("a see-only device can be opened",((Button)sheet(a).findViewById(R.id.sheet_view_button)).isEnabled());
  assertEquals("You can see this PC is there. To view it, ask Maya.",((TextView)sheet(a).findViewById(R.id.sheet_view_reason)).getText().toString());
  sheet(a).dismiss();
  row(a,"Sam's phone").performClick();idle();
  assertEquals("Sam taps Allow each time. To control it too, ask Sam.",((TextView)sheet(a).findViewById(R.id.sheet_view_reason)).getText().toString());
  assertEquals("Show my screen now",((Button)a.findViewById(R.id.host_session_button)).getText().toString());
 }

 @Test public void nothingSharedYetSaysSo()throws Exception{
  MainActivity a=open(up("",""));
  assertTrue(visible(a.findViewById(R.id.none_shared)));
  assertTrue(shownText(a).contains("Nothing shared with you yet."));assertTrue(shownText(a).contains("When someone shares a device, it appears here."));
 }

 // A device that opens without asking: the fingerprint, face or PIN first, and only then may the dial say so.
 @Test public void openingWithoutAskingNeedsAConfirmationFirst()throws Exception{
  MainActivity a=open(up(peer("bidur-pc","Bidur's PC","usr_bidur","Bidur","100.64.0.3","control","control"),""));
  row(a,"Bidur's PC").performClick();idle();
  assertEquals("Opens without asking. You only confirm it's you.",((TextView)sheet(a).findViewById(R.id.sheet_view_reason)).getText().toString());
  confirms=false;sheet(a).findViewById(R.id.sheet_view_button).performClick();idle();
  assertEquals(java.util.Arrays.asList("To open Bidur's PC"),asked);
  assertNull("opened without a confirmation",Shadows.shadowOf(a).getNextStartedActivity());
  confirms=true;Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(1));sheet(a).findViewById(R.id.sheet_view_button).performClick();idle();
  Intent viewer=Shadows.shadowOf(a).getNextStartedActivity();assertNotNull(viewer);
  assertEquals(ViewerActivity.class.getName(),viewer.getComponent().getClassName());
  assertTrue(viewer.getBooleanExtra(ViewerActivity.EXTRA_VERIFIED,false));
  assertTrue("the confirmation was not recorded",Verified.fresh(android.os.SystemClock.elapsedRealtime()));
 }

 // A phone without a screen lock cannot confirm anyone: it says so, and the host asks someone there.
 @Test public void withoutAScreenLockTheHostAsks()throws Exception{
  UserCheck.fakeSecure=false;
  MainActivity a=open(up(peer("bidur-pc","Bidur's PC","usr_bidur","Bidur","100.64.0.3","control","control"),""));
  row(a,"Bidur's PC").performClick();idle();
  assertEquals("This phone has no screen lock, so someone there has to tap Allow.",((TextView)sheet(a).findViewById(R.id.sheet_view_reason)).getText().toString());
  sheet(a).findViewById(R.id.sheet_view_button).performClick();idle();
  assertTrue(asked.isEmpty());
  Intent viewer=Shadows.shadowOf(a).getNextStartedActivity();assertNotNull(viewer);
  assertFalse(viewer.getBooleanExtra(ViewerActivity.EXTRA_VERIFIED,true));
 }

 // Paused after Stop: Turn back on needs the fingerprint, face or PIN again (the owner's decision 1).
 @Test public void turningAlwaysAllowBackOnNeedsAConfirmation()throws Exception{
  mobile.Mobile.sharing.view=view(SAM_ALWAYS,true,"[]");
  MainActivity a=open(up("",""));
  assertTrue(shownText(a).contains("Always allow is paused"));
  confirms=false;a.findViewById(R.id.resume_always_button).performClick();idle();
  assertEquals(java.util.Arrays.asList("To turn Always allow back on"),asked);
  assertFalse("turned back on without a confirmation",mobile.Mobile.sharing.calls.contains("resume"));
  confirms=true;a.findViewById(R.id.resume_always_button).performClick();idle();
  assertTrue(mobile.Mobile.sharing.calls.contains("resume"));
  // No screen lock: said plainly, and nothing changes.
  mobile.Mobile.sharing.calls.clear();UserCheck.fakeSecure=false;
  a.findViewById(R.id.resume_always_button).performClick();idle();
  assertEquals(UserCheck.NO_LOCK,message(latestDialog()));assertFalse(mobile.Mobile.sharing.calls.contains("resume"));
 }

 @Test public void sharingThatStoppedIsSaidWithStartSharing()throws Exception{
  mobile.Mobile.sharing.view=view(SAM_ALWAYS,false,"[]");
  MainActivity a=open(up("",""));
  assertTrue(shownText(a).contains("Screen sharing has stopped"));
  assertTrue(shownText(a).contains("Always allow works again when you start sharing."));
  assertTrue(rowLine(a,"Bidur's Galaxy S23").endsWith("This phone · Sharing stopped"));
 }

 // Notices: Opened without asking, a new device, It was me and It wasn't me.
 @Test public void noticesAreMarkedSeenAndANewDeviceCanBeRemoved()throws Exception{
  long start=System.currentTimeMillis()-30*60_000L;
  String opened="{\"kind\":\"opened\",\"device\":\"Bidur's Galaxy S23\",\"session\":{\"id\":\"ses_1\",\"viewer\":\"Sam\",\"viewer_device\":\"Sam's phone\",\"level\":\"view\",\"unattended\":true,\"started_ms\":"+start+",\"ended_ms\":"+(start+12*60_000L)+",\"ended_by\":\"viewer\"}}";
  String joined="{\"kind\":\"joined\",\"id\":\"enr_new\",\"name\":\"Pixel 7\",\"at_ms\":"+start+"}";
  mobile.Mobile.sharing.view=view("[]",false,"["+opened+","+joined+"]");
  MainActivity a=open(up("",""));
  String shown=shownText(a);
  assertTrue(shown.contains("Sam viewed this phone"));assertTrue(shown,shown.contains("for 12 minutes. Opened without asking."));
  assertTrue(shown.contains("Pixel 7 joined your account"));
  ImageButton dismiss=null;for(android.view.View v:all(a.findViewById(R.id.home_cards)))if(v instanceof ImageButton&&String.valueOf(v.getContentDescription()).startsWith("Dismiss: Sam viewed"))dismiss=(ImageButton)v;
  assertNotNull(dismiss);dismiss.performClick();idle();
  assertTrue(mobile.Mobile.sharing.calls.toString(),mobile.Mobile.sharing.calls.contains("seen [\"ses_1\"] "));
  Button notMe=null;for(android.view.View v:all(a.findViewById(R.id.home_cards)))if(v instanceof Button&&"It wasn't me".contentEquals(((Button)v).getText()))notMe=(Button)v;
  notMe.performClick();idle();
  assertEquals("Remove Pixel 7?",title(latestDialog()));
  click(latestDialog(),android.app.AlertDialog.BUTTON_POSITIVE);
  assertTrue(mobile.Mobile.sharing.calls.contains("remove enr_new"));
 }

 // The device page: who can use this phone, sharing with someone, taking access away, and an older server.
 @Test public void theDevicePageSharesAndTakesAway()throws Exception{
  mobile.Mobile.sharing.view=view("[]",false,"[]");
  ActivityController<DeviceActivity> c=Robolectric.buildActivity(DeviceActivity.class).create().start().resume();idle();
  DeviceActivity d=c.get();
  try{
   String shown=shownText(d);
   assertTrue(shown.contains("Who can use this phone"));assertTrue(shown.contains("My devices"));assertTrue(shown.contains("Control · Ask me"));
   assertTrue(shown.contains("View · Ask me"));assertTrue(shown.contains("Off. Someone here taps Allow each time."));
   d.findViewById(R.id.share_with_button).performClick();idle();
   android.app.Dialog sheet=(android.app.Dialog)field(d,"sheet");
   android.view.View maya=null;for(android.view.View v:all(sheet.getWindow().getDecorView()))if("pick-person:usr_maya".equals(v.getTag()))maya=v;
   maya.performClick();idle();sheet=(android.app.Dialog)field(d,"sheet");
   assertEquals("Maya can watch this phone's screen. You tap Allow each time.",((TextView)sheet.findViewById(R.id.level_line)).getText().toString());
   sheet.findViewById(R.id.grant_share_button).performClick();idle();
   assertTrue(mobile.Mobile.sharing.calls.toString(),mobile.Mobile.sharing.calls.contains("grant person usr_maya view"));
   // Less counts at once, offline too.
   Connection.forced=false;
   android.view.View sam=null;for(android.view.View v:all(d.findViewById(R.id.device_grants)))if("grant-person:usr_sam".equals(v.getTag()))sam=v;
   sam.performClick();idle();sheet=(android.app.Dialog)field(d,"sheet");
   android.view.View see=null,control=null;for(android.view.View v:all(sheet.getWindow().getDecorView())){if("level-see".equals(v.getTag()))see=v;if("level-control".equals(v.getTag()))control=v;}
   assertFalse("more was offered offline",control.isEnabled());
   see.performClick();idle();
   assertTrue(mobile.Mobile.sharing.calls.contains("grant person usr_sam see"));
   Connection.forced=true;
  }finally{c.pause().stop().destroy();}
 }

 @Test public void anOlderServerSaysNotAvailableYet()throws Exception{
  mobile.Mobile.sharing.view="{}";mobile.Mobile.sharing.error=SharingStore.NOT_AVAILABLE;
  ActivityController<DeviceActivity> c=Robolectric.buildActivity(DeviceActivity.class).create().start().resume();idle();
  try{
   assertEquals("Not available yet. Try again later.",((TextView)c.get().findViewById(R.id.device_state_text)).getText().toString());
  }finally{c.pause().stop().destroy();}
 }

 // Always allow for a person: an end within 90 days, the confirmation, Android's sharing prompt, then Multies.
 @Test public void alwaysAllowForAPersonConfirmsThenSharesThenTurnsOn()throws Exception{
  mobile.Mobile.sharing.view=view("[]",false,"[]");SharingStore.refresh(RuntimeEnvironment.getApplication(),null);idle();
  ActivityController<AlwaysActivity> c=Robolectric.buildActivity(AlwaysActivity.class,new Intent()
   .putExtra(AlwaysActivity.EXTRA_KIND,"person").putExtra(AlwaysActivity.EXTRA_ID,"usr_sam").putExtra(AlwaysActivity.EXTRA_NAME,"Sam").putExtra(AlwaysActivity.EXTRA_LEVEL,"view")).create().start().resume();idle();
  AlwaysActivity a=c.get();
  try{
   String shown=shownText(a);
   assertTrue(shown.contains("Sam can view this phone without asking, even when nobody is there."));
   assertFalse("a person was offered no end",shown.contains("Until I turn it off"));
   // What happens when this phone locks, for its Android version, as measured (ScreenKeeperTest has each version).
   assertTrue(shown,shown.contains(ScreenKeeper.whenLocked(android.os.Build.VERSION.SDK_INT)));
   // Choosing A date: that choice is the one checked, for the eye and for TalkBack, and its last day is offered.
   android.view.View date=null,today=null;for(android.view.View v:all(a.findViewById(android.R.id.content))){if("until-date".equals(v.getTag()))date=v;if("until-today".equals(v.getTag()))today=v;}
   assertTrue("a person gets today first",((RadioButton)today).isChecked());
   date.performClick();idle();
   for(android.view.View v:all(a.findViewById(android.R.id.content))){
    if(!(v instanceof RadioButton)||v.getTag()==null)continue;
    boolean want="until-date".equals(v.getTag());
    assertEquals(v.getTag()+" checked",want,((RadioButton)v).isChecked());
    android.view.accessibility.AccessibilityNodeInfo info=v.createAccessibilityNodeInfo();
    assertEquals(v.getTag()+" as TalkBack reads it",want,info.isChecked());
   }
   assertTrue(visible(a.findViewById(R.id.always_last_day)));
   assertTrue(shownText(a).contains("Until the end of"));
   confirms=false;a.findViewById(R.id.always_turn_on).performClick();idle();
   assertEquals(java.util.Arrays.asList("To turn on Always allow for Sam"),asked);
   assertNull("Android's prompt before a confirmation",Shadows.shadowOf(a).getNextStartedActivityForResult());
   confirms=true;a.findViewById(R.id.always_turn_on).performClick();idle();
   org.robolectric.shadows.ShadowActivity.IntentForResult prompt=Shadows.shadowOf(a).getNextStartedActivityForResult();
   assertNotNull("no sharing prompt",prompt);
   Shadows.shadowOf(a).receiveResult(prompt.intent,android.app.Activity.RESULT_OK,new Intent());idle();
   String call=null;for(String made:mobile.Mobile.sharing.calls)if(made.startsWith("always person usr_sam view "))call=made;
   assertNotNull(mobile.Mobile.sharing.calls.toString(),call);
   long until=Long.parseLong(call.substring(call.lastIndexOf(' ')+1));
   // A date was chosen above: the first guess is a week away, ending at the end of that day.
   java.util.TimeZone tz=java.util.TimeZone.getDefault();long now=System.currentTimeMillis();
   assertEquals("the chosen date's end",AlwaysUntil.until(AlwaysUntil.DATE,true,now,AlwaysUntil.firstGuess(now,tz),tz),until);
   Intent kept=Shadows.shadowOf(a).getNextStartedService();assertNotNull(kept);assertTrue(kept.getBooleanExtra(HostSessionService.EXTRA_KEEP,false));
  }finally{c.pause().stop().destroy();}
 }

 // Always allow with Control names what control includes, in the words of the control question; View does not.
 @Test public void alwaysAllowWithControlSaysWhatControlIncludes()throws Exception{
  mobile.Mobile.sharing.view=view("[]",false,"[]");SharingStore.refresh(RuntimeEnvironment.getApplication(),null);idle();
  ActivityController<AlwaysActivity> c=Robolectric.buildActivity(AlwaysActivity.class,new Intent()
   .putExtra(AlwaysActivity.EXTRA_KIND,"person").putExtra(AlwaysActivity.EXTRA_ID,"usr_sam").putExtra(AlwaysActivity.EXTRA_NAME,"Sam").putExtra(AlwaysActivity.EXTRA_LEVEL,"view")).create().start().resume();idle();
  AlwaysActivity a=c.get();
  try{
   String includes="tap, swipe, type and use Back, Home, Recents and the notification shade";
   assertTrue(HostSessionService.controlWords("Sam").contains("will be able to "+includes+" on this phone"));
   assertEquals("Sam can view this phone without asking, even when nobody is there.",((TextView)a.findViewById(R.id.always_says)).getText().toString());
   a.findViewById(android.R.id.content).findViewWithTag("level-control").performClick();idle();
   assertEquals("Sam can view and control this phone without asking, even when nobody is there. Sam will be able to "+includes+".",((TextView)a.findViewById(R.id.always_says)).getText().toString());
   a.findViewById(android.R.id.content).findViewWithTag("level-view").performClick();idle();
   assertFalse(shownText(a).contains(includes));
  }finally{c.pause().stop().destroy();}
 }

 // Raising someone already always allowed from View to Control asks with the same words; lowering asks nothing.
 @Test public void raisingAnAlwaysAllowToControlSaysWhatControlIncludes()throws Exception{
  mobile.Mobile.sharing.view=view(SAM_ALWAYS,false,"[]");
  ActivityController<DeviceActivity> c=Robolectric.buildActivity(DeviceActivity.class).create().start().resume();idle();
  DeviceActivity d=c.get();
  try{
   d.findViewById(R.id.device_grants).findViewWithTag("grant-person:usr_sam").performClick();idle();
   confirms=false;
   ((android.app.Dialog)field(d,"sheet")).getWindow().getDecorView().findViewWithTag("level-control").performClick();idle();
   assertEquals(java.util.Arrays.asList("To let Sam control this phone. Sam will be able to tap, swipe, type and use Back, Home, Recents and the notification shade, even when nobody is there"),asked);
   for(String made:mobile.Mobile.sharing.calls)assertFalse("raised without a confirmation: "+made,made.contains("usr_sam control"));
  }finally{c.pause().stop().destroy();}
 }

 // Always allow with Control, given before control included typing and the phone's buttons:
 // the engine keeps it at View, and Home says so until control is allowed again or the card is closed.
 static final String PC_AGAIN="[{\"kind\":\"device\",\"id\":\"enr_pc\",\"name\":\"Office PC\",\"level\":\"view\",\"until\":null,\"new_device\":false,\"control_again\":true}]";
 private static android.view.View controlNotice(android.app.Activity a){return a.findViewById(android.R.id.content).findViewWithTag("notice-control-enr_pc");}
 private MainActivity reopen()throws Exception{home.pause().stop().destroy();home=null;return open(up("",""));}
 private static android.view.View closeButton(android.view.View card){
  for(android.view.View v:all(card))if(v.getContentDescription()!=null&&v.getContentDescription().toString().startsWith("Dismiss: Allow "))return v;
  throw new AssertionError("the notice cannot be closed");
 }
 @Test public void anEarlierAlwaysAllowWithControlIsAskedForAgain()throws Exception{
  mobile.Mobile.sharing.view=view(PC_AGAIN,false,"[]");
  MainActivity a=open(up("",""));
  assertNotNull("not told",controlNotice(a));
  assertTrue(shownText(a),shownText(a).contains("Control now includes more: tap, swipe, type and use Back, Home, Recents and the notification shade. Until you allow it again, "));
  assertTrue(shownText(a),shownText(a).contains(" can only view this phone when nobody is there."));
  assertNull("the notice is a dialog in the way",latestDialog());
  assertTrue("sharing cannot be started beside the notice",a.findViewById(R.id.start_sharing_button).isEnabled());
  // Not lost to a page that was drawn again before anyone read it.
  a=reopen();
  assertNotNull(controlNotice(a));
  closeButton(controlNotice(a)).performClick();idle();
  assertNull("still there once closed",controlNotice(a));
  assertTrue("the other cards went with it",visible(a.findViewById(R.id.start_sharing_button)));
  assertNull("told again",controlNotice(reopen()));
 }
 @Test public void theControlNoticeLeadsToAllowingItAndStaysUntilThatIsDone()throws Exception{
  mobile.Mobile.sharing.view=view(PC_AGAIN,false,"[]");
  MainActivity a=open(up("",""));
  Button again=null;for(android.view.View v:all(controlNotice(a)))if(v instanceof Button)again=(Button)v;
  assertEquals("Allow control",again.getText().toString());
  again.performClick();idle();
  Intent next=Shadows.shadowOf(a).getNextStartedActivity();
  assertEquals(AlwaysActivity.class.getName(),next.getComponent().getClassName());
  assertEquals("device",next.getStringExtra(AlwaysActivity.EXTRA_KIND));
  assertEquals("enr_pc",next.getStringExtra(AlwaysActivity.EXTRA_ID));
  assertEquals("control",next.getStringExtra(AlwaysActivity.EXTRA_LEVEL));
  // Backed out of: still to be decided.
  a=reopen();
  assertNotNull("gone though nothing was allowed",controlNotice(a));
  mobile.Mobile.sharing.view=view(PC_AGAIN.replace("\"view\"","\"control\"").replace(",\"control_again\":true",""),false,"[]");SharingStore.refresh(a,null);idle();
  assertNull("asked again once allowed",controlNotice(a));
 }
 // A new install, one with View only, or Control given with today's words: nothing to say.
 @Test public void withoutAnEarlierControlNobodyIsAskedAgain()throws Exception{
  for(String now:new String[]{"[]",SAM_ALWAYS,PC_AGAIN.replace("\"view\"","\"control\"").replace(",\"control_again\":true","")}){
   mobile.Mobile.sharing.view=view(now,false,"[]");
   MainActivity a=home==null?open(up("","")):reopen();
   assertNull("asked again: "+now,controlNotice(a));
  }
 }
 // While Always allow is paused nothing can be turned on: it is said, without a button that leads nowhere.
 @Test public void whilePausedTheControlNoticeOffersNothingToTurnOn()throws Exception{
  mobile.Mobile.sharing.view=view(PC_AGAIN,true,"[]");
  MainActivity a=open(up("",""));
  assertNotNull(controlNotice(a));
  for(android.view.View v:all(controlNotice(a)))assertFalse("a button that does nothing",v instanceof Button);
 }

 // A new device of a person whose control is to be asked for again: including it opens the
 // page that asks, instead of settling the entry at View.
 @Test public void includingANewDeviceStillAsksForControlAgain()throws Exception{
  mobile.Mobile.sharing.view=view(SAM_ALWAYS.replace("\"new_device\":false","\"new_device\":true,\"control_again\":true"),false,"[]");
  ActivityController<DeviceActivity> c=Robolectric.buildActivity(DeviceActivity.class).create().start().resume();idle();
  DeviceActivity d=c.get();
  Button include=null;for(android.view.View v:all(d.findViewById(android.R.id.content)))if(v instanceof Button&&"Include it".contentEquals(((Button)v).getText()))include=(Button)v;
  assertNotNull(include);
  include.performClick();idle();
  Intent next=Shadows.shadowOf(d).getNextStartedActivity();
  assertEquals(AlwaysActivity.class.getName(),next.getComponent().getClassName());
  assertEquals("control",next.getStringExtra(AlwaysActivity.EXTRA_LEVEL));
 }
 // The control server moved: a phone that joined at the old address shows the new one, any other keeps its own.
 @Test public void aPhoneFollowsTheServerThatMoved()throws Exception{
  android.content.SharedPreferences p=RuntimeEnvironment.getApplication().getSharedPreferences("mnet",android.content.Context.MODE_PRIVATE);
  p.edit().putString("server","https://mnet-control.onrender.com/").commit();
  MainActivity a=open(up("",""));
  assertEquals(MultiesClient.control(a),p.getString("server",""));
  p.edit().putString("server","https://control.example.test").commit();
  reopen();
  assertEquals("https://control.example.test",p.getString("server",""));
 }
 @Test public void alwaysAllowForAnOwnDeviceCanRunUntilTurnedOff()throws Exception{
  mobile.Mobile.sharing.view=view("[]",false,"[]");SharingStore.refresh(RuntimeEnvironment.getApplication(),null);idle();
  ActivityController<AlwaysActivity> c=Robolectric.buildActivity(AlwaysActivity.class,new Intent()
   .putExtra(AlwaysActivity.EXTRA_KIND,"device").putExtra(AlwaysActivity.EXTRA_ID,"enr_pc").putExtra(AlwaysActivity.EXTRA_NAME,"Bidur's PC").putExtra(AlwaysActivity.EXTRA_LEVEL,"control")).create().start().resume();idle();
  AlwaysActivity a=c.get();
  try{
   assertTrue(shownText(a).contains("Until I turn it off"));
   a.findViewById(R.id.always_turn_on).performClick();idle();
   org.robolectric.shadows.ShadowActivity.IntentForResult prompt=Shadows.shadowOf(a).getNextStartedActivityForResult();
   Shadows.shadowOf(a).receiveResult(prompt.intent,android.app.Activity.RESULT_OK,new Intent());idle();
   assertTrue(mobile.Mobile.sharing.calls.toString(),mobile.Mobile.sharing.calls.contains("always device enr_pc control 0"));
   assertFalse("My devices already allow Control: no extra grant",mobile.Mobile.sharing.calls.toString().contains("grant device"));
  }finally{c.pause().stop().destroy();}
 }

 // Turning on can take seconds. Meanwhile the page says so and asks nothing again, so that a second
 // question cannot cover the answer; and what went wrong is said on the page that asked.
 @Test public void turningOnShowsItIsWorkingAndThenWhatWentWrong()throws Exception{
  mobile.Mobile.sharing.view=view("[]",false,"[]");SharingStore.refresh(RuntimeEnvironment.getApplication(),null);idle();
  ActivityController<AlwaysActivity> c=Robolectric.buildActivity(AlwaysActivity.class,new Intent()
   .putExtra(AlwaysActivity.EXTRA_KIND,"device").putExtra(AlwaysActivity.EXTRA_ID,"enr_pc").putExtra(AlwaysActivity.EXTRA_NAME,"Bidur's PC").putExtra(AlwaysActivity.EXTRA_LEVEL,"control")).create().start().resume();idle();
  AlwaysActivity a=c.get();
  java.util.List<Runnable> waiting=new java.util.ArrayList<>();java.util.concurrent.Executor before=SharingStore.worker;
  try{
   SharingStore.worker=waiting::add;
   a.findViewById(R.id.always_turn_on).performClick();idle();
   org.robolectric.shadows.ShadowActivity.IntentForResult prompt=Shadows.shadowOf(a).getNextStartedActivityForResult();
   Shadows.shadowOf(a).receiveResult(prompt.intent,android.app.Activity.RESULT_OK,new Intent());
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   Button on=a.findViewById(R.id.always_turn_on);
   assertFalse("Turn on can be tapped again while it works",on.isEnabled());
   assertEquals("Turning on\u2026",on.getText().toString());
   c.pause().resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertFalse("coming back to the page let it be tapped again",a.findViewById(R.id.always_turn_on).isEnabled());
   assertEquals(1,asked.size());
   mobile.Mobile.sharing.error="Allow this first, then turn on Always allow.";
   for(Runnable r:new java.util.ArrayList<>(waiting))r.run();idle();
   assertEquals("Allow this first, then turn on Always allow.",message(latestDialog()));
   on=a.findViewById(R.id.always_turn_on);
   assertTrue("it cannot be tried again",on.isEnabled());assertEquals("Turn on",on.getText().toString());
   assertFalse(a.isFinishing());
  }finally{SharingStore.worker=before;mobile.Mobile.sharing.error=null;c.pause().stop().destroy();}
 }

 // Denying either prompt and late delivery must not change Always allow.
 @Test public void cancellingUserOrCaptureConsentDoesNotGrantAnything()throws Exception{
  mobile.Mobile.sharing.view=view("[]",false,"[]");SharingStore.refresh(RuntimeEnvironment.getApplication(),null);idle();
  ActivityController<AlwaysActivity> c=Robolectric.buildActivity(AlwaysActivity.class,new Intent()
   .putExtra(AlwaysActivity.EXTRA_KIND,"device").putExtra(AlwaysActivity.EXTRA_ID,"enr_pc").putExtra(AlwaysActivity.EXTRA_NAME,"Test PC").putExtra(AlwaysActivity.EXTRA_LEVEL,"control")).create().start().resume();idle();
  AlwaysActivity a=c.get();
  try{
   confirms=false;
   a.findViewById(R.id.always_turn_on).performClick();idle();
   assertTrue(UserCheck.onResult(a,UserCheck.REQUEST,android.app.Activity.RESULT_CANCELED));
   assertTrue(UserCheck.onResult(a,UserCheck.REQUEST,android.app.Activity.RESULT_OK));idle();
   assertNull(Shadows.shadowOf(a).getNextStartedActivityForResult());
   confirms=true;
   a.findViewById(R.id.always_turn_on).performClick();idle();
   org.robolectric.shadows.ShadowActivity.IntentForResult prompt=Shadows.shadowOf(a).getNextStartedActivityForResult();
   assertNotNull(prompt);
   Shadows.shadowOf(a).receiveResult(prompt.intent,android.app.Activity.RESULT_CANCELED,null);idle();
   a.onActivityResult(prompt.requestCode,android.app.Activity.RESULT_OK,new Intent());idle();
   assertTrue(a.findViewById(R.id.always_turn_on).isEnabled());
   assertEquals(2,asked.size());
   for(String call:mobile.Mobile.sharing.calls)assertFalse(call,call.startsWith("grant ")||call.startsWith("always "));
  }finally{c.pause().stop().destroy();}
 }
}
