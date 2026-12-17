package au.fintex.mnet;

import android.app.Activity;
import android.content.Context;
import android.content.res.ColorStateList;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

/** Shared native screen furniture. No session, transport or permission decisions. */
final class AppUi {
    // The Multies palette (brand/multies/tokens.json). Light values first; a
    // screen made while the system is in dark mode switches them (theme).
    static int INK = Color.rgb(29, 29, 31);
    static int MUTED = Color.rgb(95, 95, 100);
    static int ACCENT = Color.rgb(0, 102, 204);
    // Accent as text: the dark palette uses a lighter blue for words than for fills.
    static int ACCENT_TEXT = Color.rgb(0, 102, 204);
    static int ACCENT_PRESSED = Color.rgb(0, 88, 176);
    static int CANVAS = Color.rgb(242, 242, 247);
    static int SURFACE = Color.WHITE;
    static int LINE = Color.argb(23, 0, 0, 0);
    static int FILL = Color.rgb(232, 232, 237);
    static int FILL_PRESSED = Color.rgb(235, 235, 239);
    static int FIELD_BORDER = Color.argb(41, 0, 0, 0);
    static int SUCCESS = Color.rgb(23, 105, 44);
    static int WARNING = Color.rgb(138, 75, 0);
    static int DANGER = Color.rgb(176, 0, 23);
    // The prototype's extra roles (prototype/style.css, from the same tokens).
    static int SUCCESS_DOT = Color.rgb(36, 138, 61);
    static int SUCCESS_SOFT = Color.argb(31, 36, 138, 61);
    static int ACCENT_SOFT = Color.argb(26, 0, 102, 204);
    static int WARNING_SOFT = Color.argb(41, 255, 159, 10);
    static int DANGER_SOFT = Color.argb(26, 215, 0, 21);
    static int LABEL3 = Color.rgb(96, 96, 101);
    static int ON_DANGER = Color.WHITE;
    static boolean dark;
    private AppUi() {}

