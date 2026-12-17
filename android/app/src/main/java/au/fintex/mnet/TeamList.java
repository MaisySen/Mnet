package au.fintex.mnet;

import org.json.JSONArray;
import org.json.JSONObject;

/**
 * The home page's list, worked out from the engine's status: this person's
 * own devices first, then the team grouped by person. Online before offline
 * everywhere, and a person with a device online before one without. Pure
 * logic, so the order and the search rule are tested without a screen.
 */
final class TeamList {
    // Above this many other devices a search field appears.
    static final int SEARCH_ABOVE = 8;

    private TeamList() {}

    static final class Device {
        final String name, label, ownerId, ownerName, platform, address;
        final boolean online, relay;
        final long lastSeenMs;
        final long handshakeAgo;
        // A workspace device: its enrollment, what this phone may do with it
        // ("see", "view", "control"), what it may do with this phone, and what
        // opens without anyone there being asked. Empty in a network joined
        // with an invite, which has no permissions and works as before.
        final String deviceId, yourAccess, theirAccess, alwaysForMe;
        // From the status's "seen" list: known about, but no key or address.
        final boolean seenOnly;

        Device(JSONObject p) { this(p, false); }

        Device(JSONObject p, boolean seen) {
            seenOnly = seen;
            name = seen ? "" : p.optString("name");
            String device = p.optString("device_name").trim();
            label = device.isEmpty() ? name : device;
            ownerId = p.optString("owner_id");
            ownerName = p.optString("owner_name").trim();
            platform = p.optString("platform");
            address = seen ? "" : p.optString("ipv4");
            online = p.optBoolean("online");
            relay = p.optBoolean("relay");
            lastSeenMs = p.optLong("last_seen_ms", 0);
            handshakeAgo = seen ? -1 : p.optLong("last_handshake_ago_sec", -1);
            deviceId = p.optString("device_id");
            boolean workspace = seen || p.has("your_access") || p.has("device_id");
            // In a workspace whatever is missing or unknown is nothing.
            yourAccess = workspace ? SharingView.level(p.optString("your_access")) : "";
            theirAccess = workspace ? SharingView.level(p.optString("their_access")) : "";
            alwaysForMe = workspace ? SharingView.level(p.optString("always_for_me")) : "";
        }

        // Two reports of the same device share a key. A seen device has no network name or address.
        String key() { return seenOnly ? "seen\n" + deviceId : name + '\n' + address; }

        boolean workspace() { return !yourAccess.isEmpty(); }

        // This phone may watch it: everything in an invite network, View or Control in a workspace.
        boolean mayView() { return !workspace() || SharingView.rank(yourAccess) >= SharingView.rank("view"); }

        // Opens without anyone there being asked, once this phone's person confirms it is them.
        boolean opensWithoutAsking() { return mayView() && SharingView.rank(alwaysForMe) >= SharingView.rank("view"); }

        // The engine dials only a mesh address; only an online device answers, and only what is shared.
        boolean viewable() { return online && !seenOnly && mayView() && MainActivity.networkAddress(address) != null; }

        // "See only", "View only" or "Control" for someone else's device; nothing for one's own or an invite network.
        String levelLabel(boolean own) {
            if (own || !workspace()) return "";
            switch (yourAccess) {
                case "see": return "See only";
                case "view": return "View only";
                case "control": return "Control";
                default: return "";
            }
        }

        // When it was last heard from: the control plane's record, or the
        // last handshake, whichever is newer.
        long seenAt(long now) {
            long seen = lastSeenMs;
            if (handshakeAgo >= 0) seen = Math.max(seen, now - handshakeAgo * 1000);
            return seen;
        }

        boolean matches(String query) {
            if (query.isEmpty()) return true;
            String q = query.toLowerCase(java.util.Locale.ROOT);
            return label.toLowerCase(java.util.Locale.ROOT).contains(q) || name.contains(q)
                    || ownerName.toLowerCase(java.util.Locale.ROOT).contains(q);
        }
    }

