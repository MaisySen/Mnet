package au.fintex.mnet;

import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Who may use this phone, as the engine's Sharing.View() says it (contract
 * section 6 plus "always", "paused", "stale" and "suspended"), and the words
 * the pages use for it. Pure logic: parsing never throws, and whatever is
 * missing, malformed or unknown counts as nothing (deny when unsure).
 */
final class SharingView {
    static final String[] LEVELS = {"none", "see", "view", "control"};
    static final String MINE = "mine", DEVICE = "device", PERSON = "person", EVERYONE = "everyone";
    static final String OPENED_WITHOUT_ASKING = "Opened without asking";

    static int rank(String level) {
        for (int i = 0; i < LEVELS.length; i++) if (LEVELS[i].equals(level)) return i;
        return 0;
    }

    /** A level the pages may show: "see", "view" or "control"; anything else is "none". */
    static String level(String raw) {
        return rank(raw) > 0 ? raw : "none";
    }

    static String levelWord(String level) {
        switch (level) {
            case "see": return "See";
            case "view": return "View";
            case "control": return "Control";
            default: return "";
        }
    }

    static final class Target {
        final String kind, id, name;
        Target(String kind, String id, String name) { this.kind = kind; this.id = id; this.name = name; }
    }

    static final class Grant {
        final String kind, id, name, level;
        Grant(String kind, String id, String name, String level) { this.kind = kind; this.id = id; this.name = name; this.level = level; }
        boolean named() { return PERSON.equals(kind) || DEVICE.equals(kind); }
    }

    static final class Always {
        final String kind, id, name, level;
        // Unix milliseconds, 0 for no end.
        final long until;
        final boolean newDevice;
        // Control was given when it included less: view only until it is given again.
        final boolean controlAgain;
        Always(String kind, String id, String name, String level, long until, boolean newDevice, boolean controlAgain) {
            this.kind = kind; this.id = id; this.name = name; this.level = level; this.until = until; this.newDevice = newDevice;
            this.controlAgain = controlAgain;
        }
    }

    static final class Device {
        final String id, name, platform;
        Device(String id, String name, String platform) { this.id = id; this.name = name; this.platform = platform; }
    }

    static final class Session {
        final String id, viewer, viewerDevice, level, endedBy;
        final boolean unattended;
        final long started, ended;
        Session(JSONObject s) {
            id = s.optString("id");
            viewer = s.optString("viewer").trim();
            viewerDevice = s.optString("viewer_device").trim();
            level = level(s.optString("level"));
            endedBy = s.optString("ended_by");
            unattended = s.optBoolean("unattended", false);
            started = Math.max(0, s.optLong("started_ms", 0));
            ended = Math.max(0, s.optLong("ended_ms", 0));
        }
        boolean live() { return ended == 0; }
        boolean controlled() { return "control".equals(level); }
    }

    static final class Notice {
        final String kind, device, id, name;
        final Session session;
        final long at;
        Notice(String kind, Session session, String device, String id, String name, long at) {
            this.kind = kind; this.session = session; this.device = device; this.id = id; this.name = name; this.at = at;
        }
    }

    Device self = new Device("", "", "");
    final java.util.List<Grant> grants = new java.util.ArrayList<>();
    final java.util.List<Target> people = new java.util.ArrayList<>();
    final java.util.List<Device> devices = new java.util.ArrayList<>();
    final java.util.List<Always> always = new java.util.ArrayList<>();
    boolean alwaysAllowed, paused, stale = true, suspended;
    // Null when the view left them out (a new device not yet seen by an older one), not the same as none.
    java.util.List<Session> history;
    java.util.List<Notice> notices;

    private SharingView() {}

