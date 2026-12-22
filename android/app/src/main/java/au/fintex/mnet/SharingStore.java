package au.fintex.mnet;

import android.content.Context;
import android.os.Handler;
import android.os.Looper;

/**
 * Who may use this phone, for the pages: the engine's Sharing (mobile/sharing.go)
 * for this phone's state directory, the same one the connection uses, so a
 * change counts for it at once. Every call to it can wait on Multies, so it
 * runs on one worker, in the order the person acted, and its answer comes back
 * on the main thread with the latest view. Errors are the engine's sentences,
 * shown as they are.
 */
final class SharingStore {
    private SharingStore() {}

    // The engine's sentence for a server that has no permissions yet (contract section 10).
    static final String NOT_AVAILABLE = "Not available yet. Try again later.";

    interface Op { void run(mobile.Sharing sharing) throws Exception; }

    interface Done {
        // On the main thread. error is null after a success, else a sentence to show.
        void done(String error);
    }

    interface Listener { void changed(SharingView view); }

    // One worker, so changes reach the engine in the order they were made. Tests run it inline.
    static volatile java.util.concurrent.Executor worker = java.util.concurrent.Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "mnet-sharing");
        t.setDaemon(true);
        return t;
    });

    private static mobile.Sharing sharing;
    private static String dir;
    private static volatile String lastView = "";
    private static volatile String lastError;
    private static final java.util.List<Listener> listeners = new java.util.concurrent.CopyOnWriteArrayList<>();

    /** The last view read, never waiting. */
    static SharingView view() { return SharingView.parse(lastView); }

    /** The last view as the engine wrote it, to tell whether anything changed. */
    static String raw() { return lastView; }

    /** What the last refresh said, or null after a success. */
    static String lastError() { return lastError; }

    static void listen(Listener l) { if (!listeners.contains(l)) listeners.add(l); }
    static void unlisten(Listener l) { listeners.remove(l); }

    // On the worker.
    private static synchronized mobile.Sharing sharing(Context c) throws Exception {
        String want = MultiesClient.stateDir(c);
        if (sharing == null || !want.equals(dir)) {
            sharing = mobile.Mobile.newSharing(want);
            dir = want;
        }
        return sharing;
    }

    /** Runs op on the worker, then reads the view again and tells the page and every listener. */
    static void run(Context context, Op op, Done done) {
        Context app = context.getApplicationContext() != null ? context.getApplicationContext() : context;
        Handler main = new Handler(Looper.getMainLooper());
        worker.execute(() -> {
            String error = null, json = null;
            try {
                mobile.Sharing s = sharing(app);
                try {
                    if (op != null) op.run(s);
                } catch (Exception failed) {
                    error = sentence(failed);
                }
                json = s.view();
            } catch (Exception unavailable) {
                error = sentence(unavailable);
            }
            String e = error, view = json;
            main.post(() -> {
                if (view != null) {
                    lastView = view;
                    HomeCards.controlNoticeFor(app, view());
                }
                publish();
                if (done != null) done.done(e);
            });
        });
    }

    /** Asks Multies for the latest view. */
    static void refresh(Context context, Done done) {
        run(context, mobile.Sharing::refresh, error -> {
            lastError = error;
            if (done != null) done.done(error);
        });
    }

    /** The engine says something changed (from the sharing service, any thread). */
    static void changed(Context context) {
        run(context, null, null);
    }

    private static void publish() {
        SharingView v = view();
        for (Listener l : listeners) l.changed(v);
        HostSessionService.viewChanged();
    }

    private static String sentence(Exception e) {
        String m = e.getMessage();
        if (m == null || m.trim().isEmpty()) return "Something went wrong. Try again.";
        // The engine's errors are sentences for the person. Anything else is not shown as it is.
        m = m.trim();
        return Character.isUpperCase(m.charAt(0)) && m.endsWith(".") && m.length() <= 160 ? m : "Something went wrong. Try again.";
    }

    /** Forget everything held: the phone left its workspace. */
    static synchronized void forget() {
        lastView = "";
        lastError = null;
        synchronized (SharingStore.class) {
            sharing = null;
            dir = null;
        }
    }
}
