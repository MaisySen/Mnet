package au.fintex.mnet;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * The cards at the top of Home and of this phone's page, as the prototype
 * draws them: what needs doing before Always allow works again (paused, or
 * screen sharing stopped), a session that opened without asking, and a
 * device that joined the account. Their buttons and the sheets they open are
 * here too, so both pages do the same.
 */
final class HomeCards {
    private HomeCards() {}

    static final int REQUEST_SHARING = 7302;

    /** A card with a picture, a title, one sentence, and its buttons under them. */
    static LinearLayout card(LinearLayout into, View mark, String title, String text, boolean warn, Runnable dismiss) {
        Activity a = (Activity) into.getContext();
        LinearLayout card = AppUi.column(a);
        android.graphics.drawable.GradientDrawable bg = AppUi.shape(a, warn ? AppUi.WARNING_SOFT : AppUi.SURFACE, AppUi.dark ? AppUi.LINE : 0);
        card.setBackground(bg);
        card.setElevation(warn || AppUi.dark ? 0 : AppUi.dp(a, 1));
        int p = AppUi.dp(a, 16);
        card.setPadding(p, AppUi.dp(a, 14), AppUi.dp(a, 8), AppUi.dp(a, 14));
        LinearLayout.LayoutParams cl = new LinearLayout.LayoutParams(-1, -2);
        cl.topMargin = AppUi.dp(a, 12);
        into.addView(card, cl);
        LinearLayout top = AppUi.row(a);
        top.setGravity(android.view.Gravity.TOP);
        card.addView(top, new LinearLayout.LayoutParams(-1, -2));
        top.addView(mark);
        LinearLayout words = AppUi.column(a);
        LinearLayout.LayoutParams wl = new LinearLayout.LayoutParams(0, -2, 1);
        wl.setMarginStart(AppUi.dp(a, 12));
        wl.setMarginEnd(AppUi.dp(a, 8));
        top.addView(words, wl);
        TextView t = AppUi.text(words, title, 16, AppUi.INK, true);
        if (android.os.Build.VERSION.SDK_INT >= 28) t.setAccessibilityHeading(true);
        TextView s = AppUi.text(words, text, 14, AppUi.MUTED, false);
        ((LinearLayout.LayoutParams) s.getLayoutParams()).topMargin = AppUi.dp(a, 2);
        if (dismiss != null) {
            android.widget.ImageButton close = AppUi.iconButton(a, R.drawable.ic_close, "Dismiss: " + title);
            close.setOnClickListener(v -> dismiss.run());
            top.addView(close);
        }
        return card;
    }

    static Button cardButton(LinearLayout card, String label, int kind) {
        Button b = AppUi.button(card, label, kind);
        LinearLayout.LayoutParams bl = (LinearLayout.LayoutParams) b.getLayoutParams();
        bl.setMarginEnd(AppUi.dp(card.getContext(), 8));
        // A decision about this phone: not taken through anything drawn over it.
        b.setFilterTouchesWhenObscured(true);
        return b;
    }

    static View iconMark(Activity a, int res, boolean warn) {
        android.widget.FrameLayout f = new android.widget.FrameLayout(a);
        android.graphics.drawable.GradientDrawable g = new android.graphics.drawable.GradientDrawable();
        g.setShape(android.graphics.drawable.GradientDrawable.OVAL);
        g.setColor(warn ? AppUi.WARNING_SOFT : AppUi.FILL);
        f.setBackground(g);
        f.addView(AppUi.icon(a, res, 20, warn ? AppUi.WARNING : AppUi.MUTED),
                new android.widget.FrameLayout.LayoutParams(AppUi.dp(a, 20), AppUi.dp(a, 20), android.view.Gravity.CENTER));
        f.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        f.setLayoutParams(new LinearLayout.LayoutParams(AppUi.dp(a, 40), AppUi.dp(a, 40)));
        return f;
    }

