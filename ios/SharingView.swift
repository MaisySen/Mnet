import Foundation

// What this iPhone shares and with whom, read from the engine's
// Sharing.View(), and the sentences its pages say. No screens here, so it is
// tested alone (ios-tests/SharingViewTest.swift).
//
// The text is read field by field: a field that is missing, of another kind
// or unknown is left out, and a level that cannot be read is none. An iPhone
// can only ever be seen, whatever a grant says, because Apple lets nobody
// open its screen from another device.

struct SharingView: Equatable {
    struct Device: Equatable {
        var id = ""
        var name = ""
        var platform = ""
    }

    struct Grant: Equatable, Identifiable {
        var kind: String   // mine, device, person or everyone
        var target: String // empty for mine and everyone
        var name: String
        var level: Access
        var id: String { kind + ":" + target }
    }

    struct Person: Equatable, Identifiable {
        var id: String
        var name: String
    }

    struct OtherDevice: Equatable, Identifiable {
        var id: String
        var name: String
        var platform: String
    }

    struct Session: Equatable, Identifiable {
        var id: String
        var viewer: String
        var viewerDevice: String
        var level: Access
        var unattended: Bool
        var startedMS: Int64
        var endedMS: Int64 // 0 while it runs
        var endedBy: String
        var live: Bool { endedMS == 0 }
    }

    enum Notice: Equatable, Identifiable {
        // A session that began without anyone being asked, on device.
        case opened(Session, device: String)
        // A device that joined the owner's account.
        case joined(id: String, name: String, atMS: Int64)

        var id: String {
            switch self {
            case .opened(let s, _): return "opened:" + s.id
            case .joined(let id, _, _): return "joined:" + id
            }
        }
    }

    var device = Device()
    var grants: [Grant] = []
    var people: [Person] = []
    var devices: [OtherDevice] = []
    var alwaysAllowed = false
    // nil: Multies leaves them out until an older device of the owner, or
    // Multies, has seen that this one joined.
    var history: [Session]?
    var notices: [Notice] = []
    // The last request was not answered, or none was made yet.
    var stale = true

    // Nothing was ever answered for this device.
    var loaded: Bool { !device.id.isEmpty }

    static let kinds = ["mine", "device", "person", "everyone"]

    static func parse(_ text: String) -> SharingView {
        var v = SharingView()
        guard let data = text.data(using: .utf8),
              let root = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else { return v }
        let device = root["device"] as? [String: Any] ?? [:]
        v.device = Device(id: string(device["id"]), name: string(device["name"]), platform: string(device["platform"]))
        for item in root["people"] as? [[String: Any]] ?? [] {
            let id = string(item["id"])
            if !id.isEmpty { v.people.append(Person(id: id, name: string(item["name"]))) }
        }
        for item in root["devices"] as? [[String: Any]] ?? [] {
            let id = string(item["id"])
            if !id.isEmpty, id != v.device.id {
                v.devices.append(OtherDevice(id: id, name: string(item["name"]), platform: string(item["platform"])))
            }
        }
        for item in root["grants"] as? [[String: Any]] ?? [] {
            let kind = string(item["kind"]), target = string(item["id"]), level = Access(item["level"] as? String)
            let named = kind == "device" || kind == "person"
            guard kinds.contains(kind), level > .none, named != target.isEmpty, !v.grants.contains(where: { $0.kind == kind && $0.target == target }) else { continue }
            v.grants.append(Grant(kind: kind, target: target, name: string(item["name"]), level: level))
        }
        let policy = root["policy"] as? [String: Any] ?? [:]
        v.alwaysAllowed = policy["always_allowed"] as? Bool ?? false
        if let list = root["history"] as? [[String: Any]] {
            v.history = list.compactMap(session)
        }
        for item in root["notices"] as? [[String: Any]] ?? [] {
            switch string(item["kind"]) {
            case "opened":
                guard let s = (item["session"] as? [String: Any]).flatMap(session) else { continue }
                v.notices.append(.opened(s, device: string(item["device"])))
            case "joined":
                let id = string(item["id"])
                // A device is never told to approve itself.
                guard !id.isEmpty, id != v.device.id else { continue }
                v.notices.append(.joined(id: id, name: string(item["name"]), atMS: number(item["at_ms"])))
            default:
                continue
            }
        }
        v.stale = root["stale"] as? Bool ?? true
        return v
    }

