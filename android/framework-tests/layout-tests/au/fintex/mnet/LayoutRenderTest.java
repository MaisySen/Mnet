package au.fintex.mnet;

import android.app.Activity;
import android.content.BroadcastReceiver;
import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.ScrollView;
import android.widget.TextView;
import java.io.File;
import java.io.FileOutputStream;
import java.lang.reflect.Field;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.*;
import static org.junit.Assert.*;

/** Actual production Views and compiled resources. Transport and OS are simulated. */
@RunWith(RobolectricTestRunner.class)
@Config(sdk=33, qualifiers="w390dp-h844dp-mdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
public class LayoutRenderTest {
    private static Object field(Object o,String name)throws Exception {
        Field f=o.getClass().getDeclaredField(name);f.setAccessible(true);return f.get(o);
    }
    private static View root(Activity a) {
        return ((ViewGroup)a.findViewById(android.R.id.content)).getChildAt(0);
    }
    private static void layout(Activity a, int width, int height) {
        View v=root(a);
        v.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(height,View.MeasureSpec.EXACTLY));
        v.layout(0,0,width,height);
        Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
    }
    // The page's scrolling part: the shell's ScrollView child, whatever is fixed above or below it.
    static ScrollView scroll(Activity a){
        ViewGroup shell=(ViewGroup)root(a);
        for(int i=0;i<shell.getChildCount();i++)if(shell.getChildAt(i) instanceof ScrollView)return (ScrollView)shell.getChildAt(i);
        throw new AssertionError("no scrolling page");
    }
    private static void capture(Activity a,String name,int width,int height)throws Exception {
        layout(a,width,height);
        Bitmap bitmap=Bitmap.createBitmap(width,height,Bitmap.Config.ARGB_8888);
        Canvas canvas = new Canvas(bitmap);
        canvas.drawColor(AppUi.CANVAS);
        ViewGroup shell=(ViewGroup)root(a);
        if(shell.getBackground()!=null){shell.getBackground().setBounds(0,0,width,height);shell.getBackground().draw(canvas);}
        // Each part of the shell where it is: a banner above, the page, the buttons at the foot.
        for(int i=0;i<shell.getChildCount();i++){
            View part=shell.getChildAt(i);
            if(part.getVisibility()!=View.VISIBLE)continue;
            canvas.save();
            canvas.translate(part.getLeft(),part.getTop());
            if(part instanceof ScrollView){
                ScrollView scroll=(ScrollView)part;
                canvas.clipRect(0,0,scroll.getWidth(),scroll.getHeight());
                canvas.translate(0,-scroll.getScrollY());
                scroll.getChildAt(0).draw(canvas);
            }else part.draw(canvas);
            canvas.restore();
        }
        File file=new File(System.getProperty("mnet.layout.output"),name+".png");
        try(FileOutputStream out=new FileOutputStream(file)){assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG,100,out));}
        bitmap.recycle();
    }
    private static void status(MainActivity a,String json,boolean always)throws Exception {
        ((BroadcastReceiver)field(a,"statusReceiver")).onReceive(a,new Intent(MnetVpnService.ACTION_STATUS)
                .putExtra(MnetVpnService.EXTRA_STATUS,json).putExtra(MnetVpnService.EXTRA_ALWAYS_ON,always));
    }
    private static void fakes(float fontScale){
        android.content.res.Configuration config=RuntimeEnvironment.getApplication().getResources().getConfiguration();
        config.fontScale=fontScale;
        RuntimeEnvironment.getApplication().getResources().updateConfiguration(config,null);
        MultiesClient.worker=Runnable::run;mobile.Mobile.reset();Connection.forced=true;
        org.robolectric.shadows.ShadowVpnService.setPrepareResult(new Intent());
    }
    private static void join(boolean disclosure){
        RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().putString("server","https://control.example.com").putString("network","net_fixture")
            .putString("name","fixture-phone").putBoolean(MultiesClient.MULTIES_KEY,true).putString(MultiesClient.WORKSPACE_KEY,"Fintex")
            .putString(MultiesClient.LABEL_KEY,"Priya's Galaxy S23").putBoolean(MnetVpnService.JOINED_KEY,true)
            .putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY,disclosure).commit();
    }
    private static final String TEAM="{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"workspace_name\":\"Fintex\",\"self\":{\"owner_id\":\"u-me\"},\"peers\":["
        +"{\"name\":\"priyas-laptop\",\"device_name\":\"Priya's laptop\",\"owner_id\":\"u-me\",\"owner_name\":\"Priya\",\"ipv4\":\"100.64.0.3\",\"online\":true,\"platform\":\"windows\",\"device_id\":\"e1\",\"your_access\":\"control\",\"always_for_me\":\"control\"},"
        +"{\"name\":\"sams-macbook\",\"device_name\":\"Sam's MacBook\",\"owner_id\":\"u-sam\",\"owner_name\":\"Sam\",\"ipv4\":\"100.64.0.4\",\"online\":true,\"platform\":\"macos\",\"device_id\":\"e2\",\"your_access\":\"view\"},"
        +"{\"name\":\"sams-phone\",\"device_name\":\"Sam's phone\",\"owner_id\":\"u-sam\",\"owner_name\":\"Sam\",\"ipv4\":\"100.64.0.5\",\"online\":false,\"platform\":\"android\",\"device_id\":\"e3\",\"your_access\":\"control\",\"last_seen_ms\":"+(System.currentTimeMillis()-7_200_000L)+"},"
        +"{\"name\":\"a-device-with-quite-a-long-name-on-this-network\",\"device_name\":\"A reception desk computer with quite a long name\",\"owner_id\":\"u-ali\",\"owner_name\":\"Alexandra Featherstonehaugh\",\"ipv4\":\"100.64.0.6\",\"online\":true,\"relay\":true,\"device_id\":\"e4\",\"your_access\":\"see\"}],"
        +"\"seen\":[{\"device_id\":\"e5\",\"device_name\":\"Meeting room PC\",\"owner_id\":\"u-maya\",\"owner_name\":\"Maya\",\"platform\":\"windows\",\"online\":true,\"your_access\":\"see\"}]}";
    // Welcome, the explanation, Home and each state, as a new person meets them.
    // A control in the fixed foot of the page is always within the window.
    private static void inWindow(String what,Activity a,View v,int height){
        android.graphics.Rect rect=new android.graphics.Rect();v.getDrawingRect(rect);((ViewGroup)root(a)).offsetDescendantRectToMyCoords(v,rect);
        assertTrue(what+" is outside the window",rect.top>=0&&rect.bottom<=height);
    }
    private static View firstTagged(View v,String tag){
        if(tag.equals(v.getTag()))return v;
        if(v instanceof ViewGroup){ViewGroup g=(ViewGroup)v;for(int i=0;i<g.getChildCount();i++){View f=firstTagged(g.getChildAt(i),tag);if(f!=null)return f;}}
        return null;
    }
    // Welcome, the explanation, Home and each state, as a new person meets them.
    private void home(String prefix,int width,int height,float fontScale)throws Exception {
        fakes(fontScale);
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get();capture(a,prefix+"-welcome",width,height);
            Button go=a.findViewById(R.id.continue_multies_button);
            inWindow("Continue with Multies",a,go,height);
            go.setFocusableInTouchMode(true);assertTrue(go.requestFocus());capture(a,prefix+"-welcome-keyboard-focus",width,height);go.clearFocus();
            assertWhole(prefix+" welcome actions",(View)go.getParent());
            a.findViewById(R.id.have_invite_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            capture(a,prefix+"-welcome-invite",width,height);
        }
        mobile.Mobile.configError="multies-unreachable";
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get();a.findViewById(R.id.continue_multies_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            capture(a,prefix+"-welcome-cant-reach",width,height);assertWhole(prefix+" cannot reach Multies",(View)a.findViewById(R.id.welcome_note).getParent());
            inWindow("Try again",a,a.findViewById(R.id.welcome_retry_button),height);
        }
        mobile.Mobile.configError=null;mobile.Mobile.config="{\"enabled\":false,\"multies_url\":\"\"}";
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get();capture(a,prefix+"-welcome-invite-first",width,height);
        }
        mobile.Mobile.reset();
        join(false);
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get();capture(a,prefix+"-explanation",width,height);
            assertWhole(prefix+" explanation",(View)a.findViewById(R.id.explain_text).getParent());
            inWindow("Continue",a,a.findViewById(R.id.explain_continue_button),height);
            inWindow("Not now",a,a.findViewById(R.id.explain_not_now_button),height);
            a.findViewById(R.id.explain_details_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            ScrollView scroll=scroll(a);layout(a,width,height);
            scroll.scrollTo(0,scroll.getChildAt(0).getHeight());capture(a,prefix+"-explanation-details",width,height);
            a.findViewById(R.id.explain_not_now_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            scroll.scrollTo(0,0);capture(a,prefix+"-permission-needed",width,height);
        }
        join(true);org.robolectric.shadows.ShadowVpnService.setPrepareResult(null);
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get();
            status(a,"{\"status\":\"joining\"}",false);capture(a,prefix+"-connecting",width,height);
            status(a,"{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"self\":{\"owner_id\":\"u-me\"}}",false);capture(a,prefix+"-only-this-phone",width,height);
            status(a,TEAM,false);capture(a,prefix+"-team",width,height);
            View team=a.findViewById(R.id.team_devices);assertWhole(prefix+" team",team);assertWhole(prefix+" my devices",a.findViewById(R.id.my_devices));
            ScrollView scroll=scroll(a);
            scroll.scrollTo(0,scroll.getChildAt(0).getHeight());capture(a,prefix+"-team-bottom",width,height);scroll.scrollTo(0,0);
            Button share=a.findViewById(R.id.host_session_button);
            inWindow("Show my screen now",a,share,height);
            // A device's sheet over the page.
            View row=firstTagged(a.findViewById(R.id.team_devices),"device-row");assertNotNull(row);row.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            android.app.Dialog sheet=(android.app.Dialog)field(a,"sheet");captureOver(a,sheet,prefix+"-device-sheet",width,height);sheet.dismiss();
            // Someone is viewing this screen: the banner with Stop, above everything.
            var host=Robolectric.buildService(HostSessionService.class).create();
            try{
                Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(host.get(),true);
                Field viewing=HostSessionService.class.getDeclaredField("viewing");viewing.setAccessible(true);viewing.set(host.get(),"Sam");
                status(a,TEAM,false);capture(a,prefix+"-being-viewed",width,height);
                inWindow("Stop",a,a.findViewById(R.id.banner_stop_button),height);
                running.set(host.get(),false);
            }finally{host.destroy();}
            status(a,TEAM,false);
            Connection.forced=false;status(a,TEAM,false);capture(a,prefix+"-offline",width,height);Connection.forced=true;
            status(a,"{\"status\":\"down\",\"failure\":\"server-unreachable\",\"last_error\":\"fixture\"}",false);capture(a,prefix+"-try-again",width,height);
            status(a,"{\"status\":\"waiting-approval\"}",false);capture(a,prefix+"-approval",width,height);
            status(a,"{\"status\":\"up\",\"removed\":true}",false);capture(a,prefix+"-removed",width,height);
            assertWhole(prefix+" removed",(View)a.findViewById(R.id.problem_text).getParent());
            inWindow("Join again",a,a.findViewById(R.id.problem_button),height);
        }
        RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().remove(MultiesClient.REMOVED_KEY).putBoolean(MultiesClient.OFF_KEY,true).commit();
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){capture(c.get(),prefix+"-switched-off",width,height);}
        RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().remove(MultiesClient.OFF_KEY).commit();
        try(var c=Robolectric.buildActivity(SettingsActivity.class).setup()){
            SettingsActivity a=c.get();capture(a,prefix+"-settings",width,height);
            ScrollView scroll=scroll(a);
            scroll.scrollTo(0,scroll.getChildAt(0).getHeight());capture(a,prefix+"-settings-bottom",width,height);
            View signOut=a.findViewById(R.id.leave_network_button);android.graphics.Rect rect=new android.graphics.Rect();
            signOut.getDrawingRect(rect);scroll.offsetDescendantRectToMyCoords(signOut,rect);
            assertTrue("Sign out cannot be reached",rect.bottom-scroll.getScrollY()<=scroll.getHeight());
            scroll.scrollTo(0,0);
            a.findViewById(R.id.advanced_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            capture(a,prefix+"-advanced",width,height);
            a.findViewById(R.id.manual_setup_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();layout(a,width,height);
            capture(a,prefix+"-settings-manual",width,height);
            a.findViewById(R.id.technical_details_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();layout(a,width,height);
            capture(a,prefix+"-technical",width,height);
            a.onBackPressed();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            signOut.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            android.app.AlertDialog question=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
            captureOver(a,question,prefix+"-sign-out-question",width,height);
            assertEquals("Sign out",question.getButton(android.app.AlertDialog.BUTTON_POSITIVE).getText().toString());
            question.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();
        }
        RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().clear().commit();
    }
    // A window over the page: the page dimmed, and the sheet or dialog where Android puts it.
    static void captureOver(Activity a,android.app.Dialog d,String name,int width,int height)throws Exception {
        layout(a,width,height);
        Bitmap bitmap=Bitmap.createBitmap(width,height,Bitmap.Config.ARGB_8888);
        Canvas canvas=new Canvas(bitmap);canvas.drawColor(AppUi.CANVAS);
        ViewGroup shell=(ViewGroup)root(a);
        for(int i=0;i<shell.getChildCount();i++){
            View part=shell.getChildAt(i);if(part.getVisibility()!=View.VISIBLE)continue;
            canvas.save();canvas.translate(part.getLeft(),part.getTop());
            if(part instanceof ScrollView){ScrollView s=(ScrollView)part;canvas.clipRect(0,0,s.getWidth(),s.getHeight());canvas.translate(0,-s.getScrollY());s.getChildAt(0).draw(canvas);}else part.draw(canvas);
            canvas.restore();
        }
        View decor=d.getWindow().getDecorView();
        // A full-screen question covers the page: drawn edge to edge, nothing dimmed.
        if(d.getWindow().getAttributes().height==ViewGroup.LayoutParams.MATCH_PARENT){
            decor.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(height,View.MeasureSpec.EXACTLY));
            decor.layout(0,0,width,height);
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            decor.draw(canvas);
            File file=new File(System.getProperty("mnet.layout.output"),name+".png");
            try(FileOutputStream out=new FileOutputStream(file)){assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG,100,out));}
            bitmap.recycle();
            return;
        }
        canvas.drawColor(android.graphics.Color.argb(77,0,0,0));
        boolean bottom=(d.getWindow().getAttributes().gravity&android.view.Gravity.BOTTOM)==android.view.Gravity.BOTTOM;
        int w=bottom?width:width-32;
        decor.measure(View.MeasureSpec.makeMeasureSpec(w,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(height-48,View.MeasureSpec.AT_MOST));
        decor.layout(0,0,decor.getMeasuredWidth(),decor.getMeasuredHeight());
        Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
        canvas.translate((width-w)/2f,bottom?height-decor.getMeasuredHeight():(height-decor.getMeasuredHeight())/2f);
        decor.draw(canvas);
        File file=new File(System.getProperty("mnet.layout.output"),name+".png");
        try(FileOutputStream out=new FileOutputStream(file)){assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG,100,out));}
        bitmap.recycle();
    }
    // A dialog is its own window. It is drawn here over a dimmed page, at the width Android would give it.
    private static void captureDialog(android.app.AlertDialog dialog,String name,int width,int height)throws Exception {
        View decor=dialog.getWindow().getDecorView();
        int inside=width-32;
        decor.measure(View.MeasureSpec.makeMeasureSpec(inside,View.MeasureSpec.EXACTLY),View.MeasureSpec.makeMeasureSpec(height-48,View.MeasureSpec.AT_MOST));
        decor.layout(0,0,decor.getMeasuredWidth(),decor.getMeasuredHeight());
        Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
        Bitmap bitmap=Bitmap.createBitmap(width,height,Bitmap.Config.ARGB_8888);
        Canvas canvas=new Canvas(bitmap);canvas.drawColor(android.graphics.Color.rgb(110,110,114));
        canvas.translate((width-inside)/2f,(height-decor.getMeasuredHeight())/2f);
        android.graphics.Paint sheet=new android.graphics.Paint();sheet.setColor(android.graphics.Color.WHITE);
        canvas.drawRect(0,0,decor.getMeasuredWidth(),decor.getMeasuredHeight(),sheet);
        decor.draw(canvas);
        File file=new File(System.getProperty("mnet.layout.output"),name+".png");
        try(FileOutputStream out=new FileOutputStream(file)){assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG,100,out));}
        bitmap.recycle();
    }
    private static void texts(View view,java.util.List<TextView> out){
        if(view.getVisibility()!=View.VISIBLE)return;
        if(view instanceof TextView)out.add((TextView)view);
        if(view instanceof ViewGroup){ViewGroup group=(ViewGroup)view;for(int i=0;i<group.getChildCount();i++)texts(group.getChildAt(i),out);}
    }
    // Whole words on the page: nothing cut short and nothing pushed outside its card.
    private static void assertWhole(String where,View within){
        java.util.List<TextView> all=new java.util.ArrayList<>();texts(within,all);assertFalse(where+": nothing to look at",all.isEmpty());
        android.graphics.Rect bounds=new android.graphics.Rect();
        for(TextView text:all){
            android.text.Layout lines=text.getLayout();if(lines==null||text.getText().length()==0)continue;
            String name=where+": \""+text.getText()+"\"";
            for(int i=0;i<lines.getLineCount();i++)assertEquals(name+" is cut short",0,lines.getEllipsisCount(i));
            assertTrue(name+" does not fit its own height",lines.getHeight()<=text.getHeight()-text.getCompoundPaddingTop()-text.getCompoundPaddingBottom());
            text.getDrawingRect(bounds);((ViewGroup)within).offsetDescendantRectToMyCoords(text,bounds);
            assertTrue(name+" runs outside its card",bounds.left>=0&&bounds.right<=within.getWidth()&&bounds.top>=0&&bounds.bottom<=within.getHeight());
            if(text instanceof Button)assertTrue(name+" is smaller than a 48dp touch target",text.getWidth()>=48&&text.getHeight()>=48);
        }
    }
    private static final String INVITE="https://control.example.com/invite#n=home&k=mnet_AbC-123_xyzAbC-123_xyzAbC-123_x";
    // The invite way in, from Welcome's "Have an invite link?".
    private void joining(String prefix,int width,int height,float fontScale)throws Exception {
        fakes(fontScale);
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get();layout(a,width,height);
            a.findViewById(R.id.have_invite_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            capture(a,prefix+"-invite-field",width,height);
            android.widget.EditText link=a.findViewById(R.id.invite_link);Button next=a.findViewById(R.id.invite_continue_button);
            assertTrue(link.isShown());assertTrue(link.hasFocus());assertTrue(next.isShown());
            assertWhole(prefix+" invite field",(View)link.getParent().getParent());
            float hint=link.getPaint().measureText(link.getHint().toString());
            assertTrue("the hint in the invite field is cut off",hint<=link.getWidth()-link.getCompoundPaddingLeft()-link.getCompoundPaddingRight());
            link.setText("https://example.invalid/not-an-invite");next.performClick();
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            assertEquals(Invite.REFUSAL,String.valueOf(link.getError()));
            link.setText(INVITE);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            assertEquals("home on control.example.com",link.getText().toString());
            capture(a,prefix+"-invite-held",width,height);
            assertWhole(prefix+" invite field holding an invite",(View)link.getParent().getParent());
            next.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            android.app.AlertDialog question=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
            assertNotNull(question);assertTrue(question.isShowing());
            captureDialog(question,prefix+"-invite-question",width,height);
            View decor=question.getWindow().getDecorView();
            assertTrue("the question is taller than the screen",decor.getMeasuredHeight()<=height-48);
            assertEquals("Join",question.getButton(android.app.AlertDialog.BUTTON_POSITIVE).getText().toString());
            question.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            assertFalse(a.getSharedPreferences("mnet",0).contains("network"));
        }
        // The question a Multies QR code opens.
        try(var c=Robolectric.buildActivity(MainActivity.class,new Intent(Intent.ACTION_VIEW,android.net.Uri.parse("mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"))).setup()){
            android.app.AlertDialog asked=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
            assertEquals("Add",asked.getButton(android.app.AlertDialog.BUTTON_POSITIVE).getText().toString());
            captureDialog(asked,prefix+"-add-question",width,height);
            asked.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();
        }
    }
    @Test public void standardJoin()throws Exception{joining("390",390,844,1f);}
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void compactLargeTextJoin()throws Exception{joining("320-large",320,720,1.6f);}
    // While the owner is asked, the other side has not answered yet: the connection waits.
    private static java.util.concurrent.CountDownLatch waitingOwner(){
        java.util.concurrent.CountDownLatch answer=new java.util.concurrent.CountDownLatch(1);
        MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks callback,mobile.ControlCallbacks control){
            try{answer.await(5,java.util.concurrent.TimeUnit.SECONDS);}catch(InterruptedException stop){Thread.currentThread().interrupt();}
            throw new RuntimeException("session: refused: refused");
        }};
        return answer;
    }
    @Test public void viewerAsksThePersonByName()throws Exception{
        java.util.concurrent.CountDownLatch answer=waitingOwner();
        try(var c=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.4").putExtra("peer_name","a-device-with-quite-a-long-name-on-this-network").putExtra(ViewerActivity.EXTRA_OWNER,"Alexandra Featherstonehaugh")).setup()){
            ViewerActivity a=c.get();capture(a,"390-viewer-asking",390,844);
            assertEquals("Asking Alexandra Featherstonehaugh\u2026",((TextView)field(a,"sessionStatus")).getText().toString());
            java.util.List<TextView> all=new java.util.ArrayList<>();texts(root(a),all);
            boolean named=false;
            for(TextView text:all)if("a-device-with-quite-a-long-name-on-this-network".contentEquals(text.getText())){
                named=true;for(int i=0;i<text.getLayout().getLineCount();i++)assertEquals(0,text.getLayout().getEllipsisCount(i));
            }
            assertTrue(named);
        }finally{answer.countDown();MnetVpnService.node=null;}
    }
    @Test @Config(qualifiers="w390dp-h844dp-night-mdpi")
    public void systemDarkUsesTheMultiesDarkPalette()throws Exception {
        assertEquals(android.content.res.Configuration.UI_MODE_NIGHT_YES,
            RuntimeEnvironment.getApplication().getResources().getConfiguration().uiMode & android.content.res.Configuration.UI_MODE_NIGHT_MASK);
        fakes(1f);
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()) {
            MainActivity a=c.get();
            assertFalse("Android may not recolour the brand assets",root(a).isForceDarkAllowed());
            assertTrue(AppUi.dark);assertEquals(android.graphics.Color.rgb(12,12,13),AppUi.CANVAS);
        }
        home("390-dark",390,844,1f);
    }
    // The packaged manifest, as Android reads it to decide what a tapped link opens.
    @Test public void onlyMnetInviteAndMultiesLinksOpenTheHomePage()throws Exception{
        android.content.pm.PackageManager packages=RuntimeEnvironment.getApplication().getPackageManager();
        for(String link:new String[]{"mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=fixture","mnet://multies/callback?state=s&workspaceId=w&code=c","mnet://multies/add?c=ADDCODE-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}){
            java.util.List<android.content.pm.ResolveInfo> opens=packages.queryIntentActivities(new Intent(Intent.ACTION_VIEW,android.net.Uri.parse(link)).addCategory(Intent.CATEGORY_BROWSABLE),0);
            assertEquals(link,1,opens.size());assertEquals(MainActivity.class.getName(),opens.get(0).activityInfo.name);
        }
        for(String other:new String[]{"mnet://join?n=home","mnet://other/invite","mnet://multies/other","mnet://multies/callbacks","https://control.example.com/invite","http://control.example.com/invite","mnets://invite"})
            assertTrue(other+" opens the app",packages.queryIntentActivities(new Intent(Intent.ACTION_VIEW,android.net.Uri.parse(other)).addCategory(Intent.CATEGORY_BROWSABLE),0).isEmpty());
    }
    @Test public void standardHome()throws Exception{home("390",390,844,1f);}
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void compactLargeTextHome()throws Exception{home("320-large",320,720,1.6f);}
    @Test @Config(qualifiers="w740dp-h360dp-land-mdpi") public void landscapeHome()throws Exception{home("740-land",740,360,1f);}
    @Test public void hosting()throws Exception{hosting("390",390,844);}
    @Test @Config(qualifiers="w390dp-h844dp-night-mdpi") public void hostingDark()throws Exception{hosting("390-dark",390,844);}
    private void hosting(String prefix,int width,int height)throws Exception{
        RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().putString(MultiesClient.WORKSPACE_KEY,"Fintex").commit();
        MnetVpnService.lastStatus="{\"status\":\"up\",\"peers\":[{\"name\":\"sams-phone\",\"device_name\":\"Sam's phone\",\"owner_name\":\"Sam\",\"owner_id\":\"u-sam\",\"online\":true}]}";
        try(var c=Robolectric.buildActivity(HostingActivity.class).setup()){
            HostingActivity a=c.get();capture(a,prefix+"-host",width,height);
            ScrollView hostScroll=scroll(a);
            hostScroll.scrollTo(0,hostScroll.getChildAt(0).getHeight());capture(a,prefix+"-host-bottom",width,height);
            assertTrue(a.findViewById(R.id.start_hosting_button).isEnabled());
            assertFalse(((Button)field(a,"stop")).isEnabled());
            inWindow("Start sharing",a,a.findViewById(R.id.start_hosting_button),height);
            var service=Robolectric.buildService(HostSessionService.class).create();
            java.util.concurrent.ExecutorService asker=java.util.concurrent.Executors.newSingleThreadExecutor();
            try{
                Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(service.get(),true);
                var refresh=HostingActivity.class.getDeclaredMethod("refreshHostingState");refresh.setAccessible(true);refresh.invoke(a);
                (scroll(a)).scrollTo(0,0);
                capture(a,prefix+"-host-on",width,height);
                // Someone is viewing: the page is who, one sentence and Stop (prototype share-live).
                Field viewing=HostSessionService.class.getDeclaredField("viewing");viewing.setAccessible(true);viewing.set(service.get(),"Sam");
                refresh.invoke(a);
                capture(a,prefix+"-host-active",width,height);
                viewing.set(service.get(),null);refresh.invoke(a);
                assertTrue(((Button)field(a,"stop")).isEnabled());
                assertFalse(a.findViewById(R.id.start_hosting_button).isEnabled());
                inWindow("Stop",a,(View)field(a,"stop"),height);
                // Someone asks to see this screen: the question is a page of its own.
                java.util.concurrent.Future<Boolean> answer=asker.submit(()->service.get().acceptSession("sams-phone"));
                long until=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(3);
                while(HostSessionService.pendingSessionRequest()==null&&System.nanoTime()<until)Thread.sleep(1);
                assertNotNull(HostSessionService.pendingSessionRequest());
                c.pause();c.resume();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
                android.app.AlertDialog asked=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
                assertNotNull(asked);
                captureOver(a,asked,prefix+"-being-asked",width,height);
                asked.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
                assertFalse(answer.get(3,java.util.concurrent.TimeUnit.SECONDS));
            }finally{asker.shutdownNow();service.destroy();MnetVpnService.lastStatus=null;}
            assertNull(Shadows.shadowOf(a).getNextStartedService());
            assertNull(Shadows.shadowOf(a).getNextStartedActivity());
        }
    }
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void largeHosting()throws Exception{
        var resources=RuntimeEnvironment.getApplication().getResources();var config=resources.getConfiguration();config.fontScale=1.6f;resources.updateConfiguration(config,null);
        try(var c=Robolectric.buildActivity(HostingActivity.class).setup()){
            HostingActivity a=c.get();capture(a,"320-large-host",320,720);
            ScrollView hostScroll=scroll(a);
            hostScroll.scrollTo(0,hostScroll.getChildAt(0).getHeight());capture(a,"320-large-host-bottom",320,720);
            View stop=(View)field(a,"stop");android.graphics.Rect bounds=new android.graphics.Rect();stop.getDrawingRect(bounds);
            ((ViewGroup)root(a)).offsetDescendantRectToMyCoords(stop,bounds);
            assertTrue("stop outside viewport",bounds.top>=0&&bounds.bottom<=720);
            ScrollView scroll=scroll(a);
            assertTrue("not actually scrollable",scroll.getChildAt(0).getHeight()>scroll.getHeight());
            assertTrue("bottom unreachable",scroll.getScrollY()>0);
            assertTrue("bottom clipped",scroll.getChildAt(0).getHeight()-scroll.getScrollY()<=scroll.getHeight());
        }
    }
    private static Button findButton(View root,String label){
        if(root instanceof Button && ((Button)root).getText().toString().equals(label))return (Button)root;
        if(root instanceof ViewGroup){ViewGroup group=(ViewGroup)root;for(int i=0;i<group.getChildCount();i++){Button button=findButton(group.getChildAt(i),label);if(button!=null)return button;}}
        return null;
    }
    private void viewer(String prefix,int width,int height,float scale)throws Exception {
        var resources=RuntimeEnvironment.getApplication().getResources();var config=resources.getConfiguration();config.fontScale=scale;resources.updateConfiguration(config,null);
        java.util.concurrent.atomic.AtomicReference<mobile.ViewerCallbacks> frames=new java.util.concurrent.atomic.AtomicReference<>();
        mobile.SessionViewer viewer=new mobile.SessionViewer(){@Override public void sendChat(String text){throw new RuntimeException("synthetic send failure");}};
        MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks callback,mobile.ControlCallbacks control){frames.set(callback);return viewer;}};
        try(var c=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.3")).setup()){
            ViewerActivity a=c.get();
            @SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate=(ViewerGate<mobile.SessionViewer>)field(a,"viewers");
            long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
            while(gate.current()==null&&System.nanoTime()<deadline){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}
            assertSame(viewer,gate.current());
            capture(a,prefix+"-viewer-waiting",width,height);
            Bitmap bitmap=Bitmap.createBitmap(600,900,Bitmap.Config.ARGB_8888);Canvas canvas=new Canvas(bitmap);
            canvas.drawColor(android.graphics.Color.rgb(224,234,230));
            android.graphics.Paint paint=new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);paint.setColor(android.graphics.Color.rgb(29,29,31));paint.setTextSize(36);
            canvas.drawText("LAYOUT TEST FRAME",65,360,paint);paint.setTextSize(28);canvas.drawText("Not a remote device",65,420,paint);
            java.io.ByteArrayOutputStream encoded=new java.io.ByteArrayOutputStream();bitmap.compress(Bitmap.CompressFormat.JPEG,90,encoded);bitmap.recycle();
            frames.get().onFrame(encoded.toByteArray());Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            var apply=ViewerActivity.class.getDeclaredMethod("applyControl",String.class);apply.setAccessible(true);
            ScrollView scroll=scroll(a);
            for(String mode:new String[]{"available","pending","allowed","paused","declined","revoked","unavailable"}){
                apply.invoke(a,mode);layout(a,width,height);
                scroll.scrollTo(0,scroll.getChildAt(0).getHeight());
                capture(a,prefix+"-viewer-"+mode,width,height);
                android.graphics.Rect stopBounds=new android.graphics.Rect();View stop=(View)field(a,"endViewing");stop.getDrawingRect(stopBounds);((ViewGroup)root(a)).offsetDescendantRectToMyCoords(stop,stopBounds);
                assertTrue("End viewing outside viewport",stopBounds.top>=0&&stopBounds.bottom<=height);
                assertEquals(mode.equals("allowed"),field(a,"controlAllowed"));
            }
            Button chatToggle=findButton(root(a),"Open session chat");assertNotNull(chatToggle);chatToggle.performClick();
            layout(a,width,height);scroll.scrollTo(0,scroll.getChildAt(0).getHeight());
            capture(a,prefix+"-viewer-chat",width,height);
            View send=(View)field(a,"sendChat");android.graphics.Rect sendBounds=new android.graphics.Rect();send.getDrawingRect(sendBounds);scroll.offsetDescendantRectToMyCoords(send,sendBounds);
            assertTrue("chat send clipped",sendBounds.bottom-scroll.getScrollY()<=scroll.getHeight());
            ((android.widget.EditText)field(a,"chatIn")).setText("Synthetic draft, keep on failed send");
            ((Button)field(a,"sendChat")).performClick();
            deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(5);
            while((Boolean)field(a,"chatSending")&&System.nanoTime()<deadline){Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();Thread.sleep(1);}
            assertEquals("Synthetic draft, keep on failed send",((android.widget.EditText)field(a,"chatIn")).getText().toString());
            assertTrue(((TextView)field(a,"chatFeedback")).getText().toString().contains("Could not confirm"));
            layout(a,width,height);scroll.scrollTo(0,scroll.getChildAt(0).getHeight());
            capture(a,prefix+"-viewer-chat-failed",width,height);
            chatToggle.performClick();layout(a,width,height);
            scroll.scrollTo(0,0);capture(a,prefix+"-viewer-frame",width,height);
            frames.get().onClosed();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            assertFalse((Boolean)field(a,"controlAllowed"));
            capture(a,prefix+"-viewer-interrupted",width,height);
            ((Button)field(a,"endViewing")).performClick();assertTrue(viewer.closed);
            assertTrue(a.isFinishing());
        }finally{MnetVpnService.node=null;}
    }
    @Test public void viewerWithoutNetwork()throws Exception{
        MnetVpnService.node=null;
        try(var c=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.3")).setup()){
            ViewerActivity a=c.get();capture(a,"390-viewer-no-network",390,844);
            // There is no Connect button any more: Mnet reconnects by itself, and the page says so.
            assertEquals("Mnet is not connected",((TextView)field(a,"sessionStatus")).getText().toString());
            assertFalse(((Button)field(a,"sendChat")).isEnabled());
            ((Button)field(a,"endViewing")).performClick();assertTrue(a.isFinishing());
        }
    }
    // The emulator journey (scripts/android-control-acceptance.py) recreates the
    // viewer on a 320 by 800 screen with text at 1.3. The page scrolls there, so
    // the line under the picture can start below the fold and must come fully into
    // view when asked. Ask for control sits in the fixed bar with End, always in view.
    @Test @Config(qualifiers="w320dp-h800dp-mdpi") public void viewerControlCardReachableAtJourneySize()throws Exception{
        int width=320,height=800;
        var resources=RuntimeEnvironment.getApplication().getResources();var config=resources.getConfiguration();config.fontScale=1.3f;resources.updateConfiguration(config,null);
        mobile.SessionViewer viewer=new mobile.SessionViewer(){};
        MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks callback,mobile.ControlCallbacks control){return viewer;}};
        try(var c=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.3")).setup()){
            ViewerActivity a=c.get();layout(a,width,height);
            ScrollView scroll=scroll(a);
            View status=(View)field(a,"controlStatus"),request=(View)field(a,"controlRequest");
            status.requestRectangleOnScreen(new android.graphics.Rect(0,0,status.getWidth(),status.getHeight()),true);layout(a,width,height);
            android.graphics.Rect seen=new android.graphics.Rect();status.getDrawingRect(seen);scroll.offsetDescendantRectToMyCoords(status,seen);
            assertTrue("control line part outside the viewport",seen.top-scroll.getScrollY()>=0&&seen.bottom-scroll.getScrollY()<=scroll.getHeight());
            android.graphics.Rect bar=new android.graphics.Rect();request.getDrawingRect(bar);((ViewGroup)root(a)).offsetDescendantRectToMyCoords(request,bar);
            assertTrue("Ask for control is not in the fixed bar above the page",bar.top>=0&&bar.bottom<=scroll.getTop());
        }finally{MnetVpnService.node=null;}
    }
    @Test public void viewerStandard()throws Exception{viewer("390",390,844,1f);}
    @Test @Config(qualifiers="w390dp-h844dp-night-mdpi") public void viewerDark()throws Exception{viewer("390-dark",390,844,1f);assertTrue(AppUi.dark);}
    @Test @Config(qualifiers="w390dp-h844dp-night-mdpi") public void viewerAsksThePersonByNameDark()throws Exception{
        java.util.concurrent.CountDownLatch answer=waitingOwner();
        try(var c=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.4").putExtra("peer_name","sams-phone").putExtra(ViewerActivity.EXTRA_OWNER,"Sam").putExtra(ViewerActivity.EXTRA_DEVICE,"Sam's phone")).setup()){
            assertTrue(AppUi.dark);capture(c.get(),"390-dark-viewer-asking",390,844);
        }finally{answer.countDown();MnetVpnService.node=null;}
    }
    // ---- Who can use this phone, Always allow, notices and history ----------
    private static final long NOW=System.currentTimeMillis();
    private static String sharingView(boolean paused,String always,String notices,String history){
        return "{\"device\":{\"id\":\"enr_s23\",\"name\":\"Priya's Galaxy S23\",\"platform\":\"android\"},"
            +"\"grants\":[{\"kind\":\"mine\",\"id\":\"\",\"name\":\"\",\"level\":\"control\"},{\"kind\":\"person\",\"id\":\"u-sam\",\"name\":\"Sam\",\"level\":\"view\"},{\"kind\":\"everyone\",\"id\":\"\",\"name\":\"\",\"level\":\"see\"}],"
            +"\"people\":[{\"id\":\"u-sam\",\"name\":\"Sam\"},{\"id\":\"u-maya\",\"name\":\"Maya\"}],"
            +"\"devices\":[{\"id\":\"enr_pc\",\"name\":\"Priya's laptop\",\"platform\":\"windows\"}],"
            +"\"policy\":{\"always_allowed\":true},\"always_stop\":0,\"history\":"+history+",\"notices\":"+notices+",\"always\":"+always+",\"paused\":"+paused+",\"stale\":false,\"suspended\":false}";
    }
    private static final String SAM_ALWAYS="[{\"kind\":\"person\",\"id\":\"u-sam\",\"name\":\"Sam\",\"level\":\"view\",\"until\":"+(NOW+3_600_000L)+",\"new_device\":false}]";
    private static String session(String id,String viewer,String device,String level,boolean unattended,long start,long end,String by){
        return "{\"id\":\""+id+"\",\"viewer\":\""+viewer+"\",\"viewer_device\":\""+device+"\",\"level\":\""+level+"\",\"unattended\":"+unattended+",\"started_ms\":"+start+",\"ended_ms\":"+end+",\"ended_by\":\""+by+"\"}";
    }
    private void permissions(String prefix,int width,int height,float fontScale)throws Exception{
        fakes(fontScale);join(true);org.robolectric.shadows.ShadowVpnService.setPrepareResult(null);
        RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().putString(MultiesClient.OWNER_KEY,"Priya").commit();
        SharingStore.worker=Runnable::run;SharingStore.forget();UserCheck.fake=(page,why,then)->{};MnetVpnService.node=new mobile.Node();
        long start=NOW-40*60_000L;
        String opened="{\"kind\":\"opened\",\"device\":\"Priya's Galaxy S23\",\"session\":"+session("s1","Sam","Sam's phone","view",true,start,start+12*60_000L,"viewer")+"}";
        String joined="{\"kind\":\"joined\",\"id\":\"enr_new\",\"name\":\"Pixel 7\",\"at_ms\":"+(NOW-5*60_000L)+"}";
        String history="["+session("s3","Sam","Sam's phone","control",false,NOW-20*60_000L,NOW-15*60_000L,"host")+","+session("s1","Sam","Sam's phone","view",true,start,start+12*60_000L,"viewer")+","
            +session("s0","Priya","Priya's laptop","control",true,NOW-26*3600_000L,NOW-25*3600_000L,"viewer")+"]";
        try{
            mobile.Mobile.sharing.view=sharingView(true,SAM_ALWAYS,"["+opened+","+joined+"]",history);
            try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
                MainActivity a=c.get();status(a,TEAM,false);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
                capture(a,prefix+"-home-notices",width,height);
                assertWhole(prefix+" home cards",a.findViewById(R.id.home_cards));
                View row=firstTagged(a.findViewById(R.id.my_devices),"device-row");
                // The device sheet of one of my own devices that opens without asking.
                for(View v:all(a.findViewById(R.id.my_devices)))if("device-row".equals(v.getTag())&&String.valueOf(v.getContentDescription()).startsWith("Priya's laptop"))row=v;
                row.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
                android.app.Dialog sheet=(android.app.Dialog)field(a,"sheet");captureOver(a,sheet,prefix+"-device-sheet-always",width,height);sheet.dismiss();
                var host=Robolectric.buildService(HostSessionService.class).create();
                try{
                    Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(host.get(),true);
                    host.get().onUnattended("{\"session\":\"x\",\"viewer\":\"Sam\",\"viewer_device\":\"Sam's phone\",\"level\":\"view\",\"until_ms\":0}");
                    status(a,TEAM,false);capture(a,prefix+"-opened-without-asking",width,height);
                    host.get().onViewerAway("{\"session\":\"x\",\"viewer\":\"Sam\",\"until_ms\":"+(NOW+600_000L)+"}");
                    status(a,TEAM,false);capture(a,prefix+"-viewer-away",width,height);
                    try(var h=Robolectric.buildActivity(HostingActivity.class).setup()){capture(h.get(),prefix+"-hosting-away",width,height);}
                    running.set(host.get(),false);
                }finally{host.destroy();}
            }
            mobile.Mobile.sharing.view=sharingView(false,SAM_ALWAYS,"[]",history);SharingStore.forget();
            try(var c=Robolectric.buildActivity(DeviceActivity.class).setup()){
                DeviceActivity d=c.get();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
                capture(d,prefix+"-device-page",width,height);
                ScrollView scroll=scroll(d);scroll.scrollTo(0,scroll.getChildAt(0).getHeight());capture(d,prefix+"-device-page-bottom",width,height);scroll.scrollTo(0,0);
                View sam=firstTagged(d.findViewById(R.id.device_grants),"grant-person:u-sam");sam.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
                android.app.Dialog sheet=(android.app.Dialog)field(d,"sheet");captureOver(d,sheet,prefix+"-grant-sheet",width,height);sheet.dismiss();
                d.findViewById(R.id.share_with_button).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
                sheet=(android.app.Dialog)field(d,"sheet");captureOver(d,sheet,prefix+"-share-with",width,height);sheet.dismiss();
                d.findViewById(R.id.always_row).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
                sheet=(android.app.Dialog)field(d,"sheet");captureOver(d,sheet,prefix+"-always-who",width,height);sheet.dismiss();
                Connection.forced=false;field(d,"drawn");var draw=DeviceActivity.class.getDeclaredMethod("draw");draw.setAccessible(true);
                Field drawn=DeviceActivity.class.getDeclaredField("drawn");drawn.setAccessible(true);drawn.set(d,null);draw.invoke(d);
                capture(d,prefix+"-device-page-offline",width,height);Connection.forced=true;
            }
            try(var c=Robolectric.buildActivity(AlwaysActivity.class,new Intent().putExtra(AlwaysActivity.EXTRA_KIND,"person").putExtra(AlwaysActivity.EXTRA_ID,"u-sam")
                    .putExtra(AlwaysActivity.EXTRA_NAME,"Sam").putExtra(AlwaysActivity.EXTRA_LEVEL,"view")).setup()){
                AlwaysActivity a=c.get();capture(a,prefix+"-always-person",width,height);
                inWindow("Turn on",a,a.findViewById(R.id.always_turn_on),height);
                for(View v:all(root(a)))if("until-date".equals(v.getTag())){v.performClick();break;}
                Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();capture(a,prefix+"-always-date",width,height);
            }
            try(var c=Robolectric.buildActivity(AlwaysActivity.class,new Intent().putExtra(AlwaysActivity.EXTRA_KIND,"device").putExtra(AlwaysActivity.EXTRA_ID,"enr_pc")
                    .putExtra(AlwaysActivity.EXTRA_NAME,"Priya's laptop").putExtra(AlwaysActivity.EXTRA_LEVEL,"control")).setup()){
                capture(c.get(),prefix+"-always-device",width,height);
            }
            try(var c=Robolectric.buildActivity(HistoryActivity.class).setup()){
                Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();capture(c.get(),prefix+"-history",width,height);
            }
            mobile.Mobile.sharing.view="{}";mobile.Mobile.sharing.error=SharingStore.NOT_AVAILABLE;SharingStore.forget();
            try(var c=Robolectric.buildActivity(DeviceActivity.class).setup()){
                Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();capture(c.get(),prefix+"-not-available",width,height);
            }
        }finally{
            UserCheck.fake=null;SharingStore.forget();MnetVpnService.node=null;mobile.Mobile.reset();
            RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().clear().commit();
        }
    }
    private static java.util.List<View> all(View root){
        java.util.List<View> out=new java.util.ArrayList<>();out.add(root);
        if(root instanceof ViewGroup){ViewGroup g=(ViewGroup)root;for(int i=0;i<g.getChildCount();i++)out.addAll(all(g.getChildAt(i)));}
        return out;
    }
    @Test public void permissionsStandard()throws Exception{permissions("390-perm",390,844,1f);}
    @Test @Config(qualifiers="w390dp-h844dp-night-mdpi") public void permissionsDark()throws Exception{permissions("390-dark-perm",390,844,1f);}
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void permissionsLargeText()throws Exception{permissions("320-large-perm",320,720,1.6f);}
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void viewerLargeText()throws Exception{viewer("320-large",320,720,1.6f);}
    @Test @Config(qualifiers="w740dp-h360dp-land-mdpi") public void viewerLandscape()throws Exception{viewer("740-land",740,360,1f);}

}
