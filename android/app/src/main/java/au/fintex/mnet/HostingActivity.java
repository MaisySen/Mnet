package au.fintex.mnet;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.media.projection.MediaProjectionManager;
import android.os.Bundle;
import android.provider.Settings;
import android.text.method.ScrollingMovementMethod;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.Switch;
import android.widget.TextView;

// HostingActivity starts and supervises session hosting: MediaProjection
// consent, the auto-accept switch, the per-session consent dialog, and
// a log of what the session is doing.
public class HostingActivity extends Activity {

    private TextView log, hostStatus, sharingHint;
    // The one choice before starting; not shown while sharing.
    private android.view.View beforeHeading, beforeOptions;
    private android.widget.FrameLayout badge;
    private Button start, stop;
    private boolean starting;
    private Switch autoAccept;
    private boolean capturePending;
    private boolean pendingAutoAccept;

    private final BroadcastReceiver receiver = new BroadcastReceiver() {
        @Override
        public void onReceive(Context ctx, Intent intent) {
            if (HostSessionService.ACTION_SHARING.equals(intent.getAction())) refreshHostingState();
            if (HostSessionService.ACTION_STATE.equals(intent.getAction()) || HostSessionService.ACTION_LOG.equals(intent.getAction())) {
                starting = false;
                refreshHostingState();
            }
            if (HostSessionService.ACTION_LOG.equals(intent.getAction())) {
                // The service already kept the line. The broadcast says "read again".
                showLog(true);
            } else if (HostSessionService.ACTION_CONTROL_ASK.equals(intent.getAction())) {
                // Someone asks for control: the question opens by itself.
                showControlConsent();
            } else if (HostSessionService.ACTION_ASK.equals(intent.getAction())) {
                showSessionRequest(intent.getStringExtra(HostSessionService.EXTRA_PEER),
                        intent.getStringExtra(HostSessionService.EXTRA_REQUEST));
            }
        }
    };

    private AlertDialog sessionRequest;
    private String sessionRequestId;

