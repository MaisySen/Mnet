import Foundation

// What one device may do with another, and the sentences Home and the device
// sheet say about it. No screens here, so it is tested alone
// (ios-tests/TeamTest.swift). The words are the approved prototype's.

// none < see < view < control. Anything missing, unknown or malformed is
// none: nothing ever widens because a value cannot be read.
enum Access: Int, Comparable {
    case none, see, view, control

    init(_ text: String?) {
        switch text {
        case "see": self = .see
        case "view": self = .view
        case "control": self = .control
        default: self = .none
        }
    }

    static func < (a: Access, b: Access) -> Bool { a.rawValue < b.rawValue }

    var word: String {
        switch self {
        case .none: return "Nothing"
        case .see: return "See"
        case .view: return "View"
        case .control: return "Control"
        }
    }

    // After "Online · " on Home.
    var short: String {
        switch self {
        case .none: return "Nothing"
        case .see: return "See only"
        case .view: return "View only"
        case .control: return "Control"
        }
    }
}

extension TeamDevice {
    // What this iPhone may do with the device. In a network that is not a
    // Multies workspace nothing is said about it, and everything stays as it
    // was before permissions: anyone can ask.
    var yours: Access { openNetwork ? .control : Access(your_access) }

    // What it may do without anyone there being asked: at least View, and
    // never more than yours.
    var alwaysForMe: Access {
        if openNetwork { return .none }
        let always = min(Access(always_for_me), yours)
        return always >= .view ? always : .none
    }

    var isIPhone: Bool { (platform ?? "").lowercased() == "ios" }

    // "this phone", "this PC": what the device is, in the prototype's words.
    var noun: String {
        switch (platform ?? "").lowercased() {
        case "ios": return "iPhone"
        case "android": return "phone"
        case "windows": return "PC"
        case "macos", "darwin": return "Mac"
        case "linux": return "computer"
        default: return "device"
        }
    }

    // The line under its name on Home.
    func subtitle(mine: Bool, now: Int64) -> String {
        guard isOnline else { return seen(now: now) }
        if mine || openNetwork { return "Online" }
        return "Online · " + yours.short
    }
}

// What the device sheet offers and why.
struct ViewAdvice: Equatable {
    var showButton: Bool
    var canView: Bool
    var hint: String?
}

enum DeviceWords {
    static let offline = "You're offline. Mnet will reconnect by itself."
    static let iPhoneClosed = "An iPhone's screen can't be opened from another device. Apple doesn't allow it."

    // Whose it is: a person, or for my own devices "the PC".
    static func who(_ d: TeamDevice, mine: Bool) -> String { mine ? "the " + d.noun : d.person }

    // "You · Online", "Sam · Last seen 2h ago".
    static func summary(_ d: TeamDevice, mine: Bool, now: Int64) -> String {
        (mine ? "You" : d.person) + " · " + d.seen(now: now)
    }

    static func advice(_ d: TeamDevice, mine: Bool, connected: Bool) -> ViewAdvice {
        if d.isIPhone { return ViewAdvice(showButton: false, canView: false, hint: iPhoneClosed) }
        guard d.isOnline else { return ViewAdvice(showButton: false, canView: false, hint: nil) }
        let can = connected && d.viewable
        if d.openNetwork { return ViewAdvice(showButton: true, canView: can, hint: connected ? nil : offline) }
        let who = who(d, mine: mine)
        let hint: String
        if !connected {
            hint = offline
        } else if d.yours < .view {
            hint = mine ? "Nobody can open this device right now. Change that on the device."
                : "You can see this \(d.noun) is there. To view it, ask \(who)."
        } else if d.alwaysForMe >= .view {
            hint = "Opens without asking. You only confirm it's you."
        } else if mine {
            hint = "Someone at \(who) has to tap Allow. To skip that, turn on Always allow there."
        } else {
            hint = "\(who) taps Allow each time." + (d.yours == .view ? " To control it too, ask \(who)." : "")
        }
        return ViewAdvice(showButton: true, canView: can, hint: hint)
    }

    // While viewing, when control is not part of what was given.
    static func viewOnly(_ d: TeamDevice, mine: Bool) -> String? {
        guard !d.openNetwork, d.yours < .control else { return nil }
        return "You can view this \(d.noun). To control it, ask \(mine ? d.label : d.person)."
    }

    // One of my other devices, as this iPhone sees it. A device never changes
    // another device's sharing: this only says what it allows this iPhone.
    static func allows(_ d: TeamDevice) -> String {
        let level = d.yours
        if level <= .see { return level.short }
        return level.word + " · " + (d.alwaysForMe >= .view ? "Always allow" : "Ask me")
    }

    static func alwaysSummary(_ d: TeamDevice) -> String {
        d.alwaysForMe >= .view ? "On for this iPhone." : "Off for this iPhone. Someone there taps Allow each time."
    }

    // What the device can do when nobody is there, in plain words.
    static func unattended(_ d: TeamDevice) -> String {
        switch (d.platform ?? "").lowercased() {
        case "ios": return "Apple doesn't let anyone open an iPhone's screen from another device. You can still use that iPhone to open your other devices."
        case "android": return "Android keeps screen sharing on for this. After a restart, it has to be started again on that phone. Some phones also stop it when they lock, and Mnet tells you."
        default: return "Works when the \(d.noun) is locked. It has to be awake."
        }
    }

    static func changeIt(_ d: TeamDevice) -> String {
        unattended(d) + " To change any of this, use the \(d.noun), or Multies on a computer."
    }
}