    // Follows the system setting each time a screen is made.
    static void theme(Context c) {
        dark = (c.getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES;
        if (dark) {
            INK = Color.rgb(245, 245, 247);
            MUTED = Color.rgb(174, 174, 178);
            ACCENT = Color.rgb(0, 113, 227);
            ACCENT_TEXT = Color.rgb(94, 164, 255);
            ACCENT_PRESSED = Color.rgb(0, 96, 196);
            CANVAS = Color.rgb(12, 12, 13);
            SURFACE = Color.rgb(22, 22, 24);
            LINE = Color.argb(23, 255, 255, 255);
            FILL = Color.rgb(44, 44, 47);
            FILL_PRESSED = Color.rgb(42, 42, 45);
            FIELD_BORDER = Color.argb(41, 255, 255, 255);
            SUCCESS = Color.rgb(48, 209, 88);
            WARNING = Color.rgb(255, 179, 64);
            DANGER = Color.rgb(255, 122, 114);
            SUCCESS_DOT = Color.rgb(48, 209, 88);
            SUCCESS_SOFT = Color.argb(36, 48, 209, 88);
            ACCENT_SOFT = Color.argb(41, 10, 132, 255);
            WARNING_SOFT = Color.argb(36, 255, 179, 64);
            DANGER_SOFT = Color.argb(36, 255, 105, 97);
            LABEL3 = Color.rgb(154, 154, 159);
            ON_DANGER = Color.rgb(29, 29, 31);
        } else {
            INK = Color.rgb(29, 29, 31);
            MUTED = Color.rgb(95, 95, 100);
            ACCENT = Color.rgb(0, 102, 204);
            ACCENT_TEXT = Color.rgb(0, 102, 204);
            ACCENT_PRESSED = Color.rgb(0, 88, 176);
            CANVAS = Color.rgb(242, 242, 247);
            SURFACE = Color.WHITE;
            LINE = Color.argb(23, 0, 0, 0);
            FILL = Color.rgb(232, 232, 237);
            FILL_PRESSED = Color.rgb(235, 235, 239);
            FIELD_BORDER = Color.argb(41, 0, 0, 0);
            SUCCESS = Color.rgb(23, 105, 44);
            WARNING = Color.rgb(138, 75, 0);
            DANGER = Color.rgb(176, 0, 23);
            SUCCESS_DOT = Color.rgb(36, 138, 61);
            SUCCESS_SOFT = Color.argb(31, 36, 138, 61);
            ACCENT_SOFT = Color.argb(26, 0, 102, 204);
            WARNING_SOFT = Color.argb(41, 255, 159, 10);
            DANGER_SOFT = Color.argb(26, 215, 0, 21);
            LABEL3 = Color.rgb(96, 96, 101);
            ON_DANGER = Color.WHITE;
        }
    }

    static int dp(Context c, int n) { return Math.round(n * c.getResources().getDisplayMetrics().density); }
    static LinearLayout column(Context c) {
        LinearLayout v = new LinearLayout(c);
        v.setOrientation(LinearLayout.VERTICAL);
        return v;
    }
    static LinearLayout row(Context c) {
        LinearLayout v = new LinearLayout(c);
        v.setOrientation(LinearLayout.HORIZONTAL);
        v.setGravity(android.view.Gravity.CENTER_VERTICAL);
        v.setBaselineAligned(false);
        return v;
    }
    static LinearLayout screen(Activity a) { return screen(a, null); }
    static LinearLayout screen(Activity a, LinearLayout footer) { return screen(a, footer, new ScrollView(a)); }
    static LinearLayout screen(Activity a, LinearLayout footer, ScrollView scroll) { return screen(a, footer, scroll, false); }
    // scroll: the page's scrolling container, a plain ScrollView or one that
    // also refreshes when pulled down (PullToRefresh).
    static LinearLayout screen(Activity a, LinearLayout footer, ScrollView scroll, boolean brand) {
        theme(a);
        LinearLayout shell = column(a);
        shell.setBackgroundColor(CANVAS);
        // The palette above is the app's own light and dark treatment.
        // Do not let Android algorithmically recolor the exact brand assets.
        if (android.os.Build.VERSION.SDK_INT >= 29) shell.setForceDarkAllowed(false);
        shell.setFocusableInTouchMode(true);
        shell.requestFocus();
        scroll.setFillViewport(true);
        scroll.setClipToPadding(false);
        LinearLayout body = column(a);
        int pad = dp(a, 20);
        body.setPadding(pad, pad, pad, pad);
        scroll.addView(body, new ScrollView.LayoutParams(-1, -2));
        shell.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        if (footer != null) {
            footer.setPadding(pad, 0, pad, dp(a, 12));
            shell.addView(footer, new LinearLayout.LayoutParams(-1, -2));
        }
        ContentInsets.install(shell, a.getWindow(), !dark);
        a.setContentView(shell);
        if (brand) {
            android.widget.ImageView mark = mark(a, 40);
            ((LinearLayout.LayoutParams) mark.getLayoutParams()).bottomMargin = dp(a, 16);
            body.addView(mark);
        }
        return body;
    }

    // The Multies mark on its own, with room for the spark above the M.
    static android.widget.ImageView mark(Context c, int sizeDp) {
        android.widget.ImageView mark = new android.widget.ImageView(c);
        mark.setImageResource(R.drawable.multies_mark);
        mark.setScaleType(android.widget.ImageView.ScaleType.FIT_CENTER);
        mark.setAdjustViewBounds(false);
        mark.setContentDescription("Multies");
        mark.setLayoutParams(new LinearLayout.LayoutParams(dp(c, sizeDp), dp(c, sizeDp)));
        return mark;
    }

    // The Mnet mark (brand/mnet/Mnet-Portal-Mark.svg, white in dark mode), decorative.
    static android.widget.ImageView tile(Context c, int sizeDp) {
        android.widget.ImageView t = new android.widget.ImageView(c);
        t.setImageResource(R.drawable.mnet_mark);
        t.setScaleType(android.widget.ImageView.ScaleType.FIT_CENTER);
        t.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        t.setLayoutParams(new LinearLayout.LayoutParams(dp(c, sizeDp), dp(c, sizeDp)));
        return t;
    }

    // ---- The prototype's building blocks ----------------------------------

    // A 24px stroke icon from the prototype, tinted. Decorative unless labelled.
    static android.widget.ImageView icon(Context c, int res, int sizeDp, int color) {
        android.widget.ImageView v = new android.widget.ImageView(c);
        v.setImageResource(res);
        v.setImageTintList(ColorStateList.valueOf(color));
        v.setScaleType(android.widget.ImageView.ScaleType.FIT_CENTER);
        v.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        v.setLayoutParams(new LinearLayout.LayoutParams(dp(c, sizeDp), dp(c, sizeDp)));
        return v;
    }

    // A round 48dp button that is only an icon, with words for TalkBack.
    static android.widget.ImageButton iconButton(Context c, int res, String label) {
        android.widget.ImageButton b = new android.widget.ImageButton(c);
        b.setImageResource(res);
        b.setImageTintList(ColorStateList.valueOf(INK));
        b.setContentDescription(label);
        b.setScaleType(android.widget.ImageView.ScaleType.CENTER);
        android.graphics.drawable.StateListDrawable bg = new android.graphics.drawable.StateListDrawable();
        GradientDrawable pressed = new GradientDrawable(); pressed.setShape(GradientDrawable.OVAL); pressed.setColor(FILL);
        GradientDrawable focused = new GradientDrawable(); focused.setShape(GradientDrawable.OVAL); focused.setColor(Color.TRANSPARENT); focused.setStroke(dp(c, 2), ACCENT);
        bg.addState(new int[]{android.R.attr.state_pressed}, pressed);
        bg.addState(new int[]{android.R.attr.state_focused}, focused);
        bg.addState(new int[]{}, new android.graphics.drawable.ColorDrawable(Color.TRANSPARENT));
        b.setBackground(bg);
        b.setMinimumWidth(dp(c, 48)); b.setMinimumHeight(dp(c, 48));
        b.setLayoutParams(new LinearLayout.LayoutParams(dp(c, 48), dp(c, 48)));
        return b;
    }

    // A small heading above a group: "My devices", "Team".
    static TextView section(LinearLayout parent, String text) {
        TextView v = text(parent, text, 13, MUTED, true);
        LinearLayout.LayoutParams lp = (LinearLayout.LayoutParams) v.getLayoutParams();
        lp.setMargins(dp(parent.getContext(), 4), dp(parent.getContext(), 22), dp(parent.getContext(), 4), dp(parent.getContext(), 8));
        if (android.os.Build.VERSION.SDK_INT >= 28) v.setAccessibilityHeading(true);
        return v;
    }

    // A white rounded group with no padding of its own: rows sit edge to edge.
    static LinearLayout group(LinearLayout parent) {
        LinearLayout v = column(parent.getContext());
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(SURFACE);
        bg.setCornerRadius(dp(v.getContext(), 18));
        if (dark) bg.setStroke(Math.max(1, dp(v.getContext(), 1) / 2), Color.argb(10, 255, 255, 255));
        v.setBackground(bg);
        v.setClipToOutline(true);
        v.setElevation(dark ? 0 : dp(v.getContext(), 1));
        parent.addView(v, new LinearLayout.LayoutParams(-1, -2));
        return v;
    }

    // Tag of a group's heading row: the rows under it start without a line.
    static final String HEAD = "person";

    // The prototype's switch: a round thumb in a pill, accent when on. The
    // platform's own tints are cleared so the drawn colours show as they are.
    static void styleSwitch(android.widget.Switch s) {
        Context c = s.getContext();
        // A 27dp knob, 2dp inside a 31dp pill on every side.
        GradientDrawable knob = new GradientDrawable();
        knob.setShape(GradientDrawable.OVAL);
        knob.setColor(Color.WHITE);
        knob.setStroke(Math.max(1, dp(c, 1) / 2), Color.argb(dark ? 0 : 38, 0, 0, 0));
        knob.setSize(dp(c, 27), dp(c, 27));
        s.setThumbDrawable(new android.graphics.drawable.InsetDrawable(knob, 0, dp(c, 2), 0, dp(c, 2)));
        android.graphics.drawable.StateListDrawable track = new android.graphics.drawable.StateListDrawable();
        track.addState(new int[]{-android.R.attr.state_enabled}, pill(c, dark ? Color.rgb(44, 44, 46) : Color.rgb(233, 233, 234), true));
        track.addState(new int[]{android.R.attr.state_checked}, pill(c, ACCENT, false));
        track.addState(new int[]{}, pill(c, dark ? Color.rgb(57, 57, 61) : Color.rgb(233, 233, 234), false));
        s.setThumbTintList(null);
        s.setTrackTintList(null);
        s.setTrackDrawable(track);
        s.setSwitchMinWidth(dp(c, 51));
        s.setShowText(false);
    }
    private static android.graphics.drawable.Drawable pill(Context c, int fill, boolean faded) {
        GradientDrawable g = new GradientDrawable();
        g.setColor(fill);
        g.setCornerRadius(dp(c, 16));
        g.setSize(dp(c, 51), dp(c, 31));
        if (faded) g.setAlpha(140);
        // The track's side padding keeps the knob 2dp from its ends.
        android.graphics.drawable.LayerDrawable l = new android.graphics.drawable.LayerDrawable(new android.graphics.drawable.Drawable[]{g});
        l.setPadding(dp(c, 2), 0, dp(c, 2), 0);
        return l;
    }

    // Pieces of a list row, for the page that fills them in.
    static final class Row {
        LinearLayout view;
        android.widget.ImageView icon;
        View iconBox;
        TextView title, sub;
        View dot;
        LinearLayout end;
    }

    // One row of a group: an icon in a soft square, a title and a line under
    // it, and optionally a chevron. At least 64dp tall, like the prototype.
    static Row listRow(LinearLayout group, int iconRes, String title, String sub, boolean chevron) {
        Context c = group.getContext();
        Row r = new Row();
        // A line between rows, not under a group's heading (a person's name).
        View last = group.getChildCount() > 0 ? group.getChildAt(group.getChildCount() - 1) : null;
        if (last != null && !HEAD.equals(last.getTag())) {
            View sep = new View(c);
            sep.setBackgroundColor(LINE);
            sep.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            LinearLayout.LayoutParams sl = new LinearLayout.LayoutParams(-1, Math.max(1, dp(c, 1) / 2));
            sl.setMarginStart(dp(c, iconRes != 0 ? 70 : 16));
            group.addView(sep, sl);
        }
        LinearLayout row = row(c);
        row.setMinimumHeight(dp(c, 64));
        row.setPadding(dp(c, 16), dp(c, 10), dp(c, 14), dp(c, 10));
        r.view = row;
        if (iconRes != 0) {
            FrameLayoutBox box = new FrameLayoutBox(c);
            GradientDrawable g = new GradientDrawable(); g.setColor(FILL); g.setCornerRadius(dp(c, 12));
            box.setBackground(g);
            r.icon = icon(c, iconRes, 22, INK);
            android.widget.FrameLayout.LayoutParams il = new android.widget.FrameLayout.LayoutParams(dp(c, 22), dp(c, 22), android.view.Gravity.CENTER);
            box.addView(r.icon, il);
            box.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            LinearLayout.LayoutParams bl = new LinearLayout.LayoutParams(dp(c, 40), dp(c, 40));
            bl.setMarginEnd(dp(c, 14));
            row.addView(box, bl);
            r.iconBox = box;
        }
        LinearLayout words = column(c);
        row.addView(words, new LinearLayout.LayoutParams(0, -2, 1));
        r.title = text(words, title, 16, INK, true);
        LinearLayout subLine = row(c);
        words.addView(subLine, new LinearLayout.LayoutParams(-1, -2));
        r.dot = dot(c, SUCCESS_DOT);
        LinearLayout.LayoutParams dl = new LinearLayout.LayoutParams(dp(c, 8), dp(c, 8));
        dl.setMarginEnd(dp(c, 6));
        subLine.addView(r.dot, dl);
        r.dot.setVisibility(View.GONE);
        r.sub = new TextView(c);
        r.sub.setTextSize(14); r.sub.setTextColor(MUTED); r.sub.setText(sub == null ? "" : sub);
        subLine.addView(r.sub, new LinearLayout.LayoutParams(0, -2, 1));
        if (sub == null || sub.isEmpty()) subLine.setVisibility(View.GONE);
        r.end = row(c);
        row.addView(r.end, new LinearLayout.LayoutParams(-2, -2));
        if (chevron) {
            android.widget.ImageView ch = icon(c, R.drawable.ic_chevron_right, 20, LABEL3);
            ch.setAlpha(0.7f);
            LinearLayout.LayoutParams cl = (LinearLayout.LayoutParams) ch.getLayoutParams();
            cl.setMarginStart(dp(c, 8));
            r.end.addView(ch);
        }
        group.addView(row, new LinearLayout.LayoutParams(-1, -2));
        return r;
    }

    // A FrameLayout that is only a box for an icon.
    static final class FrameLayoutBox extends android.widget.FrameLayout {
        FrameLayoutBox(Context c) { super(c); }
    }

    static void clickable(View v, Runnable action) {
        v.setClickable(true);
        v.setFocusable(true);
        android.graphics.drawable.StateListDrawable bg = new android.graphics.drawable.StateListDrawable();
        bg.addState(new int[]{android.R.attr.state_pressed}, new android.graphics.drawable.ColorDrawable(HOVER()));
        bg.addState(new int[]{android.R.attr.state_focused}, new android.graphics.drawable.ColorDrawable(HOVER()));
        bg.addState(new int[]{}, new android.graphics.drawable.ColorDrawable(Color.TRANSPARENT));
        v.setBackground(bg);
        v.setOnClickListener(x -> action.run());
    }

    static int HOVER() { return dark ? Color.rgb(42, 42, 45) : Color.rgb(235, 235, 239); }

    // A person's colour, the same for the same person every time.
    private static final int[] PEOPLE = {Color.rgb(91, 127, 166), Color.rgb(79, 138, 139), Color.rgb(125, 107, 158),
            Color.rgb(94, 140, 97), Color.rgb(163, 130, 74), Color.rgb(166, 94, 94)};
    static int personColour(String key) {
        int h = key == null ? 0 : key.hashCode();
        return PEOPLE[Math.floorMod(h, PEOPLE.length)];
    }

    // The prototype's named person colours.
    static int namedColour(String name) {
        switch (name) {
            case "blue": return PEOPLE[0];
            case "teal": return PEOPLE[1];
            case "purple": return PEOPLE[2];
            case "green": return PEOPLE[3];
            case "amber": return PEOPLE[4];
            default: return PEOPLE[5];
        }
    }

    // A person's initial in a coloured circle. Decorative: the name is beside it.
    static TextView avatar(Context c, String name, String key, int sizeDp) {
        TextView v = new TextView(c);
        String n = name == null ? "" : name.trim();
        v.setText(n.isEmpty() ? "?" : n.substring(0, n.offsetByCodePoints(0, 1)).toUpperCase(java.util.Locale.ROOT));
        v.setTextColor(Color.WHITE);
        v.setTextSize(TypedValueSp(sizeDp));
        v.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        v.setGravity(android.view.Gravity.CENTER);
        GradientDrawable g = new GradientDrawable(); g.setShape(GradientDrawable.OVAL);
        g.setColor(key != null && key.startsWith("colour:") ? namedColour(key.substring(7)) : personColour(key));
        v.setBackground(g);
        v.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        v.setLayoutParams(new LinearLayout.LayoutParams(dp(c, sizeDp), dp(c, sizeDp)));
        // The letter keeps its size inside the circle at any text size.
        v.setIncludeFontPadding(false);
        return v;
    }
    private static float TypedValueSp(int sizeDp) { return Math.max(11f, sizeDp * 0.4f); }

    static final int TONE_NEUTRAL = 0, TONE_ACCENT = 1, TONE_WARN = 2, TONE_OK = 3;

    // A state page's picture: an icon in a soft circle (prototype .badge).
    static android.widget.FrameLayout badge(Context c, int iconRes, int tone) {
        android.widget.FrameLayout f = new android.widget.FrameLayout(c);
        GradientDrawable g = new GradientDrawable(); g.setShape(GradientDrawable.OVAL);
        int fg;
        switch (tone) {
            case TONE_ACCENT: g.setColor(ACCENT_SOFT); fg = ACCENT_TEXT; break;
            case TONE_WARN: g.setColor(WARNING_SOFT); fg = WARNING; break;
            case TONE_OK: g.setColor(SUCCESS_SOFT); fg = SUCCESS; break;
            default: g.setColor(FILL); fg = MUTED; break;
        }
        f.setBackground(g);
        android.widget.ImageView i = icon(c, iconRes, 34, fg);
        f.addView(i, new android.widget.FrameLayout.LayoutParams(dp(c, 34), dp(c, 34), android.view.Gravity.CENTER));
        f.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(dp(c, 76), dp(c, 76));
        lp.gravity = android.view.Gravity.CENTER_HORIZONTAL;
        lp.bottomMargin = dp(c, 22);
        f.setLayoutParams(lp);
        return f;
    }

    static void setBadge(android.widget.FrameLayout badge, int iconRes, int tone) {
        android.widget.ImageView i = (android.widget.ImageView) badge.getChildAt(0);
        i.setImageResource(iconRes);
        int fg, bgc;
        switch (tone) {
            case TONE_ACCENT: bgc = ACCENT_SOFT; fg = ACCENT_TEXT; break;
            case TONE_WARN: bgc = WARNING_SOFT; fg = WARNING; break;
            case TONE_OK: bgc = SUCCESS_SOFT; fg = SUCCESS; break;
            default: bgc = FILL; fg = MUTED; break;
        }
        ((GradientDrawable) badge.getBackground()).setColor(bgc);
        i.setImageTintList(ColorStateList.valueOf(fg));
    }

    static final int PRIMARY = 0, SECONDARY = 1, TONAL = 2, DANGER_BUTTON = 3;

    // The prototype's four button kinds.
    static Button button(LinearLayout parent, String label, int kind) {
        Button b = button(parent, label, kind == PRIMARY);
        style(b, kind);
        return b;
    }

    static void style(Button b, int kind) {
        Context c = b.getContext();
        int fill, text, pressedFill;
        switch (kind) {
            case PRIMARY: fill = ACCENT; text = Color.WHITE; pressedFill = ACCENT_PRESSED; break;
            case TONAL: fill = ACCENT_SOFT; text = ACCENT_TEXT; pressedFill = dark ? Color.argb(61, 10, 132, 255) : Color.argb(41, 0, 102, 204); break;
            case DANGER_BUTTON: fill = DANGER; text = ON_DANGER; pressedFill = dark ? Color.rgb(255, 150, 140) : Color.rgb(150, 0, 20); break;
            default: fill = FILL; text = INK; pressedFill = FILL_PRESSED; break;
        }
        b.setTextColor(new ColorStateList(new int[][]{new int[]{-android.R.attr.state_enabled}, new int[]{}}, new int[]{MUTED, text}));
        android.graphics.drawable.StateListDrawable bg = new android.graphics.drawable.StateListDrawable();
        bg.addState(new int[]{-android.R.attr.state_enabled}, controlShape(c, kind == TONAL ? ACCENT_SOFT : FILL));
        bg.addState(new int[]{android.R.attr.state_pressed}, controlShape(c, pressedFill));
        GradientDrawable focused = controlShape(c, fill);
        focused.setStroke(dp(c, 2), kind == PRIMARY ? INK : ACCENT);
        bg.addState(new int[]{android.R.attr.state_focused}, focused);
        bg.addState(new int[]{}, controlShape(c, fill));
        b.setBackground(bg);
        if (b.getCompoundDrawablesRelative()[0] != null) b.getCompoundDrawablesRelative()[0].setTint(text);
    }

    // An icon before a button's words, the pair centred, as in the prototype.
    static void leadIcon(Button b, int res) {
        android.graphics.drawable.Drawable d = b.getContext().getDrawable(res).mutate();
        int size = dp(b.getContext(), 22);
        d.setBounds(0, 0, size, size);
        d.setTint(b.getCurrentTextColor());
        b.setCompoundDrawablesRelative(d, null, null, null);
        b.setCompoundDrawablePadding(dp(b.getContext(), 10));
        b.addOnLayoutChangeListener((v, l, t, r, bt, ol, ot, or, ob) -> {
            Button btn = (Button) v;
            float words = btn.getPaint().measureText(btn.getText().toString());
            int content = (int) Math.ceil(words) + size + btn.getCompoundDrawablePadding();
            // Equal padding on both sides leaves exactly the icon, the gap and the words between them.
            final int pad = Math.max(dp(btn.getContext(), 16), (btn.getWidth() - content) / 2 - 1);
            if (btn.getPaddingStart() != pad) btn.post(() -> btn.setPaddingRelative(pad, btn.getPaddingTop(), pad, btn.getPaddingBottom()));
        });
    }

    // A dialog shown as a sheet at the foot of the screen, in the app's colours,
    // with its two answers side by side (prototype .sheet). Call after show().
    static void sheetDialog(android.app.AlertDialog d, int positiveKind) {
        android.view.Window w = d.getWindow();
        if (w == null) return;
        Context c = d.getContext();
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(SURFACE);
        float rr = dp(c, 22);
        bg.setCornerRadii(new float[]{rr, rr, rr, rr, 0, 0, 0, 0});
        w.setBackgroundDrawable(bg);
        w.setGravity(android.view.Gravity.BOTTOM);
        w.setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        answers(d, positiveKind);
    }

    // The two answers of a dialog as the prototype draws them: equal halves,
    // the second one filled.
    static void answers(android.app.AlertDialog d, int positiveKind) {
        Button yes = d.getButton(android.app.AlertDialog.BUTTON_POSITIVE), no = d.getButton(android.app.AlertDialog.BUTTON_NEGATIVE);
        if (yes == null) return;
        Context c = d.getContext();
        for (Button b : new Button[]{no, yes}) {
            if (b == null || b.getVisibility() != View.VISIBLE) continue;
            b.setAllCaps(false);
            b.setTextSize(16);
            b.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
            b.setMinHeight(dp(c, 52)); b.setMinimumHeight(dp(c, 52));
            style(b, b == yes ? positiveKind : SECONDARY);
            ViewGroup.LayoutParams lp = b.getLayoutParams();
            if (lp instanceof LinearLayout.LayoutParams) {
                LinearLayout.LayoutParams l = (LinearLayout.LayoutParams) lp;
                l.width = 0; l.weight = 1;
                l.setMargins(dp(c, 6), dp(c, 8), dp(c, 6), dp(c, 8));
                b.setLayoutParams(l);
            }
        }
        ViewGroup bar = (ViewGroup) yes.getParent();
        if (bar != null) {
            bar.setPadding(dp(c, 10), 0, dp(c, 10), dp(c, 12));
            for (int i = 0; i < bar.getChildCount(); i++) {
                View child = bar.getChildAt(i);
                if (!(child instanceof Button)) child.setVisibility(View.GONE);
            }
            // Android lays the answers out in a scrolling panel. Under a long
            // message it made that panel shorter than the answers, which were
            // cut off at the top. The panel keeps their full height.
            if (bar.getParent() instanceof View) {
                bar.measure(View.MeasureSpec.makeMeasureSpec(c.getResources().getDisplayMetrics().widthPixels, View.MeasureSpec.AT_MOST),
                        View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED));
                View panel = (View) bar.getParent();
                panel.setMinimumHeight(bar.getMeasuredHeight() + panel.getPaddingTop() + panel.getPaddingBottom());
            }
        }
    }
    static TextView text(LinearLayout parent, String text, int sp, int color, boolean bold) {
        TextView v = new TextView(parent.getContext());
        v.setText(text); v.setTextSize(sp); v.setTextColor(color);
        v.setFontFeatureSettings("kern");
        if (bold) v.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        v.setLineSpacing(dp(v.getContext(), 3), 1f);
        parent.addView(v, new LinearLayout.LayoutParams(-1, -2));
        return v;
    }
    // A heading a screen reader can jump between.
    static TextView heading(LinearLayout parent, String text, int sp) {
        TextView v = text(parent, text, sp, INK, true);
        if (android.os.Build.VERSION.SDK_INT >= 28) v.setAccessibilityHeading(true);
        return v;
    }
    static void gap(LinearLayout parent, int dp) {
        View v = new View(parent.getContext());
        v.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        parent.addView(v, new LinearLayout.LayoutParams(1, dp(parent.getContext(), dp)));
    }
    static GradientDrawable shape(Context c, int fill, int border) {
        GradientDrawable g = new GradientDrawable(); g.setColor(fill); g.setCornerRadius(dp(c, 18));
        if (border != 0) g.setStroke(dp(c, 1), border);
        return g;
    }
    static LinearLayout card(LinearLayout parent) {
        LinearLayout v = column(parent.getContext());
        int p = dp(v.getContext(), 16); v.setPadding(p,p,p,p);
        v.setBackground(shape(v.getContext(), SURFACE, dark ? LINE : 0));
        v.setElevation(dark ? 0 : dp(v.getContext(), 2));
        parent.addView(v, new LinearLayout.LayoutParams(-1, -2));
        return v;
    }
    // A round status light: green connected, amber on its way, grey otherwise.
    static View dot(Context c, int color) {
        View v = new View(c);
        GradientDrawable g = new GradientDrawable();
        g.setShape(GradientDrawable.OVAL);
        g.setColor(color);
        v.setBackground(g);
        v.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        return v;
    }
    static void dotColor(View dot, int color) {
        ((GradientDrawable) dot.getBackground()).setColor(color);
    }
    static int offlineGrey() { return dark ? Color.rgb(99, 99, 102) : Color.rgb(174, 174, 178); }
    private static GradientDrawable controlShape(Context c, int fill) {
        GradientDrawable g = shape(c, fill, 0);
        g.setCornerRadius(dp(c, 12));
        return g;
    }
    static void input(android.widget.EditText e) {
        Context c = e.getContext();
        e.setTextSize(16); e.setTextColor(INK); e.setHintTextColor(MUTED);
        e.setMinimumHeight(dp(c, 48));
        e.setPadding(dp(c,12),dp(c,12),dp(c,12),dp(c,12));
        e.setBackgroundTintList(null);
        android.graphics.drawable.StateListDrawable bg = new android.graphics.drawable.StateListDrawable();
        GradientDrawable focused = controlShape(c, SURFACE);
        focused.setStroke(dp(c,1), ACCENT);
        GradientDrawable normal = controlShape(c, SURFACE);
        normal.setStroke(dp(c,1), FIELD_BORDER);
        bg.addState(new int[]{android.R.attr.state_focused}, focused);
        bg.addState(new int[]{}, normal);
        e.setBackground(bg);
    }
    static Button button(LinearLayout parent, String label, boolean primary) {
        Button b = new Button(parent.getContext()); b.setText(label); b.setAllCaps(false);
        b.setTextSize(16); b.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        b.setTextColor(new ColorStateList(new int[][]{new int[]{-android.R.attr.state_enabled},new int[]{}},
                new int[]{MUTED,primary ? Color.WHITE : INK}));
        b.setBackgroundTintList(null);
        android.graphics.drawable.StateListDrawable bg = new android.graphics.drawable.StateListDrawable();
        bg.addState(new int[]{-android.R.attr.state_enabled}, controlShape(b.getContext(), FILL));
        bg.addState(new int[]{android.R.attr.state_pressed}, controlShape(b.getContext(), primary ? ACCENT_PRESSED : FILL_PRESSED));
        GradientDrawable focused = controlShape(b.getContext(), primary ? ACCENT_PRESSED : FILL);
        focused.setStroke(dp(b.getContext(),2),primary ? INK : ACCENT);
        bg.addState(new int[]{android.R.attr.state_focused}, focused);
        bg.addState(new int[]{}, controlShape(b.getContext(), primary ? ACCENT : FILL));
        b.setBackground(bg); b.setMinimumHeight(dp(b.getContext(),52));
        b.setPadding(dp(b.getContext(),16),dp(b.getContext(),12),dp(b.getContext(),16),dp(b.getContext(),12));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(-1, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.topMargin=dp(b.getContext(),10); parent.addView(b,lp);
        return b;
    }
    // A quiet action that reads as a link: accent words, no fill, still 48dp tall.
    static Button link(LinearLayout parent, String label) {
        Button b = new Button(parent.getContext()); b.setText(label); b.setAllCaps(false);
        b.setTextSize(15); b.setTextColor(ACCENT_TEXT);
        b.setBackgroundTintList(null);
        android.graphics.drawable.StateListDrawable bg = new android.graphics.drawable.StateListDrawable();
        bg.addState(new int[]{android.R.attr.state_pressed}, controlShape(b.getContext(), FILL));
        GradientDrawable focused = controlShape(b.getContext(), Color.TRANSPARENT);
        focused.setStroke(dp(b.getContext(),2), ACCENT);
        bg.addState(new int[]{android.R.attr.state_focused}, focused);
        bg.addState(new int[]{}, new android.graphics.drawable.ColorDrawable(Color.TRANSPARENT));
        b.setBackground(bg);
        b.setMinimumHeight(dp(b.getContext(), 48)); b.setMinHeight(dp(b.getContext(), 48));
        b.setPadding(dp(b.getContext(),12),dp(b.getContext(),8),dp(b.getContext(),12),dp(b.getContext(),8));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(-1, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.topMargin=dp(b.getContext(),4); parent.addView(b,lp);
        return b;
    }
    // A thin separator between rows.
    static void line(LinearLayout parent) {
        View line = new View(parent.getContext());
        line.setBackgroundColor(LINE);
        line.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        parent.addView(line, new LinearLayout.LayoutParams(-1, Math.max(1, dp(parent.getContext(), 1))));
    }
    // A dialog that slides up from the bottom of the screen, in the app's colours.
    static android.app.Dialog sheet(Activity a, LinearLayout content) {
        android.app.Dialog d = new android.app.Dialog(a);
        d.requestWindowFeature(android.view.Window.FEATURE_NO_TITLE);
        int pad = dp(a, 20);
        content.setPadding(pad, pad, pad, pad);
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(SURFACE);
        float r = dp(a, 14);
        bg.setCornerRadii(new float[]{r, r, r, r, 0, 0, 0, 0});
        content.setBackground(bg);
        ScrollView scroll = new ScrollView(a);
        scroll.addView(content, new ScrollView.LayoutParams(-1, -2));
        d.setContentView(scroll);
        android.view.Window w = d.getWindow();
        if (w != null) {
            w.setGravity(android.view.Gravity.BOTTOM);
            w.setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            w.setBackgroundDrawable(new android.graphics.drawable.ColorDrawable(Color.TRANSPARENT));
        }
        return d;
    }
}
