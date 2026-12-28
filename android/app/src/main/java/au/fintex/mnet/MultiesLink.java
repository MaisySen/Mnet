package au.fintex.mnet;

/**
 * The two Multies links the app answers: mnet://multies/callback, where the
 * Multies approval page sends the person back, and mnet://multies/add?c=CODE,
 * which a Multies QR code opens. Any app or web page can open either, so they
 * are read strictly here and checked again by the Go side (mobile/multies.go).
 * Nothing in them is shown to the person or saved by the page.
 */
final class MultiesLink {
    static final int NONE = 0, CALLBACK = 1, ADD = 2;
    private static final int MAX_LENGTH = 4096;

    private MultiesLink() {}

    /** Which Multies link this is, or NONE for anything else, malformed included. */
    static int kind(String link) {
        if (link == null || link.length() > MAX_LENGTH) return NONE;
        if (link.startsWith("mnet://multies/callback?")) return callback(link) ? CALLBACK : NONE;
        if (link.startsWith("mnet://multies/add?")) return addCode(link) != null ? ADD : NONE;
        return NONE;
    }

    /** Whether the link is any form of mnet://multies/..., good or not. */
    static boolean multies(String link) {
        return link != null && (link.startsWith("mnet://multies/") || link.startsWith("mnet://multies?") || link.equals("mnet://multies"));
    }

    private static String query(String link, String prefix) {
        String q = link.substring(prefix.length());
        return q.indexOf('#') >= 0 ? null : q;
    }

    // Each known field once, nothing else, every value made of characters a
    // code, id or state can have.
    private static boolean callback(String link) {
        String q = query(link, "mnet://multies/callback?");
        if (q == null || q.isEmpty()) return false;
        java.util.Set<String> seen = new java.util.HashSet<>();
        for (String part : q.split("&", -1)) {
            int eq = part.indexOf('=');
            if (eq <= 0) return false;
            String key = part.substring(0, eq), value = part.substring(eq + 1);
            // The control server takes codes and states of 16 to 512 such characters.
            int min = 1, max;
            switch (key) {
                case "state": min = 16; max = 512; break;
                case "code": min = 16; max = 512; break;
                case "workspaceId": max = 128; break;
                case "error": max = 64; break;
                default: return false;
            }
            if (!seen.add(key) || !token(value, min, max)) return false;
        }
        if (!seen.contains("state")) return false;
        // A denial and a successful grant are mutually exclusive.
        if (seen.contains("error")) return seen.size() == 2;
        return seen.contains("code") && seen.contains("workspaceId");
    }

    /** The one-time code of an add link, or null when the link is not one. */
    static String addCode(String link) {
        if (link == null || link.length() > MAX_LENGTH || !link.startsWith("mnet://multies/add?")) return null;
        String q = query(link, "mnet://multies/add?");
        if (q == null || !q.startsWith("c=") || q.indexOf('&') >= 0) return null;
        String code = q.substring(2);
        // The issuer encodes exactly 32 bytes with unpadded base64url.
        // Its last character has two zero padding bits.
        if (code.length() != 43 || "AEIMQUYcgkosw048".indexOf(code.charAt(42)) < 0) return null;
        return token(code, 43, 43) && code.indexOf('.') < 0 && code.indexOf('~') < 0 ? code : null;
    }

    static boolean token(String s, int min, int max) {
        if (s.length() < min || s.length() > max) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~';
            if (!ok) return false;
        }
        return true;
    }
}
