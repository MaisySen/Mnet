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

// Mnet for Multies on the home page: Welcome, sign-in through the browser and
// mnet://multies/callback, mnet://multies/add, the explanation before Android's
// prompt, Home, and every row of the plan's states table. Actual Activity code;
// the Go calls (mobile/multies.go) and the VPN service are fakes.
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={24,33})
public class MultiesFlowTest {
 private ActivityController<MainActivity> controller;
 private MainActivity activity;
 @Before public void create(){prepareFakes();start(null);}
 @After public void destroy()throws Exception{
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(LeaveNetwork.leaving()&&System.nanoTime()<end){idle();Thread.sleep(2);}
  controller.pause().stop().destroy();resetFakes();
 }
 private void start(Intent intent){controller=Robolectric.buildActivity(MainActivity.class,intent).create().start().resume();activity=controller.get();idle();}
 private void restart(){controller.pause().stop().destroy();start(null);}
 private void recreate(){controller.recreate();activity=controller.get();idle();}
 private SharedPreferences prefs(){return activity.getSharedPreferences("mnet",0);}
 private Object field(String name)throws Exception{return Pages.field(activity,name);}
 private String text(int id){return ((TextView)activity.findViewById(id)).getText().toString();}
 private Button button(int id){return activity.findViewById(id);}
 private void tap(int id){button(id).performClick();idle();}
 private void permitted(){org.robolectric.shadows.ShadowVpnService.setPrepareResult(null);}
 private void statusJson(String json)throws Exception{
  ((BroadcastReceiver)field("statusReceiver")).onReceive(activity,new Intent(MnetVpnService.ACTION_STATUS).putExtra(MnetVpnService.EXTRA_STATUS,json));idle();
 }
 private static final String CALLBACK="mnet://multies/callback?state=fixture-state-0123456789&workspaceId=ws_1&code=fixture-code-0123456789";
 private static final String ADD="mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA";
 // Continue with Multies, the browser, and the answer coming back.
 private void signIn(){
  tap(R.id.continue_multies_button);assertNotNull("no browser was opened",Shadows.shadowOf(activity).getNextStartedActivity());Shadows.shadowOf(activity).getNextStartedActivityForResult();
  controller.newIntent(opening(CALLBACK));idle();
 }
 private void nothingSaved(){
  for(String key:new String[]{"server","network","name",MultiesClient.MULTIES_KEY,MnetVpnService.JOINED_KEY})assertFalse(key+" was saved",prefs().contains(key));
 }
 // A phone that joined through Multies, on Home.
 private void multiesHome(){
  prefs().edit().putString("server","https://control.example").putString("network","net_fixture").putString("name","fixture-phone").putString("authkey","")
   .putBoolean(MultiesClient.MULTIES_KEY,true).putString(MultiesClient.WORKSPACE_KEY,"Fintex").putString(MultiesClient.LABEL_KEY,"Fixture Phone")
   .putBoolean(MnetVpnService.JOINED_KEY,true).putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).commit();
  permitted();restart();
  while(Shadows.shadowOf(activity).getNextStartedService()!=null){}
 }

 // ---- Welcome and sign-in --------------------------------------------------

 @Test public void continueWithMultiesOpensTheApprovalPageInTheBrowserAndSavesNothing()throws Exception{
  assertTrue(mobile.Mobile.calls.contains("config"));
  tap(R.id.continue_multies_button);
  Intent browser=Shadows.shadowOf(activity).getNextStartedActivity();
  assertNotNull("no browser was opened",browser);
  assertEquals(Intent.ACTION_VIEW,browser.getAction());assertTrue(browser.hasCategory(Intent.CATEGORY_BROWSABLE));
  assertEquals(mobile.Mobile.beginLink,browser.getDataString());assertNull(browser.getComponent());
  assertTrue(mobile.Mobile.calls.toString(),mobile.Mobile.calls.contains("begin https://multies.example "+MultiesClient.deviceLabel(activity)));
  nothingSaved();assertNull(Shadows.shadowOf(activity).getNextStartedService());
  assertEquals(MainActivity.WELCOME,activity.mode());
 }
 @Test public void whenMultiesSignInIsOffTheInviteIsTheWayIn()throws Exception{
  mobile.Mobile.config="{\"enabled\":false,\"multies_url\":\"\"}";
  restart();
  assertFalse("Continue with Multies offered while sign-in is off",visible(button(R.id.continue_multies_button)));
  assertTrue("the invite field is not the way in",visible(activity.findViewById(R.id.invite_link)));
  assertTrue(shownText(activity).contains("Paste the invite link you were sent."));
  noConnectButton(activity);
  // The Go side's answer from an older server is the same: not offered.
  mobile.Mobile.config="{\"enabled\":true,\"multies_url\":\"https://multies.example\"}";restart();
  assertTrue(visible(button(R.id.continue_multies_button)));
 }
 // States table: Multies cannot be reached, and no internet.
 @Test public void unreachableSaysSoInOneSentenceWithTryAgain()throws Exception{
  mobile.Mobile.configError="multies-unreachable";restart();
  assertTrue("a failed config hid the way in",visible(button(R.id.continue_multies_button)));
  tap(R.id.continue_multies_button);
  assertEquals("Can't reach Multies right now.",text(R.id.welcome_note));
  assertTrue(visible(button(R.id.welcome_retry_button)));assertEquals("Try again",button(R.id.welcome_retry_button).getText().toString());
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  mobile.Mobile.configError="unreachable";Connection.forced=false;
  tap(R.id.welcome_retry_button);
  assertEquals("You're offline. Mnet will reconnect by itself.",text(R.id.welcome_note));
  Connection.forced=true;mobile.Mobile.configError=null;
  tap(R.id.welcome_retry_button);
  assertNotNull("Try again did not go on to Multies",Shadows.shadowOf(activity).getNextStartedActivity());
  assertFalse(visible(activity.findViewById(R.id.welcome_note)));
 }
 // The way back from the browser. Then one explanation, Android's prompt, and connected with no more taps.
 @Test public void signInAnswerEnrollsExplainsThenAsksAndroidThenConnects()throws Exception{
  tap(R.id.continue_multies_button);Shadows.shadowOf(activity).getNextStartedActivity();
  controller.newIntent(opening(CALLBACK));idle();
  assertEquals("[config, begin https://multies.example "+MultiesClient.deviceLabel(activity)+", complete "+CALLBACK+"]",mobile.Mobile.calls.toString());
  assertTrue(prefs().getBoolean(MultiesClient.MULTIES_KEY,false));assertEquals("Fintex",prefs().getString(MultiesClient.WORKSPACE_KEY,""));
  assertEquals("net_fixture",prefs().getString("network",""));assertEquals("fixture-phone",prefs().getString("name",""));assertEquals("",prefs().getString("authkey",null));
  assertTrue(prefs().getBoolean(MnetVpnService.JOINED_KEY,false));
  assertEquals(MainActivity.EXPLAIN,activity.mode());
  assertEquals("Android will ask to set up a VPN. That is how Mnet reaches your team's devices. Nothing else on your phone changes.",text(R.id.explain_text));
  for(String point:MainActivity.DISCLOSURE_POINTS)assertTrue("a disclosure point is missing",shownText(activity).contains(point));
  assertFalse("the technical wording is not one tap away",shownText(activity).contains("STUN"));
  tap(R.id.explain_details_button);assertTrue("the full disclosure Play requires is not on the same screen",shownText(activity).contains("STUN"));
  assertNull("the VPN started before the person agreed",Shadows.shadowOf(activity).getNextStartedService());
  assertFalse(prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  tap(R.id.explain_continue_button);
  assertTrue(prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  assertNotNull("Android's prompt did not follow Continue",Shadows.shadowOf(activity).getNextStartedActivityForResult());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
  activity.onActivityResult(1,android.app.Activity.RESULT_OK,null);idle();
  Intent service=Shadows.shadowOf(activity).getNextStartedService();assertNotNull(service);assertNull(service.getAction());
  assertEquals(MainActivity.HOME,activity.mode());assertEquals("Connecting…",text(R.id.status_title));
  noConnectButton(activity);
  statusJson("{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"workspace_name\":\"Fintex\"}");
  assertEquals("Connected · Fintex",text(R.id.status_title));
 }
 // The plan's three taps: Continue, Allow (in Multies), OK (Android). Once explained, nothing else is asked.
 @Test public void withTheExplanationAgreedAndPermissionHeldTheAnswerConnectsAtOnce()throws Exception{
  prefs().edit().putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).commit();permitted();
  tap(R.id.continue_multies_button);
  controller.newIntent(opening(CALLBACK));idle();
  assertNotNull("the connection did not start by itself",Shadows.shadowOf(activity).getNextStartedService());
  assertEquals(MainActivity.HOME,activity.mode());
 }
 // States table: sign-in cancelled. Back on Welcome, nothing lost.
 @Test public void declinedSignInIsBackOnWelcomeWithNothingLost()throws Exception{
  tap(R.id.continue_multies_button);
  mobile.Mobile.enrollError="declined";
  controller.newIntent(opening("mnet://multies/callback?state=fixture-state-0123456789&error=access_denied"));idle();
  assertEquals(MainActivity.WELCOME,activity.mode());nothingSaved();
  assertTrue(visible(button(R.id.continue_multies_button)));assertFalse(visible(activity.findViewById(R.id.welcome_note)));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 // An answer for another sign-in, or the same answer twice, changes nothing.
 @Test public void wrongOrReplayedAnswersChangeNothing()throws Exception{
  for(String kind:new String[]{"state-mismatch","no-attempt","replayed","bad-link"}){
   mobile.Mobile.enrollError=kind;
   controller.newIntent(opening(CALLBACK));idle();
   assertEquals(kind,MainActivity.WELCOME,activity.mode());nothingSaved();
   assertFalse(kind,visible(activity.findViewById(R.id.welcome_note)));
   assertNull(Shadows.shadowOf(activity).getNextStartedService());
  }
 }
 // Any app or web page can open mnet://multies/... Malformed answers never reach the Go side.
 @Test public void garbageAnswersAreIgnoredWithoutReachingTheEnrollment()throws Exception{
  android.app.AlertDialog before=latestDialog();
  for(String link:new String[]{"mnet://multies/callback","mnet://multies/callback?","mnet://multies/callback?state=a&state=b&workspaceId=w&code=c",
    "mnet://multies/callback?state=a&workspaceId=w&code=c&extra=1","mnet://multies/callback?state=a&workspaceId=w","mnet://multies/callback?state=%3Cx%3E&workspaceId=w&code=c",
    "mnet://multies/callback?state=a&workspaceId=w&code=c#f","mnet://multies/callback?state=fixture-state-0123456789&workspaceId=w&code=short-code","mnet://multies/other?state=a","mnet://multies","mnet://multies/callback/x?state=a&workspaceId=w&code=c"}){
   controller.newIntent(opening(link));idle();
  }
  StringBuilder huge=new StringBuilder("mnet://multies/callback?state=a&workspaceId=w&code=");for(int i=0;i<5000;i++)huge.append('x');
  controller.newIntent(opening(huge.toString()));idle();
  for(String call:mobile.Mobile.calls)assertFalse("a malformed answer reached the enrollment: "+call,call.startsWith("complete"));
  assertSame(before,latestDialog());nothingSaved();
 }
 @Test public void anAnswerOnAPhoneAlreadyInAWorkspaceIsIgnored()throws Exception{
  multiesHome();
  controller.newIntent(opening(CALLBACK));idle();
  for(String call:mobile.Mobile.calls)assertFalse(call.startsWith("complete"));
  assertEquals(MainActivity.HOME,activity.mode());
 }
 @Test public void multiesUnreachableDuringTheEnrollmentKeepsTheAnswerForTryAgain()throws Exception{
  tap(R.id.continue_multies_button);
  mobile.Mobile.enrollError="multies-unreachable";
  controller.newIntent(opening(CALLBACK));idle();
  assertEquals("Can't reach Multies right now.",text(R.id.welcome_note));nothingSaved();
  assertTrue(mobile.Mobile.pending);
  mobile.Mobile.enrollError=null;
  tap(R.id.welcome_retry_button);
  assertTrue(mobile.Mobile.calls.toString(),mobile.Mobile.calls.contains("retry"));
  assertTrue(prefs().getBoolean(MultiesClient.MULTIES_KEY,false));assertEquals(MainActivity.EXPLAIN,activity.mode());
 }
 // States table: removed from the workspace. The plain sentence, and Choose another workspace.
 @Test public void aRefusalAfterJoinAgainSaysAccessIsGone()throws Exception{
  prefs().edit().putString(MainActivity.LAST_WORKSPACE_KEY,"Fintex").commit();restart();
  tap(R.id.continue_multies_button);
  mobile.Mobile.enrollError="refused: You are not a member of this workspace.";
  controller.newIntent(opening(CALLBACK));idle();
  assertEquals("You no longer have access to Fintex.",text(R.id.welcome_note));
  assertEquals("Choose another workspace",button(R.id.continue_multies_button).getText().toString());
  assertFalse("two buttons for one problem",visible(button(R.id.welcome_retry_button)));
  nothingSaved();
  // Said once. A later refusal shows the server's own sentence.
  assertFalse(prefs().contains(MainActivity.LAST_WORKSPACE_KEY));
  tap(R.id.continue_multies_button);Shadows.shadowOf(activity).getNextStartedActivity();
  controller.newIntent(opening(CALLBACK));idle();
  assertEquals("You are not a member of this workspace.",text(R.id.welcome_note));
  mobile.Mobile.enrollError=null;
  tap(R.id.continue_multies_button);
  assertNotNull("Choose another workspace did not open Multies",Shadows.shadowOf(activity).getNextStartedActivity());
 }
 @Test public void aRefusalOnAFirstSignInShowsTheServersSentence()throws Exception{
  tap(R.id.continue_multies_button);
  mobile.Mobile.enrollError="refused: This sign-in is no longer valid.";
  controller.newIntent(opening(CALLBACK));idle();
  assertEquals("This sign-in is no longer valid.",text(R.id.welcome_note));nothingSaved();
 }

 // ---- Add this phone from a Multies QR code --------------------------------

 @Test public void anAddLinkAsksFirstAndNotNowDoesNothing()throws Exception{
  controller.newIntent(opening(ADD));idle();
  android.app.AlertDialog asked=latestDialog();assertTrue(asked.isShowing());
  assertEquals("Add this phone to a Multies workspace?",title(asked));
  assertTrue(message(asked).contains(MultiesClient.deviceLabel(activity)));
  assertFalse("the code is on screen",everythingOnScreen(activity,asked).contains("ADDCODE"));
  assertEquals("Add",label(asked,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("Not now",label(asked,android.app.AlertDialog.BUTTON_NEGATIVE));
  for(String call:mobile.Mobile.calls)assertFalse("enrolled before the person answered",call.startsWith("add"));
  click(asked,android.app.AlertDialog.BUTTON_NEGATIVE);
  for(String call:mobile.Mobile.calls)assertFalse(call.startsWith("add"));nothingSaved();
  // Rotation keeps the question, from memory; the code never reaches the saved state.
  controller.newIntent(opening(ADD));idle();
  assertFalse(savedState(controller).contains("ADDCODE"));
  recreate();android.app.AlertDialog restored=latestDialog();assertTrue(restored.isShowing());
  assertEquals("Add this phone to a Multies workspace?",title(restored));
  click(restored,android.app.AlertDialog.BUTTON_POSITIVE);
  assertTrue(mobile.Mobile.calls.toString(),mobile.Mobile.calls.contains("add "+ADD));
  assertTrue(prefs().getBoolean(MultiesClient.MULTIES_KEY,false));assertEquals(MainActivity.EXPLAIN,activity.mode());
 }
 @Test public void aBrokenAddLinkIsRefusedAndAJoinedPhoneIsNotMoved()throws Exception{
  for(String link:new String[]{"mnet://multies/add","mnet://multies/add?c=short","mnet://multies/add?c=ADDCODE-12345","mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&x=1","mnet://multies/add?c=%3Cscript%3E1234567890"}){
   android.app.AlertDialog before=latestDialog();
   controller.newIntent(opening(link));idle();
   android.app.AlertDialog told=latestDialog();assertNotSame(link,before,told);
   assertEquals("That link can't add this phone to a workspace. Open it again from Multies.",message(told));
   assertEquals("",label(told,android.app.AlertDialog.BUTTON_NEGATIVE));told.dismiss();
  }
  for(String call:mobile.Mobile.calls)assertFalse(call.startsWith("add"));
  multiesHome();
  controller.newIntent(opening(ADD));idle();
  assertEquals("This phone is already in Fintex. To add it to another workspace, sign out in Settings first.",message(latestDialog()));
  for(String call:mobile.Mobile.calls)assertFalse(call.startsWith("add"));
 }
 @Test public void anExpiredAddCodeSaysSoAndKeepsWelcome()throws Exception{
  mobile.Mobile.enrollError="refused";
  controller.newIntent(opening(ADD));idle();click(latestDialog(),android.app.AlertDialog.BUTTON_POSITIVE);
  assertEquals("This code no longer works. Make a new one in Multies.",text(R.id.welcome_note));nothingSaved();
  mobile.Mobile.enrollError="multies-unreachable";
  controller.newIntent(opening(ADD));idle();click(latestDialog(),android.app.AlertDialog.BUTTON_POSITIVE);
  assertEquals("Can't reach Multies right now.",text(R.id.welcome_note));
  mobile.Mobile.enrollError=null;mobile.Mobile.calls.clear();
  tap(R.id.welcome_retry_button);
  assertEquals("Try again did not use the same link",java.util.Arrays.asList("add "+ADD),mobile.Mobile.calls);
 }

 // ---- States table ----------------------------------------------------------

 // Device removed by an admin, or the server lost this phone (Addendum 1 C): Join again starts path A.
 @Test public void aRemovedPhoneSaysSoAndJoinAgainSignsInAgain()throws Exception{
  multiesHome();
  statusJson("{\"status\":\"up\",\"removed\":true}");
  assertEquals(MainActivity.REMOVED,activity.mode());
  assertEquals("This phone was removed from Fintex.",text(R.id.problem_text));
  assertEquals("Join again",button(R.id.problem_button).getText().toString());
  assertTrue(prefs().getBoolean(MultiesClient.REMOVED_KEY,false));
  assertFalse("Home is still shown",visible(activity.findViewById(R.id.my_devices)));
  assertFalse("the invite screen is shown instead",visible(activity.findViewById(R.id.invite_link)));
  // It does not try again by itself, also after the app restarts.
  restart();assertEquals(MainActivity.REMOVED,activity.mode());assertNull("a removed phone reconnected by itself",Shadows.shadowOf(activity).getNextStartedService());
  // The same from the service's last word when the engine refused to start.
  prefs().edit().remove(MultiesClient.REMOVED_KEY).commit();restart();while(Shadows.shadowOf(activity).getNextStartedService()!=null){}
  statusJson("{\"status\":\"down\",\"failure\":\"device-removed\",\"last_error\":\"fixture\"}");
  assertEquals(MainActivity.REMOVED,activity.mode());
  mobile.Mobile.factory=()->new mobile.Node(){@Override public void leave(){MnetVpnService.events.add("leave");}};
  mobile.Mobile.calls.clear();
  tap(R.id.problem_button);
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(LeaveNetwork.leaving()&&System.nanoTime()<end){idle();Thread.sleep(2);}
  idle();
  assertEquals("the old identity was not left first",java.util.Arrays.asList("await-stopped","leave"),MnetVpnService.events);
  assertFalse(prefs().contains(MultiesClient.REMOVED_KEY));assertFalse(prefs().contains("network"));
  assertEquals("Fintex",prefs().getString(MainActivity.LAST_WORKSPACE_KEY,""));
  assertEquals(MainActivity.WELCOME,activity.mode());
  assertTrue("Join again did not start the sign-in",mobile.Mobile.calls.toString().contains("begin "));
  assertNotNull(Shadows.shadowOf(activity).getNextStartedActivity());
 }
 // An invite-joined phone keeps its old behaviour for the same answer.
 @Test public void anInviteJoinedPhoneIsNeverShownAsRemoved()throws Exception{
  prefs().edit().putString("server","https://control.example").putString("network","home").putBoolean(MnetVpnService.JOINED_KEY,true).putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).commit();
  permitted();restart();
  statusJson("{\"status\":\"up\",\"removed\":true}");
  assertEquals(MainActivity.HOME,activity.mode());assertFalse(prefs().contains(MultiesClient.REMOVED_KEY));
 }
 // VPN permission refused: the sentence, and Allow asks Android again.
 @Test public void refusedPermissionSaysWhatMnetNeedsWithAllow()throws Exception{
  signIn();
  tap(R.id.explain_continue_button);assertNotNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  activity.onActivityResult(1,android.app.Activity.RESULT_CANCELED,null);idle();
  assertEquals(MainActivity.PERMISSION,activity.mode());
  assertEquals("Mnet needs the VPN permission to work.",text(R.id.problem_text));
  assertEquals("Allow",button(R.id.problem_button).getText().toString());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
  tap(R.id.problem_button);
  assertNotNull("Allow did not ask Android again",Shadows.shadowOf(activity).getNextStartedActivityForResult());
  activity.onActivityResult(1,android.app.Activity.RESULT_OK,null);idle();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());assertEquals(MainActivity.HOME,activity.mode());
 }
 // Not now on the explanation: nothing starts, and the page says what Mnet needs.
 @Test public void notNowOnTheExplanationStartsNothing()throws Exception{
  signIn();
  tap(R.id.explain_not_now_button);
  assertEquals(MainActivity.PERMISSION,activity.mode());assertFalse(prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());assertNull(Shadows.shadowOf(activity).getNextStartedService());
  tap(R.id.problem_button);assertEquals("Allow shows the explanation again first",MainActivity.EXPLAIN,activity.mode());
 }
 @Test public void switchedOffStaysOffUntilTurnedOn()throws Exception{
  multiesHome();
  prefs().edit().putBoolean(MultiesClient.OFF_KEY,true).commit();restart();
  assertEquals(MainActivity.OFF,activity.mode());assertEquals("Mnet is switched off.",text(R.id.problem_text));
  assertNull("a switched-off phone connected by itself",Shadows.shadowOf(activity).getNextStartedService());
  assertEquals("Turn on",button(R.id.problem_button).getText().toString());
  tap(R.id.problem_button);
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());assertFalse(prefs().contains(MultiesClient.OFF_KEY));
  assertEquals(MainActivity.HOME,activity.mode());
 }
 // No internet: one sentence, no button needed.
 @Test public void offlineSaysMnetWillReconnectByItself()throws Exception{
  multiesHome();statusJson("{\"status\":\"up\",\"workspace_name\":\"Fintex\"}");
  Connection.forced=false;statusJson("{\"status\":\"up\",\"workspace_name\":\"Fintex\"}");
  assertEquals("Offline · Fintex",text(R.id.status_title));
  assertEquals("You're offline. Mnet will reconnect by itself.",text(R.id.status_hint));
  assertFalse(visible(button(R.id.status_button)));
  assertNotEquals("offline was shown as removed",MainActivity.REMOVED,activity.mode());
  // This phone is not connected while it is offline, whatever the last status said.
  assertEquals("Fixture Phone|This phone \u00b7 not connected",rows(R.id.my_devices).get(0));
  Connection.forced=true;statusJson("{\"status\":\"up\",\"workspace_name\":\"Fintex\"}");
  assertEquals("Connected · Fintex",text(R.id.status_title));
  assertEquals("Fixture Phone|This phone",rows(R.id.my_devices).get(0));
 }

 // ---- Home --------------------------------------------------------------------

 private static String peer(String name,String label,String owner,String ownerName,boolean online,long lastSeen,String ip){
  return "{\"name\":\""+name+"\",\"device_name\":\""+label+"\",\"owner_id\":\""+owner+"\",\"owner_name\":\""+ownerName+"\",\"online\":"+online+",\"last_seen_ms\":"+lastSeen+",\"ipv4\":\""+ip+"\",\"platform\":\"windows\""+access(owner,name)+"}";
 }
 // In a workspace the engine says what this phone may do with each device it lists:
 // here the person's own devices Control, and View for what teammates shared.
 private static String access(String owner,String name){
  String level="u-me".equals(owner)?"control":"view";
  return ",\"device_id\":\"enr-"+name+"\",\"your_access\":\""+level+"\",\"their_access\":\""+level+"\",\"always_for_me\":\"none\"";
 }
 private static String phone(String name,String label,String owner,String ownerName,boolean online,String ip){
  return "{\"name\":\""+name+"\",\"device_name\":\""+label+"\",\"owner_id\":\""+owner+"\",\"owner_name\":\""+ownerName+"\",\"online\":"+online+",\"ipv4\":\""+ip+"\",\"platform\":\"android\""+access(owner,name)+"}";
 }
 private static String unknownKind(String name,String label,String owner,String ownerName,String ip){
  return "{\"name\":\""+name+"\",\"device_name\":\""+label+"\",\"owner_id\":\""+owner+"\",\"owner_name\":\""+ownerName+"\",\"online\":true,\"ipv4\":\""+ip+"\""+access(owner,name)+"}";
 }
 private String shapeOf(String label){
  for(android.view.View v:all(rowOf(label)))if(v instanceof android.widget.ImageView&&v.getTag()!=null)return String.valueOf(v.getTag());
  return null;
 }
 // An Android device draws a phone, a computer a laptop, an unknown platform a neutral device.
 @Test public void eachRowDrawsTheDevicesKind()throws Exception{
  multiesHome();
  up(phone("sams-phone","Sam's phone","u-sam","Sam",true,"100.64.0.5"),
     peer("priyas-laptop","Priya's laptop","u-me","Priya",true,0,"100.64.0.3"),
     unknownKind("desk","Reception desk","u-ali","Ali","100.64.0.6"));
  assertEquals("phone",shapeOf("Sam's phone"));
  assertEquals("laptop",shapeOf("Priya's laptop"));
  assertEquals("device",shapeOf("Reception desk"));
  assertEquals("phone",shapeOf("Fixture Phone"));
 }
 // While Mnet waits (paused, a map that ran out) or is offline, nobody's state is
 // known: rows say "Status unavailable", never Online, and View screen says why it is off.
 @Test public void rowsSayStatusUnavailableWhileMnetCannotKnow()throws Exception{
  multiesHome();
  up(peer("sams-laptop","Sam's laptop","u-sam","Sam",true,0,"100.64.0.5"));
  assertEquals(java.util.Arrays.asList("Shared with me","Sam","Sam's laptop|Online · View only"),rows(R.id.team_devices));
  statusJson("{\"status\":\"up\",\"paused\":true}");
  assertEquals(java.util.Arrays.asList("Shared with me","Sam","Sam's laptop|Status unavailable"),rows(R.id.team_devices));
  assertFalse("a paused page still says Online",shownText(activity).contains("Online"));
  rowOf("Sam's laptop").performClick();idle();
  android.app.Dialog sheet=sheet();
  android.widget.Button view=sheet.findViewById(R.id.sheet_view_button);
  assertFalse("View screen is offered while Mnet cannot reach anyone",view.isEnabled());
  TextView why=sheet.findViewById(R.id.sheet_view_reason);
  assertTrue(visible(why));assertEquals("Mnet is checking with Multies. Try again in a moment.",why.getText().toString());
  sheet.dismiss();
  // The next good status brings the state back.
  up(peer("sams-laptop","Sam's laptop","u-sam","Sam",true,0,"100.64.0.5"));
  assertEquals(java.util.Arrays.asList("Shared with me","Sam","Sam's laptop|Online · View only"),rows(R.id.team_devices));
  // Offline: the same, with its own reason.
  Connection.forced=false;up(peer("sams-laptop","Sam's laptop","u-sam","Sam",true,0,"100.64.0.5"));
  assertEquals(java.util.Arrays.asList("Shared with me","Sam","Sam's laptop|Status unavailable"),rows(R.id.team_devices));
  rowOf("Sam's laptop").performClick();idle();
  sheet=sheet();
  assertFalse(((android.widget.Button)sheet.findViewById(R.id.sheet_view_button)).isEnabled());
  assertEquals("You're offline. Mnet will reconnect by itself.",((TextView)sheet.findViewById(R.id.sheet_view_reason)).getText().toString());
  Connection.forced=true;
 }
 private void up(String... peers)throws Exception{
  statusJson("{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"workspace_name\":\"Fintex\",\"self\":{\"owner_id\":\"u-me\",\"owner_name\":\"Priya\"},\"peers\":["+String.join(",",peers)+"]}");
 }
 private static String rowText(android.view.View row){StringBuilder out=new StringBuilder();collectShownText(row,out);return out.toString().trim().replace('\n','|');}
 // The list as a person reads it: section headings, each person's name, and each device with its line.
 private static void listed(android.view.View v,java.util.List<String> out){
  if(v.getVisibility()!=android.view.View.VISIBLE)return;
  if(MainActivity.ROW_TAG.equals(v.getTag())){out.add(rowText(v));return;}
  if(MainActivity.PERSON_TAG.equals(v.getTag())){
   // The initial in the circle is a picture a screen reader skips; the name is what is read.
   for(android.view.View t:all(v))if(t instanceof TextView&&t.getImportantForAccessibility()!=android.view.View.IMPORTANT_FOR_ACCESSIBILITY_NO){out.add(((TextView)t).getText().toString());return;}
   return;
  }
  if(v instanceof TextView&&!(v instanceof Button)){String t=((TextView)v).getText().toString();if(t.equals(MainActivity.SHARED_WITH_ME)||t.equals("Devices"))out.add(t);return;}
  if(v instanceof android.view.ViewGroup){android.view.ViewGroup g=(android.view.ViewGroup)v;for(int i=0;i<g.getChildCount();i++)listed(g.getChildAt(i),out);}
 }
 private java.util.List<String> rows(int id){java.util.List<String> out=new java.util.ArrayList<>();listed(activity.findViewById(id),out);return out;}
 private android.view.View rowOf(String label){
  for(int id:new int[]{R.id.my_devices,R.id.team_devices})for(android.view.View v:all(activity.findViewById(id)))
   if(MainActivity.ROW_TAG.equals(v.getTag())&&rowText(v).startsWith(label+"|"))return v;
  return null;
 }
 private static TextView titleOf(android.view.View row){for(android.view.View v:all(row))if(v instanceof TextView)return (TextView)v;return null;}
 @Test public void homeListsMyDevicesThenTheTeamByPersonOnlineFirst()throws Exception{
  multiesHome();
  long now=System.currentTimeMillis();
  up(peer("sams-laptop","Sam's laptop","u-sam","Sam",false,now-2*3600_000L,"100.64.0.5"),
     peer("my-desktop","My desktop","u-me","Priya",true,0,"100.64.0.3"),
     peer("sams-phone","Sam's phone","u-sam","Sam",true,0,"100.64.0.6"),
     peer("alis-pc","Ali's PC","u-ali","Ali",false,now-3*86400_000L,"100.64.0.7"),
     peer("my-old-laptop","My old laptop","u-me","Priya",false,0,"100.64.0.4"));
  assertEquals("Connected · Fintex",text(R.id.status_title));
  assertEquals(java.util.Arrays.asList("Fixture Phone|This phone","My desktop|Online","My old laptop|Offline"),rows(R.id.my_devices));
  assertEquals(java.util.Arrays.asList("Shared with me","Sam","Sam's phone|Online · View only","Sam's laptop|Last seen 2h ago","Ali","Ali's PC|Last seen 3d ago"),rows(R.id.team_devices));
  // Offline is greyed.
  assertTrue("an offline device is not greyed",titleOf(rowOf("Sam's laptop")).getAlpha()<1f);
  assertEquals(1f,titleOf(rowOf("Sam's phone")).getAlpha(),0f);
  assertFalse(visible(activity.findViewById(R.id.device_search)));assertFalse(visible(activity.findViewById(R.id.add_device_button)));
  noConnectButton(activity);
  assertTrue(visible(button(R.id.host_session_button)));assertEquals("Show my screen now",button(R.id.host_session_button).getText().toString());
  // Main screens use no network words.
  assertNone(NETWORK_WORDS,"home",shownText(activity));
  // A status that says the same again rebuilds nothing.
  android.view.View first=rowOf("My desktop");
  up(peer("sams-laptop","Sam's laptop","u-sam","Sam",false,now-2*3600_000L,"100.64.0.5"),
     peer("my-desktop","My desktop","u-me","Priya",true,0,"100.64.0.3"),
     peer("sams-phone","Sam's phone","u-sam","Sam",true,0,"100.64.0.6"),
     peer("alis-pc","Ali's PC","u-ali","Ali",false,now-3*86400_000L,"100.64.0.7"),
     peer("my-old-laptop","My old laptop","u-me","Priya",false,0,"100.64.0.4"));
  assertSame("the list was rebuilt by an unchanged status",first,rowOf("My desktop"));
 }
 // States table: no other devices yet.
 @Test public void onlyThisPhoneOffersAddADevice()throws Exception{
  multiesHome();up();
  assertTrue(visible(activity.findViewById(R.id.empty_text)));assertEquals("Only this phone so far.",text(R.id.empty_text));
  tap(R.id.add_device_button);
  Intent open=Shadows.shadowOf(activity).getNextStartedActivity();assertNotNull(open);assertEquals(Intent.ACTION_VIEW,open.getAction());
  // The Devices page of the Multies app shell (/app/devices), not the old approvals page.
  assertTrue(open.getDataString(),open.getDataString().endsWith("/app/devices"));assertFalse(open.getDataString().contains("/mnet/devices"));
 }
 @Test public void searchAppearsAboveEightDevices()throws Exception{
  multiesHome();
  String[] eight=new String[8];for(int i=0;i<8;i++)eight[i]=peer("pc-"+i,"PC "+i,"u-"+i,"Person "+i,true,0,"100.64.0."+(10+i));
  up(eight);assertFalse("search with only eight devices",visible(activity.findViewById(R.id.device_search)));
  String[] nine=java.util.Arrays.copyOf(eight,9);nine[8]=peer("pc-8","Kitchen PC","u-8","Zoe",true,0,"100.64.0.30");
  up(nine);assertTrue("no search above eight devices",visible(activity.findViewById(R.id.device_search)));
  ((EditText)activity.findViewById(R.id.device_search)).setText("kitchen");idle();
  assertEquals(java.util.Arrays.asList("Shared with me","Zoe","Kitchen PC|Online · View only"),rows(R.id.team_devices));
  ((EditText)activity.findViewById(R.id.device_search)).setText("person 3");idle();
  assertEquals(java.util.Arrays.asList("Shared with me","Person 3","PC 3|Online · View only"),rows(R.id.team_devices));
 }
 private android.app.Dialog sheet()throws Exception{return (android.app.Dialog)field("sheet");}
 @Test public void aDeviceOpensASheetWithViewScreenCopyAddressAndDetails()throws Exception{
  multiesHome();
  up(peer("sams-laptop","Sam's laptop","u-sam","Sam",true,0,"100.64.0.5"),peer("alis-pc","Ali's PC","u-ali","Ali",false,0,"100.64.0.7"));
  android.view.View row=rowOf("Sam's laptop");assertNotNull(row);
  assertTrue(String.valueOf(row.getContentDescription()),String.valueOf(row.getContentDescription()).startsWith("Sam's laptop, Sam, online"));
  row.performClick();idle();
  android.app.Dialog sheet=sheet();assertTrue(sheet.isShowing());
  Button view=sheet.findViewById(R.id.sheet_view_button);android.view.View copy=sheet.findViewById(R.id.sheet_copy_button),details=sheet.findViewById(R.id.sheet_details_button);
  assertEquals("View screen",view.getText().toString());assertEquals("Copy address",rowText(copy));assertEquals("Details",rowText(details));
  assertTrue(view.isEnabled());
  copy.performClick();idle();
  ClipboardManager clipboard=(ClipboardManager)activity.getSystemService(Context.CLIPBOARD_SERVICE);
  assertEquals("100.64.0.5",clipboard.getPrimaryClip().getItemAt(0).getText().toString());
  rowOf("Sam's laptop").performClick();idle();
  sheet().findViewById(R.id.sheet_view_button).performClick();idle();
  Intent viewer=Shadows.shadowOf(activity).getNextStartedActivity();
  assertEquals(ViewerActivity.class.getName(),viewer.getComponent().getClassName());
  assertEquals("100.64.0.5",viewer.getStringExtra("peer_ip"));assertEquals("sams-laptop",viewer.getStringExtra("peer_name"));
  assertEquals("Sam",viewer.getStringExtra(ViewerActivity.EXTRA_OWNER));
  // An offline device cannot be viewed, and still shows its details.
  rowOf("Ali's PC").performClick();idle();
  assertFalse(((Button)sheet().findViewById(R.id.sheet_view_button)).isEnabled());
  assertTrue(rowText(rowOf("Ali's PC")).contains("Ali's PC"));
  sheet().findViewById(R.id.sheet_details_button).performClick();idle();
  String said=message(latestDialog());assertTrue(said,said.contains("Mnet address: 100.64.0.7"));assertTrue(said.contains("Owner: Ali"));
 }
 // Details tells the route the engine reports now, not the one the list was first drawn with: on the
 // 16 December release test the path to a PC turned direct while Details kept saying "relayed".
 @Test public void detailsFollowTheRouteWhenOnlyTheRouteChanged()throws Exception{
  multiesHome();
  String relayed=peer("office-laptop","Office laptop","u-oli","Olivia",true,0,"100.64.0.5").replace("}",",\"relay\":true}");
  up(relayed);
  rowOf("Office laptop").performClick();idle();
  sheet().findViewById(R.id.sheet_details_button).performClick();idle();
  String said=message(latestDialog());assertTrue(said,said.contains("Connection: relayed through the Mnet server"));
  latestDialog().dismiss();idle();
  up(relayed.replace("\"relay\":true","\"relay\":false"));
  rowOf("Office laptop").performClick();idle();
  sheet().findViewById(R.id.sheet_details_button).performClick();idle();
  said=message(latestDialog());assertTrue(said,said.contains("Connection: direct"));
 }
 // Mnet starts by itself once it may, and not after a stop with a reason the person has to see.
 @Test public void homeStartsTheConnectionByItselfAndTryAgainFollowsAFailure()throws Exception{
  multiesHome();
  controller.pause();controller.resume();idle();
  Intent started=Shadows.shadowOf(activity).getNextStartedService();assertNotNull("Mnet did not start by itself",started);
  MnetVpnService.lastStatus="{\"status\":\"down\",\"failure\":\"server-error\",\"last_error\":\"fixture\"}";
  statusJson(MnetVpnService.lastStatus);
  controller.pause();controller.resume();idle();
  assertNull("Mnet retried a failure by itself on every return",Shadows.shadowOf(activity).getNextStartedService());
  assertEquals("Try again",button(R.id.status_button).getText().toString());
  tap(R.id.status_button);
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());assertEquals("Connecting…",text(R.id.status_title));
 }
 @Test public void pullToRefreshAsksTheRunningConnectionForAFreshList()throws Exception{
  multiesHome();up();MnetVpnService.alive=true;
  android.view.View page=(android.view.View)field("page");
  assertTrue("no Refresh action for a screen reader",page.performAccessibilityAction(R.id.refresh_action,null));
  Intent refresh=Shadows.shadowOf(activity).getNextStartedService();
  assertNotNull(refresh);assertEquals(MnetVpnService.ACTION_REFRESH,refresh.getAction());
 }
 // Notifications are asked for at the first Show my screen now, never at start.
 @Test @Config(sdk=33) public void notificationsAreAskedForAtTheFirstShareMyScreen()throws Exception{
  signIn();
  tap(R.id.explain_continue_button);activity.onActivityResult(1,android.app.Activity.RESULT_OK,null);idle();
  assertNull("notifications were asked for at start",Shadows.shadowOf(activity).getLastRequestedPermission());
  while(Shadows.shadowOf(activity).getNextStartedActivity()!=null){}
  tap(R.id.host_session_button);
  assertEquals(android.Manifest.permission.POST_NOTIFICATIONS,Shadows.shadowOf(activity).getLastRequestedPermission().requestedPermissions[0]);
  Intent asked=Shadows.shadowOf(activity).getNextStartedActivity();
  assertTrue("the question was not asked first",asked==null||!HostingActivity.class.getName().equals(String.valueOf(asked.getComponent()==null?null:asked.getComponent().getClassName())));
  assertNull("the sharing page opened over the question",Shadows.shadowOf(activity).getNextStartedActivity());
  activity.onRequestPermissionsResult(2,new String[]{android.Manifest.permission.POST_NOTIFICATIONS},new int[]{android.content.pm.PackageManager.PERMISSION_DENIED});
  assertEquals("a refusal stopped sharing",HostingActivity.class.getName(),Shadows.shadowOf(activity).getNextStartedActivity().getComponent().getClassName());
  Object first=Shadows.shadowOf(activity).getLastRequestedPermission();
  tap(R.id.host_session_button);
  assertSame("asked twice",first,Shadows.shadowOf(activity).getLastRequestedPermission());
  assertEquals(HostingActivity.class.getName(),Shadows.shadowOf(activity).getNextStartedActivity().getComponent().getClassName());
 }
 @Test public void tappingTheConnectionLineOffersToSwitchWorkspace()throws Exception{
  multiesHome();up();
  ((android.view.View)activity.findViewById(R.id.status_title).getParent()).performClick();idle();
  android.app.AlertDialog asked=latestDialog();
  assertEquals("Switch workspace?",title(asked));
  assertEquals("This phone will leave Fintex. You can then choose another workspace in Multies.",message(asked));
  click(asked,android.app.AlertDialog.BUTTON_NEGATIVE);
  assertFalse(LeaveNetwork.leaving());assertTrue(prefs().contains("network"));
 }
 // Contract L.7: a 403 on the map is a pause while Multies cannot be checked. Not removed: wait, and keep the list.
 @Test public void aPausedPhoneWaitsAndKeepsItsPlace()throws Exception{
  multiesHome();
  up(peer("sams-laptop","Sam's laptop","u-sam","Sam",true,0,"100.64.0.5"));
  statusJson("{\"status\":\"waiting-approval\",\"paused\":true}");
  assertEquals(MainActivity.HOME,activity.mode());assertFalse(prefs().contains(MultiesClient.REMOVED_KEY));
  assertEquals("Connecting…",text(R.id.status_title));
  assertEquals("Mnet is checking with Multies. Your devices will be back in a moment.",text(R.id.status_hint));
  assertFalse("approval offered for a pause",visible(button(R.id.status_button)));
  assertNotNull("the list was emptied by a pause",rowOf("Sam's laptop"));
  up(peer("sams-laptop","Sam's laptop","u-sam","Sam",true,0,"100.64.0.5"));
  assertEquals("Connected · Fintex",text(R.id.status_title));
 }
 // 429 from the control server: slow down, not a failure of the workspace.
 @Test public void aBusyServerSaysSoWithTryAgain()throws Exception{
  tap(R.id.continue_multies_button);Shadows.shadowOf(activity).getNextStartedActivity();
  mobile.Mobile.enrollError="busy";
  controller.newIntent(opening(CALLBACK));idle();
  assertEquals("Mnet is busy. Try again in a moment.",text(R.id.welcome_note));
  assertTrue(visible(button(R.id.welcome_retry_button)));nothingSaved();
 }
 // While the control server wakes, the page says Connecting…, not a problem.
 @Test public void waitingForTheServerReadsConnecting()throws Exception{
  java.util.List<Runnable> held=new java.util.ArrayList<>();
  MultiesClient.worker=held::add;
  tap(R.id.continue_multies_button);
  assertEquals("Connecting…",text(R.id.welcome_busy));assertFalse(button(R.id.continue_multies_button).isEnabled());
  MultiesClient.worker=Runnable::run;for(Runnable r:held)r.run();idle();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedActivity());
 }
 // Contract L.7 at start: a 403 on the first map is a pause. Mnet waits and starts again by itself.
 @Test public void aPhonePausedAtStartWaitsAndStartsAgain()throws Exception{
  multiesHome();MainActivity.pauseRetryMillis=5_000;
  try{
   MnetVpnService.lastStatus="{\"status\":\"down\",\"failure\":\"paused\",\"last_error\":\"fixture\"}";
   statusJson(MnetVpnService.lastStatus);
   assertEquals(MainActivity.HOME,activity.mode());assertFalse(prefs().contains(MultiesClient.REMOVED_KEY));
   assertEquals("Connecting…",text(R.id.status_title));
   assertEquals("Mnet is checking with Multies. Your devices will be back in a moment.",text(R.id.status_hint));
   assertFalse("Try again offered for a pause",visible(button(R.id.status_button)));
   assertNull(Shadows.shadowOf(activity).getNextStartedService());
   Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(6));
   assertNotNull("a paused phone did not start again",Shadows.shadowOf(activity).getNextStartedService());
  }finally{MainActivity.pauseRetryMillis=30_000;}
 }
 // Stopped without a reason (for example by Android): Home does not claim to be connecting.
 @Test public void aStopWithoutAReasonOffersTryAgain()throws Exception{
  multiesHome();up();
  statusJson("{\"status\":\"down\"}");
  assertEquals("Not connected",text(R.id.status_title));assertEquals("Try again",button(R.id.status_button).getText().toString());
  tap(R.id.status_button);assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 // The notification's Disconnect switches Mnet off; the home page then shows the off state, not a restart.
 @Test public void switchedOffFromTheNotificationStaysOff()throws Exception{
  multiesHome();
  prefs().edit().putBoolean(MultiesClient.OFF_KEY,true).commit();
  statusJson("{\"status\":\"down\"}");
  controller.pause();controller.resume();idle();
  assertEquals(MainActivity.OFF,activity.mode());assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 // Every failure the main screens can show, in their words.
 @Test public void failuresOnTheMainScreensUseNoNetworkWords()throws Exception{
  multiesHome();
  for(String code:new String[]{"server-unreachable","timeout","device-refused","key-rejected","network-not-found","approval-denied","server-busy","server-error","request-rejected","other","vpn-refused","setup"}){
   String said=MainActivity.failureText(code);if(said!=null)assertNone(NETWORK_WORDS,"failure "+code,said);
   statusJson("{\"status\":\"down\",\"failure\":\""+code+"\",\"last_error\":\"engine wording\"}");
   assertNone(NETWORK_WORDS,"Home after "+code,shownText(activity));
  }
 }
}
