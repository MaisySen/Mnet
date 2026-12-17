package au.fintex.mnet;

import java.util.Calendar;
import java.util.TimeZone;

// When an Always allow ends, the 90 day limit for a person, and how times and
// lengths read. Plain JVM: no Android, no clock but the ones given here.
public final class AlwaysUntilTest {
    static final TimeZone SYDNEY = TimeZone.getTimeZone("Australia/Sydney");
    static final TimeZone UTC = TimeZone.getTimeZone("UTC");

    static long at(TimeZone tz, int y, int month1, int d, int h, int min) {
        Calendar c = Calendar.getInstance(tz);
        c.clear();
        c.set(y, month1 - 1, d, h, min, 0);
        return c.getTimeInMillis();
    }

    static void same(Object want, Object got, String what) {
        if (!String.valueOf(want).equals(String.valueOf(got))) throw new AssertionError(what + ": want " + want + ", got " + got);
    }

    static void yes(boolean ok, String what) { if (!ok) throw new AssertionError(what); }

    public static void main(String[] args) {
        long now = at(SYDNEY, 2026, 12, 15, 9, 41);

        // One hour, today, until I turn it off.
        same(now + 3_600_000L, AlwaysUntil.until(AlwaysUntil.HOUR, true, now, 0, SYDNEY), "one hour");
        same(at(SYDNEY, 2026, 12, 16, 0, 0), AlwaysUntil.until(AlwaysUntil.TODAY, true, now, 0, SYDNEY), "today ends at midnight");
        same(0L, AlwaysUntil.until(AlwaysUntil.OFF, false, now, 0, SYDNEY), "own device: until turned off");
        same(AlwaysUntil.REFUSED, AlwaysUntil.until(AlwaysUntil.OFF, true, now, 0, SYDNEY), "a person always gets an end");
        same(AlwaysUntil.REFUSED, AlwaysUntil.until("forever", false, now, 0, SYDNEY), "unknown choice");
        yes(!AlwaysUntil.choices(true).contains(AlwaysUntil.OFF) && AlwaysUntil.choices(false).contains(AlwaysUntil.OFF), "choices offered");

        // A date ends at the end of that day.
        long dec22 = AlwaysUntil.dayStart(2026, 12, 22, SYDNEY);
        same(at(SYDNEY, 2026, 12, 23, 0, 0), AlwaysUntil.until(AlwaysUntil.DATE, true, now, dec22, SYDNEY), "until a date");
        same(at(SYDNEY, 2026, 12, 16, 0, 0), AlwaysUntil.until(AlwaysUntil.DATE, true, now, AlwaysUntil.dayStart(2026, 12, 15, SYDNEY), SYDNEY), "today as a date");
        same(AlwaysUntil.REFUSED, AlwaysUntil.until(AlwaysUntil.DATE, true, now, AlwaysUntil.dayStart(2026, 12, 14, SYDNEY), SYDNEY), "a day already over");

        // A person: the end of the last day must be at most 90 days (90 x 24 hours,
        // as the engine counts) away. Mid-morning that is today + 89 days.
        long last = AlwaysUntil.lastDay(true, now, SYDNEY);
        same(AlwaysUntil.dayStart(2027, 3, 14, SYDNEY), last, "last day for a person");
        long lastEnd = AlwaysUntil.until(AlwaysUntil.DATE, true, now, last, SYDNEY);
        yes(lastEnd != AlwaysUntil.REFUSED && lastEnd <= now + 90L * 86_400_000L, "the last day fits in 90 days");
        same(AlwaysUntil.REFUSED, AlwaysUntil.until(AlwaysUntil.DATE, true, now, AlwaysUntil.dayStart(2027, 3, 15, SYDNEY), SYDNEY), "a day past 90 days");
        // At the stroke of midnight the 90th day still fits exactly.
        long midnight = at(UTC, 2026, 12, 15, 0, 0);
        same(AlwaysUntil.dayStart(2027, 3, 14, UTC), AlwaysUntil.lastDay(true, midnight, UTC), "from midnight");
        same(midnight + 90L * 86_400_000L, AlwaysUntil.until(AlwaysUntil.DATE, true, midnight, AlwaysUntil.dayStart(2027, 3, 14, UTC), UTC), "exactly 90 days");
        // An own device: up to a year, and no 90 day limit.
        same(AlwaysUntil.dayStart(2027, 12, 15, SYDNEY), AlwaysUntil.lastDay(false, now, SYDNEY), "last day for an own device");
        yes(AlwaysUntil.until(AlwaysUntil.DATE, false, now, AlwaysUntil.dayStart(2027, 6, 1, SYDNEY), SYDNEY) > 0, "own device, six months");
        same(AlwaysUntil.REFUSED, AlwaysUntil.until(AlwaysUntil.DATE, false, now, AlwaysUntil.dayStart(2027, 12, 16, SYDNEY), SYDNEY), "own device, past a year");
        // The first guess for a date is a week away.
        same(AlwaysUntil.dayStart(2026, 12, 22, SYDNEY), AlwaysUntil.firstGuess(now, SYDNEY), "first guess");

        // Daylight saving: Sydney's clocks went forward on 4 October 2026. The
        // day is 23 hours long and still ends at midnight.
        long dst = at(SYDNEY, 2026, 10, 4, 1, 30);
        same(at(SYDNEY, 2026, 10, 5, 0, 0), AlwaysUntil.until(AlwaysUntil.TODAY, true, dst, 0, SYDNEY), "today on a short day");
        yes(at(SYDNEY, 2026, 10, 5, 0, 0) - AlwaysUntil.dayStart(2026, 10, 4, SYDNEY) == 23L * 3_600_000L, "a 23 hour day");

        // Words: the prototype's endText, in 12 and 24 hour time.
        same("until you turn it off", AlwaysUntil.text(0, now, SYDNEY, false), "off");
        same("until 10:41 am", AlwaysUntil.text(now + 3_600_000L, now, SYDNEY, false), "within today");
        same("until 10:41", AlwaysUntil.text(now + 3_600_000L, now, SYDNEY, true), "24 hour clock");
        same("until midnight", AlwaysUntil.text(at(SYDNEY, 2026, 12, 16, 0, 0), now, SYDNEY, false), "tonight");
        same("until the end of tomorrow", AlwaysUntil.text(at(SYDNEY, 2026, 12, 17, 0, 0), now, SYDNEY, false), "end of tomorrow");
        same("until the end of 22 December", AlwaysUntil.text(at(SYDNEY, 2026, 12, 23, 0, 0), now, SYDNEY, false), "end of a date");
        same("until 9:41 am tomorrow", AlwaysUntil.text(now + 86_400_000L, now, SYDNEY, false), "a time tomorrow");
        same("until 3:05 pm 20 December", AlwaysUntil.text(at(SYDNEY, 2026, 12, 20, 15, 5), now, SYDNEY, false), "a time on a date");
        same("12:00 pm", AlwaysUntil.clock(at(SYDNEY, 2026, 12, 15, 12, 0), SYDNEY, false), "noon");
        same("12:30 am", AlwaysUntil.clock(at(SYDNEY, 2026, 12, 15, 0, 30), SYDNEY, false), "after midnight");
        same("23:45", AlwaysUntil.clock(at(SYDNEY, 2026, 12, 15, 23, 45), SYDNEY, true), "late, 24 hour");
        same("today", AlwaysUntil.dayText(now, now, SYDNEY), "today");
        same("yesterday", AlwaysUntil.dayText(now, at(SYDNEY, 2026, 12, 14, 23, 59), SYDNEY), "yesterday");
        same("1 January", AlwaysUntil.dayText(now, at(SYDNEY, 2027, 1, 1, 8, 0), SYDNEY), "another day");
        same("Today at 9:41 am", AlwaysUntil.when(now, now, SYDNEY, false), "when");

        // How long a visit lasted.
        same("less than a minute", AlwaysUntil.duration(59_999), "under a minute");
        same("1 minute", AlwaysUntil.duration(60_000), "one minute");
        same("12 minutes", AlwaysUntil.duration(12 * 60_000 + 30_000), "minutes");
        same("1 h", AlwaysUntil.duration(3_600_000), "an hour");
        same("2 h 5 min", AlwaysUntil.duration(2 * 3_600_000 + 5 * 60_000), "hours and minutes");
        same("less than a minute", AlwaysUntil.duration(-5), "a clock set back");

        System.out.println("PASS Always allow ends (hour, today, a date, until turned off), the 90 day limit for a person, daylight saving and the words for times and lengths; JVM only");
    }
}
