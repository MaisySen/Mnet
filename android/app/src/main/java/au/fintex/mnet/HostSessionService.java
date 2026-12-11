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

    public static final String ACTION_LOG = "au.fintex.mnet.SESSION_LOG";
    public static final String EXTRA_LOG = "log";
    public static final String ACTION_ASK = "au.fintex.mnet.SESSION_ASK";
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
    private org.json.JSONObject currentWireControl(){
        try{return node==null?new org.json.JSONObject():new org.json.JSONObject(node.sessionControlStatus());}
        catch(Exception unavailable){return new org.json.JSONObject();}
    }

    @Override public void onCreate(){super.onCreate();currentHost=this;}
    public static String controlSession(){HostSessionService host=currentHost;return host==null?null:host.control.current();}
    static SessionControl.Decision openControlDecision(){
        HostSessionService host=currentHost;
        if(host==null)return null;
        synchronized(host.hostLifecycle){
            if(!host.running||host.inputGeometryInvalid)return null;
            org.json.JSONObject state=host.currentWireControl();
            String mode=state.optString("state");
            if(host.wireSession==null||!host.wireSession.equals(state.optString("session"))||!host.wireRequest.equals(state.optString("request"))||!("pending".equals(mode)||"allowed".equals(mode)||"paused".equals(mode)))return null;
            if("allowed".equals(mode)){
                try{host.node.pauseSessionControl(host.wireSession,host.wireRequest);}
                catch(Exception ended){host.control.end();MnetAccessibilityService.setHosting(false);return null;}
            }
            SessionControl.Decision decision=host.control.openDecision();
            MnetAccessibilityService.setHosting(false);
            return decision;
        }
    }
    public static boolean controlAllowed(){HostSessionService host=currentHost;return host!=null&&host.control.allowed();}
    public static boolean answerControl(String id,boolean allowed){
        HostSessionService host=currentHost;
        if(host==null)return false;
        synchronized(host.hostLifecycle){
            if(!host.running||!host.control.decide(id,false))return false;
            MnetAccessibilityService.setHosting(false);
            if(allowed&&(host.inputGeometryInvalid||MnetAccessibilityService.instance()==null)){
                try{host.node.decideSessionControl(host.wireSession,host.wireRequest,false);}catch(Exception ignored){}
                host.log("Control unavailable. Enable Accessibility, then ask the viewer to request again.");return false;
            }
            try{
                if(!allowed&&"paused".equals(host.currentWireControl().optString("state")))host.node.revokeSessionControl(host.wireSession,host.wireRequest);
                else host.node.decideSessionControl(host.wireSession,host.wireRequest,allowed);
                // A fresh local handle, never the consumed dialog's ID.
                if(allowed)host.control.decide(host.control.current(),true);
                MnetAccessibilityService.setHosting(allowed);
                host.log(allowed?"remote control approved for this viewer":"remote control declined or revoked; viewing continues");
            }catch(Exception stale){host.log("control request ended; viewing continues");return false;}
            return true;
        }
    }

    // OS permission/geometry loss never leaves a remote allowed status live.
    static void controlUnavailable(){
        HostSessionService host=currentHost;if(host==null)return;
        synchronized(host.hostLifecycle){
            host.control.begin();MnetAccessibilityService.setHosting(false);
            if(host.node!=null&&host.wireSession!=null&&host.wireRequest!=null){
                try{host.node.revokeSessionControl(host.wireSession,host.wireRequest);}catch(Exception ignored){}
            }
        }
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

    // How long a viewer waits for this phone's answer. Tests shorten it.
    static volatile long consentWaitMillis = 60_000;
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
            new Thread(() -> {
                try {
                    synchronized (hostLifecycle) {
                        if (!running) return;
                        node.startSessionHostWithControl(this,this);
                        hostStarted = true;
                    }
                    log("ready on your network; waiting for a viewer");
                } catch (Exception e) {
                    log("session host failed; start hosting again");
                    new Handler(Looper.getMainLooper()).post(() -> {
                        stopHosting();
                        stopSelf();
                    });
                }
            }, "session-host").start();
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

    private void startFg() {
        // Whoever's screen is shared can end it from the notification shade,
        // without finding the app first. Stop takes the same path as the page's button.
        android.app.PendingIntent stop = android.app.PendingIntent.getService(this, 0,
                new Intent(this, HostSessionService.class).setAction("stop"),
                android.app.PendingIntent.FLAG_IMMUTABLE);
        Notification n = VpnPlatform.notification(this, CHANNEL, "Mnet sessions")
                .setContentTitle("Mnet is sharing this screen")
                .setContentText("Tap to manage sharing. Remote control needs separate approval.")
                .setSmallIcon(R.drawable.multies_notification)
                .setOngoing(true)
                .setContentIntent(openHostingPage())
                .addAction(new Notification.Action.Builder(null, "Stop sharing", stop).build())
                .build();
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
        int scale = 1;
        while (Math.max(devW, devH) / scale > 1280) {
            scale++;
        }
        frameW = devW / scale;
        frameH = devH / scale;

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
        reader = ImageReader.newInstance(frameW, frameH, PixelFormat.RGBA_8888, 2);
        display = projection.createVirtualDisplay("mnet-session", frameW, frameH,
                dm.densityDpi, DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,
                reader.getSurface(), null, captureHandler);
        if (display == null) throw new IllegalStateException("Screen capture display unavailable");
        reader.setOnImageAvailableListener(r -> {
            Image img = null;
            try {
                img = r.acquireLatestImage();
                if (img == null) return;
                captureImageSeen = true;
                if (!running) return;
                Image.Plane plane = img.getPlanes()[0];
                byte[] encoded = CaptureEncoder.jpeg(plane.getBuffer(), frameW, frameH,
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
                if (img != null) img.close();
            }
        }, captureHandler);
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
            }else{controlUnavailable();}
        }
    }

    @Override
    public boolean acceptSession(String peerNodeName) {
        if (!running) return false;
        if (autoAccept) {
            synchronized(hostLifecycle){if(!running)return false;control.begin();clearWireControl();MnetAccessibilityService.setHosting(false);}
            log("accepted viewing from " + peerNodeName + " (view-only auto-accept)");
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
                log("pending".equals(mode)?"Viewer requested control. Open Remote control to review; input remains off.":"Control request canceled; viewing continues.");
            }catch(Exception invalid){control.end();MnetAccessibilityService.setHosting(false);}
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
        synchronized(hostLifecycle){control.end();clearWireControl();MnetAccessibilityService.setHosting(false);}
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

    // Called on the main thread, including the projection callback. Stop the
    // Go listener before releasing capture and serialize against late startup.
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
        // Stop waits for Go capture workers; do not hold their callback lock.
        if (stoppingNode != null) {
            try { stoppingNode.stopSessionHost(); } catch (Exception ignored) { }
        }
        if (display != null) { display.release(); display = null; }
        if (reader != null) { reader.close(); reader = null; }
        if (projectionGuard != null) { projectionGuard.close(); projectionGuard = null; }
        else if (projection != null) { projection.stop(); }
        projection = null;
        if (captureThread != null) { captureThread.quitSafely(); captureThread = null; }
        stopForeground(true);
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
