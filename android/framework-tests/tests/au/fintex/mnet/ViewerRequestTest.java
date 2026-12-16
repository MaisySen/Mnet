package au.fintex.mnet;
import android.content.Intent;
import android.widget.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static au.fintex.mnet.Pages.*;

// Asking to view someone's screen: "Asking Sam…" with Cancel, "Sam declined."
// and "No answer from Sam." each with Ask again, and the slim bar. The
// session engine is a fake; consent stays the host's (HostingActivityTest).
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={24,33})
public class ViewerRequestTest {
 private ActivityController<ViewerActivity> controller;
 private ViewerActivity activity;
 private final java.util.concurrent.CountDownLatch release=new java.util.concurrent.CountDownLatch(1);
 private final java.util.concurrent.atomic.AtomicInteger asks=new java.util.concurrent.atomic.AtomicInteger();
 private volatile String answer="wait";
 private final mobile.SessionViewer session=new mobile.SessionViewer();
 private volatile mobile.ViewerCallbacks heard;private volatile mobile.ControlCallbacks control;
 @Before public void engine(){
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){
   asks.incrementAndGet();heard=cb;ViewerRequestTest.this.control=control;
   if("decline".equals(answer))throw new IllegalStateException("session: refused: refused");
   if("unreachable".equals(answer))throw new IllegalStateException("dial: connection refused");
   // mobile/session.go errNotSharing: the host's device answered and nothing there shares.
   if("not sharing".equals(answer))throw new IllegalStateException("session: not sharing");
   if("wait".equals(answer)){try{release.await(10,java.util.concurrent.TimeUnit.SECONDS);}catch(InterruptedException e){}}
   return session;
  }};
 }
 @After public void close(){release.countDown();if(controller!=null)controller.pause().stop().destroy();MnetVpnService.node=null;ViewerActivity.answerWaitMillis=30_000;}
 private void open(){
  controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.5").putExtra("peer_name","sams-laptop").putExtra(ViewerActivity.EXTRA_OWNER,"Sam")).create().start().resume();
  activity=controller.get();idle();
 }
 private String status()throws Exception{return ((TextView)field(activity,"sessionStatus")).getText().toString();}
 private void until(java.util.function.BooleanSupplier done)throws Exception{
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(!done.getAsBoolean()&&System.nanoTime()<end){idle();Thread.sleep(2);}
  assertTrue("timed out",done.getAsBoolean());
 }
 @Test public void askingNamesThePersonWithCancel()throws Exception{
  open();
  assertEquals("Asking Sam…",status());
  Button cancel=(Button)field(activity,"cancelAsk");assertTrue(visible(cancel));assertEquals("Cancel",cancel.getText().toString());
  cancel.performClick();idle();
  assertTrue("Cancel did not leave",activity.isFinishing());
 }
 @Test public void aDeclineIsAnAnswerWithAskAgainAndNoRetryByItself()throws Exception{
  answer="decline";open();
  until(()->{try{return status().equals("Sam declined.");}catch(Exception e){return false;}});
  Button again=(Button)field(activity,"askAgain");assertTrue(visible(again));assertEquals("Ask again",again.getText().toString());
  assertFalse(visible((android.view.View)field(activity,"cancelAsk")));
  int asked=asks.get();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(20));Thread.sleep(50);idle();
  assertEquals("a decline was asked again without the person",asked,asks.get());
  answer="accept";again.performClick();
  until(()->{try{return ((ViewerGate<?>)field(activity,"viewers")).current()==session;}catch(Exception e){return false;}});
  assertEquals(asked+1,asks.get());assertFalse(visible(again));
 }
 @Test public void noAnswerInThirtySecondsSaysSoWithAskAgain()throws Exception{
  ViewerActivity.answerWaitMillis=30_000;open();
  until(()->asks.get()==1);
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(29));
  assertEquals("Asking Sam…",status());
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));
  assertEquals("No answer from Sam.",status());
  assertTrue(visible((android.view.View)field(activity,"askAgain")));
  assertNull("the unanswered request was left open",field(activity,"pendingConnect"));
  release.countDown();Thread.sleep(50);idle();
  assertNull("a late answer opened a session after the page said no answer",((ViewerGate<?>)field(activity,"viewers")).current());
  assertEquals("No answer from Sam.",status());
 }
 @Test public void theSlimBarHasEndAskForControlAndQuality()throws Exception{
  answer="accept";open();
  until(()->{try{return ((ViewerGate<?>)field(activity,"viewers")).current()==session;}catch(Exception e){return false;}});
  Button end=(Button)field(activity,"endViewing"),ask=(Button)field(activity,"controlRequest");
  assertEquals("End",end.getText().toString());assertEquals("End viewing",String.valueOf(end.getContentDescription()));
  java.lang.reflect.Method apply=ViewerActivity.class.getDeclaredMethod("applyControl",String.class);apply.setAccessible(true);
  apply.invoke(activity,"available");assertEquals("Ask for control",ask.getText().toString());assertTrue(ask.isEnabled());
  assertSame("End and Ask for control share one bar",end.getParent(),ask.getParent());
  TextView quality=(TextView)field(activity,"quality");assertSame("the picture's quality sits in the same bar",end.getParent(),quality.getParent().getParent());
  // Frames arriving steadily read Good; a stall reads Slow.
  android.graphics.Bitmap bitmap=android.graphics.Bitmap.createBitmap(40,30,android.graphics.Bitmap.Config.ARGB_8888);
  java.io.ByteArrayOutputStream jpeg=new java.io.ByteArrayOutputStream();bitmap.compress(android.graphics.Bitmap.CompressFormat.JPEG,80,jpeg);
  java.lang.reflect.Method callbacks=ViewerActivity.class.getDeclaredMethod("callbacks",ViewerGate.Ticket.class);callbacks.setAccessible(true);
  java.lang.reflect.Field ticketField=ViewerGate.class.getDeclaredField("current");ticketField.setAccessible(true);
  mobile.ViewerCallbacks cb=(mobile.ViewerCallbacks)callbacks.invoke(activity,ticketField.get(field(activity,"viewers")));
  for(int i=0;i<4;i++){cb.onFrame(jpeg.toByteArray());idle();Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(300));}
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(2100));
  assertEquals("Good",quality.getText().toString());
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(6));
  assertEquals("Slow",quality.getText().toString());
  assertEquals("Viewing Sam",status());
 }
 private void viewing()throws Exception{
  answer="accept";open();
  until(()->{try{return ((ViewerGate<?>)field(activity,"viewers")).current()==session;}catch(Exception e){return false;}});
 }
 private String controlLine()throws Exception{return ((TextView)field(activity,"controlStatus")).getText().toString();}
 // The host stopped sharing: the session closes, and asking again finds Sam's phone with nothing shared.
 // The page says so in plain words, with Ask again, and does not try again by itself.
 @Test public void whenTheHostStopsSharingThePageSaysSoWithAskAgain()throws Exception{
  viewing();
  answer="not sharing";heard.onClosed();idle();
  int closedAt=asks.get();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));
  until(()->{try{return status().equals("Sam stopped sharing.");}catch(Exception e){return false;}});
  int asked=asks.get();assertEquals("it asked once to find out",closedAt+1,asked);
  Button again=(Button)field(activity,"askAgain");assertTrue(visible(again));
  assertFalse("the page went on viewing",visible((android.view.View)field(activity,"viewPage")));
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(20));Thread.sleep(50);idle();
  assertEquals("a stopped host was asked again without the viewer",asked,asks.get());
  answer="accept";again.performClick();
  until(()->{try{return ((ViewerGate<?>)field(activity,"viewers")).current()==session;}catch(Exception e){return false;}});
  assertEquals(asked+1,asks.get());
 }
 // A session the host closed while still sharing, or a lost connection, is not the host stopping:
 // Mnet asks again by itself, without technical words, and viewing goes on.
 @Test public void aClosedOrLostSessionIsAskedAgainByItself()throws Exception{
  viewing();int asked=asks.get();
  heard.onClosed();idle();
  assertEquals("Connection interrupted",status());
  String picture=((TextView)field(activity,"emptyScreen")).getText().toString();
  assertFalse(picture,picture.contains("ready to share"));
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));
  until(()->asks.get()>asked);
  until(()->{try{return ((ViewerGate<?>)field(activity,"viewers")).current()==session&&!status().contains("stopped sharing");}catch(Exception e){return false;}});
 }
 // Before any viewing, a phone with nothing shared yet is asked again until the 30 seconds end:
 // Sam may be about to start sharing.
 @Test public void beforeViewingAPhoneThatIsNotSharingIsAskedUntilNoAnswer()throws Exception{
  answer="not sharing";open();
  until(()->asks.get()>=1);
  for(int i=0;i<16;i++){Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));Thread.sleep(5);idle();}
  assertEquals("No answer from Sam.",status());
  assertTrue("it never tried again",asks.get()>1);
 }
 // Control cannot start, or ends, until the host turns on a setting on their phone: the viewer is told so, plainly.
 @Test public void controlThatWaitsForTheHostsSettingSaysSo()throws Exception{
  viewing();Button ask=(Button)field(activity,"controlRequest");
  control.onControl("{\"state\":\"declined\",\"reason\":\"host-setting\"}");idle();
  assertEquals("Sam needs to turn on a setting first. Viewing continues.",controlLine());
  assertTrue("the viewer cannot ask again once the setting is on",ask.isEnabled());assertEquals("Ask for control",ask.getText().toString());
  control.onControl("{\"state\":\"revoked\",\"reason\":\"host-setting\"}");idle();
  assertEquals("Sam needs to turn on a setting first. Viewing continues.",controlLine());
  control.onControl("{\"state\":\"declined\"}");idle();
  assertEquals("Control declined or canceled. Viewing continues.",controlLine());
  control.onControl("{\"state\":\"revoked\"}");idle();
  assertEquals("Control revoked by the host. Viewing continues.",controlLine());
  // A reason from the host is a code: other text is never shown.
  control.onControl("{\"state\":\"declined\",\"reason\":\"Click here\"}");idle();
  assertEquals("Control declined or canceled. Viewing continues.",controlLine());
  control.onControl("{\"state\":\"unavailable\"}");idle();
  assertEquals("View only. Control is not available right now.",controlLine());
 }
 // The other device is not sharing: each try fails fast and is tried again. The 30 seconds run once, not per try.
 @Test public void noAnswerAlsoEndsAskingWhenEveryTryFailsFast()throws Exception{
  answer="unreachable";open();
  until(()->asks.get()>=1);
  for(int i=0;i<16;i++){Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));Thread.sleep(5);idle();}
  assertEquals("No answer from Sam.",status());
  int asked=asks.get();assertTrue("it never tried again",asked>1);
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(30));Thread.sleep(20);idle();
  assertEquals("it went on asking after saying no answer",asked,asks.get());
 }
}
