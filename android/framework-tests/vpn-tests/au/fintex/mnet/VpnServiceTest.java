package au.fintex.mnet;
import android.app.*;
import android.content.*;
import android.net.VpnService;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.*;
import org.robolectric.shadows.ShadowVpnService;
import static org.junit.Assert.*;
@RunWith(RobolectricTestRunner.class)
@Config(manifest=Config.NONE,sdk={24,25,26,29,33,34},shadows={VpnServiceTest.Mode.class,VpnServiceTest.FakeBuilder.class,VpnServiceTest.FakeDescriptor.class})
public class VpnServiceTest {
 @Implements(VpnService.class) public static class Mode extends ShadowVpnService {
  static boolean managed;
  @Implementation(minSdk=29) protected boolean isAlwaysOn(){return managed;}
 }
 @Implements(VpnService.Builder.class) public static class FakeBuilder {
  @RealObject VpnService.Builder real;
  static final java.util.List<String> addresses = new java.util.concurrent.CopyOnWriteArrayList<>();
  static final java.util.List<String> routes = new java.util.concurrent.CopyOnWriteArrayList<>();
  static final java.util.List<String> resolvers = new java.util.concurrent.CopyOnWriteArrayList<>();
  static final java.util.List<Integer> families = new java.util.concurrent.CopyOnWriteArrayList<>();
  @Implementation protected VpnService.Builder allowFamily(int family){families.add(family);return real;}
  @Implementation protected VpnService.Builder addAddress(String address,int prefix){addresses.add(address+"/"+prefix);return real;}
  @Implementation protected VpnService.Builder addRoute(String address,int prefix){routes.add(address+"/"+prefix);return real;}
  @Implementation protected VpnService.Builder addDnsServer(String address){resolvers.add(address);return real;}
  static volatile boolean refused;
  @Implementation protected android.os.ParcelFileDescriptor establish()throws java.io.IOException{
   // Android returns null when the app is not prepared, or the permission was taken away.
   return refused?null:new android.os.ParcelFileDescriptor(new java.io.FileDescriptor());
  }
 }
 @Implements(android.os.ParcelFileDescriptor.class) public static class FakeDescriptor {
  @Implementation protected int detachFd(){return 4242;}
  @Implementation protected void close(){}
 }
 private MnetVpnService service;
 @Before public void create(){MnetVpnService.statusPollMillis=20;FakeBuilder.refused=false;FakeBuilder.addresses.clear();FakeBuilder.routes.clear();FakeBuilder.resolvers.clear();FakeBuilder.families.clear();Mode.managed=false;service=Robolectric.buildService(MnetVpnService.class).create().get();}
 @After public void destroy()throws Exception{service.onDestroy();awaitWorker();closerDone();mobile.Mobile.factory=mobile.Node::new;Mode.managed=false;MnetVpnService.statusPollMillis=1000;}
 private Thread worker()throws Exception{java.lang.reflect.Field f=MnetVpnService.class.getDeclaredField("worker");f.setAccessible(true);return(Thread)f.get(service);}
 // Go's Prepare is a native call: interrupting the Java thread does not end it.
 private static boolean heldLikeNative(java.util.concurrent.CountDownLatch release){
  boolean interrupted=false;long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  try{
   while(true){
    long left=end-System.nanoTime();if(left<=0)return false;
    try{return release.await(left,java.util.concurrent.TimeUnit.NANOSECONDS);}catch(InterruptedException stillBlocked){interrupted=true;}
   }
  }finally{if(interrupted)Thread.currentThread().interrupt();}
 }
 private Thread progress()throws Exception{java.lang.reflect.Field f=MnetVpnService.class.getDeclaredField("progress");f.setAccessible(true);return(Thread)f.get(service);}
 // A stop asked for on the main thread closes the engine on a thread of its own.
 private void closerDone()throws Exception{java.lang.reflect.Field f=MnetVpnService.class.getDeclaredField("closer");f.setAccessible(true);Thread t=(Thread)f.get(service);if(t!=null){t.join(5000);assertFalse("engine close must finish",t.isAlive());}}
 private void awaitWorker()throws Exception{Thread w=worker();if(w!=null){long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while(w.isAlive()&&System.nanoTime()<end){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();w.join(5);}assertFalse("worker must exit",w.isAlive());}}
 private void configure(){service.getSharedPreferences("mnet",0).edit().putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).putString("server","https://test.invalid").putString("network","test").apply();}
 private boolean running()throws Exception{java.lang.reflect.Field f=MnetVpnService.class.getDeclaredField("running");f.setAccessible(true);return f.getBoolean(service);}
 private java.util.List<Intent> broadcasts(){return Shadows.shadowOf((Application)service.getApplicationContext()).getBroadcastIntents();}
 private void errorContains(String text){assertTrue(broadcasts().stream().anyMatch(i->i.getStringExtra(MnetVpnService.EXTRA_STATUS)!=null&&i.getStringExtra(MnetVpnService.EXTRA_STATUS).contains(text)));}
 private void node(mobile.Node value)throws Exception{
  for(String name:new String[]{"node","sharedNode"}){java.lang.reflect.Field f=MnetVpnService.class.getDeclaredField(name);f.setAccessible(true);f.set(service,value);}
 }
 private Notification notification()throws Exception{java.lang.reflect.Method m=MnetVpnService.class.getDeclaredMethod("buildNotification",String.class);m.setAccessible(true);return(Notification)m.invoke(service,"test");}

 @Test public void localResolverHasExplicitRouteAndIsNotInterfaceAddress()throws Exception{
  configure();mobile.Mobile.factory=()->new mobile.Node(){@Override public void start(long fd,String a,String b,String c,String d){throw new IllegalStateException("fixture after builder");}};
  service.onStartCommand(new Intent(),0,1);awaitWorker();
  assertTrue(FakeBuilder.addresses.contains("100.64.0.2/32"));assertTrue(FakeBuilder.routes.contains("100.64.0.0/10"));assertTrue(FakeBuilder.routes.contains("198.18.0.53/32"));
  assertEquals(java.util.Collections.singletonList("198.18.0.53"),FakeBuilder.resolvers);
  assertFalse(FakeBuilder.addresses.contains("198.18.0.53/32"));
 }
 // The VPN carries IPv4 only. Android blocks a family the VPN neither carries
 // nor lets pass, for every app under it and for the engine's own socket, so
 // without this the phone has no IPv6 at all while Mnet runs: no direct path
 // over the global IPv6 address mobile data usually gives it.
 @Test public void ipv6PassesBesideTheVpn()throws Exception{
  configure();mobile.Mobile.factory=()->new mobile.Node(){@Override public void start(long fd,String a,String b,String c,String d){throw new IllegalStateException("fixture after builder");}};
  service.onStartCommand(new Intent(),0,1);awaitWorker();
  assertTrue(FakeBuilder.families.contains(android.system.OsConstants.AF_INET6));
  for(String route:FakeBuilder.routes)assertFalse("IPv6 is let pass, never routed into the VPN: "+route,route.contains(":"));
 }
 @Test public void savedConfigCannotBypassProminentDisclosure()throws Exception{
  configure();service.getSharedPreferences("mnet",0).edit().remove(MnetVpnService.VPN_DISCLOSURE_KEY).apply();
  java.util.concurrent.atomic.AtomicInteger created=new java.util.concurrent.atomic.AtomicInteger();mobile.Mobile.factory=()->{created.incrementAndGet();return new mobile.Node();};
  assertEquals(Service.START_STICKY,service.onStartCommand(null,0,1));awaitWorker();
  assertEquals(0,created.get());assertFalse(running());assertNull(MnetVpnService.currentNode());errorContains("accept the VPN data disclosure");
 }
 @Test public void missingSavedConfigFailsBeforeNodeCreationAndCanRetry()throws Exception{
  java.util.concurrent.atomic.AtomicInteger created=new java.util.concurrent.atomic.AtomicInteger();mobile.Mobile.factory=()->{created.incrementAndGet();return new mobile.Node();};
  service.getSharedPreferences("mnet",0).edit().clear().apply();
  assertEquals(Service.START_STICKY,service.onStartCommand(null,0,1));awaitWorker();assertEquals(0,created.get());assertFalse(running());assertNull(MnetVpnService.currentNode());errorContains("join a network before connecting");
  configure();mobile.Node node=new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("retry preparation failure");}};
  mobile.Mobile.factory=()->{created.incrementAndGet();return node;};service.onStartCommand(null,0,2);awaitWorker();assertEquals(1,created.get());assertTrue(node.closed);assertFalse(running());assertNull(MnetVpnService.currentNode());errorContains("retry preparation failure");
 }
 @Test public void canceledBlockedWorkerHoldsOwnershipUntilItExits()throws Exception{
  configure();java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  java.util.concurrent.atomic.AtomicInteger created=new java.util.concurrent.atomic.AtomicInteger();
  mobile.Node node=new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){entered.countDown();if(!heldLikeNative(release))throw new AssertionError("release timed out");return "100.64.0.2";}@Override public void start(long fd,String a,String b,String c,String d){throw new AssertionError("canceled worker must not start tunnel");}};
  mobile.Mobile.factory=()->{created.incrementAndGet();return node;};
  try{
   service.onStartCommand(new Intent(),0,1);assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));
   // Duplicate active start must not create a competing worker.
   service.onStartCommand(new Intent(),0,2);assertEquals(1,created.get());
   assertEquals(Service.START_NOT_STICKY,service.onStartCommand(new Intent().setAction("disconnect"),0,3));closerDone();assertTrue(node.closed);assertNull(MnetVpnService.currentNode());
   assertEquals(Service.START_NOT_STICKY,service.onStartCommand(new Intent(),0,4));assertEquals(1,created.get());errorContains("Previous VPN worker is still stopping");
  }finally{release.countDown();awaitWorker();}
  assertFalse(running());assertNull(MnetVpnService.currentNode());
  mobile.Node next=new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("next worker accepted");}};
  mobile.Mobile.factory=()->{created.incrementAndGet();return next;};assertEquals(Service.START_STICKY,service.onStartCommand(null,0,5));awaitWorker();assertEquals(2,created.get());assertTrue(next.closed);errorContains("next worker accepted");
 }
 @Test public void systemRevokeCancelsBlockedPreparation()throws Exception{cancelBlockedPreparation(true);}
 @Test public void destructionCancelsBlockedPreparation()throws Exception{cancelBlockedPreparation(false);}
 private void cancelBlockedPreparation(boolean revoke)throws Exception{
  configure();Mode.managed=true;
  java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  java.util.concurrent.atomic.AtomicInteger starts=new java.util.concurrent.atomic.AtomicInteger(),creates=new java.util.concurrent.atomic.AtomicInteger();
  mobile.Node blocked=new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){entered.countDown();if(!heldLikeNative(release))throw new AssertionError("release timed out");return "100.64.0.2";}@Override public void start(long fd,String a,String b,String c,String d){starts.incrementAndGet();}};
  mobile.Mobile.factory=()->{creates.incrementAndGet();return blocked;};
  MnetVpnService replacement=Robolectric.buildService(MnetVpnService.class).create().get();
  try{
   service.onStartCommand(null,0,1);assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));assertSame(blocked,MnetVpnService.currentNode());
   if(revoke)service.onRevoke();else service.onDestroy();
   closerDone();assertTrue(blocked.closed);assertNull(MnetVpnService.currentNode());assertFalse(running());assertTrue(Shadows.shadowOf(service).isStoppedBySelf());
   // The gate belongs to the process, not only the stopped service instance.
   assertEquals(Service.START_NOT_STICKY,replacement.onStartCommand(null,0,1));assertEquals(1,creates.get());
   release.countDown();awaitWorker();assertEquals(0,starts.get());
   mobile.Node next=new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("replacement accepted after exit");}};
   mobile.Mobile.factory=()->{creates.incrementAndGet();return next;};
   assertEquals(Service.START_STICKY,replacement.onStartCommand(null,0,2));
   MnetVpnService original=service;service=replacement;try{awaitWorker();}finally{service=original;}
   assertEquals(2,creates.get());assertTrue(next.closed);assertNull(MnetVpnService.currentNode());errorContains("replacement accepted after exit");
  }finally{release.countDown();awaitWorker();replacement.onDestroy();}
 }
 private boolean published(String text){
  for(int attempt=0;attempt<5;attempt++){
   try{for(Intent i:new java.util.ArrayList<>(broadcasts())){String j=i.getStringExtra(MnetVpnService.EXTRA_STATUS);if(j!=null&&j.contains(text))return true;}return false;}
   catch(java.util.ConcurrentModificationException retry){}
  }
  return false;
 }
 private boolean awaitPublished(String text)throws Exception{
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(System.nanoTime()<end){if(published(text))return true;Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(5);}
  return false;
 }
 private String lastPublished(){java.util.List<Intent> all=new java.util.ArrayList<>(broadcasts());return all.get(all.size()-1).getStringExtra(MnetVpnService.EXTRA_STATUS);}
 private String foregroundText(){Notification n=Shadows.shadowOf(service).getLastForegroundNotification();assertNotNull(n);return String.valueOf(n.extras.getCharSequence(Notification.EXTRA_TEXT));}
 private String postedText(){Notification n=Shadows.shadowOf(service.getSystemService(NotificationManager.class)).getNotification(1);assertNotNull(n);return String.valueOf(n.extras.getCharSequence(Notification.EXTRA_TEXT));}
 // The home page is not registered for broadcasts while another app or a system dialog is in front.
 @Test public void finalStatusStaysReadableForAPageThatMissedTheBroadcast()throws Exception{
  configure();mobile.Mobile.factory=()->new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("fixture join refused");}};
  service.onStartCommand(null,0,1);awaitWorker();
  String last=MnetVpnService.lastStatus();assertNotNull("no status kept for a returning page",last);
  assertTrue(last.contains("\"status\":\"down\""));assertTrue(last.contains("fixture join refused"));assertFalse(MnetVpnService.lastAlwaysOn());
 }
 // A refused join stops the service, and Android then destroys it. That
 // teardown must not replace the reason with a bare "down": the page would
 // show "Not connected" and never say why.
 @Test public void reasonForAFailedJoinSurvivesTheServiceBeingDestroyed()throws Exception{
  configure();mobile.Mobile.factory=()->new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("fixture join refused");}};
  service.onStartCommand(null,0,1);awaitWorker();
  assertTrue(lastPublished().contains("fixture join refused"));
  service.onDestroy();awaitWorker();
  assertTrue("the last broadcast lost the reason: "+lastPublished(),lastPublished().contains("fixture join refused"));
  assertTrue("the kept status lost the reason",MnetVpnService.lastStatus().contains("fixture join refused"));
 }
 // Go's Prepare blocks until an administrator approves this device (or 90 seconds pass).
 @Test public void approvalWaitIsPublishedWhilePreparationBlocks()throws Exception{
  configure();java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  mobile.Node waiting=new mobile.Node(){
   @Override public String prepare(String a,String b,String c,String d){entered.countDown();if(!heldLikeNative(release))throw new AssertionError("release timed out");return "100.64.0.2";}
   @Override public String status(){return "{\"status\":\"waiting-approval\",\"approval_url\":\"https://control.invalid/approve/fixture\"}";}
   @Override public void start(long fd,String a,String b,String c,String d){throw new IllegalStateException("fixture ends after preparation");}
  };
  mobile.Mobile.factory=()->waiting;
  try{
   service.onStartCommand(null,0,1);assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));
   assertTrue("approval link never reached the page while the join waited",awaitPublished("https://control.invalid/approve/fixture"));
   assertTrue(MnetVpnService.lastStatus().contains("waiting-approval"));
  }finally{release.countDown();awaitWorker();}
  assertTrue("an in-progress status followed the final one",lastPublished().contains("\"status\":\"down\""));
  assertTrue(lastPublished().contains("fixture ends after preparation"));assertFalse("approved join kept the approval link",lastPublished().contains("approval_url"));
 }
 @Test public void approvalTimeoutKeepsTheLinkAndSaysWhatToDo()throws Exception{
  configure();java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  mobile.Node waiting=new mobile.Node(){
   @Override public String prepare(String a,String b,String c,String d){entered.countDown();if(!heldLikeNative(release))throw new AssertionError("release timed out");throw new IllegalStateException("join: context deadline exceeded");}
   @Override public String status(){return "{\"status\":\"waiting-approval\",\"approval_url\":\"https://control.invalid/approve/fixture\"}";}
  };
  mobile.Mobile.factory=()->waiting;
  try{service.onStartCommand(null,0,1);assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));assertTrue(awaitPublished("approve/fixture"));}
  finally{release.countDown();awaitWorker();}
  org.json.JSONObject last=new org.json.JSONObject(lastPublished());
  assertEquals("down",last.getString("status"));assertEquals("https://control.invalid/approve/fixture",last.getString("approval_url"));
  assertTrue(last.getString("last_error"),last.getString("last_error").contains("not approved in time"));
  assertFalse("engine jargon shown instead of the cause",last.getString("last_error").contains("deadline"));assertEquals("approval-timeout",last.optString("failure"));
 }
 @Test public void disconnectDuringApprovalWaitEndsWithDown()throws Exception{
  configure();java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  mobile.Node waiting=new mobile.Node(){
   @Override public String prepare(String a,String b,String c,String d){entered.countDown();heldLikeNative(release);return "100.64.0.2";}
   @Override public String status(){return "{\"status\":\"waiting-approval\",\"approval_url\":\"https://control.invalid/approve/fixture\"}";}
   @Override public void start(long fd,String a,String b,String c,String d){throw new AssertionError("canceled worker must not start tunnel");}
  };
  mobile.Mobile.factory=()->waiting;
  try{
   service.onStartCommand(null,0,1);assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));assertTrue(awaitPublished("approve/fixture"));
   service.onStartCommand(new Intent().setAction("disconnect"),0,2);
   // The join-progress reader has to finish before "nothing followed the final status" means anything.
   Thread reader=progress();assertNotNull(reader);reader.join(5000);assertFalse("join progress kept running after disconnect",reader.isAlive());
   assertEquals("{\"status\":\"down\"}",lastPublished());assertEquals("{\"status\":\"down\"}",MnetVpnService.lastStatus());
  }finally{release.countDown();awaitWorker();}
  assertEquals("{\"status\":\"down\"}",lastPublished());
 }
 @Test public void notificationPointsToTheApprovalLinkWhileWaiting()throws Exception{
  configure();java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  mobile.Node waiting=new mobile.Node(){
   @Override public String prepare(String a,String b,String c,String d){entered.countDown();heldLikeNative(release);throw new IllegalStateException("fixture ends");}
   @Override public String status(){return "{\"status\":\"waiting-approval\",\"approval_url\":\"https://control.invalid/approve/fixture\"}";}
  };
  mobile.Mobile.factory=()->waiting;
  try{
   service.onStartCommand(null,0,1);assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));assertTrue(awaitPublished("approve/fixture"));
   long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while(System.nanoTime()<end&&!postedText().startsWith("Waiting"))Thread.sleep(5);
   assertEquals("Waiting for approval. Open Mnet for the link.",postedText());
  }finally{release.countDown();awaitWorker();}
 }
 // The page refuses an invite to another network only on a device that has
 // really joined one. A join the server refused leaves no such mark.
 @Test public void aDeviceIsMarkedAsJoinedOnlyOnceTheEngineHasAnIdentity()throws Exception{
  configure();
  mobile.Mobile.factory=()->new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("fixture join refused");}};
  service.onStartCommand(null,0,1);awaitWorker();
  assertFalse(prefs().getBoolean(MnetVpnService.JOINED_KEY,false));
  java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  mobile.Node waiting=new mobile.Node(){
   @Override public String prepare(String a,String b,String c,String d){entered.countDown();heldLikeNative(release);throw new IllegalStateException("fixture ends");}
   @Override public String status(){return "{\"status\":\"waiting-approval\",\"approval_url\":\"https://control.invalid/approve/fixture\"}";}
  };
  mobile.Mobile.factory=()->waiting;
  try{
   service.onStartCommand(null,0,2);assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));assertTrue(awaitPublished("approve/fixture"));
   long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while(System.nanoTime()<end&&!prefs().getBoolean(MnetVpnService.JOINED_KEY,false))Thread.sleep(5);
   assertTrue(prefs().getBoolean(MnetVpnService.JOINED_KEY,false));
  }finally{release.countDown();awaitWorker();}
 }
 @Test public void notificationSaysConnectingUntilTheEngineIsUp()throws Exception{
  configure();java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1),started=new java.util.concurrent.CountDownLatch(1);
  mobile.Node node=new mobile.Node(){
   volatile boolean up;
   @Override public String prepare(String a,String b,String c,String d){entered.countDown();heldLikeNative(release);return "100.64.0.2";}
   @Override public void start(long fd,String a,String b,String c,String d){up=true;started.countDown();}
   @Override public String status(){return up?"{\"status\":\"up\",\"dns_ready\":true,\"ipv4\":\"100.64.0.2\"}":"{\"status\":\"preparing\",\"dns_ready\":false}";}
  };
  mobile.Mobile.factory=()->node;
  service.onStartCommand(null,0,1);assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));
  assertEquals("claimed a connection before one exists","Connecting to your private network",foregroundText());
  assertTrue(awaitPublished("preparing"));assertEquals("Connecting to your private network",postedText());
  release.countDown();assertTrue(started.await(5,java.util.concurrent.TimeUnit.SECONDS));assertTrue(awaitPublished("\"status\":\"up\""));
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while(System.nanoTime()<end&&!postedText().contains("100.64.0.2"))Thread.sleep(5);
  assertTrue(postedText(),postedText().contains("100.64.0.2"));
 }
 // The join-progress reader runs before any interface exists and has no DNS check of its own.
 @Test public void joinProgressNeverPublishesUpBeforeTheTunnelIsChecked()throws Exception{
  configure();java.util.concurrent.CountDownLatch polled=new java.util.concurrent.CountDownLatch(2);
  java.util.concurrent.atomic.AtomicInteger starts=new java.util.concurrent.atomic.AtomicInteger();
  mobile.Node early=new mobile.Node(){
   // Hold the join until a whole progress cycle has finished: the second read follows the first publication.
   @Override public String prepare(String a,String b,String c,String d){if(!heldLikeNative(polled))throw new IllegalStateException("fixture: join progress was not read twice");return "100.64.0.2";}
   @Override public void start(long fd,String a,String b,String c,String d){starts.incrementAndGet();}
   @Override public String status(){polled.countDown();return "{\"status\":\"up\",\"dns_ready\":false}";}
  };
  mobile.Mobile.factory=()->early;
  service.onStartCommand(null,0,1);awaitWorker();
  assertEquals(1,starts.get());errorContains("Private DNS is unavailable");
  assertFalse("join progress claimed a connection before the tunnel and its DNS were checked",published("\"status\":\"up\""));
  assertTrue(lastPublished().contains("\"status\":\"down\""));
 }
 // Approval can arrive while a progress read is in flight. That read must not bring the link back.
 @Test public void failureAfterAnApprovedJoinIsNotReportedAsAnApprovalTimeout()throws Exception{
  configure();java.util.concurrent.CountDownLatch release=new java.util.concurrent.CountDownLatch(1);
  java.util.concurrent.atomic.AtomicInteger reads=new java.util.concurrent.atomic.AtomicInteger();
  mobile.Node approved=new mobile.Node(){
   @Override public String prepare(String a,String b,String c,String d){if(!heldLikeNative(release))throw new IllegalStateException("fixture: approval never arrived");return "100.64.0.2";}
   @Override public String status(){
    if(reads.incrementAndGet()==2){
     // Approve now, and return this older answer only after the service has moved on.
     release.countDown();try{Thread.sleep(5000);}catch(InterruptedException serviceMovedOn){}
    }
    return "{\"status\":\"waiting-approval\",\"approval_url\":\"https://control.invalid/approve/fixture\"}";
   }
   @Override public void start(long fd,String a,String b,String c,String d){throw new IllegalStateException("fixture ends after preparation");}
  };
  mobile.Mobile.factory=()->approved;
  service.onStartCommand(null,0,1);awaitWorker();
  org.json.JSONObject last=new org.json.JSONObject(lastPublished());
  assertEquals("down",last.getString("status"));
  assertTrue(last.getString("last_error"),last.getString("last_error").contains("fixture ends after preparation"));
  assertFalse("an approved join was reported with its old approval link",last.has("approval_url"));
 }
 // One worker may exist at a time, and the next Connect is refused until the stopped one has exited.
 @Test public void stoppedWorkerExitsWithoutSleepingOutItsStatusInterval()throws Exception{
  configure();MnetVpnService.statusPollMillis=60000;
  java.util.concurrent.CountDownLatch first=new java.util.concurrent.CountDownLatch(1),second=new java.util.concurrent.CountDownLatch(2);
  mobile.Mobile.factory=()->new mobile.Node(){@Override public void start(long fd,String a,String b,String c,String d){first.countDown();second.countDown();}};
  service.onStartCommand(null,0,1);assertTrue(first.await(5,java.util.concurrent.TimeUnit.SECONDS));assertTrue(awaitPublished("\"status\":\"up\""));
  service.onStartCommand(new Intent().setAction("disconnect"),0,2);
  awaitWorker();
  assertEquals(Service.START_STICKY,service.onStartCommand(null,0,3));
  assertTrue("reconnect after a disconnect did not start",second.await(5,java.util.concurrent.TimeUnit.SECONDS));assertFalse(published("Previous VPN worker is still stopping"));
 }
 private org.json.JSONObject lastStatus()throws Exception{return new org.json.JSONObject(lastPublished());}
 // The engine says why it failed with a code (mobile/failure.go). The page words it from that.
 @Test public void engineFailureIsPublishedWithItsCodeAndNoAddress()throws Exception{
  configure();
  mobile.Node refused=new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){failureCode="key-rejected";throw new IllegalStateException("join: Post \"https://control.invalid/api/join?token=fixture-secret\": control: forbidden");}};
  mobile.Mobile.factory=()->refused;service.onStartCommand(null,0,1);awaitWorker();
  org.json.JSONObject last=lastStatus();assertEquals("down",last.getString("status"));
  assertEquals("key-rejected",last.optString("failure"));
  assertTrue(last.getString("last_error"),last.getString("last_error").contains("control: forbidden"));
  assertFalse("an address that can carry a credential was published",lastPublished().contains("fixture-secret")||lastPublished().contains("https:"));
  assertFalse(MnetVpnService.lastStatus().contains("fixture-secret"));
 }
 @Test public void engineFailureWithoutACodeIsPublishedAsOther()throws Exception{
  configure();
  mobile.Mobile.factory=()->new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("fixture engine fault");}};
  service.onStartCommand(null,0,1);awaitWorker();
  assertEquals("other",lastStatus().optString("failure"));assertTrue(lastStatus().getString("last_error").contains("fixture engine fault"));
 }
 @Test public void failuresThisServiceExplainsCarryTheirOwnCode()throws Exception{
  service.getSharedPreferences("mnet",0).edit().clear().apply();
  service.onStartCommand(null,0,1);awaitWorker();
  assertEquals("setup",lastStatus().optString("failure"));assertTrue(lastStatus().getString("last_error").contains("join a network before connecting"));
  configure();FakeBuilder.refused=true;mobile.Mobile.factory=mobile.Node::new;
  service.onStartCommand(null,0,2);awaitWorker();
  assertEquals("vpn-refused",lastStatus().optString("failure"));
  assertTrue(lastStatus().getString("last_error"),lastStatus().getString("last_error").contains("always-on"));
  FakeBuilder.refused=false;
  mobile.Mobile.factory=()->new mobile.Node(){@Override public String status(){return "{\"status\":\"up\",\"dns_ready\":false}";}};
  service.onStartCommand(null,0,3);awaitWorker();
  assertEquals("dns-unavailable",lastStatus().optString("failure"));assertTrue(lastStatus().getString("last_error").contains("Private DNS is unavailable"));
 }
 @Test public void deniedApprovalIsNotReportedAsATimeoutAndDropsItsDeadLink()throws Exception{
  configure();java.util.concurrent.CountDownLatch release=new java.util.concurrent.CountDownLatch(1);
  mobile.Node denied=new mobile.Node(){
   @Override public String prepare(String a,String b,String c,String d){heldLikeNative(release);failureCode="approval-denied";throw new IllegalStateException("approval request was denied or removed on the control plane; start again to submit a new request");}
   @Override public String status(){return "{\"status\":\"waiting-approval\",\"approval_url\":\"https://control.invalid/approve/fixture\"}";}
  };
  mobile.Mobile.factory=()->denied;
  try{service.onStartCommand(null,0,1);assertTrue(awaitPublished("approve/fixture"));}
  finally{release.countDown();awaitWorker();}
  org.json.JSONObject last=lastStatus();assertEquals("approval-denied",last.optString("failure"));
  assertFalse("a denied request kept its dead approval link",last.has("approval_url"));
  assertFalse(last.getString("last_error"),last.getString("last_error").contains("not approved in time"));
 }
 private android.content.SharedPreferences prefs(){return service.getSharedPreferences("mnet",0);}
 private void boot(int count){android.provider.Settings.Global.putInt(service.getContentResolver(),android.provider.Settings.Global.BOOT_COUNT,count);}
 // The home page explains a connection that ended in the background. It can only tell if every stop made here clears the mark.
 @Test public void runIsMarkedWhileItLastsAndEveryStopMadeHereClearsTheMark()throws Exception{
  configure();boot(7);java.util.concurrent.CountDownLatch started=new java.util.concurrent.CountDownLatch(1);
  mobile.Mobile.factory=()->new mobile.Node(){@Override public void start(long fd,String a,String b,String c,String d){started.countDown();}};
  assertFalse(MnetVpnService.alive());
  service.onStartCommand(null,0,1);assertTrue(started.await(5,java.util.concurrent.TimeUnit.SECONDS));
  assertEquals(7,prefs().getInt(MnetVpnService.RUN_MARK_KEY,-1));assertTrue(MnetVpnService.alive());
  service.onStartCommand(new Intent().setAction("disconnect"),0,2);awaitWorker();
  assertFalse("Disconnect left the run marked",prefs().contains(MnetVpnService.RUN_MARK_KEY));assertFalse(MnetVpnService.alive());
  // A run that fails stops itself, and that is explained on the page already.
  mobile.Mobile.factory=()->new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("fixture join refused");}};
  service.onStartCommand(null,0,3);awaitWorker();
  assertFalse("a failed run left its mark",prefs().contains(MnetVpnService.RUN_MARK_KEY));
  mobile.Mobile.factory=mobile.Node::new;service.onStartCommand(null,0,4);assertTrue(awaitPublished("\"status\":\"up\""));
  service.onRevoke();awaitWorker();assertFalse("a revoked run left its mark",prefs().contains(MnetVpnService.RUN_MARK_KEY));
  assertFalse(prefs().getBoolean(MnetVpnService.INTERRUPTED_KEY,false));
 }
 @Test public void runThatEndedWithoutAStopIsRememberedUnlessThePhoneRestarted()throws Exception{
  configure();boot(7);mobile.Mobile.factory=()->new mobile.Node(){@Override public String prepare(String a,String b,String c,String d){throw new IllegalStateException("fixture join refused");}};
  // A mark from before a restart of the phone.
  prefs().edit().putInt(MnetVpnService.RUN_MARK_KEY,6).commit();
  service.onStartCommand(null,0,1);awaitWorker();
  assertFalse("a phone restart was counted as an unexpected stop",prefs().getBoolean(MnetVpnService.INTERRUPTED_KEY,false));
  // A mark from this boot that no stop cleared: the process was ended from outside.
  prefs().edit().putInt(MnetVpnService.RUN_MARK_KEY,7).commit();
  service.onStartCommand(null,0,2);awaitWorker();
  assertTrue("a run ended from outside left no trace",prefs().getBoolean(MnetVpnService.INTERRUPTED_KEY,false));
 }
 // The status notification is the one thing on screen while Mnet is in the background.
 @Test public void tappingTheStatusNotificationOpensMnet()throws Exception{
  for(boolean managed:new boolean[]{false,true}){
   Mode.managed=managed;Notification n=notification();
   assertNotNull("tapping the connection notification does nothing",n.contentIntent);
   org.robolectric.shadows.ShadowPendingIntent open=Shadows.shadowOf(n.contentIntent);
   assertTrue(open.isActivityIntent());assertTrue("mutable PendingIntent",open.isImmutable());
   assertEquals(new android.content.ComponentName(service,MainActivity.class),open.getSavedIntent().getComponent());
   // The same as tapping the app's icon: Mnet comes forward as it was. A page
   // open above the home page, such as a viewing session, must not be closed.
   Intent launch=open.getSavedIntent();
   assertEquals(Intent.ACTION_MAIN,launch.getAction());assertTrue(launch.hasCategory(Intent.CATEGORY_LAUNCHER));
   assertTrue((launch.getFlags()&Intent.FLAG_ACTIVITY_NEW_TASK)!=0);
   assertEquals("tapping the notification would close the page in use",0,launch.getFlags()&(Intent.FLAG_ACTIVITY_CLEAR_TOP|Intent.FLAG_ACTIVITY_CLEAR_TASK));
  }
 }
 // Android gives the main thread seconds, not as long as the engine takes to stop.
 // A stop asked for on the main thread must not wait there for the engine.
 @Test public void stoppingDoesNotWaitForTheEngineOnTheMainThread()throws Exception{
  configure();java.util.concurrent.CountDownLatch closing=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  java.util.concurrent.atomic.AtomicReference<Thread> closedOn=new java.util.concurrent.atomic.AtomicReference<>();
  Thread main=Thread.currentThread();
  mobile.Mobile.factory=()->new mobile.Node(){
   @Override public void close(){
    closedOn.compareAndSet(null,Thread.currentThread());closing.countDown();
    // A slow engine stop. Held only where holding cannot stall this test.
    if(Thread.currentThread()!=main)heldLikeNative(release);
    super.close();
   }
  };
  try{
   service.onStartCommand(null,0,1);assertTrue(awaitPublished("\"status\":\"up\""));
   assertEquals(Service.START_NOT_STICKY,service.onStartCommand(new Intent().setAction("disconnect"),0,2));
   assertTrue("the engine was never asked to stop",closing.await(5,java.util.concurrent.TimeUnit.SECONDS));
   assertNotSame("the engine was stopped on the main thread",main,closedOn.get());
   // The page is told at once, while the engine is still stopping.
   assertFalse(running());assertNull(MnetVpnService.currentNode());assertTrue(Shadows.shadowOf(service).isStoppedBySelf());
   assertEquals("{\"status\":\"down\"}",MnetVpnService.lastStatus());
   // And no second connection is built on top of an engine that has not finished stopping.
   assertEquals(Service.START_NOT_STICKY,service.onStartCommand(null,0,3));errorContains("Previous VPN worker is still stopping");
  }finally{release.countDown();awaitWorker();closerDone();}
 }
 // Leaving a network deletes the identity the engine keeps. That must wait for
 // every run that could still write it: the worker, and a close still in flight.
 @Test public void aStopIsOverOnlyOnceTheEngineHasClosed()throws Exception{
  configure();java.util.concurrent.CountDownLatch release=new java.util.concurrent.CountDownLatch(1);
  mobile.Mobile.factory=()->new mobile.Node(){
   // The close a stop on the main thread hands to a thread of its own is the slow one here.
   @Override public void close(){if("mnet-vpn-close".equals(Thread.currentThread().getName()))heldLikeNative(release);super.close();}
  };
  try{
   assertTrue("nothing is running yet",MnetVpnService.awaitStopped(50));
   service.onStartCommand(null,0,1);assertTrue(awaitPublished("\"status\":\"up\""));
   assertFalse("a running connection counts as stopped",MnetVpnService.awaitStopped(60));
   service.onStartCommand(new Intent().setAction("disconnect"),0,2);awaitWorker();
   assertFalse("the engine is still closing",MnetVpnService.awaitStopped(120));
   release.countDown();
   assertTrue("the stop never ended",MnetVpnService.awaitStopped(5000));closerDone();
  }finally{release.countDown();awaitWorker();closerDone();}
 }
 // What Android reports about the phone's own connection. Mnet listens while it is connected, so the engine finds its peers again at once.
 private static org.robolectric.shadows.ShadowConnectivityManager connectivity(){return Shadows.shadowOf((android.net.ConnectivityManager)RuntimeEnvironment.getApplication().getSystemService(Context.CONNECTIVITY_SERVICE));}
 private static java.util.List<android.net.ConnectivityManager.NetworkCallback> listeners(){return new java.util.ArrayList<>(connectivity().getNetworkCallbacks());}
 private static android.net.Network network(int id,int transport){
  android.net.Network network=org.robolectric.shadows.ShadowNetwork.newInstance(id);
  android.net.NetworkCapabilities capabilities=org.robolectric.shadows.ShadowNetworkCapabilities.newInstance();Shadows.shadowOf(capabilities).addTransportType(transport);
  connectivity().setNetworkCapabilities(network,capabilities);return network;
 }
 // The engine fake: counts what it was told about the network, and notes a call that came on the main thread.
 // It also keeps, in order, the address lists it was given and when it started and heard of a change.
 private static class Told extends mobile.Node{
  final java.util.concurrent.atomic.AtomicInteger changes=new java.util.concurrent.atomic.AtomicInteger();volatile boolean onMain;
  final java.util.List<String> heard=new java.util.concurrent.CopyOnWriteArrayList<>();
  @Override public void networkChanged(){if(Thread.currentThread()==android.os.Looper.getMainLooper().getThread())onMain=true;heard.add("changed");changes.incrementAndGet();}
  @Override public void setLocalAddresses(String list){if(Thread.currentThread()==android.os.Looper.getMainLooper().getThread())onMain=true;heard.add(("addresses "+list.replace('\n',' ')).trim());}
  @Override public void start(long fd,String server,String network,String name,String key){heard.add("start");}
  String lastAddresses(){String last=null;for(String e:heard)if(e.startsWith("addresses"))last=e;return last;}
  boolean given(String list)throws Exception{long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while(!list.equals(lastAddresses())&&System.nanoTime()<end)Thread.sleep(2);return list.equals(lastAddresses());}
  boolean reaches(int count)throws Exception{long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);while(changes.get()<count&&System.nanoTime()<end)Thread.sleep(2);return changes.get()>=count;}
  // Long enough for a call that should not come to show itself.
  int afterAWhile()throws Exception{Thread.sleep(150);return changes.get();}
 }
 private Told connected()throws Exception{
  Told engine=new Told();mobile.Mobile.factory=()->engine;configure();
  assertTrue("Mnet listened for network changes before it was connected",listeners().isEmpty());
  service.onStartCommand(null,0,1);assertTrue(awaitPublished("\"status\":\"up\""));return engine;
 }
 @Test public void theEngineHearsWhenThePhonesOwnConnectionChanges()throws Exception{
  Told engine=connected();
  assertEquals("one listener while connected",1,listeners().size());android.net.ConnectivityManager.NetworkCallback listener=listeners().get(0);
  android.net.Network wifi=network(101,android.net.NetworkCapabilities.TRANSPORT_WIFI),mobileData=network(102,android.net.NetworkCapabilities.TRANSPORT_CELLULAR);
  int heard=engine.changes.get();
  listener.onAvailable(wifi);assertTrue("a new connection never reached the engine",engine.reaches(++heard));
  listener.onLinkPropertiesChanged(wifi,link("wlan0","192.0.2.20"));assertTrue("a new address never reached the engine",engine.reaches(++heard));
  listener.onLost(wifi);assertTrue("a lost connection never reached the engine",engine.reaches(++heard));
  listener.onAvailable(mobileData);assertTrue("mobile data taking over never reached the engine",engine.reaches(++heard));
  assertFalse("the engine was told on the main thread",engine.onMain);
 }
 // Android refuses an app the system's list of interfaces, so the engine is given the phone's own
 // addresses from Android's information about its connections: before it starts, so its first report
 // already offers them, and again before each change it hears of. A computer on the same Wi-Fi can then
 // reach the phone directly instead of through the relay. Mnet's own tunnel, any other VPN, loopback,
 // link-local and IPv6 addresses are never given.
 @Test public void theEngineIsGivenThePhonesOwnAddressesBeforeItStarts()throws Exception{
  android.net.Network wifi=network(101,android.net.NetworkCapabilities.TRANSPORT_WIFI);
  connectivity().addNetwork(wifi,org.robolectric.shadows.ShadowNetworkInfo.newInstance(android.net.NetworkInfo.DetailedState.CONNECTED,android.net.ConnectivityManager.TYPE_WIFI,0,true,android.net.NetworkInfo.State.CONNECTED));
  connectivity().setLinkProperties(wifi,links("wlan0","192.168.1.20","fe80::1","2001:db8::20","169.254.3.4","127.0.0.1"));
  android.net.Network tunnel=network(201,android.net.NetworkCapabilities.TRANSPORT_VPN);
  connectivity().addNetwork(tunnel,org.robolectric.shadows.ShadowNetworkInfo.newInstance(android.net.NetworkInfo.DetailedState.CONNECTED,android.net.ConnectivityManager.TYPE_VPN,0,true,android.net.NetworkInfo.State.CONNECTED));
  connectivity().setLinkProperties(tunnel,links("tun0","100.64.0.2","10.8.0.2"));
  Told engine=connected();
  int start=engine.heard.indexOf("start");
  assertTrue("the engine never started: "+engine.heard,start>=0);
  assertTrue("the engine was not given the phone's addresses before it started: "+engine.heard,start>0);
  assertEquals("the engine was not given the phone's addresses before it started: "+engine.heard,"addresses 192.168.1.20",engine.heard.get(start-1));
  assertFalse("the engine was told on the main thread",engine.onMain);
 }
 @Test public void aNewAddressReachesTheEngineBeforeItHearsOfTheChange()throws Exception{
  Told engine=connected();android.net.ConnectivityManager.NetworkCallback listener=listeners().get(0);
  android.net.Network wifi=network(101,android.net.NetworkCapabilities.TRANSPORT_WIFI),mobileData=network(102,android.net.NetworkCapabilities.TRANSPORT_CELLULAR);
  listener.onAvailable(wifi);listener.onLinkPropertiesChanged(wifi,links("wlan0","192.168.1.20"));
  listener.onAvailable(mobileData);listener.onLinkPropertiesChanged(mobileData,links("rmnet0","10.170.4.5"));
  assertTrue(engine.heard.toString(),engine.given("addresses 192.168.1.20 10.170.4.5"));
  listener.onLinkPropertiesChanged(wifi,links("wlan0","192.168.7.9"));
  assertTrue("a new address never reached the engine: "+engine.heard,engine.given("addresses 192.168.7.9 10.170.4.5"));
  listener.onLost(wifi);
  assertTrue("a lost connection's address is still offered: "+engine.heard,engine.given("addresses 10.170.4.5"));
  listener.onLost(mobileData);
  assertTrue("with no connection the engine still has an address: "+engine.heard,engine.given("addresses"));
  // Each change is told after the addresses it brought.
  for(int i=0;i<engine.heard.size();i++)if(engine.heard.get(i).equals("changed")&&engine.heard.indexOf("start")<i)assertTrue("a change came without its addresses: "+engine.heard,engine.heard.get(i-1).startsWith("addresses"));
  assertFalse("the engine was told on the main thread",engine.onMain);
 }
 private static android.net.LinkProperties links(String name,String... addresses)throws Exception{
  android.net.LinkProperties link=new android.net.LinkProperties();link.setInterfaceName(name);
  java.util.List<android.net.LinkAddress> list=new java.util.ArrayList<>();
  for(String address:addresses)list.add(new android.net.LinkAddress(java.net.InetAddress.getByName(address),address.contains(":")?64:24));
  link.setLinkAddresses(list);return link;
 }
 private static android.net.LinkProperties link(String name,String address)throws Exception{
  android.net.LinkProperties link=new android.net.LinkProperties();link.setInterfaceName(name);
  link.setLinkAddresses(java.util.Collections.singletonList(new android.net.LinkAddress(java.net.InetAddress.getByName(address),24)));return link;
 }
 // Android reports every connection that already exists the moment Mnet starts listening, and repeats a connection's details when something Mnet does not use changes. Neither is a change: telling the engine would make it drop and redial a connection that works.
 @Test public void whatAndroidSaysAboutAConnectionAlreadyThereIsNotAChange()throws Exception{
  android.net.Network wifi=network(101,android.net.NetworkCapabilities.TRANSPORT_WIFI);
  connectivity().addNetwork(wifi,org.robolectric.shadows.ShadowNetworkInfo.newInstance(android.net.NetworkInfo.DetailedState.CONNECTED,android.net.ConnectivityManager.TYPE_WIFI,0,true,android.net.NetworkInfo.State.CONNECTED));
  connectivity().setLinkProperties(wifi,link("wlan0","192.0.2.10"));
  Told engine=connected();android.net.ConnectivityManager.NetworkCallback listener=listeners().get(0);
  int heard=engine.afterAWhile();
  listener.onAvailable(wifi);listener.onLinkPropertiesChanged(wifi,link("wlan0","192.0.2.10"));
  assertEquals("a connection that was already there was reported to the engine as a change",heard,engine.afterAWhile());
  listener.onLinkPropertiesChanged(wifi,link("wlan0","192.0.2.77"));assertTrue("a new address on that connection never reached the engine",engine.reaches(heard+1));
  listener.onLinkPropertiesChanged(wifi,link("wlan0","192.0.2.77"));
  assertEquals("the same details repeated were reported to the engine as a change",heard+1,engine.afterAWhile());
  listener.onLost(wifi);assertTrue("losing that connection never reached the engine",engine.reaches(heard+2));
 }
 @Test public void mnetsOwnTunnelIsNotTakenForAChangeOfConnection()throws Exception{
  Told engine=connected();android.net.ConnectivityManager.NetworkCallback listener=listeners().get(0);
  android.net.Network tunnel=network(201,android.net.NetworkCapabilities.TRANSPORT_VPN);
  int heard=engine.afterAWhile();
  listener.onAvailable(tunnel);listener.onLinkPropertiesChanged(tunnel,new android.net.LinkProperties());
  assertEquals("Mnet's own tunnel was reported to the engine as a network change",heard,engine.afterAWhile());
  // Android no longer knows a lost network's kind. The tunnel is remembered from when it appeared.
  connectivity().setNetworkCapabilities(tunnel,null);listener.onLost(tunnel);
  assertEquals("the tunnel going away was reported as a network change",heard,engine.afterAWhile());
 }
 @Test public void nothingIsHeardOnceTheConnectionHasStopped()throws Exception{
  Told engine=connected();android.net.ConnectivityManager.NetworkCallback listener=listeners().get(0);
  android.net.Network wifi=network(101,android.net.NetworkCapabilities.TRANSPORT_WIFI);
  listener.onAvailable(wifi);assertTrue(engine.reaches(1));
  service.onStartCommand(new Intent().setAction("disconnect"),0,2);
  assertTrue("Mnet went on listening for network changes after it stopped",listeners().isEmpty());
  awaitWorker();closerDone();int heard=engine.afterAWhile();
  // A report already on its way from Android when the stop came.
  listener.onLost(wifi);listener.onAvailable(wifi);listener.onLinkPropertiesChanged(wifi,new android.net.LinkProperties());
  assertEquals("the engine was told of a network change after the connection stopped",heard,engine.afterAWhile());
 }
 @Test public void aConnectionThatEndsOnItsOwnStopsListeningToo()throws Exception{
  Told[] engine={null};java.util.concurrent.atomic.AtomicBoolean broken=new java.util.concurrent.atomic.AtomicBoolean();
  mobile.Mobile.factory=()->engine[0]=new Told(){@Override public String status(){if(broken.get())throw new IllegalStateException("engine stopped");return super.status();}};
  configure();service.onStartCommand(null,0,1);assertTrue(awaitPublished("\"status\":\"up\""));
  assertEquals(1,listeners().size());android.net.ConnectivityManager.NetworkCallback listener=listeners().get(0);
  broken.set(true);awaitWorker();
  assertTrue("a connection that ended on its own went on listening",listeners().isEmpty());
  int heard=engine[0].afterAWhile();listener.onAvailable(network(101,android.net.NetworkCapabilities.TRANSPORT_WIFI));
  assertEquals(heard,engine[0].afterAWhile());
 }
 @Implements(android.net.ConnectivityManager.class) public static class NoListening extends org.robolectric.shadows.ShadowConnectivityManager{
  @Implementation protected void registerNetworkCallback(android.net.NetworkRequest request,android.net.ConnectivityManager.NetworkCallback callback){throw new SecurityException("not allowed to watch the network");}
 }
 // Hearing about network changes makes reconnecting quicker. Being refused it must not cost the connection.
 @Test @Config(shadows={NoListening.class}) public void aPhoneThatWillNotReportNetworkChangesStillConnects()throws Exception{
  Told engine=new Told();mobile.Mobile.factory=()->engine;configure();
  service.onStartCommand(null,0,1);assertTrue(awaitPublished("\"status\":\"up\""));assertTrue(running());
  service.onStartCommand(new Intent().setAction("disconnect"),0,2);awaitWorker();assertFalse(running());
 }
 private int awaitLeave()throws Exception{
  java.util.concurrent.atomic.AtomicInteger result=new java.util.concurrent.atomic.AtomicInteger();
  LeaveNetwork.listen(result::set);
  try{
   long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(8);
   while(result.get()==0&&System.nanoTime()<end){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(2);}
   assertFalse("leaving never ended",LeaveNetwork.leaving());return result.get();
  }finally{LeaveNetwork.listen(null);}
 }
 private static final String[] NETWORK_DETAILS={"server","network","authkey","name","exitnode",MnetVpnService.JOINED_KEY,"needs_invite"};
 // The home page reads the join from saved state when it hears "up". It must already be there.
 public static class ListenedTo extends MnetVpnService{
  static final java.util.List<String> heard=new java.util.concurrent.CopyOnWriteArrayList<>();
  @Override public void sendBroadcast(Intent intent){
   if(ACTION_STATUS.equals(intent.getAction()))heard.add(intent.getStringExtra(EXTRA_STATUS)+" joined="+getSharedPreferences("mnet",0).getBoolean(JOINED_KEY,false));
   super.sendBroadcast(intent);
  }
 }
 @Test public void theJoinIsRecordedBeforeAnyoneHearsThatThePhoneIsUp()throws Exception{
  ListenedTo.heard.clear();
  MnetVpnService listened=Robolectric.buildService(ListenedTo.class).create().get();
  java.lang.reflect.Method send=MnetVpnService.class.getDeclaredMethod("broadcast",String.class);send.setAccessible(true);
  send.invoke(listened,"{\"status\":\"connecting\"}");
  send.invoke(listened,"{\"status\":\"up\",\"ipv4\":\"100.64.0.2\"}");
  assertEquals(java.util.Arrays.asList("{\"status\":\"connecting\"} joined=false","{\"status\":\"up\",\"ipv4\":\"100.64.0.2\"} joined=true"),ListenedTo.heard);
 }
 @Test public void leavingClosesTheEngineBeforeTheIdentityIsRemovedAndForgetsTheNetwork()throws Exception{
  configure();
  SharedPreferences prefs=service.getSharedPreferences("mnet",0);
  prefs.edit().putString("authkey","fixture-key").putString("name","fixture-phone").putString("exitnode","").putBoolean("needs_invite",true).putBoolean("notifications_asked",true).commit();
  java.util.List<String> order=new java.util.concurrent.CopyOnWriteArrayList<>();
  java.util.concurrent.atomic.AtomicInteger made=new java.util.concurrent.atomic.AtomicInteger();
  mobile.Mobile.factory=()->{made.incrementAndGet();return new mobile.Node(){
   @Override public void close(){try{Thread.sleep(30);}catch(InterruptedException slow){Thread.currentThread().interrupt();}order.add("closed");super.close();}
   @Override public void leave(){order.add(android.os.Looper.myLooper()==android.os.Looper.getMainLooper()?"leave on the main thread":"leave");}
  };};
  service.onStartCommand(null,0,1);assertTrue(awaitPublished("\"status\":\"up\""));
  assertTrue(prefs.getBoolean(MnetVpnService.JOINED_KEY,false));
  assertTrue(LeaveNetwork.start(service));assertFalse("a second leave began",LeaveNetwork.start(service));
  Intent stop=Shadows.shadowOf((Application)service.getApplicationContext()).getNextStartedService();
  assertNotNull("the connection was not asked to stop",stop);assertEquals("disconnect",stop.getAction());assertEquals(MnetVpnService.class.getName(),stop.getComponent().getClassName());
  // Until the service has stopped, the identity is left alone.
  Thread.sleep(150);assertFalse("the identity was removed under a running engine",order.contains("leave"));
  for(String kept:NETWORK_DETAILS)assertTrue(kept,prefs.contains(kept));
  service.onStartCommand(stop,0,2);
  assertEquals(LeaveNetwork.LEFT,awaitLeave());awaitWorker();closerDone();
  assertEquals("the engine was asked to leave once, off the main thread",1,java.util.Collections.frequency(order,"leave"));
  assertTrue("the engine was still closing when the identity was removed: "+order,order.indexOf("leave")>order.lastIndexOf("closed")&&order.contains("closed"));
  for(String gone:NETWORK_DETAILS)assertFalse(gone+" was kept",prefs.contains(gone));
  assertTrue(prefs.getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));assertTrue(prefs.getBoolean("notifications_asked",false));
  assertNull("the status of the network that was left is still cached",MnetVpnService.lastStatus());
  // What is left cannot connect: a start now ends before an engine is made.
  int before=made.get();service.onStartCommand(null,0,3);awaitWorker();assertEquals(before,made.get());
 }
 @Test public void noConnectionStartsWhileThePhoneIsLeavingItsNetwork()throws Exception{
  configure();java.util.concurrent.CountDownLatch entered=new java.util.concurrent.CountDownLatch(1),release=new java.util.concurrent.CountDownLatch(1);
  java.util.concurrent.atomic.AtomicInteger made=new java.util.concurrent.atomic.AtomicInteger();
  mobile.Mobile.factory=()->{made.incrementAndGet();return new mobile.Node(){@Override public void leave(){entered.countDown();heldLikeNative(release);}};};
  try{
   assertTrue(LeaveNetwork.start(service));
   assertNull("a service that was not running was started to be stopped",Shadows.shadowOf((Application)service.getApplicationContext()).getNextStartedService());
   assertTrue(entered.await(5,java.util.concurrent.TimeUnit.SECONDS));assertEquals(1,made.get());
   // A start that arrives now, from Android or a stale tap, could write the identity back.
   assertEquals(Service.START_NOT_STICKY,service.onStartCommand(null,0,1));
   assertFalse(running());assertNull(worker());assertEquals("an engine was made while leaving",1,made.get());
   errorContains("Mnet is leaving this network");
  }finally{release.countDown();}
  assertEquals(LeaveNetwork.LEFT,awaitLeave());
  // Once it is over a new join can start.
  configure();service.onStartCommand(null,0,2);assertTrue(awaitPublished("\"status\":\"up\""));
 }
 @Test public void leavingDoesNotTouchAConnectionThatAndroidKeepsOn()throws Exception{
  // Before Android 10 the app cannot see always-on, and its own stop works.
  if(android.os.Build.VERSION.SDK_INT<29)return;
  configure();Mode.managed=true;java.util.concurrent.atomic.AtomicInteger left=new java.util.concurrent.atomic.AtomicInteger();
  mobile.Mobile.factory=()->new mobile.Node(){@Override public void leave(){left.incrementAndGet();}};
  service.onStartCommand(null,0,1);assertTrue(awaitPublished("\"status\":\"up\""));assertTrue(MnetVpnService.lastAlwaysOn());
  assertTrue(LeaveNetwork.start(service));
  assertEquals(LeaveNetwork.NOT_STOPPED,awaitLeave());
  assertNull("a disconnect was sent that the service ignores",Shadows.shadowOf((Application)service.getApplicationContext()).getNextStartedService());
  assertEquals(0,left.get());assertTrue(running());assertNotNull(MnetVpnService.currentNode());
  for(String kept:new String[]{"server","network",MnetVpnService.JOINED_KEY})assertTrue(kept,service.getSharedPreferences("mnet",0).contains(kept));
  // A connection that does not stop for any other reason is given up on, with nothing removed.
  Mode.managed=false;awaitPublished("\"status\":\"up\"");
  long wait=LeaveNetwork.stopWaitMillis;LeaveNetwork.stopWaitMillis=150;
  try{
   while(MnetVpnService.lastAlwaysOn()){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(5);}
   assertTrue(LeaveNetwork.start(service));
   // The disconnect it sends never arrives here.
   assertEquals(LeaveNetwork.NOT_STOPPED,awaitLeave());assertEquals(0,left.get());assertTrue(service.getSharedPreferences("mnet",0).contains("network"));
  }finally{LeaveNetwork.stopWaitMillis=wait;}
 }
 @Test public void manualNotificationHasDisconnectAndActionStops()throws Exception{
  Notification n=notification();assertNotNull(n.actions);assertEquals(1,n.actions.length);
  // Since Mnet for Multies the notification's Disconnect switches Mnet off: the home page does not start it again by itself.
  Intent action=Shadows.shadowOf(n.actions[0].actionIntent).getSavedIntent();assertEquals(MnetVpnService.ACTION_SWITCH_OFF,action.getAction());
  mobile.Node node=new mobile.Node();node(node);
  assertEquals(Service.START_NOT_STICKY,service.onStartCommand(action,0,1));closerDone();assertTrue(node.closed);assertNull(MnetVpnService.currentNode());assertTrue(Shadows.shadowOf(service).isStoppedBySelf());
  assertTrue("the notification's Disconnect did not switch Mnet off",service.getSharedPreferences("mnet",0).getBoolean("switched_off",false));
 }
 @Test public void managedNotificationAndStaleActionFollowApiGuard()throws Exception{
  Mode.managed=true;boolean supported=android.os.Build.VERSION.SDK_INT>=29;
  Notification n=notification();assertEquals(supported?0:1,n.actions==null?0:n.actions.length);
  mobile.Node node=new mobile.Node();node(node);
  assertEquals(supported?Service.START_STICKY:Service.START_NOT_STICKY,service.onStartCommand(new Intent().setAction("disconnect"),0,1));
  closerDone();assertEquals(!supported,node.closed);assertEquals(!supported,Shadows.shadowOf(service).isStoppedBySelf());
  if(supported){assertSame(node,MnetVpnService.currentNode());assertEquals(1,node.statusReads);Intent b=Shadows.shadowOf((Application)service.getApplicationContext()).getBroadcastIntents().get(0);assertTrue(b.getBooleanExtra(MnetVpnService.EXTRA_ALWAYS_ON,false));}
 }
 @Test public void managedStaleActionWithoutNodeDoesNotCrash()throws Exception{
  Mode.managed=true;assertEquals(android.os.Build.VERSION.SDK_INT>=29?Service.START_STICKY:Service.START_NOT_STICKY,service.onStartCommand(new Intent().setAction("disconnect"),0,1));assertNull(MnetVpnService.currentNode());
 }
 @Test public void managedSystemRevokeStillCleansUp()throws Exception{
  Mode.managed=true;mobile.Node node=new mobile.Node();node(node);service.onRevoke();closerDone();assertTrue(node.closed);assertNull(MnetVpnService.currentNode());assertTrue(Shadows.shadowOf(service).isStoppedBySelf());
 }
 @Test public void upRequiresExplicitDNSListenerReadiness()throws Exception{
  java.lang.reflect.Method m=MnetVpnService.class.getDeclaredMethod("checkedConnectionStatus",String.class);m.setAccessible(true);
  for(String json:new String[]{"{\"status\":\"up\"}","{\"status\":\"up\",\"dns_ready\":false}"}){
   try{m.invoke(null,json);fail("unavailable resolver must reject up");}catch(java.lang.reflect.InvocationTargetException e){assertTrue(e.getCause() instanceof IllegalStateException);assertTrue(e.getCause().getMessage().contains("Private DNS"));}
  }
  String ready="{\"status\":\"up\",\"dns_ready\":true}";assertEquals(ready,m.invoke(null,ready));
  String joining="{\"status\":\"joining\",\"dns_ready\":false}";assertEquals(joining,m.invoke(null,joining));
 }
 @Test public void unavailableDNSStopsActualWorkerBeforeUpBroadcast()throws Exception{
  configure();java.util.concurrent.atomic.AtomicInteger starts=new java.util.concurrent.atomic.AtomicInteger();
  mobile.Node missingDNS=new mobile.Node(){
   @Override public void start(long fd,String a,String b,String c,String d){assertEquals(4242,fd);starts.incrementAndGet();}
   @Override public String status(){return "{\"status\":\"up\",\"dns_ready\":false}";}
  };
  mobile.Mobile.factory=()->missingDNS;
  service.onStartCommand(null,0,1);awaitWorker();
  assertEquals(broadcasts().stream().map(i->String.valueOf(i.getStringExtra(MnetVpnService.EXTRA_STATUS))).collect(java.util.stream.Collectors.joining(";")),1,starts.get());assertTrue(missingDNS.closed);assertFalse(running());assertNull(MnetVpnService.currentNode());assertTrue(Shadows.shadowOf(service).isStoppedBySelf());
  errorContains("Private DNS is unavailable");
  assertFalse(broadcasts().stream().anyMatch(i->{String j=i.getStringExtra(MnetVpnService.EXTRA_STATUS);return j!=null&&j.contains("\"status\":\"up\"");}));
 }
 @Test public void managedStaleActionCannotAdvertiseUnavailableDNS()throws Exception{
  Mode.managed=true;mobile.Node failed=new mobile.Node(){@Override public String status(){return "{\"status\":\"up\",\"dns_ready\":false}";}};node(failed);
  service.onStartCommand(new Intent().setAction("disconnect"),0,1);
  closerDone();assertTrue(failed.closed);assertNull(MnetVpnService.currentNode());
  if(android.os.Build.VERSION.SDK_INT>=29)errorContains("Private DNS is unavailable");
 }
}
