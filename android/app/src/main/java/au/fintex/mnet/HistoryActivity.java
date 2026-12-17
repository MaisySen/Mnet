package au.fintex.mnet;

import android.app.Activity;
import android.os.Bundle;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * Who used this phone, newest first, a day at a time: the person (or one of
 * the owner's own devices), whether they viewed or controlled, for how long,
 * whether it was stopped here, and "Opened without asking" for a session
 * nobody here allowed.
 */
public class HistoryActivity extends Activity implements SharingStore.Listener {
    private LinearLayout content;
    private boolean inFront;

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        LinearLayout body = AppUi.screen(this, null);
        LinearLayout bar = AppUi.row(this);
        body.addView(bar, new LinearLayout.LayoutParams(-1, -2));
        android.widget.ImageButton back = AppUi.iconButton(this, R.drawable.ic_back, "Back");
        back.setOnClickListener(v -> finish());
        bar.addView(back);
        TextView title = new TextView(this);
        title.setText("History");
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
    protected void onResume() {
        super.onResume();
        inFront = true;
        SharingStore.listen(this);
        SharingStore.refresh(this, error -> { if (inFront) draw(); });
    }

    @Override
    protected void onPause() {
        inFront = false;
        SharingStore.unlisten(this);
        super.onPause();
    }

    @Override
    public void changed(SharingView view) { if (inFront) draw(); }

    private boolean timeBelow() {
        android.content.res.Configuration config = getResources().getConfiguration();
        return config.fontScale >= 1.3f || config.screenWidthDp / Math.max(1f, config.fontScale) < 300;
    }

    private void draw() {
        content.removeAllViews();
        SharingView v = SharingStore.view();
        TextView lead = AppUi.text(content, "Who used this phone.", 15, AppUi.MUTED, false);
        ((LinearLayout.LayoutParams) lead.getLayoutParams()).topMargin = AppUi.dp(this, 8);
        if (!v.known()) {
            String error = SharingStore.lastError();
            TextView t = AppUi.text(content, error != null ? error : "Checking\u2026", 17, AppUi.INK, true);
            t.setId(R.id.history_state);
            return;
        }
        if (v.history == null) {
            // A new phone's view leaves history out until an older device of the owner has seen it join.
            TextView t = AppUi.text(content, "History shows here once you tap It was me for this phone on one of your other devices, or in Multies.", 16, AppUi.INK, false);
            t.setId(R.id.history_state);
            return;
        }
        if (v.history.isEmpty()) {
            LinearLayout box = AppUi.group(content);
            ((LinearLayout.LayoutParams) box.getLayoutParams()).topMargin = AppUi.dp(this, 16);
            box.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
            box.setPadding(AppUi.dp(this, 16), AppUi.dp(this, 24), AppUi.dp(this, 16), AppUi.dp(this, 24));
            box.addView(AppUi.icon(this, R.drawable.ic_clock, 32, AppUi.MUTED));
            TextView t = AppUi.text(box, "Nobody has used it yet.", 16, AppUi.INK, true);
            t.setId(R.id.history_state);
            t.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
            return;
        }
        String owner = getSharedPreferences("mnet", MODE_PRIVATE).getString(MultiesClient.OWNER_KEY, "").trim();
        long now = System.currentTimeMillis();
        java.util.TimeZone tz = java.util.TimeZone.getDefault();
        boolean h24 = android.text.format.DateFormat.is24HourFormat(this);
        String day = null;
        LinearLayout group = null;
        for (SharingView.Session s : v.history) {
            String d = AlwaysUntil.dayText(now, s.started, tz);
            if (!d.equals(day)) {
                day = d;
                AppUi.section(content, Character.toUpperCase(d.charAt(0)) + d.substring(1));
                group = AppUi.group(content);
            }
            String who = SharingView.who(s, owner);
            String line = SharingView.historyLine(s);
            AppUi.Row r = AppUi.listRow(group, R.drawable.ic_people, who, line, false);
            if (r.iconBox instanceof android.view.ViewGroup) {
                android.view.ViewGroup box = (android.view.ViewGroup) r.iconBox;
                box.removeAllViews();
                box.setBackground(null);
                box.addView(AppUi.avatar(this, who, who, 40), new android.widget.FrameLayout.LayoutParams(-1, -1));
            }
            r.sub.setSingleLine(false);
            TextView at = new TextView(this);
            at.setText(AlwaysUntil.clock(s.started, tz, h24));
            at.setTextSize(14);
            at.setTextColor(AppUi.MUTED);
            // Beside the words where there is room; under them with large text, so the words keep their width.
            if (timeBelow()) ((LinearLayout) r.title.getParent()).addView(at, new LinearLayout.LayoutParams(-1, -2));
            else r.end.addView(at);
            StringBuilder said = new StringBuilder(who).append(", ").append(line).append(", ").append(at.getText());
            if (s.unattended) {
                LinearLayout flag = AppUi.row(this);
                flag.addView(AppUi.icon(this, R.drawable.ic_lock, 14, AppUi.WARNING));
                TextView words = new TextView(this);
                words.setText(SharingView.OPENED_WITHOUT_ASKING);
                words.setTextSize(13);
                words.setTextColor(AppUi.WARNING);
                LinearLayout.LayoutParams wl = new LinearLayout.LayoutParams(-2, -2);
                wl.setMarginStart(AppUi.dp(this, 4));
                flag.addView(words, wl);
                ((LinearLayout) r.title.getParent()).addView(flag, new LinearLayout.LayoutParams(-1, -2));
                said.append(", ").append(SharingView.OPENED_WITHOUT_ASKING);
            }
            r.view.setContentDescription(said);
            r.view.setFocusable(true);
            r.view.setTag("history-" + s.id);
        }
        AppUi.gap(content, 16);
    }
}
