package au.fintex.mnet;

public final class InviteTest {
    private static final String KEY = "mnet_AbC-123_xyzAbC-123_xyzAbC-123_x";

    private static String repeat(String s, int n) {
        StringBuilder out = new StringBuilder();
        for (int i = 0; i < n; i++) out.append(s);
        return out.toString();
    }

    private static void accepts(String link, String server, String network, String key) {
        Invite got;
        try {
            got = Invite.parse(link);
        } catch (IllegalArgumentException refused) {
            throw new AssertionError("parse(" + link + ") refused an invite");
        }
        if (!server.equals(got.server) || !network.equals(got.network) || !key.equals(got.key)) {
            throw new AssertionError("parse(" + link + ") = " + got.server + " " + got.network + ", want " + server + " " + network);
        }
    }

    private static void refuses(String link) {
        Invite got;
        try {
            got = Invite.parse(link);
        } catch (IllegalArgumentException refused) {
            if (!Invite.REFUSAL.equals(refused.getMessage())) throw new AssertionError("refusal of " + link + " says: " + refused.getMessage());
            return;
        }
        throw new AssertionError("parse(" + link + ") accepted it as " + got.server + " " + got.network);
    }

    public static void main(String[] args) {
        // The same table as internal/invite/invite_test.go: a link must mean
        // the same thing on every device.
        String[][] invites = {
            {"https://control.example.com/invite#n=home&k=" + KEY, "https://control.example.com", "home"},
            {"https://control.example.com:8443/invite#n=home-2&k=" + KEY, "https://control.example.com:8443", "home-2"},
            {"https://control.example.com/invite#k=" + KEY + "&n=home", "https://control.example.com", "home"},
            {"  https://control.example.com/invite#n=home&k=" + KEY + "\n", "https://control.example.com", "home"},
            {"HTTPS://Control.Example.com/invite#n=home&k=" + KEY, "https://control.example.com", "home"},
            {"mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY, "https://control.example.com", "home"},
            {"mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3A8443&n=home&k=" + KEY, "https://control.example.com:8443", "home"},
            {"http://127.0.0.1:8080/invite#n=home&k=" + KEY, "http://127.0.0.1:8080", "home"},
            {"http://localhost:8080/invite#n=home&k=" + KEY, "http://localhost:8080", "home"},
            {"mnet://invite?s=http%3A%2F%2F127.0.0.1%3A8080&n=home&k=" + KEY, "http://127.0.0.1:8080", "home"},
        };
        for (String[] c : invites) accepts(c[0], c[1], c[2], KEY);
        String[] notInvites = {
            "",
            "home",
            KEY,
            "https://control.example.com/",
            "https://control.example.com/invite",
            "https://control.example.com/invite#n=home",
            "https://control.example.com/invite#k=" + KEY,
            "https://control.example.com/invite#n=Home Network&k=" + KEY,
            "https://control.example.com/invite#n=home&k=not-a-key",
            "https://control.example.com/invite#n=home&k=" + KEY + "&n=other",
            "https://control.example.com/other#n=home&k=" + KEY,
            "https://control.example.com/invite/more#n=home&k=" + KEY,
            "https://control.example.com/invite?x=1#n=home&k=" + KEY,
            "https://user:pw@control.example.com/invite#n=home&k=" + KEY,
            "http://control.example.com/invite#n=home&k=" + KEY,
            "ftp://control.example.com/invite#n=home&k=" + KEY,
            "mnet://join?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY,
            "mnet://invite?s=https%3A%2F%2Fcontrol.example.com%2Fpath&n=home&k=" + KEY,
            "mnet://invite?s=http%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY,
            "mnet://invite?n=home&k=" + KEY,
            "https://control.example.com/invite#n=home&k=" + KEY + repeat("A", 600),
        };
        for (String link : notInvites) refuses(link);
        refuses(null);

        // More of the same rules. The Go parser gives the same answer for each.
        String[][] alsoInvites = {
            {"MNET://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY, "https://control.example.com", "home"},
            {"mnet://invite?k=" + KEY + "&n=home&s=HTTPS%3A%2F%2FControl.Example.com", "https://control.example.com", "home"},
            {"mnet://invite/?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY, "https://control.example.com", "home"},
            {"http://LOCALHOST:8080/invite#n=home&k=" + KEY, "http://localhost:8080", "home"},
            {"http://127.8.9.10/invite#n=home&k=" + KEY, "http://127.8.9.10", "home"},
            {"http://[::1]:8080/invite#n=home&k=" + KEY, "http://[::1]:8080", "home"},
            {"https://[2001:db8::1]/invite#n=home&k=" + KEY, "https://[2001:db8::1]", "home"},
            {"https://control.example.com/invite#n=home&k=" + KEY + "&later=1", "https://control.example.com", "home"},
            {"https://control.example.com/invite#n=%68ome&k=" + KEY, "https://control.example.com", "home"},
            {"https://control.example.com/invite#n=a&k=mnet_" + repeat("a", 16), "https://control.example.com", "a"},
            {"\u00a0\t https://control.example.com/invite#n=home&k=" + KEY + " \r\n", "https://control.example.com", "home"},
            // Exactly as long as a link may be.
            {"https://control.example.com/invite#n=home&k=" + KEY + "&pad=" + repeat("A", 512 - 85), "https://control.example.com", "home"},
            // Only what is sent to a server is checked for control characters.
            {"https://control.example.com/invite#n=home&k=" + KEY + "&pad=\u007f", "https://control.example.com", "home"},
        };
        for (String[] c : alsoInvites) accepts(c[0], c[1], c[2], c[0].contains("mnet_aaaa") ? "mnet_" + repeat("a", 16) : KEY);
        String[] alsoNotInvites = {
            "https://control.example.com/invite#n=home&k=mnet_" + repeat("a", 15),
            "https://control.example.com/invite#n=home&k=mnet_" + repeat("a", 129),
            "https://control.example.com/invite#n=" + repeat("a", 33) + "&k=" + KEY,
            "https://control.example.com/invite#n=-home&k=" + KEY,
            "https://control.example.com/invite#n=home-&k=" + KEY,
            "https://control.example.com/invite#n=home&k=" + KEY + "&k=" + KEY,
            "https://control.example.com/invite#n=home;k=" + KEY,
            "https://control.example.com/invite#n=home&k=" + KEY + "%zz",
            "https://control.example.com/Invite#n=home&k=" + KEY,
            "https://control.example.com/invite/#n=home&k=" + KEY,
            "https://control.example.com//invite#n=home&k=" + KEY,
            "https://control.example.com:port/invite#n=home&k=" + KEY,
            "https:///invite#n=home&k=" + KEY,
            "https:/control.example.com/invite#n=home&k=" + KEY,
            "https:control.example.com/invite#n=home&k=" + KEY,
            "https://@control.example.com/invite#n=home&k=" + KEY,
            "https://control.example.com/invite#n=home&k=" + KEY + "\u0000",
            "https://control.example.com\u007f/invite#n=home&k=" + KEY,
            "mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY + "&pad=\u007f",
            "mnet://invite?s=https%3A%2F%2Fcontrol.example.com%7F&n=home&k=" + KEY,
            "https://control.example.com/invite#n=home&k=" + KEY + "&pad=" + repeat("A", 513 - 85),
            // Length is counted in bytes, as the Go parser counts it.
            "https://control.example.com/invite#n=home&k=" + KEY + "&pad=" + repeat("\u00e9", 214),
            "https://control.example.com/invite#n=ho\tme&k=" + KEY,
            "https://control example.com/invite#n=home&k=" + KEY,
            "http://127.0.0.1.example.com/invite#n=home&k=" + KEY,
            "http://localhost.example.com/invite#n=home&k=" + KEY,
            "http://128.0.0.1/invite#n=home&k=" + KEY,
            "http://0127.0.0.1/invite#n=home&k=" + KEY,
            "http://[::2]/invite#n=home&k=" + KEY,
            "javascript://control.example.com/invite#n=home&k=" + KEY,
            "intent://control.example.com/invite#n=home&k=" + KEY,
            "mnet://INVITE?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY,
            "mnet://invite:80?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY,
            "mnet://invite/more?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY,
            "mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY + "#more",
            "mnet://invite?s=https%3A%2F%2Fcontrol.example.com&s=https%3A%2F%2Fother.example.com&n=home&k=" + KEY,
            "mnet://invite?s=https%3A%2F%2Fuser%40control.example.com&n=home&k=" + KEY,
            "mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3Fq%3D1&n=home&k=" + KEY,
            "mnet://invite?s=https%3A%2F%2Fcontrol.example.com%23f&n=home&k=" + KEY,
            "mnet://invite?s=ftp%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY,
            "mnet://invite?s=control.example.com&n=home&k=" + KEY,
            "mnet://invite?s=&n=home&k=" + KEY,
            "mnet:invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY,
            "mnet://invite#n=home&k=" + KEY,
            "https://control%2eexample.com/invite#n=home&k=" + KEY,
        };
        for (String link : alsoNotInvites) refuses(link);

        // The app shows the server's host to the person as the thing to
        // trust, so a host is plain ASCII and nothing rides along with it.
        // internal/invite refuses the same links.
        String[] refusedHere = {
            "https://contr\u043el.example.com/invite#n=home&k=" + KEY,
            "https://control.example.com\u202e/invite#n=home&k=" + KEY,
            "https://control.example.com:/invite#n=home&k=" + KEY,
            "https://control.example.com:99999/invite#n=home&k=" + KEY,
            "https://control.example.com/%69nvite#n=home&k=" + KEY,
            "mnet://user@invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + KEY,
        };
        for (String link : refusedHere) refuses(link);

        Invite invite = Invite.parse("https://control.example.com:8443/invite#n=home&k=" + KEY);
        if (!"control.example.com:8443".equals(invite.host())) throw new AssertionError("host shown to the person: " + invite.host());
        if (invite.toString().contains(KEY)) throw new AssertionError("an invite prints its key");
        // What the invite field shows in place of the link.
        if (!"home on control.example.com:8443".equals(invite.summary())) throw new AssertionError("summary shown to the person: " + invite.summary());
        if (Invite.REFUSAL.contains("mnet_")) throw new AssertionError("refusal carries a key");
        System.out.println("PASS invite links read by the same rules as internal/invite, "
                + (invites.length + alsoInvites.length) + " accepted and " + (notInvites.length + alsoNotInvites.length + refusedHere.length + 1) + " refused; JVM only");
    }
}
