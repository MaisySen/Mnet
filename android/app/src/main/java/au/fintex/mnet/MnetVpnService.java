package au.fintex.mnet;

import android.app.Notification;
import android.app.NotificationManager;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.VpnService;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.ParcelFileDescriptor;
import android.util.Log;

import org.json.JSONObject;

import mobile.Mobile;
import mobile.Node;

// MnetVpnService owns the Android tunnel: it joins the mesh, builds the
// VPN interface with the assigned address, hands the fd to the Go node
// engine, and keeps a foreground notification up while connected.
public class MnetVpnService extends VpnService {

    public static final String ACTION_STATUS = "au.fintex.mnet.STATUS";
    public static final String EXTRA_STATUS = "status_json";
    public static final String EXTRA_ALWAYS_ON = "always_on";
    // Pull to refresh: the engine replaces its connections to the server now,
    // which fetches a fresh list of devices.
    static final String ACTION_REFRESH = "refresh";
    static final String ACTION_SWITCH_OFF = "switch_off";
    static final String VPN_DISCLOSURE_KEY = "vpn_disclosure_v1";
    // Set once the engine has reported a state that only a device with an
    // identity on its network can reach. A first join the server refused
    // never sets it, so the page can tell "never joined" from "joined".
    static final String JOINED_KEY = "joined_once";

    private static final String TAG = "MnetVPN";
    private static final String CHANNEL = "mesh";
    private static final int NOTIF_ID = 1;

    private static volatile Node sharedNode;
    private static volatile String dnsFailureCategory = "none";

    // currentNode exposes the live node to the session services.
    public static Node currentNode() {
        return sharedNode;
    }

    // Status broadcasts only reach a page that is in front. Keep the latest one
    // readable so a returning page does not keep showing an earlier state.
    private static volatile String lastStatus;
    private static volatile boolean lastAlwaysOn;
    static String lastStatus() { return lastStatus; }
    static boolean lastAlwaysOn() { return lastAlwaysOn; }

    // Battery management can end this app's process without a word, and the VPN
    // with it. Each run is marked with the phone's boot count, and every stop
    // made here clears the mark. A mark from this boot that nothing cleared is a
    // run ended from outside, which the home page explains (MainActivity).
    static final String RUN_MARK_KEY = "vpn_run_boot";
    static final String INTERRUPTED_KEY = "vpn_interrupted";
    private static volatile boolean alive;
    // True while a run of this process holds the mark.
    static boolean alive() { return alive; }

    private void markRun() {
        SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
        int boot = VpnPlatform.bootCount(this);
        SharedPreferences.Editor edit = prefs.edit();
        if (boot > 0 && prefs.getInt(RUN_MARK_KEY, 0) == boot) edit.putBoolean(INTERRUPTED_KEY, true);
        edit.putInt(RUN_MARK_KEY, boot).apply();
        alive = true;
    }

    private void clearRunMark() {
        alive = false;
        getSharedPreferences("mnet", MODE_PRIVATE).edit().remove(RUN_MARK_KEY).apply();
    }

    private static final VpnWorkerGate WORKERS = new VpnWorkerGate();

    // Leaving a network deletes the identity the engine keeps on this phone
    // (LeaveNetwork). That waits here until no run of this process can still
    // write it back: none is marked, no worker is inside the engine, and no
    // close handed to a thread of its own (closeAside) is still in flight.
    private static final java.util.concurrent.atomic.AtomicInteger CLOSING = new java.util.concurrent.atomic.AtomicInteger();

    static boolean awaitStopped(long millis) throws InterruptedException {
        long end = System.nanoTime() + java.util.concurrent.TimeUnit.MILLISECONDS.toNanos(millis);
        while (alive || !WORKERS.idle() || CLOSING.get() > 0) {
            if (System.nanoTime() >= end) return false;
            Thread.sleep(20);
        }
        return true;
    }

