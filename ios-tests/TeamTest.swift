import Foundation

// The home list and the sentences, without a screen or a network.
@main
struct TeamTest {
    static func check(_ ok: Bool, _ what: String) {
        if !ok { fatalError("FAIL " + what) }
    }

    static func main() {
        // A workspace: every peer says what this iPhone may do with it.
        let text = """
        {"status":"up","ipv4":"100.64.0.1","workspace_name":"Example","self":{"owner_id":"u1","device_name":"My phone"},"peers":[
        {"name":"old-pc","ipv4":"100.64.0.2","owner_id":"u2","owner_name":"Maya","device_name":"Maya's PC","platform":"windows","online":false,"last_seen_ms":1000,"your_access":"view"},
        {"name":"sam-phone","ipv4":"100.64.0.3","owner_id":"u3","owner_name":"Sam","device_name":"Sam's phone","platform":"android","online":true,"your_access":"control"},
        {"name":"my-mac","ipv4":"100.64.0.4","owner_id":"u1","owner_name":"Me","platform":"macos","online":true,"your_access":"control","always_for_me":"control"},
        {"name":"server","ipv4":"192.168.0.9","online":true,"your_access":"view"},
        {"name":"server","ipv4":"192.168.0.9","online":true,"your_access":"view"},
        {"name":"Bad Name","ipv4":"100.64.0.8","online":true,"your_access":"view"}]}
        """
        guard let status = MeshStatus.parse(text) else { fatalError("status does not parse") }
        check(status.me?.owner_id == "u1", "this device's owner")
        check(status.isWorkspace, "a workspace network")
        let devices = TeamList.devices(status)
        check(devices.count == 4, "duplicates and unusable names are not listed")
        let groups = TeamList.groups(devices, selfOwner: "u1")
        check(groups.map(\.title) == ["My devices", "Sam", "Maya", "Devices"], "my devices first, people with a device online next")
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
        permissions()
        print("PASS iPhone team list, permissions, search, last seen, addresses and sentences")
    }

