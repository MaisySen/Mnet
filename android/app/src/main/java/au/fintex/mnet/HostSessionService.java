package au.fintex.mnet;

import android.app.Notification;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.graphics.PixelFormat;
import android.hardware.display.DisplayManager;
import android.hardware.display.VirtualDisplay;
import android.media.Image;
import android.media.ImageReader;
import android.media.projection.MediaProjection;
import android.media.projection.MediaProjectionManager;
import android.os.Build;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.IBinder;
import android.os.Looper;
import android.util.DisplayMetrics;
import android.view.WindowManager;

import java.util.concurrent.TimeUnit;

import mobile.HostCallbacks;
import mobile.Node;

// HostSessionService hosts one remote session on this phone: it
// captures the screen with MediaProjection and feeds frames to the Go
// engine, which serves them to a connected viewer. Consent for each
// session viewing comes from HostingActivity (view-only auto-accept or a dialog).
// Remote input needs a separate session-scoped approval in HostingActivity.
public class HostSessionService extends Service implements HostCallbacks, mobile.ControlCallbacks, mobile.SharingCallbacks {

    public static final String ACTION_STATE = "au.fintex.mnet.HOST_STATE";
    public static boolean isHosting() { HostSessionService host = currentHost; return host != null && host.running; }
    // Who is viewing now, by the name the person knows them by, or null.
    private volatile String viewing;
    static String viewing() { HostSessionService host = currentHost; return host == null || !host.running ? null : host.viewing; }
    // The session now running opened without anyone here being asked (Always allow).
    private volatile boolean unattended;
    static boolean unattended() { HostSessionService host = currentHost; return host != null && host.running && host.viewing != null && host.unattended; }
    // The viewer left without saying goodbye and may come back until then (Unix ms), or 0.
    private volatile long awayUntil;
    static long awayUntil() { HostSessionService host = currentHost; return host == null || !host.running || host.viewing == null ? 0 : host.awayUntil; }
    // Sharing is left on for Always allow: Stop ends the session, not sharing.
    private volatile boolean keep;
    static boolean keptForAlways() { HostSessionService host = currentHost; return host != null && host.running && host.keep; }
    // The level an Always allow session began with; only "control" lets the engine's grant through.
    private volatile String unattendedLevel = "none";
    static final String EXTRA_KEEP = "keep_for_always";
    // Ends the session now, also one whose viewer is away, and pauses Always allow.
    // With sharing kept for Always allow, sharing goes on; otherwise it stops too.
    static final String ACTION_STOP = "stop";
    // The sharing page's own Stop: the session if any, then sharing itself.
    static final String ACTION_STOP_SHARING = "stop-sharing";
    // Keep sharing on for Always allow from now on.
    static final String ACTION_KEEP = "keep";
    // Sharing.View may have changed: the pages read it again.
    static final String ACTION_SHARING = "au.fintex.mnet.SHARING_CHANGED";

    public static final String ACTION_LOG = "au.fintex.mnet.SESSION_LOG";
    public static final String EXTRA_LOG = "log";
    public static final String ACTION_ASK = "au.fintex.mnet.SESSION_ASK";
    // A viewer asks for control: the hosting page opens its question by itself.
    public static final String ACTION_CONTROL_ASK = "au.fintex.mnet.CONTROL_ASK";
    public static final String EXTRA_PEER = "peer";
    public static final String EXTRA_REQUEST = "consent_request";

    private static final String CHANNEL = "session";
    private static final int NOTIF_ID = 2;

    public static final String EXTRA_AUTO_ACCEPT = "auto_accept_for_this_host";
    private volatile boolean autoAccept;

    // In a workspace (joined through Multies, or a status that names one) Always
    // allow is the only way in without asking: nothing here answers a request by
    // itself. Asked at every start and every request, so a phone that joined a
    // workspace while sharing asks from then on.
    static boolean inWorkspace(Context c) {
        if (MultiesClient.enrolled(c)) return true;
        String status = MnetVpnService.lastStatus();
        if (status == null) return false;
        try {
            return !new org.json.JSONObject(status).optString("workspace_name").trim().isEmpty();
        } catch (Exception unreadable) {
            return false;
        }
    }
    private static final SessionConsent CONSENT = new SessionConsent();
    private static volatile HostSessionService currentHost;
    private final SessionControl control=new SessionControl();
    private String wireSession, wireRequest;
    private long wireRevision;
    private void clearWireControl(){wireSession=null;wireRequest=null;wireRevision=0;}
    private org.json.JSONObject currentWireControl(){return wireControl(node);}
    private static org.json.JSONObject wireControl(Node engine){
        try{return engine==null?new org.json.JSONObject():new org.json.JSONObject(engine.sessionControlStatus());}
        catch(Exception unavailable){return new org.json.JSONObject();}
    }

    // The engine can be slow: a control decision waits for the session's own
    // work and stopping waits for its capture workers. None of that belongs on
    // the main thread. One worker for the whole process keeps the order the
    // person acted in, across service instances too: the stop of an old host
    // reaches the engine before a new host starts.
    private static HandlerThread engineThread;
    private static Handler engineHandler;
    private static synchronized void engine(Runnable work){
        if(engineThread==null||!engineThread.isAlive()){
            engineThread=new HandlerThread("session-engine");engineThread.start();
            engineHandler=new Handler(engineThread.getLooper());
        }
        // A decline or a stop is never dropped: if the worker cannot take it, it runs on a thread of its own.
        if(!engineHandler.post(work))new Thread(work,"session-engine-late").start();
    }

    @Override public void onCreate(){super.onCreate();currentHost=this;screen=new ScreenKeeper(screenLock(this),mainTimer());}

    // The screen, for a viewer who may be alone with this phone (ScreenKeeper).
    // Dim is enough: what is shared does not depend on the brightness. The wake
    // flag turns a sleeping screen on; Android lets go of it when the hold's
    // time is up and when this process ends.
    @SuppressWarnings("deprecation")
    static final int SCREEN_LOCK_FLAGS = android.os.PowerManager.SCREEN_DIM_WAKE_LOCK | android.os.PowerManager.ACQUIRE_CAUSES_WAKEUP;
    private ScreenKeeper screen;
    private static ScreenKeeper.Lock screenLock(Context context) {
        android.os.PowerManager power = context.getSystemService(android.os.PowerManager.class);
        android.os.PowerManager.WakeLock lock = power == null ? null : power.newWakeLock(SCREEN_LOCK_FLAGS, "mnet:viewer");
        if (lock != null) lock.setReferenceCounted(false);
        return new ScreenKeeper.Lock() {
            @Override public void hold(long ms) { if (lock != null) lock.acquire(ms); }
            @Override public void release() { if (lock != null && lock.isHeld()) lock.release(); }
            @Override public boolean screenOn() { return power == null || power.isInteractive(); }
        };
    }
    private static ScreenKeeper.Timer mainTimer() {
        Handler main = new Handler(Looper.getMainLooper());
        return new ScreenKeeper.Timer() {
            @Override public void after(long ms, Runnable r) { main.postDelayed(r, ms); }
            @Override public void cancel(Runnable r) { main.removeCallbacks(r); }
        };
    }
    public static String controlSession(){HostSessionService host=currentHost;return host==null?null:host.control.current();}

    interface DecisionCallback{void onDecision(SessionControl.Decision decision);}
    // Opens the one decision the hosting page may show. The answer comes on the
    // main thread once the engine has been asked; null means nothing to decide.
    static void openControlDecision(DecisionCallback callback){
        HostSessionService host=currentHost;
        if(host==null){callback.onDecision(null);return;}
        engine(()->{
            SessionControl.Decision decision=host.openDecision();
            new Handler(Looper.getMainLooper()).post(()->callback.onDecision(decision));
        });
    }
    // On the engine worker. The engine is asked outside the lock, so nothing on
    // the main thread waits behind it, and its answer is used only while it is
    // still about the request this host holds.
    private SessionControl.Decision openDecision(){
        Node engine;String session,request;
        synchronized(hostLifecycle){
            if(!running||inputGeometryInvalid||wireSession==null||wireRequest==null)return null;
            engine=node;session=wireSession;request=wireRequest;
        }
        org.json.JSONObject state=wireControl(engine);
        String mode=state.optString("state");
        if(!session.equals(state.optString("session"))||!request.equals(state.optString("request"))||!("pending".equals(mode)||"allowed".equals(mode)||"paused".equals(mode)))return null;
        boolean ended=false;
        if("allowed".equals(mode)){
            // Pause first: remote gestures must not operate the dialog that manages their own authority.
            try{engine.pauseSessionControl(session,request);}
            catch(Exception gone){ended=true;}
        }
        synchronized(hostLifecycle){
            if(!running||inputGeometryInvalid||!session.equals(wireSession)||!request.equals(wireRequest))return null;
            if(ended){control.end();MnetAccessibilityService.setHosting(false);return null;}
            SessionControl.Decision decision=control.openDecision();
            MnetAccessibilityService.setHosting(false);
            return decision;
        }
    }
    public static boolean controlAllowed(){HostSessionService host=currentHost;return host!=null&&host.control.allowed();}
    // A viewer has asked for control and nobody has answered yet.
    private volatile boolean controlAsked;
    static boolean controlAsked(){HostSessionService host=currentHost;return host!=null&&host.running&&host.controlAsked;}
    // The question with this decision is still the one to answer.
    static boolean decisionOpen(String id){HostSessionService host=currentHost;return id!=null&&host!=null&&host.running&&id.equals(host.control.current());}
    // True when this was the open decision. Input is off from here on; the
    // engine is told on its worker, for the request the person saw. An allow
    // turns input on only after the engine has taken it.
    public static boolean answerControl(String id,boolean allowed){
        HostSessionService host=currentHost;
        if(host==null)return false;
        Node engine;String session,request,next;boolean unavailable;
        synchronized(host.hostLifecycle){
            if(!host.running||!host.control.decide(id,false))return false;
            host.controlAsked=false;host.clearControlNotification();
            MnetAccessibilityService.setHosting(false);
            engine=host.node;session=host.wireSession;request=host.wireRequest;next=host.control.current();
            unavailable=allowed&&(host.inputGeometryInvalid||MnetAccessibilityService.instance()==null);
        }
        boolean allow=allowed&&!unavailable;
        engine(()->host.decide(engine,session,request,next,allow,unavailable));
        return !unavailable;
    }
    // On the engine worker.
    private void decide(Node engine,String session,String request,String next,boolean allow,boolean unavailable){
        if(unavailable){
            // The viewer is told that a setting on this phone must be turned on first.
            try{
                if(inputGeometryInvalid)engine.decideSessionControl(session,request,false);
                else engine.refuseSessionControlForSetting(session,request);
            }catch(Exception ignored){}
            log("Control unavailable. Enable Accessibility, then ask the viewer to request again.");return;
        }
        // An allow is for what the person saw. Once anything newer has taken its place the engine is not asked.
        if(allow&&!next.equals(control.current())){log("control request ended; viewing continues");return;}
        try{
            if(!allow&&"paused".equals(wireControl(engine).optString("state")))engine.revokeSessionControl(session,request);
            else engine.decideSessionControl(session,request,allow);
        }catch(Exception stale){log("control request ended; viewing continues");return;}
        if(allow){
            boolean on;
            synchronized(hostLifecycle){
                // A fresh local handle, never the consumed dialog's ID. It is gone if the
                // session, the request or what Android permits changed while the engine worked.
                on=running&&!inputGeometryInvalid&&MnetAccessibilityService.instance()!=null&&control.decide(next,true);
                if(on)MnetAccessibilityService.setHosting(true);
            }
            if(!on){
                // The viewer must not go on believing in an approval this phone no longer honors.
                try{
                    if(!inputGeometryInvalid&&MnetAccessibilityService.instance()==null)engine.refuseSessionControlForSetting(session,request);
                    else engine.revokeSessionControl(session,request);
                }catch(Exception ignored){}
                log("control request ended; viewing continues");return;
            }
        }
        log(allow?"remote control approved for this viewer":"remote control declined or revoked; viewing continues");
    }

