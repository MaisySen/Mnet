package au.fintex.mnet;
import android.content.*;import android.app.*;import org.junit.*;import org.junit.runner.RunWith;import org.robolectric.*;import org.robolectric.android.controller.ServiceController;import org.robolectric.annotation.Config;import static org.junit.Assert.*;import static org.robolectric.Shadows.shadowOf;
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={24,25,26,33,34})
public class ServiceTest{
 @Test public void captureInputNeedsInitializedFrame() throws Exception {
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  try {
   setField(controller.get(),"running",true);
   controller.get().inject("{\"kind\":\"pointer\",\"action\":\"click\",\"x\":0,\"y\":0}");
   assertEquals("no injection before capture dimensions",0,sink.injections);
  } finally {controller.destroy();MnetAccessibilityService.current=null;}
 }
 @Test public void changedDisplayGeometryCannotInjectOldFrameCoordinates() throws Exception {
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  try {
   HostSessionService service=controller.get();
   android.util.DisplayMetrics metrics=new android.util.DisplayMetrics();
   ((android.view.WindowManager)service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay().getRealMetrics(metrics);
   setField(service,"running",true);setField(service,"frameW",metrics.widthPixels);setField(service,"frameH",metrics.heightPixels);
   setField(service,"captureDisplayW",metrics.widthPixels);setField(service,"captureDisplayH",metrics.heightPixels);
   setField(service,"captureRotation",((android.view.WindowManager)service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay().getRotation());
   approveControl(service);
   service.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals(1,sink.injections);
   setField(service,"captureDisplayW",metrics.widthPixels+1);
   service.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals("old frame after display-width change",1,sink.injections);
   assertFalse("geometry loss closes local gate",HostSessionService.controlAllowed());
   mobile.Node wire=(mobile.Node)readField(service,"node");assertTrue(wire.sessionControlStatus().contains("revoked"));
   assertNull("stale geometry cannot approve another dialog",HostSessionService.openControlDecision());
   setField(service,"captureDisplayW",metrics.widthPixels);
   service.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals("geometry refusal stays latched until restart",1,sink.injections);
   setField(service,"inputGeometryInvalid",false);setField(service,"captureDisplayH",metrics.heightPixels+1);
   service.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals("old frame after display-height change",1,sink.injections);
   setField(service,"inputGeometryInvalid",false);setField(service,"captureDisplayH",metrics.heightPixels);
   setField(service,"captureRotation",-1);service.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals("old frame after rotation",1,sink.injections);
  } finally {controller.destroy();MnetAccessibilityService.current=null;}
 }
 @Test public void hostRefusesMalformedUnsupportedAndOutsidePointerInput() throws Exception {
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  try {
   HostSessionService service=controller.get();android.util.DisplayMetrics metrics=new android.util.DisplayMetrics();
   android.view.Display display=((android.view.WindowManager)service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();display.getRealMetrics(metrics);
   setField(service,"running",true);setField(service,"frameW",metrics.widthPixels);setField(service,"frameH",metrics.heightPixels);
   setField(service,"captureDisplayW",metrics.widthPixels);setField(service,"captureDisplayH",metrics.heightPixels);setField(service,"captureRotation",display.getRotation());
   approveControl(service);
   String valid="{\"kind\":\"pointer\",\"action\":\"click\"}";
   service.inject(valid);assertEquals("Go omits zero coordinates",1,sink.injections);
   for(String invalid:new String[]{null,"bad","{}",valid.replace("click","down"),valid.replace("click","up"),valid.replace("click","move"),valid.replace("pointer","key"),
    valid.replace("}",",\"x\":-1}"),valid.replace("}",",\"x\":"+metrics.widthPixels+"}"),valid.replace("}",",\"y\":"+metrics.heightPixels+"}"),
    valid.replace("}",",\"x\":0.5}"),valid.replace("}",",\"x\":\"1\"}"),valid.replace("}",",\"x\":null}")}){
    service.inject(invalid);assertEquals("invalid input forwarded: "+invalid,1,sink.injections);
   }
   service.inject(valid.replace("click","scroll"));assertEquals(2,sink.injections);
  } finally {controller.destroy();MnetAccessibilityService.current=null;}
 }
 @Test public void notificationAndPrivateReceiver(){
  android.app.Application app=RuntimeEnvironment.getApplication();
  Notification n=VpnPlatform.notification(app,"mesh","Mnet").setSmallIcon(android.R.drawable.ic_dialog_info).setContentTitle("fixture").build();assertNotNull(n);
  if(android.os.Build.VERSION.SDK_INT>=26)assertNotNull(app.getSystemService(NotificationManager.class).getNotificationChannel("mesh"));
  BroadcastReceiver r=new BroadcastReceiver(){public void onReceive(Context c,Intent i){}};
  VpnPlatform.registerPrivateReceiver(app,r,new IntentFilter("fixture"));app.unregisterReceiver(r);
 }
 // HostingActivity starts this service with startForegroundService() on API26+.
 // Android crashes the whole app ("did not then call Service.startForeground()")
 // when such a start is stopped before the service entered the foreground.
 @Test public void consentedStartWithoutNetworkKeepsForegroundPromiseBeforeStopping(){
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService s=c.get();
  MnetVpnService.node=null;
  try{
   Intent start=new Intent().putExtra("resultCode",android.app.Activity.RESULT_OK).putExtra("data",new Intent());
   assertEquals(Service.START_NOT_STICKY,s.onStartCommand(start,0,1));
   assertTrue(shadowOf(s).isStoppedBySelf());assertFalse(HostSessionService.isHosting());
   assertEquals("stopped a startForegroundService() request without startForeground()",2,shadowOf(s).getLastForegroundNotificationId());
   assertTrue("foreground notification must not outlive the refused start",shadowOf(s).isForegroundStopped());
   boolean explained=false;
   for(Intent intent:shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents()){
    String line=intent.getStringExtra(HostSessionService.EXTRA_LOG);
    if(HostSessionService.ACTION_LOG.equals(intent.getAction())&&line!=null&&line.contains("Connect Mnet to your network"))explained=true;
   }
   assertTrue("refusal must tell the user what to do",explained);
  }finally{c.destroy();}
 }
 @org.robolectric.annotation.Implements(android.media.projection.MediaProjection.class) public static class FakeProjection{
  static int stops;
  @org.robolectric.annotation.Implementation protected void stop(){stops++;}
  @org.robolectric.annotation.Implementation protected void registerCallback(android.media.projection.MediaProjection.Callback c,android.os.Handler h){}
  @org.robolectric.annotation.Implementation protected void unregisterCallback(android.media.projection.MediaProjection.Callback c){}
 }
 // Whoever's screen is being shared must be able to end it without finding the app first.
 // The session activity list is read by the person sharing. Engine data is not words.
 @Test public void chatFromAViewerIsListedAsWords() throws Exception {
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService s=c.get();
  try{
   s.onChat("{\"from\":\"office-laptop\",\"text\":\"can you open the report?\",\"ts\":1765432100}");
   String log=HostSessionService.sessionLog();
   assertTrue(log,log.contains("message from office-laptop: can you open the report?"));
   assertFalse("engine data shown as is: "+log,log.contains("{")||log.contains("\"from\""));
   s.onChat("not json");s.onChat("{\"text\":\"\"}");
   assertFalse(HostSessionService.sessionLog().contains("not json"));
  }finally{c.destroy();}
 }
 @Test @Config(shadows={FakeProjection.class}) public void hostingNotificationOpensTheHostingPageAndItsStopActionEndsSharing() throws Exception {
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService s=c.get();
  FakeProjection.stops=0;mobile.Node node=new mobile.Node();
  try{
   // A session in progress: the engine is serving this host and Android's capture is live.
   android.media.projection.MediaProjection projection=org.robolectric.shadow.api.Shadow.newInstanceOf(android.media.projection.MediaProjection.class);
   setField(s,"node",node);setField(s,"projection",projection);
   setField(s,"projectionGuard",new ProjectionGuard(projection,new android.os.Handler(android.os.Looper.getMainLooper()),()->{}));
   setField(s,"hostStarted",true);setField(s,"running",true);
   java.lang.reflect.Method foreground=HostSessionService.class.getDeclaredMethod("startFg");foreground.setAccessible(true);foreground.invoke(s);
   Notification n=shadowOf(s).getLastForegroundNotification();assertNotNull(n);
   assertNotNull("tapping the sharing notification does nothing",n.contentIntent);
   org.robolectric.shadows.ShadowPendingIntent open=shadowOf(n.contentIntent);
   assertTrue(open.isActivityIntent());assertTrue("mutable PendingIntent",open.isImmutable());
   assertEquals(HostingActivity.class.getName(),open.getSavedIntent().getComponent().getClassName());
   assertEquals(RuntimeEnvironment.getApplication().getPackageName(),open.getSavedIntent().getComponent().getPackageName());
   assertNotNull("no stop action on the sharing notification",n.actions);assertEquals(1,n.actions.length);
   assertEquals("Stop sharing",n.actions[0].title.toString());
   org.robolectric.shadows.ShadowPendingIntent stop=shadowOf(n.actions[0].actionIntent);
   assertTrue(stop.isServiceIntent());assertTrue("mutable PendingIntent",stop.isImmutable());
   assertEquals(HostSessionService.class.getName(),stop.getSavedIntent().getComponent().getClassName());
   assertTrue(HostSessionService.isHosting());
   // Deliver the action the way Android would.
   assertEquals(Service.START_NOT_STICKY,s.onStartCommand(stop.getSavedIntent(),0,2));
   assertFalse("Stop left the service hosting",HostSessionService.isHosting());
   assertEquals("Stop left the engine serving viewers",1,node.hostStops);
   assertEquals("Stop left Android's screen capture running",1,FakeProjection.stops);
   assertTrue(shadowOf(s).isForegroundStopped());assertTrue(shadowOf(s).isStoppedBySelf());
   assertFalse("a stopped host accepted a viewer",s.acceptSession("late-viewer"));
  }finally{c.destroy();}
 }
 @Test public void missingConsentNeverStartsHost(){
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService s=c.get();
  MnetVpnService.node=new mobile.Node();
  assertEquals(Service.START_NOT_STICKY,s.onStartCommand(new Intent().putExtra("resultCode",0),0,1));
  assertTrue(shadowOf(s).isStoppedBySelf());assertFalse(MnetAccessibilityService.hosting);c.destroy();MnetVpnService.node=null;
 }
 @Test public void stopCancelsActualServiceConsentWait() throws Exception {
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService s=c.get();
  java.lang.reflect.Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(s,true);
  java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
  try {
   java.util.concurrent.Future<Boolean> answer=worker.submit(()->s.acceptSession("fixture-peer"));
   long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(2);boolean asked=false;
   while(System.nanoTime()<deadline&&!asked){
    for(Intent intent:shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents()) if(HostSessionService.ACTION_ASK.equals(intent.getAction())) asked=true;
    if(!asked)Thread.sleep(1);
   }
   assertTrue("service never asked for consent",asked);
   s.onStartCommand(new Intent().setAction("stop"),0,1);
   assertFalse(answer.get(1,java.util.concurrent.TimeUnit.SECONDS));
   assertFalse(MnetAccessibilityService.hosting);
  } finally {worker.shutdownNow();c.destroy();}
 }
 private static void approveControl(HostSessionService service)throws Exception{
  setField(service,"autoAccept",true);assertTrue(service.acceptSession("fixture-peer"));
  assertFalse(HostSessionService.controlAllowed());
  requestControl(service);
  assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(),true));
 }
 static mobile.Node requestControl(HostSessionService service)throws Exception{
  mobile.Node node=new mobile.Node();node.wireSession=java.util.UUID.randomUUID().toString();node.wireRequest=java.util.UUID.randomUUID().toString();node.wireState="pending";
  setField(service,"node",node);service.onControl(node.sessionControlStatus());return node;
 }
 @Test public void viewOnlyControlRevokeAndSessionEndEnforceInput()throws Exception{
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  try{
   HostSessionService service=controller.get();android.util.DisplayMetrics metrics=new android.util.DisplayMetrics();
   android.view.Display display=((android.view.WindowManager)service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();display.getRealMetrics(metrics);
   setField(service,"running",true);setField(service,"autoAccept",true);setField(service,"frameW",metrics.widthPixels);setField(service,"frameH",metrics.heightPixels);
   setField(service,"captureDisplayW",metrics.widthPixels);setField(service,"captureDisplayH",metrics.heightPixels);setField(service,"captureRotation",display.getRotation());
   assertTrue(service.acceptSession("viewer"));requestControl(service);String first=HostSessionService.controlSession();assertNotNull(first);
   String input="{\"kind\":\"pointer\",\"action\":\"click\"}";
   service.inject(input);assertEquals(0,sink.injections);assertFalse(MnetAccessibilityService.hosting);
   assertTrue(HostSessionService.answerControl(first,true));service.inject(input);assertEquals(1,sink.injections);
   assertFalse(HostSessionService.answerControl(first,false));
   assertNotNull(HostSessionService.openControlDecision());
   assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(),false));service.inject(input);assertEquals(1,sink.injections);
   assertTrue(service.acceptSession("next"));assertNotEquals(first,HostSessionService.controlSession());
   assertFalse(HostSessionService.answerControl(first,true));service.inject(input);assertEquals(1,sink.injections);
   requestControl(service);String next=HostSessionService.controlSession();assertTrue(HostSessionService.answerControl(next,true));
   service.onSessionEnd();assertFalse(HostSessionService.answerControl(next,true));service.inject(input);assertEquals(1,sink.injections);
   assertNull(HostSessionService.controlSession());assertFalse(MnetAccessibilityService.hosting);
  }finally{controller.destroy();MnetAccessibilityService.current=null;}
 }
 private static void setField(HostSessionService service,String field,Object value) throws Exception {
  java.lang.reflect.Field f=HostSessionService.class.getDeclaredField(field);f.setAccessible(true);f.set(service,value);
 }
 private static String awaitRequest(int earlier) throws Exception {
  long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(10);
  while(System.nanoTime()<deadline){
   java.util.List<Intent> events=shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents();
   for(int i=earlier;i<events.size();i++)if(HostSessionService.ACTION_ASK.equals(events.get(i).getAction()))return events.get(i).getStringExtra(HostSessionService.EXTRA_REQUEST);
   Thread.sleep(1);
  }
  throw new AssertionError("consent request not broadcast");
 }
 @Test public void exactServiceConsentCannotReuseOldDialog() throws Exception {
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService service=c.get();
  setField(service,"running",true);
  java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
  try {
   int before=shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents().size();
   java.util.concurrent.Future<Boolean> first=worker.submit(()->service.acceptSession("first"));
   String firstId=awaitRequest(before);assertTrue(HostSessionService.consentPending(firstId));
   HostSessionService.answerSession(firstId,false);assertFalse(first.get(1,java.util.concurrent.TimeUnit.SECONDS));
   before=shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents().size();
   java.util.concurrent.Future<Boolean> second=worker.submit(()->service.acceptSession("second"));
   String secondId=awaitRequest(before);assertNotEquals(firstId,secondId);
   HostSessionService.answerSession(firstId,true);assertTrue(HostSessionService.consentPending(secondId));assertFalse(second.isDone());
   HostSessionService.answerSession(secondId,true);assertTrue(second.get(1,java.util.concurrent.TimeUnit.SECONDS));
  }finally{worker.shutdownNow();c.destroy();}
 }
 private static Notification requestNotification(){return shadowOf(RuntimeEnvironment.getApplication().getSystemService(NotificationManager.class)).getNotification(3);}
 private interface Ending{void end(HostSessionService service,String requestId)throws Exception;}
 // The host shares from another app, so the hosting page is usually not in front when someone asks to view.
 @Test public void viewingRequestRaisesANotificationThatOnlyOpensTheHostingPage() throws Exception {
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService service=c.get();
  setField(service,"running",true);HostSessionService.pageInFront(false);
  java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
  try{
   assertNull(requestNotification());
   int before=shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents().size();
   java.util.concurrent.Future<Boolean> answer=worker.submit(()->service.acceptSession("fixture-peer"));
   String id=awaitRequest(before);
   Notification n=requestNotification();assertNotNull("a viewing request arrived unnoticed",n);
   assertTrue(String.valueOf(n.extras.getCharSequence(Notification.EXTRA_TEXT)).contains("fixture-peer"));
   assertTrue("the request notification must be able to appear over the shared app",
    android.os.Build.VERSION.SDK_INT>=26
     ?RuntimeEnvironment.getApplication().getSystemService(NotificationManager.class).getNotificationChannel(n.getChannelId()).getImportance()>=NotificationManager.IMPORTANCE_HIGH
     :n.priority>=Notification.PRIORITY_HIGH);
   assertNotNull(n.contentIntent);org.robolectric.shadows.ShadowPendingIntent open=shadowOf(n.contentIntent);
   assertTrue(open.isActivityIntent());assertTrue(open.isImmutable());
   assertEquals(HostingActivity.class.getName(),open.getSavedIntent().getComponent().getClassName());
   // The decision is made on the hosting page, where declining is the default. Nothing here can approve.
   assertTrue("a notification button could answer the request",n.actions==null||n.actions.length==0);
   assertNull(n.deleteIntent);assertNull(n.fullScreenIntent);
   assertTrue(HostSessionService.consentPending(id));assertFalse(answer.isDone());
   HostSessionService.answerSession(id,false);assertFalse(answer.get(10,java.util.concurrent.TimeUnit.SECONDS));
   assertNull("an answered request left its notification up",requestNotification());
  }finally{worker.shutdownNow();c.destroy();}
 }
 @Test public void viewingRequestNotificationEndsWithTheRequest() throws Exception {
  Ending allowed=(service,id)->HostSessionService.answerSession(id,true);
  Ending hostStopped=(service,id)->service.onStartCommand(new Intent().setAction("stop"),0,9);
  // No answer at all: the wait itself runs out.
  Ending timedOut=(service,id)->{};
  for(Ending ending:new Ending[]{allowed,hostStopped,timedOut}){
   ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService service=c.get();
   setField(service,"running",true);HostSessionService.pageInFront(false);
   HostSessionService.consentWaitMillis=ending==timedOut?50:60000;
   java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
   try{
    int before=shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents().size();
    java.util.concurrent.Future<Boolean> answer=worker.submit(()->service.acceptSession("fixture-peer"));
    String id=awaitRequest(before);
    if(ending!=timedOut)assertNotNull(requestNotification());
    ending.end(service,id);
    assertEquals(ending==allowed,answer.get(10,java.util.concurrent.TimeUnit.SECONDS));
    assertNull("a finished request left its notification up",requestNotification());
   }finally{HostSessionService.consentWaitMillis=60000;worker.shutdownNow();c.destroy();}
  }
 }
 @Test public void noRequestNotificationWhileTheHostingPageIsInFrontUntilItIsLeft() throws Exception {
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService service=c.get();
  setField(service,"running",true);HostSessionService.pageInFront(true);
  java.util.concurrent.ExecutorService worker=java.util.concurrent.Executors.newSingleThreadExecutor();
  try{
   int before=shadowOf(RuntimeEnvironment.getApplication()).getBroadcastIntents().size();
   java.util.concurrent.Future<Boolean> answer=worker.submit(()->service.acceptSession("fixture-peer"));
   String id=awaitRequest(before);
   assertNull("the page's own dialog is already asking",requestNotification());
   // Leaving the page with the request unanswered must not hide it.
   HostSessionService.pageInFront(false);assertNotNull(requestNotification());
   HostSessionService.answerSession(id,false);assertFalse(answer.get(10,java.util.concurrent.TimeUnit.SECONDS));
   assertNull(requestNotification());
   // Nothing is pending any more: leaving the page again raises nothing.
   HostSessionService.pageInFront(true);HostSessionService.pageInFront(false);assertNull(requestNotification());
  }finally{HostSessionService.pageInFront(false);worker.shutdownNow();c.destroy();}
 }
 @Test public void autoAcceptedViewingRaisesNoRequestNotification() throws Exception {
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();
  try{
   setField(c.get(),"running",true);setField(c.get(),"autoAccept",true);HostSessionService.pageInFront(false);
   assertTrue(c.get().acceptSession("auto"));assertNull(requestNotification());
  }finally{c.destroy();}
 }
 @Test public void autoAcceptIsInstanceLocalAndStopClearsIt() throws Exception {
  ServiceController<HostSessionService> old=Robolectric.buildService(HostSessionService.class).create();
  ServiceController<HostSessionService> fresh=Robolectric.buildService(HostSessionService.class).create();
  try {
   setField(old.get(),"running",true);setField(old.get(),"autoAccept",true);
   assertTrue(old.get().acceptSession("auto"));
   java.lang.reflect.Field option=HostSessionService.class.getDeclaredField("autoAccept");option.setAccessible(true);
   assertFalse(option.getBoolean(fresh.get()));
   old.get().onStartCommand(new Intent().setAction("stop"),0,1);
   assertFalse(option.getBoolean(old.get()));assertFalse(old.get().acceptSession("stopped"));
  }finally{old.destroy();fresh.destroy();}
 }
 @Test public void captureEncoderAcceptsPaddedAndExactRows() {
  for(int padding:new int[]{0,8}){
   int width=16,height=8,stride=width*4+padding;
   java.nio.ByteBuffer pixels=java.nio.ByteBuffer.allocate(stride*height);
   while(pixels.hasRemaining())pixels.put((byte)0x7f);pixels.rewind();
   byte[] encoded=CaptureEncoder.jpeg(pixels,width,height,4,stride);
   assertTrue(encoded.length>0);
   android.graphics.Bitmap decoded=android.graphics.BitmapFactory.decodeByteArray(encoded,0,encoded.length);
   assertNotNull(decoded);assertEquals(width,decoded.getWidth());assertEquals(height,decoded.getHeight());decoded.recycle();
  }
 }
 @Test public void captureLastRowNeedsNoTrailingPadding() {
  int width=16,height=8,stride=72;
  java.nio.ByteBuffer pixels=java.nio.ByteBuffer.allocateDirect(stride*(height-1)+width*4);
  while(pixels.hasRemaining())pixels.put((byte)0x7f);pixels.rewind();
  int position=pixels.position(),limit=pixels.limit();
  byte[] encoded=CaptureEncoder.jpeg(pixels,width,height,4,stride);
  assertTrue(encoded.length>0);assertEquals(position,pixels.position());assertEquals(limit,pixels.limit());
  java.nio.ByteBuffer offset=java.nio.ByteBuffer.allocateDirect(7+stride*(height-1)+width*4);
  offset.position(7);
  assertTrue(CaptureEncoder.jpeg(offset,width,height,4,stride).length>0);assertEquals(7,offset.position());
 }
 @Test public void captureEncoderRefusesInvalidLayouts() {
  for(int[] layout:new int[][]{{0,8,4,64},{16,8,2,64},{16,8,4,60},{16,8,4,65}}){
   try{CaptureEncoder.jpeg(java.nio.ByteBuffer.allocate(1024),layout[0],layout[1],layout[2],layout[3]);fail("invalid layout accepted");}catch(IllegalArgumentException expected){}
  }
  try{CaptureEncoder.jpeg(java.nio.ByteBuffer.allocate(4),16,8,4,64);fail("short frame accepted");}catch(RuntimeException expected){}
 }
 @Test public void stopAndProcessRestartStayNonSticky(){
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService s=c.get();
  assertEquals(Service.START_NOT_STICKY,s.onStartCommand(null,0,1));
  assertEquals(Service.START_NOT_STICKY,s.onStartCommand(new Intent().setAction("stop"),0,2));
  assertTrue(shadowOf(s).isStoppedBySelf());assertFalse(s.acceptSession("unapproved"));c.destroy();
 }
 private static Object readField(Object o,String name)throws Exception{java.lang.reflect.Field f=o.getClass().getDeclaredField(name);f.setAccessible(true);return f.get(o);}
}
