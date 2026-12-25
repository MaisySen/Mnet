package au.fintex.mnet;

import android.app.Activity;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageInfo;
import android.content.pm.PackageInstaller;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.widget.Button;
import android.widget.LinearLayout;

import java.io.File;
import java.io.FileInputStream;
import java.io.InputStream;
import java.io.OutputStream;

/**
 * App updates for a phone that did not get Mnet from an app store. The
 * control server says which version is the newest (mobile/updates.go checks
 * the answer and the file); this shows it on Home, and installs it when the
 * person asks. Android checks that the update is signed with the same key,
 * and asks the person itself unless Mnet installed the last version too.
 *
 * The build for Google Play has no permission to install, and offers nothing
 * here: Play updates it.
 */
final class Updates {
    private Updates() {}

    static final String INSTALL = "android.permission.REQUEST_INSTALL_PACKAGES";
    // What the server last offered, when it was asked, and the build whose card was closed.
    private static final String FOUND_KEY = "update_found", ASKED_KEY = "update_asked", CLOSED_KEY = "update_closed";
    private static final long EVERY_MS = 6 * 60 * 60 * 1000L;

    enum State { IDLE, CHECKING, DOWNLOADING, INSTALLING }
    private static volatile State state = State.IDLE;
    private static volatile String failure = "";
    // The page in front, drawn again when Android answers. Set and used on the main thread.
    private static Runnable watcher;

    static void watch(Runnable redraw) { watcher = redraw; }

