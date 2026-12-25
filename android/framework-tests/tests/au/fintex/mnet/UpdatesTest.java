package au.fintex.mnet;

import static org.junit.Assert.*;

import android.content.*;
import android.content.pm.*;
import android.view.View;
import android.widget.*;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;

/** The update a phone without an app store is offered: when, how it is installed, and what is said when it fails. */
@RunWith(RobolectricTestRunner.class)

public class UpdatesTest {
 private static final String NEWER="{\"build\":2000000,\"version\":\"9.1.0\",\"url\":\"https://control.example/app/mnet-9.1.0.apk\",\"notes\":\"Clearer pictures.\",\"size\":3,\"sha256\":\"00\"}";
 private Context c;private LinearLayout into;private android.app.Activity page;private int redraws;
 private static void idle(){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();}
 @Before public void phone(){
  c=RuntimeEnvironment.getApplication();mobile.Mobile.reset();Updates.resetForTests();Updates.worker=Runnable::run;declare(true);
  c.getSharedPreferences("mnet",0).edit().clear().commit();
  page=Robolectric.buildActivity(android.app.Activity.class).create().start().resume().get();into=new LinearLayout(page);
 }
 @After public void reset(){mobile.Mobile.reset();Updates.resetForTests();c.getSharedPreferences("mnet",0).edit().clear().commit();}
 private void declare(boolean may){
  PackageInfo i=Shadows.shadowOf(c.getPackageManager()).getInternalMutablePackageInfo(c.getPackageName());
  i.requestedPermissions=may?new String[]{Updates.INSTALL}:new String[]{"android.permission.INTERNET"};i.versionCode=22;
 }
 private void draw(){redraws++;into.removeAllViews();Updates.card(page,into,this::draw);}
 private View card(){into.removeAllViews();Updates.card(page,into,this::draw);return into.findViewWithTag("notice-update");}
 private static boolean says(View v,String text){
  if(v instanceof TextView&&((TextView)v).getText().toString().contains(text))return true;
  if(v instanceof android.view.ViewGroup)for(int n=0;n<((android.view.ViewGroup)v).getChildCount();n++)if(says(((android.view.ViewGroup)v).getChildAt(n),text))return true;
  return false;
 }
 private static View find(View v,String label){
  if(v instanceof Button&&label.contentEquals(((Button)v).getText())||label.contentEquals(String.valueOf(v.getContentDescription())))return v;
  if(v instanceof android.view.ViewGroup)for(int n=0;n<((android.view.ViewGroup)v).getChildCount();n++){View f=find(((android.view.ViewGroup)v).getChildAt(n),label);if(f!=null)return f;}
  return null;
 }
 private void found(){mobile.Mobile.update=NEWER;Updates.check(c,true,this::draw);idle();}

 @Test public void aNewerVersionIsOfferedOnceAskedAndNotAskedAgainForHours(){
  assertNull(card());
  mobile.Mobile.update=NEWER;Updates.check(c,false,this::draw);idle();
  View card=card();assertNotNull(card);assertTrue(says(card,"Mnet 9.1.0 is ready"));assertTrue(says(card,"Clearer pictures."));
  assertEquals("[update "+MultiesClient.control(c)+" android 22]",mobile.Mobile.calls.toString());
  Updates.check(c,false,this::draw);idle();assertEquals(1,mobile.Mobile.calls.size());
  Updates.check(c,true,this::draw);idle();assertEquals(2,mobile.Mobile.calls.size());
 }
 @Test public void closingTheCardLastsForThatVersion(){
  found();find(card(),"Dismiss: Mnet 9.1.0 is ready").performClick();assertNull(card());
  assertEquals("Version 9.1.0 is ready",Updates.settingsText(c));
  mobile.Mobile.update=NEWER.replace("2000000","2000001");Updates.check(c,true,this::draw);idle();assertNotNull(card());
 }
 @Test public void aCopyFromGooglePlayOffersNothing()throws Exception{
  found();assertNotNull(card());
  declare(false);assertFalse(Updates.here(c));assertNull(card());
  declare(true);c.getPackageManager().setInstallerPackageName(c.getPackageName(),"com.android.vending");
  mobile.Mobile.calls.clear();Updates.check(c,true,this::draw);assertTrue(mobile.Mobile.calls.isEmpty());
 }
 @Test public void theInstalledVersionIsNeverOffered(){
  mobile.Mobile.update=NEWER.replace("2000000","22");Updates.check(c,true,this::draw);idle();assertNull(card());
  assertEquals("You have the newest version",Updates.settingsText(c));
 }
 @Test public void updateDownloadsAndHandsTheFileToAndroid(){
  found();find(card(),"Update").performClick();idle();
  assertTrue(mobile.Mobile.calls.toString(),mobile.Mobile.calls.get(1).startsWith("download {"));
  assertEquals(1,c.getPackageManager().getPackageInstaller().getMySessions().size());
  assertFalse(new java.io.File(c.getCacheDir(),"update.apk").exists());
  assertTrue(says(card(),"Installing"));assertNull("no second start",find(card(),"Update"));
 }
 @Test public void aFailedDownloadSaysSoAndCanBeTriedAgain(){
  found();mobile.Mobile.downloadError="the update could not be downloaded";find(card(),"Update").performClick();idle();
  assertTrue(says(card(),"The download did not finish"));
  mobile.Mobile.downloadError=null;find(card(),"Try again").performClick();idle();
  assertEquals(1,c.getPackageManager().getPackageInstaller().getMySessions().size());
 }
 @Test public void androidsQuestionIsShownAndARefusalLeavesTheOffer(){
  found();find(card(),"Update").performClick();idle();redraws=0;Updates.watch(this::draw);
  new Updates.InstallReceiver().onReceive(c,new Intent().putExtra(PackageInstaller.EXTRA_STATUS,PackageInstaller.STATUS_PENDING_USER_ACTION).putExtra(Intent.EXTRA_INTENT,new Intent("ask.the.person")));
  assertEquals("ask.the.person",Shadows.shadowOf(RuntimeEnvironment.getApplication()).getNextStartedActivity().getAction());
  new Updates.InstallReceiver().onReceive(c,new Intent().putExtra(PackageInstaller.EXTRA_STATUS,PackageInstaller.STATUS_FAILURE_ABORTED));
  assertNotNull(find(card(),"Update"));
  new Updates.InstallReceiver().onReceive(c,new Intent().putExtra(PackageInstaller.EXTRA_STATUS,PackageInstaller.STATUS_FAILURE_CONFLICT));
  assertEquals("the page in front is drawn again",2,redraws);
  assertTrue(says(card(),"Android could not install the update."));
 }
 @Test public void onlyACheckThePersonAskedForSaysItFailed(){
  mobile.Mobile.updateError="the update could not be checked";
  Updates.check(c,false,this::draw);idle();assertEquals("You have the newest version",Updates.settingsText(c));
  Updates.check(c,true,this::draw);idle();assertTrue(Updates.settingsText(c).startsWith("Mnet could not check"));
 }
}