    static final class Group {
        final String title;
        final boolean mine;
        final java.util.List<Device> devices = new java.util.ArrayList<>();

        Group(String title, boolean mine) {
            this.title = title;
            this.mine = mine;
        }

        boolean anyOnline() {
            for (Device d : devices) if (d.online) return true;
            return false;
        }
    }

    // A name the network accepts. Without one there is nothing honest to list.
    static boolean listable(String name) {
        return name.matches("[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?");
    }

    static java.util.List<Device> devices(JSONObject status) { return devices(status, false); }

    /**
     * The devices to list. In a workspace (joined through Multies) a device
     * this phone may do nothing with is never listed, whatever the status
     * says, and the status's "seen" list adds the ones it may only know about.
     */
    static java.util.List<Device> devices(JSONObject status, boolean workspace) {
        java.util.List<Device> out = new java.util.ArrayList<>();
        java.util.Set<String> seen = new java.util.HashSet<>();
        java.util.Set<String> ids = new java.util.HashSet<>();
        JSONArray peers = status == null ? null : status.optJSONArray("peers");
        for (int i = 0; peers != null && i < peers.length(); i++) {
            JSONObject p = peers.optJSONObject(i);
            if (p == null) continue;
            Device d = new Device(p);
            if (workspace && SharingView.rank(SharingView.level(p.optString("your_access"))) < 1) continue;
            if (listable(d.name) && seen.add(d.key())) {
                out.add(d);
                if (!d.deviceId.isEmpty()) ids.add(d.deviceId);
            }
        }
        JSONArray known = workspace && status != null ? status.optJSONArray("seen") : null;
        for (int i = 0; known != null && i < known.length(); i++) {
            JSONObject p = known.optJSONObject(i);
            if (p == null) continue;
            Device d = new Device(p, true);
            if (d.deviceId.isEmpty() || d.label.isEmpty() || SharingView.rank(d.yourAccess) < 1) continue;
            if (ids.add(d.deviceId) && seen.add(d.key())) out.add(d);
        }
        return out;
    }

    /** The line under a device's name on Home: "Online \u00b7 View only", or when it was last seen. */
    static String rowText(Device d, boolean own, long now) {
        if (!d.online) return seen(d, now);
        String level = d.levelLabel(own);
        return level.isEmpty() ? "Online" : "Online \u00b7 " + level;
    }

    /** What a person calls the device: phone, iPhone, PC, Mac, computer. */
    static String noun(String platform) {
        switch (platform == null ? "" : platform.toLowerCase(java.util.Locale.ROOT)) {
            case "android": return "phone";
            case "ios": return "iPhone";
            case "windows": return "PC";
            case "macos": case "darwin": return "Mac";
            default: return "computer";
        }
    }

    /**
     * The line under View screen in a device's sheet, as the prototype words
     * it. own: one of this person's devices. canConfirm: this phone has a
     * screen lock to confirm the person with.
     */
    static String hint(Device d, boolean own, boolean canConfirm) {
        String noun = noun(d.platform);
        String who = own ? "the " + noun : d.ownerName.isEmpty() ? "its owner" : d.ownerName;
        if ("ios".equalsIgnoreCase(d.platform) && own) return "An iPhone's screen can't be opened from another device. Apple doesn't allow it.";
        if (!d.workspace()) return "";
        if (!d.mayView()) return own ? "Nobody can open this device right now. Change that on the device." : "You can see this " + noun + " is there. To view it, ask " + who + ".";
        if (d.opensWithoutAsking()) return canConfirm ? "Opens without asking. You only confirm it's you." : "This phone has no screen lock, so someone there has to tap Allow.";
        if (own) return "Someone at " + who + " has to tap Allow. To skip that, turn on Always allow there.";
        return who + " taps Allow each time." + ("view".equals(d.yourAccess) ? " To control it too, ask " + who + "." : "");
    }

