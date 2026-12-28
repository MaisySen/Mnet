package au.fintex.mnet;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * Always allow for one person or one of the owner's devices, chosen by name:
 * View or Control, and until when. Turn on asks for the fingerprint, face or
 * PIN first, then Android's screen sharing prompt when sharing is not on yet,
 * because Android lets nobody see this screen without it. A person always
 * gets an end, at most 90 days away; only one's own devices can have none.
 */
public class AlwaysActivity extends Activity {
    static final String EXTRA_KIND = "kind", EXTRA_ID = "id", EXTRA_NAME = "name", EXTRA_LEVEL = "level";
    private static final int REQUEST_CAPTURE = 7303, REQUEST_NOTIFICATIONS = 7304;

    private String kind, id, name, level, choice;
    private long day;
    private boolean person;
    private LinearLayout content, footer;
    // The person confirmed it is them on this page, for this Turn on. Memory only.
    private boolean confirmed;
    // Turning on is on its way, which can take seconds: the page says so and asks nothing again meanwhile.
    private boolean working;

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        kind = getIntent().getStringExtra(EXTRA_KIND);
        id = getIntent().getStringExtra(EXTRA_ID);
        name = getIntent().getStringExtra(EXTRA_NAME);
        level = getIntent().getStringExtra(EXTRA_LEVEL);
        person = SharingView.PERSON.equals(kind);
        if (!(person || SharingView.DEVICE.equals(kind)) || id == null || id.isEmpty()) { finish(); return; }
        if (name == null || name.trim().isEmpty()) name = person ? "Someone in your workspace" : "One of your devices";
        if (!"control".equals(level)) level = "view";
        java.util.TimeZone tz = java.util.TimeZone.getDefault();
        // A person gets today; one's own device stays on until it is turned off.
        choice = person ? AlwaysUntil.TODAY : AlwaysUntil.OFF;
        day = AlwaysUntil.firstGuess(System.currentTimeMillis(), tz);
        if (saved != null) {
            level = "control".equals(saved.getString("level")) ? "control" : "view";
            String c = saved.getString("choice");
            if (c != null && AlwaysUntil.choices(person).contains(c)) choice = c;
            day = saved.getLong("day", day);
        }
        footer = AppUi.column(this);
        LinearLayout body = AppUi.screen(this, footer);
        LinearLayout bar = AppUi.row(this);
        body.addView(bar, new LinearLayout.LayoutParams(-1, -2));
        android.widget.ImageButton back = AppUi.iconButton(this, R.drawable.ic_back, "Back");
        back.setOnClickListener(v -> finish());
        bar.addView(back);
        TextView title = new TextView(this);
        title.setText("Always allow");
        title.setTextSize(22);
        title.setTextColor(AppUi.INK);
        title.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        if (android.os.Build.VERSION.SDK_INT >= 28) title.setAccessibilityHeading(true);
        LinearLayout.LayoutParams tl = new LinearLayout.LayoutParams(0, -2, 1);
        tl.setMarginStart(AppUi.dp(this, 12));
        bar.addView(title, tl);
        content = AppUi.column(this);
        body.addView(content, new LinearLayout.LayoutParams(-1, -2));
        draw();
    }

    @Override
    protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        out.putString("level", level);
        out.putString("choice", choice);
        out.putLong("day", day);
    }

    @Override
    protected void onResume() {
        super.onResume();
        draw();
    }

    @Override
    protected void onDestroy() {
        UserCheck.closed(this);
        super.onDestroy();
    }

    private boolean canWiden() {
        return Connection.online(this) && MnetVpnService.currentNode() != null && SharingStore.lastError() == null;
    }

    private void draw() {
        content.removeAllViews();
        footer.removeAllViews();
        long now = System.currentTimeMillis();
        java.util.TimeZone tz = java.util.TimeZone.getDefault();
        boolean h24 = android.text.format.DateFormat.is24HourFormat(this);
        LinearLayout hero = AppUi.row(this);
        hero.setPadding(0, AppUi.dp(this, 16), 0, AppUi.dp(this, 4));
        content.addView(hero, new LinearLayout.LayoutParams(-1, -2));
        if (person) hero.addView(AppUi.avatar(this, name, name, 56));
        else hero.addView(AppUi.icon(this, R.drawable.ic_devices, 40, AppUi.INK));
        TextView says = new TextView(this);
        android.text.SpannableStringBuilder words = new android.text.SpannableStringBuilder(name);
        words.setSpan(new android.text.style.StyleSpan(android.graphics.Typeface.BOLD), 0, name.length(), 0);
        words.append(" can ").append("control".equals(level) ? "view and control" : "view").append(" this phone without asking, even when nobody is there.");
        if ("control".equals(level)) words.append(" ").append(name).append(" will be able to ").append(HostSessionService.CONTROL_INCLUDES).append(".");
        says.setText(words);
        says.setId(R.id.always_says);
        says.setTextSize(17);
        says.setTextColor(AppUi.INK);
        says.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        LinearLayout.LayoutParams sl = new LinearLayout.LayoutParams(0, -2, 1);
        sl.setMarginStart(AppUi.dp(this, 14));
        hero.addView(says, sl);

        LinearLayout seg = AppUi.row(this);
        LinearLayout.LayoutParams gl = new LinearLayout.LayoutParams(-1, -2);
        gl.topMargin = AppUi.dp(this, 16);
        content.addView(seg, gl);
        for (String l : new String[]{"view", "control"}) {
            LinearLayout slot = AppUi.column(this);
            LinearLayout.LayoutParams ll = new LinearLayout.LayoutParams(0, -2, 1);
            ll.setMarginEnd(AppUi.dp(this, 6));
            seg.addView(slot, ll);
            boolean chosen = l.equals(level);
            Button b = AppUi.button(slot, SharingView.levelWord(l), chosen ? AppUi.PRIMARY : AppUi.SECONDARY);
            ((LinearLayout.LayoutParams) b.getLayoutParams()).topMargin = 0;
            b.setTag("level-" + l);
            b.setContentDescription(SharingView.levelWord(l) + (chosen ? ", chosen" : ""));
            b.setFilterTouchesWhenObscured(true);
            b.setOnClickListener(x -> { level = l; draw(); });
        }

        AppUi.section(content, "Until");
        android.widget.RadioGroup group = new android.widget.RadioGroup(this);
        group.setBackground(AppUi.shape(this, AppUi.SURFACE, AppUi.dark ? AppUi.LINE : 0));
        group.setPadding(AppUi.dp(this, 12), AppUi.dp(this, 4), AppUi.dp(this, 12), AppUi.dp(this, 4));
        content.addView(group, new LinearLayout.LayoutParams(-1, -2));
        for (String c : AlwaysUntil.choices(person)) {
            String t, sub;
            switch (c) {
                case AlwaysUntil.HOUR: t = "1 hour"; sub = cap(AlwaysUntil.text(AlwaysUntil.until(c, person, now, 0, tz), now, tz, h24)); break;
                case AlwaysUntil.TODAY: t = "Today"; sub = cap(AlwaysUntil.text(AlwaysUntil.until(c, person, now, 0, tz), now, tz, h24)); break;
                case AlwaysUntil.DATE: {
                    t = "A date";
                    long end = AlwaysUntil.until(c, person, now, day, tz);
                    sub = AlwaysUntil.DATE.equals(choice) && end > 0 ? cap(AlwaysUntil.text(end, now, tz, h24)) : "";
                    break;
                }
                default: t = "Until I turn it off"; sub = ""; break;
            }
            android.widget.RadioButton r = radio(group, t, sub, c.equals(choice));
            r.setTag("until-" + c);
            r.setOnClickListener(x -> { choice = c; draw(); });
            if (AlwaysUntil.DATE.equals(c) && AlwaysUntil.DATE.equals(choice)) {
                Button last = AppUi.button(content, "Last day: " + AlwaysUntil.dayText(now, day, tz), AppUi.SECONDARY);
                content.removeView(last);
                group.addView(last, new android.widget.RadioGroup.LayoutParams(-1, -2));
                last.setId(R.id.always_last_day);
                last.setContentDescription("Last day, " + AlwaysUntil.dayText(now, day, tz) + ". Change");
                last.setOnClickListener(x -> pickDay());
            }
        }
        LinearLayout aside = AppUi.row(this);
        aside.setGravity(android.view.Gravity.TOP);
        LinearLayout.LayoutParams al = new LinearLayout.LayoutParams(-1, -2);
        al.topMargin = AppUi.dp(this, 16);
        content.addView(aside, al);
        aside.addView(AppUi.icon(this, R.drawable.ic_cast, 20, AppUi.MUTED));
        TextView note = new TextView(this);
        note.setText(DeviceActivity.unattendedText());
        note.setTextSize(14);
        note.setTextColor(AppUi.MUTED);
        LinearLayout.LayoutParams nl = new LinearLayout.LayoutParams(0, -2, 1);
        nl.setMarginStart(AppUi.dp(this, 10));
        aside.addView(note, nl);
        AppUi.gap(content, 12);

        boolean ok = canWiden();
        if (!ok) {
            TextView wait = AppUi.text(footer, (!Connection.online(this) ? "You're offline." : MainActivity.CANT_REACH) + " This has to wait until you are connected.", 14, AppUi.MUTED, false);
            wait.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        } else if (!UserCheck.canConfirm(this)) {
            AppUi.text(footer, UserCheck.NO_LOCK, 14, AppUi.MUTED, false);
        }
        Button on = AppUi.button(footer, working ? "Turning on\u2026" : "Turn on", AppUi.PRIMARY);
        on.setId(R.id.always_turn_on);
        AppUi.leadIcon(on, R.drawable.ic_fingerprint);
        on.setEnabled(!working && ok && UserCheck.canConfirm(this));
        on.setFilterTouchesWhenObscured(true);
        on.setOnClickListener(x -> turnOn());
    }

    private static String cap(String t) { return t.isEmpty() ? t : Character.toUpperCase(t.charAt(0)) + t.substring(1); }

    private android.widget.RadioButton radio(android.widget.RadioGroup group, String titleText, String sub, boolean checked) {
        android.widget.RadioButton r = new android.widget.RadioButton(this);
        android.text.SpannableStringBuilder words = new android.text.SpannableStringBuilder(titleText);
        if (!sub.isEmpty()) {
            int start = words.length();
            words.append('\n').append(sub);
            words.setSpan(new android.text.style.ForegroundColorSpan(AppUi.MUTED), start, words.length(), 0);
            words.setSpan(new android.text.style.RelativeSizeSpan(0.88f), start, words.length(), 0);
        }
        r.setText(words);
        r.setTextColor(AppUi.INK);
        r.setTextSize(16);
        r.setMinHeight(AppUi.dp(this, 52));
        r.setPadding(AppUi.dp(this, 8), AppUi.dp(this, 6), 0, AppUi.dp(this, 6));
        r.setButtonTintList(android.content.res.ColorStateList.valueOf(AppUi.ACCENT));
        // Checked before it joins the group, and drawn so at once: a choice that was just
        // made shows filled, not mid-animation, and TalkBack reads the same state.
        r.setChecked(checked);
        group.addView(r, new android.widget.RadioGroup.LayoutParams(-1, -2));
        r.jumpDrawablesToCurrentState();
        return r;
    }

    private void pickDay() {
        java.util.TimeZone tz = java.util.TimeZone.getDefault();
        long now = System.currentTimeMillis();
        java.util.Calendar c = java.util.Calendar.getInstance(tz);
        c.setTimeInMillis(day);
        android.app.DatePickerDialog d = new android.app.DatePickerDialog(this, (picker, y, m, dd) -> {
            long chosen = AlwaysUntil.dayStart(y, m + 1, dd, tz);
            if (AlwaysUntil.until(AlwaysUntil.DATE, person, System.currentTimeMillis(), chosen, tz) > 0) day = chosen;
            draw();
        }, c.get(java.util.Calendar.YEAR), c.get(java.util.Calendar.MONTH), c.get(java.util.Calendar.DAY_OF_MONTH));
        d.getDatePicker().setMinDate(AlwaysUntil.startOf(now, tz));
        // The end of the last day must still be within 90 days for a person (the engine's limit).
        d.getDatePicker().setMaxDate(AlwaysUntil.lastDay(person, now, tz));
        d.show();
    }

    // Turn on: the fingerprint, face or PIN, then screen sharing if it is off, then Multies.
    private void turnOn() {
        if (working || !canWiden()) return;
        if (!UserCheck.canConfirm(this)) { HomeCards.tell(this, UserCheck.NO_LOCK); return; }
        // Without notifications nothing tells the person when someone opens this phone. Asked once.
        if (android.os.Build.VERSION.SDK_INT >= 33
                && checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) != android.content.pm.PackageManager.PERMISSION_GRANTED
                && !getSharedPreferences("mnet", MODE_PRIVATE).getBoolean("notifications_asked", false)) {
            getSharedPreferences("mnet", MODE_PRIVATE).edit().putBoolean("notifications_asked", true).apply();
            requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS}, REQUEST_NOTIFICATIONS);
            return;
        }
        confirm();
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        if (code == REQUEST_NOTIFICATIONS) confirm();
    }

    private void confirm() {
        confirmed = false;
        UserCheck.ask(this, "To turn on Always allow for " + name, () -> {
            confirmed = true;
            if (HostSessionService.isHosting()) {
                startService(new Intent(this, HostSessionService.class).setAction(HostSessionService.ACTION_KEEP));
                apply();
                return;
            }
            android.media.projection.MediaProjectionManager mpm = getSystemService(android.media.projection.MediaProjectionManager.class);
            try {
                startActivityForResult(mpm.createScreenCaptureIntent(), REQUEST_CAPTURE);
            } catch (android.content.ActivityNotFoundException missing) {
                confirmed = false;
                HomeCards.tell(this, "This device has no Android screen-sharing prompt for Mnet to open. A work profile or device policy can remove it.");
            }
        });
    }

    @Override
    protected void onActivityResult(int request, int result, Intent data) {
        if (UserCheck.onResult(this, request, result)) return;
        if (request != REQUEST_CAPTURE) return;
        boolean go = confirmed && result == RESULT_OK && data != null;
        if (go) HomeCards.startKept(this, result, data);
        else {
            confirmed = false;
            HomeCards.toast(this, "Always allow is still off");
            return;
        }
        apply();
    }

    private void apply() {
        confirmed = false;
        long until = AlwaysUntil.until(choice, person, System.currentTimeMillis(), day, java.util.TimeZone.getDefault());
        if (until == AlwaysUntil.REFUSED) { HomeCards.tell(this, "That time has already passed."); return; }
        String want = level;
        SharingView v = SharingStore.view();
        boolean raise = SharingView.rank(DeviceActivity.effective(v, kind, id)) < SharingView.rank(want);
        working = true;
        draw();
        SharingStore.run(this, s -> {
            // Always allow is never above what the person or device may do: give that first.
            if (raise) s.setGrant(kind, id, want);
            s.setAlways(kind, id, want, until);
        }, error -> {
            working = false;
            if (isFinishing() || isDestroyed()) return;
            if (error != null) { draw(); HomeCards.tell(this, error); return; }
            HomeCards.toast(this, "Always allow is on");
            finish();
        });
    }
}