    // Its own worker: a download must not hold up a sign-in. Tests run it inline.
    static volatile java.util.concurrent.Executor worker = java.util.concurrent.Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "mnet-update");
        t.setDaemon(true);
        return t;
    });

    static final class Offer {
        final int build;
        final String version, notes, json;
        Offer(int build, String version, String notes, String json) { this.build = build; this.version = version; this.notes = notes; this.json = json; }
    }

    private static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences("mnet", Context.MODE_PRIVATE);
    }

    static int build(Context c) {
        try {
            PackageInfo info = c.getPackageManager().getPackageInfo(c.getPackageName(), 0);
            return Build.VERSION.SDK_INT >= 28 ? (int) info.getLongVersionCode() : info.versionCode;
        } catch (Exception unknown) {
            return Integer.MAX_VALUE; // never offers a version it cannot compare
        }
    }

    /** Whether this copy of Mnet updates itself. */
    @SuppressWarnings("deprecation")
    static boolean here(Context c) {
        try {
            String[] asked = c.getPackageManager().getPackageInfo(c.getPackageName(), android.content.pm.PackageManager.GET_PERMISSIONS).requestedPermissions;
            if (asked == null || !java.util.Arrays.asList(asked).contains(INSTALL)) return false;
            String from = Build.VERSION.SDK_INT >= 30
                    ? c.getPackageManager().getInstallSourceInfo(c.getPackageName()).getInstallingPackageName()
                    : c.getPackageManager().getInstallerPackageName(c.getPackageName());
            return !"com.android.vending".equals(from);
        } catch (Exception unknown) {
            return false;
        }
    }

    /** The version to offer, or null. */
    static Offer offer(Context c) {
        String json = prefs(c).getString(FOUND_KEY, "");
        if (json.isEmpty() || !here(c)) return null;
        try {
            org.json.JSONObject o = new org.json.JSONObject(json);
            int build = o.getInt("build");
            return build > build(c) ? new Offer(build, o.getString("version"), o.optString("notes", "").trim(), json) : null;
        } catch (org.json.JSONException broken) {
            return null;
        }
    }

    /** Asks the server, at most every few hours unless now is true. done runs on the main thread. */
    static void check(Context context, boolean now, Runnable done) {
        Context c = context.getApplicationContext();
        long at = System.currentTimeMillis(), last = prefs(c).getLong(ASKED_KEY, 0);
        if (state != State.IDLE || !here(c) || !now && last <= at && at - last < EVERY_MS) return;
        state = State.CHECKING;
        failure = "";
        String server = MultiesClient.control(c);
        int build = build(c);
        worker.execute(() -> {
            String found = null;
            try {
                found = mobile.Mobile.checkForUpdate(server, "android", build);
            } catch (Exception unreachable) {
                if (now) failure = "Mnet could not check for updates. Try again when you are online.";
            }
            if (found != null) prefs(c).edit().putString(FOUND_KEY, found).putLong(ASKED_KEY, at).apply();
            finish(done);
        });
    }

    private static void finish(Runnable done) {
        state = State.IDLE;
        new Handler(Looper.getMainLooper()).post(done);
    }

    static String signature(Context c) {
        Offer o = offer(c);
        return o == null ? failure : o.build + "|" + state + "|" + failure + "|" + prefs(c).getInt(CLOSED_KEY, 0);
    }

    static String settingsText(Context c) {
        if (state == State.CHECKING) return "Checking…";
        if (state == State.DOWNLOADING) return "Downloading…";
        if (state == State.INSTALLING) return "Installing…";
        if (!failure.isEmpty()) return failure;
        Offer o = offer(c);
        return o == null ? "You have the newest version" : "Version " + o.version + " is ready";
    }

    /** The card on Home, unless the person closed it for this version. */
    static void card(Activity a, LinearLayout into, Runnable redraw) {
        Offer o = offer(a);
        if (o == null || prefs(a).getInt(CLOSED_KEY, 0) == o.build) return;
        boolean busy = state == State.DOWNLOADING || state == State.INSTALLING;
        String text = !failure.isEmpty() ? failure
                : state == State.DOWNLOADING ? "Downloading…"
                : state == State.INSTALLING ? "Installing. Mnet closes now and connects again by itself."
                : o.notes.isEmpty() ? "It takes about a minute. Mnet connects again by itself." : o.notes;
        LinearLayout c = HomeCards.card(into, HomeCards.iconMark(a, R.drawable.ic_refresh, false), "Mnet " + o.version + " is ready", text, false,
                busy ? null : () -> {
                    prefs(a).edit().putInt(CLOSED_KEY, o.build).apply();
                    redraw.run();
                });
        c.setTag("notice-update");
        if (busy) return;
        Button go = HomeCards.cardButton(c, failure.isEmpty() ? "Update" : "Try again", AppUi.PRIMARY);
        go.setOnClickListener(v -> install(a, o, redraw));
    }

    static void install(Context context, Offer o, Runnable redraw) {
        if (state != State.IDLE) return;
        Context c = context.getApplicationContext();
        state = State.DOWNLOADING;
        failure = "";
        redraw.run();
        String server = MultiesClient.control(c);
        File file = new File(c.getCacheDir(), "update.apk");
        Handler main = new Handler(Looper.getMainLooper());
        worker.execute(() -> {
            try {
                mobile.Mobile.downloadUpdate(server, o.json, file.getPath());
                state = State.INSTALLING;
                main.post(redraw);
                hand(c, file);
            } catch (Exception failed) {
                failure = state == State.INSTALLING ? "Android could not install the update." : "The download did not finish. Check your connection.";
                finish(redraw);
            } finally {
                file.delete();
            }
        });
    }

    // Gives the file to Android, which answers InstallReceiver.
    private static void hand(Context c, File file) throws Exception {
        PackageInstaller installer = c.getPackageManager().getPackageInstaller();
        PackageInstaller.SessionParams p = new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL);
        p.setAppPackageName(c.getPackageName());
        p.setSize(file.length());
        if (Build.VERSION.SDK_INT >= 31) p.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED);
        int id = installer.createSession(p);
        try (PackageInstaller.Session s = installer.openSession(id)) {
            try (InputStream in = new FileInputStream(file); OutputStream out = s.openWrite("mnet", 0, file.length())) {
                byte[] b = new byte[1 << 16];
                for (int n; (n = in.read(b)) > 0; ) out.write(b, 0, n);
                s.fsync(out);
            }
            int flags = PendingIntent.FLAG_UPDATE_CURRENT | (Build.VERSION.SDK_INT >= 31 ? PendingIntent.FLAG_MUTABLE : 0);
            s.commit(PendingIntent.getBroadcast(c, id, new Intent(c, InstallReceiver.class), flags).getIntentSender());
        } catch (Exception failed) {
            try { installer.abandonSession(id); } catch (RuntimeException gone) { /* already ended */ }
            throw failed;
        }
    }

    /** Android's answer. Private to the app: only Android holds the intent that reaches it. */
    public static final class InstallReceiver extends BroadcastReceiver {
        @Override
        @SuppressWarnings("deprecation")
        public void onReceive(Context c, Intent answer) {
            int status = answer.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE);
            if (status == PackageInstaller.STATUS_PENDING_USER_ACTION) {
                Intent ask = answer.getParcelableExtra(Intent.EXTRA_INTENT);
                // The person may also leave Android's question unanswered: the card stays usable.
                state = State.IDLE;
                if (ask != null) {
                    try {
                        c.startActivity(ask.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
                    } catch (RuntimeException refused) {
                        failure = "Open Mnet and try again.";
                    }
                }
                return;
            }
            // After a success this process is replaced; UpdateReceiver connects again.
            failure = status == PackageInstaller.STATUS_SUCCESS || status == PackageInstaller.STATUS_FAILURE_ABORTED ? ""
                    : status == PackageInstaller.STATUS_FAILURE_STORAGE ? "There is not enough free space on this phone."
                    : "Android could not install the update.";
            state = State.IDLE;
            if (watcher != null) watcher.run();
        }
    }

    static void resetForTests() {
        state = State.IDLE;
        failure = "";
        watcher = null;
    }
}
