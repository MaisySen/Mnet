package au.fintex.mnet;
import android.content.*;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

// The pure parts of Mnet for Multies on the phone: which links are taken, how
// the list is ordered and grouped, when search appears, the dark palette and
// the reconnect after an app update.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk=33)
public class MultiesUnitsTest {
 @After public void reset(){Pages.resetFakes();}
 @Test public void onlyWellFormedMultiesLinksAreTaken(){
  assertEquals(MultiesLink.CALLBACK,MultiesLink.kind("mnet://multies/callback?state=s-1_~.0123456789abcd&workspaceId=ws_1&code=c-1-0123456789abcd"));
  assertEquals(MultiesLink.CALLBACK,MultiesLink.kind("mnet://multies/callback?state=s-0123456789abcdef&error=access_denied"));
  for(String extra:new String[]{"&workspaceId=w","&code=c-0123456789abcdef","&workspaceId=w&code=c-0123456789abcdef"})
   assertEquals(MultiesLink.NONE,MultiesLink.kind("mnet://multies/callback?state=s-0123456789abcdef&error=access_denied"+extra));
  assertEquals(MultiesLink.ADD,MultiesLink.kind("mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"));
  assertEquals("ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",MultiesLink.addCode("mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"));
  for(String bad:new String[]{"ADDCODE-1234567890","ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAB",".DDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"+"="})
   assertNull(MultiesLink.addCode("mnet://multies/add?c="+bad));
  assertEquals("a code shorter than 16 characters",MultiesLink.NONE,MultiesLink.kind("mnet://multies/add?c=ADDCODE-12345"));
  assertEquals("a state shorter than 16 characters",MultiesLink.NONE,MultiesLink.kind("mnet://multies/callback?state=short&workspaceId=w&code=c-0123456789abcdef"));
  for(String bad:new String[]{null,"","mnet://multies/callback","mnet://multies/callback?state=s","mnet://multies/callback?state=s&workspaceId=w",
    "mnet://multies/callback?state=s&state=t&workspaceId=w&code=c","mnet://multies/callback?state=s&workspaceId=w&code=c&x=y","mnet://multies/callback?state=&workspaceId=w&code=c",
    "mnet://multies/callback?state=s&workspaceId=w&code=c#f","mnet://multies/callback?state=a%20b&workspaceId=w&code=c","MNET://multies/callback?state=s&workspaceId=w&code=c",
    "mnet://multies/add?c=short","mnet://multies/add?c=ADDCODE-12345&c=ADDCODE-12345","mnet://multies/add?code=ADDCODE-12345","https://multies.example/mnet/add?c=ADDCODE-12345",
    "mnet://invite?s=x"})assertEquals(String.valueOf(bad),MultiesLink.NONE,MultiesLink.kind(bad));
  StringBuilder huge=new StringBuilder("mnet://multies/callback?state=s&workspaceId=w&code=");for(int i=0;i<5000;i++)huge.append('c');
  assertEquals(MultiesLink.NONE,MultiesLink.kind(huge.toString()));
 }
 private static TeamList.Device d(String name,String label,String owner,String ownerName,boolean online)throws Exception{
  return new TeamList.Device(new JSONObject().put("name",name).put("device_name",label).put("owner_id",owner).put("owner_name",ownerName).put("online",online).put("ipv4","100.64.0.9"));
 }
 @Test public void myDevicesComeFirstThenPeopleWithSomethingOnlineThenByName()throws Exception{
  java.util.List<TeamList.Device> all=java.util.Arrays.asList(d("b","Zed's PC","u-z","Zed",false),d("a","Amy's laptop","u-a","Amy",false),
   d("c","Zed's phone","u-z","Zed",true),d("m","Mine","u-me","Me",false),d("n","Also mine","u-me","Me",true),d("i","Invite box","","",true));
  java.util.List<TeamList.Group> groups=TeamList.groups(all,"u-me","");
  StringBuilder order=new StringBuilder();
  for(TeamList.Group g:groups){order.append(g.title).append(':');for(TeamList.Device x:g.devices)order.append(x.label).append(',');order.append(' ');}
  assertEquals("My devices:Also mine,Mine, Zed:Zed's phone,Zed's PC, Amy:Amy's laptop, Devices:Invite box, ",order.toString());
  // Without an owner of its own (an invite network) nothing is "mine".
  assertTrue(TeamList.groups(all,"","").get(0).devices.isEmpty());
  // Search matches the device, its network name and its person.
  assertEquals(1,TeamList.groups(all,"u-me","amy").get(1).devices.size());
 }
 // The picture for a device, as the Multies Devices page draws it: a phone, a
 // laptop for a computer, and a neutral device when the platform is not known.
 @Test public void aDevicesPictureFollowsItsPlatform(){
  for(String phone:new String[]{"android","Android","ios"})assertEquals(phone,"phone",TeamList.shape(phone));
  for(String computer:new String[]{"windows","macos","darwin","linux"})assertEquals(computer,"laptop",TeamList.shape(computer));
  for(String unknown:new String[]{null,"","freebsd","toaster"})assertEquals(String.valueOf(unknown),"device",TeamList.shape(unknown));
 }
 @Test public void lastSeenReadsAsAPersonWouldSayIt()throws Exception{
  long now=1_800_000_000_000L;
  TeamList.Device on=d("a","A","u","U",true);assertEquals("Online",TeamList.seen(on,now));
  JSONObject p=new JSONObject().put("name","b").put("online",false);
  assertEquals("Offline",TeamList.seen(new TeamList.Device(p),now));
  assertEquals("Last seen just now",TeamList.seen(new TeamList.Device(p.put("last_seen_ms",now-20_000)),now));
  assertEquals("Last seen 5m ago",TeamList.seen(new TeamList.Device(p.put("last_seen_ms",now-5*60_000)),now));
  assertEquals("Last seen 2h ago",TeamList.seen(new TeamList.Device(p.put("last_seen_ms",now-2*3600_000L)),now));
  assertEquals("Last seen 3d ago",TeamList.seen(new TeamList.Device(p.put("last_seen_ms",now-3*86400_000L)),now));
  assertEquals("Last seen over a month ago",TeamList.seen(new TeamList.Device(p.put("last_seen_ms",now-40*86400_000L)),now));
  // A recent handshake counts as seen.
  assertEquals("Last seen 2m ago",TeamList.seen(new TeamList.Device(new JSONObject().put("name","c").put("online",false).put("last_handshake_ago_sec",120)),now));
  assertEquals(8,TeamList.SEARCH_ABOVE);
 }
 @Test public void devicesWithoutANameTheNetworkAcceptsAreNotListed()throws Exception{
  JSONObject st=new JSONObject("{\"peers\":[{\"name\":\"ok-name\"},{\"name\":\"Bad Name\"},{\"name\":\"\"},{\"name\":\"ok-name\"}]}");
  assertEquals(1,TeamList.devices(st).size());
 }
 @Test @Config(qualifiers="night") public void darkModeFollowsTheSystemWithTheMultiesDarkPalette(){
  Pages.prepareFakes();
  org.robolectric.android.controller.ActivityController<MainActivity> c=Robolectric.buildActivity(MainActivity.class).setup();
  try{
   assertTrue(AppUi.dark);
   assertEquals(android.graphics.Color.rgb(12,12,13),AppUi.CANVAS);assertEquals(android.graphics.Color.rgb(245,245,247),AppUi.INK);
   android.view.View shell=((android.view.ViewGroup)c.get().findViewById(android.R.id.content)).getChildAt(0);
   assertEquals(AppUi.CANVAS,((android.graphics.drawable.ColorDrawable)shell.getBackground()).getColor());
  }finally{c.pause().stop().destroy();}
 }
 @Test public void lightModeKeepsTheMultiesLightPalette(){
  Pages.prepareFakes();
  org.robolectric.android.controller.ActivityController<MainActivity> c=Robolectric.buildActivity(MainActivity.class).setup();
  try{assertFalse(AppUi.dark);assertEquals(android.graphics.Color.rgb(242,242,247),AppUi.CANVAS);assertEquals(android.graphics.Color.rgb(29,29,31),AppUi.INK);}
  finally{c.pause().stop().destroy();}
 }
 // After an app update the connection comes back, only for a phone that may connect.
 @Test public void anAppUpdateReconnectsOnlyAPhoneThatMayConnect(){
  Context app=RuntimeEnvironment.getApplication();
  SharedPreferences prefs=app.getSharedPreferences("mnet",0);
  org.robolectric.shadows.ShadowVpnService.setPrepareResult(null);
  Intent updated=new Intent(Intent.ACTION_MY_PACKAGE_REPLACED);
  new UpdateReceiver().onReceive(app,updated);
  assertNull("a phone on no network was started",Shadows.shadowOf((android.app.Application)app).getNextStartedService());
  prefs.edit().putString("network","net_fixture").putBoolean(MnetVpnService.JOINED_KEY,true).putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).commit();
  new UpdateReceiver().onReceive(app,updated);
  Intent started=Shadows.shadowOf((android.app.Application)app).getNextStartedService();
  assertNotNull(started);assertEquals(MnetVpnService.class.getName(),started.getComponent().getClassName());
  for(String stop:new String[]{MultiesClient.OFF_KEY,MultiesClient.REMOVED_KEY}){
   prefs.edit().putBoolean(stop,true).commit();
   new UpdateReceiver().onReceive(app,updated);
   assertNull(stop+" was started",Shadows.shadowOf((android.app.Application)app).getNextStartedService());
   prefs.edit().remove(stop).commit();
  }
  org.robolectric.shadows.ShadowVpnService.setPrepareResult(new Intent());
  new UpdateReceiver().onReceive(app,updated);
  assertNull("started without Android's permission",Shadows.shadowOf((android.app.Application)app).getNextStartedService());
  new UpdateReceiver().onReceive(app,new Intent("fixture.other"));
  assertNull(Shadows.shadowOf((android.app.Application)app).getNextStartedService());
 }
}