    /**
     * What needs doing on this phone before Always allow works again. Paused
     * first: until it is turned back on, someone here has to tap Allow. Then
     * screen sharing, which Android keeps on only until it stops it.
     */
    static void guard(Activity a, LinearLayout into, SharingView v, boolean canWiden) {
        if (v.always.isEmpty()) return;
        if (v.paused) {
            LinearLayout c = card(into, iconMark(a, R.drawable.ic_lock, true), "Always allow is paused",
                    "Until you turn it back on, someone here has to tap Allow.", true, null);
            c.setTag("guard-paused");
            Button on = cardButton(c, "Turn back on", AppUi.PRIMARY);
            on.setId(R.id.resume_always_button);
            on.setEnabled(canWiden);
            on.setOnClickListener(x -> resumeAlways(a));
            if (!canWiden) AppUi.text(c, "This has to wait until you are connected.", 13, AppUi.MUTED, false);
            return;
        }
        if (!HostSessionService.isHosting()) {
            LinearLayout c = card(into, iconMark(a, R.drawable.ic_cast, true), "Screen sharing has stopped",
                    stoppedText(a), true, null);
            c.setTag("guard-sharing");
            Button start = cardButton(c, "Start sharing", AppUi.PRIMARY);
            start.setId(R.id.start_sharing_button);
            start.setEnabled(MnetVpnService.currentNode() != null);
            start.setOnClickListener(x -> startSharing(a));
        }
    }

    // "This phone restarted." only when Android's own count of starts says so.
    static String stoppedText(Activity a) {
        android.content.SharedPreferences prefs = a.getSharedPreferences("mnet", Activity.MODE_PRIVATE);
        int boot = VpnPlatform.bootCount(a), was = prefs.getInt(SHARING_BOOT_KEY, 0);
        String why = boot > 0 && was > 0 && boot != was ? "This phone restarted. " : "";
        return why + "Always allow works again when you start sharing.";
    }

    // The phone's start count when sharing was last started for Always allow.
    static final String SHARING_BOOT_KEY = "always_sharing_boot";

    /** Turn back on, after Stop: the fingerprint, face or PIN first (the owner's decision 1). */
    static void resumeAlways(Activity a) {
        if (!UserCheck.canConfirm(a)) { tell(a, UserCheck.NO_LOCK); return; }
        UserCheck.ask(a, "To turn Always allow back on", () -> SharingStore.run(a, mobile.Sharing::resumeAlways, error -> {
            if (a.isFinishing() || a.isDestroyed()) return;
            if (error != null) tell(a, error);
            else toast(a, "Always allow is back on");
        }));
    }

    /** Android's screen sharing prompt, kept on for Always allow. */
    static void startSharing(Activity a) {
        if (MnetVpnService.currentNode() == null) { tell(a, "Mnet is not connected. It reconnects by itself; try again in a moment."); return; }
        if (HostSessionService.isHosting()) {
            a.startService(new Intent(a, HostSessionService.class).setAction(HostSessionService.ACTION_KEEP));
            toast(a, "Screen sharing is on");
            return;
        }
        android.media.projection.MediaProjectionManager mpm = a.getSystemService(android.media.projection.MediaProjectionManager.class);
        try {
            a.startActivityForResult(mpm.createScreenCaptureIntent(), REQUEST_SHARING);
        } catch (android.content.ActivityNotFoundException missing) {
            tell(a, "This device has no Android screen-sharing prompt for Mnet to open. A work profile or device policy can remove it.");
        }
    }

    /** The page's onActivityResult. True when it was the sharing prompt's answer. */
    static boolean onActivityResult(Activity a, int request, int result, Intent data) {
        if (request != REQUEST_SHARING) return false;
        if (result != Activity.RESULT_OK || data == null) {
            toast(a, "Screen sharing is still off");
            return true;
        }
        startKept(a, result, data);
        toast(a, "Screen sharing is on");
        return true;
    }

    /** Starts sharing with Android's consent, kept on for Always allow. */
    static void startKept(Activity a, int result, Intent data) {
        Intent svc = new Intent(a, HostSessionService.class)
                .putExtra("resultCode", result).putExtra("data", data)
                .putExtra(HostSessionService.EXTRA_KEEP, true);
        if (android.os.Build.VERSION.SDK_INT >= 26) a.startForegroundService(svc);
        else a.startService(svc);
        a.getSharedPreferences("mnet", Activity.MODE_PRIVATE).edit().putInt(SHARING_BOOT_KEY, VpnPlatform.bootCount(a)).apply();
    }

