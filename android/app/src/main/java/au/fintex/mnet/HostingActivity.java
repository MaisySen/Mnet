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
    private Button start, stop;
    private boolean starting;
    private Switch autoAccept;
    private boolean capturePending;
    private boolean pendingAutoAccept;

    private final BroadcastReceiver receiver = new BroadcastReceiver() {
        @Override
        public void onReceive(Context ctx, Intent intent) {
            if (HostSessionService.ACTION_STATE.equals(intent.getAction()) || HostSessionService.ACTION_LOG.equals(intent.getAction())) {
                starting = false;
                refreshHostingState();
            }
            if (HostSessionService.ACTION_LOG.equals(intent.getAction())) {
                // The service already kept the line. The broadcast says "read again".
                showLog(true);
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
        LinearLayout face = AppUi.column(this);
        face.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        int pad = AppUi.dp(this, 24);
        face.setPadding(pad, pad, pad, 0);
        TextView initial = new TextView(this);
        initial.setText(who.isEmpty() ? "?" : who.substring(0, 1).toUpperCase(java.util.Locale.ROOT));
        initial.setTextSize(28);
        initial.setTextColor(android.graphics.Color.WHITE);
        initial.setGravity(android.view.Gravity.CENTER);
        android.graphics.drawable.GradientDrawable circle = new android.graphics.drawable.GradientDrawable();
        circle.setShape(android.graphics.drawable.GradientDrawable.OVAL);
        circle.setColor(AppUi.ACCENT);
        initial.setBackground(circle);
        initial.setImportantForAccessibility(android.view.View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        face.addView(initial, new LinearLayout.LayoutParams(AppUi.dp(this, 72), AppUi.dp(this, 72)));
        sessionRequest = new AlertDialog.Builder(HostingActivity.this)
                .setTitle(who + " wants to view your screen")
                .setMessage("From " + device + ". Remote control stays off unless you allow it separately.")
                .setView(face)
                .setPositiveButton("Allow", (d, w) -> HostSessionService.answerSession(requestId, true))
                .setNegativeButton("Decline", (d, w) -> HostSessionService.answerSession(requestId, false))
                .setOnCancelListener(d -> HostSessionService.answerSession(requestId, false))
                .show();
        // Full screen: nothing else on the page competes with the answer.
        if (sessionRequest.getWindow() != null) sessionRequest.getWindow().setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT);
        watchSessionRequest(sessionRequest, requestId);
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
        Button back = AppUi.button(root, "Back to Mnet", false);
        back.setOnClickListener(v -> finish());
        AppUi.gap(root, 20);
        AppUi.heading(root, "Share my screen", 28);
        AppUi.text(root, "You choose who can view and control this phone.", 16, AppUi.MUTED, false);
        AppUi.gap(root, 24);

        LinearLayout sharing = AppUi.card(root);
        hostStatus = AppUi.text(sharing, "Not sharing", 20, AppUi.INK, true);
        // Sharing starts and stops from Android's prompt, the notification and the
        // viewer's side too. A screen reader says so when it happens.
        hostStatus.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        AppUi.gap(sharing, 8);
        sharingHint = AppUi.text(sharing, "Android will ask which screen to share. Viewers still need your approval. Avoid opening sensitive content while sharing.", 14, AppUi.MUTED, false);
        autoAccept = new Switch(this);
        autoAccept.setText("Auto-accept viewing on the next start only");
        autoAccept.setTextSize(15); autoAccept.setTextColor(AppUi.INK);
        autoAccept.setMinimumHeight(AppUi.dp(this, 56));
        autoAccept.setPadding(0, AppUi.dp(this,12), 0, AppUi.dp(this,12));
        sharing.addView(autoAccept, new LinearLayout.LayoutParams(-1,-2));
        AppUi.text(sharing, "Optional. Remote control always needs separate approval.", 13, AppUi.MUTED, false);
        start = AppUi.button(sharing, "Start hosting", true);
        start.setId(R.id.start_hosting_button);
        start.setOnClickListener(v -> {
            if (capturePending) return;
            if (MnetVpnService.currentNode() == null) {
                // Android's capture consent is single-use: do not ask for one that cannot host.
                hostStatus.setText("Connect to your network first");
                sharingHint.setText("Screen sharing needs an active Mnet connection. Go back to Mnet, connect, then start hosting.");
                return;
            }
            capturePending = true;
            refreshHostingState();
            pendingAutoAccept = autoAccept.isChecked();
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
        stop = AppUi.button(footer, "Stop", false);
        stop.setContentDescription("Stop sharing");
        stop.setTextColor(new android.content.res.ColorStateList(new int[][]{new int[]{-android.R.attr.state_enabled},new int[]{}},
                new int[]{AppUi.MUTED,android.graphics.Color.rgb(176,0,23)}));
        stop.setOnClickListener(v -> {
            stop.setEnabled(false);
            hostStatus.setText("Stopping screen sharing...");
            startService(new Intent(this, HostSessionService.class).setAction("stop"));
        });
        AppUi.gap(root, 16);

        LinearLayout controlCard = AppUi.card(root);
        AppUi.text(controlCard, "Remote control (optional)", 20, AppUi.INK, true);
        AppUi.text(controlCard, "A viewer requests control after connecting. Review that request here. You can pause or revoke control without stopping viewing.", 14, AppUi.MUTED, false);
        Button control = AppUi.button(controlCard, "Review remote control", false);
        control.setOnClickListener(v -> showControlConsent());
        AppUi.gap(controlCard, 12);
        AppUi.text(controlCard, "To allow taps and scrolling, Android also needs Mnet Accessibility enabled. Opening settings is a separate choice.", 14, AppUi.MUTED, false);
        Button accessibility = AppUi.button(controlCard, "Open accessibility settings", false);
        accessibility.setOnClickListener(v -> showAccessibilityDisclosure());
        AppUi.gap(root, 16);

        LinearLayout activity = AppUi.card(root);
        AppUi.text(activity, "Session activity", 18, AppUi.INK, true);
        log = AppUi.text(activity, "", 14, AppUi.MUTED, false);
        log.setHint("No session activity yet.");
        log.setHintTextColor(AppUi.MUTED);
        log.setMinHeight(AppUi.dp(this, 52));
        log.setTextIsSelectable(true);
        if (saved != null) {
            // Android's capture prompt is still open across a rotation, fold or
            // display change. Its one result must find the Start that owns it.
            capturePending = saved.getBoolean(STATE_CAPTURE_PENDING);
            pendingAutoAccept = saved.getBoolean(STATE_PENDING_AUTO_ACCEPT);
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
        hostStatus.setText(active && viewer != null ? viewer + " is viewing" : active ? "Screen sharing active" : capturePending ? "Waiting for screen permission" : starting ? "Starting screen sharing..." : "Not sharing");
        sharingHint.setText(active ? "Approved viewers can see your screen. Stop hosting before opening sensitive content." : "Android will ask which screen to share. Viewers still need your approval. Avoid opening sensitive content while sharing.");
        start.setEnabled(!active && !capturePending && !starting);
        stop.setEnabled(active || starting);
        autoAccept.setEnabled(!active && !capturePending && !starting);
    }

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
    private void showControlDecision(SessionControl.Decision decision){
        if(decision==null){new AlertDialog.Builder(this).setTitle("No control request").setMessage("The viewer must request control first using a compatible app. Viewing alone never enables input.").setPositiveButton("OK",null).show();return;}
        String session=decision.id;
        boolean allowed=decision.wasAllowed;
        // Pause before showing host controls: remote gestures must not dismiss
        // or operate the dialog that manages their own authority.
        AlertDialog dialog=new AlertDialog.Builder(this)
            .setTitle(allowed?"Revoke remote control?":"Allow remote control?")
            .setMessage(allowed?"Remote control is paused while this dialog is open. Revoke it or choose Keep control to resume. Screen viewing continues.":"Let this viewer tap and scroll on this phone for this session. Android Accessibility must also be enabled. Viewing continues if you decline. Approval ends when the session ends; you can revoke it here at any time.")
            .setPositiveButton(allowed?"Revoke control":"Allow control",(d,w)->HostSessionService.answerControl(session,!allowed))
            .setNegativeButton(allowed?"Keep control":"View only",(d,w)->{
                HostSessionService.answerControl(session,allowed);
            })
            .show();
        dialog.setOnCancelListener(d->HostSessionService.answerControl(session,false));
        dialog.setCanceledOnTouchOutside(false);
    }

    // Separate, just-in-time consent for gesture access. Declining leaves VPN,
    // viewing and screen-sharing flows available; it never opens Settings.
    void showAccessibilityDisclosure() {
        new AlertDialog.Builder(this)
                .setTitle("Remote-control accessibility access")
                .setMessage("Mnet uses Android Accessibility to let a connected viewer you approve " +
                        "tap and scroll on this phone while you are hosting a session. " +
                        "The viewer's pointer commands are sent over your private network to control the phone. " +
                        "This accessibility service does not read text or window contents, collect " +
                        "accessibility events, or type text. Screen sharing is a separate permission " +
                        "and shows your screen to the viewer. Do not share sensitive screens. " +
                        "You can stop hosting at any time and disable Mnet in Accessibility Settings. " +
                        "If you decline, remote taps and scrolling will not work; VPN and viewing " +
                        "remain available. Agree to open Android Settings? You must still choose " +
                        "whether to enable Mnet there.")
                .setPositiveButton("Agree", (d, w) -> {
                    try {
                        startActivity(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS));
                    } catch (android.content.ActivityNotFoundException missing) {
                        android.widget.Toast.makeText(this, "Open Android Settings, then Accessibility, and turn on Mnet there.", android.widget.Toast.LENGTH_LONG).show();
                    }
                })
                .setNegativeButton("Not now", (d, w) -> { })
                .show();
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        // A result is owned by one explicit pending Start. A duplicate or late
        // result after decline must not reuse a projection token or start anew.
        if (req != 42 || !capturePending) return;
        boolean autoAcceptThisHost = capturePending && pendingAutoAccept;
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
        VpnPlatform.registerPrivateReceiver(this, receiver, f);
        HostSessionService.pageInFront(true);
        starting = false;
        refreshHostingState();
        showLog(false);
        String[] missed = HostSessionService.pendingSessionRequest();
        if (missed != null) showSessionRequest(missed[0], missed[1]);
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