    // One dialog per exact request, whether it arrived live or while this page was away.
    private void showSessionRequest(String peer, String requestId) {
        if (!HostSessionService.consentPending(requestId)) return;
        if (requestId.equals(sessionRequestId) && sessionRequest != null && sessionRequest.isShowing()) return;
        sessionRequestId = requestId;
        // The person by the name they know them by, from the network map.
        String who = People.name(peer), device = People.device(peer);
        String workspace = getSharedPreferences("mnet", MODE_PRIVATE).getString(MultiesClient.WORKSPACE_KEY, "");
        String asks = who + " wants to see your screen";
        // A page of its own: whose app asks at the top, the person and the question in
        // the middle, and the answers at the foot.
        LinearLayout from = AppUi.row(this);
        from.setGravity(android.view.Gravity.CENTER);
        from.setPadding(0, AppUi.dp(this, 16), 0, 0);
        from.addView(AppUi.mnetMark(this, 24));
        TextView app = new TextView(this);
        app.setText("Mnet");
        app.setTextSize(16);
        app.setTextColor(AppUi.MUTED);
        app.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        LinearLayout.LayoutParams al = new LinearLayout.LayoutParams(-2, -2);
        al.setMarginStart(AppUi.dp(this, 10));
        from.addView(app, al);
        LinearLayout page = AppUi.column(this);
        page.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        int pad = AppUi.dp(this, 20);
        page.setPadding(pad, pad, pad, pad);
        android.widget.FrameLayout ring = new android.widget.FrameLayout(this);
        android.graphics.drawable.GradientDrawable halo = new android.graphics.drawable.GradientDrawable();
        halo.setShape(android.graphics.drawable.GradientDrawable.OVAL);
        halo.setColor(AppUi.ACCENT_SOFT);
        ring.setBackground(halo);
        TextView face = AppUi.avatar(this, who, People.colourKey(peer), 112);
        face.setTextSize(44);
        ring.addView(face, new android.widget.FrameLayout.LayoutParams(AppUi.dp(this, 112), AppUi.dp(this, 112), android.view.Gravity.CENTER));
        ring.setImportantForAccessibility(android.view.View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        LinearLayout.LayoutParams rl = new LinearLayout.LayoutParams(AppUi.dp(this, 128), AppUi.dp(this, 128));
        rl.bottomMargin = AppUi.dp(this, 24);
        page.addView(ring, rl);
        TextView question = AppUi.text(page, asks, 24, AppUi.INK, true);
        question.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        if (android.os.Build.VERSION.SDK_INT >= 28) question.setAccessibilityHeading(true);
        TextView whence = AppUi.text(page, workspace.isEmpty() ? device : device + " \u00b7 " + workspace, 16, AppUi.MUTED, false);
        whence.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        ((LinearLayout.LayoutParams) whence.getLayoutParams()).topMargin = AppUi.dp(this, 8);
        TextView only = new TextView(this);
        only.setText(who + " can see your screen but can't control it.");
        only.setTextSize(15);
        only.setTextColor(AppUi.MUTED);
        only.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        only.setLineSpacing(AppUi.dp(this, 3), 1f);
        only.setBackground(AppUi.shape(this, AppUi.SURFACE, 0));
        only.setPadding(AppUi.dp(this, 16), AppUi.dp(this, 12), AppUi.dp(this, 16), AppUi.dp(this, 12));
        LinearLayout.LayoutParams ol = new LinearLayout.LayoutParams(-2, -2);
        ol.topMargin = AppUi.dp(this, 22);
        page.addView(only, ol);
        sessionRequest = new AlertDialog.Builder(HostingActivity.this)
                .setCustomTitle(from)
                .setView(page)
                .setPositiveButton("Allow", (d, w) -> HostSessionService.answerSession(requestId, true))
                .setNegativeButton("Decline", (d, w) -> HostSessionService.answerSession(requestId, false))
                .setOnCancelListener(d -> HostSessionService.answerSession(requestId, false))
                .show();
        // The window's title is what a screen reader says first; the page shows it large instead.
        sessionRequest.setTitle(asks);
        // Full screen: nothing else on the page competes with the answer.
        android.view.Window window = sessionRequest.getWindow();
        if (window != null) {
            window.setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT);
            window.setBackgroundDrawable(new android.graphics.drawable.ColorDrawable(AppUi.CANVAS));
        }
        AppUi.answers(sessionRequest, AppUi.PRIMARY);
        HomeCards.guardTaps(sessionRequest);
        fillScreen(sessionRequest);
        watchSessionRequest(sessionRequest, requestId);
    }

    // The dialog's own panels fill the screen: the answers keep their full height
    // at the foot, and the page sits in the middle of the space above them.
    // Where Android lays a dialog out differently, the page simply starts at the top.
    private void fillScreen(AlertDialog dialog) {
        android.view.View holder = dialog.findViewById(android.R.id.custom);
        Button yes = dialog.getButton(AlertDialog.BUTTON_POSITIVE);
        if (holder == null || yes == null || !(holder.getParent() instanceof ViewGroup)) return;
        ViewGroup panel = (ViewGroup) holder.getParent();
        if (!(panel.getParent() instanceof ViewGroup) || !(yes.getParent() instanceof ViewGroup)) return;
        ViewGroup body = (ViewGroup) panel.getParent();
        ViewGroup bar = (ViewGroup) yes.getParent();
        android.view.View buttons = bar.getParent() instanceof android.view.View ? (android.view.View) bar.getParent() : bar;
        if (body.getLayoutParams() != null) body.getLayoutParams().height = ViewGroup.LayoutParams.MATCH_PARENT;
        // The answers' full height, as they lay out across the screen.
        bar.measure(android.view.View.MeasureSpec.makeMeasureSpec(getResources().getDisplayMetrics().widthPixels, android.view.View.MeasureSpec.AT_MOST),
                android.view.View.MeasureSpec.makeMeasureSpec(0, android.view.View.MeasureSpec.UNSPECIFIED));
        buttons.setMinimumHeight(Math.max(AppUi.dp(this, 84), bar.getMeasuredHeight() + buttons.getPaddingTop() + buttons.getPaddingBottom()));
        if (holder.getLayoutParams() instanceof android.widget.FrameLayout.LayoutParams) {
            ((android.widget.FrameLayout.LayoutParams) holder.getLayoutParams()).gravity = android.view.Gravity.CENTER_VERTICAL;
        }
        body.requestLayout();
    }

