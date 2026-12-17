package au.fintex.mnet;

// When a fingerprint, face or PIN confirmation still counts. A viewer tells a
// host "user verified" only within 60 seconds of a real confirmation; nothing
// else can make it true. Plain JVM, with the clock given.
public final class VerifiedTest {
    static void yes(boolean ok, String what) { if (!ok) throw new AssertionError(what); }

    public static void main(String[] args) {
        Verified.forget();
        yes(!Verified.fresh(0), "never confirmed");
        yes(!Verified.fresh(1_000_000), "never confirmed, later");

        Verified.succeeded(10_000);
        yes(Verified.fresh(10_000), "at once");
        yes(Verified.fresh(69_999), "59.999 seconds later");
        yes(!Verified.fresh(70_000), "60 seconds later it no longer counts");
        yes(!Verified.fresh(9_999), "a clock that went back does not make it count");

        // Each confirmation starts the window again; an older one never extends it.
        Verified.succeeded(100_000);
        Verified.succeeded(50_000);
        yes(Verified.fresh(159_999) && !Verified.fresh(160_000), "the newest confirmation counts");

        // Asked for one device, used for that one: a page that did not ask passes false.
        yes(Verified.forDial(true, 120_000) && !Verified.forDial(false, 120_000), "only the dial that asked");
        yes(!Verified.forDial(true, 160_000), "a redial after the window passes false");

        Verified.forget();
        yes(!Verified.fresh(100_001), "forgotten");
        System.out.println("PASS user verification counts for 60 seconds after a real confirmation, only for the dial that asked, never after a clock goes back; JVM only");
    }
}