    /**
     * Notices for the owner: a session that opened without asking, and a
     * device that joined the account. Dismissing one marks it seen in Multies.
     */
    static void notices(Activity a, LinearLayout into, SharingView v, Listener page) {
        String owner = a.getSharedPreferences("mnet", Activity.MODE_PRIVATE).getString(MultiesClient.OWNER_KEY, "").trim();
        long now = System.currentTimeMillis();
        java.util.TimeZone tz = java.util.TimeZone.getDefault();
        boolean h24 = android.text.format.DateFormat.is24HourFormat(a);
        for (SharingView.Notice n : v.shownNotices()) {
            String title = v.noticeTitle(n, owner), text = v.noticeText(n, now, tz, h24);
            if ("opened".equals(n.kind)) {
                String who = SharingView.who(n.session, owner);
                TextView face = AppUi.avatar(a, who, who, 40);
                LinearLayout c = card(into, face, title, text, false, () -> seen(a, n, page));
                c.setTag("notice-" + n.session.id);
                if (v.aboutThisPhone(n)) {
                    Button history = cardButton(c, "See history", AppUi.SECONDARY);
                    history.setOnClickListener(x -> {
                        seen(a, n, page);
                        a.startActivity(new Intent(a, HistoryActivity.class));
                    });
                }
            } else {
                LinearLayout c = card(into, iconMark(a, R.drawable.ic_phone, false), title, text, false, null);
                c.setTag("notice-" + n.id);
                LinearLayout pair = AppUi.row(a);
                c.addView(pair, new LinearLayout.LayoutParams(-1, -2));
                LinearLayout left = AppUi.column(a), right = AppUi.column(a);
                pair.addView(left, new LinearLayout.LayoutParams(0, -2, 1));
                pair.addView(right, new LinearLayout.LayoutParams(0, -2, 1));
                Button me = cardButton(left, "It was me", AppUi.SECONDARY);
                me.setOnClickListener(x -> seen(a, n, page));
                Button notMe = cardButton(right, "It wasn't me", AppUi.SECONDARY);
                notMe.setTextColor(AppUi.DANGER);
                notMe.setOnClickListener(x -> page.track(askNotMe(a, n, page), "notme:" + n.id));
            }
        }
    }

    // The entries whose card below the person has closed.
    static final String CONTROL_NOTICE_KEY = "control_notice_closed";

    static java.util.Set<String> controlNoticesClosed(Activity a) {
        return new java.util.TreeSet<>(a.getSharedPreferences("mnet", Activity.MODE_PRIVATE)
                .getStringSet(CONTROL_NOTICE_KEY, java.util.Collections.emptySet()));
    }

    /**
     * Always allow with Control, given when that meant tap and scroll, is view
     * only since the update (package sharing sees to that). Each one is said
     * here, with the way to allow control again, until that is done or the
     * person closes the card.
     */
    static void controlNotices(Activity a, LinearLayout into, SharingView v, Runnable redraw) {
        String workspace = a.getSharedPreferences("mnet", Activity.MODE_PRIVATE).getString(MultiesClient.WORKSPACE_KEY, "").trim();
        java.util.Set<String> closed = controlNoticesClosed(a);
        for (SharingView.Always e : v.always) {
            String key = e.kind + ":" + e.id;
            if (!e.controlAgain || closed.contains(key)) continue;
            String name = v.targetName(e.kind, e.id, workspace);
            LinearLayout c = card(into, iconMark(a, R.drawable.ic_lock, false), "Allow " + name + " to control again?",
                    "Control now includes more: " + HostSessionService.CONTROL_INCLUDES + ". Until you allow it again, " + name
                            + " can only view this phone when nobody is there.", false, () -> {
                        java.util.Set<String> all = controlNoticesClosed(a);
                        all.add(key);
                        a.getSharedPreferences("mnet", Activity.MODE_PRIVATE).edit().putStringSet(CONTROL_NOTICE_KEY, all).apply();
                        redraw.run();
                    });
            c.setTag("notice-control-" + e.id);
            if (!v.alwaysAllowed || v.paused) continue; // nothing can be turned on now
            Button again = cardButton(c, "Allow control", AppUi.SECONDARY);
            again.setOnClickListener(x -> a.startActivity(new Intent(a, AlwaysActivity.class)
                    .putExtra(AlwaysActivity.EXTRA_KIND, e.kind).putExtra(AlwaysActivity.EXTRA_ID, e.id)
                    .putExtra(AlwaysActivity.EXTRA_NAME, name).putExtra(AlwaysActivity.EXTRA_LEVEL, "control")));
        }
    }

