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
 @After public void destroy()throws Exception{
  java.util.concurrent.CountDownLatch held=leaveHeld;if(held!=null)held.countDown();leaveHeld=null;
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(LeaveNetwork.leaving()&&System.nanoTime()<end){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(2);}
  controller.pause().stop().destroy();org.robolectric.shadows.ShadowVpnService.setPrepareResult(new Intent());
  LeaveNetwork.listen(null);mobile.Mobile.factory=mobile.Node::new;MnetVpnService.alive=false;MnetVpnService.stops=true;MnetVpnService.events.clear();MnetVpnService.lastStatus=null;MnetVpnService.lastAlwaysOn=false;
 }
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
 private static final String KEY="mnet_AbC-123_xyzAbC-123_xyzAbC-123_x";
 private static final String LINK="https://control.example.com/invite#n=home&k="+KEY;
 // As the page is before this device has joined anything: no network to connect to.
 private void notSetUp(){((EditText)activity.findViewById(R.id.network_name)).setText("");}
 private EditText inviteField(){return activity.findViewById(R.id.invite_link);}
 private void nothingSavedOrStarted(){
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  for(String saved:new String[]{"server","network","authkey","name","exitnode",MnetVpnService.VPN_DISCLOSURE_KEY})assertFalse(saved+" was saved",prefs.contains(saved));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
 }
 private void copy(String text){
  android.content.ClipboardManager clipboard=(android.content.ClipboardManager)activity.getSystemService(Context.CLIPBOARD_SERVICE);
  clipboard.setPrimaryClip(android.content.ClipData.newPlainText("fixture",text));
 }
 @Test public void firstRunOffersOnePrimaryActionToJoinWithAnInvite()throws Exception{
  ActivityController<MainActivity> fresh=Robolectric.buildActivity(MainActivity.class).create().start().resume();
  try{
   Button first=fresh.get().findViewById(R.id.connect_button);
   assertEquals("Join with an invite",first.getText().toString());assertTrue(visible(first));
  }finally{fresh.pause().stop().destroy();}
  notSetUp();Button join=activity.findViewById(R.id.connect_button);
  assertEquals("Join with an invite",join.getText().toString());
  assertEquals("Not connected",text("connectionTitle"));assertEquals("Join with an invite to get started.",text("connectionHint"));
  assertNotEquals("the invite field is open before anyone asked",android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
  android.app.AlertDialog before=latestDialog();
  copy(LINK);
  join.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals(android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
  assertNotEquals("two primary buttons at once",android.view.View.VISIBLE,join.getVisibility());
  assertTrue("the field to fill in is not focused",inviteField().hasFocus());
  assertEquals("the clipboard was read before Paste was tapped","",inviteField().getText().toString());
  assertEquals("Paste",((Button)activity.findViewById(R.id.invite_paste_button)).getText().toString());
  assertEquals("Continue",((Button)activity.findViewById(R.id.invite_continue_button)).getText().toString());
  StringBuilder shown=new StringBuilder();collectShownText(activity.findViewById(android.R.id.content),shown);
  assertTrue(shown.toString(),shown.toString().contains("Invite link\n"));
  assertNotEquals("the manual form opened too",android.view.View.VISIBLE,((android.view.View)field("setupCard")).getVisibility());
  assertSame("a dialog opened",before,latestDialog());nothingSavedOrStarted();
 }
 @Test public void whatIsNotAnInviteIsRefusedOnTheFieldAndStartsNothing()throws Exception{
  notSetUp();activity.findViewById(R.id.connect_button).performClick();
  android.app.AlertDialog before=latestDialog();
  Button next=activity.findViewById(R.id.invite_continue_button);
  for(String typed:new String[]{"","hello","https://control.example.com/",KEY,"https://control.example.com/invite#n=home&k=not-a-key","mnet://join?s=https%3A%2F%2Fcontrol.example.com&n=home&k="+KEY}){
   inviteField().setText(typed);next.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   assertEquals("after \""+typed+"\"","That is not a Mnet invite link. Ask whoever invited you to send it again.",String.valueOf(inviteField().getError()));
   assertEquals("typed text was lost",typed,inviteField().getText().toString());
   assertSame("a dialog opened for \""+typed+"\"",before,latestDialog());nothingSavedOrStarted();
   assertEquals(android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
  }
  // Correcting the text clears the complaint about the old text.
  inviteField().setText("https://");assertNull(inviteField().getError());
  // Keyboard Done on the field is the same as Continue.
  inviteField().onEditorAction(android.view.inputmethod.EditorInfo.IME_ACTION_DONE);
  assertNotNull(inviteField().getError());nothingSavedOrStarted();
 }
 @Test public void pasteFillsTheFieldFromTheClipboardAndNothingMore()throws Exception{
  notSetUp();activity.findViewById(R.id.connect_button).performClick();
  android.app.AlertDialog before=latestDialog();
  Button paste=activity.findViewById(R.id.invite_paste_button);
  copy("  "+LINK+"\n");paste.performClick();
  assertEquals("the pasted link, with its key, is readable in the field",SUMMARY,inviteField().getText().toString());assertNull(inviteField().getError());
  assertFalse("the key is on screen",everythingOnScreen(null).contains("mnet_"));
  assertSame("pasting must not answer for the person",before,latestDialog());nothingSavedOrStarted();
  copy("something else that was copied");paste.performClick();
  assertEquals("something else that was copied",inviteField().getText().toString());
  assertEquals("That is not a Mnet invite link. Ask whoever invited you to send it again.",String.valueOf(inviteField().getError()));
  // Nothing readable on the clipboard: the field keeps what it had.
  android.content.ClipboardManager clipboard=(android.content.ClipboardManager)activity.getSystemService(Context.CLIPBOARD_SERVICE);
  clipboard.setPrimaryClip(android.content.ClipData.newIntent("fixture",new Intent("fixture.not.text")));paste.performClick();
  assertEquals("something else that was copied",inviteField().getText().toString());
  assertTrue(String.valueOf(inviteField().getError()),String.valueOf(inviteField().getError()).contains("Copy the invite link"));
  // A clipboard too large to be a link does not fill the page.
  StringBuilder huge=new StringBuilder();for(int i=0;i<5000;i++)huge.append("0123456789");
  copy(huge.toString());paste.performClick();
  assertTrue(inviteField().getText().length()<=600);assertNotNull(inviteField().getError());
  nothingSavedOrStarted();
 }
 // What the invite field shows once it holds an invite: what it is for, never its key.
 private static final String SUMMARY="home on control.example.com";
 // Every text a saved instance state holds, however deep: what Android writes to disk when it ends the app.
 private static void savedText(Object value,StringBuilder out,java.util.Set<Object> seen,int depth)throws Exception{
  if(value==null||depth>12)return;
  if(value instanceof CharSequence){out.append(value).append('\n');return;}
  if(value instanceof Number||value instanceof Boolean||value instanceof Character||value instanceof Class)return;
  if(!seen.add(value))return;
  if(value instanceof android.os.Bundle){android.os.Bundle b=(android.os.Bundle)value;for(String key:b.keySet()){out.append(key).append('\n');savedText(b.get(key),out,seen,depth+1);}return;}
  if(value instanceof android.util.SparseArray){android.util.SparseArray<?> a=(android.util.SparseArray<?>)value;for(int i=0;i<a.size();i++)savedText(a.valueAt(i),out,seen,depth+1);return;}
  if(value instanceof java.util.Collection){for(Object item:(java.util.Collection<?>)value)savedText(item,out,seen,depth+1);return;}
  if(value.getClass().isArray()){if(!value.getClass().getComponentType().isPrimitive())for(Object item:(Object[])value)savedText(item,out,seen,depth+1);return;}
  if(!(value instanceof android.os.Parcelable))return;
  for(Class<?> c=value.getClass();c!=null&&c!=Object.class;c=c.getSuperclass())for(java.lang.reflect.Field f:c.getDeclaredFields()){
   if(java.lang.reflect.Modifier.isStatic(f.getModifiers())||f.getType().isPrimitive())continue;
   f.setAccessible(true);savedText(f.get(value),out,seen,depth+1);
  }
 }
 private String savedState()throws Exception{
  android.os.Bundle out=new android.os.Bundle();controller.saveInstanceState(out);
  StringBuilder all=new StringBuilder();savedText(out,all,java.util.Collections.newSetFromMap(new java.util.IdentityHashMap<>()),0);return all.toString();
 }
 private String everyViewText(){StringBuilder all=new StringBuilder();collectText(activity.findViewById(android.R.id.content),all);return all.toString();}
 // The one-time key in a pasted link must not be readable on the page, and must never reach the state Android saves.
 @Test public void theInviteKeyIsNeitherReadableInTheFieldNorSavedWithThePage()throws Exception{
  notSetUp();activity.findViewById(R.id.connect_button).performClick();
  copy(LINK);activity.findViewById(R.id.invite_paste_button).performClick();
  assertEquals(SUMMARY,inviteField().getText().toString());
  assertFalse("the key is in a view",everyViewText().contains("mnet_"));
  String saved=savedState();
  // The walk does read what fields hold: the typed server is there.
  assertTrue("the saved state was not read: "+saved,saved.contains("https://fixture.invalid"));
  assertFalse("the key was written to the saved state",saved.contains("mnet_"));
  assertFalse("the link was written to the saved state",saved.contains("control.example.com/invite"));
  // The same with the question open, which used to save the link to show it again.
  activity.findViewById(R.id.invite_continue_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog asked=latestDialog();assertEquals("Join home?",Shadows.shadowOf(asked).getTitle().toString());
  saved=savedState();assertFalse("the key was written to the saved state",saved.contains("mnet_"));assertFalse(saved.contains("control.example.com/invite"));
  assertFalse("the key is in a view",everyViewText().contains("mnet_"));assertFalse(everythingOnScreen(asked).contains("mnet_"));
  // A rotation keeps the invite in memory: the question and the field come back, and Join still joins.
  recreate();
  android.app.AlertDialog restored=latestDialog();assertNotSame(asked,restored);assertTrue(restored.isShowing());
  assertEquals("Join home?",Shadows.shadowOf(restored).getTitle().toString());
  assertEquals(SUMMARY,inviteField().getText().toString());assertFalse(everyViewText().contains("mnet_"));
  android.os.Bundle whileAsking=new android.os.Bundle();controller.saveInstanceState(whileAsking);
  restored.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("VPN data disclosure",Shadows.shadowOf(latestDialog()).getTitle().toString());
  assertEquals("home",((EditText)activity.findViewById(R.id.network_name)).getText().toString());
  // The manual form now holds the key, hidden. It is not written to the saved state either.
  assertEquals(KEY,((EditText)activity.findViewById(R.id.auth_key)).getText().toString());
  assertFalse("the key was written to the saved state",savedState().contains("mnet_"));
  recreate();assertEquals("a rotation lost the key of the join in progress",KEY,((EditText)activity.findViewById(R.id.auth_key)).getText().toString());
  latestDialog().dismiss();
  // After Android has ended the app, only the saved state is left. The person pastes again.
  android.app.AlertDialog last=latestDialog();
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class).create(whileAsking).start().restoreInstanceState(whileAsking).resume();activity=controller.get();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertSame("a question came back without its invite",last,latestDialog());
  assertEquals("",inviteField().getText().toString());assertEquals("",((EditText)activity.findViewById(R.id.auth_key)).getText().toString());
  assertEquals("the invite field closed",android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
  assertFalse(everyViewText().contains("mnet_"));nothingSavedOrStarted();
 }
 // A link pasted with the keyboard's own paste arrives as one edit. It is held the same way as with the Paste button.
 @Test public void aLinkPastedIntoTheFieldIsShownAsASummaryAndEditingItLetsItGo()throws Exception{
  notSetUp();activity.findViewById(R.id.connect_button).performClick();android.app.AlertDialog before=latestDialog();
  inviteField().setText(" "+LINK+"\n");
  assertEquals(SUMMARY,inviteField().getText().toString());assertNull(inviteField().getError());
  assertSame("a paste answered for the person",before,latestDialog());nothingSavedOrStarted();
  // Changing what the field shows lets go of the invite. A summary is not a link.
  inviteField().getText().append("m");
  activity.findViewById(R.id.invite_continue_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("That is not a Mnet invite link. Ask whoever invited you to send it again.",String.valueOf(inviteField().getError()));
  assertEquals(SUMMARY+"m",inviteField().getText().toString());assertSame(before,latestDialog());
  // A link typed a letter at a time is left alone until the person says it is finished.
  inviteField().setText("");
  for(char c:LINK.toCharArray())inviteField().getText().append(c);
  assertEquals("typing was interrupted",LINK,inviteField().getText().toString());
  inviteField().onEditorAction(android.view.inputmethod.EditorInfo.IME_ACTION_DONE);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals(SUMMARY,inviteField().getText().toString());
  android.app.AlertDialog asked=latestDialog();assertNotSame(before,asked);assertEquals("Join home?",Shadows.shadowOf(asked).getTitle().toString());
  assertFalse("the key is on screen",everythingOnScreen(asked).contains("mnet_"));nothingSavedOrStarted();
 }
 private static final String TRUST="Only continue if someone you trust sent you this link.";
 private String joinName(){return DeviceName.fit(android.os.Build.MODEL);}
 // Opens the invite field, enters the link and taps Continue. Returns the dialog that answers.
 private android.app.AlertDialog continueWith(String link){
  notSetUp();android.app.AlertDialog before=latestDialog();
  activity.findViewById(R.id.connect_button).performClick();inviteField().setText(link);
  activity.findViewById(R.id.invite_continue_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog asked=latestDialog();assertNotSame("no dialog answered the invite",before,asked);assertTrue(asked.isShowing());return asked;
 }
 private static String label(android.app.AlertDialog dialog,int which){
  Button b=dialog.getButton(which);return b==null||b.getVisibility()!=android.view.View.VISIBLE?"":b.getText().toString();
 }
 // What a sighted person or a screen reader meets: shown text, and what a shown field holds unless the field hides it.
 private static void onScreen(android.view.View view,StringBuilder out){
  if(view.getVisibility()!=android.view.View.VISIBLE)return;
  if(view.getContentDescription()!=null)out.append(view.getContentDescription()).append('\n');
  if(view instanceof EditText){
   EditText e=(EditText)view;if(e.getError()!=null)out.append(e.getError()).append('\n');
   if(!(e.getTransformationMethod() instanceof android.text.method.PasswordTransformationMethod))out.append(e.getText()).append('\n');
  }else if(view instanceof TextView)out.append(((TextView)view).getText()).append('\n');
  if(view instanceof android.view.ViewGroup){android.view.ViewGroup group=(android.view.ViewGroup)view;for(int i=0;i<group.getChildCount();i++)onScreen(group.getChildAt(i),out);}
 }
 private String everythingOnScreen(android.app.AlertDialog dialog){
  StringBuilder all=new StringBuilder();onScreen(activity.findViewById(android.R.id.content),all);
  if(dialog!=null){all.append(Shadows.shadowOf(dialog).getTitle()).append('\n').append(Shadows.shadowOf(dialog).getMessage()).append('\n');onScreen(dialog.getWindow().getDecorView(),all);}
  return all.toString();
 }
 @Test public void anInviteAsksOnceAndSavesNothingUntilThePersonJoins()throws Exception{
  android.app.AlertDialog asked=continueWith("  "+LINK+" ");
  assertEquals("Join home?",Shadows.shadowOf(asked).getTitle().toString());
  String body=Shadows.shadowOf(asked).getMessage().toString();
  assertTrue(body,body.contains("control.example.com"));assertTrue(body,body.contains(joinName()));assertTrue(body,body.contains(TRUST));
  assertFalse("the key is in the question",body.contains("mnet_")||body.contains(KEY));assertPlain("invite question",body);
  assertEquals("Join",label(asked,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("Not now",label(asked,android.app.AlertDialog.BUTTON_NEGATIVE));
  assertEquals("",label(asked,android.app.AlertDialog.BUTTON_NEUTRAL));
  assertEquals("the link, with its key, stayed readable in the field",SUMMARY,inviteField().getText().toString());
  assertFalse("the key is on screen",everythingOnScreen(asked).contains("mnet_"));
  assertEquals("the invite was put in the settings before the person agreed","",((EditText)activity.findViewById(R.id.network_name)).getText().toString());
  assertEquals("",((EditText)activity.findViewById(R.id.auth_key)).getText().toString());
  nothingSavedOrStarted();
  asked.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertFalse(asked.isShowing());nothingSavedOrStarted();
  assertEquals("",((EditText)activity.findViewById(R.id.network_name)).getText().toString());assertEquals("",((EditText)activity.findViewById(R.id.auth_key)).getText().toString());
  assertEquals("Join with an invite to get started.",text("connectionHint"));
  // The same again, answered by the back button.
  activity.findViewById(R.id.invite_continue_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog again=latestDialog();assertNotSame(asked,again);again.cancel();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  nothingSavedOrStarted();assertEquals("",((EditText)activity.findViewById(R.id.network_name)).getText().toString());
 }
 @Test public void joinContinuesThroughTheDisclosureAndAndroidsVpnPrompt()throws Exception{
  android.app.AlertDialog asked=continueWith(LINK);
  asked.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog disclosure=latestDialog();assertNotSame(asked,disclosure);assertFalse(asked.isShowing());
  assertEquals("VPN data disclosure",Shadows.shadowOf(disclosure).getTitle().toString());
  nothingSavedOrStarted();
  assertFalse("the key is on screen",everythingOnScreen(disclosure).contains("mnet_"));
  assertEquals("the link, with its key, was left in the field","",inviteField().getText().toString());
  disclosure.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("https://control.example.com",prefs.getString("server",null));assertEquals("home",prefs.getString("network",null));
  assertEquals(KEY,prefs.getString("authkey",null));assertEquals(joinName(),prefs.getString("name",null));assertEquals("",prefs.getString("exitnode",null));
  assertNotNull("Android's VPN prompt was not opened",Shadows.shadowOf(activity).getNextStartedActivityForResult());
  assertNull("the service started before Android's prompt was answered",Shadows.shadowOf(activity).getNextStartedService());
  assertFalse("the key is on screen",everythingOnScreen(null).contains("mnet_"));
  // The manual form holds the key once joined. Opened, it still hides it.
  ((Button)field("setupToggle")).performClick();assertTrue(visible(activity.findViewById(R.id.auth_key)));
  assertTrue(everythingOnScreen(null),everythingOnScreen(null).contains("https://control.example.com"));
  assertFalse("the key is on screen",everythingOnScreen(null).contains("mnet_"));
  ((Button)field("setupToggle")).performClick();
  activity.onActivityResult(1,android.app.Activity.RESULT_OK,null);
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());assertEquals("Connecting",text("connectionTitle"));
  assertEquals("Disconnect",((Button)activity.findViewById(R.id.connect_button)).getText().toString());
  assertEquals(android.view.View.VISIBLE,activity.findViewById(R.id.connect_button).getVisibility());
  assertNotEquals(android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
 }
 @Test public void decliningTheDisclosureAfterJoinLeavesNothingSaved()throws Exception{
  continueWith(LINK).getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog disclosure=latestDialog();assertEquals("VPN data disclosure",Shadows.shadowOf(disclosure).getTitle().toString());
  disclosure.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  nothingSavedOrStarted();
  // The person did agree to join. The next tap asks only what is still unanswered.
  Button primary=activity.findViewById(R.id.connect_button);assertEquals("Connect",primary.getText().toString());assertEquals(android.view.View.VISIBLE,primary.getVisibility());
  assertFalse("the key is on screen",everythingOnScreen(null).contains("mnet_"));
  primary.performClick();assertEquals("VPN data disclosure",Shadows.shadowOf(latestDialog()).getTitle().toString());assertNotSame(disclosure,latestDialog());
 }
 @Test public void joinWithTheDisclosureAlreadyAgreedGoesStraightToConnecting()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();
  continueWith(LINK).getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("https://control.example.com",prefs.getString("server",null));assertEquals("home",prefs.getString("network",null));assertEquals(KEY,prefs.getString("authkey",null));
  assertEquals("Connecting",text("connectionTitle"));
 }
 // The app link the invite page opens carries the same three things.
 @Test public void appLinkFormOfAnInviteIsReadTheSameWay()throws Exception{
  android.app.AlertDialog asked=continueWith("mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3A8443&n=home-2&k="+KEY);
  assertEquals("Join home-2?",Shadows.shadowOf(asked).getTitle().toString());
  assertTrue(Shadows.shadowOf(asked).getMessage().toString().contains("control.example.com:8443"));
 }
 @Test public void aNameAlreadySavedIsTheNameTheDeviceJoinsWith()throws Exception{
  activity.getSharedPreferences("mnet",0).edit().putString("name","maisys-phone").commit();
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();
  acceptDisclosure();vpnAlreadyPermitted();
  android.app.AlertDialog asked=continueWith(LINK);
  assertTrue(Shadows.shadowOf(asked).getMessage().toString(),Shadows.shadowOf(asked).getMessage().toString().contains("maisys-phone"));
  asked.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("maisys-phone",activity.getSharedPreferences("mnet",0).getString("name",null));
 }
 // Details kept by a device that has joined its network at least once.
 private void saved(String server,String network,String key){
  activity.getSharedPreferences("mnet",0).edit().putString("server",server).putString("network",network).putString("authkey",key).putBoolean(MnetVpnService.JOINED_KEY,true).commit();
 }
 // A first join that never worked, for example with a used invite, leaves
 // its details behind. The next invite is a plain new join, to any network.
 @Test public void inviteAfterAFirstJoinThatNeverWorkedIsAskedAsANewJoin()throws Exception{
  activity.getSharedPreferences("mnet",0).edit().putString("server","https://other.example.com").putString("network","work").putString("authkey","fixture-used-key").commit();
  acceptDisclosure();vpnAlreadyPermitted();
  android.app.AlertDialog asked=continueWith(LINK);
  assertEquals("Join home?",Shadows.shadowOf(asked).getTitle().toString());
  assertEquals("Join",label(asked,android.app.AlertDialog.BUTTON_POSITIVE));
  asked.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("https://control.example.com",prefs.getString("server",null));assertEquals("home",prefs.getString("network",null));
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 // The engine keeps one identity for one network. An invite to another must not write over it.
 @Test public void inviteToAnotherNetworkChangesNothingOnADeviceAlreadySetUp()throws Exception{
  for(String[] other:new String[][]{{"https://fixture.invalid","fixture-network"},{"https://control.example.com","work"},{"https://other.example.com","home"}}){
   saved(other[0],other[1],"fixture-saved-key");
   android.app.AlertDialog told=continueWith(LINK);
   assertEquals("This device is already on "+other[1]+". A device can be on one network at a time. To move this one, tap View connection details, then Leave this network. After that, open the invite again.",Shadows.shadowOf(told).getMessage().toString());
   assertEquals("OK",label(told,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("",label(told,android.app.AlertDialog.BUTTON_NEGATIVE));
   told.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
   assertEquals(other[0],prefs.getString("server",null));assertEquals(other[1],prefs.getString("network",null));assertEquals("fixture-saved-key",prefs.getString("authkey",null));
   assertEquals("",((EditText)activity.findViewById(R.id.network_name)).getText().toString());
   assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  }
 }
 // A used or expired invite leaves nothing worth trying again. The way in is
 // a new invite, so the main button offers that, also after the app restarts.
 @Test public void aRefusedInviteOnADeviceThatNeverJoinedOffersTheInviteAgain()throws Exception{
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  prefs.edit().putString("server","https://control.example.com").putString("network","home").putString("authkey","fixture-used-key").commit();
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();
  Button main=activity.findViewById(R.id.connect_button);
  status("down",false);assertEquals("Connect",main.getText().toString());
  statusJson("{\"status\":\"down\",\"failure\":\"server-unreachable\",\"last_error\":\"join: control: fixture\"}");
  assertEquals("Connect",main.getText().toString());
  statusJson("{\"status\":\"down\",\"failure\":\"key-rejected\",\"last_error\":\"join: control: fixture\"}");
  assertEquals("Join with an invite",main.getText().toString());
  assertTrue(text("connectionHint"),text("connectionHint").contains("new invite link"));
  assertFalse(text("connectionHint"),text("connectionHint").contains("tap Connect"));
  main.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals(android.view.View.VISIBLE,inviteField().getVisibility());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();
  assertEquals("Join with an invite",((Button)activity.findViewById(R.id.connect_button)).getText().toString());
  // A new invite is then a plain join, and joining clears the mark.
  acceptDisclosure();vpnAlreadyPermitted();
  activity.findViewById(R.id.connect_button).performClick();inviteField().setText(LINK);
  activity.findViewById(R.id.invite_continue_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("Join home?",Shadows.shadowOf(latestDialog()).getTitle().toString());
  latestDialog().getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  status("down",false);
  assertEquals("Connect",((Button)activity.findViewById(R.id.connect_button)).getText().toString());
 }
 // A device that has joined before keeps its identity. A refused key there
 // does not take Connect away.
 @Test public void aRefusedKeyOnADeviceThatHasJoinedKeepsConnect()throws Exception{
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  prefs.edit().putString("server","https://control.example.com").putString("network","home").putBoolean(MnetVpnService.JOINED_KEY,true).commit();
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();
  statusJson("{\"status\":\"down\",\"failure\":\"key-rejected\",\"last_error\":\"join: control: fixture\"}");
  assertEquals("Connect",((Button)activity.findViewById(R.id.connect_button)).getText().toString());
 }
 // A new invite to the same network is how a used or expired key is replaced.
 @Test public void inviteToTheSameNetworkOffersConnectWithItsKey()throws Exception{
  saved("HTTPS://Control.Example.com/","home","fixture-old-key");acceptDisclosure();vpnAlreadyPermitted();
  android.app.AlertDialog offered=continueWith(LINK);
  assertEquals("This device is already set up for home.",Shadows.shadowOf(offered).getMessage().toString());
  assertEquals("Connect",label(offered,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("Not now",label(offered,android.app.AlertDialog.BUTTON_NEGATIVE));
  offered.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("fixture-old-key",activity.getSharedPreferences("mnet",0).getString("authkey",null));assertNull(Shadows.shadowOf(activity).getNextStartedService());
  activity.findViewById(R.id.invite_continue_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  latestDialog().getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals(KEY,prefs.getString("authkey",null));assertEquals("home",prefs.getString("network",null));assertEquals("https://control.example.com",prefs.getString("server",null));
 }
 @Test public void openInviteQuestionSurvivesRecreationWithoutAnsweringForThePerson()throws Exception{
  android.app.AlertDialog first=continueWith(LINK);
  recreate();
  android.app.AlertDialog restored=latestDialog();
  assertNotSame("the invite question was lost on recreation",first,restored);assertTrue(restored.isShowing());assertFalse(first.isShowing());
  assertEquals("Join home?",Shadows.shadowOf(restored).getTitle().toString());
  assertTrue(Shadows.shadowOf(restored).getMessage().toString().contains(TRUST));
  nothingSavedOrStarted();assertEquals("",((EditText)activity.findViewById(R.id.network_name)).getText().toString());
  restored.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  recreate();assertSame("an invite the person put off came back",restored,latestDialog());assertFalse(restored.isShowing());nothingSavedOrStarted();
  // Join on a restored question still joins.
  activity.findViewById(R.id.invite_continue_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  recreate();
  latestDialog().getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("VPN data disclosure",Shadows.shadowOf(latestDialog()).getTitle().toString());
  assertEquals("home",((EditText)activity.findViewById(R.id.network_name)).getText().toString());
 }
 private static final String APP_LINK="mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k="+KEY;
 private static Intent opening(String link){return new Intent(Intent.ACTION_VIEW,android.net.Uri.parse(link));}
 // Replaces the page with one Android started for this intent, as a tap on a link does.
 private void startedBy(Intent intent){
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class,intent).create().start().resume();activity=controller.get();
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
 }
 // Any app or web page can open the page with a link. All a link can do is ask.
 @Test public void inviteOpenedFromALinkGoesStraightToTheQuestionAndNeverJoinsByItself()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();android.app.AlertDialog before=latestDialog();
  startedBy(opening(APP_LINK));
  android.app.AlertDialog asked=latestDialog();assertNotSame("the link was not asked about",before,asked);assertTrue(asked.isShowing());
  assertEquals("Join home?",Shadows.shadowOf(asked).getTitle().toString());
  String body=Shadows.shadowOf(asked).getMessage().toString();
  assertTrue(body,body.contains("control.example.com"));assertTrue(body,body.contains(TRUST));assertFalse(body.contains("mnet_"));
  assertEquals("Join",label(asked,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("Not now",label(asked,android.app.AlertDialog.BUTTON_NEGATIVE));
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  for(String saved:new String[]{"server","network","authkey","name"})assertFalse(saved+" was saved by opening a link",prefs.contains(saved));
  assertNull("opening a link started the VPN",Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  assertEquals("",((EditText)activity.findViewById(R.id.network_name)).getText().toString());assertEquals("",((EditText)activity.findViewById(R.id.auth_key)).getText().toString());
  assertFalse("the key is on screen",everythingOnScreen(asked).contains("mnet_"));
  asked.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  for(String saved:new String[]{"server","network","authkey","name"})assertFalse(prefs.contains(saved));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
  // Rotation hands the page the same intent again. The answer already given stands.
  recreate();assertSame("the same link was asked about twice",asked,latestDialog());
  controller.pause();controller.resume();assertSame(asked,latestDialog());
  // The same intent again when Android reopens the page from Recents.
  startedBy(opening(APP_LINK).addFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY));
  assertSame("a link from Recents was asked about again",asked,latestDialog());
  // The person's own Join is what joins.
  startedBy(opening(APP_LINK));latestDialog().getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertNotNull(Shadows.shadowOf(activity).getNextStartedService());assertEquals("home",prefs.getString("network",null));assertEquals(KEY,prefs.getString("authkey",null));
 }
 @Test public void linkArrivingWhileThePageIsOpenIsAskedAboutOnce()throws Exception{
  notSetUp();android.app.AlertDialog before=latestDialog();
  controller.newIntent(opening(APP_LINK));Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog asked=latestDialog();assertNotSame(before,asked);assertEquals("Join home?",Shadows.shadowOf(asked).getTitle().toString());nothingSavedOrStarted();
  // A second link takes the place of the first question. Two are never stacked.
  controller.newIntent(opening("mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=work&k="+KEY));Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog second=latestDialog();assertNotSame(asked,second);assertFalse("two questions are open at once",asked.isShowing());
  assertEquals("Join work?",Shadows.shadowOf(second).getTitle().toString());second.dismiss();
  // Android pauses the page, delivers the link, then resumes it.
  controller.pause();controller.newIntent(opening(APP_LINK));assertSame("asked while the page was not in front",second,latestDialog());
  controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog third=latestDialog();assertNotSame(second,third);assertTrue(third.isShowing());
  third.dismiss();controller.pause();controller.resume();assertSame("asked again on the next return",third,latestDialog());
  nothingSavedOrStarted();
 }
 @Test public void linkThatIsNotAnInviteIsRefusedInOneSentence()throws Exception{
  notSetUp();
  for(String link:new String[]{"mnet://invite?n=home&k="+KEY,"mnet://join?s=https%3A%2F%2Fcontrol.example.com&n=home&k="+KEY,"mnet://invite?s=http%3A%2F%2Fcontrol.example.com&n=home&k="+KEY,"https://fixture-shown-nowhere.example/","mnet://invite"}){
   android.app.AlertDialog before=latestDialog();
   controller.newIntent(opening(link));Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
   android.app.AlertDialog told=latestDialog();assertNotSame("no answer to "+link,before,told);
   assertEquals("That is not a Mnet invite link. Ask whoever invited you to send it again.",Shadows.shadowOf(told).getMessage().toString());
   assertEquals("OK",label(told,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("",label(told,android.app.AlertDialog.BUTTON_NEGATIVE));
   String screen=everythingOnScreen(told);assertFalse("what the link carried is on screen",screen.contains("mnet_")||screen.contains("fixture-shown-nowhere"));
   nothingSavedOrStarted();
   recreate();android.app.AlertDialog restored=latestDialog();assertNotSame(told,restored);assertTrue(restored.isShowing());
   assertEquals("That is not a Mnet invite link. Ask whoever invited you to send it again.",Shadows.shadowOf(restored).getMessage().toString());
   restored.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();nothingSavedOrStarted();
  }
 }
 @Test public void intentsThatCarryNoLinkToOpenAreIgnored()throws Exception{
  notSetUp();android.app.AlertDialog before=latestDialog();
  controller.newIntent(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER));
  controller.newIntent(new Intent(Intent.ACTION_VIEW));
  controller.newIntent(new Intent(Intent.ACTION_SEND,android.net.Uri.parse(APP_LINK)));
  controller.newIntent(new Intent("fixture.other.action").putExtra("link",APP_LINK));
  Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertSame(before,latestDialog());nothingSavedOrStarted();
 }
 @Test public void linkOnADeviceAlreadyConnectedChangesNothing()throws Exception{
  acceptDisclosure();vpnAlreadyPermitted();
  saved("https://control.example.com","home","fixture-saved-key");status("up",false);
  controller.newIntent(opening(APP_LINK));Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog same=latestDialog();
  assertEquals("This device is already on home.",Shadows.shadowOf(same).getMessage().toString());
  assertEquals("OK",label(same,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("",label(same,android.app.AlertDialog.BUTTON_NEGATIVE));
  same.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  controller.newIntent(opening("mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=work&k="+KEY));Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog other=latestDialog();assertNotSame(same,other);
  assertEquals("This device is already on home. A device can be on one network at a time. To move this one, tap View connection details, then Leave this network. After that, open the invite again.",Shadows.shadowOf(other).getMessage().toString());
  other.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("home",prefs.getString("network",null));assertEquals("fixture-saved-key",prefs.getString("authkey",null));
  assertNull("a link disconnected or reconnected the device",Shadows.shadowOf(activity).getNextStartedService());assertTrue((Boolean)field("connected"));
  assertEquals("Connected",text("connectionTitle"));
  // The question was open when the device connected: its Connect must not write over a live connection.
  status("down",false);controller.newIntent(opening(APP_LINK));Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog offered=latestDialog();assertEquals("Connect",label(offered,android.app.AlertDialog.BUTTON_POSITIVE));
  status("up",false);offered.getButton(android.app.AlertDialog.BUTTON_POSITIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("fixture-saved-key",prefs.getString("authkey",null));assertNull(Shadows.shadowOf(activity).getNextStartedService());
 }
 // The keyboard must not learn or suggest a link that carries a key.
 @Test public void inviteFieldIsNotLearnedByTheKeyboard()throws Exception{
  int type=inviteField().getInputType();
  assertEquals(android.text.InputType.TYPE_CLASS_TEXT,type&android.text.InputType.TYPE_MASK_CLASS);
  assertTrue((type&android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS)!=0);
  if(android.os.Build.VERSION.SDK_INT>=26)assertTrue((inviteField().getImeOptions()&android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING)!=0);
 }
 // A device with a server and a network to connect to is offered Connect, as before.
 @Test public void primaryActionFollowsWhetherThereIsANetworkToConnectTo()throws Exception{
  Button primary=activity.findViewById(R.id.connect_button);
  assertEquals("Connect",primary.getText().toString());
  status("down",false);assertEquals("Connect",primary.getText().toString());assertEquals("Connect when you are ready.",text("connectionHint"));
  notSetUp();
  assertEquals("Join with an invite",primary.getText().toString());assertEquals("Join with an invite to get started.",text("connectionHint"));
  status("down",false);assertEquals("Join with an invite",primary.getText().toString());assertEquals("Join with an invite to get started.",text("connectionHint"));
  primary.performClick();assertEquals(android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
  // Details typed by hand take over from the invite field.
  ((EditText)activity.findViewById(R.id.network_name)).setText("fixture-network");
  assertNotEquals(android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
  assertEquals(android.view.View.VISIBLE,primary.getVisibility());assertEquals("Connect",primary.getText().toString());
  assertEquals("Connect when you are ready.",text("connectionHint"));
  // An explanation of what went wrong is not replaced by the idle sentence.
  statusJson("{\"status\":\"down\",\"failure\":\"timeout\",\"last_error\":\"fixture\"}");String problem=text("connectionHint");
  notSetUp();assertEquals(problem,text("connectionHint"));
 }
 @Test public void openInviteFieldAndItsTextSurviveRecreation()throws Exception{
  notSetUp();activity.findViewById(R.id.connect_button).performClick();inviteField().setText("https://control.example.com/inv");
  controller.recreate();activity=controller.get();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("the invite field closed while it was being filled in",android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
  assertEquals("https://control.example.com/inv",inviteField().getText().toString());
  assertNotEquals(android.view.View.VISIBLE,activity.findViewById(R.id.connect_button).getVisibility());
  nothingSavedOrStarted();
  // What is typed there is kept in memory for the rotation. Android is not given it to save.
  assertFalse("the invite field's text was written to the saved state",savedState().contains("control.example.com/inv"));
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
  int inputs=0;for(android.view.View v:all((android.view.View)field("setupCard")))if(v instanceof EditText)inputs++;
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
  for(int id:new int[]{R.id.server_url,R.id.network_name,R.id.auth_key,R.id.device_name})assertFalse(visible(activity.findViewById(id)));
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
 // Visible all the way up. These pages are not attached to a window, so isShown() is always false.
 private static boolean visible(android.view.View view){
  for(Object v=view;v instanceof android.view.View;v=((android.view.View)v).getParent())if(((android.view.View)v).getVisibility()!=android.view.View.VISIBLE)return false;
  return true;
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
  assertFalse("a typed address has no name to show",view.hasExtra("peer_name"));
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
   assertEquals("the viewer was not told the name that was typed","office-laptop",view.getStringExtra("peer_name"));
  }finally{MnetVpnService.lastStatus=null;}
 }
 private static final String LAPTOP="{\"name\":\"office-laptop\",\"ipv4\":\"100.64.0.7\",\"online\":true}",
  TABLET="{\"name\":\"tablet\",\"ipv4\":\"100.64.0.8\",\"online\":true,\"relay\":true}",OLD_PHONE="{\"name\":\"old-phone\",\"ipv4\":\"100.64.0.9\",\"online\":false}";
 private void connectedWith(String... devices)throws Exception{
  statusJson("{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":["+String.join(",",devices)+"]}");Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
 }
 private android.view.ViewGroup deviceRows()throws Exception{return (android.view.ViewGroup)field("deviceRows");}
 private static String rowText(android.view.View row){StringBuilder out=new StringBuilder();collectShownText(row,out);return out.toString();}
 private android.view.View rowOf(String name)throws Exception{
  for(int i=0;i<deviceRows().getChildCount();i++)if(rowText(deviceRows().getChildAt(i)).startsWith(name+"\n"))return deviceRows().getChildAt(i);
  return null;
 }
 // The View screen button of a device's row, or null when the row offers none.
 private Button viewButton(String name)throws Exception{
  android.view.View row=rowOf(name);assertNotNull(name+" is not listed",row);
  for(android.view.View v:all(row))if(v instanceof Button&&visible(v)&&"View screen".contentEquals(((Button)v).getText()))return (Button)v;
  return null;
 }
 // Tapping a device replaces typing its name or address.
 @Test public void connectedPageListsTheOtherDevicesAndOpensTheOnesThatAreOnline()throws Exception{
  android.view.View card=(android.view.View)field("devicesCard");
  assertNotEquals("a device list with nothing to list",android.view.View.VISIBLE,card.getVisibility());
  connectedWith(TABLET,OLD_PHONE,LAPTOP);
  assertTrue(visible(card));
  StringBuilder shown=new StringBuilder();collectShownText(card,shown);String words=shown.toString();
  assertTrue(words,words.startsWith("Devices on your network\n"));
  // In name order, whatever order the engine reported them in.
  assertTrue(words,words.indexOf("office-laptop\nOnline\n")>0&&words.indexOf("office-laptop\n")<words.indexOf("old-phone\nOffline\n")&&words.indexOf("old-phone\n")<words.indexOf("tablet\nOnline\n"));
  assertFalse("addresses and connection paths belong behind View connection details: "+words,words.contains("100.64")||words.contains("relay")||words.contains("direct"));
  assertFalse(words,words.contains("No other devices"));
  assertEquals(3,deviceRows().getChildCount());
  assertNull("a device that is offline cannot be viewed",viewButton("old-phone"));
  Button open=viewButton("office-laptop");assertNotNull(open);
  assertEquals("View the screen of office-laptop",String.valueOf(open.getContentDescription()));
  assertEquals("View the screen of tablet",String.valueOf(viewButton("tablet").getContentDescription()));
  assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
  open.performClick();open.performClick();
  Intent view=Shadows.shadowOf(activity).getNextStartedActivity();assertNotNull(view);
  assertEquals(ViewerActivity.class.getName(),view.getComponent().getClassName());
  assertEquals("100.64.0.7",view.getStringExtra("peer_ip"));assertEquals("office-laptop",view.getStringExtra("peer_name"));
  assertNull("the second tap of a double tap opened a second session",Shadows.shadowOf(activity).getNextStartedActivity());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());
  android.os.SystemClock.sleep(1500);viewButton("tablet").performClick();
  assertEquals("100.64.0.8",Shadows.shadowOf(activity).getNextStartedActivity().getStringExtra("peer_ip"));
  assertPlain("device list",card);
 }
 @Test public void deviceListAppearsOnlyWhileConnectedAndSaysWhenItIsEmpty()throws Exception{
  android.view.View card=(android.view.View)field("devicesCard");
  for(String state:new String[]{"down","preparing","joining","waiting-approval","key-expired"}){
   statusJson("{\"status\":\""+state+"\",\"peers\":["+LAPTOP+"]}");
   assertFalse("devices listed while "+state,visible(card));assertFalse(visible(activity.findViewById(R.id.view_peer_button)));
  }
  connectedWith();
  assertTrue(visible(card));assertEquals(0,deviceRows().getChildCount());
  StringBuilder shown=new StringBuilder();collectShownText(card,shown);
  assertEquals("Devices on your network\nNo other devices yet. Add one from your network's dashboard.\nEnter an address instead\n",shown.toString());
  statusJson("{\"status\":\"up\",\"ipv4\":\"100.64.0.2\"}");assertTrue(visible(card));assertTrue(visible((android.view.View)field("devicesEmpty")));
  connectedWith(LAPTOP);
  assertFalse(visible((android.view.View)field("devicesEmpty")));assertNotNull(viewButton("office-laptop"));
  // The dialog for typing a name or address is still there, as the quieter way in.
  Button typed=activity.findViewById(R.id.view_peer_button);assertTrue(visible(typed));assertEquals("Enter an address instead",typed.getText().toString());
  typed.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("View another device",Shadows.shadowOf(latestDialog()).getTitle().toString());latestDialog().dismiss();
  status("down",false);assertFalse(visible(card));
  connectedWith(LAPTOP);assertTrue(visible(card));assertNotNull(viewButton("office-laptop"));
 }
 // A status arrives every second. Rows that have not changed are left alone, so focus and a screen reader's place stay put.
 @Test public void statusUpdatesDoNotRebuildTheDeviceList()throws Exception{
  Shadows.shadowOf((android.view.accessibility.AccessibilityManager)activity.getSystemService(Context.ACCESSIBILITY_SERVICE)).setEnabled(true);
  connectedWith(LAPTOP,OLD_PHONE,TABLET);
  Button open=viewButton("office-laptop");open.setFocusableInTouchMode(true);assertTrue(open.requestFocus());
  android.view.View[] rows={rowOf("office-laptop"),rowOf("old-phone"),rowOf("tablet")};
  java.util.List<String> events=new java.util.ArrayList<>();
  ((android.view.View)field("devicesCard")).setAccessibilityDelegate(new android.view.View.AccessibilityDelegate(){
   @Override public boolean onRequestSendAccessibilityEvent(android.view.ViewGroup host,android.view.View child,android.view.accessibility.AccessibilityEvent event){
    events.add(android.view.accessibility.AccessibilityEvent.eventTypeToString(event.getEventType()));return true;
   }
  });
  deviceRows().setOnHierarchyChangeListener(new android.view.ViewGroup.OnHierarchyChangeListener(){
   @Override public void onChildViewAdded(android.view.View parent,android.view.View child){events.add("row added");}
   @Override public void onChildViewRemoved(android.view.View parent,android.view.View child){events.add("row removed");}
  });
  android.text.TextWatcher watcher=new android.text.TextWatcher(){
   @Override public void beforeTextChanged(CharSequence text,int start,int count,int after){}
   @Override public void onTextChanged(CharSequence text,int start,int before,int count){events.add("text set");}
   @Override public void afterTextChanged(android.text.Editable text){}
  };
  for(android.view.View v:all((android.view.View)field("devicesCard")))if(v instanceof TextView)((TextView)v).addTextChangedListener(watcher);
  for(int i=0;i<3;i++){
   connectedWith(LAPTOP,OLD_PHONE,TABLET);
   // The same devices in another order, and with a connection path that changed.
   connectedWith(TABLET.replace(",\"relay\":true",""),LAPTOP.replace("}",",\"relay\":true}"),OLD_PHONE);
  }
  assertEquals("a status that changed nothing disturbed the list: "+events,0,events.size());
  assertSame(rows[0],deviceRows().getChildAt(0));assertSame(rows[1],deviceRows().getChildAt(1));assertSame(rows[2],deviceRows().getChildAt(2));
  assertSame(open,viewButton("office-laptop"));assertTrue("focus was taken from the button in use",open.hasFocus());
  events.clear();
  // One device goes offline, one comes online, one joins, one leaves: the rest are the same views.
  String newDevice="{\"name\":\"kitchen-tv\",\"ipv4\":\"100.64.0.12\",\"online\":true}";
  connectedWith(LAPTOP,OLD_PHONE.replace("false","true"),TABLET.replace("\"online\":true","\"online\":false"),newDevice);
  assertEquals("only what changed is touched","[row added, text set, text set]",events.toString());
  assertEquals(4,deviceRows().getChildCount());
  assertSame(rows[0],rowOf("office-laptop"));assertSame(rows[1],rowOf("old-phone"));assertSame(rows[2],rowOf("tablet"));
  assertSame(rowOf("kitchen-tv"),deviceRows().getChildAt(0));
  assertTrue(rowText(rows[1]),rowText(rows[1]).contains("Online"));assertNotNull(viewButton("old-phone"));
  assertTrue(rowText(rows[2]).contains("Offline"));assertNull(viewButton("tablet"));
  assertSame(open,viewButton("office-laptop"));assertTrue(open.hasFocus());
  connectedWith(LAPTOP,newDevice);
  assertEquals(2,deviceRows().getChildCount());assertSame(rows[0],rowOf("office-laptop"));assertNull(rowOf("tablet"));assertTrue(open.hasFocus());
  viewButton("kitchen-tv").performClick();assertEquals("100.64.0.12",Shadows.shadowOf(activity).getNextStartedActivity().getStringExtra("peer_ip"));
 }
 // What the engine reports is data. A device that cannot be dialled gets no button, and one without a name is not listed.
 @Test public void devicesThatCannotBeViewedOfferNoButton()throws Exception{
  connectedWith("{\"name\":\"no-address\",\"online\":true}","{\"name\":\"outside\",\"ipv4\":\"192.168.1.9\",\"online\":true}","{\"ipv4\":\"100.64.0.30\",\"online\":true}",LAPTOP);
  assertEquals(3,deviceRows().getChildCount());
  assertNull(viewButton("no-address"));assertNull(viewButton("outside"));assertNotNull(viewButton("office-laptop"));
  assertTrue(rowText(rowOf("outside")).contains("Online"));
 }
 private android.app.AlertDialog latestDialog(){return org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();}
 private String pageWords(){StringBuilder out=new StringBuilder();collectShownText(activity.findViewById(android.R.id.content),out);return out.toString();}
 // The page a person meets first holds one thing to do, and nothing about how the network works.
 @Test public void firstPageSaysOnlyWhatIsNeededToStart(){
  notSetUp();
  assertEquals("Mnet\nYour devices. Within reach.\nTHIS DEVICE\nNot connected\nJoin with an invite to get started.\nJoin with an invite\n"
   +"Advanced: set up manually\nPrivacy and support\n",pageWords());
 }
 private static final String FIRST_PAGE="Mnet\nYour devices. Within reach.\nTHIS DEVICE\nNot connected\nJoin with an invite to get started.\nJoin with an invite\nAdvanced: set up manually\nPrivacy and support\n";
 private static final String[] NETWORK_DETAILS={"server","network","authkey","name","exitnode",MnetVpnService.JOINED_KEY,"needs_invite"};
 private Button leaveButton(){return activity.findViewById(R.id.leave_network_button);}
 // The page as it opens on a device that has joined a network and is not connected.
 private void joinedTo(String network){
  activity.getSharedPreferences("mnet",0).edit().putString("server","https://control.example.com").putString("network",network).putString("authkey","fixture-saved-key")
   .putString("name","maisys-phone").putString("exitnode","").putBoolean(MnetVpnService.JOINED_KEY,true).putBoolean("needs_invite",true)
   .putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,true).putBoolean("notifications_asked",true).commit();
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
 }
 private void membershipIntact(String network){
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  assertEquals("https://control.example.com",prefs.getString("server",null));assertEquals(network,prefs.getString("network",null));assertEquals("fixture-saved-key",prefs.getString("authkey",null));
  assertEquals("maisys-phone",prefs.getString("name",null));assertTrue(prefs.getBoolean(MnetVpnService.JOINED_KEY,false));assertTrue(prefs.getBoolean("needs_invite",false));
 }
 // Opens the details and taps Leave this network. Returns the dialog that answers.
 private android.app.AlertDialog tapLeave()throws Exception{
  assertTrue("a joined device has no way to its details",visible((android.view.View)field("detailsAction")));
  if(!visible((android.view.View)field("detailsCard")))openDetails();
  assertTrue("Leave this network is not offered",visible(leaveButton()));
  android.app.AlertDialog before=latestDialog();leaveButton().performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog answer=latestDialog();assertNotSame("the tap was not answered",before,answer);assertTrue(answer.isShowing());return answer;
 }
 private void leaveEnds()throws Exception{
  long end=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
  while(LeaveNetwork.leaving()&&System.nanoTime()<end){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(2);}
  assertFalse("leaving never ended",LeaveNetwork.leaving());Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
 }
 // The engine's leave, as the page's helper reaches it. Counts the calls and says where they ran.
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
 private void click(android.app.AlertDialog dialog,int which){dialog.getButton(which).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();}
 @Test public void leaveIsOfferedInTheDetailsOfADeviceThatHasJoined()throws Exception{
  assertFalse("offered with details typed but nothing joined",visible(leaveButton()));
  status("down",false);openDetails();assertTrue(visible((android.view.View)field("detailsCard")));
  assertFalse("offered on a device that has joined nothing",visible(leaveButton()));
  joinedTo("home");
  // Not connected, and no status yet: the details, and the way out, can still be reached.
  assertTrue(visible((android.view.View)field("detailsAction")));assertEquals("View connection details",((Button)field("detailsAction")).getText().toString());
  assertFalse("shown before the details were asked for",visible(leaveButton()));
  openDetails();
  assertTrue(visible(leaveButton()));assertEquals("Leave this network",leaveButton().getText().toString());assertTrue(leaveButton().isEnabled());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());membershipIntact("home");
 }
 @Test public void leaveAsksOnceAndCancelChangesNothing()throws Exception{
  engine();joinedTo("home");
  android.app.AlertDialog asked=tapLeave();
  assertEquals("Leave home?",Shadows.shadowOf(asked).getTitle().toString());
  assertEquals("This phone will stop being part of it. To come back you will need a new invite.",Shadows.shadowOf(asked).getMessage().toString());
  assertEquals("Leave",label(asked,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("Cancel",label(asked,android.app.AlertDialog.BUTTON_NEGATIVE));assertEquals("",label(asked,android.app.AlertDialog.BUTTON_NEUTRAL));
  assertPlain("leave question",Shadows.shadowOf(asked).getTitle()+" "+Shadows.shadowOf(asked).getMessage());
  assertFalse("leaving began before the answer",LeaveNetwork.leaving());
  click(asked,android.app.AlertDialog.BUTTON_NEGATIVE);
  assertFalse(asked.isShowing());assertFalse(LeaveNetwork.leaving());assertEquals(0,leaveCalls.get());membershipIntact("home");
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertEquals("Connect",((Button)activity.findViewById(R.id.connect_button)).getText().toString());
  // The question is shown again after a rotation. It is never answered for the person.
  android.app.AlertDialog again=tapLeave();recreate();
  android.app.AlertDialog restored=latestDialog();assertNotSame(again,restored);assertTrue(restored.isShowing());assertFalse(again.isShowing());
  assertEquals("Leave home?",Shadows.shadowOf(restored).getTitle().toString());
  assertFalse(LeaveNetwork.leaving());assertEquals(0,leaveCalls.get());membershipIntact("home");
  restored.cancel();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  recreate();assertSame("a question the person closed came back",restored,latestDialog());
  assertEquals(0,leaveCalls.get());membershipIntact("home");assertTrue(MnetVpnService.events.isEmpty());
 }
 @Test public void leavingStopsTheConnectionRemovesTheMembershipAndShowsTheFirstPage()throws Exception{
  engine();joinedTo("home");
  MnetVpnService.alive=true;MnetVpnService.lastStatus="{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":["+LAPTOP+"]}";
  connectedWith(LAPTOP);
  // What is about this phone and Mnet, not about the network, is kept.
  activity.getSharedPreferences("mnet",0).edit().putInt(MnetVpnService.RUN_MARK_KEY,7).putBoolean(MnetVpnService.INTERRUPTED_KEY,true).commit();
  leaveHeld=new java.util.concurrent.CountDownLatch(1);
  click(tapLeave(),android.app.AlertDialog.BUTTON_POSITIVE);
  assertTrue(LeaveNetwork.leaving());
  assertEquals("Leaving...",text("connectionTitle"));assertEquals("Removing this phone from home. This can take a few seconds.",text("connectionHint"));
  Button main=activity.findViewById(R.id.connect_button);assertFalse("the connection can be changed while leaving",main.isEnabled());assertFalse(leaveButton().isEnabled());
  Intent stop=Shadows.shadowOf(activity).getNextStartedService();assertNotNull("the connection was not stopped",stop);
  assertEquals("disconnect",stop.getAction());assertEquals(MnetVpnService.class.getName(),stop.getComponent().getClassName());
  membershipIntact("home");
  leaveHeld.countDown();leaveEnds();
  // The engine is asked to leave only after the connection has really stopped, and never on the main thread.
  assertEquals(java.util.Arrays.asList("await-stopped","leave"),MnetVpnService.events);assertEquals(1,leaveCalls.get());
  android.content.SharedPreferences prefs=activity.getSharedPreferences("mnet",0);
  for(String gone:NETWORK_DETAILS)assertFalse(gone+" was kept",prefs.contains(gone));
  assertTrue(prefs.getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));assertTrue(prefs.getBoolean("notifications_asked",false));
  assertEquals(7,prefs.getInt(MnetVpnService.RUN_MARK_KEY,0));assertTrue(prefs.getBoolean(MnetVpnService.INTERRUPTED_KEY,false));
  assertNull("the last status of the network that was left is still cached",MnetVpnService.lastStatus);
  assertEquals(FIRST_PAGE,pageWords());
  assertTrue(main.isEnabled());assertEquals("",((EditText)activity.findViewById(R.id.network_name)).getText().toString());assertEquals("",((EditText)activity.findViewById(R.id.auth_key)).getText().toString());
  assertFalse(everyViewText(),everyViewText().contains("office-laptop"));assertFalse(everyViewText().contains("100.64.0.2"));
  assertNull("something else was started",Shadows.shadowOf(activity).getNextStartedService());
  // The way back in is an invite, as on a phone that never joined.
  main.performClick();assertEquals(android.view.View.VISIBLE,((android.view.View)field("invitePanel")).getVisibility());
  acceptDisclosure();vpnAlreadyPermitted();inviteField().setText(LINK);
  activity.findViewById(R.id.invite_continue_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals("Join home?",Shadows.shadowOf(latestDialog()).getTitle().toString());
  // And the app opens on the first page from now on.
  latestDialog().dismiss();prefs.edit().remove(MnetVpnService.RUN_MARK_KEY).remove(MnetVpnService.INTERRUPTED_KEY).commit();
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();
  assertEquals(FIRST_PAGE,pageWords());
 }
 @Test public void leavingADeviceThatIsNotConnectedStartsNoService()throws Exception{
  engine();joinedTo("home");
  click(tapLeave(),android.app.AlertDialog.BUTTON_POSITIVE);leaveEnds();
  assertNull("a stopped service was started to be stopped",Shadows.shadowOf(activity).getNextStartedService());
  assertEquals(java.util.Arrays.asList("await-stopped","leave"),MnetVpnService.events);
  assertEquals(FIRST_PAGE,pageWords());
 }
 @Test public void nothingElseCanBeStartedWhileLeaving()throws Exception{
  engine();joinedTo("home");leaveHeld=new java.util.concurrent.CountDownLatch(1);
  click(tapLeave(),android.app.AlertDialog.BUTTON_POSITIVE);
  android.app.AlertDialog before=latestDialog();
  // Stale taps, as a double tap or a handler already queued would deliver them.
  for(String handler:new String[]{"onLeave","startLeaving","onToggle","onManualConnect","connect"}){
   java.lang.reflect.Method m=MainActivity.class.getDeclaredMethod(handler);m.setAccessible(true);m.invoke(activity);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  }
  leaveButton().performClick();activity.findViewById(R.id.connect_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertSame("a second question opened",before,latestDialog());
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivityForResult());
  // A status from the connection that is stopping does not put Connect back.
  status("down",false);status("up",false);
  assertEquals("Leaving...",text("connectionTitle"));assertFalse(((Button)activity.findViewById(R.id.connect_button)).isEnabled());
  // An invite that arrives now is not asked about until the leave is over.
  controller.newIntent(opening(APP_LINK));Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  android.app.AlertDialog told=latestDialog();assertNotSame(before,told);
  assertEquals("Mnet is leaving home. Open the invite again when that is done.",Shadows.shadowOf(told).getMessage().toString());
  assertEquals("OK",label(told,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("",label(told,android.app.AlertDialog.BUTTON_NEGATIVE));told.dismiss();
  leaveHeld.countDown();leaveEnds();
  assertEquals("the engine was asked to leave more than once",1,leaveCalls.get());assertEquals(FIRST_PAGE,pageWords());
 }
 @Test public void aLeaveThatFailsSaysSoAndKeepsTheMembership()throws Exception{
  engine();leaveFails=true;joinedTo("home");MnetVpnService.alive=true;status("up",false);
  // The service's last word once it has stopped.
  leaveHeld=new java.util.concurrent.CountDownLatch(1);
  android.app.AlertDialog before=tapLeave();click(before,android.app.AlertDialog.BUTTON_POSITIVE);
  MnetVpnService.lastStatus="{\"status\":\"down\"}";MnetVpnService.alive=false;
  leaveHeld.countDown();leaveEnds();
  android.app.AlertDialog told=latestDialog();assertNotSame("the failure was not told",before,told);assertTrue(told.isShowing());
  assertEquals("Mnet could not finish leaving home, so this phone is still part of it. Tap Leave this network to try again.",Shadows.shadowOf(told).getMessage().toString());
  assertEquals("OK",label(told,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("",label(told,android.app.AlertDialog.BUTTON_NEGATIVE));
  String screen=everythingOnScreen(told);assertFalse("the engine's wording is on screen",screen.contains("mnet_")||screen.contains("permission denied")||screen.contains("control.example.com/"));
  membershipIntact("home");assertTrue(activity.getSharedPreferences("mnet",0).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,false));
  assertEquals("{\"status\":\"down\"}",MnetVpnService.lastStatus);
  // Told again after a rotation, and the page is the joined one: Connect, and Leave to try again.
  recreate();android.app.AlertDialog restored=latestDialog();assertNotSame(told,restored);assertTrue(restored.isShowing());
  assertEquals(Shadows.shadowOf(told).getMessage().toString(),Shadows.shadowOf(restored).getMessage().toString());
  click(restored,android.app.AlertDialog.BUTTON_POSITIVE);
  Button main=activity.findViewById(R.id.connect_button);assertEquals("Connect",main.getText().toString());assertTrue(main.isEnabled());
  assertEquals("Not connected",text("connectionTitle"));assertTrue(visible(activity.findViewById(R.id.host_session_button)));
  leaveFails=false;
  click(tapLeave(),android.app.AlertDialog.BUTTON_POSITIVE);leaveEnds();
  assertEquals(2,leaveCalls.get());assertEquals(FIRST_PAGE,pageWords());
 }
 @Test public void anAlwaysOnConnectionMustBeTurnedOffInAndroidSettingsBeforeLeaving()throws Exception{
  engine();joinedTo("home");MnetVpnService.alive=true;MnetVpnService.lastAlwaysOn=true;status("up",true);
  android.app.AlertDialog told=tapLeave();
  assertEquals("Android Settings controls this always-on connection. Turn off Always-on VPN for Mnet in Android Settings, then tap Leave this network again.",Shadows.shadowOf(told).getMessage().toString());
  assertEquals("OK",label(told,android.app.AlertDialog.BUTTON_POSITIVE));assertEquals("",label(told,android.app.AlertDialog.BUTTON_NEGATIVE));
  click(told,android.app.AlertDialog.BUTTON_POSITIVE);
  assertFalse(LeaveNetwork.leaving());assertEquals(0,leaveCalls.get());assertTrue(MnetVpnService.events.isEmpty());membershipIntact("home");
  assertNull("a disconnect was sent that Android would ignore",Shadows.shadowOf(activity).getNextStartedService());
  assertEquals("Connected",text("connectionTitle"));
  // Turned off in Settings: leaving asks as usual.
  MnetVpnService.lastAlwaysOn=false;status("up",false);
  android.app.AlertDialog asked=tapLeave();assertEquals("Leave home?",Shadows.shadowOf(asked).getTitle().toString());
  // A connection that does not stop, whatever keeps it, is never left behind half removed.
  MnetVpnService.stops=false;MnetVpnService.lastStatus="{\"status\":\"up\"}";
  click(asked,android.app.AlertDialog.BUTTON_POSITIVE);leaveEnds();
  android.app.AlertDialog stuck=latestDialog();assertNotSame(asked,stuck);
  assertEquals("Mnet could not stop the connection, so this phone has not left home. If Always-on VPN is on for Mnet in Android Settings, turn it off, then tap Leave this network again.",Shadows.shadowOf(stuck).getMessage().toString());
  assertEquals("the identity was removed under a running connection",0,leaveCalls.get());membershipIntact("home");
  click(stuck,android.app.AlertDialog.BUTTON_POSITIVE);
  assertEquals("Connected",text("connectionTitle"));assertEquals("Disconnect",((Button)activity.findViewById(R.id.connect_button)).getText().toString());assertTrue(activity.findViewById(R.id.connect_button).isEnabled());
 }
 @Test public void leavingGoesOnWhileThePageIsRecreatedOrAway()throws Exception{
  engine();joinedTo("home");leaveHeld=new java.util.concurrent.CountDownLatch(1);
  click(tapLeave(),android.app.AlertDialog.BUTTON_POSITIVE);
  android.app.AlertDialog before=latestDialog();
  recreate();
  assertTrue(LeaveNetwork.leaving());assertEquals("Leaving...",text("connectionTitle"));
  assertFalse(((Button)activity.findViewById(R.id.connect_button)).isEnabled());assertFalse(leaveButton().isEnabled());
  assertSame("the question came back while leaving",before,latestDialog());
  recreate();assertEquals("Leaving...",text("connectionTitle"));
  leaveHeld.countDown();leaveEnds();
  assertEquals(1,leaveCalls.get());assertEquals(FIRST_PAGE,pageWords());
  assertEquals("details Android put back after the rotation outlived the leave","",((EditText)activity.findViewById(R.id.network_name)).getText().toString());
  // The same when it ends while the page is behind another app.
  joinedTo("work");leaveHeld=new java.util.concurrent.CountDownLatch(1);
  click(tapLeave(),android.app.AlertDialog.BUTTON_POSITIVE);
  controller.pause();leaveHeld.countDown();leaveEnds();
  for(String gone:NETWORK_DETAILS)assertFalse(gone+" was kept",activity.getSharedPreferences("mnet",0).contains(gone));
  controller.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
  assertEquals(FIRST_PAGE,pageWords());assertTrue(((Button)activity.findViewById(R.id.connect_button)).isEnabled());
 }
 // Sharing needs a network to share on. The sharing page refuses without one, so the way to it waits too.
 @Test public void sharingIsOfferedOnlyOnceThisDeviceHasJoinedANetwork()throws Exception{
  android.view.View share=activity.findViewById(R.id.host_session_button);
  assertFalse("offered with details typed but nothing joined",visible(share));
  notSetUp();assertFalse("offered on the first-run page",visible(share));
  // A first join that the server refused is not a network this device is on.
  activity.getSharedPreferences("mnet",0).edit().putString("server","https://control.example.com").putString("network","home").commit();
  statusJson("{\"status\":\"down\",\"failure\":\"key-rejected\",\"last_error\":\"join: control: fixture\"}");
  assertFalse("offered after a join that never worked",visible(share));
  // The service marks the device as joined once the engine has an identity on its network.
  activity.getSharedPreferences("mnet",0).edit().putBoolean(MnetVpnService.JOINED_KEY,true).commit();
  status("up",false);assertTrue("not offered while connected",visible(share));
  status("down",false);assertTrue("taken away by a disconnect",visible(share));
  share.performClick();
  assertEquals(HostingActivity.class.getName(),Shadows.shadowOf(activity).getNextStartedActivity().getComponent().getClassName());
  // The same after the app is opened again.
  controller.pause().stop().destroy();
  controller=Robolectric.buildActivity(MainActivity.class).create().start().resume();activity=controller.get();
  assertTrue("not offered on a joined device that was just opened",visible(activity.findViewById(R.id.host_session_button)));
 }
 // Addresses, connection paths and the engine's wording are for support. They wait behind one button.
 @Test public void connectionDetailsStayClosedUntilAskedFor()throws Exception{
  android.view.View details=(android.view.View)field("detailsCard");
  assertFalse(visible(details));
  saved("https://fixture.invalid","fixture-network","fixture-saved-key");
  connectedWith(LAPTOP,TABLET);
  assertFalse("details opened by themselves",visible(details));
  String words=pageWords();
  assertEquals("Mnet\nYour devices. Within reach.\nTHIS DEVICE\nConnected\nThis device is on your private network.\nDisconnect\nView connection details\n"
   +"Devices on your network\noffice-laptop\nOnline\nView screen\ntablet\nOnline\nView screen\nEnter an address instead\n"
   +"Share this screen\nAdvanced: set up manually\nPrivacy and support\n",words);
  openDetails();
  assertTrue(visible(details));assertTrue(((TextView)field("detailsHeading")).hasFocus());
  assertTrue(pageWords(),pageWords().contains("This device's Mnet address: 100.64.0.2"));assertTrue(pageWords().contains("tablet, 100.64.0.8, relayed connection"));
  // The next status, a second later, leaves what was opened open.
  connectedWith(LAPTOP,TABLET);assertTrue(visible(details));
  Button hide=null;for(android.view.View v:all(details))if(v instanceof Button&&"Hide details".contentEquals(((Button)v).getText()))hide=(Button)v;
  assertNotNull("opened details cannot be put away",hide);assertTrue(visible(hide));
  hide.performClick();
  assertFalse(visible(details));assertEquals(words,pageWords());
  connectedWith(LAPTOP,TABLET);assertFalse("closed details came back by themselves",visible(details));
  assertNull(Shadows.shadowOf(activity).getNextStartedService());assertNull(Shadows.shadowOf(activity).getNextStartedActivity());
 }
 @Test public void openConnectionDetailsSurviveRecreation()throws Exception{
  MnetVpnService.lastStatus="{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":["+LAPTOP+"]}";
  try{
   connectedWith(LAPTOP);recreate();
   assertFalse("details that were closed opened on rotation",visible((android.view.View)field("detailsCard")));
   openDetails();recreate();
   assertTrue("details in use closed on rotation",visible((android.view.View)field("detailsCard")));
   assertTrue(pageWords(),pageWords().contains("This device's Mnet address: 100.64.0.2"));
  }finally{MnetVpnService.lastStatus=null;}
 }
 // The way to approve this device is named by the button that leads to it.
 @Test public void approvalNeededPointsAtTheButtonThatShowsHow()throws Exception{
  statusJson("{\"status\":\"waiting-approval\",\"approval_url\":\"https://example.invalid/device/fixture\"}");
  assertEquals("Tap View approval details to approve this device.",text("connectionHint"));
  assertEquals("View approval details",((Button)field("detailsAction")).getText().toString());assertTrue(visible((android.view.View)field("detailsAction")));
  assertFalse(pageWords(),pageWords().contains("example.invalid"));
  openDetails();assertTrue(pageWords(),pageWords().contains("Approve this device:\nhttps://example.invalid/device/fixture"));
 }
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
  // This device has joined before, so every failure leaves Connect in place.
  activity.getSharedPreferences("mnet",0).edit().putBoolean(MnetVpnService.JOINED_KEY,true).commit();
  String[][] cases={{"server-unreachable","could not reach"},{"timeout","too long"},{"device-refused","refused this device"},
   {"key-rejected","invite or key was not accepted"},{"network-not-found","network with that name"},{"approval-denied","declined or removed"},
   {"server-busy","busy"},{"server-error","had a problem"},{"request-rejected","device name"},{"other","could not connect"},{"a-code-from-a-newer-engine","could not connect"}};
  for(String[] c:cases){
   statusJson("{\"status\":\"down\",\"failure\":\""+c[0]+"\",\"last_error\":\"join: control: fixture engine wording\"}");
   assertEquals("Not connected",text("connectionTitle"));
   assertTrue(c[0]+" is explained as: "+text("connectionHint"),text("connectionHint").contains(c[1]));
   assertTrue("no next step for "+c[0],text("connectionHint").contains(c[0].equals("key-rejected")?"new invite link":"Connect"));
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
  // This device has joined before, so every failure leaves Connect in place.
  activity.getSharedPreferences("mnet",0).edit().putBoolean(MnetVpnService.JOINED_KEY,true).commit();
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
  assertPlain("privacy notice",Shadows.shadowOf(latestDialog()).getMessage().toString());
  // What the notice says is saved on the phone is what Leave this network removes.
  assertTrue(Shadows.shadowOf(latestDialog()).getMessage().toString().contains("Mnet saves this device's network membership and identity on this phone."));latestDialog().dismiss();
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