    // OS permission/geometry loss never leaves a remote allowed status live.
    // Input stops here at once; the engine hears of it on its worker.
    static void controlUnavailable(){endControl(false);}
    // Mnet's Accessibility service is off or gone: the same, and the viewer is
    // told that a setting on this phone must be turned on first.
    static void accessibilityLost(){endControl(true);}
    private static void endControl(boolean setting){
        HostSessionService host=currentHost;if(host==null)return;
        Node engine;String session,request;
        synchronized(host.hostLifecycle){
            host.control.begin();MnetAccessibilityService.setHosting(false);
            engine=host.node;session=host.wireSession;request=host.wireRequest;
        }
        if(engine==null||session==null||request==null)return;
        engine(()->{
            try{
                if(setting)engine.refuseSessionControlForSetting(session,request);
                else engine.revokeSessionControl(session,request);
            }catch(Exception ignored){}
        });
    }

    public static void answerSession(String requestId, boolean accept) {
        CONSENT.answer(requestId, accept);
    }
    public static boolean consentPending(String requestId) {
        return CONSENT.pending(requestId);
    }
    // The ask broadcast reaches HostingActivity only while it is in front. Keep
    // the unanswered request readable so a returning host can still decide.
    private static volatile String[] lastAsk;
    static String[] pendingSessionRequest() {
        String[] ask = lastAsk;
        return ask != null && CONSENT.pending(ask[1]) ? ask : null;
    }

    // How long a viewing request waits for this phone's answer: the same 30
    // seconds the viewer waits before it says "No answer from Sam." and stops
    // asking (ViewerActivity.answerWaitMillis). The viewer's clock starts first,
    // so it gives up first and the question here closes right after; a longer
    // wait here would leave a question up that nobody is waiting for. Tests
    // shorten it.
    static volatile long consentWaitMillis = 30_000;
    // Set by the hosting page: only a page in front can show its request dialog.
    private static volatile boolean pageInFront;
    static void pageInFront(boolean inFront) {
        pageInFront = inFront;
        // A request left unanswered on the page must not disappear with it.
        HostSessionService host = currentHost;
        if (!inFront && host != null) host.notifyPendingRequest();
    }

    private static final String REQUEST_CHANNEL = "session_request";
    private static final int REQUEST_NOTIF_ID = 3;
    private final Object requestNotice = new Object();

    // Someone is waiting for an answer, and this phone is usually showing the
    // app being shared, not Mnet. The notification only opens the hosting page.
    // The decision is made there, where declining is the default; nothing here
    // can allow viewing.
    private void notifyPendingRequest() {
        synchronized (requestNotice) {
            String[] ask = pendingSessionRequest();
            if (ask == null) return;
            Notification.Builder builder = VpnPlatform.notification(this, REQUEST_CHANNEL, "Viewing requests", true)
                    .setContentTitle("Viewing request")
                    .setContentText(ask[0] + " wants to view this phone. Open Mnet to allow or refuse.")
                    .setSmallIcon(R.drawable.mnet_notification)
                    .setAutoCancel(true)
                    .setContentIntent(openHostingPage());
            lockScreenNotice(builder, "Viewing request");
            // If this process dies, Android still clears it when the wait is over.
            if (Build.VERSION.SDK_INT >= 26) builder.setTimeoutAfter(consentWaitMillis);
            getSystemService(android.app.NotificationManager.class).notify(REQUEST_NOTIF_ID, builder.build());
        }
    }

    // A question for the person here is noticed with the screen off: the
    // channel sounds, and a dark screen comes on for a moment when the question
    // arrives (ScreenKeeper.nudge), not again when it is only shown again. On a locked
    // screen it says who is asking only if the person's own lock screen setting
    // shows notification details. It is answered only in Mnet, after unlocking:
    // nothing is ever shown over the lock screen that could answer it.
    private void lockScreenNotice(Notification.Builder builder, String title) {
        builder.setVisibility(Notification.VISIBILITY_PRIVATE)
                .setPublicVersion(VpnPlatform.notification(this, REQUEST_CHANNEL, "Viewing requests", true)
                        .setContentTitle(title)
                        .setContentText("Unlock this phone and open Mnet to answer.")
                        .setSmallIcon(R.drawable.mnet_notification)
                        .build());
    }

    private void clearRequestNotification() {
        synchronized (requestNotice) {
            getSystemService(android.app.NotificationManager.class).cancel(REQUEST_NOTIF_ID);
        }
    }

    private Node node;
    private MediaProjection projection;
    private ProjectionGuard projectionGuard;
    private final Object hostLifecycle = new Object();
    private VirtualDisplay display;
    private ImageReader reader;
    private Pictures pictures;
    private HandlerThread captureThread;
    private Handler captureHandler;

