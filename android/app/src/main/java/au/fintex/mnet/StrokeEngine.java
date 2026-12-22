package au.fintex.mnet;

import android.accessibilityservice.AccessibilityService;
import android.accessibilityservice.GestureDescription;
import android.graphics.Path;
import android.os.Build;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.LongSupplier;

/**
 * A viewer's fingers as gestures on this phone, for MnetAccessibilityService.
 *
 * <p>From Android 8 (API 26) a finger is live. Its down goes at once as a short
 * part that stays down; each move goes on from exactly where the finger is
 * (StrokeDescription.continueStroke); its up lifts it. Each part lasts as long
 * as the viewer took, 16 to 50 ms. Android plays one gesture at a time: until
 * it says the last one is done, each finger keeps only its newest point, so a
 * flood of moves costs one waiting point per finger and never a queue. Every
 * gesture carries every finger that is down, a still one held where it is, so
 * two fingers pinch together. Android takes a gesture that goes on from what it
 * holds only if its first moment has a point for exactly the fingers still
 * down (MotionEventInjector.prepareToContinueOldGesture): a finger that joins
 * them starts a millisecond later, as a finger put down beside them. A finger
 * held still sends nothing and stays down (a long press). At most ten fingers;
 * more are ignored.
 *
 * <p>Android 7 (API 24 and 25) cannot go on with a stroke. There each finger's
 * path is kept, and the whole gesture goes when the last finger lifts, as long
 * as it took up to two seconds; a longer one is played faster. One that is
 * playing when control ends is over within two seconds.
 *
 * <p>Android cancels the gesture it plays when someone touches this phone or
 * another gesture comes. The fingers it carried are then forgotten, and what the
 * viewer sends for them is ignored until they go down again. When nothing has
 * been heard about any finger for two seconds, every finger lets go (an up that
 * never came). Word of one finger keeps them all down.
 *
 * <p>Letting go (cancel, and control ending) sends at once, also while Android
 * still plays a gesture, a part for every finger that does not start where the
 * finger is. Android refuses to go on with a stroke from anywhere else and
 * cancels the gesture instead (ACTION_CANCEL): the finger lets go without
 * tapping. A phone that took it anyway would lift the finger a pixel away; it
 * is never left down.
 *
 * <p>Any thread. The dispatcher and the timer are called with this engine's
 * lock held: neither may wait for anything that takes it.
 */
final class StrokeEngine {

    static final int MAX_POINTERS = 10;
    static final long SHORTEST_MS = 16, LONGEST_MS = 50;
    static final long IDLE_MS = 2_000;
    // A finger joining fingers Android holds starts this long into the gesture.
    static final long JOIN_MS = 1;
    // The longest whole gesture on Android 7: one already playing when control ends is soon over.
    static final long WHOLE_MS = 2_000;
    static final long CHECK_MS = 500;
    // Android says how a gesture went once it has played it; this long after that it is not waited for.
    static final long ANSWER_MS = 1_000;
    // Points kept for a finger's whole path on Android 7.
    static final int MAX_POINTS = 256;
    // Whole gestures waiting on Android 7 while one plays.
    static final int MAX_WAITING = 4;
    // The older viewers' whole tap and fixed scroll.
    static final long CLICK_MS = 50, SCROLL_MS = 300;
    static final float SCROLL_PX = 300;

    /** One finger's part of a gesture: a path through its points, from start for duration (ms). */
    static final class Segment {
        final int id;         // the viewer's finger
        final int number;     // this part, never 0
        final int continues;  // the part of the gesture before that this goes on from, or 0 for a new stroke
        final float[] points; // x, y pairs in screen pixels; at least one
        final long start, duration;
        final boolean willContinue; // the finger stays down after it

        Segment(int id, int number, int continues, float[] points, long start, long duration, boolean willContinue) {
            this.id = id;
            this.number = number;
            this.continues = continues;
            this.points = points;
            this.start = start;
            this.duration = duration;
            this.willContinue = willContinue;
        }

        float fromX() { return points[0]; }
        float fromY() { return points[1]; }
        float toX() { return points[points.length - 2]; }
        float toY() { return points[points.length - 1]; }

        @Override public String toString() {
            return "finger " + id + " #" + number + (continues != 0 ? " after #" + continues : "") + " " + Arrays.toString(points)
                    + " " + start + "+" + duration + (willContinue ? " held" : " lifted");
        }
    }

    interface Dispatcher {
        /**
         * Gives Android one gesture made of these parts, one per finger. False
         * when it could not be given; done is then never called. Otherwise done
         * is called once, with whether Android played it to its end.
         */
        boolean dispatch(List<Segment> gesture, Done done);

