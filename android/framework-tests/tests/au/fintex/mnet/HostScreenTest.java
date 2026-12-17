package au.fintex.mnet;
import android.app.*;import android.content.*;import android.os.PowerManager;import org.junit.*;import org.junit.runner.RunWith;import org.robolectric.*;import org.robolectric.android.controller.ServiceController;import org.robolectric.annotation.Config;import org.robolectric.shadows.ShadowPowerManager;import static org.junit.Assert.*;import static org.robolectric.Shadows.shadowOf;

// The sharing phone's screen. A viewer let in without asking, or one who came
// back, may be alone with the phone: its screen comes on and stays on while they
// view, and sleeps again when they go away, leave or lose access, on Stop, when
// sharing stops and when the service ends. Nothing else holds it. A question for
// the person here turns a dark screen on for a moment; on a locked screen its
// notice says who only if the person's own lock screen setting shows that, and
// it never answers anything.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={26,33})
public class HostScreenTest{
 private static void set(Object o,String field,Object value)throws Exception{java.lang.reflect.Field f=o.getClass().getDeclaredField(field);f.setAccessible(true);f.set(o,value);}
 private ServiceController<HostSessionService> controller;
 private HostSessionService s;
 @Before public void host()throws Exception{
  ShadowPowerManager.clearWakeLocks();
  controller=Robolectric.buildService(HostSessionService.class).create();s=controller.get();
  set(s,"node",new ServiceTest.Engine());set(s,"running",true);set(s,"hostStarted",true);
  power().setIsInteractive(true);
 }
 @After public void stop(){controller.destroy();HostSessionService.consentWaitMillis=30000;HostSessionService.pageInFront(false);}
 private static ShadowPowerManager power(){return shadowOf(RuntimeEnvironment.getApplication().getSystemService(PowerManager.class));}
 private static boolean held(){PowerManager.WakeLock l=ShadowPowerManager.getLatestWakeLock();return l!=null&&l.isHeld();}
 private static int times(){PowerManager.WakeLock l=ShadowPowerManager.getLatestWakeLock();return l==null?0:shadowOf(l).getTimesHeld();}
 private static final String UNASKED="{\"session\":\"ses_1\",\"viewer\":\"Sam\",\"level\":\"view\"}";
 private static String away(){return "{\"viewer\":\"Sam\",\"until_ms\":"+(System.currentTimeMillis()+600_000)+"}";}

 @Test public void theScreenLockTurnsTheScreenOnAndIsOneLockWithATimeLimit(){
  assertEquals("the screen is not turned on, or is kept bright",PowerManager.SCREEN_DIM_WAKE_LOCK|PowerManager.ACQUIRE_CAUSES_WAKEUP,HostSessionService.SCREEN_LOCK_FLAGS);
  s.onUnattended(UNASKED);
  PowerManager.WakeLock l=ShadowPowerManager.getLatestWakeLock();assertNotNull("nothing held the screen",l);
  assertFalse("a counted lock needs one release per hold",shadowOf(l).isReferenceCounted());
  assertTrue(shadowOf(l).getTag(),shadowOf(l).getTag().startsWith("mnet:"));
 }

 @Test public void aViewerLetInWithoutAskingKeepsTheScreenOnUntilTheyGoAwayAndAgainWhenTheyComeBack(){
  assertFalse("held before anyone viewed",held());
  s.onUnattended(UNASKED);assertTrue("a viewer let in without asking sees a sleeping screen",held());
  s.onViewerAway(away());assertFalse("held for a viewer who went away",held());
  s.onViewerBack("{\"viewer\":\"Sam\"}");assertTrue("a viewer who came back sees a sleeping screen",held());
  s.onViewerAway(away());s.onViewerGone("{\"viewer\":\"Sam\"}");assertFalse(held());
 }

 // A viewer who went away lets go of the screen whatever else the report says: unreadable, or with no time to come back.
 @Test public void anAwayReportThatCannotBeReadOrHasNoTimeStillLetsGo(){
  s.onUnattended(UNASKED);assertTrue(held());
  s.onViewerAway("not json");assertFalse("held after an unreadable away report",held());
  s.onViewerBack("{\"viewer\":\"Sam\"}");assertTrue(held());
  s.onViewerAway("{\"viewer\":\"Sam\",\"until_ms\":0}");assertFalse("held after an away report with no time",held());
  s.onViewerBack("{\"viewer\":\"Sam\"}");assertTrue(held());
  s.onViewerAway("{\"viewer\":\"Sam\"}");assertFalse("held after an away report without its time",held());
 }

 @Test public void endingAndLosingAccessLetGo(){
  s.onUnattended(UNASKED);assertTrue(held());
  // The engine ends a session whose viewer lost access, and every other session, with OnSessionEnd.
  s.onSessionEnd();assertFalse("held after the session ended",held());
  s.onUnattended(UNASKED);s.onViewerGone("{}");assertFalse("held after the viewer was gone",held());
 }

 @Test public void stopLetsGoAlsoWhenSharingStaysOnForAlwaysAllow()throws Exception{
  set(s,"keep",true);s.onUnattended(UNASKED);assertTrue(held());
  s.onStartCommand(new Intent(RuntimeEnvironment.getApplication(),HostSessionService.class).setAction(HostSessionService.ACTION_STOP),0,1);ServiceTest.settle();
  assertTrue("Stop for Always allow stopped sharing",HostSessionService.isHosting());
  assertFalse("held after Stop",held());
  s.onUnattended(UNASKED);assertTrue(held());
  s.onStartCommand(new Intent(RuntimeEnvironment.getApplication(),HostSessionService.class).setAction(HostSessionService.ACTION_STOP_SHARING),0,2);ServiceTest.settle();
  assertFalse("held after sharing stopped",held());
  // Whatever the engine reports late, after sharing stopped, holds nothing.
  s.onUnattended(UNASKED);s.onViewerBack("{\"viewer\":\"Sam\"}");assertFalse("a late report after Stop held the screen",held());
 }

