package au.fintex.mnet;
import android.content.Intent;
import android.widget.*;
import org.robolectric.*;
import static org.junit.Assert.*;

// Helpers the page tests share. Not a test.
final class Pages {
 private Pages(){}
 static void idle(){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();}
 static Object field(Object o,String name)throws Exception{
  for(Class<?> c=o.getClass();c!=null;c=c.getSuperclass()){
   try{java.lang.reflect.Field f=c.getDeclaredField(name);f.setAccessible(true);return f.get(o);}catch(NoSuchFieldException next){}
  }
  throw new NoSuchFieldException(name);
 }
 static android.app.AlertDialog latestDialog(){return org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();}
 static String label(android.app.AlertDialog dialog,int which){
  Button b=dialog.getButton(which);return b==null||b.getVisibility()!=android.view.View.VISIBLE?"":b.getText().toString();
 }
 static void click(android.app.AlertDialog dialog,int which){dialog.getButton(which).performClick();idle();}
 static String title(android.app.AlertDialog d){CharSequence t=Shadows.shadowOf(d).getTitle();return t==null?"":t.toString();}
 static String message(android.app.AlertDialog d){CharSequence t=Shadows.shadowOf(d).getMessage();return t==null?"":t.toString();}
 static java.util.List<android.view.View> all(android.view.View root){
  java.util.List<android.view.View> out=new java.util.ArrayList<>();out.add(root);
  if(root instanceof android.view.ViewGroup){android.view.ViewGroup g=(android.view.ViewGroup)root;for(int i=0;i<g.getChildCount();i++)out.addAll(all(g.getChildAt(i)));}
  return out;
 }
 // Visible all the way up. These pages are not attached to a window, so isShown() is always false.
 static boolean visible(android.view.View view){
  for(Object v=view;v instanceof android.view.View;v=((android.view.View)v).getParent())if(((android.view.View)v).getVisibility()!=android.view.View.VISIBLE)return false;
  return true;
 }
 static void collectShownText(android.view.View view,StringBuilder out){
  if(view.getVisibility()!=android.view.View.VISIBLE)return;
  if(view instanceof TextView)out.append(((TextView)view).getText()).append('\n');
  if(view instanceof android.view.ViewGroup){android.view.ViewGroup group=(android.view.ViewGroup)view;for(int i=0;i<group.getChildCount();i++)collectShownText(group.getChildAt(i),out);}
 }
 static String shownText(android.app.Activity a){StringBuilder out=new StringBuilder();collectShownText(a.findViewById(android.R.id.content),out);return out.toString();}
 static void collectText(android.view.View view,StringBuilder out){
  if(view instanceof TextView){TextView t=(TextView)view;out.append(t.getText()).append('\n');if(t.getError()!=null)out.append(t.getError()).append('\n');}
  if(view.getContentDescription()!=null)out.append(view.getContentDescription()).append('\n');
  if(view instanceof android.view.ViewGroup){android.view.ViewGroup group=(android.view.ViewGroup)view;for(int i=0;i<group.getChildCount();i++)collectText(group.getChildAt(i),out);}
 }
 // What a sighted person or a screen reader meets: shown text, and what a shown field holds unless the field hides it.
 static void onScreen(android.view.View view,StringBuilder out){
  if(view.getVisibility()!=android.view.View.VISIBLE)return;
  if(view.getContentDescription()!=null)out.append(view.getContentDescription()).append('\n');
  if(view instanceof EditText){
   EditText e=(EditText)view;if(e.getError()!=null)out.append(e.getError()).append('\n');
   if(!(e.getTransformationMethod() instanceof android.text.method.PasswordTransformationMethod))out.append(e.getText()).append('\n');
  }else if(view instanceof TextView)out.append(((TextView)view).getText()).append('\n');
  if(view instanceof android.view.ViewGroup){android.view.ViewGroup group=(android.view.ViewGroup)view;for(int i=0;i<group.getChildCount();i++)onScreen(group.getChildAt(i),out);}
 }
 static String everythingOnScreen(android.app.Activity a,android.app.AlertDialog dialog){
  StringBuilder all=new StringBuilder();onScreen(a.findViewById(android.R.id.content),all);
  if(dialog!=null){all.append(title(dialog)).append('\n').append(message(dialog)).append('\n');onScreen(dialog.getWindow().getDecorView(),all);}
  return all.toString();
 }
 static EditText findInput(android.view.View v){
  if(v instanceof EditText)return (EditText)v;
  if(v instanceof android.view.ViewGroup){android.view.ViewGroup g=(android.view.ViewGroup)v;for(int i=0;i<g.getChildCount();i++){EditText input=findInput(g.getChildAt(i));if(input!=null)return input;}}
  return null;
 }
 // Every text a saved instance state holds, however deep: what Android writes to disk when it ends the app.
 static void savedText(Object value,StringBuilder out,java.util.Set<Object> seen,int depth)throws Exception{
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
 static String savedState(org.robolectric.android.controller.ActivityController<?> controller)throws Exception{
  android.os.Bundle out=new android.os.Bundle();controller.saveInstanceState(out);
  StringBuilder all=new StringBuilder();savedText(out,all,java.util.Collections.newSetFromMap(new java.util.IdentityHashMap<>()),0);return all.toString();
 }
 // Words of the engine and its protocol. A person reading the page did not learn them.
 static final java.util.regex.Pattern JARGON=java.util.regex.Pattern.compile("(?i)\\b(mesh|nodes?|daemon|enroll\\w*|peers?)\\b");
 // The plan's rule for main screens: no network words. They may appear under Advanced and Details only.
 static final java.util.regex.Pattern NETWORK_WORDS=java.util.regex.Pattern.compile("(?i)\\b(servers?|keys?|relay\\w*|peers?|address\\w*)\\b");
 static void assertPlain(String where,String text){assertNone(JARGON,where,text);}
 static void assertNone(java.util.regex.Pattern words,String where,String text){
  java.util.regex.Matcher m=words.matcher(text);
  if(m.find())fail(where+" says \""+m.group()+"\": "+text.substring(Math.max(0,m.start()-60),Math.min(text.length(),m.end()+60)));
 }
 static Intent opening(String link){return new Intent(Intent.ACTION_VIEW,android.net.Uri.parse(link));}
 // No button on the page reads Connect or Disconnect: Mnet connects by itself.
 static void noConnectButton(android.app.Activity a){
  for(android.view.View v:all(a.findViewById(android.R.id.content)))if(v instanceof Button&&visible(v)){
   String t=((Button)v).getText().toString();
   assertFalse("a "+t+" button is on the page",t.equals("Connect")||t.equals("Disconnect")||t.equals("Join with an invite"));
  }
 }
 static void prepareFakes(){
  MultiesClient.worker=Runnable::run;SharingStore.worker=Runnable::run;SharingStore.forget();UserCheck.fake=null;UserCheck.fakeSecure=true;Verified.forget();
  mobile.Mobile.reset();
  Connection.forced=true;
 }
 static void resetFakes(){
  mobile.Mobile.reset();Connection.forced=null;SharingStore.forget();UserCheck.fake=null;UserCheck.fakeSecure=true;Verified.forget();
  mobile.Mobile.factory=mobile.Node::new;MnetVpnService.alive=false;MnetVpnService.stops=true;MnetVpnService.events.clear();MnetVpnService.lastStatus=null;MnetVpnService.lastAlwaysOn=false;MnetVpnService.node=null;
  org.robolectric.shadows.ShadowVpnService.setPrepareResult(new Intent());
  LeaveNetwork.listen(null);PendingJoin.take();
 }
}