        /** One of AccessibilityService's GLOBAL_ACTION_ values. */
        boolean globalAction(int action);
    }

    interface Done {
        void done(boolean completed);
    }

    interface Timer {
        void after(long ms, Runnable task);
    }

    private static final class Finger {
        final int id;
        // Live: the last part given to Android, or null before the first, and
        // where it ends (the down point before the first).
        Segment last;
        float x, y;
        // The newest point heard, when it was heard, and when the point the last part ends at was heard.
        float toX, toY;
        long at, sentAt;
        boolean lifting;
        // Live: the same finger down again before this one's lift reached Android. It takes this one's place once the lift has gone.
        Finger next;
        // Android 7: the whole path, x and y, and when the finger went down and up.
        float[] path;
        int points;
        long downAt, upAt;

        Finger(int id, float x, float y, long t, boolean live) {
            this.id = id;
            this.x = this.toX = x;
            this.y = this.toY = y;
            this.at = this.sentAt = this.downAt = t;
            if (!live) {
                path = new float[MAX_POINTS * 2];
                add(x, y);
            }
        }

        // A point of the whole path. A full path keeps every other point, the first and the newest always.
        void add(float px, float py) {
            if (points > 0 && path[points * 2 - 2] == px && path[points * 2 - 1] == py) return;
            if (points == MAX_POINTS) {
                int kept = 0;
                for (int i = 0; i < points; i += 2, kept++) {
                    path[kept * 2] = path[i * 2];
                    path[kept * 2 + 1] = path[i * 2 + 1];
                }
                points = kept;
            }
            path[points * 2] = px;
            path[points * 2 + 1] = py;
            points++;
        }
    }

    private final Dispatcher out;
    private final Timer timer;
    private final LongSupplier clock;
    private final boolean live;
    private final LinkedHashMap<Integer, Finger> fingers = new LinkedHashMap<>();
    private final ArrayDeque<List<Segment>> waiting = new ArrayDeque<>();
    private boolean enabled = true;
    private int parts;
    // The gesture Android plays, by its number: an answer about an older one is ignored.
    private int gesture;
    private boolean playing;
    private long answerBy;
    private long heard;
    private boolean checking;
    private final Runnable checkNow = this::checkNow;

    /** live: Android 8 and later (continueStroke); otherwise whole gestures on up. */
    StrokeEngine(Dispatcher out, Timer timer, LongSupplier clock, boolean live) {
        this.out = out;
        this.timer = timer;
        this.clock = clock;
        this.live = live;
    }

    /** Off: every finger lets go at once and nothing more is sent until it is on again. */
    synchronized void setEnabled(boolean on) {
        enabled = on;
        if (!on) cancelAll();
    }

    synchronized int held() {
        return fingers.size();
    }

    synchronized void down(int id, float x, float y, long t) {
        if (!enabled || !onScreen(x, y)) return;
        float px = Math.round(x), py = Math.round(y);
        Finger f = fingers.get(id);
        if (f == null) {
            if (fingers.size() >= MAX_POINTERS) return;
            fingers.put(id, new Finger(id, px, py, t, live));
            heard = t;
        } else if (!finger(id).lifting) {
            // A second down without an up: the finger is where it says.
            heard(finger(id), px, py, t);
        } else if (live && f.next == null) {
            // Down again (a quick second tap) before the lift reached Android: it goes down once the lift has gone.
            f.next = new Finger(id, px, py, t, true);
            heard = t;
        }
        send();
    }

    // The finger an event for this id is about: the one down again, if there is one.
    private Finger finger(int id) {
        Finger f = fingers.get(id);
        return f != null && f.next != null ? f.next : f;
    }

    synchronized void move(int id, float x, float y, long t) {
        Finger f = finger(id);
        if (!enabled || f == null || f.lifting || !onScreen(x, y)) return;
        heard(f, Math.round(x), Math.round(y), t);
        send();
    }

    /** Lifts the finger at this point, or where it is when the point is not one. */
    synchronized void up(int id, float x, float y, long t) {
        Finger f = finger(id);
        if (!enabled || f == null || f.lifting) return;
        if (onScreen(x, y)) heard(f, Math.round(x), Math.round(y), t);
        else heard = f.at = t;
        f.lifting = true;
        f.upAt = t;
        if (!live) wholeIfLifted();
        send();
    }

    /** The viewer let go of this finger (or Go did, for it): the whole gesture is let go, as Android cancels whole gestures. */
    synchronized void cancel(int id) {
        if (fingers.containsKey(id)) cancelAll();
    }

