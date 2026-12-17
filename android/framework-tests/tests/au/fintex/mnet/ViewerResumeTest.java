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

// The viewer with permissions: a dial says "user verified" only right after a
// real confirmation for that device, leaving the app or losing the connection
// is not goodbye, and coming back with the host's ticket never asks the host
// again by itself. The engine is a fake that records what each dial said.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={26,33})
public class ViewerResumeTest {
 private ActivityController<ViewerActivity> controller;
 private ViewerActivity activity;
 private final java.util.concurrent.atomic.AtomicInteger asks=new java.util.concurrent.atomic.AtomicInteger();
 private final mobile.SessionViewer session=new mobile.SessionViewer();
 private volatile mobile.ViewerCallbacks heard;
 private volatile String resumeAnswer="ended";
 private final mobile.SessionViewer back=new mobile.SessionViewer();
 private mobile.Node node;
 @Before public void engine(){
  Verified.forget();ViewerActivity.forgetKept();
  node=new mobile.Node(){
   @Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){asks.incrementAndGet();heard=cb;return session;}
   @Override public mobile.SessionViewer resumeSession(String peer,String ticket,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control)throws Exception{
    resumes.add(ticket);heard=cb;
    if("ended".equals(resumeAnswer))throw new Exception("The session ended.");
    if("network".equals(resumeAnswer))throw new Exception("dial: i/o timeout");
    if("not sharing".equals(resumeAnswer))throw new Exception("session: not sharing");
    return back;
   }
  };
  MnetVpnService.node=node;
 }
 @After public void close(){if(controller!=null){activity.finish();controller.pause().stop().destroy();}MnetVpnService.node=null;Verified.forget();ViewerActivity.forgetKept();}
 private void open(boolean verified){
  controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.5").putExtra("peer_name","bidur-pc")
   .putExtra(ViewerActivity.EXTRA_OWNER,"Bidur").putExtra(ViewerActivity.EXTRA_DEVICE,"Bidur's PC").putExtra(ViewerActivity.EXTRA_VERIFIED,verified)).create().start().resume();
  activity=controller.get();idle();
 }
 private String status()throws Exception{return ((TextView)field(activity,"sessionStatus")).getText().toString();}
 private void until(java.util.function.BooleanSupplier done)throws Exception{
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(!done.getAsBoolean()&&System.nanoTime()<end){idle();Thread.sleep(2);}
  assertTrue("timed out",done.getAsBoolean());
 }
 private void connected()throws Exception{until(()->asks.get()>0);until(()->{try{return field(activity,"answered").equals(true);}catch(Exception e){return false;}});}

 // Never true without a real confirmation, and never for a dial that did not ask for one.
 @Test public void aDialSaysVerifiedOnlyRightAfterARealConfirmationForThatDevice()throws Exception{
  open(true);connected();
  assertEquals("asked, but nobody confirmed",java.util.Arrays.asList(false),node.verified);
  activity.finish();controller.pause().stop().destroy();controller=null;asks.set(0);
  Verified.succeeded(android.os.SystemClock.elapsedRealtime());
  open(false);connected();
  assertEquals("a confirmation counted for a dial that did not ask",java.util.Arrays.asList(false,false),node.verified);
  activity.finish();controller.pause().stop().destroy();controller=null;asks.set(0);
  open(true);connected();
  assertEquals(java.util.Arrays.asList(false,false,true),node.verified);
 }

 // Leaving the app is not goodbye: the host is told, nothing is closed, and coming back resumes the picture.
 @Test public void leavingTheAppKeepsTheSessionAndComingBackResumesIt()throws Exception{
  session.ticket="t-1";open(false);connected();
  controller.pause().stop();idle();
  until(()->session.aways==1);
  assertFalse("leaving the app said goodbye",session.closed);
  controller.start().resume();idle();
  until(()->session.backs==1);
  until(()->{try{return ((android.widget.ImageView)field(activity,"screen")).getAlpha()==1f;}catch(Exception e){return false;}});
  assertFalse(session.closed);assertEquals(1,asks.get());assertTrue(node.resumes.isEmpty());
 }

 // The connection went while away: the ticket comes back, and a refusal ends it with Ask again, never a new question.
 @Test public void aRefusedReturnEndsItWithAskAgainAndNeverAsksByItself()throws Exception{
  session.ticket="t-1";session.backFails=true;open(false);connected();
  controller.pause().stop();idle();until(()->session.aways==1);
  controller.start().resume();idle();
  until(()->node.resumes.size()==1);assertEquals("t-1",node.resumes.get(0));
  until(()->{try{return status().equals("The session ended.");}catch(Exception e){return false;}});
  Button again=(Button)field(activity,"askAgain");assertTrue(visible(again));assertEquals("Ask again",again.getText().toString());
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(30));Thread.sleep(50);idle();
  assertEquals("the host was asked again by itself",1,asks.get());assertEquals(1,node.resumes.size());
  assertFalse(session.closed);
 }

 // A dropped connection with a ticket: "Coming back…" over the dimmed picture, then the same session.
 @Test public void aDroppedConnectionComesBackWithTheTicketAndANewOne()throws Exception{
  session.ticket="t-1";back.ticket="t-2";resumeAnswer="network";open(false);connected();
  heard.onClosed();idle();
  until(()->node.resumes.size()==1);
  until(()->{try{return status().equals("Coming back…");}catch(Exception e){return false;}});
  assertTrue(((android.widget.ImageView)field(activity,"screen")).getAlpha()<1f);
  // A network error: the same ticket is tried again a little later.
  resumeAnswer="ok";Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));
  until(()->node.resumes.size()==2);assertEquals("t-1",node.resumes.get(1));
  until(()->{try{return "t-2".equals(field(activity,"ticket"));}catch(Exception e){return false;}});
  assertEquals("a dropped connection asked the host again",1,asks.get());
 }

 // Made again by Android (a dark mode switch): not goodbye; the new page comes back with the ticket.
 @Test public void aPageMadeAgainComesBackInsteadOfAskingAgain()throws Exception{
  session.ticket="t-1";back.ticket="t-2";resumeAnswer="ok";open(false);connected();
  controller.pause().stop().destroy();controller=null;
  assertFalse("a page made again said goodbye",session.closed);
  open(false);
  until(()->node.resumes.size()==1);assertEquals("t-1",node.resumes.get(0));
  assertEquals("the host was asked again",1,asks.get());
 }

 // A host that cannot be reached for longer than it keeps a session: it has ended there, and the page says so.
 @Test public void comingBackStopsWhenTheHostsTimeHasRunOut()throws Exception{
  session.ticket="t-1";resumeAnswer="network";open(false);connected();
  heard.onClosed();idle();
  until(()->node.resumes.size()==1);
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMinutes(11));
  until(()->{try{return status().equals("The session ended.");}catch(Exception e){return false;}});
  assertEquals("the host was asked again",1,asks.get());
  int tried=node.resumes.size();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMinutes(2));idle();
  assertEquals("it went on trying after the session ended",tried,node.resumes.size());
 }

 // A host that no longer shares cannot take the ticket back: said at once, with Ask again, never asked by itself.
 @Test public void aHostThatStoppedSharingEndsTheReturn()throws Exception{
  session.ticket="t-1";resumeAnswer="not sharing";open(false);connected();
  heard.onClosed();idle();
  until(()->{try{return status().equals("Bidur stopped sharing.");}catch(Exception e){return false;}});
  assertTrue(visible((android.view.View)field(activity,"askAgain")));
  int tried=node.resumes.size();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(30));idle();
  assertEquals("tried again after the host stopped sharing",tried,node.resumes.size());assertEquals(1,asks.get());
 }

 // "The session ended." is final; an answer from the network keeps the ticket and is tried again quietly, with End in reach.
 @Test public void theSessionEndedIsFinalAndTheNetworkIsTriedAgain()throws Exception{
  session.ticket="t-1";resumeAnswer="network";open(false);connected();
  heard.onClosed();idle();
  until(()->node.resumes.size()==1);
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(4));
  until(()->node.resumes.size()>=2);assertEquals("t-1",node.resumes.get(1));
  assertEquals("Coming back…",status());assertTrue(visible((android.view.View)field(activity,"endViewing")));
  resumeAnswer="ended";Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(20));
  until(()->{try{return status().equals("The session ended.");}catch(Exception e){return false;}});
  assertEquals("the host was asked again",1,asks.get());
 }

 // An older host gives no ticket: everything is as before, and End is the only goodbye.
 @Test public void withoutATicketEndIsTheOnlyGoodbye()throws Exception{
  open(false);connected();
  controller.pause().stop();idle();until(()->session.aways==1);assertFalse(session.closed);
  controller.start().resume();idle();
  ((Button)field(activity,"endViewing")).performClick();idle();
  assertTrue("End did not say goodbye",session.closed);
 }
}
