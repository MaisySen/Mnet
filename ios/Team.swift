import Foundation

// The home list, worked out from the engine's status, with the same rules as
// the Android app (TeamList.java): my devices first, then what was shared
// with me by person, online before offline everywhere. In a Multies workspace
// a device is listed only when this iPhone may at least see it. No screens
// here, so it is tested alone.

struct MeshStatus: Decodable, Equatable {
    struct SelfDevice: Decodable, Equatable {
        var owner_id: String?
        var owner_name: String?
        var device_name: String?
        var platform: String?
    }
    var status: String?
    var ipv4: String?
    var node_name: String?
    var version: String?
    var workspace_name: String?
    var removed: Bool?
    var paused: Bool?
    var me: SelfDevice?
    var peers: [TeamDevice]?
    // Devices this iPhone may know about but not open: no address, no key.
    var seen: [SeenDevice]?

    private enum CodingKeys: String, CodingKey {
        case status, ipv4, node_name, version, workspace_name, removed, paused, peers, seen
        case me = "self"
    }

    static func parse(_ text: String) -> MeshStatus? {
        try? JSONDecoder().decode(MeshStatus.self, from: Data(text.utf8))
    }

    // A network of a Multies workspace. The status has no flag for it: a
    // workspace has a name and this device an owner, and only there does the
    // engine say what this iPhone may do with each device.
    var isWorkspace: Bool {
        !(workspace_name ?? "").isEmpty || !(me?.owner_id ?? "").isEmpty || seen != nil
            || (peers ?? []).contains { $0.your_access != nil }
    }
}

struct SeenDevice: Decodable, Equatable {
    var device_id: String?
    var device_name: String?
    var owner_id: String?
    var owner_name: String?
    var platform: String?
    var online: Bool?
    var last_seen_ms: Int64?
    var your_access: String?
}

struct TeamDevice: Decodable, Equatable, Identifiable {
    var name: String
    var ipv4: String?
    var owner_id: String?
    var owner_name: String?
    var device_name: String?
    var platform: String?
    var online: Bool?
    var relay: Bool?
    var last_seen_ms: Int64?
    var last_handshake_ago_sec: Int64?
    // Workspace networks only: the enrollment, what this iPhone may do with
    // it ("none", "see", "view" or "control"), what it may do with this
    // iPhone, and what this iPhone may do without anyone there being asked.
    var device_id: String?
    var your_access: String?
    var their_access: String?
    var always_for_me: String?
    // Not from the engine. onlySeen: from the seen list, so it cannot be
    // opened. openNetwork: a network that is not a workspace's.
    var onlySeen = false
    var openNetwork = false

    private enum CodingKeys: String, CodingKey {
        case name, ipv4, owner_id, owner_name, device_name, platform, online, relay, last_seen_ms, last_handshake_ago_sec
        case device_id, your_access, their_access, always_for_me
    }