    // Who is listed and what each row and sheet says (contract sections 1, 7, 10).
    static func permissions() {
        let levels: [(String, Access)] = [("see", .see), ("view", .view), ("control", .control), ("none", .none),
                                          ("Control", .none), ("admin", .none), ("", .none), (" view", .none)]
        for (text, level) in levels {
            check(Access(text) == level, "level " + text)
        }
        check(Access(nil) == .none, "a missing level is none")
        check(Access.none < .see && .see < .view && .view < .control, "levels are ordered")

        let text = """
        {"status":"up","workspace_name":"Fintex","self":{"owner_id":"bidur","owner_name":"Bidur"},"peers":[
        {"name":"pc","ipv4":"100.64.0.3","owner_id":"bidur","device_name":"Bidur's PC","platform":"windows","online":true,"device_id":"e1","your_access":"control","their_access":"see","always_for_me":"control"},
        {"name":"tablet","ipv4":"100.64.0.4","owner_id":"bidur","device_name":"Bidur's tablet","platform":"android","online":true,"device_id":"e2","your_access":"see"},
        {"name":"sam-phone","ipv4":"100.64.0.12","owner_id":"sam","owner_name":"Sam","device_name":"Sam's phone","platform":"android","online":true,"device_id":"e3","your_access":"view","always_for_me":"control"},
        {"name":"office","ipv4":"100.64.0.21","owner_id":"maya","owner_name":"Maya","device_name":"Office laptop","platform":"windows","online":true,"device_id":"e4","your_access":"control"},
        {"name":"hidden","ipv4":"100.64.0.22","owner_id":"maya","owner_name":"Maya","platform":"android","online":true,"device_id":"e5","your_access":"none"},
        {"name":"missing","ipv4":"100.64.0.23","owner_id":"maya","owner_name":"Maya","platform":"android","online":true,"device_id":"e6"},
        {"name":"odd","ipv4":"100.64.0.24","owner_id":"maya","owner_name":"Maya","platform":"android","online":true,"device_id":"e7","your_access":"everything"},
        {"name":"maya-iphone","ipv4":"100.64.0.25","owner_id":"maya","owner_name":"Maya","device_name":"Maya's iPhone","platform":"ios","online":true,"device_id":"e8","your_access":"view"}],
        "seen":[
        {"device_id":"e9","device_name":"Meeting room PC","owner_id":"maya","owner_name":"Maya","platform":"windows","online":true,"last_seen_ms":0,"your_access":"see"},
        {"device_id":"e10","device_name":"Nobody's","owner_id":"maya","platform":"windows","online":true,"your_access":"none"},
        {"device_id":"","device_name":"No id","owner_id":"maya","platform":"windows","online":true,"your_access":"see"},
        {"device_id":"e3","device_name":"Twice","owner_id":"sam","platform":"android","online":true,"your_access":"see"}]}
        """
        guard let status = MeshStatus.parse(text) else { fatalError("workspace status does not parse") }
        let devices = TeamList.devices(status)
        check(devices.map(\.label) == ["Bidur's PC", "Bidur's tablet", "Sam's phone", "Office laptop", "Maya's iPhone", "Meeting room PC"],
              "none, missing and unknown access are never listed; seen devices once, with an id")
        let by = { (label: String) -> TeamDevice in devices.first(where: { $0.label == label })! }
        let pc = by("Bidur's PC"), tablet = by("Bidur's tablet"), sam = by("Sam's phone"), office = by("Office laptop")
        let iphone = by("Maya's iPhone"), meeting = by("Meeting room PC")

        check(pc.viewable && sam.viewable && office.viewable, "view or control can be opened")
        check(!tablet.viewable && !meeting.viewable, "see only cannot be opened")
        check(!iphone.viewable, "an iPhone can never be opened")
        check(meeting.onlySeen && meeting.address.isEmpty && meeting.id == "seen\ne9", "a seen device has no address")
        check(pc.alwaysForMe == .control && sam.alwaysForMe == .view && office.alwaysForMe == .none,
              "without asking: never more than this iPhone may do")

        let groups = TeamList.groups(devices, selfOwner: "bidur")
        check(groups.map(\.title) == ["My devices", "Maya", "Sam"], "my devices, then what others shared, by person")
        check(pc.subtitle(mine: true, now: 0) == "Online", "my own device: only whether it is online")
        check(sam.subtitle(mine: false, now: 0) == "Online · View only", "shared: what I may do")
        check(office.subtitle(mine: false, now: 0) == "Online · Control", "shared with control")
        check(meeting.subtitle(mine: false, now: 0) == "Online · See only", "seen")
        var away = sam
        away.online = false
        away.last_seen_ms = 0
        away.last_handshake_ago_sec = 120
        check(away.subtitle(mine: false, now: 10 * 60_000) == "Last seen 2m ago", "offline: when it was last seen")

        // The device sheet.
        check(DeviceWords.summary(sam, mine: false, now: 0) == "Sam · Online", "whose and whether online")
        check(DeviceWords.summary(pc, mine: true, now: 0) == "You · Online", "mine")
        check(DeviceWords.advice(pc, mine: true, connected: true) == ViewAdvice(showButton: true, canView: true, hint: "Opens without asking. You only confirm it's you."), "Always allow")
        check(DeviceWords.advice(office, mine: false, connected: true) == ViewAdvice(showButton: true, canView: true, hint: "Maya taps Allow each time."), "ask")
        var view = office
        view.your_access = "view"
        check(DeviceWords.advice(view, mine: false, connected: true).hint == "Maya taps Allow each time. To control it too, ask Maya.", "view only")
        check(DeviceWords.advice(sam, mine: false, connected: true).hint == "Opens without asking. You only confirm it's you.", "a person's Always allow")
        check(DeviceWords.advice(tablet, mine: true, connected: true) == ViewAdvice(showButton: true, canView: false, hint: "Nobody can open this device right now. Change that on the device."), "my device, see only")
        check(DeviceWords.advice(meeting, mine: false, connected: true) == ViewAdvice(showButton: true, canView: false, hint: "You can see this PC is there. To view it, ask Maya."), "see only")
        check(DeviceWords.advice(iphone, mine: false, connected: true) == ViewAdvice(showButton: false, canView: false, hint: "Mnet can't show an iPhone's screen yet."), "an iPhone")
        check(DeviceWords.advice(away, mine: false, connected: true) == ViewAdvice(showButton: false, canView: false, hint: nil), "offline device: no button")
        check(DeviceWords.advice(sam, mine: false, connected: false) == ViewAdvice(showButton: true, canView: false, hint: "You're offline. Mnet will reconnect by itself."), "this iPhone offline")
        var mineAsk = pc
        mineAsk.always_for_me = nil
        check(DeviceWords.advice(mineAsk, mine: true, connected: true).hint == "Someone at the PC has to tap Allow. To skip that, turn on Always allow there.", "my device asks")

        // While viewing.
        check(DeviceWords.viewOnly(sam, mine: false) == "You can view this phone. To control it, ask Sam.", "control not given")
        check(DeviceWords.viewOnly(office, mine: false) == nil, "control given")

        // One of my other devices: what it allows this iPhone, and where to change it.
        check(DeviceWords.allows(pc) == "Control · Always allow", "mine, without asking")
        check(DeviceWords.allows(mineAsk) == "Control · Ask me", "mine, asked")
        check(DeviceWords.allows(tablet) == "See only", "see")
        check(DeviceWords.alwaysSummary(pc) == "On for this iPhone.", "on")
        check(DeviceWords.alwaysSummary(tablet) == "Off for this iPhone. Someone there taps Allow each time.", "off")
        check(DeviceWords.changeIt(pc) == "Works when the PC is locked. It has to be awake. To change any of this, use the PC, or Multies on a computer.", "change it there")
        check(DeviceWords.changeIt(tablet).hasPrefix("Android keeps screen sharing on"), "Android")

        // A network that is not a workspace's: everything as before permissions.
        let open = """
        {"status":"up","peers":[{"name":"home-pc","ipv4":"100.64.0.2","online":true},{"name":"laptop","ipv4":"100.64.0.3","online":false}]}
        """
        guard let plain = MeshStatus.parse(open) else { fatalError("open status does not parse") }
        check(!plain.isWorkspace, "not a workspace")
        let listed = TeamList.devices(plain)
        check(listed.count == 2 && listed.allSatisfy(\.openNetwork), "every device is listed, as before")
        check(listed[0].viewable && listed[0].alwaysForMe == .none, "viewable and always asked")
        check(DeviceWords.advice(listed[0], mine: false, connected: true) == ViewAdvice(showButton: true, canView: true, hint: nil), "no permission words")
        check(listed[0].subtitle(mine: false, now: 0) == "Online", "no level on the row")
        check(DeviceWords.viewOnly(listed[0], mine: false) == nil, "control can be asked for")

        // Coming back stops at once when this iPhone knows it may no longer view the device.
        check(!TeamList.lostAccess(to: sam, in: status), "still shared")
        check(!TeamList.lostAccess(to: sam, in: nil), "no status: nothing is known")
        let gone = """
        {"status":"up","workspace_name":"Fintex","self":{"owner_id":"bidur"},"peers":[
        {"name":"pc","ipv4":"100.64.0.3","owner_id":"bidur","device_name":"Bidur's PC","platform":"windows","online":true,"device_id":"e1","your_access":"control"},
        {"name":"sam-phone-2","ipv4":"100.64.0.40","owner_id":"sam","owner_name":"Sam","device_name":"Sam's phone","platform":"android","online":true,"device_id":"e3","your_access":"see"}]}
        """
        check(TeamList.lostAccess(to: sam, in: MeshStatus.parse(gone)), "may only see it now, at another address")
        check(TeamList.lostAccess(to: office, in: MeshStatus.parse(gone)), "removed from the network")
        check(!TeamList.lostAccess(to: pc, in: MeshStatus.parse(gone)), "the same device by its enrollment")
        let ranOut = gone.replacingOccurrences(of: "\"status\":\"up\"", with: "\"status\":\"up\",\"paused\":true")
        check(!TeamList.lostAccess(to: office, in: MeshStatus.parse(ranOut)), "a map that ran out says nothing")
        let down = gone.replacingOccurrences(of: "\"status\":\"up\"", with: "\"status\":\"down\"")
        check(!TeamList.lostAccess(to: office, in: MeshStatus.parse(down)), "a network that is down says nothing")
        check(TeamList.lostAccess(to: office, in: MeshStatus.parse("{\"status\":\"down\",\"removed\":true}")), "this iPhone was removed")
        let invite = TeamList.devices(plain)[0]
        check(!TeamList.lostAccess(to: invite, in: plain), "a network that is not a workspace's: by name and address")

        // An old server marks nothing: the engine lists own devices only, as control.
        check(MeshStatus.parse("{\"status\":\"up\",\"self\":{\"owner_id\":\"bidur\"}}")!.isWorkspace, "an owner means a workspace")
    }
}
