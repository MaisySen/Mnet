package au.fintex.mnet;
import android.content.*;
import android.widget.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;
import static au.fintex.mnet.Pages.*;

// Settings since Mnet for Multies. The manual setup, technical details, device
// dialog, privacy notice and leaving moved here from the home page; their
// behaviour is the same, so these are the home page's earlier tests, moved.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={24,25,26,33})
public class SettingsActivityTest {
 private ActivityController<SettingsActivity> controller;
 private SettingsActivity activity;
 @Before public void create(){prepareFakes();start(null);}
 @After public void destroy()throws Exception{
  java.util.concurrent.CountDownLatch held=leaveHeld;if(held!=null)held.countDown();leaveHeld=null;
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(LeaveNetwork.leaving()&&System.nanoTime()<end){idle();Thread.sleep(2);}
  controller.pause().stop().destroy();resetFakes();
 }
 private void start(Intent intent){controller=Robolectric.buildActivity(SettingsActivity.class,intent).create().start().resume();activity=controller.get();idle();}
 private void restart(){controller.pause().stop().destroy();start(null);}
 private void recreate(){controller.recreate();activity=controller.get();idle();}
 private Object field(String name)throws Exception{return Pages.field(activity,name);}
 private String text(String name)throws Exception{return ((TextView)field(name)).getText().toString();}
 private SharedPreferences prefs(){return activity.getSharedPreferences("mnet",0);}
 private android.view.View button(int id){return activity.findViewById(id);}
 private static String words(android.view.View v){StringBuilder out=new StringBuilder();collectShownText(v,out);return out.toString();}
 private void joinedTo(String network,boolean multies){
  SharedPreferences.Editor e=prefs().edit().clear().putString("server","https://control.example.com").putString("network",network).putString("authkey","fixture-saved-key")
   .putString("name","maisys-phone").putString("exitnode","").putBoolean(MnetVpnService.JOINED_KEY,true).putBoolean("needs_invite",true)
   .putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).putBoolean("notifications_asked",true);
  if(multies)e.putBoolean(MultiesClient.MULTIES_KEY,true).putString(MultiesClient.WORKSPACE_KEY,"Fintex").putString(MultiesClient.LABEL_KEY,"Priya's Galaxy");
  e.commit();restart();
 }
 private void membershipIntact(String network){
  assertEquals("https://control.example.com",prefs().getString("server",null));assertEquals(network,prefs().getString("network",null));
  assertEquals("fixture-saved-key",prefs().getString("authkey",null));assertTrue(prefs().getBoolean(MnetVpnService.JOINED_KEY,false));
 }

 // TalkBack reads a row by its description. Each Advanced row says what is in it, as its second line does,
 // and the Mnet switch says what it does, not only its name.
 @Test public void screenReadersHearWhatEachAdvancedRowAndTheMnetSwitchAreFor()throws Exception{
  assertEquals("Invite link. Join with a link from an admin",String.valueOf(button(R.id.invite_link_button).getContentDescription()));
  assertEquals("Manual setup. Server, network and join key",String.valueOf(button(R.id.manual_setup_button).getContentDescription()));
  assertEquals("Technical details. Address, key and connection",String.valueOf(button(R.id.technical_details_button).getContentDescription()));
  assertEquals("Advanced. Invite link, manual setup, technical details",String.valueOf(button(R.id.advanced_button).getContentDescription()));
  assertEquals("Connect to your team's devices",String.valueOf(button(R.id.power_switch).getContentDescription()));
 }
 @Test public void showsThisPhonesNameAndWorkspace()throws Exception{
  assertEquals("Not in a workspace yet",((TextView)activity.findViewById(R.id.settings_workspace)).getText().toString());
  assertFalse("Sign out offered with nothing to sign out of",visible(button(R.id.leave_network_button)));
  joinedTo("net_fixture",true);
  assertEquals("Priya's Galaxy",((TextView)activity.findViewById(R.id.settings_device_name)).getText().toString());
  assertEquals("Fintex",((TextView)activity.findViewById(R.id.settings_workspace)).getText().toString());
  assertTrue(button(R.id.switch_workspace_button).isClickable());assertTrue(visible(button(R.id.leave_network_button)));
  assertEquals("Sign out\n",words(button(R.id.leave_network_button)));
  button(R.id.switch_workspace_button).performClick();
  Intent main=Shadows.shadowOf(activity).getNextStartedActivity();assertEquals(MainActivity.ACTION_SWITCH_WORKSPACE,main.getAction());
  // An invite network has no workspace to switch.
  joinedTo("home",false);
  assertEquals("home",((TextView)activity.findViewById(R.id.settings_workspace)).getText().toString());
  assertFalse("an invite network offered to switch workspace",button(R.id.switch_workspace_button).isClickable());
 }
 // The off switch lives here. Off stops the connection; on goes back to the home page, which starts it.
 @Test public void theOffSwitchStopsAndStartsMnet()throws Exception{
  Switch power=activity.findViewById(R.id.power_switch);
  assertFalse(power.isEnabled());
  joinedTo("net_fixture",true);MnetVpnService.alive=true;restart();
  power=activity.findViewById(R.id.power_switch);
  assertTrue(power.isChecked());assertTrue(power.isEnabled());
  power.setChecked(false);idle();
  assertTrue(prefs().getBoolean(MultiesClient.OFF_KEY,false));
  Intent stop=Shadows.shadowOf(activity).getNextStartedService();assertEquals("disconnect",stop.getAction());
  assertTrue(text("powerHint"),text("powerHint").contains("Mnet is off"));
  power.setChecked(true);idle();
  assertFalse(prefs().contains(MultiesClient.OFF_KEY));
  Intent on=Shadows.shadowOf(activity).getNextStartedActivity();assertEquals(MainActivity.ACTION_TURN_ON,on.getAction());
 }
 @Test public void anAlwaysOnConnectionCannotBeSwitchedOffHere()throws Exception{
  joinedTo("net_fixture",true);MnetVpnService.alive=true;MnetVpnService.lastAlwaysOn=true;MnetVpnService.lastStatus="{\"status\":\"up\"}";restart();
  Switch power=activity.findViewById(R.id.power_switch);
  assertFalse("Mnet offers to stop a connection Android controls",power.isEnabled());
  assertEquals("Android Settings controls this always-on connection.",text("powerHint"));
 }
 // Under Advanced: this phone's screen goes to viewers as video unless it is turned off here, for a
 // viewer whose screen stays black. The choice is kept, and the sharing service reads it at each start.
 @Test public void sendScreenAsVideoIsOnUntilTurnedOffUnderAdvanced()throws Exception{
  Switch video=activity.findViewById(R.id.screen_video_switch);
  assertNotNull(video);assertTrue("off by default",video.isChecked());assertTrue(HostSessionService.sendsVideo(activity));
  assertEquals("Send screen as video",String.valueOf(video.getContentDescription()));
  assertFalse("on the main page",visible(video));
  button(R.id.advanced_button).performClick();idle();
  assertTrue("not under Advanced",visible(video));
  video.setChecked(false);idle();
  assertFalse(prefs().getBoolean(HostSessionService.VIDEO_KEY,true));assertFalse(HostSessionService.sendsVideo(activity));
  restart();video=activity.findViewById(R.id.screen_video_switch);
  assertFalse("turned off did not stay off",video.isChecked());
  video.setChecked(true);idle();
  assertTrue(HostSessionService.sendsVideo(activity));
 }
 @Test public void inviteLinkUnderAdvancedOpensTheInviteFieldOnlyOnAPhoneWithNoNetwork()throws Exception{
  button(R.id.invite_link_button).performClick();
  Intent open=Shadows.shadowOf(activity).getNextStartedActivity();assertEquals(MainActivity.ACTION_OPEN_INVITE,open.getAction());
  joinedTo("net_fixture",true);
  button(R.id.invite_link_button).performClick();idle();
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  assertTrue(message(latestDialog()),message(latestDialog()).startsWith("This phone is already in Fintex."));
 }
 // Typing a server, a network and a key is for the few who run their own. It waits behind one quiet button.
 @Test public void manualSetupIsCollapsedBehindOneSecondaryButton()throws Exception{
  android.view.View open=button(R.id.manual_setup_button);
  assertTrue(words(open).startsWith("Manual setup\n"));
  for(int id:new int[]{R.id.server_url,R.id.network_name,R.id.auth_key,R.id.device_name})assertFalse(visible(activity.findViewById(id)));
  open.performClick();
  String shown=shownText(activity);
  for(String label:new String[]{"Control server URL","Network name","Auth key","This device name","Connect with these details"})assertTrue(label+" missing",shown.contains(label));
  open.performClick();assertFalse(visible(activity.findViewById(R.id.server_url)));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertFalse(prefs().contains("network"));
 }
 @Test public void manualFormNamesTheMissingDetailWithoutConnecting()throws Exception{
  button(R.id.manual_setup_button).performClick();
  ((EditText)activity.findViewById(R.id.server_url)).setText("");
  Button go=(Button)field("manualConnect");go.performClick();
  assertEquals("Enter your control server URL",String.valueOf(((EditText)activity.findViewById(R.id.server_url)).getError()));
  ((EditText)activity.findViewById(R.id.server_url)).setText("https://control.example.com");go.performClick();
  assertEquals("Enter your network name",String.valueOf(((EditText)activity.findViewById(R.id.network_name)).getError()));
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(PendingJoin.take());
 }
 // The details go to the home page in memory. Nothing is saved before the disclosure there.
 @Test public void connectWithTheseDetailsHandsThemToTheHomePageUnsaved()throws Exception{
  button(R.id.manual_setup_button).performClick();
  ((EditText)activity.findViewById(R.id.network_name)).setText("home");
  ((EditText)activity.findViewById(R.id.auth_key)).setText("fixture-manual-key");
  ((EditText)activity.findViewById(R.id.device_name)).setText("Maisy's Phone");
  ((Button)field("manualConnect")).performClick();
  Intent main=Shadows.shadowOf(activity).getNextStartedActivity();
  assertEquals(MainActivity.ACTION_MANUAL_JOIN,main.getAction());assertNull("the key was put in an Intent",main.getExtras());
  PendingJoin join=PendingJoin.take();assertNotNull(join);
  assertEquals("home",join.network);assertEquals("fixture-manual-key",join.key);assertEquals("maisy-s-phone",join.name);
  for(String key:new String[]{"server","network","authkey","name"})assertFalse(key+" was saved",prefs().contains(key));
 }
 @Test public void theKeyIsNotSavedWithThePageAndSurvivesRotation()throws Exception{
  button(R.id.manual_setup_button).performClick();
  ((EditText)activity.findViewById(R.id.auth_key)).setText("fixture-typed-key");
  assertFalse(savedState(controller).contains("fixture-typed-key"));
  recreate();
  assertTrue("the open form closed",visible(activity.findViewById(R.id.auth_key)));
  assertEquals("fixture-typed-key",((EditText)activity.findViewById(R.id.auth_key)).getText().toString());
 }
 @Test public void keyboardOrderIsExplicitAndDoneNeverConnects()throws Exception{
  EditText server=activity.findViewById(R.id.server_url),network=activity.findViewById(R.id.network_name),key=activity.findViewById(R.id.auth_key),name=activity.findViewById(R.id.device_name);
  assertEquals(R.id.network_name,server.getNextFocusForwardId());assertEquals(R.id.auth_key,network.getNextFocusForwardId());assertEquals(R.id.device_name,key.getNextFocusForwardId());
  assertEquals(android.view.inputmethod.EditorInfo.IME_ACTION_DONE,name.getImeOptions()&android.view.inputmethod.EditorInfo.IME_MASK_ACTION);
  name.onEditorAction(android.view.inputmethod.EditorInfo.IME_ACTION_DONE);
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void technicalDetailsStayClosedUntilAskedForAndShowEverything()throws Exception{
  MnetVpnService.lastStatus="{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"network\":\"home\",\"peers\":[{\"name\":\"office-laptop\",\"ipv4\":\"100.64.0.3\",\"online\":true},"
   +"{\"name\":\"tablet\",\"ipv4\":\"100.64.0.4\",\"online\":true,\"relay\":true},{\"name\":\"old-phone\",\"ipv4\":\"100.64.0.5\",\"online\":false}]}";
  restart();
  assertFalse(visible((android.view.View)field("status")));
  button(R.id.technical_details_button).performClick();
  String details=text("status");
  assertTrue(details,details.contains("Status: Connected"));assertTrue(details.contains("This device's Mnet address: 100.64.0.2"));
  assertTrue(details.contains("office-laptop, 100.64.0.3, direct connection"));assertTrue(details.contains("tablet, 100.64.0.4, relayed connection"));
  assertTrue(details.contains("old-phone, 100.64.0.5, offline"));assertPlain("technical details",details);
  recreate();assertTrue("open details closed on rotation",visible((android.view.View)field("status")));
 }
 @Test public void technicalDetailNeverShowsAnAddressThatCanCarryACredential()throws Exception{
  MnetVpnService.lastStatus="{\"status\":\"down\",\"failure\":\"server-unreachable\",\"last_error\":\"join: Post \\\"https://control.invalid/api/join?token=fixture-secret\\\": dial tcp: connection refused\"}";
  controller.pause().stop().destroy();start(new Intent().putExtra(SettingsActivity.EXTRA_DETAILS,true));
  String shown=text("technicalDetail")+text("status");
  assertTrue(shown,shown.contains("connection refused"));
  assertFalse(shown.contains("fixture-secret")||shown.contains("control.invalid"));
 }
 @Test public void approvalDetailsOpenFromTheHomePage()throws Exception{
  MnetVpnService.lastStatus="{\"status\":\"waiting-approval\",\"approval_url\":\"https://example.invalid/device/fixture\"}";
  controller.pause().stop().destroy();start(new Intent().putExtra(SettingsActivity.EXTRA_DETAILS,true));
  assertTrue(text("status").contains("Approve this device:\nhttps://example.invalid/device/fixture"));
 }
 private android.app.AlertDialog openPeerDialog(){
  button(R.id.technical_details_button).performClick();
  button(R.id.view_peer_button).performClick();idle();return latestDialog();
 }
 @Test public void peerDialogNeedsAddressAndDoesNotStartUntilExplicitConnect(){
  android.app.AlertDialog dialog=openPeerDialog();
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  assertTrue(dialog.isShowing());assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  EditText input=findInput(dialog.getWindow().getDecorView());input.setText("100.64.0.3");
  dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  Intent view=Shadows.shadowOf(activity).getNextStartedActivity();assertEquals("100.64.0.3",view.getStringExtra("peer_ip"));
  assertFalse(view.hasExtra("peer_name"));assertEquals(ViewerActivity.class.getName(),view.getComponent().getClassName());
 }
 @Test public void peerDialogRefusesWhatCannotBeADeviceAndKeepsWhatWasTyped(){
  android.app.AlertDialog dialog=openPeerDialog();EditText input=findInput(dialog.getWindow().getDecorView());
  for(String typed:new String[]{"hello world","192.168.1.5","100.128.0.1","100.63.255.255","100.64.0.999","100.64.0","1.2.3.4.5","http://100.64.0.3","100.64.0.3:7474","-laptop","laptop-","Office_Laptop","fe80::1"}){
   input.setText(typed);dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();idle();
   assertNull("started a session to \""+typed+"\"",Shadows.shadowOf(activity).getNextStartedActivity());
   assertTrue(dialog.isShowing());assertNotNull(input.getError());assertEquals(typed,input.getText().toString());
  }
  input.setText(" 100.127.255.254 ");dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  assertEquals("100.127.255.254",Shadows.shadowOf(activity).getNextStartedActivity().getStringExtra("peer_ip"));assertFalse(dialog.isShowing());
 }
 @Test public void peerDialogAcceptsTheNameOfADeviceOnTheNetwork(){
  MnetVpnService.lastStatus="{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":[{\"name\":\"office-laptop\",\"ipv4\":\"100.64.0.7\",\"online\":true},{\"name\":\"tablet\",\"ipv4\":\"not-an-address\",\"online\":true}]}";
  android.app.AlertDialog dialog=openPeerDialog();EditText input=findInput(dialog.getWindow().getDecorView());
  for(String unknown:new String[]{"kitchen-tv","tablet"}){
   input.setText(unknown);dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
   assertNull(Shadows.shadowOf(activity).getNextStartedActivity());assertTrue(String.valueOf(input.getError()).contains(unknown));
  }
  input.setText("Office-Laptop ");dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  Intent view=Shadows.shadowOf(activity).getNextStartedActivity();
  assertEquals("100.64.0.7",view.getStringExtra("peer_ip"));assertEquals("office-laptop",view.getStringExtra("peer_name"));
 }
 @Test public void openPeerDialogAndItsTextSurviveRecreation(){
  android.app.AlertDialog dialog=openPeerDialog();findInput(dialog.getWindow().getDecorView()).setText("100.64.0.");
  recreate();android.app.AlertDialog restored=latestDialog();assertNotSame(dialog,restored);assertTrue(restored.isShowing());
  assertEquals("100.64.0.",findInput(restored.getWindow().getDecorView()).getText().toString());
 }
 @Test public void privacySupportRequiresUserActionAndDoesNotAttachSecrets(){
  button(R.id.privacy_support_button).performClick();
  android.app.AlertDialog dialog=latestDialog();String m=message(dialog);
  assertTrue(m.contains("contact@fintex.au"));assertTrue(m.contains("Disconnecting does not delete"));assertTrue(m.contains("Google and Cloudflare STUN"));
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  click(dialog,android.app.AlertDialog.BUTTON_POSITIVE);
  Intent email=Shadows.shadowOf(activity).getNextStartedActivity();
  assertEquals(Intent.ACTION_SENDTO,email.getAction());assertEquals("mailto:contact@fintex.au",email.getDataString());assertNull(email.getExtras());
 }
 @Test public void privacyPolicyOpensOnlyThePublicNotice(){
  button(R.id.privacy_support_button).performClick();
  click(latestDialog(),android.app.AlertDialog.BUTTON_NEUTRAL);
  Intent policy=Shadows.shadowOf(activity).getNextStartedActivity();
  assertEquals("https://multies.si/mnet/privacy",policy.getDataString());assertNull(policy.getExtras());assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void openPrivacyNoticeSurvivesRecreation(){
  button(R.id.privacy_support_button).performClick();android.app.AlertDialog first=latestDialog();
  recreate();android.app.AlertDialog restored=latestDialog();assertNotSame(first,restored);assertTrue(restored.isShowing());
  assertEquals("Privacy and support",title(restored));
 }
 // Leaving, now Sign out.
 private final java.util.concurrent.atomic.AtomicInteger leaveCalls=new java.util.concurrent.atomic.AtomicInteger();
 private volatile boolean leaveFails;
 private volatile java.util.concurrent.CountDownLatch leaveHeld;
 private void engine(){
  mobile.Mobile.factory=()->new mobile.Node(){@Override public void leave()throws Exception{
   leaveCalls.incrementAndGet();
   MnetVpnService.events.add(android.os.Looper.myLooper()==android.os.Looper.getMainLooper()?"leave on the main thread":"leave");
   java.util.concurrent.CountDownLatch held=leaveHeld;if(held!=null)held.await(10,java.util.concurrent.TimeUnit.SECONDS);
   if(leaveFails)throw new Exception("fixture: remove https://control.example.com/?k=mnet_fixture-not-for-the-screen: permission denied");
  }};
 }
 private void leaveEnds()throws Exception{
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(LeaveNetwork.leaving()&&System.nanoTime()<end){idle();Thread.sleep(2);}
  assertFalse("leaving never ended",LeaveNetwork.leaving());idle();
 }
 private android.app.AlertDialog tapSignOut(){
  android.app.AlertDialog before=latestDialog();button(R.id.leave_network_button).performClick();idle();
  android.app.AlertDialog answer=latestDialog();assertNotSame("the tap was not answered",before,answer);assertTrue(answer.isShowing());return answer;
 }
 @Test public void signOutAsksOnceAndCancelChangesNothing()throws Exception{
  engine();joinedTo("home",false);
  android.app.AlertDialog asked=tapSignOut();
  assertEquals("Leave home?",title(asked));
  assertEquals("This phone will stop being part of it. To come back you will need a new invite.",message(asked));
  assertEquals("Leave",label(asked,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("Cancel",label(asked,android.app.AlertDialog.BUTTON_NEGATIVE));
  click(asked,android.app.AlertDialog.BUTTON_NEGATIVE);
  assertFalse(LeaveNetwork.leaving());assertEquals(0,leaveCalls.get());membershipIntact("home");
  android.app.AlertDialog again=tapSignOut();recreate();
  android.app.AlertDialog restored=latestDialog();assertNotSame(again,restored);assertTrue(restored.isShowing());
  assertEquals("Leave home?",title(restored));assertEquals(0,leaveCalls.get());
  // A Multies workspace is signed out of.
  joinedTo("net_fixture",true);
  android.app.AlertDialog multies=tapSignOut();
  assertEquals("Sign out of Fintex?",title(multies));
  assertEquals("This phone will be removed from Fintex. To come back, continue with Multies again.",message(multies));
  assertEquals("Sign out",label(multies,android.app.AlertDialog.BUTTON_POSITIVE));
 }
 @Test public void signingOutStopsTheConnectionRemovesTheMembershipAndGoesToWelcome()throws Exception{
  engine();joinedTo("net_fixture",true);MnetVpnService.alive=true;MnetVpnService.lastStatus="{\"status\":\"up\"}";
  prefs().edit().putBoolean(MultiesClient.OFF_KEY,false).putInt(MnetVpnService.RUN_MARK_KEY,7).commit();
  leaveHeld=new java.util.concurrent.CountDownLatch(1);
  click(tapSignOut(),android.app.AlertDialog.BUTTON_POSITIVE);
  assertTrue(LeaveNetwork.leaving());
  assertTrue(text("leavingNote"),text("leavingNote").contains("Removing this phone from Fintex"));
  assertFalse(button(R.id.leave_network_button).isEnabled());
  Intent stop=Shadows.shadowOf(activity).getNextStartedService();assertEquals("disconnect",stop.getAction());
  leaveHeld.countDown();leaveEnds();
  assertEquals(java.util.Arrays.asList("await-stopped","leave"),MnetVpnService.events);assertEquals(1,leaveCalls.get());
  for(String gone:new String[]{"server","network","authkey","name","exitnode",MnetVpnService.JOINED_KEY,"needs_invite",MultiesClient.MULTIES_KEY,
    MultiesClient.WORKSPACE_KEY,MultiesClient.LABEL_KEY,MultiesClient.OFF_KEY})assertFalse(gone+" was kept",prefs().contains(gone));
  assertTrue(prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));assertEquals(7,prefs().getInt(MnetVpnService.RUN_MARK_KEY,0));
  assertNull(MnetVpnService.lastStatus);
  Intent welcome=Shadows.shadowOf(activity).getNextStartedActivity();assertEquals(MainActivity.class.getName(),welcome.getComponent().getClassName());
  assertTrue(activity.isFinishing());
 }
 @Test public void aSignOutThatFailsSaysSoAndKeepsTheMembership()throws Exception{
  engine();leaveFails=true;joinedTo("home",false);
  click(tapSignOut(),android.app.AlertDialog.BUTTON_POSITIVE);leaveEnds();
  android.app.AlertDialog told=latestDialog();
  assertEquals("Mnet could not finish signing out, so this phone is still in home. Tap Sign out to try again.",message(told));
  assertFalse(everythingOnScreen(activity,told).contains("mnet_"));membershipIntact("home");
  leaveFails=false;click(told,android.app.AlertDialog.BUTTON_POSITIVE);
  click(tapSignOut(),android.app.AlertDialog.BUTTON_POSITIVE);leaveEnds();assertEquals(2,leaveCalls.get());assertFalse(prefs().contains("network"));
 }
 @Test public void anAlwaysOnConnectionMustBeTurnedOffInAndroidSettingsBeforeSigningOut()throws Exception{
  engine();joinedTo("home",false);MnetVpnService.alive=true;MnetVpnService.lastAlwaysOn=true;MnetVpnService.lastStatus="{\"status\":\"up\"}";restart();
  android.app.AlertDialog told=tapSignOut();
  assertEquals("Android Settings controls this always-on connection. Turn off Always-on VPN for Mnet in Android Settings, then tap Sign out again.",message(told));
  click(told,android.app.AlertDialog.BUTTON_POSITIVE);
  assertFalse(LeaveNetwork.leaving());assertEquals(0,leaveCalls.get());membershipIntact("home");
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
  // A connection that does not stop, whatever keeps it, is never left behind half removed.
  MnetVpnService.lastAlwaysOn=false;restart();MnetVpnService.stops=false;
  click(tapSignOut(),android.app.AlertDialog.BUTTON_POSITIVE);leaveEnds();
  assertEquals("Mnet could not stop the connection, so this phone is still in home. If Always-on VPN is on for Mnet in Android Settings, turn it off, then tap Sign out again.",message(latestDialog()));
  assertEquals(0,leaveCalls.get());membershipIntact("home");
 }
 @Test public void settingsUsePlainWordsOutsideAdvanced()throws Exception{
  joinedTo("net_fixture",true);
  StringBuilder words=new StringBuilder();collectText(activity.findViewById(android.R.id.content),words);
  assertPlain("settings",words.toString());
  noConnectButton(activity);
 }
}