    // A request ends without an answer from here too: the wait runs out, the
    // viewer goes, or sharing stops. Its question must not stay on screen, where
    // answering it would do nothing.
    private void watchSessionRequest(AlertDialog dialog, String requestId) {
        dialog.getWindow().getDecorView().postDelayed(new Runnable() {
            @Override public void run() {
                if (!dialog.isShowing()) return;
                if (HostSessionService.consentPending(requestId)) {
                    dialog.getWindow().getDecorView().postDelayed(this, 1000);
                } else {
                    dialog.dismiss();
                }
            }
        }, 1000);
    }

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        LinearLayout footer = AppUi.column(this);
        LinearLayout root = AppUi.screen(this, footer);
        // Back, and the page's name.
        LinearLayout bar = AppUi.row(this);
        root.addView(bar, new LinearLayout.LayoutParams(-1, -2));
        android.widget.ImageButton back = AppUi.iconButton(this, R.drawable.ic_back, "Back to Mnet");
        back.setOnClickListener(v -> finish());
        bar.addView(back);
        TextView title = new TextView(this);
        title.setText(MainActivity.SHOW_MY_SCREEN);
        title.setTextSize(24);
        title.setTextColor(AppUi.INK);
        title.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        if (android.os.Build.VERSION.SDK_INT >= 28) title.setAccessibilityHeading(true);
        LinearLayout.LayoutParams tl = new LinearLayout.LayoutParams(0, -2, 1);
        tl.setMarginStart(AppUi.dp(this, 12));
        bar.addView(title, tl);

        // What is happening now: a picture, one line, and what to know.
        LinearLayout hero = AppUi.column(this);
        hero.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        hero.setPadding(0, AppUi.dp(this, 20), 0, AppUi.dp(this, 4));
        root.addView(hero, new LinearLayout.LayoutParams(-1, -2));
        badge = AppUi.badge(this, R.drawable.ic_cast, AppUi.TONE_ACCENT);
        hero.addView(badge);
        hostStatus = AppUi.text(hero, "Not sharing", 22, AppUi.INK, true);
        hostStatus.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        ((LinearLayout.LayoutParams) hostStatus.getLayoutParams()).topMargin = AppUi.dp(this, 16);
        // Sharing starts and stops from Android's prompt, the notification and the
        // viewer's side too. A screen reader says so when it happens.
        hostStatus.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        sharingHint = AppUi.text(hero, "Android will ask which screen to share. Viewers still need your approval. Avoid opening sensitive content while sharing.", 15, AppUi.MUTED, false);
        sharingHint.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        ((LinearLayout.LayoutParams) sharingHint.getLayoutParams()).topMargin = AppUi.dp(this, 8);

        // The one choice before starting.
        beforeHeading = AppUi.section(root, "Before you start");
        LinearLayout options = AppUi.group(root);
        beforeOptions = options;
        LinearLayout option = AppUi.column(this);
        option.setPadding(AppUi.dp(this, 16), AppUi.dp(this, 6), AppUi.dp(this, 16), AppUi.dp(this, 14));
        options.addView(option, new LinearLayout.LayoutParams(-1, -2));
        autoAccept = new Switch(this);
        autoAccept.setText("Auto-accept viewing on the next start only");
        autoAccept.setTextSize(16); autoAccept.setTextColor(AppUi.INK);
        autoAccept.setMinimumHeight(AppUi.dp(this, 56));
        autoAccept.setPadding(0, AppUi.dp(this,8), 0, AppUi.dp(this,4));
        autoAccept.setSwitchPadding(AppUi.dp(this, 12));
        AppUi.styleSwitch(autoAccept);
        option.addView(autoAccept, new LinearLayout.LayoutParams(-1,-2));
        AppUi.text(option, "Optional. Remote control always needs separate approval.", 14, AppUi.MUTED, false);