    interface Listener {
        // A dialog these cards opened, for the page to show again after a rotation.
        void track(AlertDialog dialog, String kind);
    }

    static void seen(Activity a, SharingView.Notice n, Listener page) {
        String sessions = "opened".equals(n.kind) ? new org.json.JSONArray().put(n.session.id).toString() : "";
        String joins = "joined".equals(n.kind) ? new org.json.JSONArray().put(n.id).toString() : "";
        SharingStore.run(a, s -> s.markSeen(sessions, joins), error -> {
            if (error != null && !a.isFinishing()) tell(a, error);
        });
    }

    /** "It wasn't me": remove a device that joined the account after this one. */
    static AlertDialog askNotMe(Activity a, SharingView.Notice n, Listener page) {
        String name = n.name.isEmpty() ? "this device" : n.name;
        boolean online = Connection.online(a) && MnetVpnService.currentNode() != null;
        AlertDialog d = new AlertDialog.Builder(a)
                .setTitle("Remove " + name + "?")
                .setMessage("It leaves your account right away and can't ask to use your devices again. Then change your Multies password, in case someone else knows it."
                        + (online ? "" : "\n\nYou're offline. Connect to remove it."))
                .setNegativeButton("Cancel", null)
                .setPositiveButton("Remove", (x, w) -> SharingStore.run(a, s -> s.removeDevice(n.id), error -> {
                    if (a.isFinishing() || a.isDestroyed()) return;
                    if (error != null) tell(a, error);
                    else toast(a, "Removed from your account");
                }))
                .show();
        AppUi.sheetDialog(d, AppUi.DANGER_BUTTON);
        guardTaps(d);
        Button remove = d.getButton(AlertDialog.BUTTON_POSITIVE);
        if (remove != null) remove.setEnabled(online);
        return d;
    }

    /** After Stop with Always allow on: it is paused now, and can be turned back on here. */
    static AlertDialog stopped(Activity a, String who) {
        AlertDialog d = new AlertDialog.Builder(a)
                .setTitle((who == null || who.isEmpty() ? "The viewer" : who) + " was disconnected")
                .setMessage("Always allow is now paused on this phone. Until you turn it back on, someone here has to tap Allow.")
                .setNegativeButton("Turn back on", (x, w) -> resumeAlways(a))
                .setPositiveButton("Keep paused", null)
                .show();
        AppUi.sheetDialog(d, AppUi.PRIMARY);
        guardTaps(d);
        return d;
    }

    static void guardTaps(AlertDialog d) {
        if (d.getWindow() != null) d.getWindow().getDecorView().setFilterTouchesWhenObscured(true);
        for (int which : new int[]{AlertDialog.BUTTON_POSITIVE, AlertDialog.BUTTON_NEGATIVE}) {
            Button b = d.getButton(which);
            if (b != null) b.setFilterTouchesWhenObscured(true);
        }
    }

    static void tell(Activity a, String message) {
        if (a.isFinishing() || a.isDestroyed()) return;
        new AlertDialog.Builder(a).setMessage(message).setPositiveButton("OK", null).show();
    }

    static void toast(Activity a, String words) {
        android.widget.Toast.makeText(a, words, android.widget.Toast.LENGTH_SHORT).show();
    }
}
