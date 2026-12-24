package au.fintex.mnet;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * Live touch for a phone that takes it ("touch" in its inputs): each finger on
 * the picture goes to the sharing phone as it moves, as a pointer down, move,
 * up or cancel with the finger's id and the size of the picture it was mapped
 * through (fw, fh), so the phone can drop one made against a picture it has
 * turned away from.
 *
 * <p>A finger is mapped through the picture as it is fitted in its view
 * (FIT_CENTER, bars beside or above it), as a tap always was. One that lands
 * on a bar starts nothing; one that slides off the picture stays on its edge.
 *
 * <p>Moves go at most 60 a second for each finger, the newest point winning;
 * an up carries the finger's final point, so nothing held back is lost when it
 * lifts. The phone lets go of a finger it has heard nothing of for two
 * seconds, so a finger held still says where it is again each second. At most
 * ten fingers; more are ignored, and so is everything they do.
 *
 * <p>Plain Java on one thread (the page's main thread). The time is the
 * caller's, in milliseconds; {@link #nextAt} says when {@link #tick} is next
 * needed.
 */
final class TouchForwarder {

    static final int MAX_POINTERS = 10;
    // One move each 17 ms at most: 1/60 s, rounded up.
    static final long MOVE_MS = 17;
    // A finger held still says where it is again this often.
    static final long HELD_MS = 1_000;

    interface Sink {
        /** One event, as JSON. A move may be dropped by a sink that is behind: a later one says more. */
        void send(String json, boolean move);
    }

    private static final class Finger {
        final int id;
        // The last point sent, and when.
        int x, y;
        long sentAt;
        // The newest point, held back until its turn.
        int nextX, nextY;
        boolean waiting;

        Finger(int id, int x, int y, long t) {
            this.id = id;
            this.x = x;
            this.y = y;
            this.sentAt = t;
        }
    }

    private final Sink sink;
    private final Map<Integer, Finger> fingers = new LinkedHashMap<>();
    private float viewW, viewH;
    private int frameW, frameH;

    TouchForwarder(Sink sink) {
        this.sink = sink;
    }

    /** The view the fingers are on and the picture shown in it. When either changes, every finger lets go. */
    void geometry(float viewW, float viewH, int frameW, int frameH, long t) {
        if (viewW == this.viewW && viewH == this.viewH && frameW == this.frameW && frameH == this.frameH) return;
        cancel(t);
        this.viewW = viewW;
        this.viewH = viewH;
        this.frameW = frameW;
        this.frameH = frameH;
    }

    /** A finger goes down. False when it starts nothing: off the picture, no picture, or ten down already. */
    boolean down(int id, float x, float y, long t) {
        if (fingers.containsKey(id)) {
            // A second down without an up: the finger is where it says.
            move(id, x, y, t);
            return true;
        }
        if (fingers.size() >= MAX_POINTERS) return false;
        float[] at = toFrame(x, y, viewW, viewH, frameW, frameH);
        if (at == null || !(at[0] >= 0 && at[1] >= 0 && at[0] < frameW && at[1] < frameH)) return false;
        Finger f = new Finger(id, (int) at[0], (int) at[1], t);
        fingers.put(id, f);
        send("down", f, f.x, f.y, false);
        return true;
    }

    void move(int id, float x, float y, long t) {
        Finger f = fingers.get(id);
        int[] at = f == null ? null : onEdge(x, y);
        if (at == null) return;
        if (at[0] == f.x && at[1] == f.y) {
            // Back where it was last said to be: nothing new.
            f.waiting = false;
            return;
        }
        f.nextX = at[0];
        f.nextY = at[1];
        f.waiting = true;
        if (t - f.sentAt >= MOVE_MS) moveNow(f, t);
    }

    /** The finger lifts at this point (on the picture's edge if it is off it). */
    void up(int id, float x, float y, long t) {
        Finger f = fingers.remove(id);
        if (f == null) return;
        int[] at = onEdge(x, y);
        if (at == null) at = f.waiting ? new int[]{f.nextX, f.nextY} : new int[]{f.x, f.y};
        send("up", f, at[0], at[1], false);
    }

    /** Every finger lets go, without a tap, and nothing more is sent for them. */
    void cancel(long t) {
        if (fingers.isEmpty()) return;
        List<Finger> all = new ArrayList<>(fingers.values());
        fingers.clear();
        for (Finger f : all) send("cancel", f, f.x, f.y, false);
    }

    /** Sends what is due by now: a move that was held back, or a still finger's point again. */
    void tick(long t) {
        for (Finger f : fingers.values()) {
            if (f.waiting) {
                if (t - f.sentAt >= MOVE_MS) moveNow(f, t);
            } else if (t - f.sentAt >= HELD_MS) {
                f.sentAt = t;
                send("move", f, f.x, f.y, true);
            }
        }
    }

    /** When tick is next needed, or Long.MAX_VALUE with no finger down. */
    long nextAt() {
        long next = Long.MAX_VALUE;
        for (Finger f : fingers.values()) next = Math.min(next, f.sentAt + (f.waiting ? MOVE_MS : HELD_MS));
        return next;
    }

    int held() {
        return fingers.size();
    }

    /**
     * A point of a view in the picture fitted in it (FIT_CENTER): the picture's
     * own pixels, off it below 0 or past its size. Null without a picture or a view.
     */
    static float[] toFrame(float x, float y, float viewW, float viewH, int frameW, int frameH) {
        if (frameW <= 0 || frameH <= 0) return null;
        float fit = Math.min(viewW / frameW, viewH / frameH);
        if (!(fit > 0) || Float.isInfinite(fit)) return null;
        float offX = (viewW - frameW * fit) / 2f;
        float offY = (viewH - frameH * fit) / 2f;
        float sx = (x - offX) / fit, sy = (y - offY) / fit;
        if (Float.isNaN(sx) || Float.isNaN(sy)) return null;
        return new float[]{sx, sy};
    }

    // The point in whole pixels of the picture, kept on it.
    private int[] onEdge(float x, float y) {
        float[] at = toFrame(x, y, viewW, viewH, frameW, frameH);
        if (at == null) return null;
        return new int[]{(int) Math.max(0, Math.min(frameW - 1, Math.floor(at[0]))),
                (int) Math.max(0, Math.min(frameH - 1, Math.floor(at[1])))};
    }

    private void moveNow(Finger f, long t) {
        f.x = f.nextX;
        f.y = f.nextY;
        f.waiting = false;
        f.sentAt = t;
        send("move", f, f.x, f.y, true);
    }

    private void send(String action, Finger f, int x, int y, boolean move) {
        sink.send(String.format(Locale.US,
                "{\"kind\":\"pointer\",\"id\":%d,\"x\":%d,\"y\":%d,\"button\":\"left\",\"action\":\"%s\",\"fw\":%d,\"fh\":%d}",
                f.id, x, y, action, frameW, frameH), move);
    }
}