    static SharingView parse(String json) {
        SharingView v = new SharingView();
        JSONObject j;
        try {
            j = new JSONObject(json == null ? "" : json);
        } catch (Exception unreadable) {
            return v;
        }
        JSONObject d = j.optJSONObject("device");
        if (d == null) return v;
        v.self = new Device(d.optString("id"), d.optString("name").trim(), d.optString("platform"));
        JSONArray grants = j.optJSONArray("grants");
        for (int i = 0; grants != null && i < grants.length(); i++) {
            JSONObject g = grants.optJSONObject(i);
            if (g == null) continue;
            String kind = g.optString("kind"), id = g.optString("id"), level = level(g.optString("level"));
            if (!validTarget(kind, id) || "none".equals(level)) continue;
            v.grants.add(new Grant(kind, id, g.optString("name").trim(), level));
        }
        JSONArray people = j.optJSONArray("people");
        for (int i = 0; people != null && i < people.length(); i++) {
            JSONObject p = people.optJSONObject(i);
            if (p != null && !p.optString("id").isEmpty()) v.people.add(new Target(PERSON, p.optString("id"), p.optString("name").trim()));
        }
        JSONArray devices = j.optJSONArray("devices");
        for (int i = 0; devices != null && i < devices.length(); i++) {
            JSONObject x = devices.optJSONObject(i);
            if (x != null && !x.optString("id").isEmpty()) v.devices.add(new Device(x.optString("id"), x.optString("name").trim(), x.optString("platform")));
        }
        JSONObject policy = j.optJSONObject("policy");
        v.alwaysAllowed = policy != null && policy.optBoolean("always_allowed", false);
        JSONArray always = j.optJSONArray("always");
        for (int i = 0; always != null && i < always.length(); i++) {
            JSONObject a = always.optJSONObject(i);
            if (a == null || !a.has("until")) continue;
            String kind = a.optString("kind"), id = a.optString("id"), level = level(a.optString("level"));
            long until = a.isNull("until") ? 0 : a.optLong("until", -1);
            if (!(PERSON.equals(kind) || DEVICE.equals(kind)) || id.isEmpty() || rank(level) < rank("view") || until < 0) continue;
            v.always.add(new Always(kind, id, a.optString("name").trim(), level, until, a.optBoolean("new_device", false), a.optBoolean("control_again", false)));
        }
        v.paused = j.optBoolean("paused", false);
        v.stale = j.optBoolean("stale", true);
        v.suspended = j.optBoolean("suspended", false);
        JSONArray history = j.optJSONArray("history");
        if (history != null) {
            v.history = new java.util.ArrayList<>();
            for (int i = 0; i < history.length(); i++) {
                JSONObject s = history.optJSONObject(i);
                if (s != null && !s.optString("id").isEmpty()) v.history.add(new Session(s));
            }
        }
        JSONArray notices = j.optJSONArray("notices");
        if (notices != null) {
            v.notices = new java.util.ArrayList<>();
            for (int i = 0; i < notices.length(); i++) {
                JSONObject n = notices.optJSONObject(i);
                if (n == null) continue;
                String kind = n.optString("kind");
                if ("opened".equals(kind) && n.optJSONObject("session") != null && !n.optJSONObject("session").optString("id").isEmpty()) {
                    v.notices.add(new Notice(kind, new Session(n.optJSONObject("session")), n.optString("device").trim(), "", "", 0));
                } else if ("joined".equals(kind) && !n.optString("id").isEmpty()) {
                    v.notices.add(new Notice(kind, null, "", n.optString("id"), n.optString("name").trim(), Math.max(0, n.optLong("at_ms", 0))));
                }
            }
        }
        return v;
    }

    private static boolean validTarget(String kind, String id) {
        if (MINE.equals(kind) || EVERYONE.equals(kind)) return id.isEmpty();
        return (PERSON.equals(kind) || DEVICE.equals(kind)) && !id.isEmpty();
    }

    /** The engine has answered at least once for this device. */
    boolean known() { return !self.id.isEmpty(); }

    Grant grant(String kind, String id) {
        for (Grant g : grants) if (g.kind.equals(kind) && g.id.equals(id)) return g;
        return null;
    }

    Always always(String kind, String id) {
        for (Always a : always) if (a.kind.equals(kind) && a.id.equals(id)) return a;
        return null;
    }

    /** "My devices", "Everyone in Fintex", "Sam" or "Bidur's PC". */
    String targetName(String kind, String id, String workspace) {
        switch (kind) {
            case MINE: return "My devices";
            case EVERYONE: return workspace.isEmpty() ? "Everyone" : "Everyone in " + workspace;
            case PERSON:
                for (Target p : people) if (p.id.equals(id) && !p.name.isEmpty()) return p.name;
                Grant g = grant(kind, id);
                if (g != null && !g.name.isEmpty()) return g.name;
                Always a = always(kind, id);
                return a != null && !a.name.isEmpty() ? a.name : "Someone in your workspace";
            default:
                for (Device d : devices) if (d.id.equals(id) && !d.name.isEmpty()) return d.name;
                Grant dg = grant(kind, id);
                if (dg != null && !dg.name.isEmpty()) return dg.name;
                return "One of your devices";
        }
    }

