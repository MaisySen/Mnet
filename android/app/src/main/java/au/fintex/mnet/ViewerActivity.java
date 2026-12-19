package au.fintex.mnet;

import android.app.Activity;
import android.graphics.BitmapFactory;
import android.os.Bundle;
import android.view.MotionEvent;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.TextView;

import org.json.JSONObject;

import mobile.Node;
import mobile.SessionViewer;
import mobile.ViewerCallbacks;

// ViewerActivity is the viewing side of a session: it renders the
// peer's screen, turns touches into pointer events, and carries chat.
public class ViewerActivity extends Activity {

    // The name of the person whose screen this is ("Asking Sam…"), from the
    // device list. Checked like any other text handed to this page.
    static final String EXTRA_OWNER = "peer_owner";
    // The device's own name from the list ("Sam's phone").
    static final String EXTRA_DEVICE = "peer_device";
    // How long the owner has to answer before the page says so.
    static volatile long answerWaitMillis = 30_000;
    // The device sheet confirmed the person with a fingerprint, face or PIN for
    // this device just before opening the page. Whether a dial then says so to
    // the host is decided at each dial by Verified (60 seconds, in memory only).
    static final String EXTRA_VERIFIED = "verified_for_this_device";
    // The engine's sentence when coming back is refused (mobile/resume.go).
    static final String ENDED = "The session ended.";