    private static func string(_ value: Any?) -> String {
        (value as? String ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func number(_ value: Any?) -> Int64 {
        guard let n = value as? NSNumber, CFGetTypeID(n) != CFBooleanGetTypeID() else { return 0 }
        return max(0, n.int64Value)
    }

    private static func session(_ item: [String: Any]) -> Session? {
        let id = string(item["id"])
        guard !id.isEmpty else { return nil }
        return Session(id: id, viewer: string(item["viewer"]), viewerDevice: string(item["viewer_device"]),
                       level: Access(item["level"] as? String), unattended: item["unattended"] as? Bool ?? false,
                       startedMS: number(item["started_ms"]), endedMS: number(item["ended_ms"]), endedBy: string(item["ended_by"]))
    }

    func grant(_ kind: String, _ target: String) -> Grant? {
        grants.first { $0.kind == kind && $0.target == target }
    }

    // Nobody but my own devices can see this iPhone.
    var alone: Bool { !grants.contains { $0.kind == "person" || $0.kind == "everyone" } }

    // Who "Share with someone" offers: people, everyone, and my devices.
    struct Choice: Equatable, Identifiable {
        var kind: String
        var target: String
        var name: String
        var id: String { kind + ":" + target }
    }

    func peopleChoices(workspace: String) -> [Choice] {
        people.map { Choice(kind: "person", target: $0.id, name: $0.name.isEmpty ? SharingWords.someone(workspace) : $0.name) }
            + [Choice(kind: "everyone", target: "", name: SharingWords.everyone(workspace))]
    }

    func deviceChoices() -> [Choice] {
        (grant("mine", "") == nil ? [Choice(kind: "mine", target: "", name: "All my devices")] : [])
            + devices.map { Choice(kind: "device", target: $0.id, name: $0.name.isEmpty ? "One of my devices" : $0.name) }
    }

    func name(of g: Grant, workspace: String) -> String {
        switch g.kind {
        case "mine": return "My devices"
        case "everyone": return SharingWords.everyone(workspace)
        case "person":
            if !g.name.isEmpty { return g.name }
            let known = people.first { $0.id == g.target }?.name ?? ""
            return known.isEmpty ? SharingWords.someone(workspace) : known
        default:
            if !g.name.isEmpty { return g.name }
            let known = devices.first { $0.id == g.target }?.name ?? ""
            return known.isEmpty ? "One of my devices" : known
        }
    }
}

enum SharingWords {
    static let iPhoneTitle = "An iPhone can't be opened"
    static let iPhoneText = "Apple doesn't let anyone open an iPhone's screen from another device. You can still use this iPhone to open your other devices."
    static let notAvailable = "Not available yet. Try again later."
    static let offlineShare = "You're offline. Nothing has been shared yet. Try again when you are connected."
    static let offlineRemove = "You're offline. Connect to remove it."
    static let cantReach = "Can't reach Multies right now. Try again."
    static let shareWithSomeone = "Share with someone"
    static let whoCanSee = "Who can see this iPhone"
    static let whoCanSeeQuestion = "Who can see this iPhone?"
    static let everyoneLater = "Everyone, and anyone who joins later"
    static let levelsSpoken = "What they can do: See. View and Control are not possible on an iPhone."
    static let wasMe = "It was me"
    static let notMe = "It wasn't me"
    static let openedWithoutAsking = "Opened without asking"

    // Under a list kept on this iPhone when Multies did not answer: taking
    // access away works now, giving more has to wait. nil: nothing to say.
    static func cutOff(problem: String?, offline: Bool) -> String? {
        let later = "You can take access away now. Giving more has to wait."
        if offline { return "You're offline. " + later }
        guard let problem else { return nil }
        return problem == cantReach ? "Can't reach Multies right now. " + later : problem
    }

    static func everyone(_ workspace: String) -> String { "Everyone in " + (workspace.isEmpty ? "your workspace" : workspace) }
    static func someone(_ workspace: String) -> String { "Someone in " + (workspace.isEmpty ? "your workspace" : workspace) }

    // An iPhone is only ever seen, whatever the grant says.
    static let seeOnly = "See only"

    static func seeLine(kind: String, name: String) -> String {
        switch kind {
        case "mine": return "Your devices show this iPhone in their list. They can't open it."
        case "device": return "\(name) shows this iPhone in its list. It can't open it."
        default: return "\(name) can see that this iPhone is there. They can't open it."
        }
    }

    static func stopTitle(kind: String, name: String) -> String {
        switch kind {
        case "mine": return "Stop sharing with my devices"
        case "everyone": return "Stop sharing with everyone"
        default: return "Stop sharing with " + name
        }
    }

    static func shareTitle(kind: String, name: String) -> String {
        "Share with " + (kind == "mine" ? "all my devices" : name)
    }

    static func grantSubtitle(kind: String) -> String {
        kind == "mine" ? "Every device you add to Mnet" : "What they can do on this iPhone"
    }

    static func alone(_ workspace: String) -> String {
        "Nobody else in \(workspace.isEmpty ? "your workspace" : workspace) can see this iPhone."
    }

    // A name people see: 1 to 40 characters, no control characters.
    static func cleanName(_ text: String) -> String? {
        var kept = String.UnicodeScalarView()
        for scalar in text.unicodeScalars where !CharacterSet.controlCharacters.contains(scalar) { kept.append(scalar) }
        let name = String(kept).trimmingCharacters(in: .whitespacesAndNewlines)
        return (1...40).contains(name.count) ? name : nil
    }

    // MARK: Notices and history

    // The person, or for one of my own devices its name.
    static func viewer(_ s: SharingView.Session, me: String) -> String {
        if s.viewer.isEmpty || (!me.isEmpty && s.viewer == me) {
            return s.viewerDevice.isEmpty ? "Someone" : s.viewerDevice
        }
        return s.viewer
    }

    static func noticeTitle(_ n: SharingView.Notice, me: String) -> String {
        switch n {
        case .opened(let s, let device):
            let who = viewer(s, me: me), on = device.isEmpty ? "one of your devices" : device
            if s.live { return "\(who) is \(s.level == .control ? "controlling" : "viewing") \(on)" }
            return "\(who) \(s.level == .control ? "controlled" : "viewed") \(on)"
        case .joined(_, let name, _):
            return "\(name.isEmpty ? "A new device" : name) joined your account"
        }
    }

    static func noticeText(_ n: SharingView.Notice, now: Int64, zone: TimeZone) -> String {
        switch n {
        case .opened(let s, _):
            let start = when(s.startedMS, now: now, zone: zone)
            if s.live { return "\(start). Opened without asking." }
            let how = s.endedBy == "host" ? "Opened without asking, then stopped there." : "Opened without asking."
            return "\(start), for \(duration(s.endedMS - s.startedMS)). \(how)"
        case .joined(_, _, let at):
            return "\(when(at, now: now, zone: zone)). It can ask to use your devices. It can't open them by itself."
        }
    }

    static func removeTitle(_ name: String) -> String { "Remove \(name.isEmpty ? "this device" : name)?" }
    static let removeText = "It leaves your account right away and can't ask to use your devices again. Then change your Multies password, in case someone else knows it."

    static func historyLine(_ s: SharingView.Session) -> String {
        let control = s.level == .control
        if s.live { return control ? "Controlling now" : "Viewing now" }
        return "\(control ? "Controlled" : "Viewed") · \(duration(s.endedMS - s.startedMS))\(s.endedBy == "host" ? ", stopped here" : "")"
    }

    // "Today at 9:41 am", "Yesterday at 11:58 pm", "13 December at 9:00 am".
    static func when(_ ms: Int64, now: Int64, zone: TimeZone) -> String {
        let day = dayText(ms, now: now, zone: zone)
        return day.prefix(1).uppercased() + String(day.dropFirst()) + " at " + clock(ms, zone: zone)
    }

    static func dayText(_ ms: Int64, now: Int64, zone: TimeZone) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let at = date(ms), today = date(now)
        let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: today), to: calendar.startOfDay(for: at)).day ?? 0
        switch days {
        case -1: return "yesterday"
        case 0: return "today"
        case 1: return "tomorrow"
        default:
            let parts = calendar.dateComponents([.day, .month], from: at)
            return "\(parts.day ?? 1) \(months[max(0, min(11, (parts.month ?? 1) - 1))])"
        }
    }

    static func clock(_ ms: Int64, zone: TimeZone) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let parts = calendar.dateComponents([.hour, .minute], from: date(ms))
        let hour = parts.hour ?? 0, minute = parts.minute ?? 0
        return "\(hour % 12 == 0 ? 12 : hour % 12):\(minute < 10 ? "0" : "")\(minute) \(hour < 12 ? "am" : "pm")"
    }

    static func duration(_ ms: Int64) -> String {
        let minutes = max(0, ms) / 60_000
        if minutes < 1 { return "less than a minute" }
        if minutes < 60 { return minutes == 1 ? "1 minute" : "\(minutes) minutes" }
        let rest = minutes % 60
        return "\(minutes / 60) h" + (rest == 0 ? "" : " \(rest) min")
    }

    private static func date(_ ms: Int64) -> Date { Date(timeIntervalSince1970: Double(ms) / 1000) }
    private static let months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"]
}
