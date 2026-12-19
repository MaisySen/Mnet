package au.fintex.mnet;

import android.content.Intent;
import android.os.SystemClock;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import android.widget.ImageView;

import org.json.JSONObject;
import org.junit.After;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.Shadows;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;

import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.Assert.*;

// Live touch, Back, Home, Recents, Notifications and typing from the Android
// viewer: what goes to a phone that takes them, and that nothing else does.
@RunWith(RobolectricTestRunner.class) @Config(manifest = Config.NONE, sdk = {24, 33})
public class TouchForwarderTest {

    @After public void tearDown() {
        MnetVpnService.node = null;
    }

    // ---- The forwarder on its own -------------------------------------------

    @Test public void forwardsDownMoveUpWithIds() throws Exception {
        Sent sent = new Sent();
        TouchForwarder f = new TouchForwarder(sent);
        f.geometry(400, 800, 400, 800, 0);
        assertTrue(f.down(0, 10.5f, 20.5f, 1000));
        assertTrue(f.down(1, 100, 200, 1000));
        f.move(0, 30, 40, 1020);
        f.move(1, 110, 210, 1020);
        f.up(1, 120, 220, 1040);
        f.move(0, 50, 60, 1040);
        f.up(0, 50, 60, 1060);
        sent.is(
                pointer("down", 0, 10, 20, 400, 800),
                pointer("down", 1, 100, 200, 400, 800),
                pointer("move", 0, 30, 40, 400, 800),
                pointer("move", 1, 110, 210, 400, 800),
                pointer("up", 1, 120, 220, 400, 800),
                pointer("move", 0, 50, 60, 400, 800),
                pointer("up", 0, 50, 60, 400, 800));
        assertEquals(0, f.held());
        // Nothing for a finger that is not down.
        f.move(3, 1, 1, 1100);
        f.up(3, 1, 1, 1100);
        assertEquals(7, sent.size());
        // Ten fingers at most: an eleventh is ignored, and so is all it does.
        for (int id = 0; id < TouchForwarder.MAX_POINTERS; id++) assertTrue(f.down(id, id, id, 2000));
        assertFalse(f.down(10, 50, 50, 2000));
        f.move(10, 60, 60, 2100);
        f.up(10, 60, 60, 2100);
        assertEquals(17, sent.size());
        // Android cancelled the gesture: every finger lets go, and nothing follows for them.
        f.cancel(2200);
        assertEquals(27, sent.size());
        for (int id = 0; id < TouchForwarder.MAX_POINTERS; id++) {
            JSONObject c = sent.get(17 + id);
            assertEquals("cancel", c.getString("action"));
            assertEquals(id, c.getInt("id"));
        }
        f.move(0, 70, 70, 2300);
        f.up(0, 70, 70, 2300);
        assertEquals(27, sent.size());
        assertEquals(0, f.held());
    }

