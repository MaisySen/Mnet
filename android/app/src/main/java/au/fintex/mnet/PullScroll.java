package au.fintex.mnet;

import android.content.Context;
import android.view.MotionEvent;
import android.widget.ScrollView;

/**
 * A page that refreshes when it is pulled down from the top, without a
 * support library. A screen reader gets the same as a named action
 * ("Refresh"), and the page offers no other gesture.
 */
final class PullScroll extends ScrollView {
    private Runnable onRefresh;
    private float startY = -1;
    private boolean pulling;

    PullScroll(Context context) {
        super(context);
    }

    void onRefresh(Runnable refresh) {
        onRefresh = refresh;
        // TalkBack lists this in its actions menu for the page.
        setAccessibilityDelegate(new AccessibilityDelegate() {
            @Override
            public void onInitializeAccessibilityNodeInfo(android.view.View host, android.view.accessibility.AccessibilityNodeInfo info) {
                super.onInitializeAccessibilityNodeInfo(host, info);
                if (onRefresh != null) info.addAction(new android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction(R.id.refresh_action, "Refresh"));
            }

            @Override
            public boolean performAccessibilityAction(android.view.View host, int action, android.os.Bundle args) {
                if (action == R.id.refresh_action && onRefresh != null) {
                    onRefresh.run();
                    return true;
                }
                return super.performAccessibilityAction(host, action, args);
            }
        });
    }

    // How far a pull must travel before it counts.
    private int threshold() {
        return AppUi.dp(getContext(), 72);
    }

    @Override
    public boolean onInterceptTouchEvent(MotionEvent e) {
        track(e);
        return super.onInterceptTouchEvent(e);
    }

    @Override
    public boolean onTouchEvent(MotionEvent e) {
        track(e);
        return super.onTouchEvent(e);
    }

    private void track(MotionEvent e) {
        if (onRefresh == null) return;
        switch (e.getActionMasked()) {
            case MotionEvent.ACTION_DOWN:
                startY = getScrollY() == 0 ? e.getY() : -1;
                pulling = false;
                break;
            case MotionEvent.ACTION_MOVE:
                if (startY >= 0 && getScrollY() == 0 && e.getY() - startY > threshold()) pulling = true;
                break;
            case MotionEvent.ACTION_UP:
                if (pulling) onRefresh.run();
                startY = -1;
                pulling = false;
                break;
            case MotionEvent.ACTION_CANCEL:
                startY = -1;
                pulling = false;
                break;
            default:
                break;
        }
    }
}
