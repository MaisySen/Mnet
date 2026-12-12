package au.fintex.mnet;

import java.nio.charset.StandardCharsets;
import java.util.Locale;
import java.util.regex.Pattern;

/**
 * The one link a person needs to add this device to a network, in the two
 * forms the control plane hands out:
 *
 *   https://HOST[:PORT]/invite#n=NETWORK&k=KEY
 *   mnet://invite?s=ORIGIN&n=NETWORK&k=KEY
 *
 * The same rules as the Go engine's reader (internal/invite/invite.go), with
 * the same test cases. Reading a link joins nothing and saves nothing: the
 * app asks the person first.
 */
final class Invite {
    /** What the person is told about anything that is not a usable invite. */
    static final String REFUSAL = "That is not a Mnet invite link. Ask whoever invited you to send it again.";

    // A real invite is far shorter. Nothing longer is read at all.
    private static final int MAX_LINK = 512;
    private static final Pattern NETWORK = Pattern.compile("[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?");
    private static final Pattern KEY = Pattern.compile("mnet_[A-Za-z0-9_-]{16,128}");
    // The host is shown to the person as the thing to trust, so it is plain
    // ASCII: a name, an IPv4 address or an IPv6 address in brackets.
    private static final Pattern HOST = Pattern.compile("[a-z0-9]([a-z0-9._-]*[a-z0-9.])?|\\[[0-9a-f:.]*:[0-9a-f:.]*\\]");
    private static final Pattern LOOPBACK_V4 = Pattern.compile("127(\\.(0|[1-9][0-9]{0,2})){3}");

    /** The control server, as scheme://host[:port] in lowercase. */
    final String server;
    final String network;
    /** The one-time key. Never shown and never logged. */
    final String key;

    private Invite(String server, String network, String key) {
        this.server = server;
        this.network = network;
        this.key = key;
    }

    /** The server without its scheme, for the person to recognise. */
    String host() {
        return server.substring(server.indexOf("://") + 3);
    }

    /** What the invite is for, in a few words. It never holds the key, so it can be shown. */
    String summary() {
        return network + " on " + host();
    }

    @Override
    public String toString() {
        return "invite to " + network + " on " + host();
    }

    private static IllegalArgumentException refused() {
        return new IllegalArgumentException(REFUSAL);
    }

    /** Reads an invite, or throws IllegalArgumentException carrying REFUSAL. */
    static Invite parse(String link) {
        if (link == null) throw refused();
        link = trim(link);
        if (link.isEmpty() || link.getBytes(StandardCharsets.UTF_8).length > MAX_LINK) throw refused();
        int hash = link.indexOf('#');
        String fragment = hash < 0 ? null : link.substring(hash + 1);
        String rest = hash < 0 ? link : link.substring(0, hash);
        if (controls(rest)) throw refused();
        int colon = rest.indexOf(':');
        if (colon <= 0) throw refused();
        String scheme = rest.substring(0, colon).toLowerCase(Locale.ROOT);
        rest = rest.substring(colon + 1);
        // A lone trailing question mark asks nothing.
        if (rest.endsWith("?") && rest.indexOf('?') == rest.length() - 1) rest = rest.substring(0, rest.length() - 1);
        int question = rest.indexOf('?');
        String query = question < 0 ? null : rest.substring(question + 1);
        if (question >= 0) rest = rest.substring(0, question);
        if (!rest.startsWith("//")) throw refused();
        int slash = rest.indexOf('/', 2);
        String authority = slash < 0 ? rest.substring(2) : rest.substring(2, slash);
        String path = slash < 0 ? "" : rest.substring(slash);

        String server;
        String[] values;
        if (scheme.equals("mnet")) {
            if (!authority.equals("invite") || !path.replace("/", "").isEmpty()) throw refused();
            if (fragment != null && !fragment.isEmpty()) throw refused();
            if (query == null) throw refused();
            values = values(query, true);
            server = origin(values[0]);
        } else if (scheme.equals("https") || scheme.equals("http")) {
            if (!path.equals("/invite") || query != null || fragment == null) throw refused();
            values = values(fragment, false);
            server = origin(scheme, authority);
        } else {
            throw refused();
        }
        String network = values[1], key = values[2];
        if (!NETWORK.matcher(network).matches() || !KEY.matcher(key).matches()) throw refused();
        return new Invite(server, network, key);
    }

