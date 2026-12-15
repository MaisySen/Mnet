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
    // scroll: the page's scrolling container, a plain ScrollView or one that
    // also refreshes when pulled down (PullToRefresh).
    static LinearLayout screen(Activity a, LinearLayout footer, ScrollView scroll) {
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
        ContentInsets.install(shell);
        a.setContentView(shell);
        android.widget.ImageView brand = new android.widget.ImageView(a);
        brand.setImageResource(R.drawable.multies_mark);
        brand.setContentDescription("Multies");
        LinearLayout.LayoutParams brandSize = new LinearLayout.LayoutParams(dp(a,40),dp(a,40));
        brandSize.bottomMargin = dp(a,16);
        body.addView(brand,brandSize);
        return body;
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
