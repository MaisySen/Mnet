package au.fintex.mnet;
import android.app.AlertDialog;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.android.controller.ServiceController;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowAlertDialog;
import static org.junit.Assert.*;

// A viewer's request for control asks its question by itself, as the prototype's
// control-request sheet does. It still needs the person's own tap.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={26,33})
public class HostingControlQuestionTest {
 private ActivityController<HostingActivity> page;
 private ServiceController<HostSessionService> service;
 private ServiceTest.Engine engine;
 @Before public void start(){
  // The app holds its own signature permission for its private broadcasts.
  Shadows.shadowOf(RuntimeEnvironment.getApplication()).grantPermissions(RuntimeEnvironment.getApplication().getPackageName()+".permission.PRIVATE_STATUS");
  page=Robolectric.buildActivity(HostingActivity.class).create().start().resume();
  service=Robolectric.buildService(HostSessionService.class).create();
  engine=new ServiceTest.Engine();
  MnetAccessibilityService.current=new MnetAccessibilityService();
 }
 @After public void stop(){engine.release.countDown();page.pause().stop().destroy();service.destroy();MnetAccessibilityService.current=null;}
 private AlertDialog question(){AlertDialog d=ShadowAlertDialog.getLatestAlertDialog();assertNotNull("no question was shown",d);return d;}
 private static String title(AlertDialog d){CharSequence t=Shadows.shadowOf(d).getTitle();return t==null?"":t.toString();}

 @Test public void aRequestOpensItsQuestionByItselfAndNeverAnswersIt()throws Exception{
  ServiceTest.hostingWith(service,engine);ServiceTest.settle();
  AlertDialog asked=question();
  assertTrue("the question did not open by itself",asked.isShowing());
  assertEquals("viewer wants to control your screen",title(asked));
  String said=Shadows.shadowOf(asked).getMessage().toString();
  assertTrue(said.contains("Viewing continues if you decline"));
  // What control allows, in the words of what the Accessibility service does (the full-control plan's consent words, verbatim).
  assertEquals("viewer will be able to tap, swipe, type and use Back, Home, Recents and the notification shade on this phone for this session. You can stop at any time. Viewing continues if you decline.",said);
  assertEquals("Allow control",asked.getButton(AlertDialog.BUTTON_POSITIVE).getText().toString());
  assertEquals("View only",asked.getButton(AlertDialog.BUTTON_NEGATIVE).getText().toString());
  // Nothing is decided for the person.
  assertFalse(HostSessionService.controlAllowed());assertEquals("pending",engine.wireState);assertFalse(MnetAccessibilityService.hosting);
  asked.getButton(AlertDialog.BUTTON_POSITIVE).performClick();ServiceTest.settle();
  assertTrue("the person's tap did not allow control",HostSessionService.controlAllowed());
  java.lang.reflect.Method refresh=HostingActivity.class.getDeclaredMethod("refreshHostingState");refresh.setAccessible(true);refresh.invoke(page.get());
  assertEquals("viewer has control",((android.widget.TextView)Pages.field(page.get(),"hostStatus")).getText().toString());
  assertEquals("viewer can see your screen and control it. Stop when you are done.",((android.widget.TextView)Pages.field(page.get(),"sharingHint")).getText().toString());
 }

 @Test public void theQuestionCannotBeTappedThrough()throws Exception{
  ServiceTest.hostingWith(service,engine);ServiceTest.settle();
  AlertDialog asked=question();
  assertTrue(asked.getWindow().getDecorView().getFilterTouchesWhenObscured());
  assertTrue(asked.getButton(AlertDialog.BUTTON_POSITIVE).getFilterTouchesWhenObscured());
  assertTrue(asked.getButton(AlertDialog.BUTTON_NEGATIVE).getFilterTouchesWhenObscured());
 }

 @Test public void aCancelledOrEndedRequestClosesItsQuestion()throws Exception{
  ServiceTest.hostingWith(service,engine);ServiceTest.settle();
  AlertDialog asked=question();assertTrue(asked.isShowing());
  // The viewer takes the request back.
  engine.wireState="declined";engine.wireRevision++;
  Thread report=new Thread(()->service.get().onControl(engine.sessionControlStatus()));report.start();report.join(5000);ServiceTest.settle();
  assertFalse("a cancelled request left its question up",asked.isShowing());
  assertFalse(HostSessionService.controlAllowed());
  // A new request, then the session ends.
  ServiceTest.requestControl(service.get(),engine);ServiceTest.settle();
  AlertDialog again=question();assertNotSame(asked,again);assertTrue(again.isShowing());
  service.get().onSessionEnd();ServiceTest.settle();
  assertFalse("an ended session left its question up",again.isShowing());
 }

 @Test public void inTheBackgroundTheNotificationAsksAndThePageAsksOnReturn()throws Exception{
  page.pause();
  int before=ShadowAlertDialog.getShownDialogs().size();
  ServiceTest.hostingWith(service,engine);ServiceTest.settle();
  assertEquals("a page in the background showed a question",before,ShadowAlertDialog.getShownDialogs().size());
  android.app.NotificationManager nm=RuntimeEnvironment.getApplication().getSystemService(android.app.NotificationManager.class);
  android.app.Notification notice=Shadows.shadowOf(nm).getNotification(4);
  assertNotNull("no notification for the request",notice);
  assertEquals("Control request",notice.extras.getString(android.app.Notification.EXTRA_TITLE));
  assertTrue(String.valueOf(notice.extras.getCharSequence(android.app.Notification.EXTRA_TEXT)).contains("wants to control your screen"));
  // Opened, it says what control lets the viewer do, in the question's own words.
  String full=String.valueOf(notice.extras.getCharSequence(android.app.Notification.EXTRA_BIG_TEXT));
  assertTrue(full,full.contains("viewer will be able to tap, swipe, type and use Back, Home, Recents and the notification shade on this phone for this session. You can stop at any time. Viewing continues if you decline."));assertTrue(full,full.contains("Open Mnet to allow or decline."));
  assertFalse(HostSessionService.controlAllowed());
  page.resume();ServiceTest.settle();
  AlertDialog asked=question();assertTrue(asked.isShowing());assertEquals("viewer wants to control your screen",title(asked));
  asked.getButton(AlertDialog.BUTTON_NEGATIVE).performClick();ServiceTest.settle();
  assertNull("the answered request kept its notification",Shadows.shadowOf(nm).getNotification(4));
 }

 @Test public void accessibilityIsAskedAboutOnlyWhenControlIsAllowed()throws Exception{
  MnetAccessibilityService.current=null;
  ServiceTest.hostingWith(service,engine);ServiceTest.settle();
  AlertDialog asked=question();
  assertEquals("Accessibility was asked about before anyone allowed control","viewer wants to control your screen",title(asked));
  asked.getButton(AlertDialog.BUTTON_POSITIVE).performClick();ServiceTest.settle();
  AlertDialog access=question();assertNotSame(asked,access);assertTrue(access.isShowing());
  assertTrue(Shadows.shadowOf(access).getMessage().toString().contains("does not read text or window contents"));
  // Without the setting, allowing does not turn input on, and the viewer is told the setting must be turned on first.
  assertFalse(HostSessionService.controlAllowed());assertFalse(MnetAccessibilityService.hosting);
  assertEquals("declined",engine.wireState);assertEquals("the viewer was not told why","host-setting",engine.wireReason);
  assertNull("Settings opened without Agree",Shadows.shadowOf(page.get()).getNextStartedActivity());
 }
}
