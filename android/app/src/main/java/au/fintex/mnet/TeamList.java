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

        Device(JSONObject p) {
            name = p.optString("name");
            String device = p.optString("device_name").trim();
            label = device.isEmpty() ? name : device;
            ownerId = p.optString("owner_id");
            ownerName = p.optString("owner_name").trim();
            platform = p.optString("platform");
            address = p.optString("ipv4");
            online = p.optBoolean("online");
            relay = p.optBoolean("relay");
            lastSeenMs = p.optLong("last_seen_ms", 0);
            handshakeAgo = p.optLong("last_handshake_ago_sec", -1);
        }

        // Two reports of the same device share a key.
        String key() { return name + '\n' + address; }

        // The engine dials only a mesh address; only an online device answers.
        boolean viewable() { return online && MainActivity.networkAddress(address) != null; }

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

    static java.util.List<Device> devices(JSONObject status) {
        java.util.List<Device> out = new java.util.ArrayList<>();
        java.util.Set<String> seen = new java.util.HashSet<>();
        JSONArray peers = status == null ? null : status.optJSONArray("peers");
        for (int i = 0; peers != null && i < peers.length(); i++) {
            JSONObject p = peers.optJSONObject(i);
            if (p == null) continue;
            Device d = new Device(p);
            if (listable(d.name) && seen.add(d.key())) out.add(d);
        }
        return out;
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