    private ImageView screen;
    private TextView chat, chatFeedback;
    private boolean chatSending;
    private int chatSendVersion;
    private EditText chatIn;
    private TextView controlStatus, sessionStatus, emptyScreen;
    private Button sendChat;
    private Button controlRequest;
    private Button endViewing;
    private mobile.SessionConnect pendingConnect;
    private boolean controlAllowed;
    private boolean controlPending;
    private final ViewerGate<SessionViewer> viewers = new ViewerGate<>();
    // What comes back to this session without asking again (contract-resume):
    // the host's ticket, kept in memory only, never logged or shown. Empty for a
    // host that cannot do this; each one works once.
    private String ticket = "";
    private boolean askedToVerify, inFront, away, resuming, resumeWanted;
    // When the connection was lost (elapsedRealtime), or 0. A host keeps the session
    // for 10 minutes after that; past it, trying the ticket again cannot work.
    private long lostAt;
    // A ticket kept across a recreation of this page (a dark mode switch), for the same device only.
    private static String keptPeer, keptTicket;
    private final ViewerTap taps = new ViewerTap();
    private volatile int frameW, frameH;
    // What the other phone said it takes (SessionViewer.controlInputs): live touch,
    // its Back, Home, Recents and Notifications, and typing. An older phone says
    // nothing and gets a click for each completed tap, as it always has.
    private boolean takesTouch, takesNav, takesText;
    private final TouchForwarder fingers = new TouchForwarder((json, move) -> sendInput(viewers.current(), json, move));
    // Input goes out in order, on a thread of its own. While that thread is far
    // behind (a slow link) moves are dropped: the next one says where the finger is.
    static final int INPUT_BACKLOG = 32;
    private final java.util.concurrent.atomic.AtomicInteger inputBacklog = new java.util.concurrent.atomic.AtomicInteger();
    private final java.util.concurrent.ExecutorService input = java.util.concurrent.Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "session-input");
        t.setDaemon(true);
        return t;
    });
    // The other phone's buttons and the keyboard, at the foot of the page while control is allowed.
    private LinearLayout navBar;
    private android.view.View navBack, navHome, navRecents, navNotifications, keyboardButton;
    private KeyField keys;
    private android.widget.ScrollView page;
    private int screenHeightDp;
    // The bar's height: a 48dp button and 4dp above and below.
    static final int NAV_BAR_DP = 56;

    // Screen video: what this phone decodes, and a decoder for each session. Tests give their own.
    interface Videos {
        String codecs();
        VideoDecoder decoder(VideoDecoder.Listener listener);
    }
    static final Videos HARDWARE = new Videos() {
        @Override public String codecs() { return VideoDecoder.codecs(); }
        @Override public VideoDecoder decoder(VideoDecoder.Listener listener) { return new VideoDecoder(VideoDecoder.HARDWARE, listener); }
    };
    static volatile Videos videos = HARDWARE;
    private VideoSurface video;
    // The session's decoder, made on the engine's thread at its first unit and
    // ended on this one, and the surface it draws into.
    private final Object decoding = new Object();
    private VideoDecoder decoder;
    private ViewerGate.Ticket decoderFor;
    private android.view.Surface videoSurface;
    // The video's own size, from its decoder (main thread).
    private int videoW, videoH;
    // Video units arrive on the engine's thread, many a second: how they arrive, for the quality line.
    private volatile long unitAt;
    private volatile double unitGap = -1;
    // After this many times in one session that a decoder could not show the
    // video, the screen comes as pictures. Counted under decoding, across the
    // decoders of the session's connections.
    static final int VIDEO_FAILURES = 3;
    private int videoFailures;
    // The devices whose video this phone could not show: from their next
    // connection on, for as long as the app runs, this phone asks for pictures.
    static final java.util.Set<String> picturesOnly = java.util.concurrent.ConcurrentHashMap.newKeySet();

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        peerIp = getIntent().getStringExtra("peer_ip");
        if (peerIp == null) {
            finish();
            return;
        }
        askedToVerify = getIntent().getBooleanExtra(EXTRA_VERIFIED, false);
        // The remote picture is kept out of the recent apps view.
        if (android.os.Build.VERSION.SDK_INT >= 33) setRecentsScreenshotEnabled(false);
        else getWindow().addFlags(android.view.WindowManager.LayoutParams.FLAG_SECURE);

        LinearLayout footer = AppUi.column(this);
        LinearLayout root = AppUi.screen(this, footer);
        page = (android.widget.ScrollView) root.getParent();
        shell = (LinearLayout) page.getParent();
        root.setPadding(0, 0, 0, 0);
        screenHeightDp = getResources().getConfiguration().screenHeightDp;
        // A device chosen from the list is named by the person and the device.
        // Both are checked like any other text handed to this page.
        String named = getIntent().getStringExtra("peer_name");
        if (named != null && named.matches("[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?")) peerLabel = named;
        else peerLabel = peerIp;
        // The device by the name the list shows, else its name from the
        // connection's list. Only a device reached by its typed address is
        // named by that address.
        boolean fromList = named != null && peerLabel.equals(named);
        String device = getIntent().getStringExtra(EXTRA_DEVICE);
        String listed = fromList ? People.device(named) : "";
        deviceLabel = plain(device) ? device.trim() : plain(listed) ? listed.trim() : peerLabel;
        // The person: their name from the list, else the device's.
        String owner = getIntent().getStringExtra(EXTRA_OWNER);
        String known = fromList ? People.name(named) : "";
        person = plain(owner) ? owner.trim() : plain(known) ? known.trim() : deviceLabel;

        // While the owner is asked, and after a decline or no answer: the person, one sentence, one button.
        askPage = AppUi.column(this);
        askPage.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        int pad = AppUi.dp(this, 20);
        askPage.setPadding(pad, pad, pad, pad);
        root.addView(askPage, new LinearLayout.LayoutParams(-1, -1));
        android.view.View above = new android.view.View(this);
        askPage.addView(above, new LinearLayout.LayoutParams(1, 0, 1));
        ring = new android.widget.FrameLayout(this);
        android.graphics.drawable.GradientDrawable ringShape = new android.graphics.drawable.GradientDrawable();
        ringShape.setShape(android.graphics.drawable.GradientDrawable.OVAL);
        ringShape.setColor(android.graphics.Color.TRANSPARENT);
        ringShape.setStroke(AppUi.dp(this, 2), AppUi.ACCENT_SOFT);
        ring.setBackground(ringShape);
        avatar = AppUi.avatar(this, person, person, 88);
        avatar.setTextSize(34);
        ring.addView(avatar, new android.widget.FrameLayout.LayoutParams(AppUi.dp(this, 88), AppUi.dp(this, 88), android.view.Gravity.CENTER));
        ring.setImportantForAccessibility(android.view.View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        LinearLayout.LayoutParams rl = new LinearLayout.LayoutParams(AppUi.dp(this, 124), AppUi.dp(this, 124));
        rl.bottomMargin = AppUi.dp(this, 26);
        askPage.addView(ring, rl);
        sessionStatus = AppUi.text(askPage, asking(), 24, AppUi.INK, true);
        sessionStatus.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        sessionStatus.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        if (android.os.Build.VERSION.SDK_INT >= 28) sessionStatus.setAccessibilityHeading(true);
        askSub = AppUi.text(askPage, deviceLabel, 16, AppUi.MUTED, false);
        askSub.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        ((LinearLayout.LayoutParams) askSub.getLayoutParams()).topMargin = AppUi.dp(this, 10);
        android.view.View below = new android.view.View(this);
        askPage.addView(below, new LinearLayout.LayoutParams(1, 0, 1));
        // Within reach: Cancel while asking; Ask again after a decline or no answer.
        cancelAsk = AppUi.button(footer, "Cancel", AppUi.SECONDARY);
        cancelAsk.setOnClickListener(v -> { stopViewing(); finish(); });
        askAgain = AppUi.button(footer, "Ask again", AppUi.PRIMARY);
        askAgain.setVisibility(android.view.View.GONE);
        askAgain.setOnClickListener(v -> {
            askAgain.setVisibility(android.view.View.GONE);
            answered = false;
            retryMs = 1000;
            connectWithRetry();
        });

        // Viewing: black, the picture first, and one slim bar that stays at the top
        // while the page under it scrolls, so End is always in reach.
        viewPage = AppUi.column(this);
        viewPage.setBackgroundColor(android.graphics.Color.BLACK);
        root.addView(viewPage, new LinearLayout.LayoutParams(-1, -2));
        LinearLayout bar = AppUi.row(this);
        viewBar = bar;
        bar.setBackgroundColor(android.graphics.Color.BLACK);
        bar.setMinimumHeight(AppUi.dp(this, 64));
        bar.setPadding(AppUi.dp(this, 8), AppUi.dp(this, 8), AppUi.dp(this, 8), AppUi.dp(this, 8));
        shell.addView(bar, 0, new LinearLayout.LayoutParams(-1, -2));
        endViewing = pill(bar, "End", android.graphics.Color.rgb(215, 0, 21), android.graphics.Color.WHITE);
        endViewing.setContentDescription("End viewing");
        endViewing.setOnClickListener(v->{stopViewing();finish();});
        LinearLayout middle = AppUi.column(this);
        middle.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        bar.addView(middle, new LinearLayout.LayoutParams(0, -2, 1));
        TextView vname = new TextView(this);
        vname.setText(deviceLabel);
        vname.setTextColor(android.graphics.Color.WHITE);
        vname.setTextSize(14);
        vname.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        vname.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        middle.addView(vname, new LinearLayout.LayoutParams(-1, -2));
        quality = new TextView(this);
        quality.setTextSize(12);
        quality.setTextColor(android.graphics.Color.rgb(48, 209, 88));
        quality.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        quality.setGravity(android.view.Gravity.CENTER);
        quality.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        middle.addView(quality, new LinearLayout.LayoutParams(-1, -2));
        quality.setVisibility(android.view.View.GONE);
        controlRequest = pill(bar, "Ask for control", android.graphics.Color.argb(36, 255, 255, 255), android.graphics.Color.WHITE);
        controlRequest.setEnabled(false);
        controlRequest.setOnClickListener(v->{
            SessionViewer viewer=viewers.current();if(viewer==null)return;
            boolean cancel=controlPending;
            controlAllowed=false;letGo();controlRequest.setEnabled(false);
            new Thread(()->{
                try{if(cancel)viewer.cancelControlRequest();else viewer.requestControl();}
                catch(Exception unavailable){reconnects.post(()->{if(viewers.current()==viewer)applyControl("unavailable");});}
            },"session-control").start();
        });

        picture = new android.widget.FrameLayout(this);
        picture.setBackground(AppUi.shape(this, android.graphics.Color.rgb(29,29,31), 0));
        picture.setClipToOutline(true);
        LinearLayout.LayoutParams pictureSize = new LinearLayout.LayoutParams(-1, pictureHeight(screenHeightDp));
        pictureSize.setMargins(AppUi.dp(this, 14), AppUi.dp(this, 8), AppUi.dp(this, 14), AppUi.dp(this, 8));
        viewPage.addView(picture, pictureSize);
        // Screen video draws into a surface of its own, kept to the video's shape in the
        // picture's area, centred, as FIT_CENTER shows a picture. It sits under the picture,
        // so a still (the screen went off) shows over it until the next keyframe, and it
        // stays shown meanwhile: hiding it would lose its surface.
        video = new VideoSurface(this);
        video.setContentDescription("Remote screen. Input requires the host's separate approval.");
        video.setVisibility(android.view.View.GONE);
        // The window's FLAG_SECURE does not cover a SurfaceView's own surface on older Android.
        if (android.os.Build.VERSION.SDK_INT < 33) video.setSecure(true);
        video.getHolder().addCallback(new android.view.SurfaceHolder.Callback() {
            @Override public void surfaceCreated(android.view.SurfaceHolder holder) { videoSurface(holder.getSurface()); }
            @Override public void surfaceChanged(android.view.SurfaceHolder holder, int format, int w, int h) { videoSurface(holder.getSurface()); }
            @Override public void surfaceDestroyed(android.view.SurfaceHolder holder) { videoSurface(null); }
        });
        picture.addView(video, new android.widget.FrameLayout.LayoutParams(-1, -1, android.view.Gravity.CENTER));
        screen = new ImageView(this);
        screen.setScaleType(ImageView.ScaleType.FIT_CENTER);
        screen.setContentDescription("Remote screen. Input requires the host's separate approval.");
        picture.addView(screen, new android.widget.FrameLayout.LayoutParams(-1,-1));
        emptyScreen = new TextView(this);
        emptyScreen.setText("Waiting for " + person + "'s screen\u2026");
        emptyScreen.setTextColor(android.graphics.Color.WHITE);
        emptyScreen.setTextSize(16);
        emptyScreen.setGravity(android.view.Gravity.CENTER);
        int inset=AppUi.dp(this,24);emptyScreen.setPadding(inset,inset,inset,inset);
        picture.addView(emptyScreen,new android.widget.FrameLayout.LayoutParams(-1,-1));

        // Under the picture: what control allows, in one quiet line, and the chat when asked for.
        controlStatus = new TextView(this);
        controlStatus.setText("View only. Control is unavailable until a compatible host responds.");
        controlStatus.setTextColor(android.graphics.Color.argb(184, 255, 255, 255));
        controlStatus.setTextSize(13);
        controlStatus.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        controlStatus.setPadding(AppUi.dp(this, 20), 0, AppUi.dp(this, 20), AppUi.dp(this, 4));
        controlStatus.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        viewPage.addView(controlStatus, new LinearLayout.LayoutParams(-1, -2));
        Button chatToggle = pill(viewPage, "Open session chat", android.graphics.Color.TRANSPARENT, android.graphics.Color.rgb(94, 164, 255));
        ((LinearLayout.LayoutParams) chatToggle.getLayoutParams()).gravity = android.view.Gravity.CENTER_HORIZONTAL;
        LinearLayout chatPanel = AppUi.card(viewPage);
        LinearLayout.LayoutParams cl = (LinearLayout.LayoutParams) chatPanel.getLayoutParams();
        cl.setMargins(AppUi.dp(this, 14), 0, AppUi.dp(this, 14), AppUi.dp(this, 14));
        chatPanel.setVisibility(android.view.View.GONE);
        chatToggle.setOnClickListener(v -> {
            boolean open = chatPanel.getVisibility() != android.view.View.VISIBLE;
            chatPanel.setVisibility(open ? android.view.View.VISIBLE : android.view.View.GONE);
            chatToggle.setText(open ? "Hide session chat" : "Open session chat");
        });
        chat = AppUi.text(chatPanel, "", 14, AppUi.MUTED, false);
        chat.setMaxLines(6);
        chat.setTextIsSelectable(true);
        chat.setMovementMethod(new android.text.method.ScrollingMovementMethod());
        TextView chatLabel = AppUi.text(chatPanel, "Message", 14, AppUi.INK, true);
        chatIn = new EditText(this);
        chatIn.setId(android.view.View.generateViewId());
        chatLabel.setLabelFor(chatIn.getId());
        chatIn.setHint("Message the other device");
        AppUi.input(chatIn);
        chatIn.setTextSize(16);chatIn.setTextColor(AppUi.INK);chatIn.setHintTextColor(AppUi.MUTED);
        chatIn.setMinHeight(AppUi.dp(this,52));
        chatIn.setMaxLines(4);
        chatIn.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_FLAG_CAP_SENTENCES | android.text.InputType.TYPE_TEXT_FLAG_MULTI_LINE);
        chatPanel.addView(chatIn, new LinearLayout.LayoutParams(-1,-2));
        sendChat = AppUi.button(chatPanel, "Send message", AppUi.SECONDARY);
        sendChat.setEnabled(false);
        chatFeedback = AppUi.text(chatPanel, "Messages are available while this session is connected.", 13, AppUi.MUTED, false);
        chatFeedback.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        sendChat.setOnClickListener(v -> {
            if (chatSending || userClosed) return;
            final String draft = chatIn.getText().toString();
            final String text = draft.trim();
            final SessionViewer viewer = viewers.current();
            if (text.isEmpty()) { chatIn.setError("Enter a message"); chatIn.requestFocus(); return; }
            if (viewer == null) { chatFeedback.setText("Session disconnected. Your draft is kept."); return; }
            chatSending=true;sendChat.setEnabled(false);chatFeedback.setText("Sending message...");
            final int version=++chatSendVersion;
            new Thread(() -> {
                boolean sent=false;
                try { viewer.sendChat(text);sent=true; } catch (Exception ignored) { }
                final boolean completed=sent;
                runOnUiThread(() -> {
                    if(userClosed || version!=chatSendVersion || viewer!=viewers.current())return;
                    chatSending=false;sendChat.setEnabled(true);
                    if(completed){
                        if(chatIn.getText().toString().equals(draft))chatIn.setText("");
                        chatFeedback.setText("Message queued. Delivery is not confirmed.");
                    }else{
                        chatFeedback.setText("Could not confirm send. Draft kept. Check chat before retrying.");
                    }
                });
            },"session-chat-send").start();
        });

        // At the foot of the page, as on the phone itself, while control is allowed: its
        // Back, Home, Recents and Notifications for a phone that takes them, and the
        // keyboard for one that takes typing. Fixed under the page, so always in reach.
        navBar = AppUi.row(this);
        navBar.setGravity(android.view.Gravity.CENTER);
        navBar.setBackgroundColor(android.graphics.Color.BLACK);
        navBar.setPadding(AppUi.dp(this, 8), AppUi.dp(this, 4), AppUi.dp(this, 8), AppUi.dp(this, 4));
        navBar.setVisibility(android.view.View.GONE);
        shell.addView(navBar, shell.indexOfChild(page) + 1, new LinearLayout.LayoutParams(-1, -2));
        navBack = navButton(R.drawable.ic_back, "Back", () -> sendNav("back"));
        navHome = navButton(R.drawable.ic_home, "Home", () -> sendNav("home"));
        navRecents = navButton(R.drawable.ic_recents, "Recents", () -> sendNav("recents"));
        navNotifications = navButton(R.drawable.ic_bell, "Notifications", () -> sendNav("notifications"));
        keyboardButton = navButton(R.drawable.ic_keyboard, "Keyboard", () -> {
            if (keys.hasFocus()) closeKeyboard();
            else openKeyboard();
        });
        keys = new KeyField(this, new KeyField.Keys() {
            @Override public void text(String typed) { sendText(typed); }
            @Override public void key(String name) { sendKey(name); }
            @Override public void closed() { closeKeyboard(); }
        });
        keys.setOnFocusChangeListener((v, focused) -> {
            if (!focused) {
                // A word still being composed goes as it is.
                keys.finish();
                keys.setVisibility(android.view.View.INVISIBLE);
            }
            fitPicture();
        });
        navBar.addView(keys, new LinearLayout.LayoutParams(1, 1));
        // The keyboard takes part of the page: while typing, the picture fits in what is left.
        page.addOnLayoutChangeListener((v, left, top, right, bottom, oldLeft, oldTop, oldRight, oldBottom) -> {
            if (bottom - top != oldBottom - oldTop) v.post(this::fitPicture);
        });
        showPage();

        android.view.View.OnTouchListener touch = (v, ev) -> {
            // A phone that takes live touch: every finger goes as it moves.
            if (liveTouch()) return forward(v, ev);
            SessionViewer viewer = viewers.current();
            if (viewer == null || frameW <= 0 || frameH <= 0 || !controlAllowed) { taps.cancel(); return true; }
            float slop = android.view.ViewConfiguration.get(this).getScaledTouchSlop();
            if (ev.getPointerCount() != 1) { taps.cancel(); return true; }
            // Map view coordinates into frame coordinates. FIT_CENTER
            // letterboxes the frame, so scale by the fitted rect, not
            // the raw view.
            int fw = frameW, fh = frameH;
            float[] at = TouchForwarder.toFrame(ev.getX(), ev.getY(), v.getWidth(), v.getHeight(), fw, fh);
            if (at == null) { taps.cancel(); return true; }
            float sx = at[0], sy = at[1];
            if (sx < 0 || sy < 0 || sx >= fw || sy >= fh) {
                taps.cancel();
                return true; // touch in the letterbox margin
            }
            switch (ev.getActionMasked()) {
                case MotionEvent.ACTION_DOWN:
                    taps.down(ev.getX(), ev.getY());
                    return true;
                case MotionEvent.ACTION_MOVE:
                    taps.move(ev.getX(), ev.getY(), slop);
                    return true;
                case MotionEvent.ACTION_UP:
                    if (!taps.up(ev.getX(), ev.getY(), slop)) return true;
                    break;
                default:
                    taps.cancel();
                    return true;
            }
            // Only a completed tap is supported; never inject on finger-down.
            String action = "click";
            String json = String.format(java.util.Locale.US,
                    "{\"kind\":\"pointer\",\"x\":%d,\"y\":%d,\"button\":\"left\",\"action\":\"%s\"}",
                    (int) sx, (int) sy, action);
            sendInput(viewer, json, false);
            return true;
        };
        screen.setOnTouchListener(touch);
        // While video shows the picture is hidden and a finger lands on the video,
        // mapped the same way: the video's size is the frame's (onSize).
        video.setOnTouchListener(touch);

        String kept = takeKept(peerIp);
        if (!kept.isEmpty()) {
            // The same session, after this page was made again: come back to it, never ask again by itself.
            answered = true;
            ticket = kept;
            showPage();
            comeBack();
        } else {
            connectWithRetry();
        }
        reconnects.postDelayed(rate, 2000);
    }

    // A host keeps a session for a viewer who is away for 10 minutes; a ticket kept longer is no use.
    static final long KEPT_MS = 10 * 60_000L;
    private static long keptAt;

    private static synchronized String takeKept(String peer) {
        boolean fresh = android.os.SystemClock.elapsedRealtime() - keptAt < KEPT_MS;
        String t = fresh && peer != null && peer.equals(keptPeer) && keptTicket != null ? keptTicket : "";
        forgetKept();
        return t;
    }

    private static synchronized void keep(String peer, String t) {
        keptPeer = peer;
        keptTicket = t;
        keptAt = android.os.SystemClock.elapsedRealtime();
    }

    static synchronized void forgetKept() {
        keptPeer = null;
        keptTicket = null;
    }

    private android.widget.FrameLayout picture;

    private int pictureHeight(int screenHeightDp) {
        // The picture fills the page under the slim bar (64dp), with the one quiet
        // line and the chat button under it (86dp with the margins), and above the
        // bar at the foot while it shows.
        int foot = navBar != null && navBar.getVisibility() == android.view.View.VISIBLE ? NAV_BAR_DP : 0;
        return AppUi.dp(this, Math.max(200, screenHeightDp - 150 - foot));
    }

    // The manifest keeps this Activity across rotation, folding and window
    // resizing. Recreating it would close the session, and the host would have
    // to approve viewing and control again. Only the picture height depends on
    // the window; a pending tap and a finger down belong to the old geometry.
    @Override
    public void onConfigurationChanged(android.content.res.Configuration config) {
        super.onConfigurationChanged(config);
        if (picture == null) return;
        screenHeightDp = config.screenHeightDp;
        fitPicture();
        letGo();
    }

    // A finger cannot stay down on the other phone while this page is not in front.
    @Override
    protected void onPause() {
        letGo();
        super.onPause();
    }

    // Reconnect state: a dropped session redials with capped backoff
    // until the user leaves; the host's fresh keyframe restores the
    // picture without any viewer state.
    private String peerIp, peerLabel, person, deviceLabel;
    private LinearLayout shell, askPage, viewPage, viewBar;
    private android.widget.FrameLayout ring;
    private TextView avatar, askSub;

    // Printable, one line, not too long: names from the list are shown as titles.
    private static boolean plain(String s) {
        return s != null && s.trim().length() > 0 && s.length() <= 64 && s.codePoints().noneMatch(c -> Character.isISOControl(c)
                || Character.getType(c) == Character.FORMAT);
    }

    // A rounded pill button of the viewer's bar.
    private Button pill(LinearLayout parent, String label, int fill, int text) {
        Button b = new Button(this);
        b.setText(label);
        b.setAllCaps(false);
        b.setTextSize(15);
        b.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        b.setTextColor(new android.content.res.ColorStateList(new int[][]{new int[]{-android.R.attr.state_enabled}, new int[]{}},
                new int[]{android.graphics.Color.argb(150, 255, 255, 255), text}));
        android.graphics.drawable.GradientDrawable g = new android.graphics.drawable.GradientDrawable();
        g.setColor(fill);
        g.setCornerRadius(AppUi.dp(this, 24));
        b.setBackground(g);
        b.setMinHeight(AppUi.dp(this, 48)); b.setMinimumHeight(AppUi.dp(this, 48));
        b.setMinWidth(AppUi.dp(this, 48)); b.setMinimumWidth(AppUi.dp(this, 48));
        b.setPadding(AppUi.dp(this, 16), 0, AppUi.dp(this, 16), 0);
        parent.addView(b, new LinearLayout.LayoutParams(-2, -2));
        return b;
    }

    // A round 48dp button of the bar at the foot: an icon, with its name for TalkBack.
    private android.widget.ImageButton navButton(int icon, String label, Runnable action) {
        android.widget.ImageButton b = new android.widget.ImageButton(this);
        b.setImageResource(icon);
        b.setImageTintList(android.content.res.ColorStateList.valueOf(android.graphics.Color.WHITE));
        b.setScaleType(ImageView.ScaleType.CENTER);
        b.setContentDescription(label);
        if (android.os.Build.VERSION.SDK_INT >= 26) b.setTooltipText(label);
        android.graphics.drawable.GradientDrawable fill = new android.graphics.drawable.GradientDrawable();
        fill.setShape(android.graphics.drawable.GradientDrawable.OVAL);
        fill.setColor(android.graphics.Color.argb(36, 255, 255, 255));
        b.setBackground(new android.graphics.drawable.RippleDrawable(
                android.content.res.ColorStateList.valueOf(android.graphics.Color.argb(80, 255, 255, 255)), fill, null));
        b.setMinimumWidth(AppUi.dp(this, 48));
        b.setMinimumHeight(AppUi.dp(this, 48));
        LinearLayout.LayoutParams size = new LinearLayout.LayoutParams(AppUi.dp(this, 48), AppUi.dp(this, 48));
        size.setMargins(AppUi.dp(this, 6), 0, AppUi.dp(this, 6), 0);
        navBar.addView(b, size);
        b.setOnClickListener(v -> action.run());
        return b;
    }

    // ---- Live touch, navigation and typing ----------------------------------

    // Fingers go live while control is allowed, to a phone that takes touch, once there is a picture to map them through.
    private boolean liveTouch() {
        return controlAllowed && takesTouch && viewers.current() != null && frameW > 0 && frameH > 0;
    }

    // Every finger on the picture, as it goes down, moves and lifts. A finger that
    // lands on the picture keeps the page from scrolling under it, so a swipe on the
    // other phone is a swipe there; one that lands on a bar beside it starts nothing.
    private boolean forward(android.view.View v, MotionEvent ev) {
        long now = android.os.SystemClock.uptimeMillis();
        fingers.geometry(v.getWidth(), v.getHeight(), frameW, frameH, now);
        int i = ev.getActionIndex();
        switch (ev.getActionMasked()) {
            case MotionEvent.ACTION_DOWN:
            case MotionEvent.ACTION_POINTER_DOWN:
                if (fingers.down(ev.getPointerId(i), ev.getX(i), ev.getY(i), now) && v.getParent() != null) {
                    v.getParent().requestDisallowInterceptTouchEvent(true);
                }
                break;
            case MotionEvent.ACTION_MOVE:
                for (int p = 0; p < ev.getPointerCount(); p++) fingers.move(ev.getPointerId(p), ev.getX(p), ev.getY(p), now);
                break;
            case MotionEvent.ACTION_UP:
            case MotionEvent.ACTION_POINTER_UP:
                fingers.up(ev.getPointerId(i), ev.getX(i), ev.getY(i), now);
                break;
            case MotionEvent.ACTION_CANCEL:
                fingers.cancel(now);
                break;
            default:
                break;
        }
        wake();
        return true;
    }

    // Every finger lets go on the other phone, and a tap in progress is no tap:
    // control ended, the page turned or went behind another, or the picture changed.
    private void letGo() {
        taps.cancel();
        fingers.cancel(android.os.SystemClock.uptimeMillis());
        wake();
    }

    // A move held back for its turn, or a finger held still saying where it is again.
    private final Runnable fingerTick = new Runnable() {
        @Override public void run() {
            fingers.tick(android.os.SystemClock.uptimeMillis());
            wake();
        }
    };

    private void wake() {
        reconnects.removeCallbacks(fingerTick);
        long at = fingers.nextAt();
        if (at != Long.MAX_VALUE && !userClosed) reconnects.postAtTime(fingerTick, at);
    }

    private void sendInput(SessionViewer viewer, String json, boolean move) {
        if (viewer == null || json == null) return;
        if (move && inputBacklog.get() >= INPUT_BACKLOG) return;
        inputBacklog.incrementAndGet();
        try {
            input.execute(() -> {
                try {
                    viewer.sendInputJSON(json);
                } catch (Exception refused) {
                    // Control ended, or the session did: nothing to do.
                } finally {
                    inputBacklog.decrementAndGet();
                }
            });
        } catch (java.util.concurrent.RejectedExecutionException closed) {
            inputBacklog.decrementAndGet();
        }
    }

    // What the other phone takes, as it said last. An older phone says nothing, and takes taps.
    private void readInputs() {
        String said = "";
        SessionViewer viewer = viewers.current();
        if (viewer != null) {
            try {
                String list = viewer.controlInputs();
                if (list != null) said = list;
            } catch (Exception unknown) {
                // Nothing known: taps only.
            }
        }
        takesTouch = takesNav = takesText = false;
        for (String one : said.split(",")) {
            switch (one.trim()) {
                case "touch": takesTouch = true; break;
                case "nav": takesNav = true; break;
                case "text": takesText = true; break;
                default: break;
            }
        }
    }

    // The bar at the foot, while viewing with control allowed: the buttons the other phone takes.
    private void showInputs() {
        if (navBar == null) return;
        boolean on = answered && !userClosed && controlAllowed;
        boolean nav = on && takesNav, text = on && takesText;
        for (android.view.View b : new android.view.View[]{navBack, navHome, navRecents, navNotifications}) {
            b.setVisibility(nav ? android.view.View.VISIBLE : android.view.View.GONE);
        }
        keyboardButton.setVisibility(text ? android.view.View.VISIBLE : android.view.View.GONE);
        int shown = nav || text ? android.view.View.VISIBLE : android.view.View.GONE;
        if (navBar.getVisibility() == shown) return;
        navBar.setVisibility(shown);
        fitPicture();
    }

    private void sendNav(String key) {
        SessionViewer viewer = viewers.current();
        if (!controlAllowed || !takesNav || viewer == null) return;
        try {
            sendInput(viewer, new JSONObject().put("kind", "nav").put("key", key).toString(), false);
        } catch (org.json.JSONException impossible) {
            // Plain strings always make JSON.
        }
    }

    // Typed text, in parts the other phone takes at once (RemoteKeys.MAX_TEXT), never splitting a character.
    private void sendText(String typed) {
        SessionViewer viewer = viewers.current();
        if (!controlAllowed || !takesText || viewer == null || typed == null) return;
        for (int from = 0; from < typed.length(); ) {
            int to = Math.min(typed.length(), from + RemoteKeys.MAX_TEXT);
            if (to < typed.length() && Character.isHighSurrogate(typed.charAt(to - 1))) to--;
            try {
                sendInput(viewer, new JSONObject().put("kind", "key").put("text", typed.substring(from, to)).toString(), false);
            } catch (org.json.JSONException impossible) {
                return;
            }
            from = to;
        }
    }

    // Enter or Backspace.
    private void sendKey(String name) {
        SessionViewer viewer = viewers.current();
        if (!controlAllowed || !takesText || viewer == null) return;
        try {
            sendInput(viewer, new JSONObject().put("kind", "key").put("key", name).toString(), false);
        } catch (org.json.JSONException impossible) {
            // Plain strings always make JSON.
        }
    }

    // The soft keyboard, on the field that sends what it types; the picture comes into view over it.
    private void openKeyboard() {
        if (!controlAllowed || !takesText || viewers.current() == null) return;
        keys.setVisibility(android.view.View.VISIBLE);
        if (!keys.requestFocus()) return;
        android.view.inputmethod.InputMethodManager imm = (android.view.inputmethod.InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
        if (imm != null) {
            imm.showSoftInput(keys, 0);
            // Android may not have the field as its input yet: once more when it has.
            keys.post(() -> { if (keys.hasFocus()) imm.showSoftInput(keys, 0); });
        }
        fitPicture();
        showPicture();
    }

    // The picture's top at the top of the page, where the keyboard leaves it in view.
    private void showPicture() {
        page.post(() -> page.smoothScrollTo(0, Math.max(0, viewPage.getTop() + picture.getTop() - AppUi.dp(this, 8))));
    }

    private void closeKeyboard() {
        if (keys == null) return;
        boolean focused = keys.hasFocus();
        android.view.inputmethod.InputMethodManager imm = (android.view.inputmethod.InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
        if (imm != null) imm.hideSoftInputFromWindow(keys.getWindowToken(), 0);
        // Not clearFocus: focus could land in the chat's field and open the keyboard there.
        if (focused) shell.requestFocus();
        keys.setVisibility(android.view.View.INVISIBLE);
    }

    // The picture fills the page under the bars; while typing, it fits in what the keyboard leaves.
    private void fitPicture() {
        if (picture == null) return;
        int want = pictureHeight(screenHeightDp);
        boolean typing = keys != null && keys.hasFocus();
        if (typing && page.getHeight() > 0) {
            want = Math.min(want, Math.max(AppUi.dp(this, 120), page.getHeight() - AppUi.dp(this, 16)));
        }
        ViewGroup.LayoutParams size = picture.getLayoutParams();
        if (size.height == want) return;
        size.height = want;
        picture.setLayoutParams(size);
        // The picture moved under any finger on it.
        letGo();
        if (typing) showPicture();
    }

    // Asking and its answers are a page with the person; viewing is the picture.
    private void showPage() {
        boolean viewing = answered && !userClosed;
        askPage.setVisibility(viewing ? android.view.View.GONE : android.view.View.VISIBLE);
        viewPage.setVisibility(viewing ? android.view.View.VISIBLE : android.view.View.GONE);
        viewBar.setVisibility(viewing ? android.view.View.VISIBLE : android.view.View.GONE);
        ((android.view.View) cancelAsk.getParent()).setVisibility(viewing ? android.view.View.GONE : android.view.View.VISIBLE);
        shell.setBackgroundColor(viewing ? android.graphics.Color.BLACK : AppUi.CANVAS);
        // The bars follow the page: black with light icons while viewing.
        int bar = viewing ? android.graphics.Color.BLACK : AppUi.CANVAS;
        getWindow().setStatusBarColor(bar);
        getWindow().setNavigationBarColor(bar);
        ContentInsets.bars(shell, getWindow(), !viewing && !AppUi.dark);
        boolean waiting = cancelAsk.getVisibility() == android.view.View.VISIBLE;
        // Asking shows a ring round the person; an answer that is no shows them grey.
        ring.getBackground().setAlpha(waiting ? 255 : 0);
        ((android.graphics.drawable.GradientDrawable) avatar.getBackground()).setColor(waiting ? AppUi.personColour(person) : AppUi.offlineGrey());
        showInputs();
    }
    private Button cancelAsk, askAgain;
    private TextView quality;
    // The owner has answered this page at least once.
    private boolean answered;
    private long lastFrameAt;
    private double frameGap = -1;

    private String asking() { return askedToVerify ? "Opening " + deviceLabel + "\u2026" : "Asking " + person + "\u2026"; }

    // No answer in time: the request ends here and the page says so.
    private boolean askClock;
    private final Runnable noAnswer = () -> {
        this.askClock = false;
        if (answered || this.userClosed || isFinishing()) return;
        endAttempt();
        settle("No answer from " + person + ".", "No screen to display.");
    };

    // How the picture is arriving, from the gaps between frames.
    private final Runnable rate = new Runnable() {
        @Override public void run() {
            if (userClosed || isFinishing()) return;
            long now = android.os.SystemClock.uptimeMillis();
            boolean viewing = frameW > 0 && viewers.current() != null;
            // Pictures, or video units, whichever came last.
            long last = Math.max(lastFrameAt, unitAt);
            double gap = unitAt > lastFrameAt ? unitGap : frameGap;
            boolean slow = viewing && (gap > 1500 || now - last > 4000);
            String words = viewing ? (slow ? "Slow" : "Good") : "";
            if (!words.contentEquals(quality.getText())) {
                quality.setText(words);
                quality.setVisibility(words.isEmpty() ? android.view.View.GONE : android.view.View.VISIBLE);
                int tone = slow ? android.graphics.Color.rgb(255, 179, 64) : android.graphics.Color.rgb(48, 209, 88);
                quality.setTextColor(tone);
                android.graphics.drawable.Drawable bars = words.isEmpty() ? null : getDrawable(R.drawable.ic_signal).mutate();
                if (bars != null) { bars.setTint(tone); bars.setBounds(0, 0, AppUi.dp(ViewerActivity.this, 14), AppUi.dp(ViewerActivity.this, 14)); }
                quality.setCompoundDrawablesRelative(bars, null, null, null);
                quality.setCompoundDrawablePadding(AppUi.dp(ViewerActivity.this, 4));
                quality.setContentDescription(words.isEmpty() ? null : "Connection " + words.toLowerCase(java.util.Locale.ROOT));
            }
            reconnects.postDelayed(this, 2000);
        }
    };

    // Ends the attempt in progress without asking again by itself.
    private void endAttempt() {
        reconnects.removeCallbacks(retryTask);
        retryPending = false;
        if (pendingConnect != null) { pendingConnect.cancel(); pendingConnect = null; }
        letGo();
        applyControl("unavailable");
        closeViewer(viewers.abandon());
        noVideo();
        frameW = frameH = 0;
        screen.setImageDrawable(null);
        sendChat.setEnabled(false);
    }

    // A decline or no answer: one sentence, and Ask again.
    private void settle(String sentence, String onPicture) {
        reconnects.removeCallbacks(noAnswer);
        askClock = false;
        answered = false;
        sessionStatus.setText(sentence);
        emptyScreen.setText(onPicture);
        emptyScreen.setVisibility(android.view.View.VISIBLE);
        cancelAsk.setVisibility(android.view.View.GONE);
        askAgain.setVisibility(android.view.View.VISIBLE);
        showPage();
        appendChat(sentence);
    }
    private final android.os.Handler reconnects = new android.os.Handler(android.os.Looper.getMainLooper());
    private volatile boolean userClosed;
    private int retryMs = 1000;

    private boolean retryPending;
    private final Runnable retryTask = () -> {
        retryPending = false;
        connectWithRetry();
    };

    // State transitions and queued callbacks run on the main thread.
    private void connectWithRetry() {
        if (userClosed || isFinishing()) return;
        ViewerGate.Ticket attempt = viewers.begin();
        if (attempt == null) return;
        sessionStatus.setText(answered ? "Reconnecting\u2026" : asking());
        emptyScreen.setVisibility(android.view.View.VISIBLE);
        emptyScreen.setText("Waiting for " + person + "'s screen\u2026");
        if (!answered) {
            cancelAsk.setVisibility(android.view.View.VISIBLE);
            showPage();
            // One clock per ask: attempts that fail fast and retry do not restart it.
            if (!askClock) {
                askClock = true;
                reconnects.postDelayed(noAnswer, answerWaitMillis);
            }
        }
        Node node=MnetVpnService.currentNode();
        if(node==null){failed(attempt,NOT_CONNECTED);return;}
        final mobile.SessionConnect connecting;
        try{connecting=node.newSessionConnect();pendingConnect=connecting;}
        catch(Exception unavailable){failed(attempt,"connection unavailable");return;}
        // True only for the dial a fingerprint, face or PIN was asked for, within its 60 seconds.
        final boolean verified = Verified.forDial(askedToVerify, android.os.SystemClock.elapsedRealtime());
        new Thread(() -> {
            try {
                SessionViewer connected = connecting.connectSessionVerified(peerIp, verified, callbacks(attempt), control(attempt));
                String fresh = ticketOf(connected);
                reconnects.post(() -> {
                    if(pendingConnect==connecting)pendingConnect=null;
                    if (!viewers.publish(attempt, connected)) {
                        closeViewer(connected);
                        return;
                    }
                    ticket = fresh;
                    retryMs = 1000;
                    answered = true;
                    reconnects.removeCallbacks(noAnswer);
                    askClock = false;
                    cancelAsk.setVisibility(android.view.View.GONE);
                    showPage();
                    sessionStatus.setText(frameW > 0 ? "Viewing screen" : "Connected. Waiting for screen...");
                    sendChat.setEnabled(!chatSending);
                    try{JSONObject state=new JSONObject(connected.controlStatus());applyControl(state.optString("state"),state.optString("reason"));}
                    catch(Exception unavailable){applyControl("unavailable");}
                    appendChat("connected to " + deviceLabel);
                });
            } catch (Exception e) {
                String why = e.getMessage() == null ? "" : e.getMessage();
                // The owner said no. That is an answer, not a failure to retry.
                boolean declined = why.endsWith("session: refused: refused");
                // Nothing is shared with this person any more: an answer too.
                boolean unshared = why.endsWith("session: refused: not allowed") || why.endsWith("This device is not shared with you.");
                // The owner's device answered and nothing there shares any more
                // (mobile/session.go errNotSharing). After viewing, that is the
                // owner having stopped sharing: an answer too. A host that only
                // closed the session, or a lost connection, is tried again.
                boolean notSharing = why.endsWith("session: not sharing");
                reconnects.post(() -> {
                    if (notSharing && answered && viewers.active(attempt)) {
                        if(pendingConnect==connecting)pendingConnect=null;
                        stoppedSharing(attempt);
                        return;
                    }
                    if (unshared && viewers.active(attempt)) {
                        if(pendingConnect==connecting)pendingConnect=null;
                        closeViewer(viewers.end(attempt));
                        applyControl("unavailable");
                        settle(person + " stopped sharing this with you.", "No screen to display.");
                        return;
                    }
                    if (declined && viewers.active(attempt)) {
                        if(pendingConnect==connecting)pendingConnect=null;
                        closeViewer(viewers.end(attempt));
                        applyControl("unavailable");
                        settle(person + " declined.", "No screen to display.");
                        return;
                    }
                    failed(attempt, "connection failed");
                });
            }
        }, "session-connect").start();
    }

    // Marks the one failure with its own screen text: Mnet itself is not connected.
    private static final String NOT_CONNECTED = "not-connected";

    private void failed(ViewerGate.Ticket attempt, String message) {
        if (!viewers.active(attempt)) return;
        if(pendingConnect!=null){pendingConnect.cancel();pendingConnect=null;}
        letGo();
        applyControl("unavailable");
        frameW = frameH = 0;
        screen.setImageDrawable(null);
        chatSendVersion++;
        if(chatSending)chatFeedback.setText("Connection interrupted. Draft kept; send is unconfirmed.");
        chatSending=false;
        sendChat.setEnabled(false);
        sessionStatus.setText(message.equals(NOT_CONNECTED) ? "Mnet is not connected" : answered ? "Connection interrupted" : asking());
        if (message.equals(NOT_CONNECTED)) askSub.setText("Mnet reconnects by itself. Try again in a moment.");
        emptyScreen.setText(message.equals(NOT_CONNECTED) ? "Mnet reconnects by itself.\nTap End to go back." : "Reconnecting to " + person + "\u2026");
        emptyScreen.setVisibility(android.view.View.VISIBLE);
        closeViewer(viewers.end(attempt));
        noVideo();
        appendChat(message);
        scheduleReconnect();
    }

    private void scheduleReconnect() {
        if (userClosed || isFinishing() || retryPending) return;
        retryPending = true;
        appendChat("reconnecting in " + (retryMs / 1000) + "s...");
        reconnects.postDelayed(retryTask, retryMs);
        retryMs = Math.min(retryMs * 2, 15000);
    }

    private ViewerCallbacks callbacks(ViewerGate.Ticket attempt) {
        return new ViewerCallbacks() {
            @Override
            public void onFrame(byte[] jpeg) {
                if (!viewers.active(attempt) || jpeg == null || jpeg.length == 0) return;
                android.graphics.Bitmap bmp = BitmapFactory.decodeByteArray(jpeg, 0, jpeg.length);
                if (bmp == null) return;
                reconnects.post(() -> {
                    if (!viewers.active(attempt)) return;
                    // In a video session a still shows over the video until the next
                    // keyframe. Without one, pictures are all there is.
                    if (!decodes(attempt)) hideVideo();
                    screen.setVisibility(android.view.View.VISIBLE);
                    if (frameW != bmp.getWidth() || frameH != bmp.getHeight()) letGo();
                    frameW = bmp.getWidth();
                    frameH = bmp.getHeight();
                    screen.setImageBitmap(bmp);
                    emptyScreen.setVisibility(android.view.View.GONE);
                    long now = android.os.SystemClock.uptimeMillis();
                    if (lastFrameAt > 0) frameGap = frameGap < 0 ? now - lastFrameAt : frameGap * 0.7 + (now - lastFrameAt) * 0.3;
                    lastFrameAt = now;
                    sessionStatus.setText("Viewing " + person);
                });
            }
            @Override
            public void onChat(String json) {
                reconnects.post(() -> {
                    if (!viewers.active(attempt)) return;
                    try {
                        JSONObject m = new JSONObject(json);
                        appendChat(m.optString("from") + ": " + m.optString("text"));
                    } catch (Exception ignored) { }
                });
            }
            @Override
            public void onClosed() {
                reconnects.post(() -> lost(attempt));
            }
            // Read once before dialling: "h264" when this phone has an AVC decoder,
            // unless it could not show this device's video before. With "" the host
            // sends pictures.
            @Override
            public String videoCodecs() {
                if (picturesOnly.contains(peerIp)) return "";
                try {
                    String listed = videos.codecs();
                    return listed == null ? "" : listed;
                } catch (RuntimeException unknown) {
                    return "";
                }
            }
            // The engine's thread, in order with onFrame, from a keyframe. The unit is
            // copied into the session's decoder; a keyframe shows the video, over any still.
            @Override
            public void onVideo(byte[] data, boolean key) {
                try {
                    if (data == null || data.length == 0 || !viewers.active(attempt)) return;
                    VideoDecoder d = decoder(attempt);
                    if (d == null) return;
                    d.queue(data, key);
                    unitArrived();
                    if (key) reconnects.post(() -> showVideo(attempt, d));
                } catch (RuntimeException ignored) {
                    // The engine cannot take one.
                }
            }
        };
    }

    // ---- Screen video -------------------------------------------------------

    // The engine's thread: this session's decoder, made at its first unit. None
    // for a session that has ended, or once the page is closed.
    private VideoDecoder decoder(ViewerGate.Ticket attempt) {
        VideoDecoder earlier, made;
        synchronized (decoding) {
            if (decoder != null && decoderFor == attempt) return decoder;
            if (userClosed || !viewers.active(attempt)) return null;
            earlier = decoder;
            VideoDecoder[] self = new VideoDecoder[1];
            made = videos.decoder((w, h) -> videoSize(attempt, self[0], w, h));
            self[0] = made;
            made.setKeyListener(() -> requestKeyFrame(attempt, self[0]));
            made.setFailureListener(() -> videoFailed(attempt, self[0]));
            decoder = made;
            decoderFor = attempt;
            keyRequestedAt = 0;
            videoFailures = 0;
            if (earlier == null && videoSurface != null) made.attach(videoSurface);
        }
        if (earlier != null) {
            // An earlier session's, if its end was missed: never two at once, and
            // it lets go of the surface before this one takes it.
            retire(earlier);
            synchronized (decoding) {
                if (decoder == made && videoSurface != null) made.attach(videoSurface);
            }
        }
        return made;
    }

    // At most one request for a keyframe in this long: a decoder that keeps failing must not make the host's encoder a stream of them.
    private static final long KEY_REQUEST_GAP_MS = 500, KEY_REASK_MS = 1000;
    private long keyRequestedAt; // System.nanoTime, under decoding; 0 before the first

    // A decoder's thread: it lost the picture. The host is asked for a keyframe on a thread of its own,
    // as taps are sent, and a refusal (the screen is not video, the session ended) is nothing to act on.
    private void requestKeyFrame(ViewerGate.Ticket attempt, VideoDecoder d) {
        final SessionViewer viewer = viewers.current();
        if (viewer == null || !viewers.active(attempt)) return;
        synchronized (decoding) {
            if (decoder != d) return;
            long now = System.nanoTime();
            if (keyRequestedAt != 0 && now - keyRequestedAt < KEY_REQUEST_GAP_MS * 1_000_000L) return;
            keyRequestedAt = now;
        }
        // Until a keyframe comes, ask again each KEY_REASK_MS: a request can be lost on the way or ignored.
        reconnects.postDelayed(() -> {
            if (viewers.active(attempt) && current(d) && d.waitingForKey()) requestKeyFrame(attempt, d);
        }, KEY_REASK_MS);
        new Thread(() -> {
            try {
                viewer.requestKeyFrame();
            } catch (Exception failed) {
                // The slot is not used up by a request that never left.
                synchronized (decoding) {
                    if (decoder == d) keyRequestedAt = 0;
                }
            }
        }).start();
    }

    // A decoder's thread: this phone could not decode the video. The third time
    // in a session, this device is marked for the rest of the app run, and its
    // next connection asks for pictures. This connection is left alone: it
    // keeps what it can show, and is never dropped or reconnected for this.
    private void videoFailed(ViewerGate.Ticket attempt, VideoDecoder d) {
        synchronized (decoding) {
            if (decoder != d || ++videoFailures < VIDEO_FAILURES) return;
        }
        picturesOnly.add(peerIp);
    }

    private boolean decodes(ViewerGate.Ticket attempt) {
        synchronized (decoding) {
            return decoder != null && decoderFor == attempt;
        }
    }

    private boolean current(VideoDecoder d) {
        synchronized (decoding) {
            return d != null && decoder == d;
        }
    }

    private void unitArrived() {
        long now = android.os.SystemClock.uptimeMillis(), last = unitAt;
        if (last > 0) unitGap = unitGap < 0 ? now - last : unitGap * 0.7 + (now - last) * 0.3;
        unitAt = now;
    }

    // A keyframe: the video shows, and a still over it goes.
    private void showVideo(ViewerGate.Ticket attempt, VideoDecoder d) {
        if (!viewers.active(attempt) || !current(d) || video == null) return;
        video.setVisibility(android.view.View.VISIBLE);
        screen.setVisibility(android.view.View.INVISIBLE);
        screen.setImageDrawable(null);
        // Taps map through the video's size, and until its decoder has said it
        // (onSize) none are sent: a still's size would map them wrong.
        if (frameW != videoW || frameH != videoH) {
            letGo();
            frameW = videoW;
            frameH = videoH;
        }
        emptyScreen.setVisibility(android.view.View.GONE);
        sessionStatus.setText("Viewing " + person);
    }

    // The decoder's thread: the video's size, which taps map through while it shows.
    private void videoSize(ViewerGate.Ticket attempt, VideoDecoder d, int w, int h) {
        reconnects.post(() -> {
            if (!viewers.active(attempt) || !current(d) || video == null) return;
            videoW = w;
            videoH = h;
            video.shape(w, h);
            // A still over the video keeps its own size until the next keyframe.
            if (screen.getVisibility() == android.view.View.VISIBLE && frameW > 0) return;
            if (frameW != w || frameH != h) letGo();
            frameW = w;
            frameH = h;
        });
    }

    // The main thread: the surface the video draws into, or null when it goes.
    private void videoSurface(android.view.Surface s) {
        if (s != null && !s.isValid()) s = null;
        VideoDecoder d;
        synchronized (decoding) {
            videoSurface = s;
            d = decoder;
            if (d != null && s != null) d.attach(s);
        }
        // Returns once the codec has stopped drawing into it (bounded).
        if (d != null && s == null) d.attach(null);
    }

    // The session's decoder goes; the next session makes a fresh one.
    private void endVideo() {
        VideoDecoder d;
        synchronized (decoding) {
            d = decoder;
            decoder = null;
            decoderFor = null;
        }
        if (d != null) retire(d);
    }

    // The codec stops drawing into the surface first, a bounded wait (it takes
    // milliseconds): the surface may be about to go (the video hidden, the page
    // closing), or the next session's decoder may take it (coming back). Then
    // the decoder is released on its own thread.
    private static void retire(VideoDecoder d) {
        d.attach(null);
        d.release();
    }

    // No video: the picture is the image again.
    private void hideVideo() {
        if (video == null) return;
        screen.setVisibility(android.view.View.VISIBLE);
        videoW = videoH = 0;
        if (video.getVisibility() == android.view.View.GONE) return;
        video.setVisibility(android.view.View.GONE);
        emptyScreen.setBackgroundColor(android.graphics.Color.TRANSPARENT);
    }

    // A session ended with nothing to show: called after the gate has ended it,
    // so its engine thread cannot make another decoder.
    private void noVideo() {
        endVideo();
        hideVideo();
    }

    // The video at its own shape inside the picture's area, centred: what FIT_CENTER does for a picture.
    static final class VideoSurface extends android.view.SurfaceView {
        private int shapeW, shapeH;

        VideoSurface(android.content.Context context) { super(context); }

        void shape(int w, int h) {
            if (w == shapeW && h == shapeH) return;
            shapeW = w;
            shapeH = h;
            requestLayout();
        }

        @Override protected void onMeasure(int widthSpec, int heightSpec) {
            int maxW = MeasureSpec.getSize(widthSpec), maxH = MeasureSpec.getSize(heightSpec);
            if (shapeW <= 0 || shapeH <= 0 || maxW <= 0 || maxH <= 0) {
                super.onMeasure(widthSpec, heightSpec);
            } else if ((long) shapeW * maxH <= (long) shapeH * maxW) {
                setMeasuredDimension(Math.max(1, (int) Math.round((double) maxH * shapeW / shapeH)), maxH);
            } else {
                setMeasuredDimension(maxW, Math.max(1, (int) Math.round((double) maxW * shapeH / shapeW)));
            }
        }
    }

    /**
     * The keyboard's field, never seen: it takes what the soft keyboard types and
     * sends it on at once, keeping only a word the keyboard is still composing.
     * Nothing typed stays here, so what the keyboard deletes, and Backspace with
     * nothing here, is the other phone's, as is Enter. Nothing is saved.
     */
    static final class KeyField extends EditText {
        interface Keys {
            void text(String typed);
            void key(String name);
            // Back closed the keyboard.
            void closed();
        }

        private final Keys keys;
        private boolean flushing;

        KeyField(android.content.Context context, Keys keys) {
            super(context);
            this.keys = keys;
            // Letters go one by one rather than a word at a time, and the keyboard
            // learns nothing of what is typed into the other phone.
            setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD
                    | android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
            // An Enter key rather than an action, and never a full-screen keyboard over the picture.
            setImeOptions(android.view.inputmethod.EditorInfo.IME_ACTION_NONE | android.view.inputmethod.EditorInfo.IME_FLAG_NO_ENTER_ACTION
                    | android.view.inputmethod.EditorInfo.IME_FLAG_NO_EXTRACT_UI | android.view.inputmethod.EditorInfo.IME_FLAG_NO_FULLSCREEN
                    | android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
            setSaveEnabled(false);
            setBackground(null);
            setCursorVisible(false);
            setLongClickable(false);
            setTextColor(android.graphics.Color.TRANSPARENT);
            setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_NO);
            if (android.os.Build.VERSION.SDK_INT >= 26) setImportantForAutofill(IMPORTANT_FOR_AUTOFILL_NO);
            setVisibility(INVISIBLE);
            addTextChangedListener(new android.text.TextWatcher() {
                @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) { }
                @Override public void onTextChanged(CharSequence s, int start, int before, int count) { }
                @Override public void afterTextChanged(android.text.Editable s) { flush(); }
            });
        }

        @Override
        public android.view.inputmethod.InputConnection onCreateInputConnection(android.view.inputmethod.EditorInfo out) {
            android.view.inputmethod.InputConnection field = super.onCreateInputConnection(out);
            if (field == null) return null;
            return new android.view.inputmethod.InputConnectionWrapper(field, true) {
                // Taking the composing mark off a word changes no text: it goes now.
                @Override public boolean finishComposingText() {
                    boolean done = super.finishComposingText();
                    flush();
                    return done;
                }

                // Nothing is ever here before the cursor: what the keyboard deletes is on the other phone.
                @Override public boolean deleteSurroundingText(int before, int after) {
                    backspaces(before);
                    return true;
                }

                @Override public boolean deleteSurroundingTextInCodePoints(int before, int after) {
                    backspaces(before);
                    return true;
                }

                @Override public boolean sendKeyEvent(android.view.KeyEvent event) {
                    return named(event) || super.sendKeyEvent(event);
                }

                @Override public boolean performEditorAction(int action) {
                    flush();
                    keys.key("enter");
                    return true;
                }
            };
        }

        // A keyboard attached to this phone: its Enter and Backspace go the same way.
        @Override public boolean onKeyDown(int code, android.view.KeyEvent event) {
            return named(event) || super.onKeyDown(code, event);
        }

        @Override public boolean onKeyUp(int code, android.view.KeyEvent event) {
            return named(event) || super.onKeyUp(code, event);
        }

        @Override public boolean onKeyPreIme(int code, android.view.KeyEvent event) {
            if (code == android.view.KeyEvent.KEYCODE_BACK && event.getAction() == android.view.KeyEvent.ACTION_UP) keys.closed();
            return super.onKeyPreIme(code, event);
        }

        // Enter, and Backspace with nothing here, are the other phone's, their key up too.
        private boolean named(android.view.KeyEvent event) {
            int code = event.getKeyCode();
            boolean enter = code == android.view.KeyEvent.KEYCODE_ENTER || code == android.view.KeyEvent.KEYCODE_NUMPAD_ENTER;
            boolean delete = code == android.view.KeyEvent.KEYCODE_DEL && getText().length() == 0;
            if (!enter && !delete) return false;
            if (event.getAction() == android.view.KeyEvent.ACTION_DOWN) {
                if (enter) flush();
                keys.key(enter ? "enter" : "backspace");
            }
            return true;
        }

        private void backspaces(int count) {
            for (int i = 0; i < Math.min(count, 64); i++) keys.key("backspace");
        }

        // Sends what the field holds outside a word still being composed, and keeps only
        // that word. Each line break is Enter.
        void flush() {
            if (flushing) return;
            android.text.Editable e = getText();
            int from = android.view.inputmethod.BaseInputConnection.getComposingSpanStart(e);
            int to = android.view.inputmethod.BaseInputConnection.getComposingSpanEnd(e);
            if (from > to) { int swap = from; from = to; to = swap; }
            String done = from < 0 ? e.toString() : e.subSequence(0, from).toString() + e.subSequence(to, e.length());
            if (done.isEmpty()) return;
            flushing = true;
            try {
                if (from < 0) {
                    e.clear();
                } else {
                    e.delete(to, e.length());
                    e.delete(0, from);
                }
            } finally {
                flushing = false;
            }
            done = done.replace("\r\n", "\n").replace('\r', '\n');
            int start = 0;
            for (int i = 0; i <= done.length(); i++) {
                if (i < done.length() && done.charAt(i) != '\n') continue;
                if (i > start) keys.text(done.substring(start, i));
                if (i < done.length()) keys.key("enter");
                start = i + 1;
            }
        }

        // The keyboard is closing: a word still being composed goes as it is.
        void finish() {
            android.view.inputmethod.BaseInputConnection.removeComposingSpans(getText());
            flush();
        }
    }

    private mobile.ControlCallbacks control(ViewerGate.Ticket attempt) {
        return stateJson -> reconnects.post(() -> {
            if (!viewers.active(attempt)) return;
            try { JSONObject state = new JSONObject(stateJson); applyControl(state.optString("state"), state.optString("reason")); }
            catch (Exception invalid) { applyControl("unavailable"); }
        });
    }

    private static String ticketOf(SessionViewer v) {
        try { String t = v.resumeTicket(); return t == null ? "" : t; } catch (Exception none) { return ""; }
    }

    // The connection went. With a ticket the same session is come back to, and
    // the host is never asked again by itself. Without one (an older host) the
    // page reconnects as it always did.
    private void lost(ViewerGate.Ticket attempt) {
        if (!viewers.active(attempt)) return;
        if (!answered || ticket.isEmpty()) { failed(attempt, "connection lost"); return; }
        viewers.abandon();
        // The last picture stays while coming back; the session that comes back decodes afresh.
        endVideo();
        if (lostAt == 0) lostAt = android.os.SystemClock.elapsedRealtime();
        comeBack();
    }

    // ---- Coming back (contract-resume) --------------------------------------

    @Override
    protected void onStart() {
        super.onStart();
        inFront = true;
        if (away) { away = false; back(); }
        else if (resumeWanted) { resumeWanted = false; comeBack(); }
    }

    @Override
    protected void onStop() {
        inFront = false;
        // Leaving the app, or a locked phone, is not goodbye: the host keeps the session.
        SessionViewer v = viewers.current();
        if (v != null && !userClosed && answered && !resuming) {
            away = true;
            new Thread(v::away, "session-away").start();
        }
        super.onStop();
    }

    // Back on screen while the connection still lives.
    private void back() {
        SessionViewer v = viewers.current();
        if (v == null) { comeBack(); return; }
        showComingBack(true);
        new Thread(() -> {
            boolean ok;
            try { v.back(); ok = true; } catch (Exception gone) { ok = false; }
            boolean lives = ok;
            reconnects.post(() -> {
                if (userClosed || viewers.current() != v) return;
                if (lives) { showComingBack(false); return; }
                viewers.abandon();
                endVideo();
                if (lostAt == 0) lostAt = android.os.SystemClock.elapsedRealtime();
                comeBack();
            });
        }, "session-back").start();
    }

    // Comes back to the same session with the ticket. A refusal ends it with
    // Ask again; a network error tries the same ticket again a little later.
    private void comeBack() {
        if (userClosed || isFinishing() || resuming) return;
        if (!inFront) { resumeWanted = true; return; }
        resumeWanted = false;
        String t = ticket;
        ticket = "";
        if (t.isEmpty()) { settle(ENDED, "No screen to display."); return; }
        ViewerGate.Ticket attempt = viewers.begin();
        if (attempt == null) { ticket = t; return; }
        Node node = MnetVpnService.currentNode();
        final mobile.SessionConnect connecting;
        try {
            if (node == null) throw new IllegalStateException("not connected");
            connecting = node.newSessionConnect();
        } catch (Exception unavailable) {
            viewers.end(attempt);
            ticket = t;
            retryComingBack();
            return;
        }
        pendingConnect = connecting;
        resuming = true;
        showComingBack(true);
        new Thread(() -> {
            SessionViewer back = null;
            String why = "";
            try { back = connecting.resumeSession(peerIp, t, callbacks(attempt), control(attempt)); }
            catch (Exception e) { why = e.getMessage() == null ? "" : e.getMessage(); }
            SessionViewer v = back;
            String fresh = v == null ? "" : ticketOf(v);
            String reason = why;
            reconnects.post(() -> {
                if (pendingConnect == connecting) pendingConnect = null;
                resuming = false;
                if (v != null) {
                    if (!viewers.publish(attempt, v)) { closeViewer(v); return; }
                    ticket = fresh;
                    lostAt = 0;
                    retryMs = 1000;
                    showComingBack(false);
                    sendChat.setEnabled(!chatSending);
                    try { JSONObject state = new JSONObject(v.controlStatus()); applyControl(state.optString("state"), state.optString("reason")); }
                    catch (Exception unavailable) { applyControl("unavailable"); }
                    return;
                }
                if (!viewers.active(attempt)) return;
                viewers.end(attempt);
                // The attempt is over: a decoder it made goes. The last picture stays only while trying again.
                endVideo();
                if (reason.endsWith(ENDED)) {
                    showComingBack(false);
                    frameW = frameH = 0;
                    screen.setImageDrawable(null);
                    hideVideo();
                    applyControl("unavailable");
                    settle(ENDED, "No screen to display.");
                } else if (reason.endsWith("session: not sharing")) {
                    // The device answered and shares nothing any more. A ticket needs sharing
                    // still on there (contract-resume rules 3 and 5), so trying again cannot work.
                    showComingBack(false);
                    applyControl("unavailable");
                    frameW = frameH = 0;
                    screen.setImageDrawable(null);
                    hideVideo();
                    settle(person + " stopped sharing.", "No screen to display.");
                } else if (lostAt > 0 && android.os.SystemClock.elapsedRealtime() - lostAt >= KEPT_MS) {
                    // Not reached for longer than the host keeps a session: it has ended there.
                    showComingBack(false);
                    applyControl("unavailable");
                    frameW = frameH = 0;
                    screen.setImageDrawable(null);
                    hideVideo();
                    settle(ENDED, "No screen to display.");
                } else {
                    // Anything else (the network, a host that does not answer yet) keeps the
                    // ticket, tried again quietly with End in reach.
                    ticket = t;
                    retryComingBack();
                }
            });
        }, "session-resume").start();
    }

    private final Runnable comeBackTask = this::comeBack;

    private void retryComingBack() {
        if (userClosed || isFinishing()) return;
        reconnects.removeCallbacks(comeBackTask);
        reconnects.postDelayed(comeBackTask, retryMs);
        retryMs = Math.min(retryMs * 2, 15000);
    }

    // The last picture, dimmed, with "Coming back..." over it; End stays in reach.
    private void showComingBack(boolean on) {
        if (screen == null) return;
        screen.setAlpha(on ? 0.35f : 1f);
        // A SurfaceView takes no alpha before Android 10: the last video picture is dimmed from above.
        boolean dimVideo = on && video.getVisibility() == android.view.View.VISIBLE;
        emptyScreen.setBackgroundColor(dimVideo ? android.graphics.Color.argb(166, 0, 0, 0) : android.graphics.Color.TRANSPARENT);
        letGo();
        if (on) {
            emptyScreen.setText("Coming back\u2026");
            emptyScreen.setVisibility(android.view.View.VISIBLE);
            sessionStatus.setText("Coming back\u2026");
        } else if (frameW > 0) {
            emptyScreen.setVisibility(android.view.View.GONE);
        }
    }

    @Override
    public void onBackPressed() {
        // Leaving this page with Back is ending it, as End is.
        stopViewing();
        finish();
    }

    // The host stopped sharing. The page says so, with Ask again; nothing is tried by itself.
    private void stoppedSharing(ViewerGate.Ticket attempt){
        if(!viewers.active(attempt))return;
        reconnects.removeCallbacks(retryTask);
        retryPending=false;
        letGo();
        applyControl("unavailable");
        chatSendVersion++;
        if(chatSending)chatFeedback.setText("Sharing ended. Draft kept; send is unconfirmed.");
        chatSending=false;
        sendChat.setEnabled(false);
        frameW = frameH = 0;
        screen.setImageDrawable(null);
        closeViewer(viewers.end(attempt));
        noVideo();
        settle(person + " stopped sharing.", "No screen to display.");
    }

    private void applyControl(String state){applyControl(state,"");}
    // A reason from the host is a code from a fixed list; its sentence is this page's own.
    private void applyControl(String state,String reason){
        controlAllowed="allowed".equals(state);
        controlPending="pending".equals(state);
        taps.cancel();
        readInputs();
        // A finger down stays down while control stays allowed for touch: the other phone
        // says again what it takes whenever that changes, in the middle of a swipe too.
        if(!controlAllowed||!takesTouch){fingers.cancel(android.os.SystemClock.uptimeMillis());wake();}
        if(!controlAllowed||!takesText)closeKeyboard();
        showInputs();
        controlRequest.setText(controlPending?"Cancel request":controlAllowed?"Control allowed":"paused".equals(state)?"Control paused":"unavailable".equals(state)?"Control unavailable":"Ask for control");
        android.graphics.drawable.GradientDrawable pillFill = (android.graphics.drawable.GradientDrawable) controlRequest.getBackground();
        pillFill.setColor(controlAllowed ? android.graphics.Color.WHITE : android.graphics.Color.argb(36, 255, 255, 255));
        controlRequest.setTextColor(new android.content.res.ColorStateList(new int[][]{new int[]{-android.R.attr.state_enabled}, new int[]{}},
                new int[]{controlAllowed ? android.graphics.Color.argb(170, 0, 0, 0) : android.graphics.Color.argb(150, 255, 255, 255), controlAllowed ? android.graphics.Color.BLACK : android.graphics.Color.WHITE}));
        // Control on: a green edge round the picture, as in the prototype.
        if (picture != null) {
            android.graphics.drawable.GradientDrawable frame = AppUi.shape(this, android.graphics.Color.rgb(29,29,31), controlAllowed ? android.graphics.Color.rgb(48, 209, 88) : 0);
            if (controlAllowed) frame.setStroke(AppUi.dp(this, 2), android.graphics.Color.rgb(48, 209, 88));
            picture.setBackground(frame);
        }
        controlRequest.setEnabled("available".equals(state)||controlPending||"declined".equals(state)||"revoked".equals(state));
        String message;
        boolean setting="host-setting".equals(reason)&&("declined".equals(state)||"revoked".equals(state));
        if(setting)message=person+" needs to turn on a setting first. Viewing continues.";
        else switch(state){
            case "available":message="View only. Ask the host before controlling this device.";break;
            case "pending":message="Control requested. Waiting for the host's separate approval.";break;
            case "allowed":message="Control allowed for this session. The host can revoke it at any time."+(takesText||!(takesTouch||takesNav)?"":" Typing is not available on "+deviceLabel+".");break;
            case "paused":message="Control paused while the host reviews permission. Viewing continues.";break;
            case "declined":message="Control declined or canceled. Viewing continues.";break;
            case "revoked":message="Control revoked by the host. Viewing continues.";break;
            default:message="View only. Control is not available right now.";
        }
        controlStatus.setText(message);
    }

    private static void closeViewer(SessionViewer viewer) {
        if (viewer != null) {
            try { viewer.close(); } catch (Exception ignored) { }
        }
    }

    private void appendChat(String s) {
        runOnUiThread(() -> { if (!userClosed) chat.append(s + "\n"); });
    }

    // User stop and Activity destruction share the same terminal ownership path.
    // A queued connect/control/frame callback cannot reopen a closed ViewerGate.
    private void stopViewing(){
        userClosed=true;
        chatSendVersion++;chatSending=false;
        letGo();
        reconnects.removeCallbacks(retryTask);
        reconnects.removeCallbacks(noAnswer);
        reconnects.removeCallbacks(rate);
        reconnects.removeCallbacks(comeBackTask);
        reconnects.removeCallbacks(fingerTick);
        retryPending=false;
        if(pendingConnect!=null){pendingConnect.cancel();pendingConnect=null;}
        closeViewer(viewers.close());
        noVideo();
        frameW = frameH = 0;
        if(screen!=null)screen.setImageDrawable(null);
        if(controlRequest!=null)applyControl("unavailable");
        if(endViewing!=null)endViewing.setEnabled(false);
        if(sendChat!=null)sendChat.setEnabled(false);
        if(sessionStatus!=null)sessionStatus.setText("Viewing ended");
        if(emptyScreen!=null){emptyScreen.setVisibility(android.view.View.VISIBLE);emptyScreen.setText("Viewing ended");}
    }

    @Override
    protected void onDestroy() {
        if (!isFinishing() && !userClosed && !ticket.isEmpty() && answered) {
            // Made again by Android (a dark mode switch): not goodbye. The next page comes back with the ticket.
            keep(peerIp, ticket);
            ticket = "";
            fingers.cancel(android.os.SystemClock.uptimeMillis());
            userClosed = true;
            for (Runnable r : new Runnable[]{retryTask, noAnswer, rate, comeBackTask, fingerTick}) reconnects.removeCallbacks(r);
            if (pendingConnect != null) { pendingConnect.cancel(); pendingConnect = null; }
            viewers.close();
            endVideo();
        } else {
            stopViewing();
        }
        // What is still queued goes (a finger's cancel among it); nothing new is taken.
        input.shutdown();
        super.onDestroy();
    }
}
