package au.fintex.mnet;

import android.os.Build;
import android.view.View;

/** Preserve app spacing while keeping interactive content clear of bars, cutouts and IME. */
final class ContentInsets {
    private ContentInsets() {}

    static void install(View root) {
        install(root, null, true);
    }

    // darkIcons: the page under the bars is light. Target35+ edge-to-edge
    // removes the old colored status-bar surface, so the icons must be legible
    // on the page itself, in both themes.
    static void install(View root, android.view.Window owner, boolean darkIcons) {
        bars(root, owner, darkIcons);
        final int left = root.getPaddingLeft(), top = root.getPaddingTop();
        final int right = root.getPaddingRight(), bottom = root.getPaddingBottom();
        root.setOnApplyWindowInsetsListener((view, window) -> {
            int l, t, r, b;
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets edges = window.getInsets(
                        android.view.WindowInsets.Type.systemBars()
                        | android.view.WindowInsets.Type.displayCutout()
                        | android.view.WindowInsets.Type.ime());
                l = edges.left; t = edges.top; r = edges.right; b = edges.bottom;
            } else {
                l = window.getSystemWindowInsetLeft();
                t = window.getSystemWindowInsetTop();
                r = window.getSystemWindowInsetRight();
                b = window.getSystemWindowInsetBottom();
            }
            view.setPadding(left + l, top + t, right + r, bottom + b);
            // Leave insets available for framework/child dispatch. Do not accumulate padding.
            return window;
        });
        root.requestApplyInsets();
    }

    // Dark system bar icons on a light page, light ones on a dark page: the
    // old flags (API 23 and 26) and, from API 30, the window's controller,
    // which newer Android reads instead.
    static void bars(View root, android.view.Window window, boolean darkIcons) {
        int flags = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | (Build.VERSION.SDK_INT >= 26 ? View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR : 0);
        root.setSystemUiVisibility(darkIcons ? root.getSystemUiVisibility() | flags : root.getSystemUiVisibility() & ~flags);
        if (Build.VERSION.SDK_INT >= 30 && window != null) {
            // The controller belongs to the decor, which may not exist yet.
            window.getDecorView();
            android.view.WindowInsetsController controller = window.getInsetsController();
            int appearance = android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
                    | android.view.WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
            if (controller != null) controller.setSystemBarsAppearance(darkIcons ? appearance : 0, appearance);
        }
    }
}
