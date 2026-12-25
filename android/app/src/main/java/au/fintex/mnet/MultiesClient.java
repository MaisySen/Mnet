package au.fintex.mnet;

import android.content.Context;
import android.content.SharedPreferences;
import android.os.Handler;
import android.os.Looper;

import org.json.JSONObject;

/**
 * Joining a Multies workspace, for the pages. The Go side (mobile/multies.go)
 * does the work and keeps the waiting sign-in in the app's private files;
 * this runs it off the main thread, one call at a time, and hands the answer
 * back on the main thread. Errors arrive as a kind the page turns into its
 * sentence and button. Nothing here logs or keeps a code.
 */
final class MultiesClient {
    private MultiesClient() {}

    interface Answer {
        // On the main thread. json is the result, or null with kind set.
        void done(String json, String kind, String sentence);
    }

    // One worker, so a sign-in answer cannot be used twice at once. Tests run it inline.
    static volatile java.util.concurrent.Executor worker = java.util.concurrent.Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "mnet-multies");
        t.setDaemon(true);
        return t;
    });

    interface Call { String run() throws Exception; }

    static void run(Call call, Answer answer) {
        Handler main = new Handler(Looper.getMainLooper());
        worker.execute(() -> {
            String json = null, kind = null, sentence = "";
            try {
                json = call.run();
            } catch (Exception failed) {
                String message = failed.getMessage() == null ? "" : failed.getMessage();
                int colon = message.indexOf(": ");
                kind = colon < 0 ? message : message.substring(0, colon);
                sentence = colon < 0 ? "" : message.substring(colon + 2);
                if (kind.isEmpty()) kind = "failed";
            }
            String result = json, k = kind, s = sentence;
            main.post(() -> answer.done(result, k, s));
        });
    }

    static String stateDir(Context c) {
        return c.getFilesDir() + "/mnet";
    }

    // Where the control server was up to 0.11.0. The engine takes a joined phone to
    // the new address by itself (package daemon, moved.go); this keeps what the app
    // shows and compares, the saved "server", the same.
    private static final String MOVED_FROM = "https://mnet-control.onrender.com";

    static void followMovedServer(Context c) {
        android.content.SharedPreferences p = c.getSharedPreferences("mnet", Context.MODE_PRIVATE);
        if (p.getString("server", "").trim().replaceAll("/+$", "").equalsIgnoreCase(MOVED_FROM)) p.edit().putString("server", control(c)).apply();
    }

    // The control server this app joins Multies workspaces through.
    static String control(Context c) {
        return c.getString(R.string.server_default);
    }

    // The name Multies shows for this phone: the one its owner gave it in
    // Android Settings ("Priya's Galaxy S23"), else its model.
    static String deviceLabel(Context c) {
        String name = null;
        try {
            if (android.os.Build.VERSION.SDK_INT >= 25) {
                name = android.provider.Settings.Global.getString(c.getContentResolver(), android.provider.Settings.Global.DEVICE_NAME);
            }
        } catch (RuntimeException unreadable) {
        }
        if (name == null || name.trim().isEmpty()) name = android.os.Build.MODEL;
        name = name == null ? "" : name.trim();
        return name.length() > 40 ? name.substring(0, 40).trim() : name;
    }

    // What a finished enrollment leaves for the VPN service and the pages:
    // the same keys an invite join saves, plus who and where.
    static void remember(Context c, String json) throws org.json.JSONException {
        JSONObject r = new JSONObject(json);
        SharedPreferences.Editor e = c.getSharedPreferences("mnet", Context.MODE_PRIVATE).edit();
        e.putString("server", r.getString("server"));
        e.putString("network", r.getString("network"));
        e.putString("name", r.getString("name"));
        e.putString("authkey", "");
        e.putString("exitnode", "");
        e.putBoolean(MULTIES_KEY, true);
        e.putString(WORKSPACE_KEY, r.optString("workspace_name"));
        e.putString(OWNER_KEY, r.optString("owner_name"));
        e.putString(LABEL_KEY, r.optString("device_name"));
        // The credential is approved: this phone is on the network now.
        e.putBoolean(MnetVpnService.JOINED_KEY, true);
        e.remove(REMOVED_KEY);
        e.remove("needs_invite");
        e.commit();
    }

    static final String MULTIES_KEY = "multies", WORKSPACE_KEY = "workspace", OWNER_KEY = "owner_name",
            LABEL_KEY = "device_label", REMOVED_KEY = "removed", OFF_KEY = "switched_off", MULTIES_URL_KEY = "multies_url";

    static boolean enrolled(Context c) {
        return c.getSharedPreferences("mnet", Context.MODE_PRIVATE).getBoolean(MULTIES_KEY, false);
    }
}