    /** View screen asks for a fingerprint, face or PIN first: only for a device that opens without asking. */
    static boolean confirmFirst(Device d, boolean canConfirm) {
        return canConfirm && d.opensWithoutAsking();
    }

    static String selfOwner(JSONObject status) {
        JSONObject self = status == null ? null : status.optJSONObject("self");
        return self == null ? "" : self.optString("owner_id");
    }

    private static final java.util.Comparator<Device> ONLINE_FIRST = (a, b) -> {
        if (a.online != b.online) return a.online ? -1 : 1;
        int byLabel = a.label.compareToIgnoreCase(b.label);
        return byLabel != 0 ? byLabel : a.key().compareTo(b.key());
    };

    /**
     * My devices (other than this phone) first, always, even when empty; then
     * one group per person, with devices that name no owner (a network joined
     * with an invite) in a group of their own titled "Devices".
     */
    static java.util.List<Group> groups(java.util.List<Device> devices, String selfOwner, String query) {
        Group mine = new Group("My devices", true);
        java.util.Map<String, Group> people = new java.util.LinkedHashMap<>();
        Group unowned = new Group("Devices", false);
        for (Device d : devices) {
            if (!d.matches(query)) continue;
            if (!selfOwner.isEmpty() && selfOwner.equals(d.ownerId)) {
                mine.devices.add(d);
            } else if (d.ownerId.isEmpty()) {
                unowned.devices.add(d);
            } else {
                Group g = people.get(d.ownerId);
                if (g == null) {
                    g = new Group(d.ownerName.isEmpty() ? "Someone in your workspace" : d.ownerName, false);
                    people.put(d.ownerId, g);
                }
                g.devices.add(d);
            }
        }
        java.util.List<Group> team = new java.util.ArrayList<>(people.values());
        for (Group g : team) java.util.Collections.sort(g.devices, ONLINE_FIRST);
        java.util.Collections.sort(mine.devices, ONLINE_FIRST);
        java.util.Collections.sort(unowned.devices, ONLINE_FIRST);
        java.util.Collections.sort(team, (a, b) -> {
            if (a.anyOnline() != b.anyOnline()) return a.anyOnline() ? -1 : 1;
            return a.title.compareToIgnoreCase(b.title);
        });
        java.util.List<Group> out = new java.util.ArrayList<>();
        out.add(mine);
        out.addAll(team);
        if (!unowned.devices.isEmpty()) out.add(unowned);
        return out;
    }

    /** "Online", or when the device was last heard from: "Last seen 2h ago". */
    static String seen(Device d, long now) {
        if (d.online) return "Online";
        long at = d.seenAt(now);
        if (at <= 0) return "Offline";
        long minutes = Math.max(0, (now - at) / 60_000);
        if (minutes < 1) return "Last seen just now";
        if (minutes < 60) return "Last seen " + minutes + "m ago";
        long hours = minutes / 60;
        if (hours < 24) return "Last seen " + hours + "h ago";
        long days = hours / 24;
        if (days < 30) return "Last seen " + days + "d ago";
        return "Last seen over a month ago";
    }

    /**
     * The picture for a device, as the Multies Devices page draws it: a phone
     * for Android and iOS, a laptop for a computer, and a neutral device when
     * the platform is not one Mnet knows.
     */
    static String shape(String platform) {
        switch (platform == null ? "" : platform.toLowerCase(java.util.Locale.ROOT)) {
            case "android": case "ios": return "phone";
            case "windows": case "macos": case "darwin": case "linux": return "laptop";
            default: return "device";
        }
    }

    /** A kind of device a person recognises, from the platform the map gives. */
    static String kind(String platform) {
        switch (platform == null ? "" : platform.toLowerCase(java.util.Locale.ROOT)) {
            case "android": return "Android phone";
            case "ios": return "iPhone";
            case "windows": return "Windows computer";
            case "macos": case "darwin": return "Mac";
            case "linux": return "Linux computer";
            default: return "";
        }
    }
}