    @Test public void coalescesMovesTo60PerSecond() throws Exception {
        Sent sent = new Sent();
        TouchForwarder f = new TouchForwarder(sent);
        f.geometry(1000, 1000, 1000, 1000, 0);
        f.down(0, 0, 0, 1000);
        // Within 1/60 s of the down: held back, the newest point winning.
        f.move(0, 1, 1, 1001);
        f.move(0, 2, 2, 1005);
        assertEquals(1, sent.size());
        assertEquals(1000 + TouchForwarder.MOVE_MS, f.nextAt());
        f.tick(1010);
        assertEquals(1, sent.size());
        f.tick(1000 + TouchForwarder.MOVE_MS);
        assertEquals(2, sent.size());
        sent.at(1, pointer("move", 0, 2, 2, 1000, 1000));
        // Held back again, then the finger lifts: the up carries the final point, and the
        // point that was held back is not sent after it.
        f.move(0, 3, 3, 1020);
        f.move(0, 4, 4, 1030);
        f.up(0, 5, 5, 1032);
        assertEquals(3, sent.size());
        sent.at(2, pointer("up", 0, 5, 5, 1000, 1000));
        f.tick(1100);
        assertEquals(3, sent.size());
        assertEquals(Long.MAX_VALUE, f.nextAt());
        // A finger dragged for a second, a point every 4 ms: at most 60 moves, never two
        // within 1/60 s, and the last point it reached is sent.
        Sent drag = new Sent();
        TouchForwarder g = new TouchForwarder(drag);
        g.geometry(1000, 1000, 1000, 1000, 0);
        g.down(4, 0, 500, 5000);
        List<Long> times = new ArrayList<>();
        for (long t = 5004; t <= 6000; t += 4) {
            int before = drag.size();
            g.move(4, (t - 5000) / 2f, 500, t);
            g.tick(t);
            if (drag.size() > before) times.add(t);
        }
        g.tick(6100);
        int moves = drag.size() - 1;
        assertTrue("moves in a second: " + moves, moves <= 60 && moves >= 50);
        for (int i = 1; i < times.size(); i++) {
            assertTrue("two moves within 1/60 s", times.get(i) - times.get(i - 1) >= TouchForwarder.MOVE_MS);
        }
        assertEquals(500, drag.get(drag.size() - 1).getInt("x"));
        // Each finger has its own allowance.
        Sent two = new Sent();
        TouchForwarder h = new TouchForwarder(two);
        h.geometry(1000, 1000, 1000, 1000, 0);
        h.down(0, 10, 10, 7000);
        h.down(1, 20, 20, 7000);
        h.move(0, 11, 11, 7020);
        h.move(1, 21, 21, 7020);
        assertEquals(4, two.size());
    }

    // The phone lets go of a finger it has not heard of for two seconds: a finger held
    // still says where it is again every second, and one that moves need not.
    @Test public void aFingerHeldStillSaysWhereItIsEverySecond() throws Exception {
        Sent sent = new Sent();
        TouchForwarder f = new TouchForwarder(sent);
        f.geometry(500, 500, 500, 500, 0);
        f.down(2, 100, 100, 1000);
        assertEquals(1000 + TouchForwarder.HELD_MS, f.nextAt());
        f.tick(1999);
        assertEquals(1, sent.size());
        f.tick(2000);
        sent.at(1, pointer("move", 2, 100, 100, 500, 500));
        assertEquals(3000, f.nextAt());
        f.move(2, 120, 100, 2500);
        assertEquals(3500, f.nextAt());
        f.tick(3000);
        assertEquals(3, sent.size());
        f.tick(3500);
        sent.at(3, pointer("move", 2, 120, 100, 500, 500));
        f.up(2, 120, 100, 3600);
        assertEquals(Long.MAX_VALUE, f.nextAt());
    }

    // Through the picture's own size as it is fitted in its view, bars and all, as a
    // tap always was: the video's surface is the video's shape, a still is letterboxed.
    @Test public void mapsThroughVideoSize() throws Exception {
        Sent sent = new Sent();
        TouchForwarder f = new TouchForwarder(sent);
        // The video's surface, kept to the video's shape: 360 by 800 for 720 by 1600.
        f.geometry(360, 800, 720, 1600, 0);
        assertTrue(f.down(0, 180, 400, 1000));
        f.up(0, 359.9f, 799.9f, 1010);
        sent.is(pointer("down", 0, 360, 800, 720, 1600), pointer("up", 0, 719, 1599, 720, 1600));
        // The same video in a square view: bars beside it. A finger on a bar starts nothing.
        f.geometry(400, 400, 720, 1600, 2000);
        assertFalse(f.down(0, 50, 200, 2000));
        assertEquals(2, sent.size());
        assertTrue(f.down(0, 200, 200, 2000));
        sent.at(2, pointer("down", 0, 360, 800, 720, 1600));
        // Dragged off the picture it stays on the edge.
        f.move(0, 500, 200, 2020);
        sent.at(3, pointer("move", 0, 719, 800, 720, 1600));
        f.move(0, 200, -50, 2040);
        sent.at(4, pointer("move", 0, 360, 0, 720, 1600));
        // The picture changed under the finger (the phone turned): it lets go.
        f.geometry(400, 400, 1600, 720, 2060);
        sent.at(5, pointer("cancel", 0, 360, 0, 720, 1600));
        f.move(0, 200, 200, 2080);
        assertEquals(6, sent.size());
        // No picture yet: nothing.
        TouchForwarder none = new TouchForwarder(sent);
        none.geometry(400, 400, 0, 0, 0);
        assertFalse(none.down(0, 10, 10, 0));
        assertNull(TouchForwarder.toFrame(10, 10, 400, 400, 0, 0));
        float[] at = TouchForwarder.toFrame(200, 200, 400, 400, 720, 1600);
        assertEquals(360, at[0], 0.01);
        assertEquals(800, at[1], 0.01);
    }

