package au.fintex.mnet;

/**
 * Keeps this phone's screen on for a viewer who may be alone with it: one let
 * in without asking (Always allow) or one who came back after going away. A
 * sleeping screen shows the viewer nothing, and a phone that locks may end
 * sharing. Nothing else holds the screen: a viewer someone here allowed has that
 * person at the phone.
 *
 * Every hold has a time limit and is renewed while the viewer stays, so a
 * release that never comes lets go by itself; Android also lets go when Mnet's
 * process ends. A question for the person here turns a dark screen on for a
 * moment so its notice is seen, never longer. Plain Java: HostSessionService
 * gives it Android's wake lock and a main-thread timer (ScreenKeeperTest).
 */
final class ScreenKeeper {
    interface Lock {
        /** Turns the screen on if it is off and keeps it on for at most ms, replacing any earlier hold. */
        void hold(long ms);
        /** Lets go now; the screen then sleeps as it would have. */
        void release();
        boolean screenOn();
    }

    interface Timer {
        void after(long ms, Runnable r);
        void cancel(Runnable r);
    }

    static final long HOLD_MS = 5 * 60_000L;
    static final long RENEW_MS = 4 * 60_000L;
    static final long NUDGE_MS = 10_000L;

    private final Lock lock;
    private final Timer timer;
    private final Runnable renew = this::renew;
    private boolean keeping;

    ScreenKeeper(Lock lock, Timer timer) {
        this.lock = lock;
        this.timer = timer;
    }

    /** A viewer who may be alone with the phone is viewing: on, and kept on while they stay. */
    synchronized void keep() {
        keeping = true;
        lock.hold(HOLD_MS);
        timer.cancel(renew);
        timer.after(RENEW_MS, renew);
    }

    /** They went away, left or lost access, or sharing ended: let go at once. */
    synchronized void letGo() {
        keeping = false;
        timer.cancel(renew);
        lock.release();
    }

    synchronized boolean keeping() {
        return keeping;
    }

    /** A question for the person here: a dark screen comes on for a moment. A viewer's hold is never shortened. */
    synchronized void nudge() {
        if (keeping || lock.screenOn()) return;
        lock.hold(NUDGE_MS);
    }

    /**
     * What Always allow can do when this phone locks, for the page where it is
     * turned on, as measured with a PIN on stock Android 13 to 16 (December
     * 2026): Android 16 ends screen sharing as soon as the phone locks (its
     * reason is the lock screen, also one without a PIN); 13, 14 and the first
     * Android 15 release keep sharing, the viewer is told the screen is off while
     * it is (HostSessionService DARK_WORDS) and sees the lock screen once Mnet
     * turns it on, and with control they can open the PIN pad and type the PIN,
     * which they must know. Android says sharing stops on lock from Android 15
     * QPR1 (December 2024) on, which the version number cannot tell apart, so
     * Android 15 is told the updated behaviour. Earlier versions and other
     * makers' phones were not measured, and are promised nothing either way.
     */
    static String whenLocked(int sdk) {
        String ends = " While someone is viewing, Mnet keeps the screen on so it doesn't lock. Once it locks, Always allow waits until someone here unlocks it and starts sharing again, and Mnet tells you.";
        if (sdk >= 36) return "On this phone, Android ends screen sharing when it locks." + ends;
        if (sdk == 35) return "On Android 15 with its updates from December 2024 on, screen sharing ends when the phone locks." + ends;
        if (sdk >= 33) return "Android keeps screen sharing on for this, also when the phone locks. Mnet turns the screen on for a viewer it lets in, who then sees the lock screen: with control, they can unlock it only by typing your PIN. After a restart, start sharing again here. Some phones stop sharing when they lock, and Mnet tells you.";
        return "Android keeps screen sharing on for this. After a restart, start it again here. Some phones also stop it when they lock, and Mnet tells you.";
    }

    private synchronized void renew() {
        if (!keeping) return;
        lock.hold(HOLD_MS);
        timer.after(RENEW_MS, renew);
    }
}
