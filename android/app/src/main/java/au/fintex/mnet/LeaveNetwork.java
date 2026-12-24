package au.fintex.mnet;

import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Handler;
import android.os.Looper;

// Leaving a network, in the only order that is safe. First the connection is
// stopped and its engine has really closed, so nothing can write the identity
// back. Then the engine tells the server and deletes this phone's identity.
// Only then are the saved details forgotten. It runs on a thread of its own
// and belongs to no page, so a rotation cannot cut it short.
final class LeaveNetwork {
    private LeaveNetwork() {}

    // How a leave ended. Anything but LEFT changed nothing that was saved.
    static final int LEFT = 1, NOT_STOPPED = 2, FAILED = 3;

    interface Listener {
        // On the main thread.
        void onLeaveEnded(int result);
    }

    // What is saved about the network this phone was on. The data disclosure,
    // the notification question and the battery notes are about this phone and
    // Mnet. They are kept.
    private static final String[] FORGOTTEN = {"server", "network", "authkey", "name", "exitnode",
            MnetVpnService.JOINED_KEY, "needs_invite", MultiesClient.MULTIES_KEY, MultiesClient.WORKSPACE_KEY,
            MultiesClient.OWNER_KEY, MultiesClient.LABEL_KEY, MultiesClient.REMOVED_KEY, MultiesClient.OFF_KEY, MultiesClient.MULTIES_URL_KEY,
            HomeCards.CONTROL_NOTICE_KEY};

    // How long a stopping connection is waited for. Tests shorten it.
    static volatile long stopWaitMillis = 15_000;

    private static boolean leaving;
    // How the last leave ended, until a page has shown it.
    private static int ended;
    private static Listener listener;

    static synchronized boolean leaving() {
        return leaving;
    }

    // Called on the main thread. Returns false when a leave is already running.
    static boolean start(Context context) {
        Context app = context.getApplicationContext();
        synchronized (LeaveNetwork.class) {
            if (leaving) return false;
            leaving = true;
            ended = 0;
        }
        // Android Settings owns an always-on connection. A disconnect sent to it is ignored.
        boolean held = MnetVpnService.alive() && MnetVpnService.lastAlwaysOn();
        if (!held && MnetVpnService.alive()) {
            try {
                app.startService(new Intent(app, MnetVpnService.class).setAction("disconnect"));
            } catch (RuntimeException refused) {
                // The wait below then finds the connection still running.
            }
        }
        new Thread(() -> finish(held ? NOT_STOPPED : leave(app)), "mnet-leave").start();
        return true;
    }

    private static int leave(Context app) {
        try {
            if (!MnetVpnService.awaitStopped(stopWaitMillis)) return NOT_STOPPED;
        } catch (InterruptedException interrupted) {
            return NOT_STOPPED;
        }
        try {
            // A node that was never started can leave: it works on the saved identity.
            mobile.Mobile.newNode(app.getFilesDir() + "/mnet").leave();
        } catch (Exception failed) {
            // The identity is still on this phone. Its wording can quote an address, so it is not kept.
            return FAILED;
        }
        SharedPreferences.Editor forget = app.getSharedPreferences("mnet", Context.MODE_PRIVATE).edit();
        for (String key : FORGOTTEN) forget.remove(key);
        forget.commit();
        MnetVpnService.forgetStatus();
        return LEFT;
    }

    private static void finish(int result) {
        new Handler(Looper.getMainLooper()).post(() -> {
            Listener page;
            synchronized (LeaveNetwork.class) {
                leaving = false;
                page = listener;
                ended = page == null ? result : 0;
            }
            if (page != null) page.onLeaveEnded(result);
        });
    }

    // Called on the main thread by the page in front, and with null when it
    // leaves the front. A leave that ended while no page was there is told now.
    static void listen(Listener page) {
        int missed;
        synchronized (LeaveNetwork.class) {
            listener = page;
            missed = page == null ? 0 : ended;
            if (page != null) ended = 0;
        }
        if (missed != 0) page.onLeaveEnded(missed);
    }
}