    /** Every finger lets go at once. Nothing it held taps. */
    synchronized void cancelAll() {
        waiting.clear();
        if (fingers.isEmpty()) return;
        List<Segment> release = new ArrayList<>();
        for (Finger f : fingers.values()) {
            // Only what Android was given and holds down: anything else it never saw.
            if (f.last == null || !f.last.willContinue) continue;
            float off = f.x >= 1 ? f.x - 1 : f.x + 1;
            release.add(new Segment(f.id, part(), f.last.number, new float[]{off, f.y}, 0, SHORTEST_MS, false));
        }
        fingers.clear();
        if (!release.isEmpty()) dispatch(release, SHORTEST_MS);
    }

    /** An older viewer's whole tap. It goes at once, as it always has. */
    synchronized void click(float x, float y) {
        if (!enabled || !onScreen(x, y)) return;
        now(new Segment(-1, part(), 0, new float[]{x, y}, 0, CLICK_MS, false), CLICK_MS);
    }

    /** An older viewer's fixed scroll: 300 pixels up for dy below 0, else down. One off the top of the screen is not sent, as before. */
    synchronized void scroll(float x, float y, float dy) {
        float to = y + (dy < 0 ? -SCROLL_PX : SCROLL_PX);
        if (!enabled || !onScreen(x, y) || !(to >= 0)) return;
        now(new Segment(-1, part(), 0, new float[]{x, y, x, to}, 0, SCROLL_MS, false), SCROLL_MS);
    }

    /** back, home, recents or notifications: Android's own action. False for anything else. */
    synchronized boolean navigate(String key) {
        int action = globalAction(key);
        return enabled && action >= 0 && out.globalAction(action);
    }

    static int globalAction(String key) {
        if (key == null) return -1;
        switch (key) {
            case "back": return AccessibilityService.GLOBAL_ACTION_BACK;
            case "home": return AccessibilityService.GLOBAL_ACTION_HOME;
            case "recents": return AccessibilityService.GLOBAL_ACTION_RECENTS;
            case "notifications": return AccessibilityService.GLOBAL_ACTION_NOTIFICATIONS;
            default: return -1;
        }
    }

    private static boolean onScreen(float x, float y) {
        return x >= 0 && y >= 0 && !Float.isInfinite(x) && !Float.isInfinite(y);
    }

    private void heard(Finger f, float x, float y, long t) {
        heard = f.at = t;
        f.toX = x;
        f.toY = y;
        if (!live) f.add(x, y);
    }

    // Android 7: once no finger is down, the whole gesture waits its turn.
    private void wholeIfLifted() {
        for (Finger f : fingers.values()) if (!f.lifting) return;
        long first = Long.MAX_VALUE, last = Long.MIN_VALUE;
        for (Finger f : fingers.values()) {
            first = Math.min(first, f.downAt);
            last = Math.max(last, f.upAt);
        }
        // Longer than WHOLE_MS, it is played faster, every finger in the same proportion.
        double pace = last - first > WHOLE_MS ? (double) WHOLE_MS / (last - first) : 1;
        List<Segment> whole = new ArrayList<>(fingers.size());
        for (Finger f : fingers.values()) {
            long start = Math.max(0, Math.min((long) Math.floor((f.downAt - first) * pace), WHOLE_MS - 1));
            long length = Math.max(1, Math.min((long) Math.floor((f.upAt - f.downAt) * pace), WHOLE_MS - start));
            whole.add(new Segment(f.id, part(), 0, Arrays.copyOf(f.path, f.points * 2), start, length, false));
        }
        fingers.clear();
        if (waiting.size() < MAX_WAITING) waiting.add(whole);
    }

    // What Android should be given next, once it has played what it has.
    private void send() {
        if (!playing) {
            if (live) sendLive();
            else if (!waiting.isEmpty()) {
                List<Segment> whole = waiting.poll();
                long length = 0;
                for (Segment s : whole) length = Math.max(length, s.start + s.duration);
                dispatch(whole, length);
            }
        }
        check();
    }

