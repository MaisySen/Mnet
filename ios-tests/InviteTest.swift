import Foundation

// The same cases as internal/invite/invite_test.go and
// android/tests/au/fintex/mnet/InviteTest.java: a link must mean the same
// thing on every device. scripts/test-ios-invite.py checks that no case the
// Go reader is tested with is missing here.
@main struct InviteTest {
    static let key = "mnet_AbC-123_xyzAbC-123_xyzAbC-123_x"

    static func main() {
        var accepted: [(String, String, String)] = []
        accepted.append(("https://control.example.com/invite#n=home&k=" + key, "https://control.example.com", "home"))
        accepted.append(("https://control.example.com:8443/invite#n=home-2&k=" + key, "https://control.example.com:8443", "home-2"))
        accepted.append(("https://control.example.com/invite#k=" + key + "&n=home", "https://control.example.com", "home"))
        accepted.append(("  https://control.example.com/invite#n=home&k=" + key + "\n", "https://control.example.com", "home"))
        accepted.append(("HTTPS://Control.Example.com/invite#n=home&k=" + key, "https://control.example.com", "home"))
        accepted.append(("mnet://invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + key, "https://control.example.com", "home"))
        accepted.append(("mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3A8443&n=home&k=" + key, "https://control.example.com:8443", "home"))
        accepted.append(("http://127.0.0.1:8080/invite#n=home&k=" + key, "http://127.0.0.1:8080", "home"))
        accepted.append(("http://localhost:8080/invite#n=home&k=" + key, "http://localhost:8080", "home"))
        accepted.append(("mnet://invite?s=http%3A%2F%2F127.0.0.1%3A8080&n=home&k=" + key, "http://127.0.0.1:8080", "home"))
        for (link, server, network) in accepted {
            guard let invite = MnetInvite.parse(link) else { fatalError("refused a real invite: \(link.prefix(48))") }
            precondition(invite.server == server, "server of \(link.prefix(48))")
            precondition(invite.network == network, "network of \(link.prefix(48))")
            precondition(invite.key == key, "key of \(link.prefix(48))")
        }

        var refused: [String] = []
        refused.append("")
        refused.append("home")
        refused.append(key)
        refused.append("https://control.example.com/")
        refused.append("https://control.example.com/invite")
        refused.append("https://control.example.com/invite#n=home")
        refused.append("https://control.example.com/invite#k=" + key)
        refused.append("https://control.example.com/invite#n=Home Network&k=" + key)
        refused.append("https://control.example.com/invite#n=home&k=not-a-key")
        refused.append("https://control.example.com/invite#n=home&k=" + key + "&n=other")
        refused.append("https://control.example.com/other#n=home&k=" + key)
        refused.append("https://control.example.com/invite/more#n=home&k=" + key)
        refused.append("https://control.example.com/invite?x=1#n=home&k=" + key)
        refused.append("https://user:pw@control.example.com/invite#n=home&k=" + key)
        refused.append("http://control.example.com/invite#n=home&k=" + key)
        refused.append("ftp://control.example.com/invite#n=home&k=" + key)
        refused.append("mnet://join?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + key)
        refused.append("mnet://invite?s=https%3A%2F%2Fcontrol.example.com%2Fpath&n=home&k=" + key)
        refused.append("mnet://invite?s=http%3A%2F%2Fcontrol.example.com&n=home&k=" + key)
        refused.append("mnet://invite?n=home&k=" + key)
        refused.append("https://control.example.com/invite#n=home&k=" + key + String(repeating: "A", count: 600))
        for link in refused {
            precondition(MnetInvite.parse(link) == nil, "accepted what is not an invite: \(link.prefix(48))")
        }

        // The server's host is what a person is shown and asked to trust.
        var misleading: [(String, String)] = []
        misleading.append(("a Cyrillic letter in the host", "https://contrоl.example.com/invite#n=home&k=" + key))
        misleading.append(("a right-to-left override", "https://control.example.com‮/invite#n=home&k=" + key))
        misleading.append(("an empty port", "https://control.example.com:/invite#n=home&k=" + key))
        misleading.append(("a port past 65535", "https://control.example.com:99999/invite#n=home&k=" + key))
        misleading.append(("an escaped path", "https://control.example.com/%69nvite#n=home&k=" + key))
        misleading.append(("user info on the app form", "mnet://user@invite?s=https%3A%2F%2Fcontrol.example.com&n=home&k=" + key))
        misleading.append(("a Cyrillic host in the app form", "mnet://invite?s=https%3A%2F%2Fcontr%D0%BEl.example.com&n=home&k=" + key))
        misleading.append(("an empty port in the app form", "mnet://invite?s=https%3A%2F%2Fcontrol.example.com%3A&n=home&k=" + key))
        for (name, link) in misleading {
            precondition(MnetInvite.parse(link) == nil, "accepted \(name)")
        }
        var plain: [String] = []
        plain.append("http://[::1]:8080/invite#n=home&k=" + key)
        plain.append("https://control.example.com:65535/invite#n=home&k=" + key)
        plain.append("https://xn--bcher-kva.example/invite#n=home&k=" + key)
        for link in plain {
            precondition(MnetInvite.parse(link) != nil, "refused \(link.prefix(48))")
        }

        guard let shown = MnetInvite.parse("https://control.example.com:8443/invite#n=home&k=" + key) else { fatalError("refused") }
        precondition(shown.host == "control.example.com:8443")
        precondition(!MnetInvite.refusal.isEmpty && !MnetInvite.refusal.contains("mnet_"))
        print("PASS Swift invite reader: the Go and Android cases, accepted and refused; no preferences, network or VPN calls")
    }
}
