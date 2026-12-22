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
   settle();mobile.Node wire=(mobile.Node)readField(service,"node");assertTrue(wire.sessionControlStatus().contains("revoked"));
   assertNull("stale geometry cannot approve another dialog",openDecision());
   setField(service,"captureDisplayW",metrics.widthPixels);
   service.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals("geometry refusal stays latched until restart",1,sink.injections);
   setField(service,"inputGeometryInvalid",false);setField(service,"captureDisplayH",metrics.heightPixels+1);
   service.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals("old frame after display-height change",1,sink.injections);
   setField(service,"inputGeometryInvalid",false);setField(service,"captureDisplayH",metrics.heightPixels);
   setField(service,"captureRotation",-1);service.inject("{\"kind\":\"pointer\",\"action\":\"click\"}");assertEquals("old frame after rotation",1,sink.injections);
  } finally {controller.destroy();MnetAccessibilityService.current=null;}
 }
 // A testing tool that reads the screen makes Android stop every accessibility service for a
 // moment while Mnet's stays switched on. A tap in that moment is dropped and control goes on.
 // Once Mnet is switched off, the next tap ends control and the viewer is told why.
 @Test public void aTapWhileAndroidHasTheServiceStoppedIsDroppedAndControlGoesOn() throws Exception {
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  try {
   HostSessionService service=controller.get();android.util.DisplayMetrics metrics=new android.util.DisplayMetrics();
   android.view.Display display=((android.view.WindowManager)service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();display.getRealMetrics(metrics);
   setField(service,"running",true);setField(service,"frameW",metrics.widthPixels);setField(service,"frameH",metrics.heightPixels);
   setField(service,"captureDisplayW",metrics.widthPixels);setField(service,"captureDisplayH",metrics.heightPixels);setField(service,"captureRotation",display.getRotation());
   approveControl(service);
   String tap="{\"kind\":\"pointer\",\"action\":\"click\"}";
   MnetAccessibilityService.current=null;MnetAccessibilityService.on=true;
   service.inject(tap);settle();
   assertTrue("a tap while Android had the service stopped ended control",HostSessionService.controlAllowed());
   mobile.Node wire=(mobile.Node)readField(service,"node");assertTrue(wire.sessionControlStatus(),wire.sessionControlStatus().contains("allowed"));
   MnetAccessibilityService.current=sink;service.inject(tap);assertEquals("control did not resume when the service was back",1,sink.injections);
   MnetAccessibilityService.current=null;MnetAccessibilityService.on=false;
   service.inject(tap);settle();
   assertFalse("control went on after Mnet was switched off",HostSessionService.controlAllowed());
   assertTrue(wire.sessionControlStatus(),wire.sessionControlStatus().contains("revoked"));assertEquals("host-setting",wire.wireReason);
  } finally {controller.destroy();MnetAccessibilityService.current=null;MnetAccessibilityService.on=true;}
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
   for(String invalid:new String[]{null,"bad","{}",valid.replace("click","drag"),valid.replace("click",""),valid.replace("pointer","key"),valid.replace("pointer","nav"),valid.replace("pointer","mouse"),
    valid.replace("}",",\"x\":-1}"),valid.replace("}",",\"x\":"+metrics.widthPixels+"}"),valid.replace("}",",\"y\":"+metrics.heightPixels+"}"),
    valid.replace("}",",\"x\":0.5}"),valid.replace("}",",\"x\":\"1\"}"),valid.replace("}",",\"x\":null}"),valid.replace("}",",\"id\":-1}"),valid.replace("}",",\"id\":0.5}"),
    valid.replace("}",",\"fw\":100}"),valid.replace("}",",\"fw\":-1,\"fh\":-1}"),valid.replace("}",",\"fw\":\"1\",\"fh\":1}")}){
    service.inject(invalid);assertEquals("invalid input forwarded: "+invalid,1,sink.injections);
   }
   service.inject(valid.replace("click","scroll"));assertEquals(2,sink.injections);
  } finally {controller.destroy();MnetAccessibilityService.current=null;}
 }
 // A live finger: down, move and up go on with their id. A move or up past the picture's edge (a
 // finger dragged off it) stays on the edge, and one that cannot be read lets the finger go, so a
 // finger is never left down by a check.
 @Test public void liveTouchIsCheckedAndNeverLeftDown() throws Exception {
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  try {
   HostSessionService service=controller.get();android.util.DisplayMetrics metrics=new android.util.DisplayMetrics();
   android.view.Display display=((android.view.WindowManager)service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();display.getRealMetrics(metrics);
   int w=metrics.widthPixels,h=metrics.heightPixels;
   setField(service,"running",true);setField(service,"frameW",w);setField(service,"frameH",h);
   setField(service,"captureDisplayW",w);setField(service,"captureDisplayH",h);setField(service,"captureRotation",display.getRotation());
   String down="{\"kind\":\"pointer\",\"action\":\"down\",\"id\":2,\"x\":10,\"y\":20}";
   service.inject(down);assertEquals("input before control was allowed",0,sink.injections);
   approveControl(service);
   service.inject(down);assertEquals(1,sink.injections);
   org.json.JSONObject sent=new org.json.JSONObject(sink.lastJson);
   assertEquals("down",sent.getString("action"));assertEquals(2,sent.getInt("id"));assertEquals(10,sent.getDouble("x")*sink.lastScale,0.5);assertEquals(20,sent.getDouble("y")*sink.lastScale,0.5);
   service.inject("{\"kind\":\"pointer\",\"action\":\"down\",\"x\":-1}");assertEquals("a down outside the picture",1,sink.injections);
   service.inject("{\"kind\":\"pointer\",\"action\":\"move\",\"id\":2,\"x\":"+(w+50)+",\"y\":-7}");assertEquals(2,sink.injections);
   sent=new org.json.JSONObject(sink.lastJson);assertEquals("move",sent.getString("action"));
   assertEquals(w-1,sent.getDouble("x")*sink.lastScale,1.0);assertEquals(0,sent.getDouble("y"),0.0);
   service.inject("{\"kind\":\"pointer\",\"action\":\"up\",\"id\":2,\"x\":3,\"y\":"+(h+1)+"}");assertEquals(3,sink.injections);
   sent=new org.json.JSONObject(sink.lastJson);assertEquals("up",sent.getString("action"));assertEquals(h-1,sent.getDouble("y")*sink.lastScale,1.0);
   for(String unreadable:new String[]{"{\"kind\":\"pointer\",\"action\":\"move\",\"id\":5,\"x\":0.5}","{\"kind\":\"pointer\",\"action\":\"up\",\"id\":5,\"y\":\"1\"}"}){
    int before=sink.injections;service.inject(unreadable);assertEquals(unreadable,before+1,sink.injections);
    sent=new org.json.JSONObject(sink.lastJson);
    assertEquals("an unreadable move must let its finger go","cancel",sent.getString("action"));assertEquals(5,sent.getInt("id"));
   }
  } finally {controller.destroy();MnetAccessibilityService.current=null;}
 }
 // Go lets go of every finger a viewer holds when control ends (session.InputEvent cancel). The
 // cancel comes after this phone has ended control itself, and must still reach the finger: it only
 // ends input. Nothing else does then.
 @Test public void aFingerIsLetGoAfterControlEnded() throws Exception {
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  try {
   HostSessionService service=controller.get();android.util.DisplayMetrics metrics=new android.util.DisplayMetrics();
   android.view.Display display=((android.view.WindowManager)service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();display.getRealMetrics(metrics);
   setField(service,"running",true);setField(service,"frameW",metrics.widthPixels);setField(service,"frameH",metrics.heightPixels);
   setField(service,"captureDisplayW",metrics.widthPixels);setField(service,"captureDisplayH",metrics.heightPixels);setField(service,"captureRotation",display.getRotation());
   approveControl(service);
   service.inject("{\"kind\":\"pointer\",\"action\":\"down\",\"id\":3,\"x\":10,\"y\":10,\"fw\":100,\"fh\":200}");assertEquals(1,sink.injections);
   HostSessionService.controlUnavailable();settle();
   assertFalse(HostSessionService.controlAllowed());assertFalse(MnetAccessibilityService.hosting);
   service.inject("{\"kind\":\"pointer\",\"action\":\"move\",\"id\":3,\"x\":20,\"y\":20}");assertEquals("a move after control ended",1,sink.injections);
   // As Go sends it: the held down, as a cancel, with its old picture size.
   service.inject("{\"kind\":\"pointer\",\"action\":\"cancel\",\"id\":3,\"x\":10,\"y\":10,\"fw\":100,\"fh\":200}");
   assertEquals("the finger was left down",2,sink.injections);
   org.json.JSONObject sent=new org.json.JSONObject(sink.lastJson);assertEquals("cancel",sent.getString("action"));assertEquals(3,sent.getInt("id"));
   service.inject("{\"kind\":\"pointer\",\"action\":\"cancel\"}");assertEquals("id 0 is absent in Go's JSON",3,sink.injections);
   assertEquals(0,new org.json.JSONObject(sink.lastJson).getInt("id"));
   service.inject("{\"kind\":\"pointer\",\"action\":\"cancel\",\"id\":\"3\"}");assertEquals(3,sink.injections);
   service.inject("{\"kind\":\"nav\",\"key\":\"home\"}");service.inject("{\"kind\":\"key\",\"text\":\"hi\"}");
   assertEquals("Back, Home, Recents, Notifications or typing after control ended",0,sink.navigations+sink.typed);
  } finally {controller.destroy();MnetAccessibilityService.current=null;}
 }
 // Back, Home, Recents and Notifications go to Android's own actions; typing goes from Android 13
 // on, and is never sent to an older phone. Each only while control is allowed.
 @Test public void navigationAndTypingWhileControlIsAllowed() throws Exception {
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService sink=new MnetAccessibilityService();MnetAccessibilityService.current=sink;
  try {
   HostSessionService service=controller.get();android.util.DisplayMetrics metrics=new android.util.DisplayMetrics();
   android.view.Display display=((android.view.WindowManager)service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();display.getRealMetrics(metrics);
   setField(service,"running",true);setField(service,"frameW",metrics.widthPixels);setField(service,"frameH",metrics.heightPixels);
   setField(service,"captureDisplayW",metrics.widthPixels);setField(service,"captureDisplayH",metrics.heightPixels);setField(service,"captureRotation",display.getRotation());
   service.inject("{\"kind\":\"nav\",\"key\":\"back\"}");assertEquals("Back before control was allowed",0,sink.navigations);
   approveControl(service);
   for(String key:new String[]{"back","home","recents","notifications"}){service.inject("{\"kind\":\"nav\",\"key\":\""+key+"\"}");assertEquals(key,sink.lastKey);}
   assertEquals(4,sink.navigations);
   for(String wrong:new String[]{"{\"kind\":\"nav\"}","{\"kind\":\"nav\",\"key\":\"power\"}","{\"kind\":\"nav\",\"key\":1}","{\"kind\":\"nav\",\"text\":\"back\"}"}){
    service.inject(wrong);assertEquals(wrong,4,sink.navigations);
   }
   boolean typing=android.os.Build.VERSION.SDK_INT>=33;
   service.inject("{\"kind\":\"key\",\"text\":\"h\u00e9llo\"}");
   assertEquals(typing?1:0,sink.typed);if(typing){assertEquals("h\u00e9llo",sink.lastText);assertNull(sink.lastKey);}
   service.inject("{\"kind\":\"key\",\"key\":\"enter\"}");service.inject("{\"kind\":\"key\",\"key\":\"backspace\"}");
   assertEquals(typing?3:0,sink.typed);if(typing){assertEquals("backspace",sink.lastKey);assertNull(sink.lastText);}
   StringBuilder tooLong=new StringBuilder();for(int i=0;i<=RemoteKeys.MAX_TEXT;i++)tooLong.append('a');
   for(String wrong:new String[]{"{\"kind\":\"key\"}","{\"kind\":\"key\",\"text\":\"\"}","{\"kind\":\"key\",\"key\":\"tab\"}","{\"kind\":\"key\",\"text\":5}",
     "{\"kind\":\"key\",\"text\":\"a\",\"key\":\"enter\"}","{\"kind\":\"key\",\"text\":\""+tooLong+"\"}"}){
    service.inject(wrong);assertEquals(wrong,typing?3:0,sink.typed);
   }
   assertEquals("typing or Back reached the screen as a gesture",0,sink.injections);
  } finally {controller.destroy();MnetAccessibilityService.current=null;}
 }
 // What the phone takes can change between the engine's word of a request and this phone reading
 // the request back (RefreshControlInputs moves the revision on). The request is still the one to
 // ask about: it is matched by its session and request, and what the engine says of it now is used.
 @Test public void aRequestStillOpensItsQuestionWhenTheRevisionMovedOn()throws Exception{
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  try{
   HostSessionService service=controller.get();Engine engine=new Engine();
   setField(service,"running",true);setField(service,"autoAccept",true);setField(service,"hostStarted",true);
   assertTrue(service.acceptSession("viewer"));setField(service,"node",engine);
   engine.wireRequest=java.util.UUID.randomUUID().toString();engine.wireState="pending";engine.wireRevision++;
   String told=engine.sessionControlStatus();
   engine.wireRevision++;
   Thread report=new Thread(()->service.onControl(told),"fake-engine");report.start();report.join(5000);settle();
   assertTrue("the request was dropped for a revision that moved on",HostSessionService.controlAsked());
   // A status about a request that is no longer the one held is still dropped.
   String old=engine.sessionControlStatus();
   engine.wireRequest=java.util.UUID.randomUUID().toString();engine.wireState="declined";engine.wireRevision++;
   Thread late=new Thread(()->service.onControl(old),"fake-engine");late.start();late.join(5000);settle();
   assertTrue(HostSessionService.controlAsked());
  }finally{controller.destroy();}
 }
 // What this phone tells a viewer it takes (Task 4): touch and Back, Home, Recents and
 // Notifications while Mnet's Accessibility service is connected; typing too from Android 13, with its input method there.
 @Test public void nothingAdvertisedWithoutService(){
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  try{MnetAccessibilityService.current=null;assertEquals("",controller.get().controlInputs());}
  finally{controller.destroy();}
 }
 @Test public void touchAndNavAdvertisedWithService(){
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  try{
   MnetAccessibilityService.current=new MnetAccessibilityService();
   assertTrue(controller.get().controlInputs(),controller.get().controlInputs().startsWith("touch,nav"));
   MnetAccessibilityService.typing=false;assertEquals("touch,nav",controller.get().controlInputs());
  }finally{controller.destroy();MnetAccessibilityService.current=null;MnetAccessibilityService.typing=true;}
 }
 @Test public void textNotAdvertisedBelow33(){
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  try{
   MnetAccessibilityService.current=new MnetAccessibilityService();
   assertEquals(android.os.Build.VERSION.SDK_INT>=33?"touch,nav,text":"touch,nav",controller.get().controlInputs());
  }finally{controller.destroy();MnetAccessibilityService.current=null;}
 }
 // Mnet's Accessibility service connecting or going changes what this phone takes: the engine is
 // asked to tell the viewer, on its worker, never on the main thread. Without sharing, nothing.
 @Test public void aChangeInWhatThePhoneTakesReachesTheEngine()throws Exception{
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  try{
   HostSessionService service=controller.get();Engine engine=new Engine();setField(service,"node",engine);
   HostSessionService.inputsChanged();settle();assertEquals("asked while not sharing",0,engine.count("inputs"));
   setField(service,"running",true);
   HostSessionService.inputsChanged();settle();
   assertEquals(1,engine.count("inputs"));assertEquals("engine called on the main thread",java.util.Collections.emptyList(),engine.onMain);
  }finally{controller.destroy();}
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
  @org.robolectric.annotation.Implementation protected android.hardware.display.VirtualDisplay createVirtualDisplay(String name,int width,int height,int dpi,int flags,android.view.Surface surface,android.hardware.display.VirtualDisplay.Callback callback,android.os.Handler handler){return org.robolectric.shadow.api.Shadow.newInstanceOf(android.hardware.display.VirtualDisplay.class);}
 }
 @org.robolectric.annotation.Implements(android.media.projection.MediaProjectionManager.class) public static class FakeConsent{
  @org.robolectric.annotation.Implementation protected android.media.projection.MediaProjection getMediaProjection(int resultCode,Intent data){return org.robolectric.shadow.api.Shadow.newInstanceOf(android.media.projection.MediaProjection.class);}
 }
 @org.robolectric.annotation.Implements(android.hardware.display.VirtualDisplay.class) public static class FakeDisplay{
  @org.robolectric.annotation.Implementation protected void release(){}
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
   assertEquals("Stop",n.actions[0].title.toString());
   org.robolectric.shadows.ShadowPendingIntent stop=shadowOf(n.actions[0].actionIntent);
   assertTrue(stop.isServiceIntent());assertTrue("mutable PendingIntent",stop.isImmutable());
   assertEquals(HostSessionService.class.getName(),stop.getSavedIntent().getComponent().getClassName());
   assertTrue(HostSessionService.isHosting());
   // Deliver the action the way Android would.
   assertEquals(Service.START_NOT_STICKY,s.onStartCommand(stop.getSavedIntent(),0,2));
   assertFalse("Stop left the service hosting",HostSessionService.isHosting());
   settle();assertEquals("Stop left the engine serving viewers",1,node.hostStops);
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
 static void approveControl(HostSessionService service)throws Exception{
  setField(service,"autoAccept",true);assertTrue(service.acceptSession("fixture-peer"));
  assertFalse(HostSessionService.controlAllowed());
  requestControl(service);
  assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(),true));settle();
 }
 private static void idleMain(){shadowOf(android.os.Looper.getMainLooper()).idle();}
 // Engine work for control and stopping is queued on the hosting worker. Waits for what is queued, then lets the page hear the result.
 static void settle()throws Exception{
  java.lang.reflect.Method engine=HostSessionService.class.getDeclaredMethod("engine",Runnable.class);engine.setAccessible(true);
  // An answer from the worker can make the page ask it again (a decision that arrives on a page that is gone), so go round more than once.
  for(int round=0;round<3;round++){
   idleMain();
   java.util.concurrent.CountDownLatch done=new java.util.concurrent.CountDownLatch(1);engine.invoke(null,(Runnable)done::countDown);
   assertTrue("the hosting worker is stuck",done.await(10,java.util.concurrent.TimeUnit.SECONDS));
  }
  idleMain();
 }
 // What the hosting page gets when the person asks to review control.
 static SessionControl.Decision openDecision()throws Exception{
  java.util.concurrent.atomic.AtomicReference<SessionControl.Decision> opened=new java.util.concurrent.atomic.AtomicReference<>();boolean[] answered={false};
  HostSessionService.openControlDecision(decision->{opened.set(decision);answered[0]=true;});settle();
  assertTrue("the review was never answered",answered[0]);return opened.get();
 }
 // The engine fake, recording each call and whether it came on the main thread. One call can be held, to act while the engine is busy.
 static final class Engine extends mobile.Node{
  final java.util.List<String> calls=new java.util.concurrent.CopyOnWriteArrayList<>(),onMain=new java.util.concurrent.CopyOnWriteArrayList<>();
  volatile String held;volatile boolean gaveUp;final java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  Engine(){wireSession=java.util.UUID.randomUUID().toString();}
  private void note(String call){
   calls.add(call);if(Thread.currentThread()==android.os.Looper.getMainLooper().getThread())onMain.add(call);
   if(call.equals(held)){entered.countDown();try{if(!release.await(3,java.util.concurrent.TimeUnit.SECONDS))gaveUp=true;}catch(InterruptedException stopped){Thread.currentThread().interrupt();}}
  }
  // True while the held call is still inside the engine: whoever asked for it did not wait for it.
  boolean busy()throws Exception{return entered.await(5,java.util.concurrent.TimeUnit.SECONDS)&&release.getCount()==1&&!gaveUp;}
  // Lets the held call finish. False if something had waited until the fake gave up holding it.
  boolean finish(){boolean held=!gaveUp;release.countDown();return held;}
  @Override public String sessionControlStatus(){note("status");return super.sessionControlStatus();}
  @Override public void decideSessionControl(String session,String request,boolean allow){note(allow?"allow":"decline");super.decideSessionControl(session,request,allow);}
  @Override public void pauseSessionControl(String session,String request){note("pause");super.pauseSessionControl(session,request);}
  @Override public void revokeSessionControl(String session,String request){note("revoke");super.revokeSessionControl(session,request);}
  @Override public void refuseSessionControlForSetting(String session,String request){note("refuse");super.refuseSessionControlForSetting(session,request);}
  @Override public void stopSessionHost(){note("stop");super.stopSessionHost();}
  @Override public void refreshControlInputs(){note("inputs");super.refreshControlInputs();}
  @Override public void startSessionHostWithControl(mobile.HostCallbacks host,mobile.ControlCallbacks control){note("start");}
  int count(String call){int n=0;for(String made:calls)if(made.equals(call))n++;return n;}
 }
 // A request for control as the engine reports it: on a thread of its own, never the main one.
 static void requestControl(HostSessionService service,Engine engine)throws Exception{
  engine.wireRequest=java.util.UUID.randomUUID().toString();engine.wireState="pending";engine.wireRevision++;
  setField(service,"node",engine);
  Thread report=new Thread(()->service.onControl(engine.sessionControlStatus()),"fake-engine");report.start();report.join(5000);assertFalse(report.isAlive());
 }
 static HostSessionService hostingWith(ServiceController<HostSessionService> controller,Engine engine)throws Exception{
  HostSessionService service=controller.get();setField(service,"running",true);setField(service,"autoAccept",true);setField(service,"hostStarted",true);
  assertTrue(service.acceptSession("viewer"));requestControl(service,engine);return service;
 }
 @Test public void anAllowIsTakenBackWhenControlStoppedBeingPossibleWhileTheEngineWorked()throws Exception{
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService.current=new MnetAccessibilityService();Engine engine=new Engine();
  try{
   hostingWith(controller,engine);engine.held="allow";
   assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(),true));
   assertTrue("the answer waited for the engine",engine.busy());
   assertFalse("control was on before the engine had taken the answer",HostSessionService.controlAllowed());
   // Android takes Accessibility away while the engine is still working on the answer.
   MnetAccessibilityService.current=null;HostSessionService.accessibilityLost();
   assertTrue("something waited for the engine",engine.finish());settle();
   assertFalse("a late allow turned control back on",HostSessionService.controlAllowed());assertFalse(MnetAccessibilityService.hosting);
   assertEquals("the viewer was left believing it has control","revoked",engine.wireState);
   assertEquals("the viewer was not told the setting is off","host-setting",engine.wireReason);
   assertEquals("engine calls on the main thread",java.util.Collections.emptyList(),engine.onMain);
  }finally{engine.release.countDown();controller.destroy();MnetAccessibilityService.current=null;}
 }
 @Test public void anAllowForARequestTheViewerHasReplacedIsNotApplied()throws Exception{
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService.current=new MnetAccessibilityService();Engine engine=new Engine();
  try{
   HostSessionService service=hostingWith(controller,engine);engine.held="allow";
   assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(),true));
   assertTrue("the answer waited for the engine",engine.busy());
   // The viewer cancels and asks again: what the person answered is no longer what is being asked.
   requestControl(service,engine);String newer=engine.wireRequest;
   assertTrue("something waited for the engine",engine.finish());settle();
   assertFalse("an answer to an older request turned control on",HostSessionService.controlAllowed());assertFalse(MnetAccessibilityService.hosting);
   assertEquals("the newer request was answered by the old decision","pending",engine.wireState);assertEquals(newer,engine.wireRequest);
   // The newer request is still there to be decided on its own.
   assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(),true));settle();
   assertTrue(HostSessionService.controlAllowed());assertEquals("allowed",engine.wireState);
   assertEquals("engine calls on the main thread",java.util.Collections.emptyList(),engine.onMain);
  }finally{engine.release.countDown();controller.destroy();MnetAccessibilityService.current=null;}
 }
 @Test public void aDeclineAndTheStopStillReachTheEngineInOrderWhenTheServiceGoesAway()throws Exception{
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetAccessibilityService.current=new MnetAccessibilityService();Engine engine=new Engine();boolean destroyed=false;
  try{
   hostingWith(controller,engine);engine.held="decline";
   assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(),false));
   assertTrue("the answer waited for the engine",engine.busy());
   // The service is destroyed while the engine is still busy with the decline.
   destroyed=true;controller.destroy();
   assertFalse(HostSessionService.isHosting());assertEquals("destroying the service waited for the engine",1,engine.release.getCount());
   assertTrue("something waited for the engine",engine.finish());settle();
   assertEquals("the decline was lost","declined",engine.wireState);assertEquals("the stop was lost",1,engine.hostStops);
   assertTrue("the stop overtook the decline",engine.calls.indexOf("decline")<engine.calls.indexOf("stop"));
   assertEquals("engine calls on the main thread",java.util.Collections.emptyList(),engine.onMain);
  }finally{engine.release.countDown();if(!destroyed)controller.destroy();MnetAccessibilityService.current=null;}
 }
 private static Intent consented(){return new Intent().putExtra("resultCode",Activity.RESULT_OK).putExtra("data",new Intent());}
 // The engine serves one host at a time and refuses a second, so the order of stop and start is the order they were asked in.
 @Test @Config(shadows={FakeConsent.class,FakeProjection.class,FakeDisplay.class}) public void aNewHostStartsInTheEngineOnlyAfterTheOldOneHasStoppedThere()throws Exception{
  Engine engine=new Engine();
  ServiceController<HostSessionService> old=Robolectric.buildService(HostSessionService.class).create();
  ServiceController<HostSessionService> fresh=Robolectric.buildService(HostSessionService.class).create();
  MnetVpnService.node=engine;
  try{
   setField(old.get(),"node",engine);setField(old.get(),"running",true);setField(old.get(),"hostStarted",true);
   engine.held="stop";old.get().onStartCommand(new Intent().setAction("stop"),0,1);
   assertTrue("the stop never reached the engine",engine.busy());
   assertEquals(Service.START_NOT_STICKY,fresh.get().onStartCommand(consented(),0,1));
   assertTrue(HostSessionService.isHosting());
   // Time for a start that does not wait its turn to show itself.
   Thread.sleep(200);assertFalse("a new host started while the old one was still stopping",engine.calls.contains("start"));
   assertTrue(engine.finish());settle();
   assertEquals(java.util.Arrays.asList("stop","start"),engine.calls);assertTrue((boolean)readField(fresh.get(),"hostStarted"));
   assertEquals("engine calls on the main thread",java.util.Collections.emptyList(),engine.onMain);
  }finally{engine.release.countDown();old.destroy();fresh.destroy();settle();MnetVpnService.node=null;}
 }
 @Test @Config(shadows={FakeConsent.class,FakeProjection.class,FakeDisplay.class}) public void aHostStoppedWhileTheEngineWasStillStartingItIsStoppedThereToo()throws Exception{
  Engine engine=new Engine();
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  MnetVpnService.node=engine;
  try{
   engine.held="start";assertEquals(Service.START_NOT_STICKY,controller.get().onStartCommand(consented(),0,1));
   assertTrue("the start never reached the engine",engine.busy());assertTrue(HostSessionService.isHosting());
   controller.get().onStartCommand(new Intent().setAction("stop"),0,2);
   assertFalse(HostSessionService.isHosting());
   assertTrue("Stop waited for the engine to finish starting",engine.finish());settle();
   assertEquals("a host stopped while starting was left serving in the engine",java.util.Arrays.asList("start","stop"),engine.calls);
   assertFalse((boolean)readField(controller.get(),"hostStarted"));
   assertEquals("engine calls on the main thread",java.util.Collections.emptyList(),engine.onMain);
  }finally{engine.release.countDown();controller.destroy();settle();MnetVpnService.node=null;}
 }
 @Test @Config(shadows={FakeProjection.class}) public void stoppingEndsCaptureAtOnceWhileTheEngineIsStillBusy()throws Exception{
  ServiceController<HostSessionService> controller=Robolectric.buildService(HostSessionService.class).create();
  FakeProjection.stops=0;Engine engine=new Engine();
  try{
   HostSessionService service=hostingWith(controller,engine);
   android.media.projection.MediaProjection projection=org.robolectric.shadow.api.Shadow.newInstanceOf(android.media.projection.MediaProjection.class);
   setField(service,"projection",projection);setField(service,"projectionGuard",new ProjectionGuard(projection,new android.os.Handler(android.os.Looper.getMainLooper()),()->{}));
   engine.held="stop";
   assertEquals(Service.START_NOT_STICKY,service.onStartCommand(new Intent().setAction("stop"),0,2));
   assertTrue("the stop never reached the engine",engine.busy());
   assertEquals("Android's screen capture waited for the engine",1,FakeProjection.stops);
   assertFalse(HostSessionService.isHosting());assertTrue(shadowOf(service).isForegroundStopped());assertNull("a frame was served after Stop",service.capture());
   assertTrue("something waited for the engine",engine.finish());settle();
   assertEquals(1,engine.hostStops);assertEquals("engine calls on the main thread",java.util.Collections.emptyList(),engine.onMain);
  }finally{engine.release.countDown();controller.destroy();}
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
   assertTrue(HostSessionService.answerControl(first,true));settle();service.inject(input);assertEquals(1,sink.injections);
   assertFalse(HostSessionService.answerControl(first,false));
   assertNotNull(openDecision());
   assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(),false));settle();service.inject(input);assertEquals(1,sink.injections);
   assertTrue(service.acceptSession("next"));assertNotEquals(first,HostSessionService.controlSession());
   assertFalse(HostSessionService.answerControl(first,true));service.inject(input);assertEquals(1,sink.injections);
   requestControl(service);String next=HostSessionService.controlSession();assertTrue(HostSessionService.answerControl(next,true));
   service.onSessionEnd();assertFalse(HostSessionService.answerControl(next,true));settle();assertFalse("an allow still on its way outlived the session",HostSessionService.controlAllowed());service.inject(input);assertEquals(1,sink.injections);
   assertNull(HostSessionService.controlSession());assertFalse(MnetAccessibilityService.hosting);
  }finally{controller.destroy();MnetAccessibilityService.current=null;}
 }
 static void setField(HostSessionService service,String field,Object value) throws Exception {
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
   }finally{HostSessionService.consentWaitMillis=30000;worker.shutdownNow();c.destroy();}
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
 @Test public void sharedPictureKeepsTheScreensOwnSizeUpToTheLimit() {
  int[][] cases={{720,1600,720,1600},{1600,720,1600,720},{1080,2400,720,1600},{1080,2340,738,1599},{2560,1600,1600,1000},{480,800,480,800}};
  for(int[] c:cases){
   int[] size=CaptureEncoder.size(c[0],c[1]);
   assertEquals(c[0]+"x"+c[1],c[2],size[0]);assertEquals(c[0]+"x"+c[1],c[3],size[1]);
  }
  // Input is scaled by the widths: the last point of the picture stays on the screen.
  for(int width=240;width<=3200;width+=37)for(int height=240;height<=3200;height+=41){
   int[] size=CaptureEncoder.size(width,height);float scale=(float)width/size[0];
   assertTrue(Math.max(size[0],size[1])<=CaptureEncoder.LONGEST);
   assertTrue(width+"x"+height,(size[0]-1)*scale<width&&(size[1]-1)*scale<height);
   assertTrue(width+"x"+height,height-size[1]*scale<=scale+0.01f);
  }
  try{CaptureEncoder.size(0,100);fail("empty screen accepted");}catch(IllegalArgumentException expected){}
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
 @Test public void captureQualityFollowsTheEngineWithinJpegLimits() {
  assertEquals(20,CaptureEncoder.quality(5));assertEquals(90,CaptureEncoder.quality(200));
  assertEquals(55,CaptureEncoder.quality(55));assertEquals(70,CaptureEncoder.DEFAULT_QUALITY);
  int width=16,height=8;java.nio.ByteBuffer pixels=java.nio.ByteBuffer.allocate(width*4*height);
  while(pixels.hasRemaining())pixels.put((byte)0x40);pixels.rewind();
  byte[] encoded=CaptureEncoder.jpeg(pixels,width,height,4,width*4,35);
  android.graphics.Bitmap decoded=android.graphics.BitmapFactory.decodeByteArray(encoded,0,encoded.length);
  assertNotNull(decoded);assertEquals(width,decoded.getWidth());decoded.recycle();
 }
 @Test public void stopAndProcessRestartStayNonSticky(){
  ServiceController<HostSessionService> c=Robolectric.buildService(HostSessionService.class).create();HostSessionService s=c.get();
  assertEquals(Service.START_NOT_STICKY,s.onStartCommand(null,0,1));
  assertEquals(Service.START_NOT_STICKY,s.onStartCommand(new Intent().setAction("stop"),0,2));
  assertTrue(shadowOf(s).isStoppedBySelf());assertFalse(s.acceptSession("unapproved"));c.destroy();
 }
 private static Object readField(Object o,String name)throws Exception{java.lang.reflect.Field f=o.getClass().getDeclaredField(name);f.setAccessible(true);return f.get(o);}
}
