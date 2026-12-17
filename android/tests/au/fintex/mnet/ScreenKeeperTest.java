package au.fintex.mnet;

import java.util.ArrayList;
import java.util.List;

// When Mnet keeps this phone's screen on. Only while a viewer who came in
// without asking, or came back, is viewing; it lets go when they go away, leave
// or lose access, on Stop and when sharing ends. A question for the person here
// turns a dark screen on for a moment, never longer. Every hold has a time
// limit and is renewed while the viewer stays, so a missed release ends by
// itself. Plain JVM, with the lock and the timer given.
public final class ScreenKeeperTest {
    static void yes(boolean ok, String what) { if (!ok) throw new AssertionError(what); }

    static final class FakeLock implements ScreenKeeper.Lock {
        boolean on, held;
        long until = -1, now;
        final List<String> calls = new ArrayList<>();
        public void hold(long ms) { held = true; on = true; until = now + ms; calls.add("hold " + ms); }
        public void release() { held = false; until = -1; calls.add("release"); }
        public boolean screenOn() { return on; }
        // Android lets go of a timed hold when its time is up.
        void advance(long ms) { now += ms; if (held && now >= until) { held = false; until = -1; } }
    }

    static final class FakeTimer implements ScreenKeeper.Timer {
        final List<Runnable> due = new ArrayList<>();
        final List<Long> delays = new ArrayList<>();
        public void after(long ms, Runnable r) { due.add(r); delays.add(ms); }
        public void cancel(Runnable r) { int i; while ((i = due.indexOf(r)) >= 0) { due.remove(i); delays.remove(i); } }
        void fire() { List<Runnable> now = new ArrayList<>(due); due.clear(); delays.clear(); for (Runnable r : now) r.run(); }
    }

