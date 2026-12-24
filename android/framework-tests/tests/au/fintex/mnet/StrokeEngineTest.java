package au.fintex.mnet;

import android.accessibilityservice.AccessibilityService;
import android.content.Context;
import android.view.inputmethod.EditorInfo;

import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.android.controller.ServiceController;
import org.robolectric.annotation.Config;

import java.util.ArrayList;
import java.util.List;

import static org.junit.Assert.*;

// A viewer's fingers on this phone (StrokeEngine), its Back, Home, Recents
// and Notifications, and its typing (RemoteKeys). The phone is a fake of Android's injector that
// says a gesture was played or cancelled only when a test says so, unless it
// refuses or cancels the gesture itself, as Android does.
@RunWith(RobolectricTestRunner.class) @Config(manifest = Config.NONE, sdk = {26, 33})
public class StrokeEngineTest {

    // Android's injector (MotionEventInjector) as AOSP has it. A gesture that goes on from
    // strokes Android holds down must have at its start a point for exactly every stroke still
    // down, each starting where that stroke ended, and nothing else; a stroke it does not know
    // is refused. A refusal cancels everything (ACTION_CANCEL for what was down, and every
    // gesture still to play is cancelled). A gesture that goes on from nothing cancels whatever
    // was down or still to play, then plays. Android takes in a gesture's points when it is
    // given it, before it has played it.
    static final class Phone implements StrokeEngine.Dispatcher {
        final List<List<StrokeEngine.Segment>> gestures = new ArrayList<>();
        final List<StrokeEngine.Done> playing = new ArrayList<>();
        // How Android will answer about each gesture still to play: null as the test says, false cancelled.
        final List<Boolean> answers = new ArrayList<>();
        // The strokes Android holds down, by part number, and where each ended.
        final java.util.Map<Integer, int[]> down = new java.util.LinkedHashMap<>();
        final List<Integer> actions = new ArrayList<>();
        int refused, cancels;
        boolean refuse;

        @Override public boolean dispatch(List<StrokeEngine.Segment> gesture, StrokeEngine.Done done) {
            if (refuse) return false;
            gestures.add(new ArrayList<>(gesture));
            playing.add(done);
            answers.add(null);
            boolean continuing = false;
            for (StrokeEngine.Segment s : gesture) continuing |= s.continues != 0;
            if (!continuing) {
                cancelAll(playing.size() - 1);
            } else if (!fits(gesture)) {
                refused++;
                cancelAll(playing.size());
                return true;
            }
            for (StrokeEngine.Segment s : gesture) {
                if (s.continues != 0) down.remove(s.continues);
                if (s.willContinue) down.put(s.number, new int[]{Math.round(s.toX()), Math.round(s.toY())});
            }
            return true;
        }

        private boolean fits(List<StrokeEngine.Segment> gesture) {
            int first = 0;
            for (StrokeEngine.Segment s : gesture) {
                if (s.start != 0) {
                    if (s.continues != 0) return false;
                    continue;
                }
                first++;
                if (s.continues == 0) continue;
                int[] end = down.get(s.continues);
                if (end == null || Math.round(s.fromX()) != end[0] || Math.round(s.fromY()) != end[1]) return false;
            }
            return first == down.size();
        }

        // Android cancels what is down and every gesture before this many still to play.
        private void cancelAll(int before) {
            if (!down.isEmpty()) cancels++;
            down.clear();
            for (int i = 0; i < before; i++) if (answers.get(i) == null) answers.set(i, false);
        }

        @Override public boolean globalAction(int action) {
            actions.add(action);
            return true;
        }

        // Android says how the oldest gesture it still plays went. Cancelled (someone touched
        // the screen), it cancels everything with it.
        void played(boolean completed) {
            Boolean answer = answers.get(0);
            if (answer == null && !completed) cancelAll(playing.size());
            answers.remove(0);
            playing.remove(0).done(answer != null ? answer : completed);
        }
        List<StrokeEngine.Segment> last() { return gestures.get(gestures.size() - 1); }
        StrokeEngine.Segment only() { assertEquals(1, last().size()); return last().get(0); }
        StrokeEngine.Segment finger(int id) {
            for (StrokeEngine.Segment s : last()) if (s.id == id) return s;
            throw new AssertionError("finger " + id + " is not in " + last());
        }
    }