    /** The line under a name in "Who can use this phone". */
    String grantSub(Grant g, long now, java.util.TimeZone tz, boolean h24) {
        if ("see".equals(g.level)) return "See only";
        Always a = always(g.kind, g.id);
        if (a == null) return levelWord(g.level) + " \u00b7 Ask me";
        return levelWord(g.level) + " \u00b7 Always allow" + (a.controlAgain ? " to view" : "") + ", " + (paused ? "paused" : suspended ? "on hold" : AlwaysUntil.text(a.until, now, tz, h24));
    }

    /** One sentence for a level, said about whoever it is given to. */
    static String levelLine(String kind, String name, String level) {
        String it = "this phone";
        boolean mine = MINE.equals(kind);
        String who = mine ? "Your devices" : name;
        if ("see".equals(level)) {
            if (mine) return "Your devices show " + it + " in their list. They can't open it.";
            if (DEVICE.equals(kind)) return who + " shows " + it + " in its list. It can't open it.";
            return who + " can see that " + it + " is there. They can't open it.";
        }
        // Control is what Mnet's Accessibility service does: tap, swipe, type, Back, Home, Recents and the notification shade.
        return "view".equals(level) ? who + " can watch " + it + "'s screen." : who + " can watch and control " + it + ".";
    }

    /**
     * Always allow is on here but admits nobody for now: the engine has no clear
     * word from its server (contract section 8). Everyone is asked meanwhile.
     */
    boolean onHold() { return suspended && !always.isEmpty(); }

    /** "When nobody is there": what Always allow is doing on this phone. */
    String alwaysSummary(String workspace) {
        if (!alwaysAllowed) return (workspace.isEmpty() ? "Your workspace" : workspace) + " doesn't allow this. A workspace admin can change it in Multies.";
        if (always.isEmpty()) return "Off. Someone here taps Allow each time.";
        java.util.List<String> names = new java.util.ArrayList<>();
        for (Always a : always) names.add(targetName(a.kind, a.id, workspace));
        String who = names.size() > 2 ? names.get(0) + " and " + (names.size() - 1) + " others" : android.text.TextUtils.join(" and ", names);
        if (!paused && suspended) return "On hold for " + who + ". Until Mnet is reachable again, someone here taps Allow.";
        return (paused ? "Paused" : "On") + " for " + who + ".";
    }

    /** Notices to show: a visit still going is shown as the banner instead. */
    java.util.List<Notice> shownNotices() {
        java.util.List<Notice> out = new java.util.ArrayList<>();
        if (notices == null) return out;
        for (Notice n : notices) if (!"opened".equals(n.kind) || !n.session.live()) out.add(n);
        return out;
    }

    boolean aboutThisPhone(Notice n) {
        return "opened".equals(n.kind) && !n.device.isEmpty() && n.device.equals(self.name);
    }

    /** Who used a device: the person, or for one of the owner's own devices that device. */
    static String who(Session s, String ownerName) {
        boolean own = !ownerName.isEmpty() && ownerName.equals(s.viewer) && !s.viewerDevice.isEmpty();
        if (own) return s.viewerDevice;
        return !s.viewer.isEmpty() ? s.viewer : !s.viewerDevice.isEmpty() ? s.viewerDevice : "Someone";
    }

    String noticeTitle(Notice n, String ownerName) {
        if ("joined".equals(n.kind)) return (n.name.isEmpty() ? "A new device" : n.name) + " joined your account";
        String where = aboutThisPhone(n) ? "this phone" : n.device.isEmpty() ? "one of your devices" : n.device;
        return who(n.session, ownerName) + " " + (n.session.controlled() ? "controlled" : "viewed") + " " + where;
    }

    String noticeText(Notice n, long now, java.util.TimeZone tz, boolean h24) {
        if ("joined".equals(n.kind)) {
            return (n.at > 0 ? AlwaysUntil.when(now, n.at, tz, h24) + ". " : "") + "It can ask to use your devices. It can't open them by itself.";
        }
        Session s = n.session;
        String how = "host".equals(s.endedBy) ? OPENED_WITHOUT_ASKING + ", then stopped here." : OPENED_WITHOUT_ASKING + ".";
        return AlwaysUntil.when(now, s.started, tz, h24) + ", for " + AlwaysUntil.duration(s.ended - s.started) + ". " + how;
    }

    /** The line under a name in History. */
    static String historyLine(Session s) {
        if (s.live()) return s.controlled() ? "Controlling now" : "Viewing now";
        return (s.controlled() ? "Controlled" : "Viewed") + " \u00b7 " + AlwaysUntil.duration(s.ended - s.started) + ("host".equals(s.endedBy) ? ", stopped here" : "");
    }
}