    public static void main(String[] args) {
        // Nothing is held until a viewer who may be alone with the phone is here.
        FakeLock lock = new FakeLock();
        FakeTimer timer = new FakeTimer();
        ScreenKeeper keeper = new ScreenKeeper(lock, timer);
        yes(!lock.held && lock.calls.isEmpty() && timer.due.isEmpty(), "held before anyone is viewing");
        keeper.letGo();
        yes(!lock.held && !keeper.keeping(), "letting go of nothing holds nothing");

        // A viewer let in without asking: the screen comes on and stays on, within a time limit.
        keeper.keep();
        yes(lock.held && lock.on && keeper.keeping(), "not held for a viewer let in without asking");
        yes(lock.calls.get(lock.calls.size() - 1).equals("hold " + ScreenKeeper.HOLD_MS), "held without a time limit");
        yes(ScreenKeeper.HOLD_MS > 0 && ScreenKeeper.HOLD_MS <= 10 * 60_000L, "a hold longer than 10 minutes: " + ScreenKeeper.HOLD_MS);
        yes(timer.due.size() == 1 && timer.delays.get(0) < ScreenKeeper.HOLD_MS, "not renewed before the hold runs out");

        // Renewed while they stay: an hour of viewing keeps the screen on all the way.
        for (int i = 0; i < 20; i++) {
            lock.advance(ScreenKeeper.RENEW_MS);
            yes(lock.held, "the screen went off while the viewer stayed, after " + (i + 1) + " renewals");
            timer.fire();
        }
        yes(timer.due.size() == 1, "renewals pile up: " + timer.due.size());

        // Keep twice (Always allow, then the same viewer comes back): one renewal, not two.
        keeper.keep();
        yes(timer.due.size() == 1, "two renewals for one viewer");

        // They go away, leave or lose access: it lets go at once, and a renewal already due does nothing.
        Runnable late = timer.due.get(0);
        keeper.letGo();
        yes(!lock.held && !keeper.keeping(), "still held after the viewer left");
        yes(timer.due.isEmpty(), "a renewal is still waiting after the viewer left");
        int before = lock.calls.size();
        late.run();
        yes(!lock.held && lock.calls.size() == before, "a late renewal held the screen again");

        // A renewal that never comes (a missed release, a stopped service): Android lets go by itself.
        FakeLock alone = new FakeLock();
        FakeTimer stopped = new FakeTimer();
        ScreenKeeper orphan = new ScreenKeeper(alone, stopped);
        orphan.keep();
        stopped.due.clear();
        alone.advance(ScreenKeeper.HOLD_MS);
        yes(!alone.held, "a hold that is never renewed is never let go");

        // A question for the person here, with the screen off: on for a moment so the notice is seen.
        FakeLock dark = new FakeLock();
        FakeTimer t2 = new FakeTimer();
        ScreenKeeper asking = new ScreenKeeper(dark, t2);
        asking.nudge();
        yes(dark.held && dark.calls.get(0).equals("hold " + ScreenKeeper.NUDGE_MS), "a question with the screen off is not shown");
        yes(ScreenKeeper.NUDGE_MS > 0 && ScreenKeeper.NUDGE_MS <= 15_000L, "a question holds the screen too long: " + ScreenKeeper.NUDGE_MS);
        yes(t2.due.isEmpty() && !asking.keeping(), "a question's moment is renewed");
        dark.advance(ScreenKeeper.NUDGE_MS);
        yes(!dark.held, "a question's moment never ends");

        // With the screen already on, a question changes nothing.
        FakeLock lit = new FakeLock();
        lit.on = true;
        new ScreenKeeper(lit, new FakeTimer()).nudge();
        yes(lit.calls.isEmpty(), "a question with the screen on holds it");

        // While a viewer keeps it on, a question never shortens that hold.
        FakeLock both = new FakeLock();
        FakeTimer t3 = new FakeTimer();
        ScreenKeeper k3 = new ScreenKeeper(both, t3);
        k3.keep();
        both.on = false; // the person pressed the power button: the hold still counts
        int n = both.calls.size();
        k3.nudge();
        yes(both.calls.size() == n, "a question replaced the viewer's hold with a short one");

        // A viewer who came in after a question: the full hold, renewed.
        FakeLock after = new FakeLock();
        FakeTimer t4 = new FakeTimer();
        ScreenKeeper k4 = new ScreenKeeper(after, t4);
        k4.nudge();
        k4.keep();
        after.advance(ScreenKeeper.NUDGE_MS + 1);
        yes(after.held && t4.due.size() == 1, "the viewer's hold ended with the question's moment");

        // What the person is told before relying on Always allow, per Android version: measured with a
        // PIN on stock Android 13 to 16 (December 2026), and Android's own note that from Android 15
        // QPR1 on, sharing stops when the screen locks (the Android 15 image measured was older).
        for (int sdk = 33; sdk <= 34; sdk++) {
            String w = ScreenKeeper.whenLocked(sdk);
            yes(w.contains("also when the phone locks"), sdk + ": does not say sharing goes on when it locks: " + w);
            yes(w.contains("lock screen") && w.contains("PIN"), sdk + ": does not say the viewer meets the lock screen: " + w);
            yes(!w.contains("ends"), sdk + ": says sharing ends: " + w);
        }
        for (int sdk = 24; sdk <= 32; sdk++) {
            String w = ScreenKeeper.whenLocked(sdk);
            // Not measured: no promise either way.
            yes(!w.contains("also when the phone locks") && !w.contains("ends when"), sdk + ": claims what was not measured: " + w);
            yes(w.contains("Some phones also stop it when they lock"), sdk + ": does not say some phones stop: " + w);
        }
        String fifteen = ScreenKeeper.whenLocked(35);
        yes(fifteen.contains("Android 15") && fifteen.contains("screen sharing ends when the phone locks"), "35: does not say updated Android 15 ends sharing on lock: " + fifteen);
        for (int sdk : new int[]{35, 36, 37, 40}) {
            String w = ScreenKeeper.whenLocked(sdk);
            yes(sdk == 35 || w.contains("Android ends screen sharing when it locks"), sdk + ": does not say sharing ends when it locks: " + w);
            yes(w.contains("keeps the screen on"), sdk + ": does not say what Mnet does about it: " + w);
            yes(w.contains("starts sharing again"), sdk + ": does not say what brings it back: " + w);
            yes(!w.contains("also when the phone locks"), sdk + ": says sharing goes on: " + w);
        }
        for (int sdk = 24; sdk <= 40; sdk++) {
            String w = ScreenKeeper.whenLocked(sdk);
            // Mnet never unlocks the phone, and the person is told when sharing stops.
            yes(!w.toLowerCase(java.util.Locale.ROOT).contains("mnet unlocks") && !w.contains("bypass"), sdk + ": claims Mnet unlocks: " + w);
            yes(w.contains("Mnet tells you"), sdk + ": does not say the person is told when sharing stops: " + w);
            yes(w.length() <= 330, sdk + ": too long for the page's note: " + w.length());
        }
        yes(ScreenKeeper.whenLocked(34).contains("Some phones stop sharing when they lock"), "promises more than was measured");

        System.out.println("PASS ScreenKeeperTest");
    }
}