    // ---- The viewer page ----------------------------------------------------

    // A phone that says nothing about its inputs (Mnet 0.11.0) gets a click for a
    // completed tap, as before: no live touch, no navigation, no typing.
    @Test public void tapsOnlyWithoutInputs() throws Exception {
        Page p = open("");
        try {
            p.control("allowed");
            ImageView screen = p.screen();
            touch(screen, MotionEvent.ACTION_DOWN, 200, 200);
            p.waitFor(0);
            Pages.idle();
            touch(screen, MotionEvent.ACTION_UP, 200, 200);
            p.waitFor(1);
            JSONObject click = new JSONObject(p.viewer.input.get(0));
            assertEquals("click", click.getString("action"));
            assertEquals(200, click.getInt("x"));
            assertFalse("an older phone is sent what it always was: " + click, click.has("fw") || click.has("id"));
            // A drag is no tap, and is not sent either.
            touch(screen, MotionEvent.ACTION_DOWN, 100, 100);
            later(20);
            touch(screen, MotionEvent.ACTION_MOVE, 100, 300);
            later(20);
            touch(screen, MotionEvent.ACTION_UP, 100, 300);
            later(1500);
            p.settle(1);
            for (String name : new String[]{"Back", "Home", "Recents", "Notifications", "Keyboard"}) {
                View b = p.button(name);
                assertTrue(name + " shows for a phone that does not take it", b == null || !Pages.visible(b));
            }
        } finally {
            p.close();
        }
    }

    @Test public void navBarSendsBackHomeRecents() throws Exception {
        Page p = open("touch,nav");
        try {
            p.control("allowed");
            for (String name : new String[]{"Back", "Home", "Recents", "Notifications"}) {
                View b = p.button(name);
                assertNotNull(name, b);
                assertTrue(name + " is not shown", Pages.visible(b));
                b.performClick();
            }
            p.waitFor(4);
            assertEquals(nav("back"), new JSONObject(p.viewer.input.get(0)).toString());
            assertEquals(nav("home"), new JSONObject(p.viewer.input.get(1)).toString());
            assertEquals(nav("recents"), new JSONObject(p.viewer.input.get(2)).toString());
            assertEquals(nav("notifications"), new JSONObject(p.viewer.input.get(3)).toString());
            // This phone takes no typing: no keyboard, and the page says so.
            View keyboard = p.button("Keyboard");
            assertTrue(keyboard == null || !Pages.visible(keyboard));
            String line = ((android.widget.TextView) Pages.field(p.a, "controlStatus")).getText().toString();
            assertTrue(line, line.contains("Typing is not available"));
            // Control taken back: the bar goes, and a late press sends nothing.
            p.control("revoked");
            View back = p.button("Back");
            assertFalse(Pages.visible(back));
            back.performClick();
            p.settle(4);
        } finally {
            p.close();
        }
    }

