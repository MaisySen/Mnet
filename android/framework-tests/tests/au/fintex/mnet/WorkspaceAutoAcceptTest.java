package au.fintex.mnet;
import android.content.*;import android.app.*;import org.junit.*;import org.junit.runner.RunWith;import org.robolectric.*;import org.robolectric.android.controller.ServiceController;import org.robolectric.annotation.Config;import static org.junit.Assert.*;import static org.robolectric.Shadows.shadowOf;

// In a workspace, Always allow is the only way in without asking (the owner's
// decision, as on the desktop). The view-only auto-accept switch is not
// offered, a value saved before is ignored and cleared, and nothing answers a
// viewing request by itself: not at start, not in a service already running
// when the phone joined a workspace, not after the page is made again. A
// network joined with an invite keeps the switch as it was.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={26,33})
public class WorkspaceAutoAcceptTest{
 private static void set(Object o,String field,Object value)throws Exception{java.lang.reflect.Field f=o.getClass().getDeclaredField(field);f.setAccessible(true);f.set(o,value);}
 private static Object get(Object o,String field)throws Exception{java.lang.reflect.Field f=o.getClass().getDeclaredField(field);f.setAccessible(true);return f.get(o);}
 private static SharedPreferences prefs(){return RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0);}
 private static void workspace(){prefs().edit().putBoolean(MultiesClient.MULTIES_KEY,true).putString(MultiesClient.WORKSPACE_KEY,"Fintex").commit();}
 @After public void reset(){prefs().edit().clear().commit();MnetVpnService.lastStatus=null;MnetVpnService.node=null;}

 private static Intent consent(){return new Intent().putExtra("resultCode",Activity.RESULT_OK).putExtra("data",new Intent()).putExtra(HostSessionService.EXTRA_AUTO_ACCEPT,true);}

 @Test @Config(shadows={ServiceTest.FakeConsent.class,ServiceTest.FakeProjection.class,ServiceTest.FakeDisplay.class})
 public void aStartInAWorkspaceNeverAutoAccepts()throws Exception{
  workspace();MnetVpnService.node=new mobile.Node();
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();
  try{
   c.get().onStartCommand(consent(),0,1);ServiceTest.settle();
   assertTrue(HostSessionService.isHosting());
   assertFalse("a workspace start let viewers in unasked",(boolean)get(c.get(),"autoAccept"));
  }finally{c.destroy();ServiceTest.settle();}
 }

 // The status says it is a workspace's network even before the saved flag does.
 @Test @Config(shadows={ServiceTest.FakeConsent.class,ServiceTest.FakeProjection.class,ServiceTest.FakeDisplay.class})
 public void aWorkspaceNetworkInTheStatusCountsToo()throws Exception{
  MnetVpnService.lastStatus="{\"status\":\"up\",\"workspace_name\":\"Fintex\"}";MnetVpnService.node=new mobile.Node();
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();
  try{
   c.get().onStartCommand(consent(),0,1);ServiceTest.settle();
   assertFalse((boolean)get(c.get(),"autoAccept"));
  }finally{c.destroy();ServiceTest.settle();}
 }

 @Test @Config(shadows={ServiceTest.FakeConsent.class,ServiceTest.FakeProjection.class,ServiceTest.FakeDisplay.class})
 public void anInviteNetworkKeepsTheSwitch()throws Exception{
  MnetVpnService.node=new mobile.Node();
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();
  try{
   c.get().onStartCommand(consent(),0,1);ServiceTest.settle();
   assertTrue((boolean)get(c.get(),"autoAccept"));
   assertTrue("an invite network lost auto-accept",c.get().acceptSession("viewer"));
  }finally{c.destroy();ServiceTest.settle();}
 }

 // Sharing started in an invite network with auto-accept, then the phone joined a workspace:
 // the running service asks from then on, and forgets the old choice.
 @Test public void aRunningServiceAsksOnceThePhoneIsInAWorkspace()throws Exception{
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();
  HostSessionService s=c.get();HostSessionService.consentWaitMillis=300;
  try{
   set(s,"running",true);set(s,"autoAccept",true);set(s,"node",new mobile.Node());set(s,"hostStarted",true);
   workspace();
   long started=System.nanoTime();
   assertFalse("a workspace request was answered without anyone here",s.acceptSession("viewer"));
   assertTrue("the request did not wait for an answer",System.nanoTime()-started>=java.util.concurrent.TimeUnit.MILLISECONDS.toNanos(250));
   assertFalse("the old choice was kept",(boolean)get(s,"autoAccept"));
  }finally{HostSessionService.consentWaitMillis=30_000;c.destroy();}
 }

 // The page: no switch in a workspace, and a choice saved before a rotation is not carried into the start.
 @Test public void thePageOffersNoSwitchAndIgnoresASavedChoiceInAWorkspace()throws Exception{
  workspace();
  android.os.Bundle saved=new android.os.Bundle();saved.putBoolean("capture_pending",true);saved.putBoolean("pending_auto_accept",true);
  org.robolectric.android.controller.ActivityController<HostingActivity> c=Robolectric.buildActivity(HostingActivity.class).create(saved).start().resume();
  HostingActivity a=c.get();Pages.idle();
  try{
   assertFalse("the auto-accept switch is offered in a workspace",Pages.visible((android.view.View)get(a,"autoAccept")));
   assertFalse("a saved choice was kept",(boolean)get(a,"pendingAutoAccept"));
   java.lang.reflect.Method result=HostingActivity.class.getDeclaredMethod("onActivityResult",int.class,int.class,Intent.class);result.setAccessible(true);
   result.invoke(a,42,Activity.RESULT_OK,new Intent());
   Intent started=shadowOf(a).getNextStartedService();assertNotNull(started);
   assertFalse("a workspace start asked for auto-accept",started.getBooleanExtra(HostSessionService.EXTRA_AUTO_ACCEPT,true));
  }finally{c.pause().stop().destroy();}
 }

 @Test public void thePageKeepsTheSwitchInAnInviteNetwork()throws Exception{
  android.os.Bundle saved=new android.os.Bundle();saved.putBoolean("capture_pending",true);saved.putBoolean("pending_auto_accept",true);
  org.robolectric.android.controller.ActivityController<HostingActivity> c=Robolectric.buildActivity(HostingActivity.class).create(saved).start().resume();
  HostingActivity a=c.get();Pages.idle();
  try{
   assertTrue(Pages.visible((android.view.View)get(a,"autoAccept"))||(boolean)get(a,"capturePending"));
   java.lang.reflect.Method result=HostingActivity.class.getDeclaredMethod("onActivityResult",int.class,int.class,Intent.class);result.setAccessible(true);
   result.invoke(a,42,Activity.RESULT_OK,new Intent());
   Intent started=shadowOf(a).getNextStartedService();assertNotNull(started);
   assertTrue(started.getBooleanExtra(HostSessionService.EXTRA_AUTO_ACCEPT,false));
  }finally{c.pause().stop().destroy();}
 }
}