        start = AppUi.button(footer, "Start sharing", AppUi.PRIMARY);
        start.setId(R.id.start_hosting_button);
        AppUi.leadIcon(start, R.drawable.ic_cast);
        start.setOnClickListener(v -> {
            if (capturePending) return;
            if (MnetVpnService.currentNode() == null) {
                // Android's capture consent is single-use: do not ask for one that cannot host.
                hostStatus.setText("Connect to your network first");
                sharingHint.setText("Sharing needs Mnet to be connected. Go back, wait for Connected, then try again.");
                return;
            }
            capturePending = true;
            refreshHostingState();
            pendingAutoAccept = autoAccept.isChecked() && !HostSessionService.inWorkspace(this);
            MediaProjectionManager mpm = getSystemService(MediaProjectionManager.class);
            try {
                startActivityForResult(mpm.createScreenCaptureIntent(), 42);
            } catch (android.content.ActivityNotFoundException missing) {
                // No prompt opened, so no result will come back to release the Start.
                capturePending = false;
                pendingAutoAccept = false;
                refreshHostingState();
                hostStatus.setText("Screen sharing is not available");
                sharingHint.setText("This device has no Android screen-sharing prompt for Mnet to open. A work profile or device policy can remove it.");
            }
        });
        // While sharing, the foot of the page is the way to stop.
        stop = AppUi.button(footer, "Stop", AppUi.DANGER_BUTTON);
        stop.setContentDescription("Stop sharing");
        stop.setFilterTouchesWhenObscured(true);
        stop.setOnClickListener(v -> {
            stop.setEnabled(false);
            hostStatus.setText("Stopping screen sharing...");
            // The session too, also one whose viewer is away, and Always allow pauses.
            startService(new Intent(this, HostSessionService.class).setAction(HostSessionService.ACTION_STOP_SHARING));
        });

        AppUi.section(root, "Remote control");
        LinearLayout controlCard = AppUi.card(root);
        AppUi.text(controlCard, "When a viewer asks for control, the question opens by itself. Here you can pause or take back control without stopping viewing.", 14, AppUi.MUTED, false);
        Button control = AppUi.button(controlCard, "Review remote control", AppUi.SECONDARY);
        control.setOnClickListener(v -> reviewControl());
        AppUi.gap(controlCard, 14);
        accessibilityText = AppUi.text(controlCard, "", 14, AppUi.MUTED, false);
        accessibilityButton = AppUi.button(controlCard, "", AppUi.SECONDARY);
        accessibilityButton.setOnClickListener(v -> {
            // Turning it on is explained and agreed to first; turning it off is done in Android's settings.
            if (!MnetAccessibilityService.switchedOn(this)) { showAccessibilityDisclosure(); return; }
            openAccessibilitySettings();
        });
        showAccessibility();