    @Test public void keyboardSendsTextEnterBackspace() throws Exception {
        Page p = open("touch,nav,text");
        try {
            p.control("allowed");
            View keyboard = p.button("Keyboard");
            assertNotNull(keyboard);
            assertTrue(Pages.visible(keyboard));
            android.widget.EditText keys = p.keys();
            keyboard.performClick();
            Pages.idle();
            assertTrue("the keyboard's field has no focus", keys.hasFocus());
            android.view.inputmethod.InputMethodManager imm = (android.view.inputmethod.InputMethodManager) p.a.getSystemService(android.content.Context.INPUT_METHOD_SERVICE);
            assertTrue("no soft keyboard", Shadows.shadowOf(imm).isSoftInputVisible());
            EditorInfo info = new EditorInfo();
            InputConnection ic = keys.onCreateInputConnection(info);
            assertNotNull(ic);
            assertTrue("a full-screen keyboard would cover the picture", (info.imeOptions & EditorInfo.IME_FLAG_NO_EXTRACT_UI) != 0);
            assertTrue("suggestions hold letters back", (info.inputType & android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS) != 0);
            ic.commitText("Hi", 1);
            p.waitFor(1);
            assertEquals("", keys.getText().toString());
            ic.sendKeyEvent(new KeyEvent(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_ENTER));
            ic.sendKeyEvent(new KeyEvent(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_ENTER));
            ic.performEditorAction(EditorInfo.IME_ACTION_DONE);
            ic.deleteSurroundingText(1, 0);
            ic.sendKeyEvent(new KeyEvent(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_DEL));
            ic.sendKeyEvent(new KeyEvent(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_DEL));
            p.waitFor(5);
            // A word being composed stays here until it is finished, and goes once.
            ic.setComposingText("wor", 1);
            ic.setComposingText("word", 1);
            p.settle(5);
            ic.finishComposingText();
            p.waitFor(6);
            ic.setComposingText("ab", 1);
            ic.commitText("abc", 1);
            p.waitFor(7);
            // A line break is Enter; long text goes in parts the phone takes.
            ic.commitText("one\ntwo", 1);
            p.waitFor(10);
            StringBuilder longer = new StringBuilder();
            for (int i = 0; i < 2500; i++) longer.append((char) ('a' + i % 26));
            ic.commitText(longer, 1);
            p.waitFor(13);
            List<String> sent = new ArrayList<>();
            for (String json : p.viewer.input) sent.add(new JSONObject(json).toString());
            assertEquals(text("Hi"), sent.get(0));
            assertEquals(key("enter"), sent.get(1));
            assertEquals(key("enter"), sent.get(2));
            assertEquals(key("backspace"), sent.get(3));
            assertEquals(key("backspace"), sent.get(4));
            assertEquals(text("word"), sent.get(5));
            assertEquals(text("abc"), sent.get(6));
            assertEquals(text("one"), sent.get(7));
            assertEquals(key("enter"), sent.get(8));
            assertEquals(text("two"), sent.get(9));
            StringBuilder joined = new StringBuilder();
            for (int i = 10; i < 13; i++) {
                String part = new JSONObject(sent.get(i)).getString("text");
                assertTrue(part.length() <= RemoteKeys.MAX_TEXT);
                joined.append(part);
            }
            assertEquals(longer.toString(), joined.toString());
            p.settle(13);
            // Back closes the keyboard, and Keyboard opens and closes it.
            keys.onKeyPreIme(KeyEvent.KEYCODE_BACK, new KeyEvent(KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_BACK));
            keys.onKeyPreIme(KeyEvent.KEYCODE_BACK, new KeyEvent(KeyEvent.ACTION_UP, KeyEvent.KEYCODE_BACK));
            Pages.idle();
            assertFalse(keys.hasFocus());
            assertFalse(Shadows.shadowOf(imm).isSoftInputVisible());
            keyboard.performClick();
            Pages.idle();
            assertTrue(keys.hasFocus());
            keyboard.performClick();
            Pages.idle();
            assertFalse(keys.hasFocus());
            assertFalse(Shadows.shadowOf(imm).isSoftInputVisible());
            keyboard.performClick();
            Pages.idle();
            assertTrue(Shadows.shadowOf(imm).isSoftInputVisible());
            p.settle(13);
            // Control taken back: the keyboard goes, and what is typed after goes nowhere.
            p.control("revoked");
            assertFalse(keys.hasFocus());
            assertFalse(Shadows.shadowOf(imm).isSoftInputVisible());
            assertFalse(Pages.visible(keyboard));
            ic.commitText("late", 1);
            ic.deleteSurroundingText(1, 0);
            p.settle(13);
        } finally {
            p.close();
        }
    }

