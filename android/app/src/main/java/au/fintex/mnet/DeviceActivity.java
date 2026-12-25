package au.fintex.mnet;

import android.app.Activity;
import android.app.Dialog;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.os.Bundle;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * This phone's own page, as the prototype draws it: who can use this phone
 * (My devices, one of my devices, a person, everyone; See, View or Control),
 * Share with someone, when nobody is there (Always allow), History and
 * Details. Its list is changed here or in Multies, never from another device.
 * Taking access away counts at once, offline too; giving more needs Multies.
 */
public class DeviceActivity extends Activity implements SharingStore.Listener {

    private LinearLayout body;
    private TextView title;
    private String workspace;
    private boolean inFront;
    // The sheet that is open, to open again after a rotation: its kind, who it is about and the level chosen.
    private Dialog sheet;
    private String sheetKind, sheetTargetKind, sheetTargetId, sheetLevel;
    private android.app.AlertDialog asked;
    private String askedKind;

    private final BroadcastReceiver hostReceiver = new BroadcastReceiver() {
        @Override public void onReceive(Context c, Intent i) { if (inFront) draw(); }
    };

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        body = AppUi.screen(this, null);
        LinearLayout bar = AppUi.row(this);
        body.addView(bar, new LinearLayout.LayoutParams(-1, -2));
        android.widget.ImageButton back = AppUi.iconButton(this, R.drawable.ic_back, "Back");
        back.setOnClickListener(v -> finish());
        bar.addView(back);
        title = new TextView(this);
        title.setTextSize(22);
        title.setTextColor(AppUi.INK);
        title.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        if (android.os.Build.VERSION.SDK_INT >= 28) title.setAccessibilityHeading(true);
        LinearLayout.LayoutParams tl = new LinearLayout.LayoutParams(0, -2, 1);
        tl.setMarginStart(AppUi.dp(this, 12));
        bar.addView(title, tl);
        content = AppUi.column(this);
        body.addView(content, new LinearLayout.LayoutParams(-1, -2));
        workspace = getSharedPreferences("mnet", MODE_PRIVATE).getString(MultiesClient.WORKSPACE_KEY, "").trim();
        if (saved != null) {
            sheetKind = saved.getString("sheet");
            sheetTargetKind = saved.getString("sheet_kind");
            sheetTargetId = saved.getString("sheet_id");
            sheetLevel = saved.getString("sheet_level");
        }
        draw();
        if (sheetKind != null) openSheet(sheetKind, sheetTargetKind, sheetTargetId, sheetLevel);
    }

    private LinearLayout content;

    @Override
    protected void onResume() {
        super.onResume();
        inFront = true;
        SharingStore.listen(this);
        IntentFilter f = new IntentFilter(HostSessionService.ACTION_STATE);
        f.addAction(HostSessionService.ACTION_SHARING);
        f.addAction(MnetVpnService.ACTION_STATUS);
        VpnPlatform.registerPrivateReceiver(this, hostReceiver, f);
        SharingStore.refresh(this, error -> { if (inFront) draw(); });
        draw();
    }

    @Override
    protected void onPause() {
        inFront = false;
        SharingStore.unlisten(this);
        unregisterReceiver(hostReceiver);
        super.onPause();
    }

    @Override
    protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        if (sheet != null && sheet.isShowing()) {
            out.putString("sheet", sheetKind);
            out.putString("sheet_kind", sheetTargetKind);
            out.putString("sheet_id", sheetTargetId);
            out.putString("sheet_level", sheetLevel);
        }
    }

    @Override
    protected void onDestroy() {
        if (sheet != null) sheet.dismiss();
        if (asked != null) asked.dismiss();
        UserCheck.closed(this);
        super.onDestroy();
    }

    @Override
    protected void onActivityResult(int request, int result, Intent data) {
        if (UserCheck.onResult(this, request, result) || HomeCards.onActivityResult(this, request, result, data)) draw();
    }

    @Override
    public void changed(SharingView view) {
        if (inFront) draw();
    }

    // Giving more needs a connection and an answer from Multies. Taking away works here at once.
    private boolean canWiden() {
        return Connection.online(this) && MnetVpnService.currentNode() != null && SharingStore.lastError() == null;
    }

    private String offlineText(String then) {
        String first = !Connection.online(this) ? "You're offline." : MainActivity.CANT_REACH;
        return first + " " + then;
    }

    private String drawn;

    private void draw() {
        SharingView v = SharingStore.view();
        String error = SharingStore.lastError();
        String signature = SharingStore.raw() + '|' + error + '|' + HostSessionService.isHosting() + '|' + canWiden() + '|' + notificationsOn();
        if (signature.equals(drawn)) return;
        drawn = signature;
        content.removeAllViews();
        String label = v.self.name.isEmpty() ? getSharedPreferences("mnet", MODE_PRIVATE).getString(MultiesClient.LABEL_KEY, "This phone") : v.self.name;
        title.setText(label);
        if (!v.known()) {
            // An older server has no permissions (contract section 10), or nothing was heard yet.
            LinearLayout state = AppUi.column(this);
            state.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
            state.setPadding(0, AppUi.dp(this, 48), 0, 0);
            content.addView(state, new LinearLayout.LayoutParams(-1, -2));
            state.addView(AppUi.badge(this, error == null ? R.drawable.ic_refresh : R.drawable.ic_cloud_off, AppUi.TONE_NEUTRAL));
            TextView t = AppUi.text(state, error == null ? "Checking who can use this phone\u2026" : error, 20, AppUi.INK, true);
            t.setId(R.id.device_state_text);
            t.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
            t.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            if (error != null) {
                Button again = AppUi.button(state, "Try again", AppUi.PRIMARY);
                again.setId(R.id.device_retry_button);
                again.setOnClickListener(x -> SharingStore.refresh(this, e -> draw()));
            }
            return;
        }
        HomeCards.guard(this, content, v, canWiden());
        newDevices(v);
        if (!v.always.isEmpty() && !notificationsOn()) {
            HomeCards.card(content, HomeCards.iconMark(this, R.drawable.ic_bell, true), "Notifications are off for Mnet",
                    "This phone can't tell you when someone opens it without asking. Turn them on in Android Settings.", true, null);
        }
        boolean widen = canWiden();
        if (!widen) {
            TextView hint = AppUi.text(content, offlineText("You can take access away now. Giving more has to wait."), 14, AppUi.MUTED, false);
            hint.setId(R.id.device_offline_hint);
            ((LinearLayout.LayoutParams) hint.getLayoutParams()).topMargin = AppUi.dp(this, 12);
            hint.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        }

        AppUi.section(content, "Who can use this phone");
        LinearLayout list = AppUi.group(content);
        list.setId(R.id.device_grants);
        long now = System.currentTimeMillis();
        java.util.TimeZone tz = java.util.TimeZone.getDefault();
        boolean h24 = android.text.format.DateFormat.is24HourFormat(this);
        boolean alone = true;
        for (SharingView.Grant g : v.grants) {
            if (SharingView.PERSON.equals(g.kind) || SharingView.EVERYONE.equals(g.kind)) alone = false;
            String name = v.targetName(g.kind, g.id, workspace);
            AppUi.Row r = AppUi.listRow(list, iconFor(g.kind, g.id, v), name, v.grantSub(g, now, tz, h24), true);
            if (SharingView.PERSON.equals(g.kind)) personMark(r, name);
            r.sub.setSingleLine(false);
            r.view.setTag("grant-" + g.kind + ":" + g.id);
            r.view.setContentDescription(name + ", " + v.grantSub(g, now, tz, h24));
            AppUi.clickable(r.view, () -> openSheet("grant", g.kind, g.id, g.level));
        }
        AppUi.Row add = AppUi.listRow(list, R.drawable.ic_plus, "Share with someone", null, false);
        add.view.setId(R.id.share_with_button);
        add.title.setTextColor(AppUi.ACCENT_TEXT);
        add.view.setContentDescription("Share with someone");
        AppUi.clickable(add.view, () -> openSheet("pick-share", null, null, null));
        if (alone) {
            TextView note = AppUi.text(content, "Nobody else in " + (workspace.isEmpty() ? "your workspace" : workspace) + " can open this phone.", 13, AppUi.MUTED, false);
            ((LinearLayout.LayoutParams) note.getLayoutParams()).setMargins(AppUi.dp(this, 4), AppUi.dp(this, 8), AppUi.dp(this, 4), 0);
        }

        AppUi.section(content, "When nobody is there");
        LinearLayout always = AppUi.group(content);
        boolean can = v.alwaysAllowed && !v.paused;
        AppUi.Row a = AppUi.listRow(always, R.drawable.ic_lock, "Always allow", v.alwaysSummary(workspace), can);
        a.sub.setSingleLine(false);
        a.view.setId(R.id.always_row);
        a.view.setContentDescription("Always allow, " + v.alwaysSummary(workspace));
        if (can) AppUi.clickable(a.view, () -> openSheet("pick-always", null, null, null));
        TextView aside = AppUi.text(content, unattendedText(), 13, AppUi.MUTED, false);
        ((LinearLayout.LayoutParams) aside.getLayoutParams()).setMargins(AppUi.dp(this, 4), AppUi.dp(this, 8), AppUi.dp(this, 4), 0);

        LinearLayout more = AppUi.group(content);
        ((LinearLayout.LayoutParams) more.getLayoutParams()).topMargin = AppUi.dp(this, 22);
        AppUi.Row history = AppUi.listRow(more, R.drawable.ic_clock, "History", "Who used it, and when", true);
        history.view.setId(R.id.history_row);
        history.view.setContentDescription("History, who used it, and when");
        AppUi.clickable(history.view, () -> startActivity(new Intent(this, HistoryActivity.class)));
        AppUi.Row details = AppUi.listRow(more, R.drawable.ic_info, "Details", null, true);
        details.view.setContentDescription("Details");
        AppUi.clickable(details.view, () -> showDetails(v, label));
        AppUi.gap(content, 16);
    }

    // What this phone can do when nobody is there, in plain words (prototype unattendedText), for
    // the Android version it runs, as measured when it locks (ScreenKeeper.whenLocked).
    static String unattendedText() {
        return ScreenKeeper.whenLocked(android.os.Build.VERSION.SDK_INT);
    }

    private boolean notificationsOn() {
        android.app.NotificationManager nm = getSystemService(android.app.NotificationManager.class);
        return nm == null || nm.areNotificationsEnabled();
    }

    // "Sam has a new device": Always allow covers the devices a person had when it was
    // turned on. A later one is asked about until it is turned on again, here.
    private void newDevices(SharingView v) {
        for (SharingView.Always e : v.always) {
            if (!e.newDevice || !SharingView.PERSON.equals(e.kind)) continue;
            String name = v.targetName(e.kind, e.id, workspace);
            LinearLayout c = HomeCards.card(content, AppUi.avatar(this, name, name, 40), name + " has a new device",
                    "Always allow doesn't cover it yet, so someone here has to tap Allow for it.", false, null);
            Button include = HomeCards.cardButton(c, "Include it", AppUi.SECONDARY);
            include.setEnabled(canWiden() && !v.paused);
            include.setOnClickListener(x -> {
                // Turned on again as it is now would settle at View what is still to be asked.
                if (e.controlAgain) { openAlways(v, e.kind, e.id); return; }
                confirmThen("To let " + name + "'s new device in too",
                        s -> s.setAlways(e.kind, e.id, e.level, e.until), "Always allow is on");
            });
        }
    }

    private void showDetails(SharingView v, String label) {
        StringBuilder b = new StringBuilder();
        b.append("Name: ").append(label).append('\n');
        String owner = getSharedPreferences("mnet", MODE_PRIVATE).getString(MultiesClient.OWNER_KEY, "").trim();
        if (!owner.isEmpty()) b.append("Owner: ").append(owner).append(" (you)\n");
        b.append("Type: Android phone\n");
        if (!workspace.isEmpty()) b.append("Workspace: ").append(workspace);
        android.app.AlertDialog d = new android.app.AlertDialog.Builder(this).setTitle(label).setMessage(b.toString()).setPositiveButton("OK", null).show();
        trackAsked(d, null);
    }

    private void trackAsked(android.app.AlertDialog d, String kind) {
        if (asked != null && asked != d) asked.dismiss();
        asked = d;
        askedKind = kind;
    }

    private int iconFor(String kind, String id, SharingView v) {
        switch (kind) {
            case SharingView.MINE: return R.drawable.ic_devices;
            case SharingView.EVERYONE: return R.drawable.ic_people;
            case SharingView.PERSON: return R.drawable.ic_people;
            default:
                for (SharingView.Device d : v.devices) if (d.id.equals(id)) return "android".equalsIgnoreCase(d.platform) || "ios".equalsIgnoreCase(d.platform) ? R.drawable.ic_phone : R.drawable.ic_laptop;
                return R.drawable.ic_devices;
        }
    }

    // A person is their initial in a circle, as everywhere else.
    private void personMark(AppUi.Row r, String name) {
        if (!(r.iconBox instanceof android.view.ViewGroup)) return;
        android.view.ViewGroup box = (android.view.ViewGroup) r.iconBox;
        box.removeAllViews();
        box.setBackground(null);
        box.addView(AppUi.avatar(this, name, name, 40), new android.widget.FrameLayout.LayoutParams(-1, -1));
    }

    // ---- Sheets ----------------------------------------------------------------

    private void openSheet(String kind, String targetKind, String targetId, String level) {
        SharingView v = SharingStore.view();
        if (!v.known()) return;
        if (sheet != null) sheet.dismiss();
        sheetKind = kind; sheetTargetKind = targetKind; sheetTargetId = targetId; sheetLevel = level;
        LinearLayout c = AppUi.column(this);
        switch (kind) {
            case "pick-share": pick(c, v, false); break;
            case "pick-always": pick(c, v, true); break;
            case "level": levelSheet(c, v, targetKind, targetId, level); break;
            case "grant":
                if (v.grant(targetKind, targetId) == null) { sheetKind = null; return; }
                grantSheet(c, v, targetKind, targetId);
                break;
            default: return;
        }
        sheet = AppUi.sheet(this, c);
        sheet.setOnDismissListener(d -> { if (sheet == d) sheetKind = null; });
        if (sheet.getWindow() != null) sheet.getWindow().getDecorView().setFilterTouchesWhenObscured(true);
        sheet.show();
    }

    private void closeSheet() {
        if (sheet != null) sheet.dismiss();
        sheet = null;
        sheetKind = null;
    }

    private TextView sheetTitle(LinearLayout c, String words) {
        TextView t = AppUi.heading(c, words, 20);
        t.setId(R.id.sheet_title);
        return t;
    }

    // Share with someone, or choose who Always allow is for: always by name.
    private void pick(LinearLayout c, SharingView v, boolean always) {
        sheetTitle(c, always ? "Always allow" : "Share with someone");
        TextView lead = AppUi.text(c, always ? "Who can open this phone when nobody is there? Choose one." : "Who can use this phone?", 15, AppUi.MUTED, false);
        ((LinearLayout.LayoutParams) lead.getLayoutParams()).topMargin = AppUi.dp(this, 4);
        java.util.List<SharingView.Target> people = new java.util.ArrayList<>(v.people);
        java.util.List<SharingView.Target> own = new java.util.ArrayList<>();
        for (SharingView.Device d : v.devices) own.add(new SharingView.Target(SharingView.DEVICE, d.id, d.name));
        long now = System.currentTimeMillis();
        java.util.TimeZone tz = java.util.TimeZone.getDefault();
        boolean h24 = android.text.format.DateFormat.is24HourFormat(this);
        LinearLayout peopleBlock = AppUi.column(this), ownBlock = AppUi.column(this);
        if (!people.isEmpty() || !always) {
            AppUi.section(peopleBlock, "People");
            LinearLayout g = AppUi.group(peopleBlock);
            for (SharingView.Target p : people) pickRow(g, v, p.kind, p.id, always, now, tz, h24);
            if (!always) pickRow(g, v, SharingView.EVERYONE, "", false, now, tz, h24);
        }
        boolean mineOffered = !always && v.grant(SharingView.MINE, "") == null;
        if (!own.isEmpty() || mineOffered) {
            AppUi.section(ownBlock, "One of my devices");
            LinearLayout g = AppUi.group(ownBlock);
            if (mineOffered) pickRow(g, v, SharingView.MINE, "", false, now, tz, h24);
            for (SharingView.Target d : own) pickRow(g, v, d.kind, d.id, always, now, tz, h24);
        }
        // Always allow lists one's own devices first; sharing lists people first.
        if (always) { c.addView(ownBlock); c.addView(peopleBlock); } else { c.addView(peopleBlock); c.addView(ownBlock); }
        if (always && people.isEmpty() && own.isEmpty()) AppUi.text(c, "There is nobody to choose yet.", 15, AppUi.MUTED, false);
    }

    private void pickRow(LinearLayout g, SharingView v, String kind, String id, boolean always, long now, java.util.TimeZone tz, boolean h24) {
        SharingView.Grant existing = v.grant(kind, id);
        String name = SharingView.MINE.equals(kind) ? "All my devices" : v.targetName(kind, id, workspace);
        String sub = existing != null ? v.grantSub(existing, now, tz, h24) : SharingView.EVERYONE.equals(kind) ? "Everyone, and anyone who joins later" : null;
        AppUi.Row r = AppUi.listRow(g, iconFor(kind, id, v), name, sub, true);
        if (SharingView.PERSON.equals(kind)) personMark(r, name);
        r.view.setTag("pick-" + kind + ":" + id);
        r.view.setContentDescription(sub == null ? name : name + ", " + sub);
        AppUi.clickable(r.view, () -> {
            if (always) {
                closeSheet();
                openAlways(v, kind, id);
            } else if (existing != null) {
                openSheet("grant", kind, id, existing.level);
            } else {
                // One's own devices start at Control, everyone else at View.
                boolean mine = SharingView.MINE.equals(kind) || SharingView.DEVICE.equals(kind);
                openSheet("level", kind, id, mine ? "control" : "view");
            }
        });
    }

    private void openAlways(SharingView v, String kind, String id) {
        if (!v.alwaysAllowed || v.paused) return;
        SharingView.Grant g = v.grant(kind, id);
        SharingView.Always now = v.always(kind, id);
        String level = now != null ? (now.controlAgain ? "control" : now.level) : g != null && !"see".equals(g.level) ? g.level : SharingView.DEVICE.equals(kind) ? "control" : "view";
        startActivity(new Intent(this, AlwaysActivity.class)
                .putExtra(AlwaysActivity.EXTRA_KIND, kind).putExtra(AlwaysActivity.EXTRA_ID, id)
                .putExtra(AlwaysActivity.EXTRA_NAME, v.targetName(kind, id, workspace)).putExtra(AlwaysActivity.EXTRA_LEVEL, level));
    }

    private void head(LinearLayout c, SharingView v, String kind, String id, String titleText, String sub) {
        LinearLayout head = AppUi.row(this);
        c.addView(head, new LinearLayout.LayoutParams(-1, -2));
        String name = v.targetName(kind, id, workspace);
        if (SharingView.PERSON.equals(kind)) head.addView(AppUi.avatar(this, name, name, 56));
        else head.addView(AppUi.icon(this, iconFor(kind, id, v), 40, AppUi.INK));
        LinearLayout words = AppUi.column(this);
        LinearLayout.LayoutParams wl = new LinearLayout.LayoutParams(0, -2, 1);
        wl.setMarginStart(AppUi.dp(this, 14));
        head.addView(words, wl);
        sheetTitle(words, titleText);
        AppUi.text(words, sub, 15, AppUi.MUTED, false);
    }

    // See, View, Control as one row of three. off: a level that cannot be chosen now.
    private void levels(LinearLayout c, String[] list, String current, java.util.function.Predicate<String> off, java.util.function.Consumer<String> pick) {
        // Side by side where the words fit; one above another on a narrow screen with large text,
        // so that no word is broken.
        android.content.res.Configuration config = getResources().getConfiguration();
        boolean stacked = config.screenWidthDp / Math.max(1f, config.fontScale) < 300;
        LinearLayout row = stacked ? AppUi.column(this) : AppUi.row(this);
        LinearLayout.LayoutParams rl = new LinearLayout.LayoutParams(-1, -2);
        rl.topMargin = AppUi.dp(this, 16);
        c.addView(row, rl);
        for (String l : list) {
            LinearLayout slot = AppUi.column(this);
            LinearLayout.LayoutParams sl = stacked ? new LinearLayout.LayoutParams(-1, -2) : new LinearLayout.LayoutParams(0, -2, 1);
            if (stacked) sl.bottomMargin = AppUi.dp(this, 6); else sl.setMarginEnd(AppUi.dp(this, 6));
            row.addView(slot, sl);
            boolean chosen = l.equals(current);
            Button b = AppUi.button(slot, SharingView.levelWord(l), chosen ? AppUi.PRIMARY : AppUi.SECONDARY);
            ((LinearLayout.LayoutParams) b.getLayoutParams()).topMargin = 0;
            b.setTag("level-" + l);
            b.setPadding(AppUi.dp(this, 6), b.getPaddingTop(), AppUi.dp(this, 6), b.getPaddingBottom());
            b.setEnabled(chosen || !off.test(l));
            b.setContentDescription(SharingView.levelWord(l) + (chosen ? ", chosen" : ""));
            b.setSelected(chosen);
            b.setFilterTouchesWhenObscured(true);
            if (!chosen) b.setOnClickListener(x -> pick.accept(l));
        }
    }

    // What they can do, before sharing: See, View or Control, then Share.
    private void levelSheet(LinearLayout c, SharingView v, String kind, String id, String level) {
        String name = SharingView.MINE.equals(kind) ? "all my devices" : v.targetName(kind, id, workspace);
        head(c, v, kind, id, "Share with " + name, "What can they do?");
        levels(c, new String[]{"see", "view", "control"}, level, l -> false, l -> openSheet("level", kind, id, l));
        TextView line = AppUi.text(c, SharingView.levelLine(kind, v.targetName(kind, id, workspace), level) + ("see".equals(level) ? "" : " You tap Allow each time."), 15, AppUi.INK, false);
        line.setId(R.id.level_line);
        ((LinearLayout.LayoutParams) line.getLayoutParams()).topMargin = AppUi.dp(this, 12);
        if (SharingView.DEVICE.equals(kind) && SharingView.rank(effective(v, kind, id)) >= SharingView.rank("control")) {
            AppUi.text(c, "My devices can already do this. To skip tapping Allow, use Always allow.", 14, AppUi.MUTED, false);
        }
        boolean ok = canWiden();
        if (!ok) AppUi.text(c, offlineText("Nothing has been shared yet. Try again when you are connected."), 14, AppUi.MUTED, false);
        Button share = AppUi.button(c, "Share", AppUi.PRIMARY);
        share.setId(R.id.grant_share_button);
        share.setEnabled(ok);
        share.setFilterTouchesWhenObscured(true);
        share.setOnClickListener(x -> {
            share.setEnabled(false);
            SharingStore.run(this, s -> s.setGrant(kind, id, level), error -> {
                if (isFinishing() || isDestroyed()) return;
                if (error != null) { share.setEnabled(true); HomeCards.tell(this, error); return; }
                closeSheet();
                HomeCards.toast(this, "Shared");
            });
        });
    }

    // What a target has now: its own grant, or one that covers it (My devices, Everyone).
    static String effective(SharingView v, String kind, String id) {
        SharingView.Grant own = v.grant(kind, id);
        SharingView.Grant cover = SharingView.DEVICE.equals(kind) ? v.grant(SharingView.MINE, "") : SharingView.PERSON.equals(kind) ? v.grant(SharingView.EVERYONE, "") : null;
        int best = Math.max(own == null ? 0 : SharingView.rank(own.level), cover == null ? 0 : SharingView.rank(cover.level));
        return SharingView.LEVELS[best];
    }

    // Change what one person or device can do, Ask me or Always allow, or stop sharing.
    private void grantSheet(LinearLayout c, SharingView v, String kind, String id) {
        SharingView.Grant g = v.grant(kind, id);
        SharingView.Always always = v.always(kind, id);
        String name = v.targetName(kind, id, workspace);
        boolean ok = canWiden();
        head(c, v, kind, id, name, SharingView.MINE.equals(kind) ? "Every device you add to Mnet" : "What they can do on this phone");
        levels(c, new String[]{"see", "view", "control"}, g.level, l -> !ok && SharingView.rank(l) > SharingView.rank(g.level), l -> setLevel(v, g, always, name, l));
        TextView line = AppUi.text(c, SharingView.levelLine(kind, name, g.level), 15, AppUi.INK, false);
        line.setId(R.id.level_line);
        ((LinearLayout.LayoutParams) line.getLayoutParams()).topMargin = AppUi.dp(this, 12);
        if (!ok) AppUi.text(c, offlineText("You can take access away now. Giving more has to wait."), 14, AppUi.MUTED, false);
        if (!"see".equals(g.level)) {
            String who = SharingView.MINE.equals(kind) ? "they connect" : SharingView.EVERYONE.equals(kind) ? "someone connects" : name + " connects";
            AppUi.section(c, "When " + who);
            android.widget.RadioGroup group = new android.widget.RadioGroup(this);
            c.addView(group, new LinearLayout.LayoutParams(-1, -2));
            String why = "";
            if (!g.named()) why = "Only for one person or one device you choose by name.";
            else if (!v.alwaysAllowed) why = v.alwaysSummary(workspace);
            else if (v.paused && always == null) why = "Paused on this phone. Turn it back on first.";
            else if (!ok && always == null) why = "Has to wait until you are back online.";
            java.util.TimeZone tz = java.util.TimeZone.getDefault();
            String alwaysSub = always != null ? cap(v.paused ? "paused" : AlwaysUntil.text(always.until, System.currentTimeMillis(), tz, android.text.format.DateFormat.is24HourFormat(this))) + "." + (v.paused || !ok ? "" : " Tap to change.")
                    : why.isEmpty() ? "Nobody needs to be there." : why;
            android.widget.RadioButton ask = radio(group, "Ask me", "Someone here taps Allow each time.", always == null);
            ask.setId(R.id.ask_me_radio);
            android.widget.RadioButton on = radio(group, "Always allow", alwaysSub, always != null);
            on.setId(R.id.always_radio);
            // On already: tap to change it, while not paused and connected. Off: only when nothing stands in the way.
            on.setEnabled(always != null ? !v.paused && ok : why.isEmpty());
            ask.setOnClickListener(x -> {
                if (always == null) return;
                SharingStore.run(this, s -> s.clearAlways(kind, id), error -> {
                    if (error != null && !isFinishing()) HomeCards.tell(this, error);
                    if (!isFinishing()) openSheet("grant", kind, id, null);
                });
            });
            on.setOnClickListener(x -> {
                if (!on.isEnabled()) return;
                closeSheet();
                openAlways(v, kind, id);
            });
        }
        String stop = SharingView.MINE.equals(kind) ? "Stop sharing with my devices" : "Stop sharing with " + (SharingView.EVERYONE.equals(kind) ? "everyone" : name);
        Button remove = AppUi.link(c, stop);
        remove.setId(R.id.stop_sharing_button);
        remove.setTextColor(AppUi.DANGER);
        remove.setFilterTouchesWhenObscured(true);
        remove.setOnClickListener(x -> SharingStore.run(this, s -> {
            if (always != null) s.clearAlways(kind, id);
            s.setGrant(kind, id, "none");
        }, error -> {
            if (isFinishing() || isDestroyed()) return;
            if (error != null) { HomeCards.tell(this, error); return; }
            closeSheet();
            HomeCards.toast(this, "No longer shared");
        }));
    }

    private static String cap(String t) { return t.isEmpty() ? t : Character.toUpperCase(t.charAt(0)) + t.substring(1); }

    private android.widget.RadioButton radio(android.widget.RadioGroup group, String titleText, String sub, boolean checked) {
        android.widget.RadioButton r = new android.widget.RadioButton(this);
        android.text.SpannableStringBuilder words = new android.text.SpannableStringBuilder(titleText);
        words.setSpan(new android.text.style.StyleSpan(android.graphics.Typeface.BOLD), 0, titleText.length(), 0);
        int start = words.length();
        words.append('\n').append(sub);
        words.setSpan(new android.text.style.ForegroundColorSpan(AppUi.MUTED), start, words.length(), 0);
        words.setSpan(new android.text.style.RelativeSizeSpan(0.88f), start, words.length(), 0);
        r.setText(words);
        r.setTextColor(AppUi.INK);
        r.setTextSize(16);
        r.setMinHeight(AppUi.dp(this, 56));
        r.setPadding(AppUi.dp(this, 8), AppUi.dp(this, 8), 0, AppUi.dp(this, 8));
        r.setButtonTintList(android.content.res.ColorStateList.valueOf(AppUi.ACCENT));
        r.setFilterTouchesWhenObscured(true);
        r.setChecked(checked);
        group.addView(r, new android.widget.RadioGroup.LayoutParams(-1, -2));
        r.jumpDrawablesToCurrentState();
        return r;
    }

    // Less counts at once, offline too. More needs Multies; raising an Always allow
    // needs the fingerprint, face or PIN again, and raises the Always allow with it.
    private void setLevel(SharingView v, SharingView.Grant g, SharingView.Always always, String name, String level) {
        boolean raise = SharingView.rank(level) > SharingView.rank(g.level);
        if (!raise) {
            SharingStore.run(this, s -> s.setGrant(g.kind, g.id, level), error -> after(error, g, null));
            return;
        }
        if (always == null) {
            SharingStore.run(this, s -> s.setGrant(g.kind, g.id, level), error -> after(error, g, null));
            return;
        }
        // Control given to someone who needs nobody here says what it includes, as Always allow does.
        String why = "control".equals(level)
                ? "To let " + name + " control this phone. " + name + " will be able to " + HostSessionService.CONTROL_INCLUDES + ", even when nobody is there"
                : "To let " + name + " view this phone";
        confirmThen(why, s -> {
            s.setGrant(g.kind, g.id, level);
            s.setAlways(g.kind, g.id, level, always.until);
        }, null);
    }

    private void after(String error, SharingView.Grant g, String toast) {
        if (isFinishing() || isDestroyed()) return;
        if (error != null) HomeCards.tell(this, error);
        else if (toast != null) HomeCards.toast(this, toast);
        if (sheetKind != null && "grant".equals(sheetKind)) openSheet("grant", g.kind, g.id, null);
    }

    // The fingerprint, face or PIN, then a change that gives more without anyone here.
    private void confirmThen(String why, SharingStore.Op op, String toast) {
        if (!UserCheck.canConfirm(this)) { HomeCards.tell(this, UserCheck.NO_LOCK); return; }
        UserCheck.ask(this, why, () -> SharingStore.run(this, op, error -> {
            if (isFinishing() || isDestroyed()) return;
            if (error != null) HomeCards.tell(this, error);
            else if (toast != null) HomeCards.toast(this, toast);
            if ("grant".equals(sheetKind)) openSheet("grant", sheetTargetKind, sheetTargetId, null);
        }));
    }
}