    private static boolean controls(String s) {
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < ' ' || c == 0x7f) return true;
        }
        return false;
    }

    // The whitespace Go's strings.TrimSpace removes.
    private static boolean space(char c) {
        return c == ' ' || (c >= 0x09 && c <= 0x0d) || c == 0x85 || c == 0xa0 || c == 0x1680
                || (c >= 0x2000 && c <= 0x200a) || c == 0x2028 || c == 0x2029 || c == 0x202f || c == 0x205f || c == 0x3000;
    }

    private static String trim(String s) {
        int start = 0, end = s.length();
        while (start < end && space(s.charAt(start))) start++;
        while (end > start && space(s.charAt(end - 1))) end--;
        return s.substring(start, end);
    }

    /** The values of s, n and k, each given exactly once. Other names are ignored. */
    private static String[] values(String query, boolean needServer) {
        String[] found = new String[3];
        for (String pair : query.split("&", -1)) {
            if (pair.isEmpty()) continue;
            if (pair.indexOf(';') >= 0) throw refused();
            int equals = pair.indexOf('=');
            String name = unescape(equals < 0 ? pair : pair.substring(0, equals));
            String value = unescape(equals < 0 ? "" : pair.substring(equals + 1));
            int which = name.equals("s") ? 0 : name.equals("n") ? 1 : name.equals("k") ? 2 : -1;
            if (which < 0) continue;
            if (found[which] != null) throw refused();
            found[which] = value;
        }
        if (found[1] == null || found[2] == null || (needServer && found[0] == null)) throw refused();
        return found;
    }

    private static int hex(char c) {
        return c >= '0' && c <= '9' ? c - '0' : c >= 'a' && c <= 'f' ? c - 'a' + 10 : c >= 'A' && c <= 'F' ? c - 'A' + 10 : -1;
    }

    // Query form: %XX is one byte and + is a space. A byte outside ASCII
    // becomes a character no rule here accepts.
    private static String unescape(String s) {
        StringBuilder out = new StringBuilder(s.length());
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '%') {
                if (i + 2 >= s.length()) throw refused();
                int high = hex(s.charAt(i + 1)), low = hex(s.charAt(i + 2));
                if (high < 0 || low < 0) throw refused();
                out.append((char) (high * 16 + low));
                i += 2;
            } else {
                out.append(c == '+' ? ' ' : c);
            }
        }
        return out.toString();
    }

    /** scheme://host[:port] for a server written out in full, as the app link carries it. */
    private static String origin(String url) {
        int colon = url.indexOf(':');
        if (colon <= 0 || !url.startsWith("//", colon + 1)) throw refused();
        return origin(url.substring(0, colon).toLowerCase(Locale.ROOT), url.substring(colon + 3));
    }

    // https anywhere, plain http only on this device itself.
    private static String origin(String scheme, String authority) {
        String host = authority.toLowerCase(Locale.ROOT);
        String port = "";
        int colon = host.lastIndexOf(':');
        if (colon >= 0 && colon > host.lastIndexOf(']')) {
            port = host.substring(colon + 1);
            host = host.substring(0, colon);
            if (!port.matches("[0-9]{1,5}") || Integer.parseInt(port) > 65535) throw refused();
            port = ":" + port;
        }
        if (!HOST.matcher(host).matches()) throw refused();
        if (scheme.equals("http")) {
            if (!host.equals("localhost") && !host.equals("[::1]") && !LOOPBACK_V4.matcher(host).matches()) throw refused();
            if (LOOPBACK_V4.matcher(host).matches()) {
                for (String part : host.split("\\.")) if (Integer.parseInt(part) > 255) throw refused();
            }
        } else if (!scheme.equals("https")) {
            throw refused();
        }
        return scheme + "://" + host + port;
    }
}