    @Test public void nothingSentWithoutControl() throws Exception {
        Page p = open("touch,nav,text");
        try {
            ImageView screen = p.screen();
            for (String state : new String[]{"available", "pending", "allowed", "paused", "revoked"}) {
                if ("allowed".equals(state)) {
                    // Allowed and then paused: the page's controls are from allowed, nothing goes once paused.
                    p.control("allowed");
                    continue;
                }
                p.control(state);
                touch(screen, MotionEvent.ACTION_DOWN, 200, 200);
                later(20);
                touch(screen, MotionEvent.ACTION_MOVE, 220, 260);
                later(20);
                touch(screen, MotionEvent.ACTION_UP, 220, 260);
                for (String name : new String[]{"Back", "Home", "Recents", "Notifications", "Keyboard"}) {
                    View b = p.button(name);
                    assertNotNull(name, b);
                    assertFalse(name + " shows while control is " + state, Pages.visible(b));
                    b.performClick();
                }
                InputConnection ic = p.keys().onCreateInputConnection(new EditorInfo());
                ic.commitText("x", 1);
                ic.deleteSurroundingText(1, 0);
                ic.performEditorAction(EditorInfo.IME_ACTION_DONE);
                later(1500);
                p.settle(0);
            }
        } finally {
            p.close();
        }
    }