    // The main thread's clock and its delayed work, moved by hand.
    static final class Clock implements StrokeEngine.Timer, java.util.function.LongSupplier {
        long now;
        final List<Object[]> later = new ArrayList<>();
        @Override public void after(long ms, Runnable task) { later.add(new Object[]{now + ms, task}); }
        @Override public long getAsLong() { return now; }
        void pass(long ms) {
            long until = now + ms;
            while (true) {
                Object[] next = null;
                for (Object[] task : later) if ((long) task[0] <= until && (next == null || (long) task[0] < (long) next[0])) next = task;
                if (next == null) break;
                later.remove(next);
                now = Math.max(now, (long) next[0]);
                ((Runnable) next[1]).run();
            }
            now = until;
        }
    }

    final Phone phone = new Phone();
    final Clock clock = new Clock();
    StrokeEngine live() { return new StrokeEngine(phone, clock, clock, true); }
    StrokeEngine whole() { return new StrokeEngine(phone, clock, clock, false); }

    static void at(StrokeEngine.Segment s, float fromX, float fromY, float toX, float toY) {
        assertEquals("from x", fromX, s.fromX(), 0f);
        assertEquals("from y", fromY, s.fromY(), 0f);
        assertEquals("to x", toX, s.toX(), 0f);
        assertEquals("to y", toY, s.toY(), 0f);
    }

    // A finger goes down on the phone at once and stays down; each move goes on from
    // exactly where the finger is; up lifts it. Each part lasts as long as the viewer
    // took, 16 to 50 ms.
    @Test public void liveStrokeContinues() {
        StrokeEngine engine = live();
        engine.down(1, 100, 200, 0);
        StrokeEngine.Segment down = phone.only();
        at(down, 100, 200, 100, 200);
        assertEquals(0, down.continues);
        assertTrue("a finger that went down must stay down", down.willContinue);
        assertEquals(StrokeEngine.SHORTEST_MS, down.duration);

        engine.move(1, 110, 210, 16);
        assertEquals("a move went before Android had played the one before", 1, phone.gestures.size());
        phone.played(true);
        StrokeEngine.Segment move = phone.only();
        assertEquals("a move must go on with the finger's stroke", down.number, move.continues);
        at(move, 100, 200, 110, 210);
        assertTrue(move.willContinue);
        assertEquals(16, move.duration);

        engine.move(1, 130.4f, 229.6f, 50);
        phone.played(true);
        StrokeEngine.Segment next = phone.only();
        assertEquals(move.number, next.continues);
        at(next, 110, 210, 130, 230);
        assertEquals("as long as the viewer took", 34, next.duration);

        engine.up(1, 140, 240, 200);
        phone.played(true);
        StrokeEngine.Segment up = phone.only();
        assertEquals(next.number, up.continues);
        at(up, 130, 230, 140, 240);
        assertFalse("up must lift the finger", up.willContinue);
        assertEquals("never longer than 50 ms", StrokeEngine.LONGEST_MS, up.duration);
        assertEquals(0, engine.held());

        phone.played(true);
        assertEquals("nothing follows an up", 5 - 1, phone.gestures.size());
        engine.move(1, 150, 250, 220);
        assertEquals("a lifted finger moved", 4, phone.gestures.size());

        // Android cancels what it plays when someone touches this phone: the finger is
        // gone there, and nothing the viewer sends for it goes on with it.
        engine.down(2, 10, 10, 300);
        engine.move(2, 20, 20, 316);
        phone.played(false);
        assertEquals(0, engine.held());
        engine.move(2, 30, 30, 332);
        engine.up(2, 30, 30, 348);
        assertEquals("a finger Android cancelled was moved on", 5, phone.gestures.size());
        engine.down(2, 40, 40, 400);
        assertEquals("the next down is a new stroke", 0, phone.only().continues);
    }