    var id: String { onlySeen ? "seen\n" + (device_id ?? "") : name + "\n" + address }
    var address: String { ipv4 ?? "" }
    var isOnline: Bool { online ?? false }
    var owner: String { (owner_name ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    var label: String {
        let given = (device_name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !given.isEmpty { return given }
        return name.isEmpty ? "Device" : name
    }
    // "Asking Sam…": the person, else the device.
    var person: String { owner.isEmpty ? label : owner }
    var viewable: Bool { !onlySeen && !isIPhone && isOnline && TeamList.meshAddress(address) && yours >= .view }

    func matches(_ query: String) -> Bool {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        return q.isEmpty || label.lowercased().contains(q) || name.contains(q) || owner.lowercased().contains(q)
    }

    func seen(now: Int64) -> String {
        if isOnline { return "Online" }
        var at = last_seen_ms ?? 0
        if let ago = last_handshake_ago_sec, ago >= 0 { at = max(at, now - ago * 1000) }
        if at <= 0 { return "Offline" }
        let minutes = max(0, (now - at) / 60_000)
        if minutes < 1 { return "Last seen just now" }
        if minutes < 60 { return "Last seen \(minutes)m ago" }
        if minutes < 24 * 60 { return "Last seen \(minutes / 60)h ago" }
        let days = minutes / (24 * 60)
        return days < 30 ? "Last seen \(days)d ago" : "Last seen over a month ago"
    }

    var seenNow: String { seen(now: Int64(Date().timeIntervalSince1970 * 1000)) }

    var kind: String {
        switch (platform ?? "").lowercased() {
        case "android": return "Android phone"
        case "ios": return "iPhone"
        case "windows": return "Windows computer"
        case "macos", "darwin": return "Mac"
        case "linux": return "Linux computer"
        default: return "Device"
        }
    }

    var symbol: String {
        switch (platform ?? "").lowercased() {
        case "android", "ios": return "iphone"
        case "windows", "macos", "darwin", "linux": return "laptopcomputer"
        default: return "display"
        }
    }
}

extension TeamDevice {
    // A device from the seen list: in the list, never opened from here.
    init(seen s: SeenDevice) {
        name = ""
        ipv4 = nil
        owner_id = s.owner_id
        owner_name = s.owner_name
        device_name = s.device_name
        platform = s.platform
        online = s.online
        relay = nil
        last_seen_ms = s.last_seen_ms
        last_handshake_ago_sec = nil
        device_id = s.device_id
        your_access = s.your_access
        their_access = nil
        always_for_me = nil
        onlySeen = true
    }
}

struct TeamGroup: Equatable, Identifiable {
    let id: String
    let title: String
    let mine: Bool
    var devices: [TeamDevice]
    var anyOnline: Bool { devices.contains { $0.isOnline } }
}

enum TeamList {
    // Above this many other devices a search field appears.
    static let searchAbove = 8

    // In a workspace, a device this iPhone may do nothing with is never
    // listed, and a missing or unknown permission counts as nothing.
    static func devices(_ status: MeshStatus?) -> [TeamDevice] {
        guard let status else { return [] }
        let workspace = status.isWorkspace
        var seen = Set<String>(), ids = Set<String>()
        var out: [TeamDevice] = []
        for peer in status.peers ?? [] {
            var d = peer
            d.openNetwork = !workspace
            guard listable(d.name), d.yours >= .see, seen.insert(d.id).inserted else { continue }
            if let id = d.device_id, !id.isEmpty { ids.insert(id) }
            out.append(d)
        }
        guard workspace else { return out }
        for s in status.seen ?? [] {
            let d = TeamDevice(seen: s)
            guard let id = s.device_id, !id.isEmpty, !ids.contains(id), d.yours >= .see, seen.insert(d.id).inserted else { continue }
            out.append(d)
        }
        return out
    }

    static func groups(_ devices: [TeamDevice], selfOwner: String, query: String = "") -> [TeamGroup] {
        var mine = TeamGroup(id: "mine", title: "My devices", mine: true, devices: [])
        var unowned = TeamGroup(id: "devices", title: "Devices", mine: false, devices: [])
        var people: [String: TeamGroup] = [:]
        for d in devices where d.matches(query) {
            let owner = d.owner_id ?? ""
            if owner.isEmpty {
                unowned.devices.append(d)
            } else if owner == selfOwner {
                mine.devices.append(d)
            } else {
                people[owner, default: TeamGroup(id: "p-" + owner, title: d.owner.isEmpty ? "Someone in your workspace" : d.owner,
                                                 mine: false, devices: [])].devices.append(d)
            }
        }
        var team = people.values.map { group -> TeamGroup in
            var g = group
            g.devices.sort(by: before)
            return g
        }
        team.sort {
            if $0.anyOnline != $1.anyOnline { return $0.anyOnline }
            let order = $0.title.caseInsensitiveCompare($1.title)
            return order == .orderedSame ? $0.id < $1.id : order == .orderedAscending
        }
        mine.devices.sort(by: before)
        unowned.devices.sort(by: before)
        return [mine] + team + (unowned.devices.isEmpty ? [] : [unowned])
    }

    private static func before(_ a: TeamDevice, _ b: TeamDevice) -> Bool {
        if a.isOnline != b.isOnline { return a.isOnline }
        let order = a.label.caseInsensitiveCompare(b.label)
        return order == .orderedSame ? a.id < b.id : order == .orderedAscending
    }

    // This iPhone knows it may no longer view the device: it was removed
    // itself, or the network is up and current and the device is gone from it
    // or may now only be seen. Without a current word nothing is known.
    static func lostAccess(to device: TeamDevice, in status: MeshStatus?) -> Bool {
        guard let status else { return false }
        if status.removed == true { return true }
        guard status.status == "up", status.paused != true else { return false }
        let id = device.device_id ?? ""
        guard let now = devices(status).first(where: { id.isEmpty ? $0.id == device.id : $0.device_id == id }) else { return true }
        return now.onlySeen || now.yours < .view
    }

    // A name the network accepts. Without one there is nothing honest to list.
    static func listable(_ name: String) -> Bool {
        name.range(of: "^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$", options: .regularExpression) != nil
    }

    // 100.64.0.0/10, the only addresses a session may be opened to.
    static func meshAddress(_ text: String) -> Bool {
        let parts = text.split(separator: ".", omittingEmptySubsequences: false).map { UInt8($0) }
        guard parts.count == 4, !parts.contains(nil) else { return false }
        return parts[0] == 100 && (64...127).contains(parts[1]!)
    }
}

// What went wrong while joining, in the words the Android app uses.
enum JoinProblem {
    static let cantReach = "Can't reach Multies right now."

    // An engine error is "kind" or "kind: a sentence for the person".
    static func split(_ text: String) -> (kind: String, sentence: String) {
        guard let colon = text.range(of: ": ") else { return (text.isEmpty ? "failed" : text, "") }
        return (String(text[..<colon.lowerBound]), String(text[colon.upperBound...]))
    }

    // nil: the person said no themselves, so there is nothing to tell them.
    static func words(_ text: String, adding: Bool, offline: Bool) -> String? {
        let (kind, sentence) = split(text)
        switch kind {
        case "declined", "no-attempt", "replayed": return nil
        case "unreachable": return offline ? "You're offline. Connect to the internet, then try again." : cantReach
        case "multies-unreachable": return cantReach
        case "busy": return "Mnet is busy. Try again in a moment."
        case "refused":
            if !sentence.isEmpty { return sentence }
            return adding ? "This code no longer works. Make a new one in Multies." : "Multies did not let this iPhone join."
        case "expired": return "That sign-in took too long. Continue with Multies to try again."
        case "not-enabled": return "Joining with Multies is not available right now."
        case "already-joined": return "This iPhone is already set up. Open Settings and sign out first."
        case "bad-link": return "That link can't add this iPhone to a workspace. Open it again from Multies."
        default: return "Something went wrong. Try again."
        }
    }
}

// Why the connection stopped, from the engine's failure code.
enum StartProblem {
    static func words(_ code: String, workspace: String) -> String? {
        switch code {
        case "", "canceled", "paused": return nil
        case "server-unreachable", "timeout": return "Mnet could not reach your team's network. It tries again by itself."
        case "server-busy", "server-error": return "Your team's network is busy. Mnet tries again by itself."
        case "device-removed", "device-refused": return "This iPhone was removed from \(workspace)."
        default: return "Mnet could not connect. Switch it off and on in Settings to try again."
        }
    }
    static func removed(_ code: String) -> Bool { code == "device-removed" }
}

// Why joining with an invite link failed, from the same codes.
enum InviteProblem {
    static func words(_ code: String) -> String {
        switch code {
        case "server-unreachable", "timeout": return "Mnet could not reach your network. Check this iPhone's internet connection, then try again."
        case "key-rejected", "device-refused": return "The invite was not accepted. It may have been used already or have expired. Ask whoever invited you for a new one."
        case "network-not-found": return "The network this invite is for no longer exists. Ask whoever invited you for a new one."
        case "approval-denied": return "The request to add this iPhone was declined. Ask whoever runs your network."
        case "server-busy", "server-error": return "Your network is busy. Wait a minute, then try again."
        default: return "Mnet could not join with this invite. Ask whoever invited you for a new one."
        }
    }
}
