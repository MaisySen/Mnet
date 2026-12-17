package au.fintex.mnet;
import android.content.*;import android.app.*;import org.junit.*;import org.junit.runner.RunWith;import org.robolectric.*;import org.robolectric.android.controller.ServiceController;import org.robolectric.annotation.Config;import static org.junit.Assert.*;import static org.robolectric.Shadows.shadowOf;

// The sharing phone with permissions: hosting goes through StartSharing, a
// session that opened without asking is shown at once with Stop, Stop ends it
// with EndActiveSession(true) and keeps sharing on for Always allow, control
// that Always allow covers needs Mnet Accessibility, and a viewer who left for
// a moment is shown as away until they come back or their time runs out.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={26,33})
public class PermissionsHostTest{
 private static void set(Object o,String field,Object value)throws Exception{java.lang.reflect.Field f=o.getClass().getDeclaredField(field);f.setAccessible(true);f.set(o,value);}
 private static Object get(Object o,String field)throws Exception{java.lang.reflect.Field f=o.getClass().getDeclaredField(field);f.setAccessible(true);return f.get(o);}

 private ServiceController<HostSessionService> controller;
 private ServiceTest.Engine engine;
 @Before public void host()throws Exception{
  controller=Robolectric.buildService(HostSessionService.class).create();engine=new ServiceTest.Engine();
  HostSessionService s=controller.get();set(s,"node",engine);set(s,"running",true);set(s,"hostStarted",true);
 }
 @After public void stop(){controller.destroy();MnetAccessibilityService.current=null;}

 private Notification posted(int id){
  NotificationManager nm=(NotificationManager)RuntimeEnvironment.getApplication().getSystemService(Context.NOTIFICATION_SERVICE);
  return shadowOf(nm).getNotification(id);
 }

 @Test @Config(shadows={ServiceTest.FakeConsent.class,ServiceTest.FakeProjection.class,ServiceTest.FakeDisplay.class})
 public void hostingGoesThroughStartSharingAndSharingKeptForAlwaysAllowNeverAutoAccepts()throws Exception{
  ServiceController<HostSessionService> fresh=Robolectric.buildService(HostSessionService.class).create();
  mobile.Node node=new mobile.Node();MnetVpnService.node=node;
  try{
   Intent consent=new Intent().putExtra("resultCode",Activity.RESULT_OK).putExtra("data",new Intent())
    .putExtra(HostSessionService.EXTRA_AUTO_ACCEPT,true).putExtra(HostSessionService.EXTRA_KEEP,true);
   fresh.get().onStartCommand(consent,0,1);ServiceTest.settle();
   assertEquals(java.util.Arrays.asList("start"),node.sharingCalls);
   assertSame("the sharing callbacks are the service",fresh.get(),node.sharing);
   assertFalse("sharing kept for Always allow let a viewer in unasked",(boolean)get(fresh.get(),"autoAccept"));
   assertTrue(HostSessionService.keptForAlways());
  }finally{fresh.destroy();ServiceTest.settle();MnetVpnService.node=null;}
 }

 @Test public void aSessionThatOpenedWithoutAskingIsShownAtOnceWithStop()throws Exception{
  HostSessionService s=controller.get();
  s.onUnattended("{\"session\":\"ses_1\",\"viewer\":\"Sam\",\"viewer_device\":\"Sam's phone\",\"level\":\"view\",\"until_ms\":0}");
  assertEquals("Sam",HostSessionService.viewing());assertTrue(HostSessionService.unattended());
  Notification n=posted(5);assertNotNull("nothing announced a session that opened without asking",n);
  assertEquals("Sam is viewing this phone",n.extras.getString(Notification.EXTRA_TITLE));
  assertEquals("Opened without asking. Tap Stop to end it and pause Always allow.",n.extras.getCharSequence(Notification.EXTRA_TEXT).toString());
  assertEquals("Stop",n.actions[0].title.toString());
  assertEquals(HostSessionService.ACTION_STOP,shadowOf(n.actions[0].actionIntent).getSavedIntent().getAction());
  assertEquals("Sam is viewing. Opened without asking.",MainActivity.bannerText("Sam",false,0,true,""));
  // One of the owner's own devices is named by the device.
  RuntimeEnvironment.getApplication().getSharedPreferences("mnet",Context.MODE_PRIVATE).edit().putString(MultiesClient.OWNER_KEY,"Bidur").commit();
  s.onSessionEnd();assertNull("the announcement stayed after the session",posted(5));
  s.onUnattended("{\"session\":\"ses_2\",\"viewer\":\"Bidur\",\"viewer_device\":\"Bidur's iPhone\",\"level\":\"view\",\"until_ms\":0}");
  assertEquals("Bidur's iPhone",HostSessionService.viewing());
  // Text from the engine is shown as a name only when it is one.
  s.onSessionEnd();s.onUnattended("{\"viewer\":\"Sam\\u202e\",\"level\":\"view\"}");assertEquals("Someone",HostSessionService.viewing());
 }