    // A drag on the picture drives the other phone; the page under it does not scroll.
    // Two fingers go with their own ids.
    @Test public void liveTouchGoesThroughThePageWithoutScrollingIt() throws Exception {
        Page p = open("touch,nav,text");
        try {
            p.control("allowed");
            // The chat open: the page is taller than its viewport, so a drag could scroll it.
            for (View v : Pages.all(p.a.findViewById(android.R.id.content))) {
                if (v instanceof android.widget.Button && "Open session chat".contentEquals(((android.widget.Button) v).getText())) v.performClick();
            }
            // The window lays the page out first; a layout during the drag would move the
            // picture under the finger, and that lets go of it (aHeldFingerLetsGo...).
            Pages.idle();
            ViewGroup root = (ViewGroup) ((ViewGroup) p.a.findViewById(android.R.id.content)).getChildAt(0);
            root.measure(View.MeasureSpec.makeMeasureSpec(390, View.MeasureSpec.EXACTLY), View.MeasureSpec.makeMeasureSpec(640, View.MeasureSpec.EXACTLY));
            root.layout(0, 0, 390, 640);
            android.widget.ScrollView viewport = null;
            for (int i = 0; i < root.getChildCount(); i++) if (root.getChildAt(i) instanceof android.widget.ScrollView) viewport = (android.widget.ScrollView) root.getChildAt(i);
            assertNotNull(viewport);
            assertTrue("the page cannot scroll", viewport.getChildAt(0).getHeight() > viewport.getHeight());
            ImageView screen = p.screen();
            android.graphics.Rect bounds = new android.graphics.Rect();
            screen.getDrawingRect(bounds);
            root.offsetDescendantRectToMyCoords(screen, bounds);
            float x = bounds.exactCenterX(), y = bounds.exactCenterY();
            assertTrue(y > viewport.getTop() && y < viewport.getBottom());
            int scrolled = viewport.getScrollY();
            float[] ys = {0, 40, 120, 200};
            for (int i = 0; i < 4; i++) {
                int action = new int[]{MotionEvent.ACTION_DOWN, MotionEvent.ACTION_MOVE, MotionEvent.ACTION_MOVE, MotionEvent.ACTION_UP}[i];
                long now = SystemClock.uptimeMillis();
                MotionEvent e = MotionEvent.obtain(now, now, action, x, y - ys[i], 0);
                root.dispatchTouchEvent(e);
                e.recycle();
                later(30);
            }
            p.waitFor(4);
            assertEquals(scrolled, viewport.getScrollY());
            String[] actions = {"down", "move", "move", "up"};
            for (int i = 0; i < 4; i++) {
                JSONObject e = new JSONObject(p.viewer.input.get(i));
                assertEquals("pointer", e.getString("kind"));
                assertEquals(actions[i], e.getString("action"));
                assertEquals(0, e.getInt("id"));
                assertEquals(400, e.getInt("fw"));
                assertEquals(400, e.getInt("fh"));
            }
            assertTrue(new JSONObject(p.viewer.input.get(3)).getInt("y") < new JSONObject(p.viewer.input.get(0)).getInt("y"));
            // Two fingers, through the picture's own view.
            screen.layout(0, 0, 400, 400);
            int[] ids = {0, 1};
            fingers(screen, MotionEvent.ACTION_DOWN, ids, new float[][]{{100, 100}}, 1);
            later(30);
            fingers(screen, MotionEvent.ACTION_POINTER_DOWN | (1 << MotionEvent.ACTION_POINTER_INDEX_SHIFT), ids, new float[][]{{100, 100}, {300, 300}}, 2);
            later(30);
            fingers(screen, MotionEvent.ACTION_MOVE, ids, new float[][]{{90, 90}, {310, 310}}, 2);
            later(30);
            fingers(screen, MotionEvent.ACTION_POINTER_UP | (1 << MotionEvent.ACTION_POINTER_INDEX_SHIFT), ids, new float[][]{{90, 90}, {310, 310}}, 2);
            later(30);
            fingers(screen, MotionEvent.ACTION_UP, ids, new float[][]{{90, 90}}, 1);
            p.waitFor(10);
            List<String> got = new ArrayList<>();
            for (int i = 4; i < 10; i++) {
                JSONObject e = new JSONObject(p.viewer.input.get(i));
                got.add(e.getString("action") + " " + e.getInt("id") + " " + e.getInt("x") + "," + e.getInt("y"));
            }
            assertEquals(java.util.Arrays.asList("down 0 100,100", "down 1 300,300", "move 0 90,90", "move 1 310,310", "up 1 310,310", "up 0 90,90"), got);
        } finally {
            p.close();
        }
    }

    // A finger is never left down on the other phone: control taken back, the page
    // turning, the picture changing size or the page going to the background each let
    // go of it, and a finger held still is kept down by saying where it is each second.
    @Test public void aHeldFingerLetsGoWhenControlOrThePageChanges() throws Exception {
        Page p = open("touch,nav,text");
        try {
            p.control("allowed");
            ImageView screen = p.screen();
            touch(screen, MotionEvent.ACTION_DOWN, 200, 200);
            p.waitFor(1);
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(Duration.ofMillis(1100));
            p.waitFor(2);
            JSONObject again = new JSONObject(p.viewer.input.get(1));
            assertEquals("move", again.getString("action"));
            assertEquals(200, again.getInt("x"));
            // The host's word that it still takes touch leaves the finger down.
            p.control("allowed");
            p.settle(2);
            p.control("revoked");
            p.waitFor(3);
            assertEquals("cancel", new JSONObject(p.viewer.input.get(2)).getString("action"));
            touch(screen, MotionEvent.ACTION_MOVE, 220, 220);
            touch(screen, MotionEvent.ACTION_UP, 220, 220);
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(Duration.ofMillis(2500));
            p.settle(3);
        } finally {
            p.close();
        }
        for (String how : new String[]{"rotate", "resize", "pause"}) {
            Page q = open("touch");
            try {
                q.control("allowed");
                ImageView screen = q.screen();
                touch(screen, MotionEvent.ACTION_DOWN, 200, 200);
                q.waitFor(1);
                if ("rotate".equals(how)) {
                    android.content.res.Configuration turned = new android.content.res.Configuration(q.a.getResources().getConfiguration());
                    turned.orientation = android.content.res.Configuration.ORIENTATION_LANDSCAPE;
                    turned.screenWidthDp = 740;
                    turned.screenHeightDp = 360;
                    q.a.onConfigurationChanged(turned);
                } else if ("resize".equals(how)) {
                    frame(q.callbacks.get(), 800, 400);
                } else {
                    q.controller.pause();
                }
                Pages.idle();
                q.waitFor(2);
                assertEquals(how, "cancel", new JSONObject(q.viewer.input.get(1)).getString("action"));
                if ("pause".equals(how)) q.controller.resume();
                touch(screen, MotionEvent.ACTION_UP, 200, 200);
                later(100);
                q.settle(2);
            } finally {
                q.close();
            }
        }
    }