    // A quick second tap: the finger goes down again before its lift has reached Android.
    // The lift goes first, then the new touch as a stroke of its own; neither is lost.
    @Test public void aQuickSecondTapIsNotLost() {
        StrokeEngine engine = live();
        engine.down(1, 10, 10, 0);
        StrokeEngine.Segment first = phone.only();
        engine.up(1, 10, 10, 30);
        engine.down(1, 12, 12, 40);
        engine.move(1, 14, 14, 50);
        engine.up(1, 14, 14, 60);
        assertEquals(1, engine.held());
        phone.played(true);
        StrokeEngine.Segment lift = phone.only();
        assertEquals(first.number, lift.continues);
        assertFalse(lift.willContinue);
        phone.played(true);
        StrokeEngine.Segment again = phone.only();
        assertEquals("the second tap must be a stroke of its own", 0, again.continues);
        at(again, 12, 12, 14, 14);
        assertFalse(again.willContinue);
        assertEquals(0, engine.held());

        // Android cancels the gesture the lift waits behind: the second touch still goes, as a new stroke.
        phone.played(true);
        engine.down(2, 10, 10, 100);
        engine.up(2, 10, 10, 110);
        engine.down(2, 20, 20, 120);
        phone.played(false);
        StrokeEngine.Segment fresh = phone.only();
        assertEquals(0, fresh.continues);
        at(fresh, 20, 20, 20, 20);
        assertTrue(fresh.willContinue);
    }

    // A finger held still stays down for as long as it is held (a long press), without
    // anything sent while it is still. On Android 7 the whole stroke goes on up, and
    // its length makes the long press.
    @Test public void longPressHolds() {
        StrokeEngine engine = live();
        engine.down(1, 50, 60, 0);
        phone.played(true);
        clock.pass(1_500);
        assertEquals("a held finger was lifted or moved", 1, phone.gestures.size());
        assertEquals(1, engine.held());
        engine.move(1, 50, 60, 1_500);
        assertEquals("a move to where the finger is sent something", 1, phone.gestures.size());
        clock.pass(1_500);
        assertEquals("a finger the viewer still holds ended", 1, engine.held());
        engine.up(1, 50, 60, 3_000);
        StrokeEngine.Segment up = phone.only();
        at(up, 50, 60, 50, 60);
        assertFalse(up.willContinue);

        StrokeEngine seven = whole();
        int before = phone.gestures.size();
        seven.down(1, 50, 60, 10_000);
        clock.pass(800);
        assertEquals("Android 7 sent a stroke before its up", before, phone.gestures.size());
        seven.up(1, 50, 60, 10_800);
        StrokeEngine.Segment press = phone.only();
        assertEquals(0, press.start);
        assertEquals("the press lasts as long as it was held", 800, press.duration);
        assertFalse(press.willContinue);
        assertEquals(0, press.continues);
        at(press, 50, 60, 50, 60);
    }

