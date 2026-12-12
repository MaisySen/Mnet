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
    private static void capture(Activity a,String name,int width,int height)throws Exception {
        layout(a,width,height);
        Bitmap bitmap=Bitmap.createBitmap(width,height,Bitmap.Config.ARGB_8888);
        Canvas canvas = new Canvas(bitmap);
        canvas.drawColor(AppUi.CANVAS);
        ViewGroup shell=(ViewGroup)root(a);
        ScrollView scroll=(ScrollView)shell.getChildAt(0);
        canvas.save();
        canvas.clipRect(0,0,scroll.getWidth(),scroll.getHeight());
        canvas.translate(0,-scroll.getScrollY());
        scroll.getChildAt(0).draw(canvas);
        canvas.restore();
        if(shell.getChildCount()>1){View footer=shell.getChildAt(1);canvas.save();canvas.translate(footer.getLeft(),footer.getTop());footer.draw(canvas);canvas.restore();}
        File file=new File(System.getProperty("mnet.layout.output"),name+".png");
        try(FileOutputStream out=new FileOutputStream(file)){assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG,100,out));}
        bitmap.recycle();
    }
    private static void status(MainActivity a,String json,boolean always)throws Exception {
        ((BroadcastReceiver)field(a,"statusReceiver")).onReceive(a,new Intent(MnetVpnService.ACTION_STATUS)
                .putExtra(MnetVpnService.EXTRA_STATUS,json).putExtra(MnetVpnService.EXTRA_ALWAYS_ON,always));
    }
    private void home(String prefix,int width,int height,float fontScale)throws Exception {
        android.content.res.Configuration config=RuntimeEnvironment.getApplication().getResources().getConfiguration();
        config.fontScale=fontScale;
        RuntimeEnvironment.getApplication().getResources().updateConfiguration(config,null);
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get(); capture(a,prefix+"-home",width,height);
            Button keyboardAction=a.findViewById(R.id.connect_button);
            keyboardAction.setFocusableInTouchMode(true);assertTrue(keyboardAction.requestFocus());
            capture(a,prefix+"-home-keyboard-focus",width,height);
            assertTrue(keyboardAction.isEnabled());assertTrue(keyboardAction.hasFocus());
            keyboardAction.clearFocus();

            assertTrue(((TextView)field(a,"connectionTitle")).getText().toString().contains("Not connected"));
            assertEquals(View.GONE,((View)field(a,"setupCard")).getVisibility());
            ((Button)field(a,"setupToggle")).performClick();
            assertEquals(View.VISIBLE,((View)field(a,"setupCard")).getVisibility());
            layout(a,width,height);
            ScrollView scroll=(ScrollView)((ViewGroup)root(a)).getChildAt(0);
            View settings=(View)field(a,"setupToggle");
            android.graphics.Rect rect=new android.graphics.Rect();settings.getDrawingRect(rect);
            scroll.offsetDescendantRectToMyCoords(settings,rect);scroll.scrollTo(0,Math.max(0,rect.top-20));
            capture(a,prefix+"-settings",width,height);
            scroll.scrollTo(0,scroll.getChildAt(0).getHeight());capture(a,prefix+"-settings-bottom",width,height);
            Button keyboardSecondary=a.findViewById(R.id.privacy_support_button);
            keyboardSecondary.setFocusableInTouchMode(true);assertTrue(keyboardSecondary.requestFocus());
            capture(a,prefix+"-settings-secondary-focus",width,height);
            keyboardSecondary.clearFocus();

            android.widget.EditText required=(android.widget.EditText)field(a,"network");required.setText("");
            ((Button)field(a,"manualConnect")).performClick();
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            layout(a,width,height);
            assertTrue(required.hasFocus());assertNotNull(required.getError());
            assertNull(Shadows.shadowOf(a).getNextStartedService());
            // Native popup text placement is not accepted by this host capture.
            // This fixture checks that the focused field itself is reachable.
            required.getDrawingRect(rect);scroll.offsetDescendantRectToMyCoords(required,rect);
            assertTrue("missing field not visible",rect.top-scroll.getScrollY()>=48 && rect.bottom-scroll.getScrollY()<=scroll.getHeight());
            capture(a,prefix+"-settings-required",width,height);
            required.setError(null);required.clearFocus();
            ((Button)field(a,"setupToggle")).performClick();scroll.scrollTo(0,0);
            status(a,"{\"status\":\"waiting-approval\",\"approval_url\":\"https://example.invalid/device/fixture\"}",false);
            capture(a,prefix+"-approval",width,height);
            Button detailsAction=(Button)field(a,"detailsAction");detailsAction.performClick();
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();layout(a,width,height);
            View detailsHeading=(View)field(a,"detailsHeading");detailsHeading.getDrawingRect(rect);
            scroll.offsetDescendantRectToMyCoords(detailsHeading,rect);
            assertTrue("details heading not visible after action",rect.top-scroll.getScrollY()>=0 && rect.bottom-scroll.getScrollY()<=scroll.getHeight());
            assertTrue(detailsHeading.hasFocus());
            assertNull(Shadows.shadowOf(a).getNextStartedService());assertNull(Shadows.shadowOf(a).getNextStartedActivity());
            capture(a,prefix+"-approval-details-jump",width,height);
            detailsHeading.clearFocus();scroll.scrollTo(0,0);
            status(a,"{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":[{\"name\":\"Example laptop\",\"ipv4\":\"100.64.0.3\",\"online\":true}]}",true);
            assertFalse(a.findViewById(R.id.connect_button).isEnabled());
            capture(a,prefix+"-managed",width,height);
            status(a,"{\"status\":\"down\",\"failure\":\"server-unreachable\",\"last_error\":\"join: control: request transport failed (details withheld to protect device credentials)\"}",false);
            scroll.scrollTo(0,0);capture(a,prefix+"-error",width,height);
            assertEquals("View error details",detailsAction.getText().toString());detailsAction.performClick();
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();layout(a,width,height);
            detailsHeading.getDrawingRect(rect);scroll.offsetDescendantRectToMyCoords(detailsHeading,rect);
            assertTrue("error heading not visible after action",rect.top-scroll.getScrollY()>=0 && rect.bottom-scroll.getScrollY()<=scroll.getHeight());
            assertTrue(detailsHeading.hasFocus());assertNull(Shadows.shadowOf(a).getNextStartedService());
            capture(a,prefix+"-error-details-jump",width,height);
            scroll.scrollTo(0,scroll.getChildAt(0).getHeight());capture(a,prefix+"-error-details",width,height);
            // Every lower control is reachable by scrolling, also at enlarged text.
            scroll.scrollTo(0,scroll.getChildAt(0).getHeight());layout(a,width,height);
            View support=a.findViewById(R.id.privacy_support_button);
            android.graphics.Rect supportBounds=new android.graphics.Rect();support.getDrawingRect(supportBounds);
            scroll.offsetDescendantRectToMyCoords(support,supportBounds);
            assertTrue("support not reachable",supportBounds.bottom-scroll.getScrollY()<=scroll.getHeight());
            assertNull(Shadows.shadowOf(a).getNextStartedService());
        }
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
    // The way in for a new person, and what they see once connected.
    private void joining(String prefix,int width,int height,float fontScale)throws Exception {
        android.content.res.Configuration config=RuntimeEnvironment.getApplication().getResources().getConfiguration();
        config.fontScale=fontScale;
        RuntimeEnvironment.getApplication().getResources().updateConfiguration(config,null);
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get();layout(a,width,height);
            ScrollView scroll=(ScrollView)((ViewGroup)root(a)).getChildAt(0);
            android.graphics.Rect rect=new android.graphics.Rect();
            Button join=a.findViewById(R.id.connect_button);
            assertEquals("Join with an invite",join.getText().toString());
            join.getDrawingRect(rect);scroll.offsetDescendantRectToMyCoords(join,rect);
            assertTrue("the one thing to do on the first page is below the fold",rect.bottom<=scroll.getHeight());
            join.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            capture(a,prefix+"-invite-field",width,height);
            android.widget.EditText link=a.findViewById(R.id.invite_link);Button next=a.findViewById(R.id.invite_continue_button);
            assertTrue(link.isShown());assertTrue(link.hasFocus());assertTrue(next.isShown());assertFalse(join.isShown());
            assertWhole(prefix+" invite field",(View)link.getParent().getParent());
            float hint=link.getPaint().measureText(link.getHint().toString());
            assertTrue("the hint in the invite field is cut off: it needs "+hint+"px of "+(link.getWidth()-link.getCompoundPaddingLeft()-link.getCompoundPaddingRight()),
                hint<=link.getWidth()-link.getCompoundPaddingLeft()-link.getCompoundPaddingRight());
            link.setText("https://example.invalid/not-an-invite");next.performClick();
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            assertEquals(Invite.REFUSAL,String.valueOf(link.getError()));assertTrue(link.hasFocus());
            assertNull(org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog());
            // A pasted invite is held, and the field says where it leads. The key is not on the page.
            link.setText(INVITE);Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            assertEquals("home on control.example.com",link.getText().toString());assertNull(link.getError());
            capture(a,prefix+"-invite-held",width,height);
            assertWhole(prefix+" invite field holding an invite",(View)link.getParent().getParent());
            // All of it can be read without scrolling inside the field: it wraps when it is long or the text is large.
            android.text.Layout summary=link.getLayout();assertNotNull(summary);
            for(int i=0;i<summary.getLineCount();i++)assertTrue("the summary in the invite field is cut off",summary.getLineWidth(i)<=link.getWidth()-link.getCompoundPaddingLeft()-link.getCompoundPaddingRight());
            assertTrue("the summary does not fit the height of the field",summary.getHeight()<=link.getHeight()-link.getCompoundPaddingTop()-link.getCompoundPaddingBottom());
            next.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            android.app.AlertDialog question=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
            assertNotNull(question);assertTrue(question.isShowing());
            captureDialog(question,prefix+"-invite-question",width,height);
            View decor=question.getWindow().getDecorView();
            assertTrue("the question is taller than the screen",decor.getMeasuredHeight()<=height-48);
            for(int which:new int[]{android.app.AlertDialog.BUTTON_POSITIVE,android.app.AlertDialog.BUTTON_NEGATIVE}){
                Button answer=question.getButton(which);assertTrue(answer.isShown());
                android.text.Layout words=answer.getLayout();assertNotNull(words);
                for(int i=0;i<words.getLineCount();i++)assertEquals(answer.getText()+" is cut short",0,words.getEllipsisCount(i));
                answer.getDrawingRect(rect);((ViewGroup)decor).offsetDescendantRectToMyCoords(answer,rect);
                assertTrue(answer.getText()+" is outside the dialog",rect.left>=0&&rect.right<=decor.getWidth()&&rect.bottom<=decor.getHeight());
            }
            assertEquals("Join",question.getButton(android.app.AlertDialog.BUTTON_POSITIVE).getText().toString());
            question.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            assertFalse(a.getSharedPreferences("mnet",0).contains("network"));
            assertNull(Shadows.shadowOf(a).getNextStartedService());

            View devices=(View)field(a,"devicesCard");assertFalse(devices.isShown());
            assertFalse("Share this screen is offered before this device has joined",a.findViewById(R.id.host_session_button).isShown());
            // What a join saves. From here on this is a device on its network.
            a.getSharedPreferences("mnet",0).edit().putString("server","https://control.example.com").putString("network","home").putBoolean(MnetVpnService.JOINED_KEY,true).commit();
            status(a,"{\"status\":\"up\",\"ipv4\":\"100.64.0.2\"}",false);scroll.scrollTo(0,0);
            capture(a,prefix+"-devices-empty",width,height);
            assertTrue(a.findViewById(R.id.host_session_button).isShown());
            assertTrue(devices.isShown());assertTrue(((View)field(a,"devicesEmpty")).isShown());
            assertWhole(prefix+" empty device list",devices);
            status(a,"{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":[{\"name\":\"office-laptop\",\"ipv4\":\"100.64.0.3\",\"online\":true},"
                +"{\"name\":\"old-phone\",\"ipv4\":\"100.64.0.5\",\"online\":false},"
                +"{\"name\":\"a-device-with-quite-a-long-name-on-this-network\",\"ipv4\":\"100.64.0.4\",\"online\":true,\"relay\":true}]}",false);
            capture(a,prefix+"-devices",width,height);
            assertFalse(((View)field(a,"devicesEmpty")).isShown());
            assertWhole(prefix+" device list",devices);
            ViewGroup rows=(ViewGroup)field(a,"deviceRows");assertEquals(3,rows.getChildCount());
            int buttons=0;
            for(int i=0;i<rows.getChildCount();i++){
                Button view=findButton(rows.getChildAt(i),"View screen");if(view==null||!view.isShown())continue;
                buttons++;
                TextView name=null;java.util.List<TextView> inRow=new java.util.ArrayList<>();texts(rows.getChildAt(i),inRow);name=inRow.get(0);
                android.graphics.Rect nameAt=new android.graphics.Rect(),buttonAt=new android.graphics.Rect();
                name.getDrawingRect(nameAt);rows.offsetDescendantRectToMyCoords(name,nameAt);
                view.getDrawingRect(buttonAt);rows.offsetDescendantRectToMyCoords(view,buttonAt);
                assertFalse("View screen overlaps "+name.getText(),android.graphics.Rect.intersects(nameAt,buttonAt));
                assertTrue(name.getText()+" is squeezed to "+nameAt.width()+"px",nameAt.width()>=120);
            }
            assertEquals(2,buttons);
            // A row is as tall as what is in it: a second line of a name is not cut off by the next row.
            for(int i=0;i<rows.getChildCount();i++){
                java.util.List<TextView> inRow=new java.util.ArrayList<>();texts(rows.getChildAt(i),inRow);
                for(TextView text:inRow){
                    text.getDrawingRect(rect);((ViewGroup)rows.getChildAt(i)).offsetDescendantRectToMyCoords(text,rect);
                    assertTrue("\""+text.getText()+"\" runs "+(rect.bottom-rows.getChildAt(i).getHeight())+"px out of its row",rect.top>=0&&rect.bottom<=rows.getChildAt(i).getHeight());
                }
            }
            // The whole list can be reached, with the last device's button on screen.
            devices.getDrawingRect(rect);scroll.offsetDescendantRectToMyCoords(devices,rect);
            scroll.scrollTo(0,Math.max(0,rect.top-16));layout(a,width,height);
            capture(a,prefix+"-devices-list",width,height);
            Button typed=a.findViewById(R.id.view_peer_button);assertTrue(typed.isShown());
            typed.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            android.app.AlertDialog peer=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
            assertNotSame(question,peer);assertTrue(peer.isShowing());peer.dismiss();
            assertNull(Shadows.shadowOf(a).getNextStartedService());assertNull(Shadows.shadowOf(a).getNextStartedActivity());
        }
    }
    // The way out: a device that has joined finds Leave this network in its details, and is asked once.
    private void leaving(String prefix,int width,int height,float fontScale)throws Exception {
        android.content.res.Configuration config=RuntimeEnvironment.getApplication().getResources().getConfiguration();
        config.fontScale=fontScale;
        RuntimeEnvironment.getApplication().getResources().updateConfiguration(config,null);
        RuntimeEnvironment.getApplication().getSharedPreferences("mnet",0).edit().putString("server","https://control.example.com")
            .putString("network","home").putBoolean(MnetVpnService.JOINED_KEY,true).commit();
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()){
            MainActivity a=c.get();
            status(a,"{\"status\":\"up\",\"ipv4\":\"100.64.0.2\",\"peers\":[{\"name\":\"office-laptop\",\"ipv4\":\"100.64.0.3\",\"online\":true}]}",false);
            layout(a,width,height);
            ScrollView scroll=(ScrollView)((ViewGroup)root(a)).getChildAt(0);
            Button leave=a.findViewById(R.id.leave_network_button);assertFalse("Leave is on the page before the details are opened",leave.isShown());
            assertTrue(a.findViewById(R.id.host_session_button).isShown());
            ((Button)field(a,"detailsAction")).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();layout(a,width,height);
            assertTrue(leave.isShown());assertEquals("Leave this network",leave.getText().toString());
            android.graphics.Rect rect=new android.graphics.Rect();leave.getDrawingRect(rect);scroll.offsetDescendantRectToMyCoords(leave,rect);
            scroll.scrollTo(0,Math.max(0,rect.bottom+24-scroll.getHeight()));layout(a,width,height);
            capture(a,prefix+"-leave-button",width,height);
            leave.getDrawingRect(rect);scroll.offsetDescendantRectToMyCoords(leave,rect);
            assertTrue("Leave this network cannot be reached",rect.top-scroll.getScrollY()>=0&&rect.bottom-scroll.getScrollY()<=scroll.getHeight());
            assertWhole(prefix+" details with Leave this network",(View)leave.getParent());
            leave.performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            android.app.AlertDialog question=org.robolectric.shadows.ShadowAlertDialog.getLatestAlertDialog();
            assertNotNull(question);assertTrue(question.isShowing());
            captureDialog(question,prefix+"-leave-question",width,height);
            View decor=question.getWindow().getDecorView();
            assertTrue("the question is taller than the screen",decor.getMeasuredHeight()<=height-48);
            for(int which:new int[]{android.app.AlertDialog.BUTTON_POSITIVE,android.app.AlertDialog.BUTTON_NEGATIVE}){
                Button answer=question.getButton(which);assertTrue(answer.isShown());
                android.text.Layout words=answer.getLayout();assertNotNull(words);
                for(int i=0;i<words.getLineCount();i++)assertEquals(answer.getText()+" is cut short",0,words.getEllipsisCount(i));
                answer.getDrawingRect(rect);((ViewGroup)decor).offsetDescendantRectToMyCoords(answer,rect);
                assertTrue(answer.getText()+" is outside the dialog",rect.left>=0&&rect.right<=decor.getWidth()&&rect.bottom<=decor.getHeight());
            }
            assertEquals("Leave",question.getButton(android.app.AlertDialog.BUTTON_POSITIVE).getText().toString());
            assertEquals("Cancel",question.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).getText().toString());
            question.getButton(android.app.AlertDialog.BUTTON_NEGATIVE).performClick();Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            assertEquals("home",a.getSharedPreferences("mnet",0).getString("network",""));
            assertNull(Shadows.shadowOf(a).getNextStartedService());
        }
    }
    @Test public void standardLeave()throws Exception{leaving("390",390,844,1f);}
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void compactLargeTextLeave()throws Exception{leaving("320-large",320,720,1.6f);}
    @Test public void standardJoin()throws Exception{joining("390",390,844,1f);}
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void compactLargeTextJoin()throws Exception{joining("320-large",320,720,1.6f);}
    @Test public void viewerNamesTheDevice()throws Exception{
        MnetVpnService.node=null;
        try(var c=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.4").putExtra("peer_name","a-device-with-quite-a-long-name-on-this-network")).setup()){
            ViewerActivity a=c.get();capture(a,"390-viewer-named",390,844);
            java.util.List<TextView> all=new java.util.ArrayList<>();texts(root(a),all);
            boolean named=false;
            for(TextView text:all)if("a-device-with-quite-a-long-name-on-this-network".contentEquals(text.getText())){
                named=true;for(int i=0;i<text.getLayout().getLineCount();i++)assertEquals(0,text.getLayout().getEllipsisCount(i));
            }
            assertTrue(named);
        }
    }
    @Test @Config(qualifiers="w390dp-h844dp-night-mdpi")
    public void systemDarkPreferenceKeepsSupportedLightPalette()throws Exception {
        assertEquals(android.content.res.Configuration.UI_MODE_NIGHT_YES,
            RuntimeEnvironment.getApplication().getResources().getConfiguration().uiMode & android.content.res.Configuration.UI_MODE_NIGHT_MASK);
        try(var c=Robolectric.buildActivity(MainActivity.class).setup()) {
            MainActivity a=c.get();
            assertFalse(root(a).isForceDarkAllowed());
        }
        home("390-system-dark",390,844,1f);
    }
    // The packaged manifest, as Android reads it to decide what a tapped link opens.
    @Test public void onlyMnetInviteLinksOpenTheHomePage()throws Exception{
        android.content.pm.PackageManager packages=RuntimeEnvironment.getApplication().getPackageManager();
        java.util.List<android.content.pm.ResolveInfo> opens=packages.queryIntentActivities(
            new Intent(Intent.ACTION_VIEW,android.net.Uri.parse("mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=fixture")).addCategory(Intent.CATEGORY_BROWSABLE),0);
        assertEquals(1,opens.size());assertEquals(MainActivity.class.getName(),opens.get(0).activityInfo.name);
        for(String other:new String[]{"mnet://join?n=home","mnet://other/invite","https://control.example.com/invite","http://control.example.com/invite","mnets://invite"})
            assertTrue(other+" opens the app",packages.queryIntentActivities(new Intent(Intent.ACTION_VIEW,android.net.Uri.parse(other)).addCategory(Intent.CATEGORY_BROWSABLE),0).isEmpty());
    }
    @Test public void standardHome()throws Exception{home("390",390,844,1f);}
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void compactLargeTextHome()throws Exception{home("320-large",320,720,1.6f);}
    @Test @Config(qualifiers="w740dp-h360dp-land-mdpi") public void landscapeHome()throws Exception{home("740-land",740,360,1f);}
    @Test public void hosting()throws Exception{
        try(var c=Robolectric.buildActivity(HostingActivity.class).setup()){
            HostingActivity a=c.get();capture(a,"390-host",390,844);
            ScrollView hostScroll=(ScrollView)((ViewGroup)root(a)).getChildAt(0);
            hostScroll.scrollTo(0,hostScroll.getChildAt(0).getHeight());capture(a,"390-host-bottom",390,844);
            assertTrue(a.findViewById(R.id.start_hosting_button).isEnabled());
            assertFalse(((Button)field(a,"stop")).isEnabled());
            var service=Robolectric.buildService(HostSessionService.class).create();
            try{
                Field running=HostSessionService.class.getDeclaredField("running");running.setAccessible(true);running.set(service.get(),true);
                var refresh=HostingActivity.class.getDeclaredMethod("refreshHostingState");refresh.setAccessible(true);refresh.invoke(a);
                ((ScrollView)((ViewGroup)root(a)).getChildAt(0)).scrollTo(0,0);
                capture(a,"390-host-active",390,844);
                assertTrue(((Button)field(a,"stop")).isEnabled());
                assertFalse(a.findViewById(R.id.start_hosting_button).isEnabled());
            }finally{service.destroy();}
            assertNull(Shadows.shadowOf(a).getNextStartedService());
            assertNull(Shadows.shadowOf(a).getNextStartedActivity());
        }
    }
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void largeHosting()throws Exception{
        var resources=RuntimeEnvironment.getApplication().getResources();var config=resources.getConfiguration();config.fontScale=1.6f;resources.updateConfiguration(config,null);
        try(var c=Robolectric.buildActivity(HostingActivity.class).setup()){
            HostingActivity a=c.get();capture(a,"320-large-host",320,720);
            ScrollView hostScroll=(ScrollView)((ViewGroup)root(a)).getChildAt(0);
            hostScroll.scrollTo(0,hostScroll.getChildAt(0).getHeight());capture(a,"320-large-host-bottom",320,720);
            View stop=(View)field(a,"stop");android.graphics.Rect bounds=new android.graphics.Rect();stop.getDrawingRect(bounds);
            ((ViewGroup)root(a)).offsetDescendantRectToMyCoords(stop,bounds);
            assertTrue("stop outside viewport",bounds.top>=0&&bounds.bottom<=720);
            ScrollView scroll=(ScrollView)((ViewGroup)root(a)).getChildAt(0);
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
            android.graphics.Paint paint=new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);paint.setColor(AppUi.INK);paint.setTextSize(36);
            canvas.drawText("LAYOUT TEST FRAME",65,360,paint);paint.setTextSize(28);canvas.drawText("Not a remote device",65,420,paint);
            java.io.ByteArrayOutputStream encoded=new java.io.ByteArrayOutputStream();bitmap.compress(Bitmap.CompressFormat.JPEG,90,encoded);bitmap.recycle();
            frames.get().onFrame(encoded.toByteArray());Shadows.shadowOf(android.os.Looper.getMainLooper()).idle();
            var apply=ViewerActivity.class.getDeclaredMethod("applyControl",String.class);apply.setAccessible(true);
            ScrollView scroll=(ScrollView)((ViewGroup)root(a)).getChildAt(0);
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
            assertEquals("Network connection needed",((TextView)field(a,"sessionStatus")).getText().toString());
            assertFalse(((Button)field(a,"sendChat")).isEnabled());
            ((Button)field(a,"endViewing")).performClick();assertTrue(a.isFinishing());
        }
    }
    // The emulator journey (scripts/android-control-acceptance.py) recreates the
    // viewer on a 320 by 800 screen with text at 1.3. The page scrolls there, so
    // the control card starts partly below the fold and must come fully into
    // view when asked, above the fixed End viewing button.
    @Test @Config(qualifiers="w320dp-h800dp-mdpi") public void viewerControlCardReachableAtJourneySize()throws Exception{
        int width=320,height=800;
        var resources=RuntimeEnvironment.getApplication().getResources();var config=resources.getConfiguration();config.fontScale=1.3f;resources.updateConfiguration(config,null);
        mobile.SessionViewer viewer=new mobile.SessionViewer(){};
        MnetVpnService.node=new mobile.Node(){@Override public mobile.SessionViewer connectSessionWithControl(String peer,mobile.ViewerCallbacks callback,mobile.ControlCallbacks control){return viewer;}};
        try(var c=Robolectric.buildActivity(ViewerActivity.class,new Intent().putExtra("peer_ip","100.64.0.3")).setup()){
            ViewerActivity a=c.get();layout(a,width,height);
            ScrollView scroll=(ScrollView)((ViewGroup)root(a)).getChildAt(0);
            View status=(View)field(a,"controlStatus"),request=(View)field(a,"controlRequest");
            View card=(View)request.getParent();
            card.requestRectangleOnScreen(new android.graphics.Rect(0,0,card.getWidth(),card.getHeight()),true);layout(a,width,height);
            for(View part:new View[]{status,request}){
                android.graphics.Rect seen=new android.graphics.Rect();part.getDrawingRect(seen);scroll.offsetDescendantRectToMyCoords(part,seen);
                assertTrue("control card part outside the viewport",seen.top-scroll.getScrollY()>=0&&seen.bottom-scroll.getScrollY()<=scroll.getHeight());
            }
        }finally{MnetVpnService.node=null;}
    }
    @Test public void viewerStandard()throws Exception{viewer("390",390,844,1f);}
    @Test @Config(qualifiers="w320dp-h720dp-mdpi") public void viewerLargeText()throws Exception{viewer("320-large",320,720,1.6f);}
    @Test @Config(qualifiers="w740dp-h360dp-land-mdpi") public void viewerLandscape()throws Exception{viewer("740-land",740,360,1f);}

}