    // The last status describes a network this phone has now left.
    static void forgetStatus() {
        lastStatus = null;
        lastAlwaysOn = false;
    }
    private VpnWorkerGate.Ticket ticket;
    private volatile Node node;
    private Thread worker;
    private volatile boolean running;

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && ACTION_SWITCH_OFF.equals(intent.getAction())) {
            // The notification's Disconnect: Mnet stays off until it is turned on in Mnet.
            if (!VpnAlwaysOn.managed(this)) getSharedPreferences("mnet", MODE_PRIVATE).edit().putBoolean("switched_off", true).apply();
            intent.setAction("disconnect");
        }
        if (intent != null && "disconnect".equals(intent.getAction())) {
            if (VpnAlwaysOn.managed(this)) {
                // The system/Settings owns always-on stop, including stale actions.
                Node current = node;
                if (current != null) {
                    try { broadcast(checkedConnectionStatus(current.status())); }
                    catch (Exception failure) { stopMesh("dns-unavailable", "Private DNS is unavailable. Mnet stopped the VPN; retry setup.", null); }
                }
                return START_STICKY;
            }
            stopMesh();
            return START_NOT_STICKY;
        }
        if (intent != null && ACTION_REFRESH.equals(intent.getAction())) {
            Node current = node;
            if (current != null) {
                try { current.networkChanged(); } catch (RuntimeException ignored) { }
            }
            return running ? START_STICKY : START_NOT_STICKY;
        }
        if (running) {
            return START_STICKY;
        }
        if (LeaveNetwork.leaving()) {
            // The saved identity is being removed. A run started now could write it back.
            broadcast("{\"status\":\"down\",\"failure\":\"busy\",\"last_error\":\"Mnet is leaving this network. Wait until that is done, then join again.\"}");
            return START_NOT_STICKY;
        }
        VpnWorkerGate.Ticket acquired = WORKERS.begin();
        if (acquired == null) {
            broadcast("{\"status\":\"down\",\"failure\":\"busy\",\"last_error\":\"Previous VPN worker is still stopping. Retry after it exits.\"}");
            return START_NOT_STICKY;
        }
        dnsFailureCategory = "none";
        ticket = acquired;
        running = true;
        markRun();
        try {
            // Nothing is connected yet: the join may still fail or wait for approval.
            notificationText = CONNECTING;
            startForeground(NOTIF_ID, buildNotification(CONNECTING));
            worker = new Thread(() -> runMesh(acquired), "mnet-vpn");
            worker.start();
        } catch (RuntimeException failure) {
            WORKERS.cancel(acquired);
            WORKERS.finish(acquired);
            running = false;
            clearRunMark();
            stopForeground(true);
            stopSelf();
            Log.e(TAG, "VPN foreground startup failed; details withheld from general logs");
            return START_NOT_STICKY;
        }
        return START_STICKY;
    }

    private void runMesh(VpnWorkerGate.Ticket run) {
        Node localNode = null;
        // Set while the join is waiting for an administrator to approve this device.
        java.util.concurrent.atomic.AtomicReference<String> approval = new java.util.concurrent.atomic.AtomicReference<>();
        // A progress read that was in flight when approval arrived can still
        // store the old link. Once the join has returned, the link is history.
        boolean joined = false;
        try {
            SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
            VpnStartupConfig config;
            try {
                config = new VpnStartupConfig(
                        prefs.getString("server", ""), prefs.getString("network", ""),
                        prefs.getString("authkey", ""), DeviceName.fit(prefs.getString("name", android.os.Build.MODEL)),
                        prefs.getString("exitnode", ""));
            } catch (IllegalArgumentException incomplete) {
                throw new Refusal("setup", incomplete.getMessage());
            }
            if (!prefs.getBoolean(VPN_DISCLOSURE_KEY, false)) {
                throw new Refusal("setup", "Open Mnet and accept the VPN data disclosure before connecting.");
            }
            String server = config.server;
            String network = config.network;
            String authKey = config.authKey;
            String name = config.name;
            if (!WORKERS.active(run)) return;
            localNode = Mobile.newNode(getFilesDir() + "/mnet");
            synchronized (this) {
                if (!WORKERS.active(run)) return;
                node = localNode;
                sharedNode = localNode;
            }
            Log.i(TAG, "preparing private mesh connection");
            String ipv4 = prepareWithStatus(run, localNode, server, network, name, authKey, approval);
            joined = true;
            if (!WORKERS.active(run)) return;
            Log.i(TAG, "mesh preparation complete");

            // The VPN carries IPv4 only. Android blocks a family a VPN neither
            // carries nor lets pass, for every app under it and the engine's
            // own socket, so IPv6 is let pass: phones on mobile data usually
            // have a global IPv6 address, often the only direct path.
            Builder b = new Builder()
                    .setSession("Mnet")
                    .setMtu(1280)
                    .addAddress(ipv4, 32)
                    .addRoute("100.64.0.0", 10)
                    .addRoute("198.18.0.53", 32)
                    .addDnsServer("198.18.0.53")
                    .allowFamily(android.system.OsConstants.AF_INET6);
            ParcelFileDescriptor pfd = b.establish();
            if (pfd == null) {
                throw new Refusal("vpn-refused", "Android did not let Mnet start the VPN. Open Mnet and tap Try again to allow it again. "
                        + "If another VPN is set to always-on in Android Settings, turn that off first.");
            }
            if (!WORKERS.active(run)) {
                pfd.close();
                return;
            }
            int fd = pfd.detachFd(); // the Go side owns it now
            Log.i(TAG, "interface established, starting node");
            // Listening starts first: the engine is given the phone's own
            // addresses before it starts, so its first report offers them.
            watchNetwork(run, localNode);
            localNode.start(fd, server, network, name, authKey);
            Log.i(TAG, "mesh node started; details stay in private app status");
            if (WORKERS.active(run)) broadcastLoop(run, localNode);
        } catch (Exception e) {
            String msg = e.getMessage() == null ? e.toString() : e.getMessage();
            // This service's own refusals name their cause. Anything else ended
            // inside the engine, which reports why with a code (mobile/failure.go).
            String code = e instanceof Refusal ? ((Refusal) e).code : engineFailure(localNode);
            String link = joined ? null : approval.get();
            if ("approval-denied".equals(code)) {
                // The administrator declined, so the request and its link are gone.
                link = null;
            } else if (link != null) {
                // The engine gives up waiting after 90 seconds. Say so, and keep the link.
                code = "approval-timeout";
                msg = "This device was not approved in time. Ask your network administrator to approve it, then connect again.";
            }
            Log.e(TAG, "mesh failed; details stay in private app status");
            if (WORKERS.active(run)) stopMesh(code, msg, link);
        } finally {
            unwatchNetwork(localNode);
            try {
                if (localNode != null) localNode.close();
            } finally {
                synchronized (this) {
                    if (node == localNode) node = null;
                    if (sharedNode == localNode) sharedNode = null;
                    if (ticket == run) running = false;
                }
                WORKERS.finish(run);
            }
        }
    }

    // While connected, Android says when the phone's own connection changes:
    // Wi-Fi to mobile data, a new address, a network lost. The engine is told
    // at once, so it finds its peers again instead of waiting to notice.
    //
    // The engine is also given the phone's own IPv4 addresses on those
    // connections, such as its Wi-Fi address. Android refuses an app the
    // system's list of interfaces, so without them the engine offered only its
    // public address, and a computer on the same Wi-Fi reached the phone only
    // through the relay. They go to the control server, which passes them only
    // to the devices of this phone's own network. Network names and Mnet's own
    // tunnel, or any other VPN, are never passed on.
    private final class NetworkWatch extends ConnectivityManager.NetworkCallback {
        private final Node engine;
        private final ConnectivityManager connectivity;
        private final HandlerThread thread = new HandlerThread("mnet-network");
        private final Handler handler;
        // Mnet's own tunnel is a network too. Android forgets a network's kind once it is lost.
        private final java.util.Set<Network> tunnels = java.util.Collections.synchronizedSet(new java.util.HashSet<>());
        // Each connection's interface and addresses as last seen. Android reports
        // every connection that already exists the moment listening starts, and
        // repeats one when something Mnet does not use changes. Neither is a
        // change: only a difference here, or a connection lost, is passed on.
        private final java.util.Map<Network, String> known = new java.util.HashMap<>();
        // Each connection's addresses the engine may offer, in the order the
        // connections appeared. Guarded by known.
        private final java.util.Map<Network, java.util.List<String>> own = new java.util.LinkedHashMap<>();
        // Wi-Fi and Ethernet connections, whose addresses are offered first.
        private final java.util.Set<Network> local = new java.util.HashSet<>();
        private boolean registered;
        private volatile boolean stopped;
        // Several reports about one change become one word to the engine, never on the main thread.
        // The addresses first: the engine reports them when it hears of the change.
        private final Runnable tell = new Runnable() {
            @Override public void run() {
                if (stopped) return;
                engine.setLocalAddresses(addresses());
                engine.networkChanged();
            }
        };

        NetworkWatch(Node engine) {
            this.engine = engine;
            connectivity = (ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE);
            thread.start();
            handler = new Handler(thread.getLooper());
        }

        synchronized void start() {
            if (stopped || connectivity == null) return;
            try {
                Network[] present = connectivity.getAllNetworks();
                if (present != null) {
                    for (Network network : present) {
                        if (network == null || tunnel(network)) continue;
                        LinkProperties properties = read(network);
                        String details = details(properties);
                        synchronized (known) {
                            known.put(network, details);
                            remember(network, properties);
                        }
                    }
                }
            } catch (RuntimeException unreadable) {
                // Without the list, the first report about each connection counts as a change.
            }
            // Before the engine starts (runMesh): its first report already offers them.
            try { engine.setLocalAddresses(addresses()); } catch (RuntimeException ignored) { }
            try {
                // The phone's own networks, not a VPN: under Mnet's VPN the app's
                // default network is the tunnel itself, which says nothing here.
                connectivity.registerNetworkCallback(new NetworkRequest.Builder()
                        .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                        .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN).build(), this);
                registered = true;
            } catch (RuntimeException refused) {
                // Reconnecting is only slower without it. The connection goes on.
                Log.w(TAG, "network change reports unavailable");
            }
        }

        synchronized void stop() {
            stopped = true;
            if (registered) {
                registered = false;
                try { connectivity.unregisterNetworkCallback(this); } catch (RuntimeException gone) { }
            }
            handler.removeCallbacks(tell);
            thread.quit();
        }

        private boolean tunnel(Network network) {
            try {
                NetworkCapabilities capabilities = connectivity.getNetworkCapabilities(network);
                if (capabilities == null) return tunnels.contains(network);
                boolean vpn = capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN);
                if (vpn) tunnels.add(network);
                return vpn;
            } catch (RuntimeException unreadable) {
                return false;
            }
        }

        private LinkProperties read(Network network) {
            try {
                return connectivity.getLinkProperties(network);
            } catch (RuntimeException unreadable) {
                return null;
            }
        }

        // Compared, never logged or sent anywhere. The addresses the engine
        // is given are read separately (localAddresses).
        private String details(LinkProperties properties) {
            if (properties == null) return null;
            java.util.List<String> addresses = new java.util.ArrayList<>();
            for (android.net.LinkAddress address : properties.getLinkAddresses()) addresses.add(String.valueOf(address));
            java.util.Collections.sort(addresses);
            return properties.getInterfaceName() + " " + addresses;
        }

        private void changed(Network network, boolean lost, LinkProperties properties) {
            if (stopped) return;
            boolean vpn = tunnel(network);
            if (lost) tunnels.remove(network);
            if (vpn) return;
            synchronized (known) {
                if (lost) {
                    known.remove(network);
                    own.remove(network);
                    local.remove(network);
                } else {
                    String details = details(properties);
                    if (known.containsKey(network) && java.util.Objects.equals(known.get(network), details)) return;
                    known.put(network, details);
                    remember(network, properties);
                }
            }
            handler.removeCallbacks(tell);
            handler.post(tell);
        }

        // Holds known. A connection whose kind Android does not say is not offered:
        // it could be a VPN.
        private void remember(Network network, LinkProperties properties) {
            NetworkCapabilities capabilities;
            try {
                capabilities = connectivity.getNetworkCapabilities(network);
            } catch (RuntimeException unreadable) {
                capabilities = null;
            }
            if (capabilities == null || capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) {
                own.remove(network);
                local.remove(network);
                return;
            }
            own.put(network, localAddresses(properties));
            if (capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                    || capabilities.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) local.add(network);
            else local.remove(network);
        }

        // One address per line, Wi-Fi and Ethernet first, each once.
        private String addresses() {
            java.util.LinkedHashSet<String> all = new java.util.LinkedHashSet<>();
            synchronized (known) {
                for (java.util.Map.Entry<Network, java.util.List<String>> e : own.entrySet()) if (local.contains(e.getKey())) all.addAll(e.getValue());
                for (java.util.Map.Entry<Network, java.util.List<String>> e : own.entrySet()) if (!local.contains(e.getKey())) all.addAll(e.getValue());
            }
            return String.join("\n", all);
        }

        @Override public void onAvailable(Network network) { changed(network, false, read(network)); }
        @Override public void onLost(Network network) { changed(network, true, null); }
        @Override public void onLinkPropertiesChanged(Network network, LinkProperties properties) { changed(network, false, properties); }
    }

    private NetworkWatch watch;

    // The addresses on one connection that a peer could send to: IPv4, and not
    // loopback, link-local, multicast or the wildcard. The engine learns the
    // phone's global IPv6 address itself, with STUN over IPv6, and checks
    // these again.
    static java.util.List<String> localAddresses(LinkProperties properties) {
        java.util.List<String> out = new java.util.ArrayList<>();
        if (properties == null) return out;
        for (android.net.LinkAddress link : properties.getLinkAddresses()) {
            java.net.InetAddress address = link.getAddress();
            if (!(address instanceof java.net.Inet4Address) || address.isLoopbackAddress() || address.isLinkLocalAddress()
                    || address.isMulticastAddress() || address.isAnyLocalAddress()) continue;
            out.add(address.getHostAddress());
        }
        return out;
    }

    private void watchNetwork(VpnWorkerGate.Ticket run, Node engine) {
        NetworkWatch started;
        synchronized (this) {
            if (!WORKERS.active(run) || watch != null) return;
            started = watch = new NetworkWatch(engine);
        }
        started.start();
    }

    // Null ends whatever is being watched; a node ends only its own watch.
    private void unwatchNetwork(Node engine) {
        NetworkWatch ended;
        synchronized (this) {
            ended = watch;
            if (ended == null || (engine != null && ended.engine != engine)) return;
            watch = null;
        }
        ended.stop();
    }

    // A stop this service explains in its own words, with the code the page
    // recognises as already being plain text.
    private static final class Refusal extends IllegalStateException {
        final String code;
        Refusal(String code, String message) { super(message); this.code = code; }
    }

    private static String engineFailure(Node failed) {
        try {
            String code = failed == null ? null : failed.lastFailureCode();
            return code == null || code.isEmpty() ? "other" : code;
        } catch (RuntimeException unavailable) {
            return "other";
        }
    }

    // How often the engine's status is read. Tests shorten it.
    static volatile long statusPollMillis = 1000;

    // The states a join passes through before a tunnel exists. "down" is this
    // service's own final word. "up" is published only by the connected loop,
    // which first checks private DNS and runs only once the interface exists.
    private static boolean joinProgress(String state) {
        return "preparing".equals(state) || "joining".equals(state) || "waiting-approval".equals(state);
    }

    private volatile Thread progress;
    private volatile Thread closer;

    // Stopping the engine waits for its loops and its tunnel to finish. Android
    // allows the main thread seconds before it reports the app as not responding,
    // so a stop asked for there closes the engine on a thread of its own. The
    // worker closes it as well before it lets the next run begin.
    private void closeAside(Node stopping) {
        if (android.os.Looper.myLooper() != android.os.Looper.getMainLooper()) {
            stopping.close();
            return;
        }
        CLOSING.incrementAndGet();
        Thread closing = new Thread(() -> {
            try {
                stopping.close();
            } finally {
                CLOSING.decrementAndGet();
            }
        }, "mnet-vpn-close");
        closer = closing;
        closing.start();
    }

    // Prepare blocks until the control server answers, and for up to 90 seconds
    // while an administrator approves this device. Publish the engine's own
    // join progress meanwhile, or "approval needed" and its link never reach the page.
    private String prepareWithStatus(VpnWorkerGate.Ticket run, Node preparing, String server, String network,
            String name, String authKey, java.util.concurrent.atomic.AtomicReference<String> approval) throws Exception {
        java.util.concurrent.atomic.AtomicBoolean done = new java.util.concurrent.atomic.AtomicBoolean();
        Thread status = new Thread(() -> {
            try {
                while (!done.get()) {
                    String json = preparing.status();
                    JSONObject st = new JSONObject(json);
                    String link = st.optString("approval_url");
                    if (!link.isEmpty()) approval.set(link);
                    if (joinProgress(st.optString("status")) && !publishActive(run, done, json)) return;
                    if (!WORKERS.active(run)) return;
                    Thread.sleep(statusPollMillis);
                }
            } catch (Exception stopped) {
            }
        }, "mnet-vpn-status");
        progress = status;
        status.start();
        try {
            return preparing.prepare(server, network, name, authKey);
        } finally {
            done.set(true);
            status.interrupt();
            try {
                status.join(2000);
            } catch (InterruptedException interrupted) {
                Thread.currentThread().interrupt();
            }
        }
    }

    // Publishing shares the service lock with cancellation, so an in-progress
    // status can never be sent after the final "down" of the same run.
    private boolean publishActive(VpnWorkerGate.Ticket run, java.util.concurrent.atomic.AtomicBoolean done, String json) {
        synchronized (this) {
            if (!WORKERS.active(run) || (done != null && done.get())) return false;
            broadcast(json);
            return true;
        }
    }

    // broadcastLoop pushes status JSON to the activity once a second.
    private static String checkedConnectionStatus(String json) throws Exception {
        JSONObject st = new JSONObject(json);
        if ("up".equals(st.optString("status")) && !st.optBoolean("dns_ready", false)) {
            String category = st.optString("dns_failure", "other");
            dnsFailureCategory = "permission".equals(category) || "address".equals(category) || "occupied".equals(category) ? category : "other";
            throw new Refusal("dns-unavailable", "Private DNS is unavailable. Mnet stopped the VPN instead of leaving a broken resolver. Retry setup; connection recovery is not yet verified on this device.");
        }
        return json;
    }

    // A phone that joined through Multies and is no longer known to the server
    // does not ask to join again by itself (internal/daemon ErrRemoved). The
    // connection stops and the home page offers Join again.
    static final String REMOVED_TEXT = "This phone was removed from its workspace. Open Mnet and tap Join again.";

    private static String stillMember(String json) throws Exception {
        if (new JSONObject(json).optBoolean("removed", false)) throw new Refusal("device-removed", REMOVED_TEXT);
        return json;
    }

    private void broadcastLoop(VpnWorkerGate.Ticket run, Node localNode) throws Exception {
        while (WORKERS.active(run)) {
            if (!publishActive(run, null, stillMember(checkedConnectionStatus(localNode.status())))) return;
            try {
                Thread.sleep(statusPollMillis);
            } catch (InterruptedException ignored) {
                return;
            }
        }
    }

    private void broadcast(String json) {
        Intent i = new Intent(ACTION_STATUS);
        i.setPackage(getPackageName());
        i.putExtra(EXTRA_STATUS, json);
        i.putExtra(EXTRA_ALWAYS_ON, VpnAlwaysOn.managed(this));
        lastAlwaysOn = i.getBooleanExtra(EXTRA_ALWAYS_ON, false);
        lastStatus = json;
        JSONObject st = null;
        try {
            st = new JSONObject(json);
        } catch (Exception unreadable) {
        }
        String state = st == null ? "" : st.optString("status");
        if (st != null && ("device-removed".equals(st.optString("failure")) || st.optBoolean("removed", false))) {
            // Kept, so a restarted app shows Join again instead of trying once more.
            SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
            if (prefs.getBoolean("multies", false) && !prefs.getBoolean("removed", false)) prefs.edit().putBoolean("removed", true).apply();
        }
        // Recorded before anyone hears the status: the home page reads it when "up" arrives.
        if ("up".equals(state) || "waiting-approval".equals(state) || "key-expired".equals(state)) {
            SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
            if (!prefs.getBoolean(JOINED_KEY, false)) prefs.edit().putBoolean(JOINED_KEY, true).apply();
        }
        sendBroadcast(i);
        if (st == null) return;
        try {
            // The notification says what the engine reports, not more.
            String text = "up".equals(state) ? getString(R.string.notification_title) + ": " + st.optString("ipv4")
                    : "waiting-approval".equals(state) && !st.optBoolean("paused", false) ? "Waiting for approval. Open Mnet for the link."
                    : "key-expired".equals(state) ? "Access expired. Open Mnet."
                    : "down".equals(state) ? null : CONNECTING;
            if (text != null && !text.equals(notificationText)) {
                notificationText = text;
                NotificationManager nm = getSystemService(NotificationManager.class);
                nm.notify(NOTIF_ID, buildNotification(text));
            }
        } catch (Exception ignored) {
        }
    }

    private static final String CONNECTING = "Connecting to your private network";
    private volatile String notificationText;

    private Notification buildNotification(String text) {
        Notification.Builder builder = VpnPlatform.notification(this, CHANNEL,
                getString(R.string.notification_channel))
                .setContentTitle(getString(R.string.app_name))
                .setContentText(text)
                .setSmallIcon(R.drawable.mnet_notification)
                // Tapping it brings Mnet forward as it was, like the app's icon does.
                // A viewing or sharing page open above the home page stays open.
                .setContentIntent(android.app.PendingIntent.getActivity(this, 0,
                        new Intent(this, MainActivity.class).setAction(Intent.ACTION_MAIN)
                                .addCategory(Intent.CATEGORY_LAUNCHER).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                        android.app.PendingIntent.FLAG_IMMUTABLE | android.app.PendingIntent.FLAG_UPDATE_CURRENT))
                .setOngoing(true);
        if (!VpnAlwaysOn.managed(this)) {
            Intent stop = new Intent(this, MnetVpnService.class).setAction(ACTION_SWITCH_OFF);
            builder.addAction(new Notification.Action.Builder(
                    null, getString(R.string.disconnect),
                    android.app.PendingIntent.getService(this, 0, stop,
                            android.app.PendingIntent.FLAG_IMMUTABLE)).build());
        }
        return builder.build();
    }

    private void stopMesh() {
        stopMesh(null, null, null);
    }

    // stopMesh tears the tunnel down. A failure reason and its code are kept in
    // the final broadcast so the activity explains it instead of a bare down.
    private void stopMesh(String failure, String lastError, String approvalUrl) {
        Node stopping;
        Thread stopped;
        synchronized (this) {
            WORKERS.cancel(ticket);
            running = false;
            stopping = node;
            if (sharedNode == stopping) sharedNode = null;
            node = null;
            stopped = worker;
        }
        // The next Connect is refused until this worker has exited. Wake it from
        // its status interval instead of leaving that refusal up for a second.
        if (stopped != null && stopped != Thread.currentThread()) stopped.interrupt();
        unwatchNetwork(null);
        if (stopping != null) closeAside(stopping);
        clearRunMark();
        stopForeground(true);
        stopSelf();
        if (lastError != null) {
            // Engine wording can quote the request it made. An address may carry a credential.
            broadcast("{\"status\":\"down\",\"failure\":" + JSONObject.quote(failure == null ? "other" : failure)
                    + ",\"last_error\":" + JSONObject.quote(VpnPlatform.withoutAddresses(lastError))
                    + (approvalUrl == null ? "" : ",\"approval_url\":" + JSONObject.quote(approvalUrl)) + "}");
        } else if (!endedWithReason(lastStatus)) {
            broadcast("{\"status\":\"down\"}");
        }
    }

    // A run that ended with a reason has already said it is down. Android
    // destroys the stopped service next, and a bare "down" from that teardown
    // would replace the reason before the person has read it.
    private static boolean endedWithReason(String json) {
        if (json == null) return false;
        try {
            JSONObject st = new JSONObject(json);
            return "down".equals(st.optString("status")) && !st.optString("last_error").isEmpty();
        } catch (Exception unreadable) {
            return false;
        }
    }

    @Override
    public void onDestroy() {
        stopMesh();
        super.onDestroy();
    }

    @Override
    public void onRevoke() {
        stopMesh();
        super.onRevoke();
    }
}
