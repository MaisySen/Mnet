package au.fintex.mnet;

import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Who a device on the network belongs to, in the words a person uses: the
 * owner's name from the network map ("Sam"), else the name the device was
 * given. Read from the connection's latest status; nothing is fetched.
 */
final class People {
    private People() {}

    private static JSONObject peer(String nodeName) {
        String json = MnetVpnService.lastStatus();
        if (json == null || nodeName == null) return null;
        try {
            JSONArray peers = new JSONObject(json).optJSONArray("peers");
            for (int i = 0; peers != null && i < peers.length(); i++) {
                JSONObject p = peers.optJSONObject(i);
                if (p != null && nodeName.equalsIgnoreCase(p.optString("name"))) return p;
            }
        } catch (Exception unreadable) {
        }
        return null;
    }

    // Printable, one line, not too long: it is shown in a title.
    private static String clean(String s) {
        if (s == null) return "";
        s = s.trim();
        if (s.length() > 64) s = s.substring(0, 64).trim();
        for (int i = 0; i < s.length(); i++) {
            int type = Character.getType(s.charAt(i));
            if (Character.isISOControl(s.charAt(i)) || type == Character.FORMAT) return "";
        }
        return s;
    }

    /** "Sam", or the device's own name when the map names no owner. */
    static String name(String nodeName) {
        JSONObject p = peer(nodeName);
        String owner = p == null ? "" : clean(p.optString("owner_name"));
        if (!owner.isEmpty()) return owner;
        return device(nodeName);
    }

    /** What picks the person's colour: the same key the device list uses. */
    static String colourKey(String nodeName) {
        JSONObject p = peer(nodeName);
        String owner = p == null ? "" : p.optString("owner_id");
        return owner.isEmpty() ? name(nodeName) : owner;
    }

    /** "Sam's laptop", or the network name of the device. */
    static String device(String nodeName) {
        JSONObject p = peer(nodeName);
        String label = p == null ? "" : clean(p.optString("device_name"));
        return label.isEmpty() ? (nodeName == null ? "" : nodeName) : label;
    }
}