    // Ending the page lets go of the finger first, then stops the thread input goes out on.
    @Test public void inputStopsWithThePage() throws Exception {
        Page p = open("touch");
        p.control("allowed");
        touch(p.screen(), MotionEvent.ACTION_DOWN, 200, 200);
        p.waitFor(1);
        p.close();
        p.waitFor(2);
        assertEquals("cancel", new JSONObject(p.viewer.input.get(1)).getString("action"));
        java.util.concurrent.ExecutorService input = (java.util.concurrent.ExecutorService) Pages.field(p.a, "input");
        assertTrue(input.isShutdown());
        assertTrue(input.awaitTermination(5, TimeUnit.SECONDS));
        later(3000);
        p.settle(2);
    }

    // ---- Fixtures -----------------------------------------------------------

    private static final class Sent implements TouchForwarder.Sink {
        final List<String> json = new ArrayList<>();
        @Override public void send(String json, boolean move) { this.json.add(json); }
        int size() { return json.size(); }
        JSONObject get(int i) throws Exception { return new JSONObject(json.get(i)); }
        void at(int i, String expected) throws Exception {
            assertTrue("only " + json.size() + " sent: " + json, i < json.size());
            assertEquals(new JSONObject(expected).toString(), get(i).toString());
        }
        void is(String... expected) throws Exception {
            assertEquals(json.toString(), expected.length, json.size());
            for (int i = 0; i < expected.length; i++) at(i, expected[i]);
        }
    }

    private static String pointer(String action, int id, int x, int y, int fw, int fh) throws Exception {
        return new JSONObject().put("kind", "pointer").put("id", id).put("x", x).put("y", y).put("button", "left")
                .put("action", action).put("fw", fw).put("fh", fh).toString();
    }

    private static String nav(String key) throws Exception {
        return new JSONObject().put("kind", "nav").put("key", key).toString();
    }

    private static String key(String key) throws Exception {
        return new JSONObject().put("kind", "key").put("key", key).toString();
    }

    private static String text(String text) throws Exception {
        return new JSONObject().put("kind", "key").put("text", text).toString();
    }

    private static final class Page {
        ActivityController<ViewerActivity> controller;
        ViewerActivity a;
        final mobile.SessionViewer viewer = new mobile.SessionViewer();
        final AtomicReference<mobile.ViewerCallbacks> callbacks = new AtomicReference<>();
        final AtomicReference<mobile.ControlCallbacks> controls = new AtomicReference<>();

        void control(String state) {
            viewer.controlState = state;
            controls.get().onControl("{\"state\":\"" + state + "\"}");
            Pages.idle();
        }

        ImageView screen() throws Exception {
            ImageView screen = (ImageView) Pages.field(a, "screen");
            screen.layout(0, 0, 400, 400);
            return screen;
        }

        android.widget.EditText keys() throws Exception {
            return (android.widget.EditText) Pages.field(a, "keys");
        }