    // Two fingers are two strokes of one gesture, moving together. A finger that does
    // not move is held where it is in every gesture, so neither is ever dropped.
    @Test public void pinchTwoStrokes() {
        StrokeEngine engine = live();
        engine.down(1, 100, 100, 0);
        StrokeEngine.Segment one = phone.only();
        engine.down(2, 300, 300, 5);
        phone.played(true);
        assertEquals(2, phone.last().size());
        StrokeEngine.Segment held = phone.finger(1), two = phone.finger(2);
        assertEquals(one.number, held.continues);
        at(held, 100, 100, 100, 100);
        assertTrue(held.willContinue);
        assertEquals("a second finger is a stroke of its own", 0, two.continues);
        at(two, 300, 300, 300, 300);
        assertTrue(two.willContinue);
        assertTrue("a finger that joins must start after the held finger's first point, or Android refuses the gesture", two.start >= 1);
        assertEquals(0, held.start);
        assertEquals("both parts of one gesture last as long", held.duration, two.duration);
        assertEquals("Android refused the second finger", 0, phone.refused);
        assertEquals("both fingers must be down on the phone", 2, phone.down.size());

        engine.move(1, 90, 90, 20);
        engine.move(2, 310, 310, 21);
        phone.played(true);
        at(phone.finger(1), 100, 100, 90, 90);
        at(phone.finger(2), 300, 300, 310, 310);
        assertEquals(held.number, phone.finger(1).continues);
        assertEquals(two.number, phone.finger(2).continues);
        StrokeEngine.Segment second = phone.finger(2);

        engine.up(1, 80, 80, 40);
        phone.played(true);
        assertFalse(phone.finger(1).willContinue);
        assertTrue("one finger's up lifted the other", phone.finger(2).willContinue);
        assertEquals(second.number, phone.finger(2).continues);
        int sent = phone.gestures.size();
        phone.played(true);
        assertEquals("a still finger is sent nothing", sent, phone.gestures.size());
        engine.up(2, 320, 320, 60);
        assertEquals(1, phone.last().size());
        assertFalse(phone.finger(2).willContinue);
        assertEquals(0, phone.refused);
        assertTrue("a finger stayed down on the phone", phone.down.isEmpty());

        StrokeEngine seven = whole();
        phone.played(true);
        sent = phone.gestures.size();
        seven.down(1, 100, 100, 1_000);
        seven.down(2, 300, 300, 1_005);
        seven.move(1, 90, 90, 1_100);
        seven.move(2, 310, 310, 1_100);
        seven.up(1, 80, 80, 1_200);
        assertEquals("Android 7 sent a pinch before both fingers lifted", sent, phone.gestures.size());
        seven.up(2, 320, 320, 1_300);
        assertEquals(2, phone.last().size());
        assertEquals(0, phone.finger(1).start);
        assertEquals(200, phone.finger(1).duration);
        assertEquals(5, phone.finger(2).start);
        assertEquals(295, phone.finger(2).duration);
        at(phone.finger(2), 300, 300, 320, 320);
    }

    // Control ends while a finger is down: the finger lets go at once, by a part that
    // does not start where the stroke is, which makes Android cancel the gesture
    // instead of lifting it as a tap. Nothing the viewer sends after it moves anything.
    @Test public void revokeMidStrokeCancelsGesture() {
        StrokeEngine engine = live();
        engine.down(1, 100, 200, 0);
        phone.played(true);
        engine.down(2, 0, 0, 10);
        engine.move(1, 120, 220, 16);
        StrokeEngine.Segment moving = phone.finger(1), second = phone.finger(2);
        assertEquals("the move should still be with Android", 1, phone.playing.size());

        assertEquals("Android refused a gesture before the release", 0, phone.refused);
        assertEquals(2, phone.down.size());
        engine.setEnabled(false);
        assertEquals("the release waited for Android", 2, phone.playing.size());
        assertEquals("Android must refuse the release and cancel the gesture", 1, phone.refused);
        assertTrue("a finger stayed down on the phone", phone.down.isEmpty());
        assertEquals(2, phone.last().size());
        StrokeEngine.Segment off = phone.finger(1);
        assertEquals(moving.number, off.continues);
        assertFalse("a cancelled finger stayed down", off.willContinue);
        assertTrue("the release must not start where the finger is", off.fromX() != moving.toX() || off.fromY() != moving.toY());
        StrokeEngine.Segment offEdge = phone.finger(2);
        assertEquals(second.number, offEdge.continues);
        assertTrue("never a negative point", offEdge.fromX() >= 0 && offEdge.fromY() >= 0);
        assertTrue(offEdge.fromX() != second.toX() || offEdge.fromY() != second.toY());
        assertEquals(0, engine.held());

        int sent = phone.gestures.size();
        engine.move(1, 130, 230, 40);
        engine.up(1, 130, 230, 50);
        engine.down(3, 5, 5, 60);
        engine.click(5, 5);
        assertFalse(engine.navigate("home"));
        phone.played(false);
        phone.played(false);
        clock.pass(5_000);
        assertEquals("input went on after control ended", sent, phone.gestures.size());
        assertTrue(phone.actions.isEmpty());

        // Allowed again, the next finger is a new stroke.
        engine.setEnabled(true);
        engine.down(1, 10, 10, 6_000);
        assertEquals(0, phone.only().continues);
        // The engine's own release for one finger (session.InputEvent cancel) lets go of the whole gesture,
        // as Android itself cancels whole gestures.
        phone.played(true);
        engine.down(2, 20, 20, 6_010);
        phone.played(true);
        assertEquals("Android refused a gesture after the release", 1, phone.refused);
        assertEquals(2, phone.down.size());
        engine.cancel(2);
        assertFalse(phone.finger(1).willContinue);
        assertFalse(phone.finger(2).willContinue);
        assertEquals(0, engine.held());
        assertTrue("a finger stayed down on the phone", phone.down.isEmpty());
        sent = phone.gestures.size();
        engine.cancel(1);
        engine.cancel(9);
        assertEquals("a finger already let go was let go again", sent, phone.gestures.size());

        // Android 7: the stroke has not been sent yet, and never is.
        StrokeEngine seven = whole();
        phone.played(false);
        sent = phone.gestures.size();
        seven.down(1, 10, 10, 7_000);
        seven.move(1, 20, 20, 7_016);
        seven.cancel(1);
        seven.up(1, 30, 30, 7_032);
        assertEquals(sent, phone.gestures.size());
    }

