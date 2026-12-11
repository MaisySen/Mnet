package au.fintex.mnet;
import android.content.*;
import android.widget.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

// Actual Activity code, simulated framework, resource placeholders and fake VPN endpoint.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={24,25,26,33})
public class MainActivityTest {
 private ActivityController<MainActivity> controller;
 private MainActivity activity;
 @Before public void create(){controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();((EditText)activity.findViewById(R.id.server_url)).setText("https://fixture.invalid");((EditText)activity.findViewById(R.id.network_name)).setText("fixture-network");}
 @After public void destroy(){controller.pause().stop().destroy();org.robolectric.shadows.ShadowVpnService.setPrepareResult(new Intent());}
 // Android returns no consent Intent once this app already holds VPN permission.
 private void vpnAlreadyPermitted(){org.robolectric.shadows.ShadowVpnService.setPrepareResult(null);}
 private Object field(String name)throws Exception{java.lang.reflect.Field f=MainActivity.class.getDeclaredField(name);f.setAccessible(true);return f.get(activity);}
 private void status(String state,boolean always)throws Exception{
  BroadcastReceiver receiver=(BroadcastReceiver)field("statusReceiver");
  receiver.onReceive(activity,new Intent(MnetVpnService.ACTION_STATUS).putExtra(MnetVpnService.EXTRA_STATUS,"{\"status\":\""+state+"\"}").putExtra(MnetVpnService.EXTRA_ALWAYS_ON,always));
 }
 @Test public void statusDetailsActionOnlyFocusesExistingDetails()throws Exception{
  Button action=(Button)field("detailsAction");assertEquals(android.view.View.GONE,action.getVisibility());
  status("waiting-approval",false);assertEquals("View approval details",action.getText().toString());
  action.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertTrue(((TextView)field("detailsHeading")).hasFocus());
  assertTrue((Boolean)field("connected"));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  BroadcastReceiver receiver=(BroadcastReceiver)field("statusReceiver");
  receiver.onReceive(activity,new Intent(MnetVpnService.ACTION_STATUS).putExtra(MnetVpnService.EXTRA_STATUS,"{\"status\":\"down\",\"last_error\":\"Fixture unavailable\"}"));
  assertEquals("View error details",action.getText().toString());
  assertFalse((Boolean)field("connected"));
  status("up",false);assertEquals("View connection details",action.getText().toString());
 }
 @Test public void emptySetupRevealsFormWithoutConsentSavingOrService()throws Exception{
  ((EditText)activity.findViewById(R.id.network_name)).setText("");
  ((Button)activity.findViewById(R.id.connect_button)).performClick();
  assertEquals(android.view.View.VISIBLE,((android.view.View)field("setupCard")).getVisibility());
  assertNotNull(((EditText)activity.findViewById(R.id.network_name)).getError());
  assertFalse(activity.getSharedPreferences("mnet",0).contains("network"));
  assertFalse(activity.getSharedPreferences("mnet",0).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void keyboardOrderIsExplicitAndDoneNeverConnects()throws Exception{
  int[] ids={R.id.server_url,R.id.network_name,R.id.auth_key,R.id.device_name};
  for(int i=0;i<ids.length-1;i++){
   EditText input=activity.findViewById(ids[i]);
   assertEquals(ids[i+1],input.getNextFocusForwardId());
   assertEquals(android.view.inputmethod.EditorInfo.IME_ACTION_NEXT,input.getImeOptions()&android.view.inputmethod.EditorInfo.IME_MASK_ACTION);
  }
  EditText last=activity.findViewById(R.id.device_name);
  assertEquals(android.view.inputmethod.EditorInfo.IME_ACTION_DONE,last.getImeOptions()&android.view.inputmethod.EditorInfo.IME_MASK_ACTION);
  last.onEditorAction(android.view.inputmethod.EditorInfo.IME_ACTION_DONE);
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
  assertFalse(activity.getSharedPreferences("mnet",0).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  assertFalse(activity.getSharedPreferences("mnet",0).contains("network"));
 }
 // Sending internet traffic through another device does not exist. Nothing on the page asks about it.
 @Test public void noFieldAsksAboutInternetThroughAnotherDeviceAndTheSavedValueIsEmptied()throws Exception{
  ((Button)field("setupToggle")).performClick();
  StringBuilder page=new StringBuilder();collectText(activity.findViewById(android.R.id.content),page);
  assertFalse(page.toString(),page.toString().contains("through another device"));
  assertFalse(page.toString(),page.toString().contains("last field"));
  int inputs=0;for(android.view.View v:all(activity.findViewById(android.R.id.content)))if(v instanceof EditText)inputs++;
  assertEquals("the setup form has a field beyond server, network, key and name",4,inputs);
  // A value an earlier build saved would stop the VPN service from starting.
  activity.getSharedPreferences("mnet",0).edit().putString("exitnode","left-by-an-earlier-build").commit();
  acceptDisclosure();vpnAlreadyPermitted();((Button)activity.findViewById(R.id.connect_button)).performClick();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  assertEquals("",activity.getSharedPreferences("mnet",0).getString("exitnode",null));
 }
 private static java.util.List<android.view.View> all(android.view.View root){
  java.util.List<android.view.View> out=new java.util.ArrayList<>();out.add(root);
  if(root instanceof android.view.ViewGroup){android.view.ViewGroup g=(android.view.ViewGroup)root;for(int i=0;i<g.getChildCount();i++)out.addAll(all(g.getChildAt(i)));}
  return out;
 }
 // Typing a server, a network and a key is for the few who run their own. It waits behind one quiet button.
 @Test public void manualSetupIsCollapsedBehindOneSecondaryButton()throws Exception{
  Button open=(Button)field("setupToggle");
  assertEquals("Advanced: set up manually",open.getText().toString());
  assertNotEquals(android.view.View.VISIBLE,((android.view.View)field("setupCard")).getVisibility());
  for(int id:new int[]{R.id.server_url,R.id.network_name,R.id.auth_key,R.id.device_name})assertFalse(activity.findViewById(id).isShown());
  StringBuilder closed=new StringBuilder();collectShownText(activity.findViewById(android.R.id.content),closed);
  for(String gone:new String[]{"Manual setup for this development build","Multies sign-in","Connection settings","Control server URL","Auth key"})
   assertFalse("\""+gone+"\" is on the page before anyone asked for it: "+closed,closed.toString().contains(gone));
  open.performClick();
  assertEquals(android.view.View.VISIBLE,((android.view.View)field("setupCard")).getVisibility());
  assertEquals("Hide manual setup",open.getText().toString());
  StringBuilder shown=new StringBuilder();collectShownText(activity.findViewById(android.R.id.content),shown);
  for(String label:new String[]{"Control server URL","Network name","Auth key","This device name","Connect with these details"})assertTrue(label+" missing from: "+shown,shown.toString().contains(label));
  for(String gone:new String[]{"Manual setup for this development build","Multies sign-in","Leave the last field"})assertFalse(shown.toString(),shown.toString().contains(gone));
  open.performClick();assertNotEquals(android.view.View.VISIBLE,((android.view.View)field("setupCard")).getVisibility());
  assertEquals("Advanced: set up manually",open.getText().toString());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertFalse(activity.getSharedPreferences("mnet",0).contains("network"));
 }
 private static void collectShownText(android.view.View view,StringBuilder out){
  if(view.getVisibility()!=android.view.View.VISIBLE)return;
  if(view instanceof TextView)out.append(((TextView)view).getText()).append('\n');
  if(view instanceof android.view.ViewGroup){android.view.ViewGroup group=(android.view.ViewGroup)view;for(int i=0;i<group.getChildCount();i++)collectShownText(group.getChildAt(i),out);}
 }
 // The form's own button says which detail is missing. It saves nothing and starts nothing.
 @Test public void manualFormNamesTheMissingDetailWithoutConnecting()throws Exception{
  ((Button)field("setupToggle")).performClick();
  for(int id:new int[]{R.id.network_name,R.id.server_url}){
   EditText missing=activity.findViewById(id);String before=missing.getText().toString();missing.setText(" ");
   ((Button)field("manualConnect")).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertTrue(missing.hasFocus());assertNotNull(missing.getError());
   assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
   assertFalse(activity.getSharedPreferences("mnet",0).contains("network"));
   missing.setText(before);
  }
  ((Button)field("manualConnect")).performClick();
  assertEquals("VPN data disclosure",Shadows.shadowOf(latestDialog()).getTitle().toString());
 }
 // The section these sentences used to point at has another name now.
 @Test public void failureAdviceNamesOnlyPlacesThatExist()throws Exception{
  for(String code:new String[]{"server-unreachable","timeout","device-refused","key-rejected","network-not-found","approval-denied","server-busy","server-error","request-rejected"}){
   String advice=MainActivity.failureText(code);
   assertFalse(code+": "+advice,advice.contains("Connection settings"));
  }
  assertTrue(MainActivity.failureText("network-not-found"),MainActivity.failureText("network-not-found").contains("Advanced: set up manually"));
  assertTrue(MainActivity.failureText("request-rejected"),MainActivity.failureText("request-rejected").contains("Advanced: set up manually"));
 }
 @Test public void incompleteSetupFocusesMissingFieldWithoutConnecting()throws Exception{
  EditText missing=activity.findViewById(R.id.network_name);missing.setText("");
  activity.findViewById(R.id.connect_button).performClick();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertTrue(missing.hasFocus());assertNotNull(missing.getError());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void peerDialogNeedsAddressAndDoesNotStartUntilExplicitConnect(){
  activity.findViewById(R.id.view_peer_button).performClick();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog dialog=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  assertTrue(dialog.isShowing());assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  android.widget.EditText input=findInput(dialog.getWindow().getDecorView());assertNotNull(input);input.setText("100.64.0.3");
  dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  Intent view=Shadows.shadowOf(activity).getNextStartedActivity();assertEquals("100.64.0.3",view.getStringExtra("peer_ip"));
  assertEquals(ViewerActivity.class.getName(),view.getComponent().getClassName());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 private android.app.AlertDialog openPeerDialog(){
  activity.findViewById(R.id.view_peer_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  return org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
 }
 // The engine dials only an address inside the private network's own range.
 @Test public void peerDialogRefusesWhatCannotBeADeviceAndKeepsWhatWasTyped(){
  android.app.AlertDialog dialog=openPeerDialog();android.widget.EditText input=findInput(dialog.getWindow().getDecorView());
  for(String typed:new String[]{"hello world","192.168.1.5","100.128.0.1","100.63.255.255","100.64.0.999","100.64.0","1.2.3.4.5","http://100.64.0.3","100.64.0.3:7474","-laptop","laptop-","Office_Laptop","fe80::1"}){
   input.setText(typed);dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertNull("started a session to \""+typed+"\"",Shadows.shadowOf(activity).getNextStartedActivity());
   assertTrue("dialog closed on \""+typed+"\"",dialog.isShowing());
   assertNotNull("no inline error for \""+typed+"\"",input.getError());
   assertEquals("typed text was lost",typed,input.getText().toString());
  }
  // Correcting the text clears the complaint about the old text.
  input.setText("100.64.0.3");assertNull(input.getError());
  input.setText(" 100.127.255.254 ");dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  assertEquals("100.127.255.254",Shadows.shadowOf(activity).getNextStartedActivity().getStringExtra("peer_ip"));assertFalse(dialog.isShowing());
 }
 // People know their devices by name. The latest status lists the names on the network.
 @Test public void peerDialogAcceptsTheNameOfADeviceOnTheNetwork(){
  try{
   MnetVpnService.lastStatus="{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":[{\"name\":\"office-laptop\",\"ipv4\":\"100.64.0.7\",\"online\":true},{\"name\":\"tablet\",\"ipv4\":\"not-an-address\",\"online\":true}]}";
   android.app.AlertDialog dialog=openPeerDialog();android.widget.EditText input=findInput(dialog.getWindow().getDecorView());
   for(String unknown:new String[]{"kitchen-tv","tablet"}){
    input.setText(unknown);dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
    assertNull(Shadows.shadowOf(activity).getNextStartedActivity());assertTrue(dialog.isShowing());
    assertTrue(String.valueOf(input.getError()),String.valueOf(input.getError()).contains(unknown));assertEquals(unknown,input.getText().toString());
   }
   input.setText("Office-Laptop ");dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
   Intent view=Shadows.shadowOf(activity).getNextStartedActivity();assertNotNull("a device on the network could not be chosen by name",view);
   assertEquals("100.64.0.7",view.getStringExtra("peer_ip"));assertEquals(ViewerActivity.class.getName(),view.getComponent().getClassName());
  }finally{MnetVpnService.lastStatus=null;}
 }
 private android.app.AlertDialog latestDialog(){return org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();}
 private void recreate(){controller.recreate();activity=controller.get();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();}
 // Rotation, a fold or a font-size change recreates the page. A dialog in use must come back.
 @Test public void openPeerDialogAndItsTextSurviveRecreation(){
  android.app.AlertDialog first=openPeerDialog();findInput(first.getWindow().getDecorView()).setText("office-lap");
  recreate();
  android.app.AlertDialog restored=latestDialog();
  assertNotSame("the device dialog was lost on recreation",first,restored);assertTrue(restored.isShowing());
  assertFalse("the old page kept its dialog window",first.isShowing());
  assertEquals("View another device",Shadows.shadowOf(restored).getTitle().toString());
  assertEquals("typed text was lost on recreation","office-lap",findInput(restored.getWindow().getDecorView()).getText().toString());
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  restored.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  recreate();assertSame("a dialog that was closed came back",restored,latestDialog());assertFalse(restored.isShowing());
 }
 @Test public void openPrivacyNoticeSurvivesRecreationAndAClosedOneStaysClosed(){
  ((Button)activity.findViewById(R.id.privacy_support_button)).performClick();android.app.AlertDialog first=latestDialog();
  recreate();
  android.app.AlertDialog restored=latestDialog();
  assertNotSame("the privacy notice was lost on recreation",first,restored);assertTrue(restored.isShowing());assertFalse(first.isShowing());
  assertEquals("Privacy and support",Shadows.shadowOf(restored).getTitle().toString());
  assertNull("restoring must not open email or a browser",Shadows.shadowOf(activity).getNextStartedActivity());
  restored.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  recreate();assertSame(restored,latestDialog());assertFalse(restored.isShowing());
 }
 @Test public void openVpnDisclosureSurvivesRecreationWithoutAgreeingForThePerson(){
  ((Button)activity.findViewById(R.id.connect_button)).performClick();android.app.AlertDialog first=latestDialog();
  assertEquals("VPN data disclosure",Shadows.shadowOf(first).getTitle().toString());
  recreate();
  android.app.AlertDialog restored=latestDialog();
  assertNotSame("the VPN disclosure was lost on recreation",first,restored);assertTrue(restored.isShowing());assertFalse(first.isShowing());
  assertEquals("VPN data disclosure",Shadows.shadowOf(restored).getTitle().toString());
  assertFalse(activity.getSharedPreferences("mnet",0).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  restored.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertTrue("Agree on the restored disclosure did nothing",activity.getSharedPreferences("mnet",0).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
 }
 private android.widget.EditText findInput(android.view.View v){
  if(v instanceof android.widget.EditText)return (android.widget.EditText)v;
  if(v instanceof android.view.ViewGroup){android.view.ViewGroup g=(android.view.ViewGroup)v;for(int i=0;i<g.getChildCount();i++){android.widget.EditText input=findInput(g.getChildAt(i));if(input!=null)return input;}}
  return null;
 }
 @Test public void managedStatesDisableDisconnectAndExplainSettings()throws Exception{
  Button toggle=activity.findViewById(R.id.connect_button);
  for(String state:new String[]{"up","joining","waiting-approval"}){
   status(state,true);assertFalse(toggle.isEnabled());assertTrue(((TextView)field("status")).getText().toString().contains("Android Settings controls disconnect"));
   // Invoke the handler as a stale click, independent of disabled View enforcement.
   java.lang.reflect.Method m=MainActivity.class.getDeclaredMethod("onToggle");m.setAccessible(true);m.invoke(activity);
   assertNull(Shadows.shadowOf(activity).getNextStartedService());assertTrue((Boolean)field("connected"));
  }
 }
 @Test public void modeRefreshRestoresManualDisconnect()throws Exception{
  status("up",true);status("up",false);Button toggle=activity.findViewById(R.id.connect_button);assertTrue(toggle.isEnabled());
  assertFalse(((TextView)field("status")).getText().toString().contains("Android Settings controls disconnect"));
  toggle.performClick();Intent stop=Shadows.shadowOf(activity).getNextStartedService();assertNotNull(stop);assertEquals("disconnect",stop.getAction());assertFalse((Boolean)field("connected"));
 }
 @Test public void downStateLeavesConnectAvailableEvenWhenManaged()throws Exception{
  status("up",true);status("down",true);assertTrue(((Button)activity.findViewById(R.id.connect_button)).isEnabled());assertFalse((Boolean)field("connected"));assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void vpnDisclosureDeclineAndCancelDoNotSaveOrStart() {
  ((EditText)activity.findViewById(R.id.auth_key)).setText("fixture-not-to-save");
  Button connect=activity.findViewById(R.id.connect_button);connect.performClick();
  android.app.AlertDialog first=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
  String text=Shadows.shadowOf(first).getMessage().toString();
  assertTrue(text.contains("DNS names outside .mnet"));assertTrue(text.contains("queries from other apps"));assertTrue(text.contains("Google and Cloudflare STUN"));
  assertFalse(activity.getSharedPreferences("mnet",0).contains("authkey"));
  first.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();
  assertFalse(activity.getSharedPreferences("mnet",0).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  connect.performClick();android.app.AlertDialog reopened=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();assertNotSame(first,reopened);reopened.cancel();
  assertFalse(activity.getSharedPreferences("mnet",0).contains("authkey"));assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void vpnDisclosureAgreePersistsOnlyAfterExplicitAction() {
  ((Button)activity.findViewById(R.id.connect_button)).performClick();
  assertFalse(activity.getSharedPreferences("mnet",0).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog().getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertTrue(activity.getSharedPreferences("mnet",0).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  assertTrue(activity.getSharedPreferences("mnet",0).contains("server"));
 }
 // Found on an emulator against a real control plane: the phone's model was offered as the
 // device name, and the first join was refused for its spaces and capitals.
 @Test public void deviceNameIsOfferedAndSavedInTheFormTheNetworkAccepts() {
  String model=android.os.Build.MODEL;
  org.robolectric.util.ReflectionHelpers.setStaticField(android.os.Build.class,"MODEL","Pixel 8 Pro");
  ActivityController<MainActivity> fresh=Robolectric.buildActivity(MainActivity.class).create().start().resume();
  try{
   MainActivity opened=fresh.get();
   EditText name=(EditText)opened.findViewById(R.id.device_name);
   assertEquals("pixel-8-pro",name.getText().toString());
   ((EditText)opened.findViewById(R.id.server_url)).setText("https://fixture.invalid");
   ((EditText)opened.findViewById(R.id.network_name)).setText("fixture-network");
   name.setText("Maisy's Galaxy S24");
   ((Button)opened.findViewById(R.id.connect_button)).performClick();
   org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog().getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals("maisy-s-galaxy-s24",opened.getSharedPreferences("mnet",0).getString("name",null));
   assertEquals("maisy-s-galaxy-s24",name.getText().toString());
  }finally{
   fresh.pause().stop().destroy();
   org.robolectric.util.ReflectionHelpers.setStaticField(android.os.Build.class,"MODEL",model);
  }
 }
 @Test public void unsolicitedVpnPermissionResultCannotStartWithoutDisclosure() {
  activity.onActivityResult(1,android.app.Activity.RESULT_OK,null);
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 private void acceptDisclosure(){activity.getSharedPreferences("mnet",0).edit().putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).commit();}
 private String text(String name)throws Exception{return ((TextView)field(name)).getText().toString();}
 // The same button becomes Disconnect as soon as a connect is sent.
 @Test public void doubleTapOnConnectDoesNotImmediatelyDisconnect()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();Button toggle=activity.findViewById(R.id.connect_button);
  toggle.performClick();toggle.performClick();
  Intent first=Shadows.shadowOf(activity).getNextStartedService();assertNotNull(first);assertNull(first.getAction());
  assertNull("second tap of a double tap undid the connect",Shadows.shadowOf(activity).getNextStartedService());
  assertTrue((Boolean)field("connected"));
  android.os.SystemClock.sleep(1500);
  toggle.performClick();Intent stop=Shadows.shadowOf(activity).getNextStartedService();
  assertNotNull("a later deliberate tap must still disconnect",stop);assertEquals("disconnect",stop.getAction());
 }
 @Test public void doubleTapOnDisconnectDoesNotImmediatelyReconnect()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();status("up",false);Button toggle=activity.findViewById(R.id.connect_button);
  toggle.performClick();toggle.performClick();
  Intent stop=Shadows.shadowOf(activity).getNextStartedService();assertNotNull(stop);assertEquals("disconnect",stop.getAction());
  assertNull("second tap of a double tap restarted the VPN",Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void doubleTapOpensOnlyOneAndroidVpnPrompt()throws Exception{
  acceptDisclosure();Button toggle=activity.findViewById(R.id.connect_button);
  toggle.performClick();toggle.performClick();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  assertNull("second tap stacked another VPN permission prompt",Shadows.shadowOf(activity).getNextStartedActivityForResult());
  activity.onActivityResult(1,android.app.Activity.RESULT_CANCELED,null);
  toggle.performClick();assertNotNull("retry after refusal must ask again",Shadows.shadowOf(activity).getNextStartedActivityForResult());
 }
 // The engine keeps running after key expiry. The page must not offer a Connect that does nothing.
 @Test public void expiredKeyIsExplainedAndCanStillBeDisconnected()throws Exception{
  acceptDisclosure();status("key-expired",false);Button toggle=activity.findViewById(R.id.connect_button);
  assertEquals("Access expired",text("connectionTitle"));assertTrue(text("connectionHint").contains("administrator"));
  assertEquals("Disconnect",toggle.getText().toString());assertTrue(toggle.isEnabled());
  toggle.performClick();Intent stop=Shadows.shadowOf(activity).getNextStartedService();
  assertNotNull(stop);assertEquals("disconnect",stop.getAction());
 }
 @Test public void engineStartupStateIsShownAsConnecting()throws Exception{
  status("preparing",false);
  assertEquals("Connecting",text("connectionTitle"));assertEquals("Disconnect",((Button)activity.findViewById(R.id.connect_button)).getText().toString());
  assertTrue((Boolean)field("connected"));
 }
 // Status broadcasts are not delivered while another app or a system dialog is in front.
 @Test public void statusMissedWhilePausedIsReadAgainOnReturn()throws Exception{
  status("up",false);assertEquals("Connected",text("connectionTitle"));
  try{
   controller.pause();
   MnetVpnService.lastStatus="{\"status\":\"down\",\"last_error\":\"Fixture stopped while away\"}";MnetVpnService.lastAlwaysOn=false;
   controller.resume();
   assertEquals("stale success shown after returning","Not connected",text("connectionTitle"));
   assertFalse((Boolean)field("connected"));assertEquals("Connect",((Button)activity.findViewById(R.id.connect_button)).getText().toString());
   assertTrue(text("technicalDetail").contains("Fixture stopped while away"));
   controller.pause();MnetVpnService.lastStatus="{\"status\":\"up\"}";MnetVpnService.lastAlwaysOn=true;controller.resume();
   assertEquals("Connected",text("connectionTitle"));assertFalse(activity.findViewById(R.id.connect_button).isEnabled());
  }finally{MnetVpnService.lastStatus=null;MnetVpnService.lastAlwaysOn=false;}
 }
 // Returning from Android's VPN prompt resumes before the service has reported anything new.
 @Test public void olderCachedStatusDoesNotOverwriteAConnectJustRequested()throws Exception{
  acceptDisclosure();
  try{
   MnetVpnService.lastStatus="{\"status\":\"down\",\"last_error\":\"Earlier fixture failure\"}";
   controller.pause();activity.onActivityResult(1,android.app.Activity.RESULT_OK,null);controller.resume();
   assertEquals("Connecting",text("connectionTitle"));assertTrue((Boolean)field("connected"));
   status("joining",false);controller.pause();
   MnetVpnService.lastStatus="{\"status\":\"down\",\"last_error\":\"Join refused while away\"}";controller.resume();
   assertEquals("Not connected",text("connectionTitle"));assertTrue(text("technicalDetail").contains("Join refused while away"));
  }finally{MnetVpnService.lastStatus=null;}
 }
 @Test public void openSetupFormAndTypedDetailsSurviveRecreation()throws Exception{
  ((Button)field("setupToggle")).performClick();
  ((EditText)activity.findViewById(R.id.network_name)).setText("typed-before-rotation");
  controller.recreate();activity=controller.get();
  assertEquals("typed-before-rotation",((EditText)activity.findViewById(R.id.network_name)).getText().toString());
  assertEquals("setup form collapsed while it was being filled in",android.view.View.VISIBLE,((android.view.View)field("setupCard")).getVisibility());
  assertEquals("Hide manual setup",((Button)field("setupToggle")).getText().toString());
 }
 @Test public void refusedVpnPermissionIsExplainedAndRetryStaysAvailable()throws Exception{
  acceptDisclosure();
  activity.onActivityResult(1,android.app.Activity.RESULT_CANCELED,null);
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertFalse((Boolean)field("connected"));
  assertEquals("Not connected",text("connectionTitle"));
  assertTrue("refusal left no explanation",text("connectionHint").contains("VPN permission"));
  Button toggle=activity.findViewById(R.id.connect_button);assertTrue(toggle.isEnabled());assertEquals("Connect",toggle.getText().toString());
  // Android delivers the result just before the page resumes behind its prompt.
  try{
   MnetVpnService.lastStatus="{\"status\":\"down\"}";
   controller.pause();activity.onActivityResult(1,android.app.Activity.RESULT_CANCELED,null);controller.resume();
   assertTrue("explanation replaced as soon as the page returned",text("connectionHint").contains("VPN permission"));
   status("down",false);assertEquals("Connect when you are ready.",text("connectionHint"));
  }finally{MnetVpnService.lastStatus=null;}
 }
 // Android 13+ hides the VPN status notification and its Disconnect action until this is granted.
 @Test public void notificationPermissionIsRequestedOnceWithTheFirstConnect()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();Button toggle=activity.findViewById(R.id.connect_button);toggle.performClick();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  org.robolectric.shadows.ShadowActivity.PermissionsRequest request=Shadows.shadowOf(activity).getLastRequestedPermission();
  if(android.os.Build.VERSION.SDK_INT<33){assertNull("permission does not exist before Android 13",request);return;}
  assertNotNull("POST_NOTIFICATIONS is declared but never requested",request);
  assertArrayEquals(new String[]{"android.permission.POST_NOTIFICATIONS"},request.requestedPermissions);
  assertTrue(activity.getSharedPreferences("mnet",0).getBoolean("notifications_asked",false));
  controller.recreate();activity=controller.get();android.os.SystemClock.sleep(1500);
  status("down",false);((Button)activity.findViewById(R.id.connect_button)).performClick();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  assertNull("a declined request must not be repeated on every connect",Shadows.shadowOf(activity).getLastRequestedPermission());
 }
 private void statusJson(String json)throws Exception{
  ((BroadcastReceiver)field("statusReceiver")).onReceive(activity,new Intent(MnetVpnService.ACTION_STATUS).putExtra(MnetVpnService.EXTRA_STATUS,json));
 }
 private void openDetails()throws Exception{((Button)field("detailsAction")).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();}
 // The engine reports why it failed with a code (mobile/failure.go). Its own wording is for support.
 @Test public void engineFailuresAreExplainedInPlainWordsWithANextStep()throws Exception{
  String[][] cases={{"server-unreachable","could not reach"},{"timeout","too long"},{"device-refused","refused this device"},
   {"key-rejected","auth key was not accepted"},{"network-not-found","network with that name"},{"approval-denied","declined or removed"},
   {"server-busy","busy"},{"server-error","had a problem"},{"request-rejected","device name"},{"other","could not connect"},{"a-code-from-a-newer-engine","could not connect"}};
  for(String[] c:cases){
   statusJson("{\"status\":\"down\",\"failure\":\""+c[0]+"\",\"last_error\":\"join: control: fixture engine wording\"}");
   assertEquals("Not connected",text("connectionTitle"));
   assertTrue(c[0]+" is explained as: "+text("connectionHint"),text("connectionHint").contains(c[1]));
   assertTrue("no next step for "+c[0],text("connectionHint").contains("Connect"));
   assertTrue("details do not repeat the explanation for "+c[0],text("status").contains(c[1]));
   assertFalse("engine wording shown for "+c[0],text("status").contains("join:")||text("connectionHint").contains("join:"));
   assertNotEquals("engine wording open by default for "+c[0],android.view.View.VISIBLE,((TextView)field("technicalDetail")).getVisibility());
  }
  assertEquals("View error details",((Button)field("detailsAction")).getText().toString());
  openDetails();
  assertEquals("the engine's own wording must stay available for support",android.view.View.VISIBLE,((TextView)field("technicalDetail")).getVisibility());
  assertTrue(text("technicalDetail").contains("join: control: fixture engine wording"));
  // The same failure reported again keeps what the person opened. A new one starts closed.
  statusJson("{\"status\":\"down\",\"failure\":\"other\",\"last_error\":\"join: control: fixture engine wording\"}");
  assertEquals(android.view.View.VISIBLE,((TextView)field("technicalDetail")).getVisibility());
  statusJson("{\"status\":\"down\",\"failure\":\"other\",\"last_error\":\"a different fixture fault\"}");
  assertNotEquals(android.view.View.VISIBLE,((TextView)field("technicalDetail")).getVisibility());
  statusJson("{\"status\":\"down\"}");assertEquals("",text("technicalDetail"));assertEquals("Connect when you are ready.",text("connectionHint"));
 }
 @Test public void technicalDetailNeverShowsAnAddress()throws Exception{
  statusJson("{\"status\":\"down\",\"failure\":\"server-unreachable\",\"last_error\":\"join: Post \\\"https://control.invalid/api/join?token=fixture-secret\\\": dial tcp: connection refused\"}");
  openDetails();
  String shown=text("technicalDetail")+text("status")+text("connectionHint");
  assertTrue(shown,shown.contains("connection refused"));
  assertFalse("an address that can carry a credential is on the page",shown.contains("fixture-secret")||shown.contains("https://")||shown.contains("control.invalid"));
 }
 // Sentences the VPN service wrote for the person are shown as written, with nothing hidden behind them.
 @Test public void failureTheAppAlreadyExplainedIsShownAsWritten()throws Exception{
  for(String code:new String[]{"setup","vpn-refused","dns-unavailable","approval-timeout","busy"}){
   statusJson("{\"status\":\"down\",\"failure\":\""+code+"\",\"last_error\":\"Fixture sentence written for the person.\"}");
   assertEquals("Fixture sentence written for the person.",text("connectionHint"));
   assertTrue(text("status").contains("Fixture sentence written for the person."));
   openDetails();assertNotEquals(android.view.View.VISIBLE,((TextView)field("technicalDetail")).getVisibility());
  }
 }
 @Test public void engineErrorWhileConnectedStaysBehindDetails()throws Exception{
  statusJson("{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"last_error\":\"rejoin: control: http 500\"}");
  assertEquals("Connected",text("connectionTitle"));assertEquals("This device is on your private network.",text("connectionHint"));
  assertFalse(text("status").contains("rejoin"));assertTrue(text("status"),text("status").contains("reported a problem"));
  assertEquals("View error details",((Button)field("detailsAction")).getText().toString());
  openDetails();assertTrue(text("technicalDetail").contains("rejoin: control: http 500"));
 }
 @Test public void unreadableStatusIsNotPrintedRaw()throws Exception{
  statusJson("{not json \"authkey\":\"fixture-secret\"");
  assertFalse(text("status").contains("fixture-secret"));assertFalse(text("status").contains("{"));
 }
 // Some devices, work profiles and restricted users have no Android VPN permission screen to open.
 @Test public void missingAndroidVpnDialogIsExplainedInsteadOfCrashing()throws Exception{
  acceptDisclosure();Button toggle=activity.findViewById(R.id.connect_button);
  org.robolectric.shadows.ShadowVpnService.setPrepareResult(new Intent("fixture.vpn.dialog.that.does.not.exist"));
  Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(true);
  try{
   toggle.performClick();
   assertNull(Shadows.shadowOf(activity).getNextStartedService());assertFalse((Boolean)field("connected"));
   assertEquals("Not connected",text("connectionTitle"));assertEquals("Connect",toggle.getText().toString());assertTrue(toggle.isEnabled());
   assertTrue(text("connectionHint"),text("connectionHint").contains("VPN permission screen"));
   Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(false);
   toggle.performClick();assertNotNull("a later try must still be able to ask",Shadows.shadowOf(activity).getNextStartedActivityForResult());
  }finally{Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(false);}
 }
 private void optimised(boolean yes){
  Shadows.shadowOf((android.os.PowerManager)activity.getSystemService(Context.POWER_SERVICE)).setIgnoringBatteryOptimizations(activity.getPackageName(),!yes);
 }
 private void boot(int count){android.provider.Settings.Global.putInt(activity.getContentResolver(),android.provider.Settings.Global.BOOT_COUNT,count);}
 private void returnToPage(){controller.pause();controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();}
 private android.view.View batteryCard()throws Exception{return (android.view.View)field("batteryCard");}
 // One UI can put an app to sleep and end its VPN service. The service marks each run and clears the mark on every stop it makes.
 @Test public void batteryGuidanceFollowsARunThatEndedWithoutAStop()throws Exception{
  assertNotEquals("guidance shown with nothing to explain",android.view.View.VISIBLE,batteryCard().getVisibility());
  boot(7);optimised(true);MnetVpnService.alive=false;
  activity.getSharedPreferences("mnet",0).edit().putInt(MnetVpnService.RUN_MARK_KEY,7).commit();
  try{
   returnToPage();
   assertEquals("a connection that ended in the background was not explained",android.view.View.VISIBLE,batteryCard().getVisibility());
   assertTrue(text("batteryText"),text("batteryText").contains("ended without being disconnected"));assertTrue(text("batteryText").contains("battery"));
   assertFalse("the app must not claim to know the cause",text("batteryText").contains("Android stopped Mnet"));
   // Remembered: the explanation is still there after the page is recreated.
   recreate();assertEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
   ((Button)field("batterySettings")).performClick();
   Intent settings=Shadows.shadowOf(activity).getNextStartedActivity();assertNotNull(settings);
   assertEquals(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,settings.getAction());
   assertEquals("package:"+activity.getPackageName(),settings.getDataString());
   assertNull("battery guidance must not touch the connection",Shadows.shadowOf(activity).getNextStartedService());
   // The person allowed background use in Settings and came back.
   optimised(false);returnToPage();
   assertNotEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
   optimised(true);returnToPage();
   assertNotEquals("an explained stop came back later",android.view.View.VISIBLE,batteryCard().getVisibility());
  }finally{MnetVpnService.alive=false;}
 }
 @Test public void batteryGuidanceIsNotShownWithoutAnUnexpectedStop()throws Exception{
  boot(7);optimised(true);
  try{
   // The service is running in this process: the mark is its own.
   MnetVpnService.alive=true;activity.getSharedPreferences("mnet",0).edit().putInt(MnetVpnService.RUN_MARK_KEY,7).commit();
   returnToPage();assertNotEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
   // A restart of the phone ends a run too. That is not battery management.
   MnetVpnService.alive=false;activity.getSharedPreferences("mnet",0).edit().putInt(MnetVpnService.RUN_MARK_KEY,6).commit();
   returnToPage();assertNotEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
   // Battery use is already unrestricted, so the cause lies elsewhere.
   optimised(false);activity.getSharedPreferences("mnet",0).edit().putInt(MnetVpnService.RUN_MARK_KEY,7).commit();
   returnToPage();assertNotEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
  }finally{MnetVpnService.alive=false;}
 }
 @Test public void connectionDetailsOfferBatterySettingsWhileBackgroundUseIsRestricted()throws Exception{
  optimised(true);status("up",false);
  assertNotEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
  openDetails();
  assertEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
  assertTrue(text("batteryText"),text("batteryText").contains("can stop Mnet in the background"));
  assertFalse(text("batteryText").contains("ended without being disconnected"));
  ((Button)field("batteryDismiss")).performClick();assertNotEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
  status("up",false);assertNotEquals("a dismissed note came back by itself",android.view.View.VISIBLE,batteryCard().getVisibility());
  optimised(false);openDetails();assertNotEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
 }
 // One UI keeps its own list of apps it puts to sleep, apart from the per-app battery choice.
 @Test public void samsungPhonesAreAlsoPointedAtTheSleepingAppsList()throws Exception{
  optimised(true);status("up",false);openDetails();
  assertFalse("Samsung steps shown on another maker's phone",text("batteryText").contains("Samsung"));
  String maker=android.os.Build.MANUFACTURER;
  org.robolectric.util.ReflectionHelpers.setStaticField(android.os.Build.class,"MANUFACTURER","samsung");
  try{
   // The note the person had open is still open after the page is recreated.
   recreate();assertEquals(android.view.View.VISIBLE,batteryCard().getVisibility());
   assertTrue(text("batteryText"),text("batteryText").contains("Sleeping apps"));assertTrue(text("batteryText").contains("Background usage limits"));
  }finally{org.robolectric.util.ReflectionHelpers.setStaticField(android.os.Build.class,"MANUFACTURER",maker);}
 }
 @Test public void missingBatterySettingsScreenIsExplained()throws Exception{
  optimised(true);status("up",false);openDetails();
  Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(true);
  try{
   ((Button)field("batterySettings")).performClick();
   assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
   assertTrue(text("batteryText"),text("batteryText").contains("Settings"));assertTrue(text("batteryText").contains("Apps"));
  }finally{Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(false);}
 }
 // Words of the engine and its protocol. A person reading the page did not learn them.
 private static final java.util.regex.Pattern JARGON=java.util.regex.Pattern.compile("(?i)\\b(mesh|nodes?|daemon|enroll\\w*|peers?)\\b");
 private static void collectText(android.view.View view,StringBuilder out){
  if(view instanceof TextView){TextView t=(TextView)view;out.append(t.getText()).append('\n');if(t.getError()!=null)out.append(t.getError()).append('\n');}
  if(view.getContentDescription()!=null)out.append(view.getContentDescription()).append('\n');
  if(view instanceof android.view.ViewGroup){android.view.ViewGroup group=(android.view.ViewGroup)view;for(int i=0;i<group.getChildCount();i++)collectText(group.getChildAt(i),out);}
 }
 private static void assertPlain(String where,android.view.View view){StringBuilder all=new StringBuilder();collectText(view,all);assertPlain(where,all.toString());}
 private static void assertPlain(String where,String text){
  java.util.regex.Matcher m=JARGON.matcher(text);
  if(m.find())fail(where+" says \""+m.group()+"\": "+text.substring(Math.max(0,m.start()-60),Math.min(text.length(),m.end()+60)));
 }
 @Test public void connectionDetailsUsePlainWords()throws Exception{
  statusJson("{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":[{\"name\":\"office-laptop\",\"ipv4\":\"100.64.0.3\",\"online\":true},"
   +"{\"name\":\"tablet\",\"ipv4\":\"100.64.0.4\",\"online\":true,\"relay\":true},{\"name\":\"old-phone\",\"ipv4\":\"100.64.0.5\",\"online\":false}]}");
  String details=text("status");
  assertTrue(details,details.contains("Status: Connected"));
  assertTrue(details,details.contains("This device's Mnet address: 100.64.0.2"));
  assertTrue(details,details.contains("Other devices on your network:"));
  assertTrue(details,details.contains("office-laptop, 100.64.0.3, direct connection"));
  assertTrue(details,details.contains("tablet, 100.64.0.4, relayed connection"));
  assertTrue(details,details.contains("old-phone, 100.64.0.5, offline"));
  assertFalse("the engine's state word is shown as is: "+details,details.contains("State:")||details.contains(": up"));
  assertPlain("connection details",details);
  String[][] states={{"preparing","Connecting"},{"joining","Connecting"},{"waiting-approval","Approval needed"},{"key-expired","Access expired"},{"down","Not connected"},{"a-state-from-a-newer-engine","Not connected"}};
  for(String[] state:states){
   statusJson("{\"status\":\""+state[0]+"\"}");
   assertTrue(state[0]+" is shown as: "+text("status"),text("status").contains("Status: "+state[1]));
   // The same words as the heading above it.
   assertEquals(state[1],text("connectionTitle"));
  }
 }
 @Test public void homePageAndItsDialogsUsePlainWords()throws Exception{
  ((Button)field("setupToggle")).performClick();
  assertPlain("home page",activity.findViewById(android.R.id.content));
  for(String code:new String[]{"server-unreachable","timeout","device-refused","key-rejected","network-not-found","approval-denied","server-busy","server-error","request-rejected","other"}){
   statusJson("{\"status\":\"down\",\"failure\":\""+code+"\",\"last_error\":\"fixture\"}");
   assertPlain("failure "+code,text("connectionHint"));
  }
  android.app.AlertDialog peer=openPeerDialog();
  for(String typed:new String[]{"","not a device","kitchen-tv"}){
   findInput(peer.getWindow().getDecorView()).setText(typed);peer.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
   assertPlain("device dialog after \""+typed+"\"",peer.getWindow().getDecorView());
  }
  peer.dismiss();
  activity.findViewById(R.id.privacy_support_button).performClick();
  assertPlain("privacy notice",Shadows.shadowOf(latestDialog()).getMessage().toString());latestDialog().dismiss();
  activity.findViewById(R.id.connect_button).performClick();
  assertEquals("VPN data disclosure",Shadows.shadowOf(latestDialog()).getTitle().toString());
  assertPlain("VPN disclosure",Shadows.shadowOf(latestDialog()).getMessage().toString());latestDialog().dismiss();
 }
 @Test public void privacySupportRequiresUserActionAndDoesNotAttachSecrets() {
  ((Button)activity.findViewById(R.id.privacy_support_button)).performClick();
  android.app.AlertDialog dialog=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
  String message=Shadows.shadowOf(dialog).getMessage().toString();
  assertTrue(message.contains("contact@fintex.au"));assertTrue(message.contains("Disconnecting does not delete"));
  assertTrue(message.contains("Google and Cloudflare STUN"));assertTrue(message.contains("source IP address and port"));
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  Intent email=Shadows.shadowOf(activity).getNextStartedActivity();
  assertEquals(Intent.ACTION_SENDTO,email.getAction());assertEquals("mailto:contact@fintex.au",email.getDataString());
  assertNull(email.getExtras());
 }
 @Test public void privacyPolicyOpensOnlyPublicNoticeWithoutPrivateExtras() {
  ((Button)activity.findViewById(R.id.privacy_support_button)).performClick();
  android.app.AlertDialog dialog=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  dialog.getButton(android.app.AlertDialog.BUTTON_NEUTRAL).performClick();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  Intent policy=Shadows.shadowOf(activity).getNextStartedActivity();
  assertEquals(Intent.ACTION_VIEW,policy.getAction());assertEquals("https://maisysen.github.io/Mnet/",policy.getDataString());
  assertNull(policy.getExtras());assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void closingPrivacySupportDoesNotSendOrDisconnect() {
  ((Button)activity.findViewById(R.id.privacy_support_button)).performClick();
  org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog().getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
}
