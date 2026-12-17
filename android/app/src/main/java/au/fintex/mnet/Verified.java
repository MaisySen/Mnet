package au.fintex.mnet;

/**
 * When the person last confirmed it is them with a fingerprint, face or the
 * phone's PIN, pattern or password. The host trusts "user verified" to let a
 * viewer in without asking, so it is true only within 60 seconds of a real
 * confirmation. The time lives in this process's memory only: no Intent,
 * saved state or file can set it. Only UserCheck's success callback does.
 * Times are SystemClock.elapsedRealtime(), which never goes back.
 */
final class Verified {
    private Verified() {}

    static final long WINDOW_MS = 60_000;
    private static long at;
    private static boolean ever;

    static synchronized void succeeded(long elapsedNow) {
        if (!ever || elapsedNow > at) at = elapsedNow;
        ever = true;
    }

    static synchronized boolean fresh(long elapsedNow) {
        long age = elapsedNow - at;
        return ever && age >= 0 && age < WINDOW_MS;
    }

    /** What a dial says: true only for a dial whose page asked for the confirmation, while it counts. */
    static boolean forDial(boolean asked, long elapsedNow) {
        return asked && fresh(elapsedNow);
    }

    static synchronized void forget() {
        ever = false;
        at = 0;
    }
}