 // Android ends sharing by itself (on Android 16 when the phone locks): stopHosting is all that runs.
 @Test public void sharingThatAndroidStoppedLetsGo()throws Exception{
  s.onUnattended(UNASKED);assertTrue(held());
  java.lang.reflect.Method stop=HostSessionService.class.getDeclaredMethod("stopHosting");stop.setAccessible(true);stop.invoke(s);
  assertFalse("held after Android stopped sharing",held());
 }

 @Test public void theServiceEndingLetsGo(){
  s.onUnattended(UNASKED);assertTrue(held());
  controller.destroy();
  assertFalse("held after the service ended",held());
  controller=Robolectric.buildService(HostSessionService.class).create();
 }

 @Test public void aViewerSomeoneHereAllowedHoldsNothing()throws Exception{
  set(s,"autoAccept",true);
  assertTrue(s.acceptSession("sams-phone"));
  assertEquals(0,times());
  assertFalse(held());
 }

 // Android 13 to 15 keep sharing while the screen is off and send black (measured). The viewer is told instead.
 @Test public void whileTheScreenIsOffTheViewerSeesAPictureThatSaysSoAndTheScreenAgainWhenItIsOn()throws Exception{
  set(s,"frameW",360);set(s,"frameH",780);
  java.lang.reflect.Method publish=HostSessionService.class.getDeclaredMethod("publish",byte[].class);publish.setAccessible(true);
  byte[] frame={1,2,3},next={4,5,6};
  publish.invoke(s,(Object)frame);assertSame("a picture of a lit screen was not sent",frame,s.capture());
  power().setIsInteractive(false);
  publish.invoke(s,(Object)frame);
  byte[] dark=s.capture();
  assertNotNull("nothing tells the viewer the screen is off",dark);assertNotSame("a dark screen was sent as it is",frame,dark);
  android.graphics.Bitmap shown=android.graphics.BitmapFactory.decodeByteArray(dark,0,dark.length);
  assertNotNull("the picture is not a picture",shown);
  publish.invoke(s,(Object)next);assertNull("the same notice was sent again for every dark picture",s.capture());
  // The screen went off with nothing new on it: Android's own notice of that sends it too.
  power().setIsInteractive(true);publish.invoke(s,(Object)next);assertSame(next,s.capture());
  power().setIsInteractive(false);publish.invoke(s,(Object)null);assertSame(dark,s.capture());
  power().setIsInteractive(true);publish.invoke(s,(Object)null);assertNull("no new picture, nothing to send",s.capture());
  publish.invoke(s,(Object)frame);assertSame("the screen came on and the viewer still sees the notice",frame,s.capture());
  assertEquals("This phone's screen is off",HostSessionService.DARK_WORDS[0]);
  assertTrue(HostSessionService.DARK_WORDS[1],HostSessionService.DARK_WORDS[1].contains("comes on"));
  // After sharing stopped, nothing is sent.
  set(s,"running",false);power().setIsInteractive(false);publish.invoke(s,(Object)frame);assertNull(s.capture());
 }

 @Test public void aViewingQuestionWithTheScreenOffTurnsItOnForAMomentAndItsNoticeHidesWhoOnALockedScreen()throws Exception{
  power().setIsInteractive(false);HostSessionService.pageInFront(false);HostSessionService.consentWaitMillis=300;
  java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
  try{
   java.util.concurrent.Future<Boolean> answer=worker.submit(()->s.acceptSession("sams-phone"));
   Notification n=null;for(int i=0;i<100&&n==null;i++){Thread.sleep(20);n=shadowOf(RuntimeEnvironment.getApplication().getSystemService(NotificationManager.class)).getNotification(3);}
   assertNotNull("the question went unnoticed",n);
   assertEquals("the screen stayed dark for a question",1,times());
   assertEquals(Notification.VISIBILITY_PRIVATE,n.visibility);
   assertNotNull("a locked screen shows the name unless the person chose otherwise",n.publicVersion);
   String shown=n.publicVersion.extras.getCharSequence(Notification.EXTRA_TITLE)+" "+n.publicVersion.extras.getCharSequence(Notification.EXTRA_TEXT);
   assertFalse(shown,shown.contains("sams-phone"));assertTrue(shown,shown.contains("Unlock"));
   assertNull(n.fullScreenIntent);assertTrue(n.actions==null||n.actions.length==0);
   assertFalse("no answer is not an answer",answer.get(5,java.util.concurrent.TimeUnit.SECONDS));
  }finally{worker.shutdownNow();}
  // With the screen on, a question changes nothing about it.
  ShadowPowerManager.clearWakeLocks();power().setIsInteractive(true);
  ServiceController<HostSessionService> lit=Robolectric.buildService(HostSessionService.class).create();
  java.util.concurrent.ExecutorService w2=java.util.concurrent.Executors.newSingleThreadExecutor();
  try{
   set(lit.get(),"running",true);
   assertFalse(w2.submit(()->lit.get().acceptSession("sams-phone")).get(5,java.util.concurrent.TimeUnit.SECONDS));
   assertEquals("held for a question with the screen on",0,times());
  }finally{w2.shutdownNow();lit.destroy();}
 }
}