        AppUi.section(root, "Session activity");
        LinearLayout activity = AppUi.card(root);
        log = AppUi.text(activity, "", 14, AppUi.MUTED, false);
        log.setHint("No session activity yet.");
        log.setHintTextColor(AppUi.MUTED);
        log.setMinHeight(AppUi.dp(this, 48));
        log.setTextIsSelectable(true);
        AppUi.gap(root, 8);
        if (saved != null) {
            // Android's capture prompt is still open across a rotation, fold or
            // display change. Its one result must find the Start that owns it.
            capturePending = saved.getBoolean(STATE_CAPTURE_PENDING);
            // A choice saved in a network joined with an invite is not carried into a workspace.
            pendingAutoAccept = saved.getBoolean(STATE_PENDING_AUTO_ACCEPT) && !HostSessionService.inWorkspace(this);
        }
        refreshHostingState();
    }

    private static final String STATE_CAPTURE_PENDING = "capture_pending";
    private static final String STATE_PENDING_AUTO_ACCEPT = "pending_auto_accept";

    @Override
    protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        out.putBoolean(STATE_CAPTURE_PENDING, capturePending);
        out.putBoolean(STATE_PENDING_AUTO_ACCEPT, capturePending && pendingAutoAccept);
    }

    private void refreshHostingState() {
        boolean active = HostSessionService.isHosting();
        String viewer = HostSessionService.viewing();
        boolean control = HostSessionService.controlAllowed();
        long away = HostSessionService.awayUntil();
        boolean unattended = HostSessionService.unattended();
        String until = AlwaysUntil.clock(away, java.util.TimeZone.getDefault(), android.text.format.DateFormat.is24HourFormat(this));
        hostStatus.setText(active && viewer != null && away > 0 ? viewer + " is away"
                : active && viewer != null ? (control ? viewer + " has control" : viewer + " is viewing")
                : active ? "Sharing is on" : capturePending ? "Waiting for screen permission" : starting ? "Starting to share\u2026" : "Not sharing");
        boolean onHold = MultiesClient.enrolled(this) && SharingStore.view().onHold();
        sharingHint.setText(active && viewer != null && away > 0 ? "They can come back until " + until + ". Stop ends it now."
                : active && viewer != null ? (unattended ? SharingView.OPENED_WITHOUT_ASKING + ". " : "") + (control ? viewer + " can see your screen and control it. Stop when you are done."
                        : viewer + " can see your screen but can't control it.")
                : active && HostSessionService.keptForAlways() && onHold ? "Always allow is on hold until Mnet is reachable again. Until then everyone is asked, and someone here has to tap Allow."
                : active && HostSessionService.keptForAlways() ? "Screen sharing stays on for Always allow. Don't open anything private while it is on."
                : active ? "Only people you allow can see your screen. Stop before you open anything private."
                : "Android will ask which screen to share. You choose who can see it. Don't open anything private while sharing.");
        // While sharing, the page is who is viewing, one sentence and Stop.
        boolean sharing = active || starting;
        // In a workspace there is no auto-accept: Always allow is the only way in without asking.
        boolean workspace = HostSessionService.inWorkspace(this);
        if (workspace) { autoAccept.setChecked(false); pendingAutoAccept = false; }
        beforeHeading.setVisibility(sharing || workspace ? android.view.View.GONE : android.view.View.VISIBLE);
        beforeOptions.setVisibility(sharing || workspace ? android.view.View.GONE : android.view.View.VISIBLE);
        // The question for control closes once its request is answered, cancelled or ended.
        if (controlQuestion != null && controlQuestion.isShowing() && !HostSessionService.decisionOpen(controlDecision)) controlQuestion.dismiss();
        start.setEnabled(!active && !capturePending && !starting);
        stop.setEnabled(active || starting);
        // One answer at the foot of the page: Start while not sharing, Stop while sharing.
        start.setVisibility(active || starting ? android.view.View.GONE : android.view.View.VISIBLE);
        stop.setVisibility(active || starting ? android.view.View.VISIBLE : android.view.View.GONE);
        AppUi.setBadge(badge, active && viewer != null ? R.drawable.ic_eye : R.drawable.ic_cast, active ? AppUi.TONE_OK : AppUi.TONE_ACCENT);
        autoAccept.setEnabled(!active && !capturePending && !starting);
    }

    // A question about control must not stay up once its request is answered
    // elsewhere, cancelled by the viewer or ended with the session.
    private void watchControlQuestion(AlertDialog dialog,String decision){
        dialog.getWindow().getDecorView().postDelayed(new Runnable(){
            @Override public void run(){
                if(!dialog.isShowing())return;
                if(HostSessionService.decisionOpen(decision))dialog.getWindow().getDecorView().postDelayed(this,1000);
                else dialog.dismiss();
            }
        },1000);
    }

    // The tap on Review remote control.
    void reviewControl(){askedByTap=true;showControlConsent();}

    // The engine is asked off the main thread. One review at a time: a second
    // tap while it answers must not open a second dialog.
    private boolean reviewingControl;
    void showControlConsent(){
        if(reviewingControl)return;
        reviewingControl=true;
        HostSessionService.openControlDecision(decision->{
            reviewingControl=false;
            if(isFinishing()||isDestroyed()){
                // Nobody is here to decide, and control was paused for a dialog that will not be shown. Leave it off.
                if(decision!=null)HostSessionService.answerControl(decision.id,false);
                return;
            }
            showControlDecision(decision);
        });
    }
    // The open question about control, and the decision it answers.
    private AlertDialog controlQuestion;
    private String controlDecision;
    // An automatic ask that finds nothing to decide shows nothing; a tap on Review says so.
    private boolean askedByTap;
    private void showControlDecision(SessionControl.Decision decision){
        boolean byTap=askedByTap;askedByTap=false;
        if(decision==null){if(byTap)new AlertDialog.Builder(this).setTitle("No control request").setMessage("The viewer must request control first using a compatible app. Viewing alone never enables input.").setPositiveButton("OK",null).show();return;}
        String session=decision.id;
        boolean allowed=decision.wasAllowed;
        String who=HostSessionService.viewing();if(who==null||who.isEmpty())who="The viewer";
        // Pause before showing host controls: remote gestures must not dismiss
        // or operate the dialog that manages their own authority.
        AlertDialog dialog=new AlertDialog.Builder(this)
            .setTitle(allowed?"Revoke remote control?":who+" wants to control your screen")
            .setMessage(allowed?"Remote control is paused while this dialog is open. Revoke it or choose Keep control to resume. Screen viewing continues.":HostSessionService.controlWords(who))
            .setPositiveButton(allowed?"Revoke control":"Allow control",(d,w)->{
                boolean on=HostSessionService.answerControl(session,!allowed);
                // Android's Accessibility setting is asked about only now, when control is allowed and it is off.
                if(!allowed&&!on&&MnetAccessibilityService.instance()==null)showAccessibilityDisclosure();
            })
            .setNegativeButton(allowed?"Keep control":"View only",(d,w)->{
                HostSessionService.answerControl(session,allowed);
            })
            .show();
        // A sheet at the foot of the screen with its two answers side by side, as the prototype draws it.
        AppUi.sheetDialog(dialog,allowed?AppUi.DANGER_BUTTON:AppUi.PRIMARY);
        dialog.setOnCancelListener(d->HostSessionService.answerControl(session,false));
        dialog.setCanceledOnTouchOutside(false);
        // Nothing drawn over the question can tap its answers.
        dialog.getWindow().getDecorView().setFilterTouchesWhenObscured(true);
        for(int which:new int[]{AlertDialog.BUTTON_POSITIVE,AlertDialog.BUTTON_NEGATIVE}){Button b=dialog.getButton(which);if(b!=null)b.setFilterTouchesWhenObscured(true);}
        if(controlQuestion!=null&&controlQuestion.isShowing())controlQuestion.dismiss();
        controlQuestion=dialog;controlDecision=session;
        watchControlQuestion(dialog,session);
    }

    private TextView accessibilityText;
    private Button accessibilityButton;
    // What Android's Accessibility setting is now. It is changed in Settings, so it is read again on every return.
    private void showAccessibility() {
        boolean on = MnetAccessibilityService.switchedOn(this);
        accessibilityText.setText(on
                ? "Mnet Accessibility is on, so a viewer you give control can tap, swipe, type and use Back, Home, Recents and the notification shade on this phone."
                : "To let a viewer control this phone, Android also needs Mnet Accessibility turned on. Opening settings is a separate choice.");
        accessibilityButton.setText(on ? "Accessibility settings" : "Open accessibility settings");
    }

    private void openAccessibilitySettings() {
        try {
            startActivity(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS));
        } catch (android.content.ActivityNotFoundException missing) {
            android.widget.Toast.makeText(this, "Open Android Settings, then Accessibility, and turn on Mnet there.", android.widget.Toast.LENGTH_LONG).show();
        }
    }

    private AlertDialog accessibilityQuestion;
    // Separate, just-in-time consent for gesture access. Declining leaves VPN,
    // viewing and screen-sharing flows available; it never opens Settings.
    void showAccessibilityDisclosure() {
        if (accessibilityQuestion != null && accessibilityQuestion.isShowing()) return;
        AlertDialog disclosure = new AlertDialog.Builder(this)
                .setTitle("Remote-control accessibility access")
                // Short paragraphs, every fact kept (HostingActivityTest.DISCLOSURE_FACTS).
                .setMessage("Mnet uses Android Accessibility to let a viewer you approve tap, swipe, type and use Back, Home, Recents and the notification shade while you share your screen.\n\n"
                        + "The viewer's touches and typing reach this phone over your private network. "
                        + "This service does not read text or window contents or collect accessibility events.\n\n"
                        + "Typing needs Android 13 or later and goes only into the text field that is open.\n\n"
                        + "Screen sharing is a separate permission and shows your screen to the viewer, and your notifications if they open the shade. Do not share sensitive screens.\n\n"
                        + "You can stop sharing at any time and turn off Mnet in Accessibility settings.\n\n"
                        + "If you decline, a viewer cannot control this phone. The VPN and viewing remain available.\n\n"
                        + "Agree to open Android Settings? You still choose there whether to turn on Mnet.")
                .setPositiveButton("Agree", (d, w) -> openAccessibilitySettings())
                .setNegativeButton("Not now", (d, w) -> { })
                .show();
        AppUi.sheetDialog(disclosure, AppUi.PRIMARY);
        // Room between the last paragraph and the answers.
        TextView message = disclosure.findViewById(android.R.id.message);
        if (message != null) message.setPadding(message.getPaddingLeft(), message.getPaddingTop(), message.getPaddingRight(), AppUi.dp(this, 20));
        accessibilityQuestion = disclosure;
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        // A result is owned by one explicit pending Start. A duplicate or late
        // result after decline must not reuse a projection token or start anew.
        if (req != 42 || !capturePending) return;
        boolean autoAcceptThisHost = capturePending && pendingAutoAccept && !HostSessionService.inWorkspace(this);
        capturePending = false;
        pendingAutoAccept = false;
        autoAccept.setChecked(false);
        if (res == RESULT_OK && data != null) {
            Intent svc = new Intent(this, HostSessionService.class);
            svc.putExtra("resultCode", res);
            svc.putExtra("data", data);
            svc.putExtra(HostSessionService.EXTRA_AUTO_ACCEPT, autoAcceptThisHost);
            if (android.os.Build.VERSION.SDK_INT >= 26) startForegroundService(svc);
            else startService(svc);
            starting = true;
            refreshHostingState();
            append("starting screen capture");
        } else {
            starting = false;
            refreshHostingState();
            append("screen capture permission denied");
        }
    }

    // This page's own lines go into the service's log too, so that they are
    // still there after a rotation or a trip to the app being shared.
    private void append(String s) {
        HostSessionService.record(s);
        showLog(true);
    }

    // How much of the service's list this page has shown.
    private long logShown;

    // A screen reader would read a changed list from its first line each time.
    // The new lines alone are spoken. What happened while the page was away is
    // shown, and left for the person to read.
    private void showLog(boolean speakNew) {
        runOnUiThread(() -> {
            log.setText(HostSessionService.sessionLog());
            StringBuilder fresh = new StringBuilder();
            logShown = HostSessionService.recordedSince(logShown, fresh);
            if (speakNew && fresh.length() > 0) log.announceForAccessibility(fresh);
        });
    }

    @Override
    protected void onResume() {
        super.onResume();
        IntentFilter f = new IntentFilter();
        f.addAction(HostSessionService.ACTION_LOG);
        f.addAction(HostSessionService.ACTION_STATE);
        f.addAction(HostSessionService.ACTION_ASK);
        f.addAction(HostSessionService.ACTION_CONTROL_ASK);
        f.addAction(HostSessionService.ACTION_SHARING);
        VpnPlatform.registerPrivateReceiver(this, receiver, f);
        // Whether Always allow is on hold is the engine's to say: read it again.
        if (MultiesClient.enrolled(this)) SharingStore.refresh(this, error -> { if (!isFinishing()) refreshHostingState(); });
        HostSessionService.pageInFront(true);
        starting = false;
        showAccessibility();
        refreshHostingState();
        showLog(false);
        String[] missed = HostSessionService.pendingSessionRequest();
        if (missed != null) showSessionRequest(missed[0], missed[1]);
        // A request for control that came while the page was away, for example from its notification.
        else if (HostSessionService.controlAsked() && (controlQuestion == null || !controlQuestion.isShowing())) showControlConsent();
    }

    @Override
    protected void onPause() {
        unregisterReceiver(receiver);
        HostSessionService.pageInFront(false);
        super.onPause();
    }

    @Override
    protected void onDestroy() {
        // Dismissing is not an answer: the recreated page offers the same request again.
        if (sessionRequest != null) sessionRequest.dismiss();
        super.onDestroy();
    }
}