    // What the engine and input see: the picture size, or while video goes the video's.
    // Both change together, under hostLifecycle.
    private volatile int frameW, frameH;
    // The picture size and the display's density from the start of capture: video goes back to them.
    private int jpegW, jpegH, captureDpi;
    // The running H.264 encoder, under hostLifecycle.
    private VideoEncoder video;
    // Where encoders come from: the phone's AVC encoder. Tests give a fake.
    java.util.function.Supplier<VideoEncoder> encoders = VideoEncoder::avc;
    // The virtual display as video switches it between the reader and the
    // encoder, under hostLifecycle; null when there is none. Tests watch it.
    interface Mirror {
        void setSurface(android.view.Surface surface);
        void resize(int width, int height, int dpi);
    }
    private Mirror mirror;
    // Counts every start and stop of video, under hostLifecycle. A display
    // change posted to the capture thread for an earlier one does nothing.
    private int videoTurn;
    // The longest a start of video waits for the capture thread to switch the display.
    static final long VIDEO_SWITCH_MS = 2_000;
    // The display what the viewer sees was made from, which input maps
    // through: the one capture started with, or while video goes the one
    // the video was last turned to. Under hostLifecycle once hosting runs.
    private int captureDisplayW, captureDisplayH, captureRotation;
    // The display at the start of capture, which pictures are set up for: video goes back to it.
    private int jpegDisplayW, jpegDisplayH, jpegRotation;
    // The bitrate the engine last asked for, under hostLifecycle: an encoder made when the screen turns starts at it.
    private int videoBitrate;
    // A look at the screen is on its way to the capture thread (askTurn), under hostLifecycle.
    private boolean turnAsked;
    // The screen a turn of this encoder could not be followed to, on the capture thread only (turnVideo).
    private VideoEncoder refusedFor;
    private int[] refusedScreen;
    // Notified whenever the video becomes another encoder or none (awaitNextEncoder). Taken before hostLifecycle, never inside it.
    private final Object videoSwitch = new Object();
    // How long the screen is given to settle after it changes before video turns with it: a turn is one rebuild.
    static volatile long turnSettleMs = 200;
    private volatile boolean inputGeometryInvalid;
    private volatile byte[] latestJpeg;
    private volatile long latestSeq;
    private volatile long servedSeq;
    // When the newest picture was made, and the JPEG quality the engine asks
    // for: lower while the link or the relay holds pictures back.
    private volatile long publishedAt;
    private volatile int jpegQuality = CaptureEncoder.DEFAULT_QUALITY;
    private volatile boolean captureImageSeen;
    private volatile boolean captureEncodingFailed;
    private static volatile java.lang.ref.WeakReference<HostSessionService> diagnosticInstance;
    private volatile boolean running;
    private boolean stopping;
    private boolean hostStarted;

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent == null ? null : intent.getAction();
        if (ACTION_STOP.equals(action) || ACTION_STOP_SHARING.equals(action)) {
            if (endSession() && keep && ACTION_STOP.equals(action)) return START_NOT_STICKY;
            stopHosting();
            stopSelf();
            return START_NOT_STICKY;
        }
        if (ACTION_KEEP.equals(action)) {
            if (running) { keep = true; autoAccept = false; publishHostingState(); }
            else stopSelf();
            return START_NOT_STICKY;
        }
        // Never consume another single-use consent token while already hosting.
        if (running) return START_NOT_STICKY;
        if (intent == null || !intent.hasExtra("resultCode")) {
            stopSelf();
            return START_NOT_STICKY;
        }
        Node current = stopping ? null : MnetVpnService.currentNode();
        if (current == null) {
            // HostingActivity uses startForegroundService(). Android 8+ kills the
            // whole app when that request is stopped before startForeground().
            refuseStart(stopping ? null : "Not connected. Connect Mnet to your network, then start sharing again.");
            return START_NOT_STICKY;
        }
        node = current;
        try {
            diagnosticInstance = new java.lang.ref.WeakReference<>(this);
            startFg();
            int resultCode = intent.getIntExtra("resultCode", 0);
            Intent data = intent.getParcelableExtra("data");
            if (resultCode != android.app.Activity.RESULT_OK || data == null) {
                throw new IllegalStateException("Screen capture consent is unavailable");
            }
            startCapture(resultCode, data);
            synchronized (hostLifecycle) {
                keep = intent.getBooleanExtra(EXTRA_KEEP, false);
                // Sharing left on for Always allow never lets anyone else in unasked.
                autoAccept = !keep && !inWorkspace(this) && intent.getBooleanExtra(EXTRA_AUTO_ACCEPT, false);
                unattended = false;
                awayUntil = 0;
                running = true;
                control.end();
                MnetAccessibilityService.setHosting(false);
            }
            publishHostingState();
            // On the engine worker, behind the stop of any earlier host: the engine
            // serves one host at a time and refuses a second.
            engine(() -> {
                synchronized (hostLifecycle) {
                    if (!running) return;
                }
                try {
                    // Sharing admits a viewer the owner always allows without asking,
                    // and tells this service so (onUnattended). Everyone else is asked.
                    current.startSharing(this, this, this);
                } catch (Exception e) {
                    log("sharing could not start; start sharing again");
                    new Handler(Looper.getMainLooper()).post(() -> {
                        stopHosting();
                        stopSelf();
                    });
                    return;
                }
                boolean stopped;
                synchronized (hostLifecycle) {
                    stopped = !running;
                    if (!stopped) hostStarted = true;
                }
                if (stopped) {
                    // Stop came while the engine was starting, and found nothing to stop yet.
                    try { current.stopSessionHost(); } catch (Exception ignored) { }
                    return;
                }
                log("ready on your network; waiting for a viewer");
            });
        } catch (Exception failure) {
            log("screen capture setup failed; start sharing again to grant consent");
            stopHosting();
            stopSelf();
        }
        // Projection consent cannot be replayed after process restart.
        return START_NOT_STICKY;
    }

    // Keeps the foreground promise for a consented start that cannot host.
    private void refuseStart(String reason) {
        try { startFg(); } catch (RuntimeException unavailable) { }
        stopForeground(true);
        if (reason != null) log(reason);
        stopSelf();
    }

    private android.app.PendingIntent openHostingPage() {
        Intent page = new Intent(this, HostingActivity.class)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return android.app.PendingIntent.getActivity(this, 0, page,
                android.app.PendingIntent.FLAG_IMMUTABLE | android.app.PendingIntent.FLAG_UPDATE_CURRENT);
    }

    // While someone is viewing, the notification says who, with Stop always there.
    private Notification sharingNotification(android.app.PendingIntent stop) {
        String who = viewing;
        String[] words = notificationWords(who, unattended, awayUntil, keep, clockText(awayUntil), SharingStore.view().onHold());
        return VpnPlatform.notification(this, CHANNEL, "Mnet sessions")
                .setContentTitle(words[0])
                .setContentText(words[1])
                .setStyle(new Notification.BigTextStyle().bigText(words[1]))
                .setSmallIcon(R.drawable.mnet_notification)
                .setOngoing(true)
                .setContentIntent(openHostingPage())
                .addAction(new Notification.Action.Builder(null, "Stop", stop).build())
                .build();
    }

    // What the sharing notification says: who is viewing or away, and what Stop does.
    static String[] notificationWords(String who, boolean unattended, long awayUntil, boolean keep, String until, boolean onHold) {
        if (who == null) return new String[]{keep ? "Screen sharing is on for Always allow" : "Mnet is sharing this screen",
                keep && onHold ? "Always allow is on hold until Mnet is reachable again. Until then everyone is asked. Tap Stop to turn screen sharing off."
                : keep ? "Tap Stop to turn screen sharing off. Always allow then waits until you start it again."
                        : "Tap to manage sharing. Remote control needs separate approval."};
        if (awayUntil > 0) return new String[]{who + " is away", "They can come back until " + until + ". Tap Stop to end it now."};
        if (unattended) return new String[]{who + " is viewing this phone", "Opened without asking. Tap Stop to end it and pause Always allow."};
        return new String[]{who + " is viewing", "Tap Stop to end it now. Remote control needs separate approval."};
    }

    private String clockText(long at) {
        return at <= 0 ? "" : AlwaysUntil.clock(at, java.util.TimeZone.getDefault(), android.text.format.DateFormat.is24HourFormat(this));
    }

    private android.app.PendingIntent stopIntent() {
        return android.app.PendingIntent.getService(this, 0,
                new Intent(this, HostSessionService.class).setAction(ACTION_STOP), android.app.PendingIntent.FLAG_IMMUTABLE);
    }

    private void setViewing(String who) {
        viewing = who;
        if (!running) return;
        updateNotification();
        publishHostingState();
    }

    private void updateNotification() {
        try {
            getSystemService(android.app.NotificationManager.class).notify(NOTIF_ID, sharingNotification(stopIntent()));
        } catch (RuntimeException unavailable) {
        }
    }

    private static final String ALERT_CHANNEL = "session_unattended";
    private static final int ALERT_NOTIF_ID = 5;

    // A session that opened without asking is announced over whatever is on
    // screen, once, and stays in the shade with Stop until it is over.
    private void announceUnattended(String who) {
        try {
            Notification n = VpnPlatform.notification(this, ALERT_CHANNEL, "Opened without asking", true)
                    .setContentTitle(who + " is viewing this phone")
                    .setContentText(SharingView.OPENED_WITHOUT_ASKING + ". Tap Stop to end it and pause Always allow.")
                    .setSmallIcon(R.drawable.mnet_notification)
                    .setOngoing(true)
                    .setOnlyAlertOnce(true)
                    .setContentIntent(openHostingPage())
                    .addAction(new Notification.Action.Builder(null, "Stop", stopIntent()).build())
                    .build();
            getSystemService(android.app.NotificationManager.class).notify(ALERT_NOTIF_ID, n);
        } catch (RuntimeException unavailable) {
        }
    }

    private void clearAnnouncement() {
        try {
            getSystemService(android.app.NotificationManager.class).cancel(ALERT_NOTIF_ID);
        } catch (RuntimeException unavailable) {
        }
    }

    // Stop: the running session ends, also one whose viewer is away, and
    // Always allow pauses first, so that the viewer cannot come straight back.
    // Returns whether there was a session to end.
    private boolean endSession() {
        Node engine;
        synchronized (hostLifecycle) {
            if (!running || viewing == null || node == null || !hostStarted) return false;
            engine = node;
            control.end();
            clearWireControl();
            MnetAccessibilityService.setHosting(false);
            controlAsked = false;
            screen.letGo();
        }
        engine(() -> engine.endActiveSession(true));
        log("you stopped the session; Always allow is paused until you turn it back on");
        return true;
    }

    // ---- SharingCallbacks: Always allow and coming back ----------------------

    @Override
    public void onUnattended(String json) {
        String who;
        String level;
        try {
            org.json.JSONObject j = new org.json.JSONObject(json);
            who = viewerName(j);
            level = SharingView.level(j.optString("level"));
        } catch (Exception unreadable) {
            who = "Someone";
            level = "view";
        }
        synchronized (hostLifecycle) {
            if (!running) return;
            control.begin();
            clearWireControl();
            MnetAccessibilityService.setHosting(false);
            controlAsked = false;
            unattended = true;
            unattendedLevel = level;
            awayUntil = 0;
            // Nobody may be at the phone: its screen comes on and stays on while they view.
            screen.keep();
        }
        log(who + " opened this phone without asking (Always allow)");
        announceUnattended(who);
        setViewing(who);
    }

    // The person, or for one of the owner's own devices that device.
    private String viewerName(org.json.JSONObject j) {
        String viewer = j.optString("viewer").trim(), device = j.optString("viewer_device").trim();
        String owner = getSharedPreferences("mnet", MODE_PRIVATE).getString(MultiesClient.OWNER_KEY, "").trim();
        if (!device.isEmpty() && (viewer.isEmpty() || viewer.equals(owner))) return clean(device);
        return viewer.isEmpty() ? "Someone" : clean(viewer);
    }

    private static String clean(String s) {
        s = s.length() > 64 ? s.substring(0, 64).trim() : s;
        for (int i = 0; i < s.length(); i++) if (Character.isISOControl(s.charAt(i)) || Character.getType(s.charAt(i)) == Character.FORMAT) return "Someone";
        return s;
    }

    @Override
    public void onSharingChanged() {
        SharingStore.changed(this);
        sendBroadcast(new Intent(ACTION_SHARING).setPackage(getPackageName()));
    }

    /** The view was read again: the notification follows what it now says (on hold or not). */
    static void viewChanged() {
        HostSessionService host = currentHost;
        if (host != null && host.running) host.updateNotification();
    }

    @Override
    public void onViewerAway(String json) {
        // Whatever else the report says, nobody is looking: the screen may sleep.
        screen.letGo();
        long until;
        String who;
        try {
            org.json.JSONObject j = new org.json.JSONObject(json);
            until = Math.max(0, j.optLong("until_ms", 0));
            who = viewerName(j);
        } catch (Exception unreadable) {
            return;
        }
        synchronized (hostLifecycle) {
            if (!running || viewing == null || until <= 0) return;
            awayUntil = until;
            // Nothing is shown to someone who is not there; input waits too.
            MnetAccessibilityService.setHosting(false);
        }
        log(who + " is away and can come back until " + clockText(until));
        setViewing(viewing);
    }

    @Override
    public void onViewerBack(String json) {
        synchronized (hostLifecycle) {
            if (!running || viewing == null) return;
            awayUntil = 0;
            if (control.allowed() && MnetAccessibilityService.instance() != null && !inputGeometryInvalid) MnetAccessibilityService.setHosting(true);
            // The person here may have left meanwhile: the screen comes on and stays on while they view.
            screen.keep();
        }
        log(viewing + " came back");
        setViewing(viewing);
    }

    @Override
    public void onViewerGone(String json) {
        synchronized (hostLifecycle) {
            awayUntil = 0;
            screen.letGo();
        }
        log("the viewer did not come back");
        publishHostingState();
    }

    private void startFg() {
        // Whoever's screen is shared can end it from the notification shade,
        // without finding the app first. Stop takes the same path as the page's button.
        Notification n = sharingNotification(stopIntent());
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTIF_ID, n,
                    ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION);
        } else {
            startForeground(NOTIF_ID, n);
        }
    }

    private void startCapture(int resultCode, Intent data) {
        WindowManager wm = (WindowManager) getSystemService(Context.WINDOW_SERVICE);
        DisplayMetrics dm = new DisplayMetrics();
        wm.getDefaultDisplay().getRealMetrics(dm);
        int devW = dm.widthPixels, devH = dm.heightPixels;
        captureDisplayW = devW;
        captureDisplayH = devH;
        captureRotation = wm.getDefaultDisplay().getRotation();
        jpegDisplayW = devW;
        jpegDisplayH = devH;
        jpegRotation = captureRotation;
        inputGeometryInvalid = false;
        captureDpi = dm.densityDpi;
        int[] size = CaptureEncoder.size(devW, devH);
        jpegW = frameW = size[0];
        jpegH = frameH = size[1];

        captureThread = new HandlerThread("capture");
        captureThread.start();
        captureHandler = new Handler(captureThread.getLooper());

        MediaProjectionManager mpm = getSystemService(MediaProjectionManager.class);
        projection = mpm.getMediaProjection(resultCode, data);
        projectionGuard = new ProjectionGuard(projection, new Handler(Looper.getMainLooper()), () -> {
            log("screen sharing stopped by Android");
            if (keep) tellSharingStopped();
            stopHosting();
            stopSelf();
        });
        // Three: one held until it is encoded, two for acquireLatestImage.
        reader = ImageReader.newInstance(frameW, frameH, PixelFormat.RGBA_8888, 3);
        // The reader is listened to before the display exists. A display made
        // first can fill both of the reader's buffers before a listener is
        // set; nobody then takes an image, the display has no buffer left to
        // draw into, and no image ever arrives (a viewer waits with no picture).
        pictures = new Pictures(captureHandler);
        reader.setOnImageAvailableListener(pictures, captureHandler);
        android.content.IntentFilter screenTurns = new android.content.IntentFilter(Intent.ACTION_SCREEN_OFF);
        screenTurns.addAction(Intent.ACTION_SCREEN_ON);
        if (Build.VERSION.SDK_INT >= 33) registerReceiver(screenChanged, screenTurns, null, null, Context.RECEIVER_NOT_EXPORTED);
        else registerReceiver(screenChanged, screenTurns);
        screenHeard = true;
        display = projection.createVirtualDisplay("mnet-session", frameW, frameH,
                dm.densityDpi, DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                reader.getSurface(), null, captureHandler);
        if (display == null) throw new IllegalStateException("Screen capture display unavailable");
        VirtualDisplay made = display;
        Mirror switches = new Mirror() {
            @Override public void setSurface(android.view.Surface surface) { made.setSurface(surface); }
            @Override public void resize(int width, int height, int dpi) { made.resize(width, height, dpi); }
        };
        synchronized (hostLifecycle) { mirror = switches; }
    }

    /**
     * Turns the images of one sharing session into pictures for the viewer.
     * The screen can change 60 times a second and a viewer is sent far fewer
     * pictures, so it encodes at their pace and always ends with the newest
     * image: a screen that stops changing is shown as it is. While the last
     * picture has not been taken, the link is slower than the screen, and a
     * new one would only be thrown away: the newest image is kept instead, and
     * encoded once the engine takes the last, or once that one is STALE_MS
     * old. Everything here runs on that session's capture thread.
     */
    private final class Pictures implements ImageReader.OnImageAvailableListener, Runnable {
        private static final long EVERY_MS = 50;
        private static final long STALE_MS = 150;
        private final Handler thread;
        private Image held;
        private boolean queued, closed;
        private long last = -EVERY_MS;

        Pictures(Handler thread) { this.thread = thread; }

        @Override
        public void onImageAvailable(ImageReader from) {
            if (closed) return;
            try {
                Image img = from.acquireLatestImage();
                if (img == null) return;
                captureImageSeen = true;
                release();
                held = img;
            } catch (Exception ignored) {
                captureEncodingFailed = true;
                return;
            }
            queue();
        }

        private void queue() {
            if (queued) return;
            long wait = last + EVERY_MS - android.os.SystemClock.uptimeMillis();
            queued = thread.postDelayed(this, Math.max(0, wait));
        }

        @Override
        public void run() {
            queued = false;
            if (closed || held == null) return;
            last = android.os.SystemClock.uptimeMillis();
            // The first image can come before hosting is marked as running, and
            // a still screen sends no second one. Keep it until it can be used.
            if (!running) { queue(); return; }
            if (latestSeq != servedSeq && last - publishedAt < STALE_MS) { queue(); return; }
            try {
                Image.Plane plane = held.getPlanes()[0];
                byte[] encoded = CaptureEncoder.jpeg(plane.getBuffer(), held.getWidth(), held.getHeight(),
                        plane.getPixelStride(), plane.getRowStride(), jpegQuality);
                publish(encoded);
            } catch (Exception ignored) {
                captureEncodingFailed = true;
            } finally {
                release();
            }
        }

        private void release() {
            Image img = held;
            held = null;
            if (img != null) img.close();
        }

        void close() {
            closed = true;
            release();
        }
    }

    // Android 13 to 15 keep sharing while the screen is off, and what they send
    // then is black (measured December 2026). A viewer is told so instead, and
    // sees the screen again with its first picture once it is on.
    static final String[] DARK_WORDS = {"This phone's screen is off", "You'll see it here again when the screen comes on."};
    private final Object darkLock = new Object();
    private byte[] darkPicture;
    private int darkW, darkH;

    // The picture for the viewer: the screen's, or while it is off, the notice.
    // A frame of null only sends the notice, when the screen went off with nothing new on it.
    // While video goes the notice is a still in the video, once, and video
    // waits until the screen comes on (VideoEncoder.queueStill).
    private void publish(byte[] frame) {
        android.os.PowerManager power = getSystemService(android.os.PowerManager.class);
        boolean dark = power != null && !power.isInteractive();
        byte[] picture = dark ? darkPicture() : frame;
        if (picture == null) return;
        VideoEncoder showing;
        synchronized (hostLifecycle) {
            if (!running) return;
            showing = video;
            if (showing == null) {
                if (dark && latestJpeg == picture) return;
                latestJpeg = picture;
                latestSeq++;
                publishedAt = android.os.SystemClock.uptimeMillis();
                return;
            }
        }
        if (dark && !showing.dark()) showing.queueStill(picture);
    }

    private byte[] darkPicture() {
        int w, h;
        // Both sides of the same size: video changes them together.
        synchronized (hostLifecycle) { w = frameW; h = frameH; }
        return darkPicture(w, h);
    }

    // The notice at this size, made once for each size.
    private byte[] darkPicture(int w, int h) {
        synchronized (darkLock) {
            if (w <= 0 || h <= 0) return null;
            if (darkPicture != null && darkW == w && darkH == h) return darkPicture;
            android.graphics.Bitmap b = android.graphics.Bitmap.createBitmap(w, h, android.graphics.Bitmap.Config.ARGB_8888);
            try {
                android.graphics.Canvas c = new android.graphics.Canvas(b);
                c.drawColor(0xFF15171A);
                android.text.TextPaint title = new android.text.TextPaint(android.graphics.Paint.ANTI_ALIAS_FLAG);
                title.setColor(0xFFFFFFFF);
                title.setTextSize(w / 15f);
                title.setTypeface(android.graphics.Typeface.DEFAULT_BOLD);
                android.text.TextPaint text = new android.text.TextPaint(android.graphics.Paint.ANTI_ALIAS_FLAG);
                text.setColor(0xFFC4C8CF);
                text.setTextSize(w / 22f);
                int width = Math.round(w * 0.8f);
                android.text.StaticLayout one = darkLines(DARK_WORDS[0], title, width), two = darkLines(DARK_WORDS[1], text, width);
                float gap = w / 28f;
                c.translate((w - width) / 2f, (h - one.getHeight() - gap - two.getHeight()) / 2f);
                one.draw(c);
                c.translate(0, one.getHeight() + gap);
                two.draw(c);
                java.io.ByteArrayOutputStream out = new java.io.ByteArrayOutputStream();
                if (!b.compress(android.graphics.Bitmap.CompressFormat.JPEG, 80, out)) return null;
                darkPicture = out.toByteArray();
                darkW = w;
                darkH = h;
                return darkPicture;
            } catch (RuntimeException unavailable) {
                return null;
            } finally {
                b.recycle();
            }
        }
    }

    private static android.text.StaticLayout darkLines(String words, android.text.TextPaint paint, int width) {
        return android.text.StaticLayout.Builder.obtain(words, 0, words.length(), paint, width)
                .setAlignment(android.text.Layout.Alignment.ALIGN_CENTER).build();
    }

    // The screen going off may bring no new picture at all: the notice is sent then too.
    // Coming on, video goes on from a keyframe; pictures need nothing, the next one shows it.
    private final android.content.BroadcastReceiver screenChanged = new android.content.BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) {
            Handler capture = captureHandler;
            if (capture == null) return;
            if (Intent.ACTION_SCREEN_ON.equals(intent.getAction())) capture.post(HostSessionService.this::screenBackOn);
            else capture.post(() -> publish(null));
        }
    };
    private boolean screenHeard;

    private void screenBackOn() {
        VideoEncoder showing = runningVideo();
        if (showing != null) showing.screenOn();
    }

    // HostCallbacks

    @Override
    public byte[] capture() {
        synchronized (hostLifecycle) {
            if (!running || latestSeq == servedSeq) return null;
            servedSeq = latestSeq;
            return latestJpeg;
        }
    }

    @Override
    public void setQuality(long q) {
        jpegQuality = CaptureEncoder.quality(q);
    }

    @Override
    public long screenWidth() {
        return frameW;
    }

    @Override
    public long screenHeight() {
        return frameH;
    }

    // ---- Screen video (H.264) ------------------------------------------------
    //
    // The engine asks for video for a viewer that decodes it and makes its
    // video calls one at a time, never on the main or capture thread. Video
    // stops with stopVideo, and also when sharing stops or a turn cannot be
    // followed, so every stop is safe in any order and more than once. The
    // end of a session does not stop it: the engine stops each connection's
    // video itself. No exception leaves these calls: the engine cannot take one.
    //
    // The virtual display is never made again (Android 14 allows one per
    // projection). It switches between the picture reader and the encoder's
    // surface on the capture thread, in the order asked, each switch ignored
    // once a later start or stop has come (videoTurn).

    // Settings, Advanced, "Send screen as video": on unless turned off. Off,
    // every viewer gets pictures, as from a phone without an encoder.
    static final String VIDEO_KEY = "send_screen_video";

    static boolean sendsVideo(Context context) {
        return context.getSharedPreferences("mnet", MODE_PRIVATE).getBoolean(VIDEO_KEY, true);
    }

    /** "WxH" when video started at that size, "" when it did not and pictures go on as before. */
    @Override
    public String startVideo(String codec, long bitrate) {
        try {
            return beginVideo(codec, bitrate);
        } catch (RuntimeException unavailable) {
            return "";
        }
    }

    private String beginVideo(String codec, long bitrate) {
        // A fresh encoder for every start: the first unit a codec makes is a keyframe.
        // The engine relies on a start releasing what ran before, also when
        // it starts nothing: it then sends the older connection's calls nowhere.
        endVideo();
        if (!"h264".equals(codec) || !sendsVideo(this)) return "";
        Mirror shown;
        Handler capture;
        int knownW, knownH, knownRotation, dpi;
        synchronized (hostLifecycle) {
            if (!running || mirror == null || reader == null || captureHandler == null) return "";
            shown = mirror;
            capture = captureHandler;
            knownW = captureDisplayW;
            knownH = captureDisplayH;
            knownRotation = captureRotation;
            dpi = captureDpi;
        }
        // The screen as it is now: a phone turned since sharing started is shared turned.
        int[] found = screenNow(knownW, knownH, knownRotation);
        int[] screen = found != null ? found : new int[]{knownW, knownH, knownRotation};
        int rate = (int) Math.max(1, Math.min(Integer.MAX_VALUE, bitrate));
        VideoEncoder encoder = encoders.get();
        if (encoder == null) return "";
        boolean live = false;
        try {
            int[] size = encoder.size(screen[0], screen[1]);
            if (size == null || !encoder.start(size[0], size[1], rate)) return "";
            android.view.Surface input = encoder.surface();
            if (input == null) return "";
            int w = size[0], h = size[1], turn;
            synchronized (hostLifecycle) {
                turn = ++videoTurn;
            }
            java.util.concurrent.CountDownLatch switched = new java.util.concurrent.CountDownLatch(1);
            java.util.concurrent.atomic.AtomicBoolean drawn = new java.util.concurrent.atomic.AtomicBoolean();
            // No surface while the size changes, so neither the reader nor the
            // encoder is ever handed a frame of the other's size.
            boolean posted = capture.post(() -> {
                try {
                    if (!videoTurnIs(turn, shown)) return;
                    shown.setSurface(null);
                    shown.resize(w, h, dpi);
                    shown.setSurface(input);
                    drawn.set(true);
                } catch (RuntimeException refused) {
                } finally {
                    switched.countDown();
                }
            });
            boolean done = posted && awaitSwitch(switched);
            int back = 0;
            synchronized (hostLifecycle) {
                live = done && drawn.get() && turn == videoTurn && running && mirror == shown;
                if (live) {
                    video = encoder;
                    videoBitrate = rate;
                    frameW = w;
                    frameH = h;
                    captureDisplayW = screen[0];
                    captureDisplayH = screen[1];
                    captureRotation = screen[2];
                    inputMapChanged();
                } else {
                    back = ++videoTurn; // a switch still on its way does nothing now
                }
            }
            if (!live) {
                // The display may draw into the encoder already: back to pictures
                // before it is released, unless the capture thread is stuck.
                java.util.concurrent.CountDownLatch restored = toPictures(back, shown, capture);
                if (done) awaitSwitch(restored);
                return "";
            }
            // A start with the screen already off shows the notice.
            capture.post(() -> publish(null));
            // From here the video turns with the screen, and a look at it
            // now catches a turn while video started.
            listenForTurns(encoder);
            return w + "x" + h;
        } finally {
            if (!live) encoder.stop();
        }
    }

    // ---- The video turns with the phone ---------------------------------
    //
    // While video goes, the phone's own screen turning (or changing size)
    // is heard of on the capture thread, and once it has settled the video
    // turns with it (turnVideo): input keeps working, in the turned screen.
    // Pictures do not turn: with them a turn ends control as it always has.

    /** The sides of a w-by-h screen after this many quarter turns (Surface.ROTATION_0 to ROTATION_270, or the difference of two). */
    static int[] turned(int w, int h, int rotation) {
        return (rotation & 1) == 0 ? new int[]{w, h} : new int[]{h, w};
    }

    /**
     * The screen as the video must show it, {width, height, rotation}, from
     * the size and rotation the display reports and the geometry known
     * before. The rotation is Android's own. The size follows from it: right
     * after a turn Android can still report the size from before it for a
     * moment (or the turned size before the rotation), so a size that is
     * only the turned one's sides swapped is taken as the turned one. Any
     * other size is the display's own new size (a fold, a new resolution).
     */
    static int[] turnedScreen(int w, int h, int rotation, int knownW, int knownH, int knownRotation) {
        int[] sides = turned(knownW, knownH, rotation - knownRotation);
        boolean same = (w == sides[0] && h == sides[1]) || (w == sides[1] && h == sides[0]);
        return same ? new int[]{sides[0], sides[1], rotation} : new int[]{w, h, rotation};
    }

    // The phone's screen now (turnedScreen), or null when it cannot be read.
    private int[] screenNow(int knownW, int knownH, int knownRotation) {
        try {
            WindowManager wm = (WindowManager) getSystemService(Context.WINDOW_SERVICE);
            DisplayMetrics dm = new DisplayMetrics();
            wm.getDefaultDisplay().getRealMetrics(dm);
            return turnedScreen(dm.widthPixels, dm.heightPixels, wm.getDefaultDisplay().getRotation(), knownW, knownH, knownRotation);
        } catch (RuntimeException unavailable) {
            return null;
        }
    }

    // The phone's own screen changing. The virtual display video resizes is
    // a display too, and changes with every turn: it is not listened to.
    private final DisplayManager.DisplayListener turns = new DisplayManager.DisplayListener() {
        @Override public void onDisplayAdded(int id) { }
        @Override public void onDisplayRemoved(int id) { }
        @Override public void onDisplayChanged(int id) {
            if (id == android.view.Display.DEFAULT_DISPLAY) askTurn();
        }
    };

    private final Runnable turnCheck = () -> {
        try {
            turnVideo();
        } catch (RuntimeException unavailable) {
        }
    };

    // While this encoder is the video, Android tells of the screen's
    // changes on the capture thread. Starting and stopping to listen are
    // each one step under hostLifecycle (inject already reads the display
    // under it), so a stop and a newer start never undo each other.
    private void listenForTurns(VideoEncoder encoder) {
        synchronized (hostLifecycle) {
            if (!running || video != encoder || captureHandler == null) return;
            try {
                DisplayManager displays = getSystemService(DisplayManager.class);
                if (displays != null) displays.registerDisplayListener(turns, captureHandler);
            } catch (RuntimeException unavailable) {
                // Unheard, a turn is still noticed at the next tap (inject).
            }
            askTurn();
        }
    }

    // Once no video runs (a newer start may listen already). Safe more than
    // once, and when nothing is listened to.
    private void stopListeningForTurns() {
        synchronized (hostLifecycle) {
            if (running && video != null) return;
            try {
                DisplayManager displays = getSystemService(DisplayManager.class);
                if (displays != null) displays.unregisterDisplayListener(turns);
            } catch (RuntimeException gone) {
            }
            turnAsked = false;
            if (captureHandler != null) captureHandler.removeCallbacks(turnCheck);
        }
    }

    // The screen changed, or a tap found it changed: a look at it on the
    // capture thread once it has settled. A rotation comes as several
    // changes in a moment (its size, its rotation), and this is one look
    // for all of them: it is not put off by more, so a stream of changes
    // (a refresh rate that keeps moving) never holds a turn back. Any thread.
    private void askTurn() {
        synchronized (hostLifecycle) {
            if (turnAsked || !running || video == null || captureHandler == null) return;
            turnAsked = captureHandler.postDelayed(turnCheck, turnSettleMs);
        }
    }

    // On the capture thread, where every display switch happens. While video
    // goes it turns with the screen: an encoder at the turned size is started
    // and the display switched to it, then in one step under hostLifecycle it
    // takes the old one's place with the geometry input maps through, and the
    // old one stops. A fresh encoder's first unit is a keyframe, and nextVideo
    // always finds an encoder: none would end the viewer's screen.
    //
    // A phone that runs one encoder at a time refuses the second. Then the old
    // one stops first and stays the video, stopped, so that nextVideo waits on
    // it (awaitNextEncoder) and gets null, never FAILED, until the next one
    // takes over. If none starts at the turned size, one at the old size takes
    // over and only control ends, as it does for pictures. If none starts at
    // all, video ends, and the viewer's screen with it: coming back, it starts
    // again with the encoder free. While the old encoder still runs, a turn
    // that cannot be followed keeps it, and only control ends.
    // A half turn, or a size the video already has, needs no new encoder.
    private void turnVideo() {
        VideoEncoder old;
        Mirror shown;
        int turn, bitrate, dpi, knownW, knownH, knownRotation, oldW, oldH;
        synchronized (hostLifecycle) {
            turnAsked = false;
            old = video;
            if (!running || old == null || mirror == null) return;
            shown = mirror;
            turn = videoTurn;
            bitrate = videoBitrate;
            dpi = captureDpi;
            knownW = captureDisplayW;
            knownH = captureDisplayH;
            knownRotation = captureRotation;
            oldW = frameW;
            oldH = frameH;
        }
        int[] screen = screenNow(knownW, knownH, knownRotation);
        if (screen == null || (screen[0] == knownW && screen[1] == knownH && screen[2] == knownRotation)) return;
        // Tried already, and control has ended: changes of other kinds (the
        // screen's state, its refresh rate) do not make encoders again.
        if (old == refusedFor && java.util.Arrays.equals(screen, refusedScreen)) return;
        // The size startVideo would choose for this screen. Every encoder
        // comes from the same factory, so the running one can say.
        int[] size = old.size(screen[0], screen[1]);
        if (size != null && size[0] == oldW && size[1] == oldH) {
            synchronized (hostLifecycle) {
                if (turn == videoTurn && video == old && running) {
                    captureDisplayW = screen[0];
                    captureDisplayH = screen[1];
                    captureRotation = screen[2];
                    inputMapChanged();
                }
            }
            return;
        }
        VideoEncoder taking = null;
        boolean live = false;
        try {
            // Make before break: the old encoder runs until the fresh one has taken over.
            taking = startEncoder(size, bitrate);
            boolean oldStopped = false;
            if (taking == null && size != null && stillTurning(turn, shown, old)) {
                // Refused, as by a phone that runs one encoder at a time: the old
                // one goes first, the display no longer drawing into it.
                try {
                    shown.setSurface(null);
                } catch (RuntimeException released) {
                }
                old.stop();
                oldStopped = true;
                taking = startEncoder(size, bitrate);
            }
            if (taking == null) {
                if (oldStopped) restoreOrEndVideo(turn, shown, old, oldW, oldH, bitrate, dpi, screen);
                else turnRefused(turn, old, screen);
                return;
            }
            darkIfOff(taking, size[0], size[1]);
            boolean switched = false;
            if (stillTurning(turn, shown, old)) {
                try {
                    shown.setSurface(null);
                    shown.resize(size[0], size[1], dpi);
                    shown.setSurface(taking.surface());
                    switched = true;
                } catch (RuntimeException refused) {
                }
            }
            boolean current;
            synchronized (hostLifecycle) {
                current = turn == videoTurn && video == old && running && mirror == shown;
                if (current && switched) {
                    video = taking;
                    frameW = size[0];
                    frameH = size[1];
                    captureDisplayW = screen[0];
                    captureDisplayH = screen[1];
                    captureRotation = screen[2];
                    inputMapChanged();
                    live = true;
                }
            }
            if (live) {
                videoSwitched();
                // The screen may have gone off since: the notice, at the turned size.
                publish(null);
                int asked;
                synchronized (hostLifecycle) {
                    asked = videoBitrate;
                }
                if (asked != bitrate) taking.setBitrate(asked);
                return;
            }
            if (!current) {
                // Video stopped or started again meanwhile. What that posted
                // here, behind this, sets the display; only the surface about to
                // be released must not be drawn into.
                try {
                    shown.setSurface(null);
                } catch (RuntimeException released) {
                }
                return;
            }
            // The display refused the turned size.
            if (oldStopped) {
                // The one encoder this phone may run goes before another is asked for.
                taking.stop();
                restoreOrEndVideo(turn, shown, old, oldW, oldH, bitrate, dpi, screen);
                return;
            }
            // The old encoder runs on: the display back on it, at its size.
            try {
                shown.setSurface(null);
                shown.resize(oldW, oldH, dpi);
                shown.setSurface(old.surface());
            } catch (RuntimeException released) {
            }
            turnRefused(turn, old, screen);
        } finally {
            if (!live && taking != null) taking.stop();
            // Once the fresh encoder has taken over, the old one is this turn's to stop, whatever happened after.
            if (live) old.stop();
        }
    }

    // The old encoder stopped first and none took over at the turned size: one
    // at the old size and geometry takes over, with control ended. If none
    // starts, video ends: nextVideo gives FAILED from here on, the display is
    // back on the picture reader, and pictures are what they were before video.
    private void restoreOrEndVideo(int turn, Mirror shown, VideoEncoder old, int oldW, int oldH, int bitrate, int dpi, int[] screen) {
        VideoEncoder back = startEncoder(new int[]{oldW, oldH}, bitrate);
        boolean live = false;
        try {
            if (back != null) {
                darkIfOff(back, oldW, oldH);
                boolean switched = false;
                if (stillTurning(turn, shown, old)) {
                    try {
                        shown.setSurface(null);
                        shown.resize(oldW, oldH, dpi);
                        shown.setSurface(back.surface());
                        switched = true;
                    } catch (RuntimeException refused) {
                    }
                }
                synchronized (hostLifecycle) {
                    if (switched && turn == videoTurn && video == old && running && mirror == shown) {
                        video = back;
                        live = true;
                    }
                }
                if (live) {
                    videoSwitched();
                    int asked;
                    synchronized (hostLifecycle) {
                        asked = videoBitrate;
                    }
                    if (asked != bitrate) back.setBitrate(asked);
                    turnRefused(turn, back, screen);
                    return;
                }
            }
            ImageReader pictures = null;
            int w = 0, h = 0;
            synchronized (hostLifecycle) {
                if (turn == videoTurn && video == old && running && mirror == shown && reader != null) {
                    video = null;
                    videoTurn++;
                    frameW = jpegW;
                    frameH = jpegH;
                    captureDisplayW = jpegDisplayW;
                    captureDisplayH = jpegDisplayH;
                    captureRotation = jpegRotation;
                    inputMapChanged();
                    latestJpeg = null;
                    servedSeq = latestSeq;
                    pictures = reader;
                    w = jpegW;
                    h = jpegH;
                }
            }
            if (pictures == null) {
                // Video stopped or started again meanwhile: what that posted here sets the display.
                try {
                    shown.setSurface(null);
                } catch (RuntimeException released) {
                }
                return;
            }
            videoSwitched();
            stopListeningForTurns();
            try {
                shown.setSurface(null);
                shown.resize(w, h, dpi);
                shown.setSurface(pictures.getSurface());
            } catch (RuntimeException released) {
            }
            log("the screen turned and video could not follow it; the viewer's screen starts again");
            publish(null);
        } finally {
            if (!live && back != null) back.stop();
        }
    }

    // An encoder started at this size, with its surface, or null.
    private VideoEncoder startEncoder(int[] size, int bitrate) {
        if (size == null) return null;
        VideoEncoder encoder;
        try {
            encoder = encoders.get();
        } catch (RuntimeException none) {
            return null;
        }
        if (encoder == null) return null;
        if (encoder.start(size[0], size[1], bitrate) && encoder.surface() != null) return encoder;
        encoder.stop();
        return null;
    }

    // With the screen off, an encoder about to take over shows the notice at
    // its own size from its first unit: no black video goes first.
    private void darkIfOff(VideoEncoder encoder, int w, int h) {
        if (interactive()) return;
        byte[] notice = darkPicture(w, h);
        if (notice != null) encoder.queueStill(notice);
    }

    // A turn this video cannot follow: control ends, once, as it does for
    // pictures, and this screen is not tried again for this encoder.
    private void turnRefused(int turn, VideoEncoder showing, int[] screen) {
        refusedFor = showing;
        refusedScreen = screen;
        boolean ended;
        synchronized (hostLifecycle) {
            ended = turn == videoTurn && video == showing && running && !inputGeometryInvalid;
            if (ended) inputGeometryInvalid = true;
        }
        if (ended) {
            controlUnavailable();
            log("display changed; stop and start sharing again to use remote control");
        }
    }

    // Wakes a nextVideo waiting on a stopped encoder (awaitNextEncoder): the video is another now, or none.
    private void videoSwitched() {
        synchronized (videoSwitch) {
            videoSwitch.notifyAll();
        }
    }

    // While the screen turns on a phone that runs one encoder at a time, the
    // video is the stopped old encoder until the next takes over: the engine
    // waits for that, up to the time it asked to wait, instead of asking again at once.
    private void awaitNextEncoder(VideoEncoder stopped, long until) {
        synchronized (videoSwitch) {
            while (true) {
                synchronized (hostLifecycle) {
                    if (!running || video != stopped) return;
                }
                long left = (until - System.nanoTime()) / 1_000_000;
                if (left <= 0) return;
                try {
                    videoSwitch.wait(left);
                } catch (InterruptedException interrupted) {
                    Thread.currentThread().interrupt();
                    return;
                }
            }
        }
    }

    private boolean stillTurning(int turn, Mirror shown, VideoEncoder old) {
        synchronized (hostLifecycle) {
            return turn == videoTurn && running && mirror == shown && video == old;
        }
    }

    private boolean videoTurnIs(int turn, Mirror shown) {
        synchronized (hostLifecycle) {
            return turn == videoTurn && running && mirror == shown;
        }
    }

    // Waits for a display switch on the capture thread, VIDEO_SWITCH_MS at most. Never called on that thread.
    private static boolean awaitSwitch(java.util.concurrent.CountDownLatch switched) {
        try {
            return switched.await(VIDEO_SWITCH_MS, TimeUnit.MILLISECONDS);
        } catch (InterruptedException stopped) {
            Thread.currentThread().interrupt();
            return false;
        }
    }

    // The display back on the picture reader at the picture size, on the
    // capture thread, behind any switch to video posted before it. The latch
    // opens once that is done, or not needed: a later start or stop took
    // over, sharing stopped, or there is no capture.
    private java.util.concurrent.CountDownLatch toPictures(int turn, Mirror shown, Handler capture) {
        java.util.concurrent.CountDownLatch done = new java.util.concurrent.CountDownLatch(1);
        Runnable back = () -> {
            try {
                ImageReader pictures;
                int w, h, dpi;
                synchronized (hostLifecycle) {
                    if (turn != videoTurn || !running || mirror != shown || reader == null) return;
                    pictures = reader;
                    w = jpegW;
                    h = jpegH;
                    dpi = captureDpi;
                }
                shown.setSurface(null);
                shown.resize(w, h, dpi);
                shown.setSurface(pictures.getSurface());
            } catch (RuntimeException released) {
            } finally {
                done.countDown();
            }
        };
        if (shown == null || capture == null || !capture.post(back)) done.countDown();
        return done;
    }

    // Stops video and goes back to pictures: the engine's geometry and input
    // are the picture's again at once, the display is back on the reader,
    // and then the encoder is released, before this returns, so that a start
    // right after it can have the hardware encoder. The picture from before
    // video is not served: a viewer of pictures next gets a new one, or the
    // notice while the screen is off. Called on an engine thread, never the
    // main or capture thread (it waits for the latter).
    private void endVideo() {
        VideoEncoder ending;
        Mirror shown;
        Handler capture;
        int turn;
        synchronized (hostLifecycle) {
            ending = video;
            if (ending == null) return;
            video = null;
            turn = ++videoTurn;
            frameW = jpegW;
            frameH = jpegH;
            // Pictures were set up for the display capture started with, whichever way the video had turned since.
            captureDisplayW = jpegDisplayW;
            captureDisplayH = jpegDisplayH;
            captureRotation = jpegRotation;
            inputMapChanged();
            latestJpeg = null;
            servedSeq = latestSeq;
            shown = running ? mirror : null;
            capture = captureHandler;
        }
        videoSwitched();
        stopListeningForTurns();
        awaitSwitch(toPictures(turn, shown, capture));
        ending.stop();
        if (shown != null && capture != null) capture.post(() -> publish(null));
    }

    private VideoEncoder runningVideo() {
        synchronized (hostLifecycle) {
            return running ? video : null;
        }
    }

    /** The next unit, or null when none came within about waitMs. Never waits longer. */
    @Override
    public byte[] nextVideo(long waitMs) {
        long wait = Math.max(0, Math.min(waitMs, 1_000));
        try {
            VideoEncoder showing = runningVideo();
            // The engine asks only between its start and its stop of video:
            // with no encoder, this phone stopped it (sharing stopped, a turn
            // it could not follow), and the screen ends instead of freezing.
            if (showing == null) return VideoEncoder.FAILED;
            // A screen that came on unheard (a broadcast missed) is noticed here.
            if (showing.dark() && interactive()) showing.screenOn();
            long until = System.nanoTime() + wait * 1_000_000L;
            byte[] unit = showing.next(wait);
            // Stopped first while the screen turns (turnVideo): the next encoder is waited for.
            if (unit == null && showing.stopped()) awaitNextEncoder(showing, until);
            return unit;
        } catch (RuntimeException unavailable) {
            return null;
        }
    }

    private boolean interactive() {
        android.os.PowerManager power = getSystemService(android.os.PowerManager.class);
        return power == null || power.isInteractive();
    }

    @Override
    public void setVideoBitrate(long bitrate) {
        try {
            int rate = (int) Math.max(1, Math.min(Integer.MAX_VALUE, bitrate));
            VideoEncoder showing;
            synchronized (hostLifecycle) {
                videoBitrate = rate;
                showing = running ? video : null;
            }
            if (showing != null) showing.setBitrate(rate);
        } catch (RuntimeException unavailable) {
        }
    }

    @Override
    public void requestKeyFrame() {
        try {
            VideoEncoder showing = runningVideo();
            if (showing != null) showing.requestKeyFrame();
        } catch (RuntimeException unavailable) {
        }
    }

    @Override
    public void stopVideo() {
        try {
            endVideo();
        } catch (RuntimeException unavailable) {
        }
    }

    // ---- Input from a viewer with control -------------------------------------
    //
    // One session.InputEvent: a finger (pointer: down, move, up and cancel with
    // the finger's id, from live touch, and the older whole click and scroll),
    // Back, Home, Recents or Notifications (nav), or typing (key, Android 13 and
    // later). Anything else is refused rather than reinterpreted. Go's omitempty
    // leaves zero values out: an absent x, y or id is 0. A finger never stays
    // down because of a check: a move or up that cannot be used lets it go.

    @Override
    public void inject(String evJson) {
        org.json.JSONObject event;
        try {
            event = new org.json.JSONObject(evJson);
        } catch (Exception unreadable) {
            return;
        }
        String kind = event.optString("kind"), action = event.optString("action");
        if ("pointer".equals(kind) && "cancel".equals(action)) {
            // Letting go is never refused, also after control has ended: Go lets go
            // of every finger the viewer holds then, after this phone ended it.
            double id = whole(event, "id");
            if (id >= 0 && id <= Integer.MAX_VALUE) letGo((int) id);
            return;
        }
        synchronized(hostLifecycle){
            if (!running || !control.allowed() || inputGeometryInvalid || frameW <= 0 || frameH <= 0) return;
            if ("pointer".equals(kind)) pointer(event, action);
            else if ("nav".equals(kind)) navigate(event);
            else if ("key".equals(kind)) type(event);
        }
    }

    // What input maps through (the picture's size, the screen's size and
    // rotation) changed: a finger the viewer holds must not go on in a screen
    // that turned or moved under it, so every finger lets go. Called with
    // hostLifecycle held, wherever they change.
    private static void inputMapChanged() {
        MnetAccessibilityService.letGoOfEveryFinger();
    }

    // A whole number in the event, 0 when it is not there, NaN when it is there and is not one.
    private static double whole(org.json.JSONObject event, String key) {
        if (!event.has(key)) return 0;
        Object raw = event.opt(key);
        if (!(raw instanceof Number)) return Double.NaN;
        double value = ((Number) raw).doubleValue();
        return Double.isInfinite(value) || value != Math.floor(value) ? Double.NaN : value;
    }

    // Mnet's Accessibility service, or null. Without it input is dropped, and once
    // the service is switched off control ends. Otherwise Android has the service
    // stopped for a moment while it stays switched on
    // (MnetAccessibilityService.onUnbind). Called with hostLifecycle held.
    private MnetAccessibilityService accessibility() {
        MnetAccessibilityService svc = MnetAccessibilityService.instance();
        if (svc == null && !MnetAccessibilityService.switchedOn(this)) accessibilityLost();
        return svc;
    }

    // The finger lets go at once, without a tap (StrokeEngine.cancel).
    private static void letGo(int id) {
        MnetAccessibilityService svc = MnetAccessibilityService.instance();
        if (svc != null) svc.inject("{\"kind\":\"pointer\",\"action\":\"cancel\",\"id\":" + id + "}", 1f);
    }

    // Called with hostLifecycle held.
    private void pointer(org.json.JSONObject event, String action) {
        boolean live = "down".equals(action) || "move".equals(action) || "up".equals(action);
        if (!live && !"click".equals(action) && !"scroll".equals(action)) return;
        // A finger that is down: one that cannot be used lets go.
        boolean held = "move".equals(action) || "up".equals(action);
        double id = whole(event, "id");
        if (!(id >= 0 && id <= Integer.MAX_VALUE)) return;
        int finger = (int) id;
        // The picture the viewer saw, or from an older viewer that does not say, the one shown now.
        double fw = whole(event, "fw"), fh = whole(event, "fh");
        if (!(fw >= 0 && fh >= 0 && fw <= Integer.MAX_VALUE && fh <= Integer.MAX_VALUE) || (fw == 0) != (fh == 0)) {
            if (held) letGo(finger);
            return;
        }
        int w = fw > 0 ? (int) fw : frameW, h = fh > 0 ? (int) fh : frameH;
        if ((w > h) != (frameW > frameH)) {
            // Made against the picture from before the phone turned: it would land
            // somewhere else now.
            if (held) letGo(finger);
            return;
        }
        double x = whole(event, "x"), y = whole(event, "y");
        if (!(x >= 0 && y >= 0 && x < w && y < h)) {
            // A finger dragged past the picture's edge stays on the edge. Anything
            // else outside the picture, or a point that cannot be read, is refused.
            if (!held) return;
            if (Double.isNaN(x) || Double.isNaN(y)) {
                letGo(finger);
                return;
            }
            x = Math.max(0, Math.min(w - 1, x));
            y = Math.max(0, Math.min(h - 1, y));
        }
        if (w != frameW || h != frameH) {
            // The same shape at another size: into the picture shown now.
            x = Math.min(frameW - 1, Math.floor(x * frameW / w));
            y = Math.min(frameH - 1, Math.floor(y * frameH / h));
        }
        MnetAccessibilityService svc = accessibility();
        if (svc == null) return;
        WindowManager wm = (WindowManager) getSystemService(Context.WINDOW_SERVICE);
        DisplayMetrics dm = new DisplayMetrics();
        wm.getDefaultDisplay().getRealMetrics(dm);
        if (video != null) {
            // Video turns with the screen (turnVideo). Until it has, input is
            // dropped, never mapped into a screen the video no longer shows, and
            // control stays: the turn is on its way, asked for here too in case
            // Android's word of it is late. A finger lets go.
            int[] now = turnedScreen(dm.widthPixels, dm.heightPixels, wm.getDefaultDisplay().getRotation(),
                    captureDisplayW, captureDisplayH, captureRotation);
            if (now[0] != captureDisplayW || now[1] != captureDisplayH || now[2] != captureRotation) {
                askTurn();
                if (held) letGo(finger);
                return;
            }
            // In screen pixels, through the bars Android's mirroring leaves. A tap
            // on a bar is dropped; a finger is taken to the nearest edge of the
            // screen, so a swipe from the edge of the picture starts at the edge.
            float[] at = live ? VideoEncoder.nearestOnScreen(x, y, frameW, frameH, captureDisplayW, captureDisplayH)
                    : VideoEncoder.onScreen(x, y, frameW, frameH, captureDisplayW, captureDisplayH);
            if (at != null) svc.inject(pointerEvent(action, finger, at[0], at[1], event), 1f);
            else if (held) letGo(finger);
            return;
        }
        // Pictures are not set up again on rotation/resize. Never map
        // an old capture coordinate system into a different display.
        if (dm.widthPixels != captureDisplayW || dm.heightPixels != captureDisplayH
                || wm.getDefaultDisplay().getRotation() != captureRotation) {
            inputGeometryInvalid = true;
            controlUnavailable();
            log("display changed; stop and start sharing again to use remote control");
            return;
        }
        float scale = (float) dm.widthPixels / frameW;
        svc.inject(pointerEvent(action, finger, x, y, event), scale);
    }

    // What the accessibility service is given: what it needs and nothing else the viewer sent.
    private static String pointerEvent(String action, int id, double x, double y, org.json.JSONObject event) {
        try {
            org.json.JSONObject out = new org.json.JSONObject().put("kind", "pointer").put("action", action)
                    .put("id", id).put("x", x).put("y", y);
            // Up unless it says down, as scroll has always been.
            if ("scroll".equals(action)) out.put("dy", event.optDouble("dy", -300) < 0 ? -1 : 1);
            return out.toString();
        } catch (org.json.JSONException impossible) {
            return null;
        }
    }

    // Back, Home, Recents or Notifications. Called with hostLifecycle held.
    private void navigate(org.json.JSONObject event) {
        Object key = event.opt("key");
        if (!(key instanceof String) || StrokeEngine.globalAction((String) key) < 0) return;
        MnetAccessibilityService svc = accessibility();
        if (svc != null) svc.navigate((String) key);
    }

    // Text, Enter or Backspace into the field open on this phone. Android 13 and
    // later only (AccessibilityService.InputMethod): an older phone never says it
    // takes typing, and is never sent it. Called with hostLifecycle held.
    private void type(org.json.JSONObject event) {
        if (Build.VERSION.SDK_INT < 33) return;
        Object text = event.opt("text"), key = event.opt("key");
        if (text != null && !(text instanceof String) || key != null && !(key instanceof String)) return;
        String typed = (String) text, named = (String) key;
        if (!RemoteKeys.valid(typed, named)) return;
        MnetAccessibilityService svc = accessibility();
        if (svc != null) svc.type(typed == null || typed.isEmpty() ? null : typed, named == null || named.isEmpty() ? null : named);
    }

    @Override
    public boolean acceptSession(String peerNodeName) {
        if (!running) return false;
        if (autoAccept && inWorkspace(this)) {
            // Chosen in a network joined with an invite; this phone is in a workspace now.
            autoAccept = false;
            log("auto-accept is off in a workspace; viewing requests are asked");
        }
        if (autoAccept) {
            synchronized(hostLifecycle){if(!running)return false;control.begin();clearWireControl();MnetAccessibilityService.setHosting(false);}
            log("accepted viewing from " + peerNodeName + " (view-only auto-accept)");
            setViewing(People.name(peerNodeName));
            return true;
        }
        SessionConsent.Request request;
        synchronized (hostLifecycle) {
            if (!running) return false;
            request = CONSENT.begin(this);
        }
        if (request == null) return false;
        lastAsk = new String[]{peerNodeName, request.id};
        // The broadcast below only reaches the hosting page while it is in front.
        if (!pageInFront) notifyPendingRequest();
        screen.nudge();
        Intent ask = new Intent(ACTION_ASK).putExtra(EXTRA_PEER, peerNodeName)
                .putExtra(EXTRA_REQUEST, request.id);
        ask.setPackage(getPackageName());
        sendBroadcast(ask);
        try {
            boolean accepted=CONSENT.await(request, consentWaitMillis, TimeUnit.MILLISECONDS);
            synchronized(hostLifecycle){
                if(!accepted||!running)return false;
                control.begin();clearWireControl();MnetAccessibilityService.setHosting(false);
                log("viewing approved; remote control is off");
                setViewing(People.name(peerNodeName));
                return true;
            }
        } catch (InterruptedException ignored) {
            Thread.currentThread().interrupt();
        } finally {
            // Answered, timed out, or ended by stopping: nobody is waiting any more.
            clearRequestNotification();
        }
        return false;
    }

    @Override
    public void onControl(String stateJson){
        synchronized(hostLifecycle){
            if(!running||control.current()==null)return;
            try{
                org.json.JSONObject state=new org.json.JSONObject(stateJson);
                String session=state.optString("session"),request=state.optString("request");
                if(session.isEmpty()||request.isEmpty())return;
                org.json.JSONObject current=currentWireControl();
                // Only about the request the engine holds now, and as the engine says it now: its
                // revision may have moved on since it told this (what the phone takes changed,
                // RefreshControlInputs, or the request was answered or taken back).
                if(!session.equals(current.optString("session"))||!request.equals(current.optString("request")))return;
                String mode=current.optString("state");
                long revision=current.optLong("revision");
                if(session.equals(wireSession)&&revision<=wireRevision)return;
                if("allowed".equals(mode)){
                    // Control the engine gave by itself: the person here allowed it earlier in
                    // this session and the viewer came back, or Always allow covers control.
                    if(control.allowed()){wireSession=session;wireRequest=request;wireRevision=revision;publishHostingState();return;}
                    if(!unattended||!"control".equals(unattendedLevel))return;
                    wireSession=session;wireRequest=request;wireRevision=revision;controlAsked=false;
                    grantedControl(session,request);
                    return;
                }
                if(!"pending".equals(mode)&&!(session.equals(wireSession)&&request.equals(wireRequest)))return;
                control.begin();MnetAccessibilityService.setHosting(false);
                wireSession=session;wireRequest=request;wireRevision=revision;
                controlAsked="pending".equals(mode);
                log(controlAsked?"Viewer requested control; input remains off until you allow it.":"Control request canceled; viewing continues.");
            }catch(Exception invalid){control.end();MnetAccessibilityService.setHosting(false);controlAsked=false;}
        }
        // The question opens by itself on the hosting page; elsewhere, the notification leads there.
        // A cancelled request closes an open question (publishHostingState).
        if(controlAsked){
            sendBroadcast(new Intent(ACTION_CONTROL_ASK).setPackage(getPackageName()));
            if(!pageInFront)notifyControlRequest();
            screen.nudge();
        }else clearControlNotification();
        publishHostingState();
    }

    // Always allow covers control: input is on at once if Android lets Mnet tap.
    // Otherwise the viewer is told a setting here must be turned on first.
    // Called with hostLifecycle held.
    private void grantedControl(String session,String request){
        if(MnetAccessibilityService.instance()!=null&&!inputGeometryInvalid&&control.decide(control.current(),true)){
            MnetAccessibilityService.setHosting(true);
            log("control without asking (Always allow); tap Stop to end it");
            return;
        }
        Node engine=node;
        engine(()->{
            try{
                if(inputGeometryInvalid)engine.revokeSessionControl(session,request);
                else engine.refuseSessionControlForSetting(session,request);
            }catch(Exception ignored){}
        });
        log("Control unavailable. Enable Accessibility, then ask the viewer to request again.");
    }

    private static final int STOPPED_NOTIF_ID = 6;
    // Android ended screen sharing that was on for Always allow (some phones do
    // when they lock). Nobody can open this phone without asking until it is
    // started again, and the person is told so.
    private void tellSharingStopped(){
        try{
            Notification n=VpnPlatform.notification(this,REQUEST_CHANNEL,"Viewing requests",true)
                    .setContentTitle("Screen sharing has stopped")
                    .setContentText("Always allow works again when you start sharing in Mnet.")
                    .setSmallIcon(R.drawable.mnet_notification)
                    .setAutoCancel(true)
                    .setContentIntent(android.app.PendingIntent.getActivity(this,1,new Intent(this,MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                            android.app.PendingIntent.FLAG_IMMUTABLE|android.app.PendingIntent.FLAG_UPDATE_CURRENT))
                    .build();
            getSystemService(android.app.NotificationManager.class).notify(STOPPED_NOTIF_ID,n);
        }catch(RuntimeException unavailable){}
    }

    // What control includes, in the same words wherever it is given.
    static final String CONTROL_INCLUDES="tap, swipe, type and use Back, Home, Recents and the notification shade";
    // What allowing control lets a viewer do, as the question and its notification say it.
    static String controlWords(String who){
        return who+" will be able to "+CONTROL_INCLUDES+" on this phone for this session. You can stop at any time. Viewing continues if you decline.";
    }

    private static final int CONTROL_NOTIF_ID = 4;
    // Like a viewing request: the notification only opens the hosting page,
    // where the person answers. Nothing here can allow control.
    private void notifyControlRequest(){
        synchronized(requestNotice){
            String who=viewing();if(who==null||who.isEmpty())who="A viewer";
            Notification.Builder builder=VpnPlatform.notification(this,REQUEST_CHANNEL,"Viewing requests",true)
                    .setContentTitle("Control request")
                    .setContentText(who+" wants to control your screen. Open Mnet to allow or decline.")
                    .setStyle(new Notification.BigTextStyle().bigText(who+" wants to control your screen. "+controlWords(who)+" Open Mnet to allow or decline."))
                    .setSmallIcon(R.drawable.mnet_notification)
                    .setAutoCancel(true)
                    .setContentIntent(openHostingPage());
            lockScreenNotice(builder,"Control request");
            getSystemService(android.app.NotificationManager.class).notify(CONTROL_NOTIF_ID,builder.build());
        }
    }
    private void clearControlNotification(){
        synchronized(requestNotice){
            android.app.NotificationManager nm=getSystemService(android.app.NotificationManager.class);
            if(nm!=null)nm.cancel(CONTROL_NOTIF_ID);
        }
    }

    @Override
    public void onChat(String msgJson) {
        // The engine hands over its own record. The person reads who said what.
        try {
            org.json.JSONObject message = new org.json.JSONObject(msgJson);
            String text = message.optString("text");
            if (!text.isEmpty()) log("message from " + message.optString("from", "viewer") + ": " + text);
        } catch (Exception unreadable) {
        }
    }

    @Override
    public void onFile(String name, long size) {
        log("received file: " + name + " (" + size + " bytes)");
    }

    // What this phone takes from a viewer with control, for the viewer to offer
    // (HostCallbacks.ControlInputs): touch, and Back, Home, Recents and the notification shade, while
    // Mnet's Accessibility service is connected; typing too from Android 13, once
    // Android has given the service its input method. On the engine's threads.
    @Override
    public String controlInputs() {
        MnetAccessibilityService svc = MnetAccessibilityService.instance();
        if (svc == null) return "";
        return Build.VERSION.SDK_INT >= 33 && svc.typingReady() ? "touch,nav,text" : "touch,nav";
    }

    // Mnet's Accessibility service connected or went, or Android gave it its
    // input method: a viewer with control hears what this phone takes now. On the
    // engine worker, never on the main thread.
    static void inputsChanged() {
        HostSessionService host = currentHost;
        if (host == null) return;
        engine(() -> {
            Node engine;
            synchronized (host.hostLifecycle) {
                engine = host.running ? host.node : null;
            }
            if (engine == null) return;
            try {
                engine.refreshControlInputs();
            } catch (Exception gone) {
            }
        });
    }

    @Override
    public void onSessionEnd() {
        synchronized(hostLifecycle){control.end();clearWireControl();MnetAccessibilityService.setHosting(false);controlAsked=false;unattended=false;unattendedLevel="none";awayUntil=0;screen.letGo();}
        // Video is left alone: the engine stops each connection's video
        // itself, from the connection that started it. This end can be told
        // after the next session's video started, and stopping here would
        // end that one's screen.
        clearControlNotification();
        clearAnnouncement();
        setViewing(null);
        log("session ended");
    }

    private void publishHostingState() {
        // Notification only: UI re-reads the service-owned state, never trusts log text.
        Intent event = new Intent(ACTION_STATE).setPackage(getPackageName());
        sendBroadcast(event);
    }

    // The hosting page only hears the log broadcast while it is in front, and a
    // host is usually in the app being shared. Keep the recent lines here so a
    // returning or recreated page shows what happened meanwhile.
    private static final int LOG_LINES = 60;
    private static final java.util.ArrayDeque<String> LOG = new java.util.ArrayDeque<>();
    private static long recorded;
    static void record(String line) {
        if (line == null) return;
        synchronized (LOG) {
            recorded++;
            LOG.addLast(line);
            while (LOG.size() > LOG_LINES) LOG.removeFirst();
        }
    }
    // The kept lines recorded after the first "since" of them, for a screen
    // reader to say. Returns how many have been recorded so far.
    static long recordedSince(long since, StringBuilder fresh) {
        synchronized (LOG) {
            long skip = LOG.size() - Math.min(LOG.size(), recorded - since);
            for (String line : LOG) {
                if (skip-- > 0) continue;
                if (fresh.length() > 0) fresh.append(". ");
                fresh.append(line);
            }
            return recorded;
        }
    }
    static String sessionLog() {
        StringBuilder all = new StringBuilder();
        synchronized (LOG) {
            for (String line : LOG) all.append(line).append('\n');
        }
        return all.toString();
    }

    private void log(String s) {
        record(s);
        Intent i = new Intent(ACTION_LOG).putExtra(EXTRA_LOG, s);
        i.setPackage(getPackageName());
        sendBroadcast(i);
    }

    @Override
    public void onDestroy() {
        stopHosting();
        screen.letGo();
        if(currentHost==this)currentHost=null;
        super.onDestroy();
    }

    // Called on the main thread, including the projection callback. Nothing is
    // served once running is false, so capture ends here and now. The engine's
    // own stop waits for its capture workers: it follows on the engine worker,
    // behind any decision still on its way.
    private void stopHosting() {
        Node stoppingNode = null;
        VideoEncoder endingVideo;
        synchronized (hostLifecycle) {
            endingVideo = video;
            video = null;
            mirror = null;
            videoTurn++;
            running = false;
            autoAccept = false;
            control.end();clearWireControl();
            MnetAccessibilityService.setHosting(false);
            latestJpeg = null;
            latestSeq = servedSeq = 0;
            CONSENT.cancel(this);
            stopping = true;
            unattended = false;
            awayUntil = 0;
            screen.letGo();
            if (hostStarted) { stoppingNode = node; hostStarted = false; }
        }
        clearAnnouncement();
        publishHostingState();
        if (stoppingNode != null) {
            Node engine = stoppingNode;
            engine(() -> { try { engine.stopSessionHost(); } catch (Exception ignored) { } });
        }
        videoSwitched();
        stopListeningForTurns();
        if (screenHeard) { screenHeard = false; try { unregisterReceiver(screenChanged); } catch (IllegalArgumentException gone) { } }
        if (display != null) { display.release(); display = null; }
        // After the display, which draws into the encoder's surface until it
        // is released, and off the main thread: stopping waits for the
        // encoder's output thread, then MediaCodec's own stop and release.
        if (endingVideo != null) new Thread(endingVideo::stop, "video-stop").start();
        // The reader is closed on the capture thread, after any image that
        // thread is still encoding: closed from here, it could free that
        // image's memory while the capture thread reads it.
        ImageReader closing = reader;
        Pictures ending = pictures;
        reader = null;
        pictures = null;
        if (closing != null) {
            Handler capture = captureHandler;
            if (capture == null || !capture.post(() -> { closing.setOnImageAvailableListener(null, null); if (ending != null) ending.close(); closing.close(); })) closing.close();
        }
        if (projectionGuard != null) { projectionGuard.close(); projectionGuard = null; }
        else if (projection != null) { projection.stop(); }
        projection = null;
        // quitSafely runs the close posted above before the thread ends.
        if (captureThread != null) { captureThread.quitSafely(); captureThread = null; }
        captureHandler = null;
        stopForeground(true);
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
