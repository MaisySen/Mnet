import Foundation

// The home list and the sentences, without a screen or a network.
@main
struct TeamTest {
    static func check(_ ok: Bool, _ what: String) {
        if !ok { fatalError("FAIL " + what) }
    }

    static func main() {
        let text = """
        {"status":"up","ipv4":"100.64.0.1","workspace_name":"Example","self":{"owner_id":"u1","device_name":"My phone"},"peers":[
        {"name":"old-pc","ipv4":"100.64.0.2","owner_id":"u2","owner_name":"Alex","device_name":"Alex's PC","platform":"windows","online":false,"last_seen_ms":1000},
        {"name":"sam-phone","ipv4":"100.64.0.3","owner_id":"u3","owner_name":"Sam","device_name":"Sam's phone","platform":"android","online":true},
        {"name":"my-mac","ipv4":"100.64.0.4","owner_id":"u1","owner_name":"Me","platform":"macos","online":true},
        {"name":"server","ipv4":"192.168.0.9","online":true},
        {"name":"server","ipv4":"192.168.0.9","online":true},
        {"name":"Bad Name","ipv4":"100.64.0.8","online":true}]}
        """
        guard let status = MeshStatus.parse(text) else { fatalError("status does not parse") }
        check(status.me?.owner_id == "u1", "this device's owner")
        let devices = TeamList.devices(status)
        check(devices.count == 4, "duplicates and unusable names are not listed")
        let groups = TeamList.groups(devices, selfOwner: "u1")
        check(groups.map(\.title) == ["My devices", "Sam", "Alex", "Devices"], "my devices first, people with a device online next")
        check(groups[0].devices.map(\.label) == ["my-mac"], "a device without a given name shows its network name")
        check(TeamList.groups(devices, selfOwner: "u1", query: "sam").flatMap(\.devices).map(\.name) == ["sam-phone"], "search by person")
        let sam = devices.first { $0.name == "sam-phone" }!, server = devices.first { $0.name == "server" }!
        check(sam.viewable && !server.viewable, "only a mesh address can be viewed")
        check(sam.person == "Sam" && server.person == "server", "who is asked")

        let old = devices.first { $0.name == "old-pc" }!
        check(!old.viewable, "an offline device cannot be viewed")
        let minute: Int64 = 60_000
        check(old.seen(now: 1000) == "Last seen just now", "just now")
        check(old.seen(now: 1000 + 5 * minute) == "Last seen 5m ago", "minutes")
        check(old.seen(now: 1000 + 3 * 60 * minute) == "Last seen 3h ago", "hours")
        check(old.seen(now: 1000 + 48 * 60 * minute) == "Last seen 2d ago", "days")
        check(old.seen(now: 1000 + 40 * 24 * 60 * minute) == "Last seen over a month ago", "months")

        for (address, ok) in [("100.64.0.1", true), ("100.127.255.255", true), ("100.128.0.1", false), ("100.63.0.1", false),
                              ("100.64.0", false), ("100.64.0.1.1", false), ("100.64.0.256", false), ("", false)] {
            check(TeamList.meshAddress(address) == ok, "mesh address " + address)
        }

        check(JoinProblem.words("declined", adding: false, offline: false) == nil, "saying no is not a problem")
        check(JoinProblem.words("refused: Mnet is not turned on for this workspace.", adding: true, offline: false) == "Mnet is not turned on for this workspace.", "the server's own sentence")
        check(JoinProblem.words("refused", adding: true, offline: false)!.contains("no longer works"), "a used code")
        check(JoinProblem.words("unreachable", adding: true, offline: true)!.contains("offline"), "offline")
        check(JoinProblem.words("", adding: true, offline: false) == "Something went wrong. Try again.", "an empty error")
        check(StartProblem.removed("device-removed") && !StartProblem.removed("device-refused"), "only a removal ends the membership here")
        check(StartProblem.words("canceled", workspace: "Example") == nil, "switching off is not a problem")
        check(MeshStatus.parse("{") == nil, "broken status")
        print("PASS iPhone team list, search, last seen, addresses and sentences")
    }
}
