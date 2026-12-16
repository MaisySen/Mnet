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

// Actual Activity code, simulated framework, resource placeholders and fake VPN endpoint.
// The invite way in, unchanged in behaviour since Mnet for Multies: it now opens from
// Welcome's "Have an invite link?" instead of a "Join with an invite" button, and the
// details it carries are held in memory, not in the manual form (now in Settings).
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk={24,25,26,33})
public class MainActivityTest {
 private ActivityController<MainActivity> controller;
 private MainActivity activity;
 @Before public void create(){prepareFakes();controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();idle();}
 @After public void destroy()throws Exception{
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(LeaveNetwork.leaving()&&System.nanoTime()<end){idle();Thread.sleep(2);}
  controller.pause().stop().destroy();resetFakes();
 }
 private void vpnAlreadyPermitted(){org.robolectric.shadows.ShadowVpnService.setPrepareResult(null);}
 private Object field(String name)throws Exception{return Pages.field(activity,name);}
 private String text(String name)throws Exception{return ((TextView)field(name)).getText().toString();}
 private void statusJson(String json)throws Exception{
  ((BroadcastReceiver)field("statusReceiver")).onReceive(activity,new Intent(MnetVpnService.ACTION_STATUS).putExtra(MnetVpnService.EXTRA_STATUS,json));
 }
 private static final String KEY="mnet_AbC-123_xyzAbC-123_xyzAbC-123_x";
 private static final String LINK="https://control.example.com/invite#n=home&k="+KEY;
 private static final String APP_LINK="mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k="+KEY;
 private static final String SUMMARY="home on control.example.com";
 private static final String TRUST="Only continue if someone you trust sent you this link.";
 private EditText inviteField(){return activity.findViewById(R.id.invite_link);}
 private void openInviteField(){activity.findViewById(R.id.have_invite_button).performClick();idle();}
 private void nothingSavedOrStarted(){
  SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  for(String saved:new String[]{"server","network","authkey","name","exitnode",MnetVpnService.VPN_DISCLOSURE_KEY})assertFalse(saved+" was saved",prefs.contains(saved));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
 }
 private void copy(String text){
  ClipboardManager clipboard=(ClipboardManager)activity.getSystemService(Context.CLIPBOARD_SERVICE);
  clipboard.setPrimaryClip(ClipData.newPlainText("fixture",text));
 }
 private String everyViewText(){StringBuilder all=new StringBuilder();collectText(activity.findViewById(android.R.id.content),all);return all.toString();}
 private String joinName(){return DeviceName.fit(android.os.Build.MODEL);}
 // Invite and manual setup read the same explanation page as a Multies join before Android's prompt.
 private void explaining(){assertEquals("the explanation is not shown",MainActivity.EXPLAIN,activity.mode());assertTrue(visible(activity.findViewById(R.id.explain_text)));}
 private void agreeOnThePage(){activity.findViewById(R.id.explain_continue_button).performClick();idle();}
 private void notNowOnThePage(){activity.findViewById(R.id.explain_not_now_button).performClick();idle();}
 private void acceptDisclosure(){activity.getSharedPreferences("mnet",0).edit().putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).commit();}
 private void recreate(){controller.recreate();activity=controller.get();idle();}
 private void restart(){controller.pause().stop().destroy();controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();idle();}
 private void startedBy(Intent intent){controller.pause().stop().destroy();controller=Robolectric.buildActivity(MainActivity.class,intent).create().start().resume();activity=controller.get();idle();}
 // Opens the invite field, enters the link and taps Continue. Returns the dialog that answers.
 private android.app.AlertDialog continueWith(String link){
  android.app.AlertDialog before=latestDialog();
  openInviteField();inviteField().setText(link);
  activity.findViewById(R.id.invite_continue_button).performClick();idle();
  android.app.AlertDialog asked=latestDialog();assertNotSame("no dialog answered the invite",before,asked);assertTrue(asked.isShowing());return asked;
 }
 // Details kept by a device that has joined its network at least once.
 private void saved(String server,String network,String key){
  activity.getSharedPreferences("mnet",0).edit().putString("server",server).putString("network",network).putString("authkey",key).putBoolean(MnetVpnService.JOINED_KEY,true).commit();
 }
 // A joined device that may connect: it is on Home.
 private void home(){saved("https://control.example.com","home","fixture-key");acceptDisclosure();vpnAlreadyPermitted();restart();assertEquals(MainActivity.HOME,activity.mode());}

 @Test public void welcomeOffersMultiesFirstAndTheInviteQuietlyUnderIt()throws Exception{
  assertEquals(MainActivity.WELCOME,activity.mode());
  String shown=shownText(activity);
  assertTrue(shown,shown.contains("Your team's devices, one tap away\n"));
  Button go=activity.findViewById(R.id.continue_multies_button);assertTrue(visible(go));assertEquals("Continue with Multies",go.getText().toString());
  Button invite=activity.findViewById(R.id.have_invite_button);assertTrue(visible(invite));assertEquals("Have an invite link?",invite.getText().toString());
  noConnectButton(activity);
  assertFalse("the invite field is open before anyone asked",visible(inviteField()));
  assertFalse("sharing is offered before this phone is in a workspace",visible(activity.findViewById(R.id.host_session_button)));
  android.app.AlertDialog before=latestDialog();
  copy(LINK);
  invite.performClick();idle();
  assertTrue(visible(inviteField()));assertFalse("the link opener is still there",visible(invite));
  assertTrue("the field to fill in is not focused",inviteField().hasFocus());
  assertEquals("the clipboard was read before Paste was tapped","",inviteField().getText().toString());
  assertEquals("Paste",((Button)activity.findViewById(R.id.invite_paste_button)).getText().toString());
  assertEquals("Continue",((Button)activity.findViewById(R.id.invite_continue_button)).getText().toString());
  assertTrue(shownText(activity).contains("Invite link\n"));
  assertSame("a dialog opened",before,latestDialog());nothingSavedOrStarted();
 }
 @Test public void whatIsNotAnInviteIsRefusedOnTheFieldAndStartsNothing()throws Exception{
  openInviteField();
  android.app.AlertDialog before=latestDialog();
  Button next=activity.findViewById(R.id.invite_continue_button);
  for(String typed:new String[]{"","hello","https://control.example.com/",KEY,"https://control.example.com/invite#n=home&k=not-a-key","mnet://join?s=https%3A%2F%2Fcontrol.example.com&n=home&k="+KEY}){
   inviteField().setText(typed);next.performClick();idle();
   assertEquals("after \""+typed+"\"","That is not a Mnet invite link. Ask whoever invited you to send it again.",String.valueOf(inviteField().getError()));
   assertEquals("typed text was lost",typed,inviteField().getText().toString());
   assertSame("a dialog opened for \""+typed+"\"",before,latestDialog());nothingSavedOrStarted();
   assertTrue(visible(inviteField()));
  }
  inviteField().setText("https://");assertNull(inviteField().getError());
  inviteField().onEditorAction(android.view.inputmethod.EditorInfo.IME_ACTION_DONE);
  assertNotNull(inviteField().getError());nothingSavedOrStarted();
 }
 @Test public void pasteFillsTheFieldFromTheClipboardAndNothingMore()throws Exception{
  openInviteField();
  android.app.AlertDialog before=latestDialog();
  Button paste=activity.findViewById(R.id.invite_paste_button);
  copy("  "+LINK+"\n");paste.performClick();
  assertEquals(SUMMARY,inviteField().getText().toString());assertNull(inviteField().getError());
  assertFalse("the key is on screen",everythingOnScreen(activity,null).contains("mnet_"));
  assertSame("pasting must not answer for the person",before,latestDialog());nothingSavedOrStarted();
  copy("something else that was copied");paste.performClick();
  assertEquals("something else that was copied",inviteField().getText().toString());
  assertEquals("That is not a Mnet invite link. Ask whoever invited you to send it again.",String.valueOf(inviteField().getError()));
  ClipboardManager clipboard=(ClipboardManager)activity.getSystemService(Context.CLIPBOARD_SERVICE);
  clipboard.setPrimaryClip(ClipData.newIntent("fixture",new Intent("fixture.not.text")));paste.performClick();
  assertEquals("something else that was copied",inviteField().getText().toString());
  assertTrue(String.valueOf(inviteField().getError()).contains("Copy the invite link"));
  StringBuilder huge=new StringBuilder();for(int i=0;i<5000;i++)huge.append("0123456789");
  copy(huge.toString());paste.performClick();
  assertTrue(inviteField().getText().length()<=600);assertNotNull(inviteField().getError());
  nothingSavedOrStarted();
 }
 // The one-time key in a pasted link must not be readable on the page, and must never reach the state Android saves.
 @Test public void theInviteKeyIsNeitherReadableInTheFieldNorSavedWithThePage()throws Exception{
  openInviteField();
  copy(LINK);activity.findViewById(R.id.invite_paste_button).performClick();
  assertEquals(SUMMARY,inviteField().getText().toString());
  assertFalse("the key is in a view",everyViewText().contains("mnet_"));
  String saved=savedState(controller);
  assertTrue("the saved state was not read: "+saved,saved.contains("invite_open"));
  assertFalse("the key was written to the saved state",saved.contains("mnet_"));
  assertFalse("the link was written to the saved state",saved.contains("control.example.com/invite"));
  activity.findViewById(R.id.invite_continue_button).performClick();idle();
  android.app.AlertDialog asked=latestDialog();assertEquals("Join home?",title(asked));
  saved=savedState(controller);assertFalse(saved.contains("mnet_"));assertFalse(saved.contains("control.example.com/invite"));
  assertFalse(everythingOnScreen(activity,asked).contains("mnet_"));
  // A rotation keeps the invite in memory: the question and the field come back, and Join still joins.
  recreate();
  android.app.AlertDialog restored=latestDialog();assertNotSame(asked,restored);assertTrue(restored.isShowing());
  assertEquals("Join home?",title(restored));
  assertEquals(SUMMARY,inviteField().getText().toString());assertFalse(everyViewText().contains("mnet_"));
  android.os.Bundle whileAsking=new android.os.Bundle();controller.saveInstanceState(whileAsking);
  click(restored,android.app.AlertDialog.BUTTON_POSITIVE);
  explaining();
  assertFalse("the key was written to the saved state",savedState(controller).contains("mnet_"));
  // The join waits in memory across a rotation, and the person's Continue saves it.
  recreate();explaining();
  agreeOnThePage();
  assertEquals(KEY,activity.getSharedPreferences("mnet",0).getString("authkey",null));
 }
 @Test public void aLinkPastedIntoTheFieldIsShownAsASummaryAndEditingItLetsItGo()throws Exception{
  openInviteField();android.app.AlertDialog before=latestDialog();
  inviteField().setText(" "+LINK+"\n");
  assertEquals(SUMMARY,inviteField().getText().toString());assertNull(inviteField().getError());
  assertSame(before,latestDialog());nothingSavedOrStarted();
  inviteField().getText().append("m");
  activity.findViewById(R.id.invite_continue_button).performClick();idle();
  assertEquals("That is not a Mnet invite link. Ask whoever invited you to send it again.",String.valueOf(inviteField().getError()));
  assertEquals(SUMMARY+"m",inviteField().getText().toString());assertSame(before,latestDialog());
  inviteField().setText("");
  for(char c:LINK.toCharArray())inviteField().getText().append(c);
  assertEquals("typing was interrupted",LINK,inviteField().getText().toString());
  inviteField().onEditorAction(android.view.inputmethod.EditorInfo.IME_ACTION_DONE);idle();
  assertEquals(SUMMARY,inviteField().getText().toString());
  android.app.AlertDialog asked=latestDialog();assertNotSame(before,asked);assertEquals("Join home?",title(asked));
  assertFalse(everythingOnScreen(activity,asked).contains("mnet_"));nothingSavedOrStarted();
 }
 @Test public void anInviteAsksOnceAndSavesNothingUntilThePersonJoins()throws Exception{
  android.app.AlertDialog asked=continueWith("  "+LINK+" ");
  assertEquals("Join home?",title(asked));
  String body=message(asked);
  assertTrue(body,body.contains("control.example.com"));assertTrue(body,body.contains(joinName()));assertTrue(body,body.contains(TRUST));
  assertFalse(body.contains("mnet_")||body.contains(KEY));assertPlain("invite question",body);
  assertEquals("Join",label(asked,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("Not now",label(asked,android.app.AlertDialog.BUTTON_NEGATIVE));
  assertEquals("",label(asked,android.app.AlertDialog.BUTTON_NEUTRAL));
  assertEquals(SUMMARY,inviteField().getText().toString());
  nothingSavedOrStarted();
  click(asked,android.app.AlertDialog.BUTTON_NEGATIVE);
  assertFalse(asked.isShowing());nothingSavedOrStarted();
  activity.findViewById(R.id.invite_continue_button).performClick();idle();
  android.app.AlertDialog again=latestDialog();assertNotSame(asked,again);again.cancel();idle();
  nothingSavedOrStarted();
 }
 @Test public void joinContinuesThroughTheDisclosureAndAndroidsVpnPrompt()throws Exception{
  android.app.AlertDialog asked=continueWith(LINK);
  click(asked,android.app.AlertDialog.BUTTON_POSITIVE);
  assertFalse(asked.isShowing());
  explaining();
  nothingSavedOrStarted();
  assertFalse(everythingOnScreen(activity,null).contains("mnet_"));
  assertEquals("the link, with its key, was left in the field","",inviteField().getText().toString());
  agreeOnThePage();
  SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("https://control.example.com",prefs.getString("server",null));assertEquals("home",prefs.getString("network",null));
  assertEquals(KEY,prefs.getString("authkey",null));assertEquals(joinName(),prefs.getString("name",null));assertEquals("",prefs.getString("exitnode",null));
  assertFalse("an invite network was marked as a Multies workspace",prefs.contains(MultiesClient.MULTIES_KEY));
  assertNotNull("Android's VPN prompt was not opened",Shadows.shadowOf(activity).getNextStartedActivityForResult());
  assertNull("the service started before Android's prompt was answered",Shadows.shadowOf(activity).getNextStartedService());
  assertFalse(everythingOnScreen(activity,null).contains("mnet_"));
  activity.onActivityResult(1,android.app.Activity.RESULT_OK,null);idle();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  assertEquals(MainActivity.HOME,activity.mode());assertEquals("Connecting…",text("statusTitle"));
  noConnectButton(activity);assertTrue(visible(activity.findViewById(R.id.host_session_button)));
 }
 @Test public void decliningTheDisclosureAfterJoinLeavesNothingSaved()throws Exception{
  click(continueWith(LINK),android.app.AlertDialog.BUTTON_POSITIVE);
  explaining();
  notNowOnThePage();
  nothingSavedOrStarted();assertEquals(MainActivity.WELCOME,activity.mode());
  assertFalse(everythingOnScreen(activity,null).contains("mnet_"));
 }
 @Test public void joinWithTheDisclosureAlreadyAgreedGoesStraightToConnecting()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();
  click(continueWith(LINK),android.app.AlertDialog.BUTTON_POSITIVE);
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("https://control.example.com",prefs.getString("server",null));assertEquals("home",prefs.getString("network",null));assertEquals(KEY,prefs.getString("authkey",null));
  assertEquals("Connecting…",text("statusTitle"));
 }
 @Test public void appLinkFormOfAnInviteIsReadTheSameWay()throws Exception{
  android.app.AlertDialog asked=continueWith("mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3A8443&n=home-2&k="+KEY);
  assertEquals("Join home-2?",title(asked));
  assertTrue(message(asked).contains("control.example.com:8443"));
 }
 @Test public void aNameAlreadySavedIsTheNameTheDeviceJoinsWith()throws Exception{
  activity.getSharedPreferences("mnet",0).edit().putString("name","maisys-phone").commit();
  restart();acceptDisclosure();vpnAlreadyPermitted();
  android.app.AlertDialog asked=continueWith(LINK);
  assertTrue(message(asked),message(asked).contains("maisys-phone"));
  click(asked,android.app.AlertDialog.BUTTON_POSITIVE);
  assertEquals("maisys-phone",activity.getSharedPreferences("mnet",0).getString("name",null));
 }
 // A first join that never worked leaves its details behind. The next invite is a plain new join.
 @Test public void inviteAfterAFirstJoinThatNeverWorkedIsAskedAsANewJoin()throws Exception{
  activity.getSharedPreferences("mnet",0).edit().putString("server","https://other.example.com").putString("network","work").putString("authkey","fixture-used-key").commit();
  restart();acceptDisclosure();vpnAlreadyPermitted();
  assertEquals("details of a join that never worked are not a network this phone is on",MainActivity.WELCOME,activity.mode());
  android.app.AlertDialog asked=continueWith(LINK);
  assertEquals("Join home?",title(asked));
  click(asked,android.app.AlertDialog.BUTTON_POSITIVE);
  SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("https://control.example.com",prefs.getString("server",null));assertEquals("home",prefs.getString("network",null));
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 // The engine keeps one identity for one network. An invite to another must not write over it.
 @Test public void inviteToAnotherNetworkChangesNothingOnADeviceAlreadySetUp()throws Exception{
  for(String[] other:new String[][]{{"https://fixture.invalid","fixture-network"},{"https://control.example.com","work"},{"https://other.example.com","home"}}){
   saved(other[0],other[1],"fixture-saved-key");restart();
   while(Shadows.shadowOf(activity).getNextStartedService()!=null){}
   controller.newIntent(opening(APP_LINK));idle();
   android.app.AlertDialog told=latestDialog();
   assertEquals("This device is already in "+other[1]+". A device can be on one network at a time. To move this one, open Settings, then Sign out. After that, open the invite again.",message(told));
   assertEquals("OK",label(told,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("",label(told,android.app.AlertDialog.BUTTON_NEGATIVE));
   click(told,android.app.AlertDialog.BUTTON_POSITIVE);
   SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
   assertEquals(other[0],prefs.getString("server",null));assertEquals(other[1],prefs.getString("network",null));assertEquals("fixture-saved-key",prefs.getString("authkey",null));
   assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  }
 }
 // A used or expired invite leaves nothing worth trying again. The way in is a new invite.
 @Test public void aRefusedInviteOnADeviceThatNeverJoinedOffersTheInviteAgain()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();
  click(continueWith(LINK),android.app.AlertDialog.BUTTON_POSITIVE);
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  statusJson("{\"status\":\"joining\"}");assertEquals(MainActivity.HOME,activity.mode());
  statusJson("{\"status\":\"down\",\"failure\":\"key-rejected\",\"last_error\":\"join: control: fixture\"}");
  assertEquals(MainActivity.WELCOME,activity.mode());
  String note=text("welcomeNote");assertTrue(note,note.contains("new invite link"));assertFalse(note,note.contains("tap Connect"));
  assertNone(NETWORK_WORDS,"Welcome after a refused invite",shownText(activity));
  assertTrue("the invite field is not offered again",visible(inviteField()));
  assertTrue(activity.getSharedPreferences("mnet",0).getBoolean("needs_invite",false));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
  // After a restart the page is the way in again, and starts nothing.
  restart();assertEquals(MainActivity.WELCOME,activity.mode());assertNull(Shadows.shadowOf(activity).getNextStartedService());
  // A new invite is then a plain join, and joining clears the mark.
  vpnAlreadyPermitted();
  android.app.AlertDialog asked=continueWith(LINK);assertEquals("Join home?",title(asked));
  click(asked,android.app.AlertDialog.BUTTON_POSITIVE);
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());assertFalse(activity.getSharedPreferences("mnet",0).contains("needs_invite"));
 }
 // A device that has joined before keeps its identity. A refused key there leaves it on Home with Try again.
 @Test public void aRefusedKeyOnADeviceThatHasJoinedStaysHomeWithTryAgain()throws Exception{
  home();
  statusJson("{\"status\":\"down\",\"failure\":\"key-rejected\",\"last_error\":\"join: control: fixture\"}");
  assertEquals(MainActivity.HOME,activity.mode());assertEquals("Not connected",text("statusTitle"));
  assertEquals("Try again",((Button)activity.findViewById(R.id.status_button)).getText().toString());
 }
 // An exit device saved by an older version stops the connection with a sentence
 // that says to tap Try again. Try again lets that value go and connects without it.
 @Test public void tryAgainConnectsWithoutAnExitSavedByAnOlderVersion()throws Exception{
  home();
  activity.getSharedPreferences("mnet",0).edit().putString("exitnode","legacy-exit").commit();
  String refusal;
  try{new VpnStartupConfig("https://control.example.com","home","","phone","legacy-exit");throw new AssertionError("legacy exit accepted");}
  catch(IllegalArgumentException expected){refusal=expected.getMessage();}
  statusJson("{\"status\":\"down\",\"failure\":\"setup\",\"last_error\":\""+refusal+"\"}");
  Button again=activity.findViewById(R.id.status_button);
  assertTrue(visible(again));assertEquals("Try again",again.getText().toString());
  assertTrue("the sentence names a button that is not there: "+refusal,refusal.contains("tap "+again.getText()));
  again.performClick();idle();
  assertEquals("",activity.getSharedPreferences("mnet",0).getString("exitnode",null));
  assertNotNull("Try again did not connect",Shadows.shadowOf(activity).getNextStartedService());
 }
 // A new invite to the same network is how a used or expired key is replaced.
 @Test public void inviteToTheSameNetworkOffersConnectWithItsKey()throws Exception{
  saved("HTTPS://Control.Example.com/","home","fixture-old-key");acceptDisclosure();
  restart();
  controller.newIntent(opening(APP_LINK));idle();
  android.app.AlertDialog offered=latestDialog();
  assertEquals("This device is already set up for home.",message(offered));
  assertEquals("Connect",label(offered,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("Not now",label(offered,android.app.AlertDialog.BUTTON_NEGATIVE));
  click(offered,android.app.AlertDialog.BUTTON_NEGATIVE);
  assertEquals("fixture-old-key",activity.getSharedPreferences("mnet",0).getString("authkey",null));
  vpnAlreadyPermitted();
  controller.newIntent(opening(APP_LINK));idle();
  click(latestDialog(),android.app.AlertDialog.BUTTON_POSITIVE);
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals(KEY,prefs.getString("authkey",null));assertEquals("home",prefs.getString("network",null));assertEquals("https://control.example.com",prefs.getString("server",null));
 }
 @Test public void openInviteQuestionSurvivesRecreationWithoutAnsweringForThePerson()throws Exception{
  android.app.AlertDialog first=continueWith(LINK);
  recreate();
  android.app.AlertDialog restored=latestDialog();
  assertNotSame(first,restored);assertTrue(restored.isShowing());assertFalse(first.isShowing());
  assertEquals("Join home?",title(restored));assertTrue(message(restored).contains(TRUST));
  nothingSavedOrStarted();
  click(restored,android.app.AlertDialog.BUTTON_NEGATIVE);
  recreate();assertSame("an invite the person put off came back",restored,latestDialog());assertFalse(restored.isShowing());nothingSavedOrStarted();
  activity.findViewById(R.id.invite_continue_button).performClick();idle();
  recreate();
  click(latestDialog(),android.app.AlertDialog.BUTTON_POSITIVE);
  explaining();
 }
 // Any app or web page can open the page with a link. All a link can do is ask.
 @Test public void inviteOpenedFromALinkGoesStraightToTheQuestionAndNeverJoinsByItself()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();android.app.AlertDialog before=latestDialog();
  startedBy(opening(APP_LINK));
  android.app.AlertDialog asked=latestDialog();assertNotSame("the link was not asked about",before,asked);assertTrue(asked.isShowing());
  assertEquals("Join home?",title(asked));
  String body=message(asked);
  assertTrue(body.contains("control.example.com"));assertTrue(body.contains(TRUST));assertFalse(body.contains("mnet_"));
  SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  for(String saved:new String[]{"server","network","authkey","name"})assertFalse(saved+" was saved by opening a link",prefs.contains(saved));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  click(asked,android.app.AlertDialog.BUTTON_NEGATIVE);
  for(String saved:new String[]{"server","network","authkey","name"})assertFalse(prefs.contains(saved));
  recreate();assertSame("the same link was asked about twice",asked,latestDialog());
  controller.pause();controller.resume();assertSame(asked,latestDialog());
  startedBy(opening(APP_LINK).addFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY));
  assertSame("a link from Recents was asked about again",asked,latestDialog());
  startedBy(opening(APP_LINK));click(latestDialog(),android.app.AlertDialog.BUTTON_POSITIVE);
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());assertEquals("home",prefs.getString("network",null));assertEquals(KEY,prefs.getString("authkey",null));
 }
 @Test public void linkArrivingWhileThePageIsOpenIsAskedAboutOnce()throws Exception{
  android.app.AlertDialog before=latestDialog();
  controller.newIntent(opening(APP_LINK));idle();
  android.app.AlertDialog asked=latestDialog();assertNotSame(before,asked);assertEquals("Join home?",title(asked));nothingSavedOrStarted();
  controller.newIntent(opening("mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=work&k="+KEY));idle();
  android.app.AlertDialog second=latestDialog();assertNotSame(asked,second);assertFalse("two questions are open at once",asked.isShowing());
  assertEquals("Join work?",title(second));second.dismiss();
  controller.pause();controller.newIntent(opening(APP_LINK));assertSame("asked while the page was not in front",second,latestDialog());
  controller.resume();idle();
  android.app.AlertDialog third=latestDialog();assertNotSame(second,third);assertTrue(third.isShowing());
  third.dismiss();controller.pause();controller.resume();assertSame("asked again on the next return",third,latestDialog());
  nothingSavedOrStarted();
 }
 @Test public void linkThatIsNotAnInviteIsRefusedInOneSentence()throws Exception{
  for(String link:new String[]{"mnet://invite?n=home&k="+KEY,"mnet://join?s=https%3A%2F%2Fcontrol.example.com&n=home&k="+KEY,"mnet://invite?s=http%3A%2F%2Fcontrol.example.com&n=home&k="+KEY,"https://fixture-shown-nowhere.example/","mnet://invite"}){
   android.app.AlertDialog before=latestDialog();
   controller.newIntent(opening(link));idle();
   android.app.AlertDialog told=latestDialog();assertNotSame("no answer to "+link,before,told);
   assertEquals("That is not a Mnet invite link. Ask whoever invited you to send it again.",message(told));
   assertEquals("OK",label(told,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("",label(told,android.app.AlertDialog.BUTTON_NEGATIVE));
   String screen=everythingOnScreen(activity,told);assertFalse(screen.contains("mnet_")||screen.contains("fixture-shown-nowhere"));
   nothingSavedOrStarted();
   recreate();android.app.AlertDialog restored=latestDialog();assertNotSame(told,restored);assertTrue(restored.isShowing());
   assertEquals("That is not a Mnet invite link. Ask whoever invited you to send it again.",message(restored));
   click(restored,android.app.AlertDialog.BUTTON_POSITIVE);nothingSavedOrStarted();
  }
 }
 @Test public void intentsThatCarryNoLinkToOpenAreIgnored()throws Exception{
  android.app.AlertDialog before=latestDialog();
  controller.newIntent(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER));
  controller.newIntent(new Intent(Intent.ACTION_VIEW));
  controller.newIntent(new Intent(Intent.ACTION_SEND,android.net.Uri.parse(APP_LINK)));
  controller.newIntent(new Intent("fixture.other.action").putExtra("link",APP_LINK));
  idle();
  assertSame(before,latestDialog());nothingSavedOrStarted();
 }
 @Test public void inviteFieldIsNotLearnedByTheKeyboard()throws Exception{
  int type=inviteField().getInputType();
  assertEquals(android.text.InputType.TYPE_CLASS_TEXT,type&android.text.InputType.TYPE_MASK_CLASS);
  assertTrue((type&android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS)!=0);
  if(android.os.Build.VERSION.SDK_INT>=26)assertTrue((inviteField().getImeOptions()&android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING)!=0);
 }
 @Test public void openInviteFieldAndItsTextSurviveRecreation()throws Exception{
  openInviteField();inviteField().setText("https://control.example.com/inv");
  recreate();
  assertTrue("the open invite field closed",visible(inviteField()));
  assertEquals("https://control.example.com/inv",inviteField().getText().toString());
 }
 // Settings, Advanced, Invite link opens the same field here.
 @Test public void settingsCanOpenTheInviteField()throws Exception{
  controller.newIntent(new Intent(activity,MainActivity.class).setAction(MainActivity.ACTION_OPEN_INVITE));idle();
  assertTrue(visible(inviteField()));nothingSavedOrStarted();
 }
 // Manual setup typed in Settings arrives here in memory, and the same disclosure and prompt follow.
 @Test public void manualDetailsFromSettingsAreSavedOnlyAfterTheDisclosure()throws Exception{
  PendingJoin.hand(new PendingJoin("https://control.example.com","home","fixture-manual-key","maisys-phone"));
  controller.newIntent(new Intent(activity,MainActivity.class).setAction(MainActivity.ACTION_MANUAL_JOIN));idle();
  explaining();
  nothingSavedOrStarted();
  assertFalse("the key reached the saved state",savedState(controller).contains("fixture-manual-key"));
  assertNull("the details were handed over twice",PendingJoin.take());
  agreeOnThePage();
  SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("home",prefs.getString("network",null));assertEquals("fixture-manual-key",prefs.getString("authkey",null));assertEquals("maisys-phone",prefs.getString("name",null));
  assertNotNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  // An action from Settings without details does nothing.
  controller.newIntent(new Intent(activity,MainActivity.class).setAction(MainActivity.ACTION_MANUAL_JOIN));idle();
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 @Test public void failureAdviceNamesOnlyPlacesThatExist()throws Exception{
  for(String code:new String[]{"server-unreachable","timeout","device-refused","key-rejected","network-not-found","approval-denied","server-busy","server-error","request-rejected"}){
   String advice=MainActivity.failureText(code);
   assertFalse(code+": "+advice,advice.contains("Connection settings")||advice.contains("tap Connect")||advice.contains("Advanced: set up manually"));
  }
  assertTrue(MainActivity.failureText("network-not-found").contains("Settings, under Advanced"));
  assertTrue(MainActivity.failureText("request-rejected").contains("Settings, under Advanced"));
 }
 @Test public void engineFailuresAreExplainedInPlainWordsWithANextStep()throws Exception{
  home();
  String[][] cases={{"server-unreachable","could not reach"},{"timeout","too long"},{"device-refused","refused this phone"},
   {"key-rejected","invite was not accepted"},{"network-not-found","network with that name"},{"approval-denied","declined or removed"},
   {"server-busy","busy"},{"server-error","had a problem"},{"request-rejected","device name"},{"other","could not connect"},{"a-code-from-a-newer-engine","could not connect"}};
  for(String[] c:cases){
   statusJson("{\"status\":\"down\",\"failure\":\""+c[0]+"\",\"last_error\":\"join: control: fixture engine wording\"}");
   assertEquals("Not connected",text("statusTitle"));
   assertTrue(c[0]+" is explained as: "+text("statusHint"),text("statusHint").contains(c[1]));
   assertTrue("no next step for "+c[0],text("statusHint").contains(c[0].equals("key-rejected")?"new invite link":"Try again"));
   assertFalse("engine wording shown for "+c[0],text("statusHint").contains("join:"));
   assertNone(NETWORK_WORDS,"Home after "+c[0],shownText(activity));
   assertTrue(visible(activity.findViewById(R.id.status_button)));
  }
 }
 @Test public void failureTheAppAlreadyExplainedIsShownAsWritten()throws Exception{
  home();
  for(String code:new String[]{"setup","vpn-refused","dns-unavailable","approval-timeout","busy"}){
   statusJson("{\"status\":\"down\",\"failure\":\""+code+"\",\"last_error\":\"Fixture sentence written for the person.\"}");
   assertEquals("Fixture sentence written for the person.",text("statusHint"));
  }
 }
 @Test public void unreadableStatusIsNotPrintedRaw()throws Exception{
  home();
  statusJson("{not json \"authkey\":\"fixture-secret\"");
  assertFalse(everyViewText().contains("fixture-secret"));
 }
 // Some devices, work profiles and restricted users have no Android VPN permission screen to open.
 @Test public void missingAndroidVpnDialogIsExplainedInsteadOfCrashing()throws Exception{
  org.robolectric.shadows.ShadowVpnService.setPrepareResult(new Intent("fixture.vpn.dialog.that.does.not.exist"));
  Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(true);
  try{
   click(continueWith(LINK),android.app.AlertDialog.BUTTON_POSITIVE);
   explaining();agreeOnThePage();
   assertNull(Shadows.shadowOf(activity).getNextStartedService());
   assertEquals(MainActivity.PERMISSION,activity.mode());
   assertTrue(text("problemText"),text("problemText").contains("VPN permission screen"));
  }finally{Shadows.shadowOf(RuntimeEnvironment.getApplication()).checkActivities(false);}
 }
 private void optimised(boolean yes){
  Shadows.shadowOf((android.os.PowerManager)activity.getSystemService(Context.POWER_SERVICE)).setIgnoringBatteryOptimizations(activity.getPackageName(),!yes);
 }
 // Android's own "Restricted" battery setting for Mnet (Android 9 and later): background work is stopped.
 private void restricted(boolean yes){
  Shadows.shadowOf((android.app.ActivityManager)activity.getSystemService(Context.ACTIVITY_SERVICE)).setBackgroundRestricted(yes);
 }
 private void interruptedRun(){
  boot(7);MnetVpnService.alive=true;
  activity.getSharedPreferences("mnet",0).edit().putInt(MnetVpnService.RUN_MARK_KEY,7).commit();
  MnetVpnService.alive=false;
 }
 private void boot(int count){android.provider.Settings.Global.putInt(activity.getContentResolver(),android.provider.Settings.Global.BOOT_COUNT,count);}
 private void returnToPage(){controller.pause();controller.resume();idle();}
 // States table: battery saver stopping Mnet. One card, once, with Open battery settings.
 @Test public void batteryGuidanceFollowsARunThatEndedWithoutAStopOnce()throws Exception{
  home();
  android.view.View card=(android.view.View)field("batteryCard");
  assertFalse("guidance shown with nothing to explain",visible(card));
  org.junit.Assume.assumeTrue("Android has a Restricted battery setting from version 9",android.os.Build.VERSION.SDK_INT>=28);
  optimised(true);restricted(true);interruptedRun();
  returnToPage();
  assertTrue("a connection that ended in the background was not explained",visible(card));
  String said=text("batteryText");
  assertTrue(said,said.contains("ended without being switched off"));assertFalse(said.contains("Android stopped Mnet"));
  Button open=null;for(android.view.View v:all(card))if(v instanceof Button&&"Open battery settings".contentEquals(((Button)v).getText()))open=(Button)v;
  assertNotNull(open);open.performClick();
  Intent settings=Shadows.shadowOf(activity).getNextStartedActivity();
  assertEquals(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,settings.getAction());
  assertEquals("package:"+activity.getPackageName(),settings.getDataString());
  returnToPage();assertFalse("the card came back after it was acted on",visible(card));
  // Once: a later interrupted run is not explained again.
  activity.getSharedPreferences("mnet",0).edit().putInt(MnetVpnService.RUN_MARK_KEY,7).commit();
  returnToPage();assertFalse("the card was shown twice",visible(card));
 }
 // The device test: after Force stop the card said battery use was restricted, on a phone where it
 // was not. Android's default for every app, "Optimized", is not a restriction. The card appears
 // only when Android really restricts Mnet in the background, and so says nothing false.
 @Test public void theBatteryCardAppearsOnlyWhenAndroidRestrictsMnet()throws Exception{
  home();
  android.view.View card=(android.view.View)field("batteryCard");
  optimised(true);restricted(false);interruptedRun();
  returnToPage();
  assertFalse("the card said battery use is restricted on a phone with the default setting",visible(card));
  restricted(true);interruptedRun();
  returnToPage();
  assertEquals("the card follows Android's own Restricted setting",android.os.Build.VERSION.SDK_INT>=28,visible(card));
  if(visible(card))assertTrue(text("batteryText"),text("batteryText").contains("battery use is restricted for Mnet"));
  // Exempt from optimisation is not restricted either, whatever else is set.
  restricted(false);optimised(false);interruptedRun();
  returnToPage();assertFalse(visible(card));
 }
 @Test public void welcomeAndInviteDialogsUsePlainWords()throws Exception{
  assertPlain("welcome",everyViewText());
  assertNone(NETWORK_WORDS,"welcome",shownText(activity));
  openInviteField();assertNone(NETWORK_WORDS,"welcome with the invite field",shownText(activity));
 }
}
