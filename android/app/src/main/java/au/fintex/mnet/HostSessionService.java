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
public class HostSessionService extends Service implements HostCallbacks, mobile.ControlCallbacks {

    public static final String ACTION_STATE = "au.fintex.mnet.HOST_STATE";
    public static boolean isHosting() { HostSessionService host = currentHost; return host != null && host.running; }
    // Who is viewing now, by the name the person knows them by, or null.
    private volatile String viewing;
    static String viewing() { HostSessionService host = currentHost; return host == null || !host.running ? null : host.viewing; }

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

    @Override public void onCreate(){super.onCreate();currentHost=this;}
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
                    .setSmallIcon(R.drawable.multies_notification)
                    .setAutoCancel(true)
                    .setContentIntent(openHostingPage());
            // If this process dies, Android still clears it when the wait is over.
            if (Build.VERSION.SDK_INT >= 26) builder.setTimeoutAfter(consentWaitMillis);
            getSystemService(android.app.NotificationManager.class).notify(REQUEST_NOTIF_ID, builder.build());
        }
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

    private int frameW, frameH;
    private int captureDisplayW, captureDisplayH, captureRotation;
    private volatile boolean inputGeometryInvalid;
    private volatile byte[] latestJpeg;
    private volatile long latestSeq;
    private volatile long servedSeq;
    private volatile boolean captureImageSeen;
    private volatile boolean captureEncodingFailed;
    private static volatile java.lang.ref.WeakReference<HostSessionService> diagnosticInstance;
    private volatile boolean running;
    private boolean stopping;
    private boolean hostStarted;

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && "stop".equals(intent.getAction())) {
            stopHosting();
            stopSelf();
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
            refuseStart(stopping ? null : "Not connected. Connect Mnet to your network, then start hosting again.");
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
                autoAccept = intent.getBooleanExtra(EXTRA_AUTO_ACCEPT, false);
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
                    current.startSessionHostWithControl(this, this);
                } catch (Exception e) {
                    log("session host failed; start hosting again");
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
            log("screen capture setup failed; start hosting again to grant consent");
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
        return VpnPlatform.notification(this, CHANNEL, "Mnet sessions")
                .setContentTitle(who == null ? "Mnet is sharing this screen" : who + " is viewing")
                .setContentText(who == null ? "Tap to manage sharing. Remote control needs separate approval."
                        : "Tap Stop to end it now. Remote control needs separate approval.")
                .setSmallIcon(R.drawable.multies_notification)
                .setOngoing(true)
                .setContentIntent(openHostingPage())
                .addAction(new Notification.Action.Builder(null, "Stop", stop).build())
                .build();
    }

    private void setViewing(String who) {
        viewing = who;
        if (!running) return;
        try {
            android.app.PendingIntent stop = android.app.PendingIntent.getService(this, 0,
                    new Intent(this, HostSessionService.class).setAction("stop"), android.app.PendingIntent.FLAG_IMMUTABLE);
            getSystemService(android.app.NotificationManager.class).notify(NOTIF_ID, sharingNotification(stop));
        } catch (RuntimeException unavailable) {
        }
        publishHostingState();
    }

    private void startFg() {
        // Whoever's screen is shared can end it from the notification shade,
        // without finding the app first. Stop takes the same path as the page's button.
        android.app.PendingIntent stop = android.app.PendingIntent.getService(this, 0,
                new Intent(this, HostSessionService.class).setAction("stop"),
                android.app.PendingIntent.FLAG_IMMUTABLE);
        Notification n = sharingNotification(stop);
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
        inputGeometryInvalid = false;
        int[] size = CaptureEncoder.size(devW, devH);
        frameW = size[0];
        frameH = size[1];

        captureThread = new HandlerThread("capture");
        captureThread.start();
        captureHandler = new Handler(captureThread.getLooper());

        MediaProjectionManager mpm = getSystemService(MediaProjectionManager.class);
        projection = mpm.getMediaProjection(resultCode, data);
        projectionGuard = new ProjectionGuard(projection, new Handler(Looper.getMainLooper()), () -> {
            log("screen sharing stopped by Android");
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
        display = projection.createVirtualDisplay("mnet-session", frameW, frameH,
                dm.densityDpi, DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                reader.getSurface(), null, captureHandler);
        if (display == null) throw new IllegalStateException("Screen capture display unavailable");
    }

    /**
     * Turns the images of one sharing session into pictures for the viewer.
     * The screen can change 60 times a second and a viewer is sent far fewer
     * pictures, so it encodes at their pace and always ends with the newest
     * image: a screen that stops changing is shown as it is. Everything here
     * runs on that session's capture thread.
     */
    private final class Pictures implements ImageReader.OnImageAvailableListener, Runnable {
        private static final long EVERY_MS = 80;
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
            try {
                Image.Plane plane = held.getPlanes()[0];
                byte[] encoded = CaptureEncoder.jpeg(plane.getBuffer(), held.getWidth(), held.getHeight(),
                        plane.getPixelStride(), plane.getRowStride());
                synchronized (hostLifecycle) {
                    if (running) {
                        latestJpeg = encoded;
                        latestSeq++;
                    }
                }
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
    public long screenWidth() {
        return frameW;
    }

    @Override
    public long screenHeight() {
        return frameH;
    }

    // Android currently supports completed clicks and fixed scroll gestures,
    // not a held down/up stream. Reject rather than reinterpret unsupported input.
    private boolean supportedPointer(String json) {
        try {
            org.json.JSONObject event = new org.json.JSONObject(json);
            if (!"pointer".equals(event.optString("kind"))) return false;
            String action = event.optString("action");
            if (!"click".equals(action) && !"scroll".equals(action)) return false;
            for (String axis : new String[]{"x", "y"}) {
                // Go's omitempty leaves zero coordinates absent.
                Object raw = event.has(axis) ? event.get(axis) : Integer.valueOf(0);
                if (!(raw instanceof Number)) return false;
                double value = ((Number) raw).doubleValue();
                int limit = "x".equals(axis) ? frameW : frameH;
                if (Double.isNaN(value) || Double.isInfinite(value) || value < 0
                        || value >= limit || value != Math.floor(value)) return false;
            }
            return true;
        } catch (Exception invalid) {
            return false;
        }
    }

    @Override
    public void inject(String evJson) {
        synchronized(hostLifecycle){
            if (!running || !control.allowed() || inputGeometryInvalid || frameW <= 0 || frameH <= 0) return;
            if (!supportedPointer(evJson)) return;
            MnetAccessibilityService svc = MnetAccessibilityService.instance();
            if (svc != null) {
                WindowManager wm = (WindowManager) getSystemService(Context.WINDOW_SERVICE);
                DisplayMetrics dm = new DisplayMetrics();
                wm.getDefaultDisplay().getRealMetrics(dm);
                // Capture is not reconfigured on rotation/resize yet. Never map
                // an old capture coordinate system into a different display.
                if (dm.widthPixels != captureDisplayW || dm.heightPixels != captureDisplayH
                        || wm.getDefaultDisplay().getRotation() != captureRotation) {
                    inputGeometryInvalid = true;
                    controlUnavailable();
                    log("display changed; restart hosting to enable remote control");
                    return;
                }
                float scale = (float) dm.widthPixels / frameW;
                svc.inject(evJson, scale);
            }else if(!MnetAccessibilityService.switchedOn(this)){accessibilityLost();}
            // Otherwise Android has the service stopped for a moment while it stays
            // switched on (MnetAccessibilityService.onUnbind): this tap is dropped.
        }
    }

    @Override
    public boolean acceptSession(String peerNodeName) {
        if (!running) return false;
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
                String session=state.optString("session"),request=state.optString("request"),mode=state.optString("state");
                long revision=state.optLong("revision");
                if(session.isEmpty()||request.isEmpty())return;
                org.json.JSONObject current=currentWireControl();
                if(!session.equals(current.optString("session"))||!request.equals(current.optString("request"))||revision!=current.optLong("revision"))return;
                if(session.equals(wireSession)&&revision<=wireRevision)return;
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
        }else clearControlNotification();
        publishHostingState();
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
                    .setSmallIcon(R.drawable.multies_notification)
                    .setAutoCancel(true)
                    .setContentIntent(openHostingPage());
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

    @Override
    public void onSessionEnd() {
        synchronized(hostLifecycle){control.end();clearWireControl();MnetAccessibilityService.setHosting(false);controlAsked=false;}
        clearControlNotification();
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
        if(currentHost==this)currentHost=null;
        super.onDestroy();
    }

    // Called on the main thread, including the projection callback. Nothing is
    // served once running is false, so capture ends here and now. The engine's
    // own stop waits for its capture workers: it follows on the engine worker,
    // behind any decision still on its way.
    private void stopHosting() {
        Node stoppingNode = null;
        synchronized (hostLifecycle) {
            running = false;
            autoAccept = false;
            control.end();clearWireControl();
            MnetAccessibilityService.setHosting(false);
            latestJpeg = null;
            latestSeq = servedSeq = 0;
            CONSENT.cancel(this);
            stopping = true;
            if (hostStarted) { stoppingNode = node; hostStarted = false; }
        }
        publishHostingState();
        if (stoppingNode != null) {
            Node engine = stoppingNode;
            engine(() -> { try { engine.stopSessionHost(); } catch (Exception ignored) { } });
        }
        if (display != null) { display.release(); display = null; }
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
