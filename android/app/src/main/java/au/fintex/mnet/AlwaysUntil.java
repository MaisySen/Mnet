package au.fintex.mnet;

import java.util.Calendar;
import java.util.TimeZone;

/**
 * When an Always allow ends, and how times and lengths read. Pure logic over
 * a clock and a time zone it is given, so it is tested on a plain JVM.
 *
 * A person always gets an end, at most 90 days away as the engine counts it
 * (90 times 24 hours from now). "Until I turn it off" is only for the owner's
 * own devices, which may also run to a date up to a year away. A date ends at
 * the end of that day, in the phone's time zone.
 */
final class AlwaysUntil {
    private AlwaysUntil() {}

    static final String HOUR = "hour", TODAY = "today", DATE = "date", OFF = "off";
    // Not a choice the screen may make: the engine would refuse it too.
    static final long REFUSED = -1;
    static final long HOUR_MS = 3_600_000L, DAY_MS = 86_400_000L;
    static final int PERSON_DAYS = 90, DEVICE_DAYS = 365;
    private static final String[] MONTHS = {"January", "February", "March", "April", "May", "June", "July",
            "August", "September", "October", "November", "December"};

    /** The choices the Always allow page offers, in its order. */
    static java.util.List<String> choices(boolean person) {
        return person ? java.util.Arrays.asList(HOUR, TODAY, DATE) : java.util.Arrays.asList(HOUR, TODAY, DATE, OFF);
    }

    /**
     * When the choice ends, in Unix milliseconds: 0 for "until I turn it off",
     * REFUSED for anything not allowed. dayStart is the start of the chosen
     * day (dayStart()) and only counts for DATE.
     */
    static long until(String choice, boolean person, long now, long dayStart, TimeZone tz) {
        if (choice == null || !choices(person).contains(choice)) return REFUSED;
        switch (choice) {
            case OFF: return 0;
            case HOUR: return now + HOUR_MS;
            case TODAY: return nextDay(startOf(now, tz), tz);
            default: break;
        }
        if (dayStart < startOf(now, tz) || dayStart != startOf(dayStart, tz)) return REFUSED;
        if (dayStart > lastDay(person, now, tz)) return REFUSED;
        long end = nextDay(dayStart, tz);
        return end > now ? end : REFUSED;
    }

    /** The last day a date may be: its end fits in 90 days for a person, a year for an own device. */
    static long lastDay(boolean person, long now, TimeZone tz) {
        if (!person) return add(startOf(now, tz), DEVICE_DAYS, tz);
        long limit = now + PERSON_DAYS * DAY_MS;
        long day = add(startOf(now, tz), PERSON_DAYS, tz);
        while (nextDay(day, tz) > limit) day = add(day, -1, tz);
        return day;
    }

    /** The date the page suggests first: a week from today. */
    static long firstGuess(long now, TimeZone tz) {
        return add(startOf(now, tz), 7, tz);
    }

    /** The start of a calendar day, month from 1. */
    static long dayStart(int year, int month1, int day, TimeZone tz) {
        Calendar c = Calendar.getInstance(tz);
        c.clear();
        c.set(year, month1 - 1, day, 0, 0, 0);
        return c.getTimeInMillis();
    }

    static long startOf(long at, TimeZone tz) {
        Calendar c = Calendar.getInstance(tz);
        c.setTimeInMillis(at);
        c.set(Calendar.HOUR_OF_DAY, 0);
        c.set(Calendar.MINUTE, 0);
        c.set(Calendar.SECOND, 0);
        c.set(Calendar.MILLISECOND, 0);
        return c.getTimeInMillis();
    }

    private static long nextDay(long dayStart, TimeZone tz) { return add(dayStart, 1, tz); }

    private static long add(long dayStart, int days, TimeZone tz) {
        Calendar c = Calendar.getInstance(tz);
        c.setTimeInMillis(dayStart);
        c.add(Calendar.DAY_OF_MONTH, days);
        return startOf(c.getTimeInMillis(), tz);
    }

    private static int daysBetween(long fromDayStart, long toDayStart, TimeZone tz) {
        // Round: a day with a clock change is 23 or 25 hours long.
        return (int) Math.round((toDayStart - fromDayStart) / (double) DAY_MS);
    }

    /** "9:41 am", or "09:41" on a phone set to the 24 hour clock. */
    static String clock(long at, TimeZone tz, boolean h24) {
        Calendar c = Calendar.getInstance(tz);
        c.setTimeInMillis(at);
        int h = c.get(Calendar.HOUR_OF_DAY), m = c.get(Calendar.MINUTE);
        String mm = (m < 10 ? "0" : "") + m;
        if (h24) return (h < 10 ? "0" : "") + h + ":" + mm;
        return (h % 12 == 0 ? 12 : h % 12) + ":" + mm + (h < 12 ? " am" : " pm");
    }

    /** "today", "yesterday", "tomorrow" or "23 December". */
    static String dayText(long now, long at, TimeZone tz) {
        int diff = daysBetween(startOf(now, tz), startOf(at, tz), tz);
        if (diff == -1) return "yesterday";
        if (diff == 0) return "today";
        if (diff == 1) return "tomorrow";
        Calendar c = Calendar.getInstance(tz);
        c.setTimeInMillis(at);
        return c.get(Calendar.DAY_OF_MONTH) + " " + MONTHS[c.get(Calendar.MONTH)];
    }

    /** "Today at 9:41 am". */
    static String when(long now, long at, TimeZone tz, boolean h24) {
        String day = dayText(now, at, tz);
        return Character.toUpperCase(day.charAt(0)) + day.substring(1) + " at " + clock(at, tz, h24);
    }

    /** The prototype's endText: when an Always allow ends, said from now. 0 is no end. */
    static String text(long until, long now, TimeZone tz, boolean h24) {
        if (until <= 0) return "until you turn it off";
        if (until == startOf(until, tz)) {
            long lastDay = startOf(until - 1, tz);
            return lastDay == startOf(now, tz) ? "until midnight" : "until the end of " + dayText(now, lastDay, tz);
        }
        boolean today = startOf(until, tz) == startOf(now, tz);
        return "until " + clock(until, tz, h24) + (today ? "" : " " + dayText(now, until, tz));
    }

    /** How long a visit lasted: "less than a minute", "12 minutes", "1 h 5 min". */
    static String duration(long ms) {
        long min = Math.max(0, ms) / 60_000;
        if (min < 1) return "less than a minute";
        if (min < 60) return min == 1 ? "1 minute" : min + " minutes";
        long h = min / 60, m = min % 60;
        return h + " h" + (m > 0 ? " " + m + " min" : "");
    }
}
