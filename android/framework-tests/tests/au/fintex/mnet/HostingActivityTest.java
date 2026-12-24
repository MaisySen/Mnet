package au.fintex.mnet;
import android.app.AlertDialog;
import android.content.Intent;
import android.provider.Settings;
import android.widget.Button;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import static org.junit.Assert.*;
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={24,25,26,33})
public class HostingActivityTest {
 private ActivityController<HostingActivity> controller;private HostingActivity activity;
 // Mnet Accessibility starts switched off in Android's settings, as on a new phone.
 @Before public void create(){MnetAccessibilityService.on=false;controller=Robolectric.buildActivity(HostingActivity.class).create().start().resume();activity=controller.get();}
 @After public void destroy(){controller.pause().stop().destroy();MnetAccessibilityService.on=true;}
 private Button accessButton(android.view.View view){if(view instanceof Button && ((Button)view).getText().toString().equals("Open accessibility settings"))return (Button)view;if(view instanceof android.view.ViewGroup){android.view.ViewGroup group=(android.view.ViewGroup)view;for(int i=0;i<group.getChildCount();i++){Button found=accessButton(group.getChildAt(i));if(found!=null)return found;}}return null;}
 // Every fact the Accessibility disclosure must give, in short paragraphs, with room above its answers.
 static final String[] DISCLOSURE_FACTS={"Mnet uses Android Accessibility","a viewer you approve","tap, swipe, type and use Back, Home, Recents and the notification shade","your notifications if they open the shade","while you share your screen",
  "over your private network","does not read text or window contents","collect accessibility events","Typing needs Android 13 or later","only into the text field that is open",
  "Screen sharing is a separate permission","Do not share sensitive screens","turn off Mnet in Accessibility settings","If you decline, a viewer cannot control this phone",
  "VPN and viewing remain available","Agree to open Android Settings","You still choose there whether to turn on Mnet"};
 @Test public void theAccessibilityDisclosureIsShortParagraphsWithEveryFactAndRoomAboveItsAnswers()throws Exception{
  AlertDialog dialog=disclosure();String text=Shadows.shadowOf(dialog).getMessage().toString();
  for(String fact:DISCLOSURE_FACTS)assertTrue("the disclosure lost: "+fact,text.contains(fact));
  String[] paragraphs=text.split("\n\n");
  assertTrue("one long paragraph",paragraphs.length>=5);
  for(String p:paragraphs)assertTrue("a long paragraph: "+p,p.length()<=170&&!p.contains("\n"));
  android.widget.TextView message=dialog.findViewById(android.R.id.message);
  assertTrue("no room above the answers",message.getPaddingBottom()>=AppUi.dp(activity,16));
  // The answers' panel keeps their full height under the long message.
  Button agree=dialog.getButton(AlertDialog.BUTTON_POSITIVE);android.view.View panel=(android.view.View)agree.getParent().getParent();
  assertTrue("the answers can be cut off",panel.getMinimumHeight()>=AppUi.dp(activity,52+8+8+12));
 }
 private AlertDialog disclosure(){Button access=accessButton(activity.findViewById(android.R.id.content));assertNotNull(access);access.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();AlertDialog dialog=ShadowAlertDialog.getLatestAlertDialog();assertNotNull(dialog);assertTrue(dialog.isShowing());assertNull(Shadows.shadowOf(activity).getNextStartedActivity());String text=Shadows.shadowOf(dialog).getMessage().toString();assertTrue(text.contains("tap, swipe, type"));assertTrue(text.contains("does not read text or window contents"));assertTrue(text.contains("VPN and viewing remain available"));return dialog;}
 // While sharing (prototype share-live): who is viewing, one sentence with their name, and Stop.
 @Test public void whileSharingThePageIsWhoIsViewingOneSentenceAndStop()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  try{
   java.lang.reflect.Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(service.get(),true);
   java.lang.reflect.Field viewing=HostSessionService.class.getDeclaredField("viewing");viewing.setAccessible(true);viewing.set(service.get(),"Sam");
   java.lang.reflect.Method refresh=HostingActivity.class.getDeclaredMethod("refreshHostingState");refresh.setAccessible(true);refresh.invoke(activity);
   StringBuilder shown=new StringBuilder();Pages.collectShownText(activity.findViewById(android.R.id.content),shown);
   String page=shown.toString();
   assertTrue(page,page.contains("Sam is viewing\n"));
   assertTrue(page,page.contains("Sam can see your screen but can't control it."));
   assertFalse("Before you start is shown while sharing",page.contains("Before you start"));
   assertFalse(Pages.visible(activity.findViewById(R.id.start_hosting_button)));
   android.widget.Button stop=(android.widget.Button)Pages.field(activity,"stop");assertTrue(Pages.visible(stop));assertTrue(stop.isEnabled());
   for(String old:new String[]{"Screen sharing active","Approved viewers","Stop hosting","approve viewing"})assertFalse("the page still says "+old,page.contains(old));
   // Sharing with nobody viewing yet.
   viewing.set(service.get(),null);refresh.invoke(activity);
   shown=new StringBuilder();Pages.collectShownText(activity.findViewById(android.R.id.content),shown);
   assertTrue(shown.toString(),shown.toString().contains("Sharing is on\n"));assertFalse(shown.toString().contains("Before you start"));
  }finally{service.destroy();}
 }
 @Test public void hostingStateIsReadFromServiceAndStopRemainsIndependent()throws Exception{
  android.widget.Button start=(android.widget.Button)activity.findViewById(R.id.start_hosting_button);
  java.lang.reflect.Field stopField=HostingActivity.class.getDeclaredField("stop");stopField.setAccessible(true);
  android.widget.Button stop=(android.widget.Button)stopField.get(activity);
  assertTrue(start.isEnabled());assertFalse(stop.isEnabled());
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  java.lang.reflect.Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);
  java.lang.reflect.Method refresh=HostingActivity.class.getDeclaredMethod("refreshHostingState");refresh.setAccessible(true);
  try{
   running.set(service.get(),true);refresh.invoke(activity);
   assertFalse(start.isEnabled());assertTrue(stop.isEnabled());
   stop.performClick();Intent request=Shadows.shadowOf(activity).getNextStartedService();
   // The sharing page's own Stop turns sharing off, after ending a session (also one whose viewer is away) with a pause.
   assertEquals(HostSessionService.ACTION_STOP_SHARING,request.getAction());assertFalse(stop.isEnabled());
   // It is a request, not confirmation. Service observation drives the final state.
   running.set(service.get(),false);refresh.invoke(activity);
   assertTrue(start.isEnabled());assertFalse(stop.isEnabled());
  }finally{service.destroy();}
 }
 @Test public void affirmativeConsentAloneOpensSettings(){AlertDialog dialog=disclosure();dialog.getButton(AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Intent intent=Shadows.shadowOf(activity).getNextStartedActivity();assertNotNull(intent);assertEquals(Settings.ACTION_ACCESSIBILITY_SETTINGS,intent.getAction());assertNull(Shadows.shadowOf(activity).getNextStartedService());}
 @Test public void declineLeavesOtherFeaturesAndCanAskLater(){AlertDialog dialog=disclosure();dialog.getButton(AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();assertNull(Shadows.shadowOf(activity).getNextStartedActivity());assertTrue(activity.findViewById(R.id.start_hosting_button).isEnabled());assertNull(Shadows.shadowOf(activity).getNextStartedService());disclosure();}
 @Test public void cancelNeverOpensSettings(){disclosure().cancel();assertNull(Shadows.shadowOf(activity).getNextStartedActivity());assertNull(Shadows.shadowOf(activity).getNextStartedService());}
 @Test public void controlWithoutViewerCannotGrantOrOpenSettings()throws Exception{
  AlertDialog dialog=review();
  assertEquals("No control request",Shadows.shadowOf(dialog).getTitle().toString());
  assertFalse(HostSessionService.controlAllowed());assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
 }
 @Test public void olderSameViewerDialogCannotRestoreControlAfterNewerDecision()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService.current=new MnetAccessibilityService();
  try{
   for(String name:new String[]{"running","autoAccept"}){java.lang.reflect.Field field=HostSessionService.class.getDeclaredField(name);field.setAccessible(true);field.set(service.get(),true);}
   assertTrue(service.get().acceptSession("viewer"));ServiceTest.requestControl(service.get());
   AlertDialog stale=review();
   AlertDialog current=review();
   tap(current,AlertDialog.BUTTON_NEGATIVE);
   tap(stale,AlertDialog.BUTTON_POSITIVE);
   assertFalse("old same-viewer approval restored control",HostSessionService.controlAllowed());
   ServiceTest.requestControl(service.get());tap(review(),AlertDialog.BUTTON_POSITIVE);
   assertTrue(HostSessionService.controlAllowed());
   AlertDialog oldKeep=review();
   assertFalse(HostSessionService.controlAllowed());
   AlertDialog newer=review();
   tap(newer,AlertDialog.BUTTON_NEGATIVE);tap(oldKeep,AlertDialog.BUTTON_NEGATIVE);
   assertFalse("old Keep restored control",HostSessionService.controlAllowed());
  }finally{service.destroy();MnetAccessibilityService.current=null;}
 }
 @Test public void separateRequestedControlDeclineApprovePauseRevokeAndOldSession()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService.current=new MnetAccessibilityService();
  try{
   for(String name:new String[]{"running","autoAccept"}){java.lang.reflect.Field field=HostSessionService.class.getDeclaredField(name);field.setAccessible(true);field.set(service.get(),true);}
   assertTrue(service.get().acceptSession("viewer"));
   assertEquals("No control request",Shadows.shadowOf(review()).getTitle().toString());
   ServiceTest.requestControl(service.get());AlertDialog first=review();
   assertTrue(Shadows.shadowOf(first).getMessage().toString().contains("Viewing continues"));tap(first,AlertDialog.BUTTON_NEGATIVE);assertFalse(HostSessionService.controlAllowed());
   ServiceTest.requestControl(service.get());tap(review(),AlertDialog.BUTTON_POSITIVE);assertTrue(HostSessionService.controlAllowed());
   {AlertDialog open=review();assertFalse(HostSessionService.controlAllowed());tap(open,AlertDialog.BUTTON_NEGATIVE);}assertTrue(HostSessionService.controlAllowed());
   {AlertDialog open=review();assertFalse(HostSessionService.controlAllowed());tap(open,AlertDialog.BUTTON_POSITIVE);}assertFalse(HostSessionService.controlAllowed());
   ServiceTest.requestControl(service.get());AlertDialog stale=review();
   service.get().onSessionEnd();assertTrue(service.get().acceptSession("next"));ServiceTest.requestControl(service.get());tap(stale,AlertDialog.BUTTON_POSITIVE);assertFalse(HostSessionService.controlAllowed());
  }finally{service.destroy();MnetAccessibilityService.current=null;}
 }

 // Reviewing control asks the engine on the hosting worker; the dialog follows when the engine has answered.
 private AlertDialog review()throws Exception{activity.reviewControl();ServiceTest.settle();return ShadowAlertDialog.getLatestAlertDialog();}
 private static void tap(AlertDialog dialog,int which)throws Exception{dialog.getButton(which).performClick();ServiceTest.settle();}
 private static Button button(android.view.View view,String text){if(view instanceof Button&&((Button)view).getText().toString().equals(text))return (Button)view;if(view instanceof android.view.ViewGroup){android.view.ViewGroup group=(android.view.ViewGroup)view;for(int i=0;i<group.getChildCount();i++){Button found=button(group.getChildAt(i),text);if(found!=null)return found;}}return null;}
 @Test public void reviewingAnsweringLosingAndStoppingControlNeverCallTheEngineOnTheMainThread()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService.current=new MnetAccessibilityService();ServiceTest.Engine engine=new ServiceTest.Engine();
  try{
   ServiceTest.hostingWith(service,engine);
   tap(review(),AlertDialog.BUTTON_POSITIVE);assertTrue(HostSessionService.controlAllowed());
   // Opening the review again pauses control in the engine; Revoke then ends it there.
   AlertDialog revoke=review();assertEquals("Revoke remote control?",Shadows.shadowOf(revoke).getTitle().toString());assertEquals("paused",engine.wireState);
   tap(revoke,AlertDialog.BUTTON_POSITIVE);assertFalse(HostSessionService.controlAllowed());assertEquals("revoked",engine.wireState);
   ServiceTest.requestControl(service.get(),engine);tap(review(),AlertDialog.BUTTON_NEGATIVE);assertEquals("declined",engine.wireState);
   ServiceTest.requestControl(service.get(),engine);tap(review(),AlertDialog.BUTTON_POSITIVE);assertTrue(HostSessionService.controlAllowed());
   // Android takes Accessibility away: the viewer must not go on believing it has control.
   HostSessionService.accessibilityLost();ServiceTest.settle();assertFalse(HostSessionService.controlAllowed());assertEquals("revoked",engine.wireState);
   assertEquals("the viewer was not told why control ended","host-setting",engine.wireReason);
   service.get().onStartCommand(new Intent().setAction("stop"),0,2);ServiceTest.settle();assertEquals(1,engine.hostStops);
   for(String call:new String[]{"status","allow","decline","pause","revoke","refuse","stop"})assertTrue(call+" never reached the engine",engine.calls.contains(call));
   assertEquals("engine calls on the main thread",java.util.Collections.emptyList(),engine.onMain);
  }finally{service.destroy();MnetAccessibilityService.current=null;}
 }
 @Test public void aSecondTapOnReviewWhileTheFirstIsStillOpeningAsksOnce()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService.current=new MnetAccessibilityService();ServiceTest.Engine engine=new ServiceTest.Engine();
  try{
   ServiceTest.hostingWith(service,engine);int shown=ShadowAlertDialog.getShownDialogs().size();
   Button review=button(activity.findViewById(android.R.id.content),"Review remote control");assertNotNull(review);
   engine.held="status";review.performClick();assertTrue("the page waited for the engine",engine.busy());
   assertEquals("a dialog was shown before the engine had answered",shown,ShadowAlertDialog.getShownDialogs().size());
   review.performClick();assertTrue("the page waited for the engine",engine.finish());ServiceTest.settle();
   assertEquals("two taps opened two dialogs",shown+1,ShadowAlertDialog.getShownDialogs().size());
   // The one dialog still decides: nothing older invalidated it.
   tap(ShadowAlertDialog.getLatestAlertDialog(),AlertDialog.BUTTON_POSITIVE);assertTrue(HostSessionService.controlAllowed());
   // And once it has been answered, the page can be asked again.
   assertEquals("Revoke remote control?",Shadows.shadowOf(review()).getTitle().toString());
  }finally{engine.release.countDown();service.destroy();MnetAccessibilityService.current=null;}
 }
 @Test public void aReviewAnsweredAfterThePageIsGoneShowsNothingAndLeavesControlOff()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService.current=new MnetAccessibilityService();ServiceTest.Engine engine=new ServiceTest.Engine();
  ActivityController<HostingActivity> other=Robolectric.buildActivity(HostingActivity.class).create().start().resume();boolean gone=false;
  try{
   ServiceTest.hostingWith(service,engine);tap(review(),AlertDialog.BUTTON_POSITIVE);assertTrue(HostSessionService.controlAllowed());
   int shown=ShadowAlertDialog.getShownDialogs().size();
   engine.held="pause";other.get().showControlConsent();assertTrue("the page waited for the engine",engine.busy());
   gone=true;other.pause().stop().destroy();
   assertTrue("the page waited for the engine",engine.finish());ServiceTest.settle();
   assertEquals("a dialog was shown on a page that is gone",shown,ShadowAlertDialog.getShownDialogs().size());
   assertFalse(HostSessionService.controlAllowed());assertFalse(MnetAccessibilityService.hosting);
   assertEquals("control was left paused with nobody to decide","revoked",engine.wireState);
  }finally{engine.release.countDown();if(!gone)other.pause().stop().destroy();service.destroy();MnetAccessibilityService.current=null;}
 }
 // Android's capture consent is single-use. Do not ask for it when no node can host.
 @Test public void startWithoutNetworkExplainsInsteadOfSpendingCaptureConsent()throws Exception{
  MnetVpnService.node=null;
  Button start=(Button)activity.findViewById(R.id.start_hosting_button);start.performClick();
  assertNull("asked for capture consent that cannot be used",Shadows.shadowOf(activity).getNextStartedActivityForResult());
  java.lang.reflect.Field status=HostingActivity.class.getDeclaredField("hostStatus");status.setAccessible(true);
  assertEquals("Connect to your network first",((android.widget.TextView)status.get(activity)).getText().toString());
  assertTrue("recovery must stay available",start.isEnabled());assertNull(Shadows.shadowOf(activity).getNextStartedService());
  MnetVpnService.node=new mobile.Node();
  try{start.performClick();assertNotNull("connected start must ask Android for capture consent",Shadows.shadowOf(activity).getNextStartedActivityForResult());}
  finally{MnetVpnService.node=null;}
 }
 // Rotation, a fold or a font/display change while Android's dialog is open recreates the Activity.
 @Test public void captureConsentGrantedAfterRecreationStillStartsHosting()throws Exception{
  MnetVpnService.node=new mobile.Node();
  try{
   java.lang.reflect.Field auto=HostingActivity.class.getDeclaredField("autoAccept");auto.setAccessible(true);
   ((android.widget.Switch)auto.get(activity)).setChecked(true);
   activity.findViewById(R.id.start_hosting_button).performClick();
   assertNotNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
   controller.recreate();activity=controller.get();
   assertFalse("consent prompt is still open",activity.findViewById(R.id.start_hosting_button).isEnabled());
   activity.onActivityResult(42,android.app.Activity.RESULT_OK,new Intent());
   Intent service=Shadows.shadowOf(activity).getNextStartedService();
   assertNotNull("granted capture consent was dropped after recreation",service);
   assertEquals(HostSessionService.class.getName(),service.getComponent().getClassName());
   assertTrue("the choice made before the prompt must survive",service.getBooleanExtra(HostSessionService.EXTRA_AUTO_ACCEPT,false));
   activity.onActivityResult(42,android.app.Activity.RESULT_OK,new Intent());
   assertNull("duplicate result reused projection",Shadows.shadowOf(activity).getNextStartedService());
  }finally{MnetVpnService.node=null;}
 }
 // A host shares the screen from another app, so requests usually arrive while this page is paused.
 @Test public void viewingRequestThatArrivedWhileAwayIsOfferedOnReturn()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  java.lang.reflect.Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(service.get(),true);
  java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
  try{
   controller.pause();
   java.util.concurrent.Future<Boolean> answer=worker.submit(()->service.get().acceptSession("fixture-peer"));
   long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(2);boolean asked=false;
   while(System.nanoTime()<deadline&&!asked){
    for(Intent intent:Shadows.shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents())if(HostSessionService.ACTION_ASK.equals(intent.getAction()))asked=true;
    if(!asked)Thread.sleep(1);
   }
   assertTrue(asked);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertNull("paused page cannot show a dialog",ShadowAlertDialog.getLatestAlertDialog());
   controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   AlertDialog dialog=ShadowAlertDialog.getLatestAlertDialog();
   assertNotNull("unanswered viewing request was never shown after returning",dialog);
   // The person by name, full screen, with Decline and Allow. Without an owner in the map, the device's name.
   assertEquals("fixture-peer wants to see your screen",Shadows.shadowOf(dialog).getTitle().toString());
   StringBuilder shown=new StringBuilder();Pages.collectShownText(dialog.getWindow().getDecorView(),shown);
   assertTrue(shown.toString(),shown.toString().contains("fixture-peer wants to see your screen"));
   assertTrue("the page does not say what the viewer can do",shown.toString().contains("fixture-peer can see your screen but can't control it."));
   assertEquals("Allow",dialog.getButton(AlertDialog.BUTTON_POSITIVE).getText().toString());
   assertEquals("Decline",dialog.getButton(AlertDialog.BUTTON_NEGATIVE).getText().toString());
   assertEquals(android.view.ViewGroup.LayoutParams.MATCH_PARENT,dialog.getWindow().getAttributes().height);
   controller.pause();controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertSame("one request, one dialog",dialog,ShadowAlertDialog.getLatestAlertDialog());
   dialog.getButton(AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertTrue("answer after returning must reach the waiting viewer",answer.get(2,java.util.concurrent.TimeUnit.SECONDS));
   controller.pause();controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertSame("answered request must not be offered again",dialog,ShadowAlertDialog.getLatestAlertDialog());
  }finally{worker.shutdownNow();service.destroy();}
 }

 // The viewer gives up after 30 seconds with "No answer from Sam." (ViewerRequestTest). The question on
 // this phone closes after the same 30 seconds, with its notification, and an Allow that comes later,
 // from the closed question, lets nobody view.
 @Test public void anUntouchedQuestionClosesWhenTheViewerStopsWaitingAndALateAllowDoesNothing()throws Exception{
  assertEquals("the host and the viewer wait different times",ViewerActivity.answerWaitMillis,HostSessionService.consentWaitMillis);
  assertEquals(30_000,HostSessionService.consentWaitMillis);
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  java.lang.reflect.Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(service.get(),true);
  java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
  long wait=HostSessionService.consentWaitMillis;HostSessionService.consentWaitMillis=1500;
  android.app.NotificationManager nm=(android.app.NotificationManager)RuntimeEnvironment.getApplication().getSystemService(android.content.Context.NOTIFICATION_SERVICE);
  try{
   java.util.concurrent.Future<Boolean> answer=worker.submit(()->service.get().acceptSession("fixture-peer"));
   long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(1);
   while(System.nanoTime()<deadline&&HostSessionService.pendingSessionRequest()==null)Thread.sleep(1);
   String[] asked=HostSessionService.pendingSessionRequest();assertNotNull(asked);
   // Away from the page: the notification asks. Back on it: the question.
   controller.pause();Thread.sleep(20);assertNotNull("no notification while the page was away",Shadows.shadowOf(nm).getNotification(3));
   controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   AlertDialog dialog=ShadowAlertDialog.getLatestAlertDialog();assertTrue(dialog.isShowing());
   assertFalse("the wait ran out, so nobody may view",answer.get(5,java.util.concurrent.TimeUnit.SECONDS));
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));
   assertFalse("the untouched question stayed on screen",dialog.isShowing());
   assertNull("the notification outlived the question",Shadows.shadowOf(nm).getNotification(3));
   // Allow on the closed question, and the same answer by its request. The session log is kept for the
   // whole app, so an earlier test's approval may already be in it: only a new one counts.
   int approvedBefore=count(logText(),"viewing approved");
   dialog.getButton(AlertDialog.BUTTON_POSITIVE).performClick();HostSessionService.answerSession(asked[1],true);
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertFalse(HostSessionService.consentPending(asked[1]));
   String who=HostSessionService.viewing();assertTrue("a late Allow let "+who+" view",who==null||who.isEmpty());
   assertTrue("a late Allow was taken as approval",count(logText(),"viewing approved")<=approvedBefore);
  }finally{HostSessionService.consentWaitMillis=wait;worker.shutdownNow();service.destroy();}
 }

 // A question nobody waits for any more must not stay up: answering it would do nothing.
 @Test public void aViewingQuestionGoesAwayWhenItsRequestEnds()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  java.lang.reflect.Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(service.get(),true);
  java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
  HostSessionService.consentWaitMillis=1500;
  try{
   java.util.concurrent.Future<Boolean> answer=worker.submit(()->service.get().acceptSession("fixture-peer"));
   long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(1);boolean asked=false;
   while(System.nanoTime()<deadline&&!asked){
    for(Intent intent:Shadows.shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents())if(HostSessionService.ACTION_ASK.equals(intent.getAction()))asked=true;
    if(!asked)Thread.sleep(1);
   }
   assertTrue(asked);
   controller.pause();controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   AlertDialog dialog=ShadowAlertDialog.getLatestAlertDialog();
   assertNotNull("the question was never shown",dialog);
   assertTrue(dialog.isShowing());
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(500));
   assertTrue("an open question went away",dialog.isShowing());
   assertFalse("the wait ran out, so nobody may view",answer.get(5,java.util.concurrent.TimeUnit.SECONDS));
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));
   assertFalse("the question stayed on screen after its request ended",dialog.isShowing());
   controller.pause();controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertSame("an ended request was offered again",dialog,ShadowAlertDialog.getLatestAlertDialog());
   assertFalse(dialog.isShowing());
  }finally{HostSessionService.consentWaitMillis=30000;worker.shutdownNow();service.destroy();}
 }

 // The service raises a notification for a viewing request only while this page cannot show its dialog.
 @Test public void pageTellsTheServiceWhetherItCanShowARequest()throws Exception{
  java.lang.reflect.Field front=HostSessionService.class.getDeclaredField("pageInFront");front.setAccessible(true);
  assertTrue(front.getBoolean(null));
  controller.pause();assertFalse(front.getBoolean(null));
  controller.resume();assertTrue(front.getBoolean(null));
 }
 private String logText()throws Exception{java.lang.reflect.Field f=HostingActivity.class.getDeclaredField("log");f.setAccessible(true);return((android.widget.TextView)f.get(activity)).getText().toString();}
 private static int count(String text,String part){int n=0;for(int at=text.indexOf(part);at>=0;at=text.indexOf(part,at+part.length()))n++;return n;}
 // Log lines are broadcast, and a paused or recreated page is not listening.
 @Test public void sessionActivityIsKeptWhileThePageIsAwayAndAcrossRecreation()throws Exception{
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class).create();
  try{
   controller.pause();
   service.get().onFile("away-fixture.pdf",12);
   controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals("a line logged while the page was away is missing: "+logText(),1,count(logText(),"away-fixture.pdf"));
   controller.recreate();activity=controller.get();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals("session activity was lost when the page was recreated: "+logText(),1,count(logText(),"away-fixture.pdf"));
   // A line that arrives while the page is in front is shown once, not once per source.
   service.get().onFile("front-fixture.pdf",34);
   java.lang.reflect.Field receiver=HostingActivity.class.getDeclaredField("receiver");receiver.setAccessible(true);
   ((android.content.BroadcastReceiver)receiver.get(activity)).onReceive(activity,new Intent(HostSessionService.ACTION_LOG).putExtra(HostSessionService.EXTRA_LOG,"received file: front-fixture.pdf (34 bytes)"));
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals(logText(),1,count(logText(),"front-fixture.pdf"));assertEquals(1,count(logText(),"away-fixture.pdf"));
   // The page's own lines live in the same place, so they survive too.
   java.lang.reflect.Field pending=HostingActivity.class.getDeclaredField("capturePending");pending.setAccessible(true);pending.set(activity,true);
   activity.onActivityResult(42,android.app.Activity.RESULT_CANCELED,null);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals(1,count(logText(),"screen capture permission denied"));
   controller.recreate();activity=controller.get();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertTrue(logText().indexOf("away-fixture.pdf")<logText().indexOf("front-fixture.pdf"));
   assertTrue(logText().indexOf("front-fixture.pdf")<logText().lastIndexOf("screen capture permission denied"));
   // Bounded: a long session cannot grow it without limit, and the newest lines win.
   for(int i=0;i<500;i++)service.get().onFile("bulk-"+i+".bin",1);
   controller.pause();controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertTrue(logText().contains("bulk-499.bin"));assertFalse(logText().contains("bulk-0.bin"));assertFalse(logText().contains("away-fixture.pdf"));
   assertTrue("log is not bounded: "+logText().split("\n").length+" lines",logText().split("\n").length<=100);
  }finally{service.destroy();}
 }
 // A device without Android's capture prompt or Accessibility settings page must not crash the app.
 @Test public void missingAndroidCapturePromptIsExplainedAndStartStaysAvailable()throws Exception{
  MnetVpnService.node=new mobile.Node();Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(true);
  try{
   Button start=(Button)activity.findViewById(R.id.start_hosting_button);start.performClick();
   java.lang.reflect.Field pending=HostingActivity.class.getDeclaredField("capturePending");pending.setAccessible(true);
   assertFalse("a prompt that never opened is still awaited",pending.getBoolean(activity));assertTrue(start.isEnabled());
   java.lang.reflect.Field status=HostingActivity.class.getDeclaredField("hostStatus");status.setAccessible(true);
   assertEquals("Screen sharing is not available",((android.widget.TextView)status.get(activity)).getText().toString());
   assertNull(Shadows.shadowOf(activity).getNextStartedService());
  }finally{Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(false);MnetVpnService.node=null;}
 }
 // The page's word is sharing (the owner's decision, 18 December 2026), also in what the session log tells the person.
 @Test public void theStartButtonSaysStartSharingAndNothingOnThePageSaysHosting()throws Exception{
  Button start=(Button)activity.findViewById(R.id.start_hosting_button);
  assertEquals("Start sharing",start.getText().toString());
  String page=Pages.shownText(activity);
  assertFalse(page,page.toLowerCase(java.util.Locale.ROOT).contains("hosting"));
  // Android gave consent while Mnet was not connected: the session activity says what to do next.
  MnetVpnService.node=null;
  org.robolectric.android.controller.ServiceController<HostSessionService> service=Robolectric.buildService(HostSessionService.class,new Intent().putExtra("resultCode",android.app.Activity.RESULT_OK)).create();
  try{
   service.startCommand(0,1);
   assertTrue(HostSessionService.sessionLog(),HostSessionService.sessionLog().contains("Connect Mnet to your network, then start sharing again."));
   assertFalse(HostSessionService.sessionLog(),HostSessionService.sessionLog().toLowerCase(java.util.Locale.ROOT).contains("hosting"));
  }finally{service.destroy();}
 }
 // The card says what Android's Accessibility setting is now, and follows it when the person comes back from Settings.
 @Test public void theControlCardSaysMnetAccessibilityIsOnWhenItIsSwitchedOn(){
  String off=Pages.shownText(activity);
  assertTrue(off,off.contains("Android also needs Mnet Accessibility turned on"));
  assertFalse(off,off.contains("Mnet Accessibility is on"));
  assertNotNull(accessButton(activity.findViewById(android.R.id.content)));
  // Switched on in Android's settings (MnetAccessibilityService.switchedOn), then back to the page.
  MnetAccessibilityService.on=true;
  {
   controller.pause().resume();
   String on=Pages.shownText(activity);
   assertTrue(on,on.contains("Mnet Accessibility is on"));
   assertFalse("the page asks for a setting that is already on: "+on,on.contains("needs Mnet Accessibility turned on"));
   assertNull("it offers to turn on what is on",accessButton(activity.findViewById(android.R.id.content)));
   // Its button opens Android's settings, where it is turned off: there is nothing to agree to first.
   Button open=null;for(Button b:buttons(activity.findViewById(android.R.id.content)))if("Accessibility settings".contentEquals(b.getText()))open=b;
   assertNotNull(on,open);assertTrue(Pages.visible(open));
   open.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   Intent intent=Shadows.shadowOf(activity).getNextStartedActivity();
   assertNotNull(intent);assertEquals(Settings.ACTION_ACCESSIBILITY_SETTINGS,intent.getAction());
   AlertDialog shown=ShadowAlertDialog.getLatestAlertDialog();assertTrue("a disclosure opened",shown==null||!shown.isShowing());
   // Switched off there, then back to the page.
   MnetAccessibilityService.on=false;
   controller.pause().resume();
   String again=Pages.shownText(activity);
   assertTrue(again,again.contains("Android also needs Mnet Accessibility turned on"));
   assertNotNull(accessButton(activity.findViewById(android.R.id.content)));
  }
 }
 private static java.util.List<Button> buttons(android.view.View view){java.util.List<Button> all=new java.util.ArrayList<>();if(view instanceof Button)all.add((Button)view);if(view instanceof android.view.ViewGroup){android.view.ViewGroup g=(android.view.ViewGroup)view;for(int i=0;i<g.getChildCount();i++)all.addAll(buttons(g.getChildAt(i)));}return all;}
 @Test public void missingAccessibilitySettingsPageIsExplained(){
  AlertDialog dialog=disclosure();Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(true);
  try{
   dialog.getButton(AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
   assertTrue(String.valueOf(org.robolectric.shadows.ShadowToast.getTextOfLatestToast()).contains("Accessibility"));
  }finally{Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(false);}
 }
 @Test public void projectionResultRequiresAndConsumesPendingStart()throws Exception{
  activity.onActivityResult(42,android.app.Activity.RESULT_OK,new Intent());
  assertNull("unrequested result started hosting",Shadows.shadowOf(activity).getNextStartedService());
  java.lang.reflect.Field pending=HostingActivity.class.getDeclaredField("capturePending");pending.setAccessible(true);pending.set(activity,true);
  activity.onActivityResult(99,android.app.Activity.RESULT_OK,new Intent());
  assertTrue(pending.getBoolean(activity));assertNull(Shadows.shadowOf(activity).getNextStartedService());
  activity.onActivityResult(42,android.app.Activity.RESULT_OK,new Intent());
  assertNotNull("pending result not forwarded",Shadows.shadowOf(activity).getNextStartedService());assertFalse(pending.getBoolean(activity));
  activity.onActivityResult(42,android.app.Activity.RESULT_OK,new Intent());
  assertNull("duplicate result reused projection",Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void canceledOrEmptyProjectionResultConsumesPendingStart()throws Exception{
  java.lang.reflect.Field pending=HostingActivity.class.getDeclaredField("capturePending");pending.setAccessible(true);
  for(boolean empty:new boolean[]{false,true}){
   pending.set(activity,true);
   activity.onActivityResult(42,empty?android.app.Activity.RESULT_OK:android.app.Activity.RESULT_CANCELED,empty?null:new Intent());
   assertFalse(pending.getBoolean(activity));assertNull(Shadows.shadowOf(activity).getNextStartedService());
   activity.onActivityResult(42,android.app.Activity.RESULT_OK,new Intent());assertNull("late result after cancel started hosting",Shadows.shadowOf(activity).getNextStartedService());
  }
 }
}
