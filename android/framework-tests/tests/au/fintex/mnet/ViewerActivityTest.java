package au.fintex.mnet;
import android.content.Intent;
import android.view.*;
import android.widget.ImageView;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={24,25,26,33})
public class ViewerActivityTest {
 private static int activityFrameWidth(ViewerActivity activity)throws Exception{
  java.lang.reflect.Field field=ViewerActivity.class.getDeclaredField("frameW");field.setAccessible(true);return field.getInt(activity);
 }
 private static void frame(mobile.ViewerCallbacks callbacks,int width,int height){
  android.graphics.Bitmap bitmap=android.graphics.Bitmap.createBitmap(width,height,android.graphics.Bitmap.Config.ARGB_8888);
  java.io.ByteArrayOutputStream encoded=new java.io.ByteArrayOutputStream();
  bitmap.compress(android.graphics.Bitmap.CompressFormat.JPEG,80,encoded);bitmap.recycle();
  callbacks.onFrame(encoded.toByteArray());Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
 }
 private static void touch(ImageView screen,int action,float x,float y){
  android.view.MotionEvent e=android.view.MotionEvent.obtain(1,2,action,x,y,0);
  screen.dispatchTouchEvent(e);e.recycle();
 }
 private static String pageText(android.app.Activity a){
  StringBuilder out=new StringBuilder();collect(a.findViewById(android.R.id.content),out);return out.toString();
 }
 private static void collect(View v,StringBuilder out){
  if(v instanceof android.widget.TextView)out.append(((android.widget.TextView)v).getText()).append('\n');
  if(v instanceof android.view.ViewGroup){android.view.ViewGroup g=(android.view.ViewGroup)v;for(int i=0;i<g.getChildCount();i++)collect(g.getChildAt(i),out);}
 }
 // People know a device by its name. The address is shown only when no name came with it.
 @Test public void viewerNamesTheDeviceWhenItWasChosenFromTheList() throws Exception {
  MnetVpnService.node=null;
  ActivityController<ViewerActivity> named=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.7").putExtra("peer_name","office-laptop")).create().start().resume();
  try{
   String page=pageText(named.get());
   assertTrue(page,page.contains("office-laptop\n"));assertFalse("the address is shown beside the name: "+page,page.contains("100.64.0.7"));
  }finally{named.pause().stop().destroy();}
  for(String noName:new String[]{null,""," "}){
   Intent intent=new Intent().putExtra("peer_ip","100.64.0.7");if(noName!=null)intent.putExtra("peer_name",noName);
   ActivityController<ViewerActivity> typed=Robolectric.buildActivity(ViewerActivity.class,intent).create().start().resume();
   try{assertTrue(pageText(typed.get()),pageText(typed.get()).contains("100.64.0.7\n"));}finally{typed.pause().stop().destroy();}
  }
 }
 // The manifest keeps this Activity across rotation and window resizing (source-checked by
 // check-android-viewer-lifecycle.py). Recreating it would end the session and ask the host again.
 @Test public void rotationKeepsTheSessionAndRefitsThePicture() throws Exception {
  mobile.SessionViewer viewer=new mobile.SessionViewer();
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){return viewer;}};
  ActivityController<ViewerActivity> controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.2")).create().start().resume();
  try {
   ViewerActivity activity=controller.get();
   java.lang.reflect.Field screenField=ViewerActivity.class.getDeclaredField("screen");screenField.setAccessible(true);
   View picture=(View)((ImageView)screenField.get(activity)).getParent();
   java.lang.reflect.Field gateField=ViewerActivity.class.getDeclaredField("viewers");gateField.setAccessible(true);
   @SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate=(ViewerGate<mobile.SessionViewer>)gateField.get(activity);
   long publishedBy=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
   while(gate.current()==null&&System.nanoTime()<publishedBy){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}
   assertSame(viewer,gate.current());
   android.content.res.Configuration landscape=new android.content.res.Configuration(activity.getResources().getConfiguration());
   landscape.orientation=android.content.res.Configuration.ORIENTATION_LANDSCAPE;landscape.screenWidthDp=740;landscape.screenHeightDp=360;
   activity.onConfigurationChanged(landscape);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   // The picture fills the window under the slim bar: 150dp of the height is the bar and the line under it.
   assertEquals("picture kept its portrait height in a 360dp-high window",AppUi.dp(activity,210),picture.getLayoutParams().height);
   android.content.res.Configuration tall=new android.content.res.Configuration(landscape);
   tall.orientation=android.content.res.Configuration.ORIENTATION_PORTRAIT;tall.screenWidthDp=360;tall.screenHeightDp=800;
   activity.onConfigurationChanged(tall);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals(AppUi.dp(activity,650),picture.getLayoutParams().height);
   assertSame("session must survive the change",viewer,gate.current());assertFalse(viewer.closed);
  } finally {controller.pause().stop().destroy();MnetVpnService.node=null;}
 }
 @Test public void completedMotionEventInjectsOnceAndCancelDragDoNot() throws Exception {
  mobile.SessionViewer viewer=new mobile.SessionViewer();
  java.util.concurrent.atomic.AtomicReference<mobile.ViewerCallbacks> callbacks=new java.util.concurrent.atomic.AtomicReference<>();
  java.util.concurrent.atomic.AtomicReference<mobile.ControlCallbacks> controls=new java.util.concurrent.atomic.AtomicReference<>();
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){callbacks.set(cb);controls.set(control);return viewer;}};
  ActivityController<ViewerActivity> controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.2")).create();
  try {
  ViewerActivity activity=controller.get();
  java.lang.reflect.Field screenField=ViewerActivity.class.getDeclaredField("screen");screenField.setAccessible(true);ImageView screen=(ImageView)screenField.get(activity);screen.layout(0,0,400,400);
  java.lang.reflect.Field gateField=ViewerActivity.class.getDeclaredField("viewers");gateField.setAccessible(true);
  @SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate=(ViewerGate<mobile.SessionViewer>)gateField.get(activity);
  long publishedBy=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(gate.current()==null&&System.nanoTime()<publishedBy){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}
  assertSame(viewer,gate.current());
   touch(screen,MotionEvent.ACTION_DOWN,200,200);touch(screen,MotionEvent.ACTION_UP,200,200);
   Thread.sleep(50);assertTrue("no input before any decoded frame",viewer.input.isEmpty());
   frame(callbacks.get(),400,400);
   touch(screen,MotionEvent.ACTION_DOWN,200,200);touch(screen,MotionEvent.ACTION_UP,200,200);Thread.sleep(30);assertTrue("decoded viewing alone never grants input",viewer.input.isEmpty());
   controls.get().onControl("{\"state\":\"allowed\"}");Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   touch(screen,MotionEvent.ACTION_DOWN,200,200);assertTrue(viewer.input.isEmpty());
   touch(screen,MotionEvent.ACTION_UP,200,200);
   long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
   while(viewer.input.size()<1&&System.nanoTime()<deadline)Thread.sleep(1);
   assertEquals(1,viewer.input.size());assertTrue(viewer.input.get(0).contains("click"));
   touch(screen,MotionEvent.ACTION_UP,200,200);
   touch(screen,MotionEvent.ACTION_DOWN,200,200);touch(screen,MotionEvent.ACTION_CANCEL,200,200);touch(screen,MotionEvent.ACTION_UP,200,200);
   touch(screen,MotionEvent.ACTION_DOWN,200,200);touch(screen,MotionEvent.ACTION_MOVE,300,300);touch(screen,MotionEvent.ACTION_UP,200,200);
   // A resize invalidates a pending tap's coordinate system.
   touch(screen,MotionEvent.ACTION_DOWN,200,200);frame(callbacks.get(),800,400);touch(screen,MotionEvent.ACTION_UP,200,200);
   Thread.sleep(40);assertEquals(1,viewer.input.size());
   touch(screen,MotionEvent.ACTION_DOWN,200,200);
   callbacks.get().onClosed();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals(0,activityFrameWidth(activity));assertNull(screen.getDrawable());
   touch(screen,MotionEvent.ACTION_UP,200,200);Thread.sleep(40);assertEquals(1,viewer.input.size());
  }finally{controller.destroy();MnetVpnService.node=null;}
  assertTrue(viewer.closed);
 }

 @Test public void realNestedRootTapAndScrollDoNotConfuseRemoteInput()throws Exception{
  mobile.SessionViewer viewer=new mobile.SessionViewer();
  java.util.concurrent.atomic.AtomicReference<mobile.ViewerCallbacks> callbacks=new java.util.concurrent.atomic.AtomicReference<>();
  java.util.concurrent.atomic.AtomicReference<mobile.ControlCallbacks> controls=new java.util.concurrent.atomic.AtomicReference<>();
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){callbacks.set(cb);controls.set(control);return viewer;}};
  ActivityController<ViewerActivity> controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.2")).setup();
  try{
   ViewerActivity activity=controller.get();
   @SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate=(ViewerGate<mobile.SessionViewer>)field(activity,"viewers");
   long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
   while(gate.current()==null&&System.nanoTime()<deadline){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}assertSame(viewer,gate.current());
   ViewGroup root=(ViewGroup)((ViewGroup)activity.findViewById(android.R.id.content)).getChildAt(0);
   root.measure(View.MeasureSpec.makeMeasureSpec(390,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(640,View.MeasureSpec.EXACTLY));root.layout(0,0,390,640);
   frame(callbacks.get(),400,400);controls.get().onControl("{\"state\":\"allowed\"}");Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   ImageView screen=(ImageView)field(activity,"screen");android.graphics.Rect bounds=new android.graphics.Rect();screen.getDrawingRect(bounds);root.offsetDescendantRectToMyCoords(screen,bounds);
   // Branding can move the picture below the fold. Scroll the real nested
   // viewport to its center before dispatching a user tap, never tap a footer.
   // The slim bar sits above the scrolling page; the page is the shell's ScrollView.
   android.widget.ScrollView viewport=null;for(int i=0;i<root.getChildCount();i++)if(root.getChildAt(i) instanceof android.widget.ScrollView)viewport=(android.widget.ScrollView)root.getChildAt(i);
   viewport.scrollBy(0,Math.max(0,Math.round(bounds.exactCenterY()-viewport.getHeight()/2f)));
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   screen.getDrawingRect(bounds);root.offsetDescendantRectToMyCoords(screen,bounds);
   float x=bounds.exactCenterX(),y=bounds.exactCenterY();
   assertTrue("remote tap target must be visible inside scroll viewport",y>viewport.getTop()&&y<viewport.getBottom());
   int beforeScroll=viewport.getScrollY();
   long now=android.os.SystemClock.uptimeMillis();
   for(int action:new int[]{MotionEvent.ACTION_DOWN,MotionEvent.ACTION_UP}){MotionEvent event=MotionEvent.obtain(now,now+10,action,x,y,0);root.dispatchTouchEvent(event);event.recycle();}
   deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(2);while(viewer.input.size()<1&&System.nanoTime()<deadline)Thread.sleep(1);assertEquals(1,viewer.input.size());
   for(int i=0;i<4;i++){MotionEvent event=MotionEvent.obtain(now+100,now+100+i*20,new int[]{MotionEvent.ACTION_DOWN,MotionEvent.ACTION_MOVE,MotionEvent.ACTION_MOVE,MotionEvent.ACTION_UP}[i],x,y-new int[]{0,50,150,150}[i],0);root.dispatchTouchEvent(event);event.recycle();}
   Thread.sleep(50);assertEquals("scroll must not become a remote tap",1,viewer.input.size());
   assertTrue("whole viewer must actually scroll beyond its tap position",viewport.getScrollY()>beforeScroll);
  }finally{controller.pause().stop().destroy();MnetVpnService.node=null;}
 }
 private static Object field(Object object,String name)throws Exception{java.lang.reflect.Field f=object.getClass().getDeclaredField(name);f.setAccessible(true);return f.get(object);}
 @Test public void visibleStopClosesLateUnpublishedViewerWithoutReconnect()throws Exception{
  java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  java.util.concurrent.atomic.AtomicInteger connects=new java.util.concurrent.atomic.AtomicInteger();
  mobile.SessionViewer late=new mobile.SessionViewer();
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){connects.incrementAndGet();entered.countDown();try{release.await();}catch(InterruptedException e){Thread.currentThread().interrupt();}return late;}};
  ActivityController<ViewerActivity> controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.2")).create().start().resume();
  try{
   ViewerActivity activity=controller.get();assertTrue(entered.await(2,java.util.concurrent.TimeUnit.SECONDS));
   android.widget.Button end=(android.widget.Button)field(activity,"endViewing");assertEquals(View.VISIBLE,end.getVisibility());end.performClick();
   assertTrue(activity.isFinishing());assertEquals(0,activityFrameWidth(activity));assertFalse(end.isEnabled());
   assertTrue("End cancels its pending native attempt immediately",MnetVpnService.node.lastConnect.canceled);
   release.countDown();long until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(2);
   while(!late.closed&&System.nanoTime()<until){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}
   assertTrue("late publication still executes owned cleanup",late.closed);
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(30));assertEquals(1,connects.get());
  }finally{release.countDown();controller.pause().stop().destroy();MnetVpnService.node=null;}
 }
 @Test public void visibleStopClearsFrameAndLateCallbacksCannotRevive()throws Exception{
  java.util.concurrent.atomic.AtomicReference<mobile.ViewerCallbacks> callbacks=new java.util.concurrent.atomic.AtomicReference<>();
  java.util.concurrent.atomic.AtomicReference<mobile.ControlCallbacks> controls=new java.util.concurrent.atomic.AtomicReference<>();mobile.SessionViewer viewer=new mobile.SessionViewer();
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){callbacks.set(cb);controls.set(control);return viewer;}};
  ActivityController<ViewerActivity> controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.2")).create().start().resume();
  try{
   ViewerActivity activity=controller.get();@SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate=(ViewerGate<mobile.SessionViewer>)field(activity,"viewers");
   long until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(2);while(gate.current()==null&&System.nanoTime()<until){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}assertSame(viewer,gate.current());
   frame(callbacks.get(),320,480);controls.get().onControl("{\"state\":\"allowed\"}");Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   ImageView screen=(ImageView)field(activity,"screen");assertNotNull(screen.getDrawable());android.widget.Button end=(android.widget.Button)field(activity,"endViewing");end.performClick();
   assertEquals(0,activityFrameWidth(activity));assertNull(screen.getDrawable());assertTrue(viewer.closed);assertFalse((boolean)field(activity,"controlAllowed"));
   frame(callbacks.get(),320,480);controls.get().onControl("{\"state\":\"allowed\"}");callbacks.get().onClosed();Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(30));
   assertNull(gate.current());assertNull(screen.getDrawable());assertFalse((boolean)field(activity,"controlAllowed"));assertFalse((boolean)field(activity,"retryPending"));
  }finally{controller.pause().stop().destroy();MnetVpnService.node=null;}
 }
 @Test public void chatKeepsFailedAndNewerDraftsAndGuardsPendingSend()throws Exception{
  java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  java.util.concurrent.atomic.AtomicInteger calls=new java.util.concurrent.atomic.AtomicInteger();
  mobile.SessionViewer viewer=new mobile.SessionViewer(){@Override public void sendChat(String text){int call=calls.incrementAndGet();if(call==1)throw new RuntimeException("fixture private send error");if(call==2){entered.countDown();try{release.await(5,java.util.concurrent.TimeUnit.SECONDS);}catch(InterruptedException e){Thread.currentThread().interrupt();}}}};
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){return viewer;}};
  var controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.2")).create().start().resume();
  try{
   ViewerActivity a=controller.get();@SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate=(ViewerGate<mobile.SessionViewer>)field(a,"viewers");
   long until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while(gate.current()==null && System.nanoTime()<until){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}assertSame(viewer,gate.current());
   android.widget.EditText input=(android.widget.EditText)field(a,"chatIn");android.widget.Button send=(android.widget.Button)field(a,"sendChat");android.widget.TextView feedback=(android.widget.TextView)field(a,"chatFeedback");
   input.setText("first draft");send.performClick();
   until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while((Boolean)field(a,"chatSending") && System.nanoTime()<until){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}
   assertEquals("first draft",input.getText().toString());assertTrue(feedback.getText().toString().contains("Could not confirm"));assertFalse(feedback.getText().toString().contains("private send"));
   send.performClick();assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));send.performClick();assertEquals(2,calls.get());assertFalse(send.isEnabled());input.setText("newer unsent draft");release.countDown();
   until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while((Boolean)field(a,"chatSending") && System.nanoTime()<until){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}
   assertEquals("newer unsent draft",input.getText().toString());assertTrue(feedback.getText().toString().contains("Delivery is not confirmed"));
   send.performClick();until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while((Boolean)field(a,"chatSending") && System.nanoTime()<until){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}
   assertEquals("",input.getText().toString());assertEquals(3,calls.get());
  }finally{release.countDown();controller.pause().stop().destroy();MnetVpnService.node=null;}
 }

 @Test public void lateChatCompletionCannotEraseDraftAfterViewingEnds()throws Exception{
  java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  mobile.SessionViewer viewer=new mobile.SessionViewer(){@Override public void sendChat(String text){entered.countDown();try{release.await(5,java.util.concurrent.TimeUnit.SECONDS);}catch(InterruptedException e){Thread.currentThread().interrupt();}}};
  MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks cb,mobile.ControlCallbacks control){return viewer;}};
  var controller=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.2")).create().start().resume();
  try{
   ViewerActivity a=controller.get();@SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate=(ViewerGate<mobile.SessionViewer>)field(a,"viewers");
   long until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while(gate.current()==null && System.nanoTime()<until){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}assertSame(viewer,gate.current());
   android.widget.EditText input=(android.widget.EditText)field(a,"chatIn");android.widget.Button send=(android.widget.Button)field(a,"sendChat");
   input.setText("draft at end");send.performClick();assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));
   ((android.widget.Button)field(a,"endViewing")).performClick();release.countDown();Thread.sleep(50);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals("draft at end",input.getText().toString());assertFalse(send.isEnabled());assertFalse((Boolean)field(a,"chatSending"));assertTrue(viewer.closed);assertNull(gate.current());
  }finally{release.countDown();controller.pause().stop().destroy();MnetVpnService.node=null;}
 }

}