 // Stop ends the session (also one whose viewer is away) and pauses Always allow. Sharing
 // left on for Always allow goes on; sharing for this once stops as it always did.
 @Test public void stopEndsTheSessionAndPausesAlwaysAllowWithoutTurningSharingOff()throws Exception{
  HostSessionService s=controller.get();set(s,"keep",true);
  s.onUnattended("{\"session\":\"ses_1\",\"viewer\":\"Sam\",\"viewer_device\":\"Sam's phone\",\"level\":\"view\"}");
  s.onStartCommand(new Intent().setAction(HostSessionService.ACTION_STOP),0,2);ServiceTest.settle();
  assertTrue("Stop did not end the session with a pause",engine.sharingCalls.contains("end true"));
  assertTrue("Stop turned sharing kept for Always allow off",HostSessionService.isHosting());
  assertEquals(0,engine.count("stop"));
  // Without a session, Stop turns sharing off.
  s.onSessionEnd();s.onStartCommand(new Intent().setAction(HostSessionService.ACTION_STOP),0,3);ServiceTest.settle();
  assertFalse(HostSessionService.isHosting());assertEquals(1,engine.count("stop"));
 }

 @Test public void stopOnSharingForThisOnceEndsTheSessionThenSharing()throws Exception{
  HostSessionService s=controller.get();set(s,"autoAccept",true);assertTrue(s.acceptSession("sam-phone"));
  s.onStartCommand(new Intent().setAction(HostSessionService.ACTION_STOP),0,2);ServiceTest.settle();
  assertEquals("end true",engine.sharingCalls.get(0));assertEquals(1,engine.count("stop"));assertFalse(HostSessionService.isHosting());
 }