    // The engine's part of a turn mid-gesture: a lifted finger (HostSessionService
    // lifts it when a move was made against the picture before the turn) lets go. The
    // host's part is below: what was made against a picture of the other shape is
    // dropped, and the finger it moved lets go.
    @Test public void orientationMismatchDrops() throws Exception {
        ServiceController<HostSessionService> controller = Robolectric.buildService(HostSessionService.class).create();
        MnetAccessibilityService sink = new MnetAccessibilityService();
        MnetAccessibilityService.current = sink;
        try {
            HostSessionService service = controller.get();
            android.util.DisplayMetrics metrics = new android.util.DisplayMetrics();
            android.view.Display display = ((android.view.WindowManager) service.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();
            display.getRealMetrics(metrics);
            int w = metrics.widthPixels, h = metrics.heightPixels;
            assertNotEquals("the test needs a screen that is not square", w, h);
            ServiceTest.setField(service, "running", true);
            ServiceTest.setField(service, "frameW", w);
            ServiceTest.setField(service, "frameH", h);
            ServiceTest.setField(service, "captureDisplayW", w);
            ServiceTest.setField(service, "captureDisplayH", h);
            ServiceTest.setField(service, "captureRotation", display.getRotation());
            ServiceTest.approveControl(service);

            // The picture the viewer saw, turned: dropped, and finger 4 lets go.
            service.inject("{\"kind\":\"pointer\",\"action\":\"move\",\"id\":4,\"x\":10,\"y\":10,\"fw\":" + h + ",\"fh\":" + w + "}");
            assertEquals(1, sink.injections);
            org.json.JSONObject sent = new org.json.JSONObject(sink.lastJson);
            assertEquals("cancel", sent.getString("action"));
            assertEquals(4, sent.getInt("id"));
            service.inject("{\"kind\":\"pointer\",\"action\":\"click\",\"x\":10,\"y\":10,\"fw\":" + h + ",\"fh\":" + w + "}");
            assertEquals("a tap made against a turned picture went through", 1, sink.injections);

            // The same shape at another size: scaled into the picture this phone shows.
            service.inject("{\"kind\":\"pointer\",\"action\":\"down\",\"id\":1,\"x\":" + (w / 4) + ",\"y\":" + (h / 4) + ",\"fw\":" + (w / 2) + ",\"fh\":" + (h / 2) + "}");
            assertEquals(2, sink.injections);
            sent = new org.json.JSONObject(sink.lastJson);
            assertEquals("down", sent.getString("action"));
            assertEquals(1, sent.getInt("id"));
            assertEquals((w / 4) * w / (w / 2), sent.getDouble("x") * sink.lastScale, 1.0);
            assertEquals((h / 4) * h / (h / 2), sent.getDouble("y") * sink.lastScale, 1.0);

            // The picture this phone shows, or a viewer that does not say: as before.
            service.inject("{\"kind\":\"pointer\",\"action\":\"move\",\"id\":1,\"x\":30,\"y\":40,\"fw\":" + w + ",\"fh\":" + h + "}");
            sent = new org.json.JSONObject(sink.lastJson);
            assertEquals(30, sent.getDouble("x") * sink.lastScale, 1.0);
            service.inject("{\"kind\":\"pointer\",\"action\":\"up\",\"id\":1,\"x\":30,\"y\":40}");
            sent = new org.json.JSONObject(sink.lastJson);
            assertEquals("up", sent.getString("action"));
            assertEquals(4, sink.injections);
        } finally {
            controller.destroy();
            MnetAccessibilityService.current = null;
        }
    }

    // A broken or hostile viewer floods moves and fingers. Android is sent one gesture
    // at a time; each finger keeps only its newest point while it waits; at most ten
    // fingers; on Android 7 a stroke's path stays bounded.
    @Test public void moveFloodStaysBounded() {
        StrokeEngine engine = live();
        engine.down(0, 0, 0, 0);
        for (int i = 1; i <= 100_000; i++) engine.move(0, i % 1000, i % 977, i);
        assertEquals("moves were queued behind the gesture Android plays", 1, phone.gestures.size());
        phone.played(true);
        StrokeEngine.Segment newest = phone.only();
        at(newest, 0, 0, 100_000 % 1000, 100_000 % 977);
        assertEquals("one waiting point became more than one part", 2, newest.points.length / 2);

        for (int id = 1; id < 40; id++) engine.down(id, id, id, 100_001);
        assertEquals(StrokeEngine.MAX_POINTERS, engine.held());
        phone.played(true);
        assertEquals(StrokeEngine.MAX_POINTERS, phone.last().size());
        for (StrokeEngine.Segment s : phone.last()) assertTrue("a finger past the tenth was sent: " + s.id, s.id < StrokeEngine.MAX_POINTERS);
        for (int id = 40; id < 1_000; id++) engine.down(id, 1, 1, 100_002);
        assertEquals(StrokeEngine.MAX_POINTERS, engine.held());

        StrokeEngine seven = whole();
        seven.down(1, 0, 0, 0);
        for (int i = 1; i <= 100_000; i++) seven.move(1, i % 500, i % 300, i);
        seven.up(1, 7, 9, 100_001);
        phone.played(true);
        phone.played(true);
        StrokeEngine.Segment path = phone.only();
        assertTrue("an Android 7 path grew with the flood: " + path.points.length, path.points.length <= 2 * StrokeEngine.MAX_POINTS);
        at(path, 0, 0, 7, 9);
        assertTrue("never longer than Android takes", path.start + path.duration <= StrokeEngine.WHOLE_MS);
    }

    // A finger whose up never came (a viewer gone quiet) lets go after two seconds;
    // one Android never answered about stops being waited for.
    @Test public void aFingerLeftDownLetsGoAfterTwoSeconds() {
        StrokeEngine engine = live();
        engine.down(1, 10, 10, 0);
        phone.played(true);
        clock.pass(1_900);
        assertEquals(1, engine.held());
        clock.pass(700);
        assertEquals("a finger nobody moved stayed down", 0, engine.held());
        assertFalse(phone.only().willContinue);

        // Android never says how the release went: after a while it is not waited for.
        clock.pass(3_000);
        engine.down(2, 10, 10, clock.now);
        assertEquals("a gesture Android never answered about held up the next", 0, phone.only().continues);
        assertEquals(2, phone.only().id);
    }

    // Android never says how a gesture went: the fingers it was given are let go on the
    // phone, never only forgotten here while Android still holds them down.
    @Test public void aGestureAndroidNeverAnsweredAboutLetsItsFingersGo() {
        StrokeEngine engine = live();
        engine.down(1, 10, 10, 0);
        phone.played(true);
        engine.move(1, 30, 30, 16);
        StrokeEngine.Segment unanswered = phone.only();
        assertEquals(1, phone.down.size());
        clock.pass(StrokeEngine.LONGEST_MS + StrokeEngine.ANSWER_MS + StrokeEngine.CHECK_MS);
        assertEquals(0, engine.held());
        StrokeEngine.Segment off = phone.only();
        assertEquals(unanswered.number, off.continues);
        assertFalse(off.willContinue);
        assertTrue("the finger stayed down on the phone", phone.down.isEmpty());
        assertEquals(1, phone.refused);
    }

    // On Android 7 a whole gesture plays after the last up: it lasts at most two seconds, so
    // one that is playing when control ends is over soon after. A longer one is played faster,
    // its fingers keeping their order.
    @Test public void androidSevenGesturesLastAtMostTwoSeconds() {
        StrokeEngine seven = whole();
        seven.down(1, 50, 60, 0);
        seven.up(1, 50, 60, 5_000);
        StrokeEngine.Segment press = phone.only();
        assertEquals(0, press.start);
        assertEquals("a long press is sent as at most two seconds", StrokeEngine.WHOLE_MS, press.duration);
        assertEquals(2_000, StrokeEngine.WHOLE_MS);
        phone.played(true);

        seven.down(1, 10, 10, 10_000);
        seven.down(2, 20, 20, 11_000);
        seven.up(1, 15, 15, 14_000);
        seven.up(2, 25, 25, 16_000);
        StrokeEngine.Segment one = phone.finger(1), two = phone.finger(2);
        assertEquals(0, one.start);
        assertTrue("the second finger went down after the first", two.start > 0);
        assertTrue(two.start + two.duration <= StrokeEngine.WHOLE_MS);
        assertTrue(one.start + one.duration <= StrokeEngine.WHOLE_MS);
        assertTrue("the first finger lifted before the second", one.start + one.duration < two.start + two.duration);
        assertEquals(2_000 * 4_000 / 6_000, one.duration, 1);
        assertEquals(2_000 * 1_000 / 6_000, two.start, 1);
    }

    @Test public void navMapsToGlobalActions() {
        StrokeEngine engine = live();
        assertTrue(engine.navigate("back"));
        assertTrue(engine.navigate("home"));
        assertTrue(engine.navigate("recents"));
        assertTrue(engine.navigate("notifications"));
        assertEquals(java.util.Arrays.asList(AccessibilityService.GLOBAL_ACTION_BACK, AccessibilityService.GLOBAL_ACTION_HOME,
                AccessibilityService.GLOBAL_ACTION_RECENTS, AccessibilityService.GLOBAL_ACTION_NOTIFICATIONS), phone.actions);
        for (String other : new String[]{null, "", "power", "BACK", "lock", "quick_settings"}) {
            assertFalse(other, engine.navigate(other));
            assertEquals(-1, StrokeEngine.globalAction(other));
        }
        assertEquals("only the four were asked for", 4, phone.actions.size());
        assertTrue(phone.gestures.isEmpty());
    }

    // Typing goes into the field that has focus on this phone, and only there: with
    // no field (no input connection) it does nothing. Enter is the field's own action
    // when it has one, else the Enter key; Backspace is the Delete key.
    @Test public void typingWithoutInputConnectionIsIgnored() {
        assertFalse(RemoteKeys.type(null, 0, "secret", null));
        assertFalse(RemoteKeys.type(null, 0, null, "enter"));
        assertFalse(RemoteKeys.type(null, 0, null, "backspace"));

        List<String> did = new ArrayList<>();
        RemoteKeys.Field field = new RemoteKeys.Field() {
            @Override public void commit(String text) { did.add("commit " + text); }
            @Override public void backspace() { did.add("backspace"); }
            @Override public void editorAction(int action) { did.add("action " + action); }
            @Override public void enter() { did.add("enter"); }
        };
        assertTrue(RemoteKeys.type(field, 0, "h\u00e9llo \ud83d\ude00", null));
        assertTrue(RemoteKeys.type(field, EditorInfo.IME_ACTION_SEARCH, null, "enter"));
        assertTrue(RemoteKeys.type(field, EditorInfo.IME_ACTION_SEARCH | EditorInfo.IME_FLAG_NO_ENTER_ACTION, null, "enter"));
        assertTrue(RemoteKeys.type(field, EditorInfo.IME_ACTION_UNSPECIFIED, null, "enter"));
        assertTrue(RemoteKeys.type(field, EditorInfo.IME_ACTION_NONE, null, "enter"));
        assertTrue(RemoteKeys.type(field, EditorInfo.IME_ACTION_GO, null, "backspace"));
        assertEquals(java.util.Arrays.asList("commit h\u00e9llo \ud83d\ude00", "action " + EditorInfo.IME_ACTION_SEARCH, "enter", "enter", "enter", "backspace"), did);

        // Nothing else is typed: no text and no key, both, an unknown key, or more than a thousand characters.
        StringBuilder long_ = new StringBuilder();
        for (int i = 0; i <= RemoteKeys.MAX_TEXT; i++) long_.append('a');
        for (String[] wrong : new String[][]{{null, null}, {"", null}, {null, ""}, {"a", "enter"}, {null, "tab"}, {null, "ENTER"}, {long_.toString(), null}}) {
            assertFalse(java.util.Arrays.toString(wrong), RemoteKeys.valid(wrong[0], wrong[1]));
            assertFalse(java.util.Arrays.toString(wrong), RemoteKeys.type(field, 0, wrong[0], wrong[1]));
        }
        assertTrue(RemoteKeys.valid(long_.substring(1), null));
        assertEquals("something was typed for a key that is not one", 6, did.size());
    }

    // Older viewers send whole taps and fixed scrolls; they go at once, as before.
    @Test public void oldClickAndScrollStillWork() {
        StrokeEngine engine = live();
        engine.click(10, 20);
        StrokeEngine.Segment tap = phone.only();
        at(tap, 10, 20, 10, 20);
        assertEquals(StrokeEngine.CLICK_MS, tap.duration);
        assertFalse(tap.willContinue);
        assertEquals(0, tap.continues);

        engine.scroll(10, 400, -1);
        StrokeEngine.Segment up = phone.only();
        at(up, 10, 400, 10, 100);
        assertEquals(StrokeEngine.SCROLL_MS, up.duration);
        assertEquals("a scroll waited for the tap before it", 2, phone.gestures.size());
        engine.scroll(10, 400, 1);
        at(phone.only(), 10, 400, 10, 700);
        engine.scroll(10, 100, -1);
        assertEquals("a scroll off the top of the screen was sent", 3, phone.gestures.size());

        // A tap while a finger is down: Android cancels the finger's gesture for it, and the finger is forgotten.
        while (!phone.playing.isEmpty()) phone.played(true);
        engine.down(1, 50, 50, 0);
        phone.played(true);
        assertEquals(1, engine.held());
        engine.click(60, 60);
        assertEquals(0, engine.held());
        engine.move(1, 70, 70, 16);
        assertEquals("a finger the tap cancelled was moved", 60f, phone.only().fromX(), 0f);

        StrokeEngine seven = whole();
        seven.click(1, 2);
        at(phone.only(), 1, 2, 1, 2);
    }

    // What Android is given: a part that goes on with a finger continues the stroke made for the part before it.
    @Test @Config(sdk = 33) public void segmentsBecomeAndroidStrokes() {
        StrokeEngine engine = live();
        StrokeEngine.Strokes strokes = new StrokeEngine.Strokes();
        engine.down(1, 100, 200, 0);
        android.accessibilityservice.GestureDescription first = strokes.gesture(phone.last());
        assertEquals(1, first.getStrokeCount());
        assertTrue(first.getStroke(0).willContinue());
        phone.played(true);
        engine.move(1, 110, 210, 16);
        phone.played(true);
        android.accessibilityservice.GestureDescription second = strokes.gesture(phone.gestures.get(1));
        assertEquals(first.getStroke(0).getId(), second.getStroke(0).getContinuedStrokeId());
        assertEquals(16, second.getStroke(0).getDuration());
        engine.up(1, 110, 210, 40);
        android.accessibilityservice.GestureDescription third = strokes.gesture(phone.last());
        assertEquals(second.getStroke(0).getId(), third.getStroke(0).getContinuedStrokeId());
        assertFalse(third.getStroke(0).willContinue());
        assertNull("a part that goes on with a stroke Android was never given", strokes.gesture(phone.last()));
    }
}