        View button(String label) {
            for (View v : Pages.all(a.findViewById(android.R.id.content))) {
                if (v.getContentDescription() != null && label.contentEquals(v.getContentDescription())) return v;
            }
            return null;
        }

        // Input is sent off the main thread: waits until this many have gone.
        void waitFor(int count) throws Exception {
            long end = System.nanoTime() + TimeUnit.SECONDS.toNanos(5);
            while (viewer.input.size() < count && System.nanoTime() < end) Thread.sleep(1);
            assertEquals(viewer.input.toString(), count, viewer.input.size());
        }

        // Nothing more than this many arrives.
        void settle(int count) throws Exception {
            Thread.sleep(60);
            assertEquals(viewer.input.toString(), count, viewer.input.size());
        }

        void close() {
            controller.pause().stop().destroy();
            MnetVpnService.node = null;
        }
    }

    private static Page open(String inputs) throws Exception {
        Page p = new Page();
        p.viewer.inputs = inputs;
        MnetVpnService.node = new mobile.Node() {
            @Override public mobile.SessionViewer connectSessionWithControl(String peer, mobile.ViewerCallbacks cb, mobile.ControlCallbacks control) {
                p.callbacks.set(cb);
                p.controls.set(control);
                return p.viewer;
            }
        };
        p.controller = Robolectric.buildActivity(ViewerActivity.class, new Intent().putExtra("peer_ip", "100.64.0.2")
                .putExtra(ViewerActivity.EXTRA_OWNER, "Sam")).setup();
        p.a = p.controller.get();
        @SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate = (ViewerGate<mobile.SessionViewer>) Pages.field(p.a, "viewers");
        long end = System.nanoTime() + TimeUnit.SECONDS.toNanos(5);
        while (gate.current() != p.viewer && System.nanoTime() < end) {
            Pages.idle();
            Thread.sleep(1);
        }
        assertSame(p.viewer, gate.current());
        frame(p.callbacks.get(), 400, 400);
        return p;
    }

    private static void frame(mobile.ViewerCallbacks callbacks, int width, int height) {
        android.graphics.Bitmap bitmap = android.graphics.Bitmap.createBitmap(width, height, android.graphics.Bitmap.Config.ARGB_8888);
        java.io.ByteArrayOutputStream encoded = new java.io.ByteArrayOutputStream();
        bitmap.compress(android.graphics.Bitmap.CompressFormat.JPEG, 80, encoded);
        bitmap.recycle();
        callbacks.onFrame(encoded.toByteArray());
        Pages.idle();
    }

    // The page's clock moves on, with what it has waiting.
    private static void later(long ms) {
        Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(Duration.ofMillis(ms));
    }

    private static void touch(View v, int action, float x, float y) {
        long now = SystemClock.uptimeMillis();
        MotionEvent e = MotionEvent.obtain(now, now, action, x, y, 0);
        v.dispatchTouchEvent(e);
        e.recycle();
    }

    private static void fingers(View v, int action, int[] ids, float[][] at, int count) {
        MotionEvent.PointerProperties[] props = new MotionEvent.PointerProperties[count];
        MotionEvent.PointerCoords[] coords = new MotionEvent.PointerCoords[count];
        for (int i = 0; i < count; i++) {
            props[i] = new MotionEvent.PointerProperties();
            props[i].id = ids[i];
            props[i].toolType = MotionEvent.TOOL_TYPE_FINGER;
            coords[i] = new MotionEvent.PointerCoords();
            coords[i].x = at[i][0];
            coords[i].y = at[i][1];
            coords[i].pressure = 1;
            coords[i].size = 1;
        }
        long now = SystemClock.uptimeMillis();
        MotionEvent e = MotionEvent.obtain(now, now, action, count, props, coords, 0, 0, 1, 1, 0, 0, android.view.InputDevice.SOURCE_TOUCHSCREEN, 0);
        v.dispatchTouchEvent(e);
        e.recycle();
    }
}