    private void sendLive() {
        boolean news = false;
        long took = 0;
        for (Finger f : fingers.values()) {
            if (f.last == null || f.lifting || f.toX != f.x || f.toY != f.y) {
                news = true;
                took = Math.max(took, f.at - f.sentAt);
            }
        }
        if (!news) return;
        long duration = Math.max(SHORTEST_MS, Math.min(LONGEST_MS, took));
        // Fingers Android holds go on from the gesture's first moment; one that joins them comes after it.
        boolean holding = false;
        for (Finger f : fingers.values()) holding |= f.last != null;
        long join = holding ? JOIN_MS : 0;
        List<Segment> gesture = new ArrayList<>(fingers.size());
        List<Finger> again = new ArrayList<>();
        for (Iterator<Finger> it = fingers.values().iterator(); it.hasNext(); ) {
            Finger f = it.next();
            float[] points = f.toX == f.x && f.toY == f.y ? new float[]{f.x, f.y} : new float[]{f.x, f.y, f.toX, f.toY};
            Segment s = new Segment(f.id, part(), f.last == null ? 0 : f.last.number, points, f.last == null ? join : 0, duration, !f.lifting);
            gesture.add(s);
            f.last = s;
            f.x = f.toX;
            f.y = f.toY;
            f.sentAt = f.at;
            if (f.lifting) {
                it.remove();
                if (f.next != null) again.add(f.next);
            }
        }
        for (Finger f : again) fingers.put(f.id, f);
        dispatch(gesture, join + duration);
    }

    // Sent at once: Android cancels whatever it was playing, and the fingers it held are forgotten.
    private void now(Segment tap, long length) {
        fingers.clear();
        dispatch(Collections.singletonList(tap), length);
    }

    private void dispatch(List<Segment> parts, long length) {
        int n = ++gesture;
        playing = true;
        answerBy = clock.getAsLong() + length + ANSWER_MS;
        boolean sent;
        try {
            sent = out.dispatch(parts, completed -> answered(n, completed));
        } catch (RuntimeException refused) {
            sent = false;
        }
        if (!sent && n == gesture) {
            // Android has none of it: nothing is down there that this engine could go on with.
            playing = false;
            fingers.clear();
        }
        check();
    }

    private synchronized void answered(int n, boolean completed) {
        if (n != gesture || !playing) return;
        playing = false;
        if (!completed) gone();
        send();
    }

    // Android ended the gesture: every finger it was given is lifted there. One
    // down again since is a new touch, and goes as a stroke of its own.
    private void gone() {
        List<Finger> again = new ArrayList<>();
        for (Iterator<Finger> it = fingers.values().iterator(); it.hasNext(); ) {
            Finger f = it.next();
            if (f.last == null) continue;
            it.remove();
            if (f.next != null) again.add(f.next);
        }
        for (Finger f : again) fingers.put(f.id, f);
    }

    // A part's number, never 0 (0 says a part goes on from nothing).
    private int part() {
        if (++parts == 0) parts = 1;
        return parts;
    }

    private void check() {
        if (checking || (fingers.isEmpty() && !playing && waiting.isEmpty())) return;
        checking = true;
        timer.after(CHECK_MS, checkNow);
    }

    private synchronized void checkNow() {
        checking = false;
        long now = clock.getAsLong();
        if (playing && now > answerBy) {
            // Android never said how it went. What it was given may still be down
            // there: every finger is let go, as when control ends.
            playing = false;
            if (live) cancelAll();
            send();
        }
        if (!fingers.isEmpty() && now - heard > IDLE_MS) cancelAll();
        check();
    }

    /**
     * Android's strokes for the engine's parts, one of these for each service.
     * A part that goes on from another continues the stroke made for it
     * (Android 8 and later). Called with the engine's lock held.
     */
    static final class Strokes {
        private final Map<Integer, GestureDescription.StrokeDescription> held = new HashMap<>();

        /** The gesture for these parts, or null when one goes on from a stroke Android was never given. */
        GestureDescription gesture(List<Segment> parts) {
            boolean continuing = false;
            for (Segment s : parts) continuing |= s.continues != 0;
            // A gesture that goes on from nothing makes Android drop whatever it held.
            if (!continuing) held.clear();
            GestureDescription.Builder b = new GestureDescription.Builder();
            for (Segment s : parts) {
                Path p = new Path();
                p.moveTo(s.points[0], s.points[1]);
                for (int i = 2; i < s.points.length; i += 2) p.lineTo(s.points[i], s.points[i + 1]);
                GestureDescription.StrokeDescription stroke;
                if (s.continues != 0) {
                    GestureDescription.StrokeDescription before = held.remove(s.continues);
                    if (before == null) return null;
                    stroke = before.continueStroke(p, s.start, s.duration, s.willContinue);
                } else if (Build.VERSION.SDK_INT >= 26) {
                    stroke = new GestureDescription.StrokeDescription(p, s.start, s.duration, s.willContinue);
                } else {
                    stroke = new GestureDescription.StrokeDescription(p, s.start, s.duration);
                }
                if (s.willContinue) held.put(s.number, stroke);
                b.addStroke(stroke);
            }
            return b.build();
        }
    }
}