 // Always allow at Control: the engine grants control by itself. Input follows only with
 // Mnet Accessibility on; otherwise the viewer is told a setting here must be turned on.
 @Test public void controlThatAlwaysAllowCoversNeedsAccessibility()throws Exception{
  HostSessionService s=controller.get();
  android.util.DisplayMetrics m=new android.util.DisplayMetrics();
  android.view.Display display=((android.view.WindowManager)s.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();display.getRealMetrics(m);
  set(s,"frameW",m.widthPixels);set(s,"frameH",m.heightPixels);set(s,"captureDisplayW",m.widthPixels);set(s,"captureDisplayH",m.heightPixels);set(s,"captureRotation",display.getRotation());
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  s.onUnattended("{\"session\":\"ses_1\",\"viewer\":\"Sam\",\"level\":\"control\"}");
  engine.wireRequest="r1";engine.wireState="allowed";engine.wireRevision++;
  s.onControl(engine.sessionControlStatus());ServiceTest.settle();
  assertTrue("granted control was dropped",HostSessionService.controlAllowed());assertTrue(MnetAccessibilityService.hosting);
  s.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals(1,sink.injections);
  // Without Accessibility the viewer is told, and nothing is injected.
  s.onSessionEnd();MnetAccessibilityService.current=null;
  s.onUnattended("{\"session\":\"ses_2\",\"viewer\":\"Sam\",\"level\":\"control\"}");
  engine.wireRequest="r2";engine.wireState="allowed";engine.wireRevision++;
  s.onControl(engine.sessionControlStatus());ServiceTest.settle();
  assertFalse(HostSessionService.controlAllowed());assertEquals("revoked",engine.wireState);assertEquals("host-setting",engine.wireReason);
 }

 // A grant this phone did not make is never taken: a session someone here allowed at View, or one Always allow covers at View.
 @Test public void controlNobodyHereAllowedStaysOff()throws Exception{
  HostSessionService s=controller.get();MnetAccessibilityService.current=new MnetAccessibilityService();
  s.onUnattended("{\"session\":\"ses_1\",\"viewer\":\"Sam\",\"level\":\"view\"}");
  engine.wireRequest="r1";engine.wireState="allowed";engine.wireRevision++;
  s.onControl(engine.sessionControlStatus());ServiceTest.settle();
  assertFalse(HostSessionService.controlAllowed());assertFalse(MnetAccessibilityService.hosting);
  s.onSessionEnd();set(s,"autoAccept",true);assertTrue(s.acceptSession("sam-phone"));
  engine.wireRequest="r2";engine.wireState="allowed";engine.wireRevision++;
  s.onControl(engine.sessionControlStatus());ServiceTest.settle();
  assertFalse(HostSessionService.controlAllowed());
 }

 // A viewer who left without saying goodbye: who, until when, and Stop, here and in the notification.
 @Test public void aViewerWhoIsAwayIsShownUntilTheyComeBackOrTheirTimeRunsOut()throws Exception{
  HostSessionService s=controller.get();set(s,"autoAccept",true);assertTrue(s.acceptSession("bidur-iphone"));
  java.lang.reflect.Method fg=HostSessionService.class.getDeclaredMethod("startFg");fg.setAccessible(true);fg.invoke(s);
  long until=System.currentTimeMillis()+10*60_000L;
  s.onViewerAway("{\"session\":\"s\",\"viewer\":\"Bidur\",\"viewer_device\":\"Bidur's iPhone\",\"until_ms\":"+until+"}");
  assertEquals(until,HostSessionService.awayUntil());
  Notification n=posted(2);
  assertTrue(n.extras.getString(Notification.EXTRA_TITLE),n.extras.getString(Notification.EXTRA_TITLE).endsWith(" is away"));
  assertTrue(n.extras.getCharSequence(Notification.EXTRA_TEXT).toString().startsWith("They can come back until "));
  assertEquals("Stop",n.actions[0].title.toString());
  assertEquals("Bidur is away. They can come back until 23:45.",MainActivity.bannerText("Bidur",false,until,false,"23:45"));
  s.onViewerBack("{\"session\":\"s\",\"viewer\":\"Bidur\",\"viewer_device\":\"Bidur's iPhone\",\"level\":\"view\"}");
  assertEquals(0,HostSessionService.awayUntil());assertNotNull(HostSessionService.viewing());
  // Away again, then gone: the session is over when the engine says so (onSessionEnd).
  s.onViewerAway("{\"session\":\"s\",\"viewer\":\"Bidur\",\"until_ms\":"+until+"}");
  s.onViewerGone("{\"session\":\"s\"}");assertEquals(0,HostSessionService.awayUntil());
  s.onSessionEnd();assertNull(HostSessionService.viewing());
  // Stop while away ends it too.
  assertTrue(s.acceptSession("bidur-iphone"));s.onViewerAway("{\"session\":\"t\",\"viewer\":\"Bidur\",\"until_ms\":"+until+"}");
  s.onStartCommand(new Intent().setAction(HostSessionService.ACTION_STOP),0,4);ServiceTest.settle();
  assertTrue(engine.sharingCalls.contains("end true"));
 }

 @Test public void theNotificationSaysWhatStopDoes(){
  assertArrayEquals(new String[]{"Sam is viewing","Tap Stop to end it now. Remote control needs separate approval."},HostSessionService.notificationWords("Sam",false,0,false,"",false));
  assertArrayEquals(new String[]{"Sam is viewing this phone","Opened without asking. Tap Stop to end it and pause Always allow."},HostSessionService.notificationWords("Sam",true,0,true,"",false));
  assertArrayEquals(new String[]{"Bidur is away","They can come back until 23:45. Tap Stop to end it now."},HostSessionService.notificationWords("Bidur",false,1,false,"23:45",false));
  assertEquals("Screen sharing is on for Always allow",HostSessionService.notificationWords(null,false,0,true,"",false)[0]);
  assertArrayEquals(new String[]{"Screen sharing is on for Always allow","Always allow is on hold until Mnet is reachable again. Until then everyone is asked. Tap Stop to turn screen sharing off."},HostSessionService.notificationWords(null,false,0,true,"",true));
  assertEquals("Mnet is sharing this screen",HostSessionService.notificationWords(null,false,0,false,"",false)[0]);
 }

 @Test public void aChangeOfSharingIsBroadcastToThePages()throws Exception{
  Mobile_setView("{}");
  controller.get().onSharingChanged();
  boolean heard=false;
  for(Intent i:shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents())heard|=HostSessionService.ACTION_SHARING.equals(i.getAction());
  assertTrue(heard);
 }
 private static void Mobile_setView(String json){mobile.Mobile.sharing.view=json;SharingStore.worker=Runnable::run;}
}
