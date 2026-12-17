import Foundation

// This iPhone's sharing as Sharing.View() gives it, and the sentences of its
// pages and notices, without a screen or a network.
@main
struct SharingViewTest {
    static func check(_ ok: Bool, _ what: String) {
        if !ok { fatalError("FAIL " + what) }
    }

    static let utc = TimeZone(identifier: "UTC")!
    static let now: Int64 = 1_797_327_660_000 // Tuesday 15 December 2026, 9:41 am UTC

    static func main() {
        let text = """
        {"device":{"id":"e1","name":"Bidur's iPhone","platform":"ios"},
         "grants":[{"kind":"mine","id":"","name":"","level":"control"},
                   {"kind":"person","id":"sam","name":"Sam","level":"see"},
                   {"kind":"person","id":"maya","name":"","level":"view"},
                   {"kind":"device","id":"e2","name":"","level":"see"},
                   {"kind":"everyone","id":"x","name":"","level":"see"},
                   {"kind":"person","id":"","name":"Nobody","level":"see"},
                   {"kind":"admin","id":"a","name":"","level":"see"},
                   {"kind":"person","id":"zed","name":"Zed","level":"owner"},
                   {"kind":"person","id":"zoe","name":"Zoe"},
                   {"kind":"person","id":"sam","name":"Sam again","level":"control"},
                   {"kind":"person","id":7,"name":"Seven","level":"see"}],
         "people":[{"id":"sam","name":"Sam"},{"id":"maya","name":"Maya"},{"id":"","name":"Blank"},{"id":"kim"}],
         "devices":[{"id":"e2","name":"Bidur's PC","platform":"windows","pubkey":"k"},{"id":"e1","name":"Itself"},{"id":"e3","name":"","platform":"android"}],
         "policy":{"always_allowed":true},"always_stop":0,
         "history":[{"id":"h1","viewer":"Sam","viewer_device":"Sam's phone","level":"view","unattended":true,"started_ms":1797326940000,"ended_ms":1797327660000,"ended_by":"host"},
                    {"id":"","viewer":"Nobody"}],
         "notices":[{"kind":"opened","session":{"id":"s1","viewer":"Sam","viewer_device":"Sam's phone","level":"control","unattended":true,"started_ms":1797326940000,"ended_ms":1797327660000,"ended_by":"viewer"},"device":"Bidur's PC"},
                    {"kind":"opened","session":{"id":"s2","viewer":"Bidur","viewer_device":"Bidur's Galaxy S23","level":"view","unattended":true,"started_ms":1797326940000,"ended_ms":0},"device":"Bidur's PC"},
                    {"kind":"opened","device":"No session"},
                    {"kind":"joined","id":"e4","name":"Pixel 7","at_ms":1797292680000},
                    {"kind":"joined","id":"e1","name":"Itself","at_ms":1},
                    {"kind":"joined","id":"","name":"Nobody"},
                    {"kind":"left","id":"e5"}],
         "always":[],"paused":false,"stale":false,"suspended":true,"future_field":{"a":1}}
        """
        let v = SharingView.parse(text)
        check(v.loaded && v.device.name == "Bidur's iPhone" && v.device.platform == "ios", "this device")
        check(!v.stale, "answered")
        check(v.alwaysAllowed, "the workspace policy")
        check(v.grants.map(\.id) == ["mine:", "person:sam", "person:maya", "device:e2"],
              "unknown kinds, unknown or missing levels, ids of the wrong kind and repeats are left out")
        check(v.grants[0].level == .control && v.grants[1].level == .see, "levels as given")
        check(v.people.map(\.id) == ["sam", "maya", "kim"], "people without an id are left out")
        check(v.devices.map(\.id) == ["e2", "e3"], "this device is not one of the others")

        check(v.name(of: v.grants[0], workspace: "Fintex") == "My devices", "mine")
        check(v.name(of: v.grants[1], workspace: "Fintex") == "Sam", "a person")
        check(v.name(of: v.grants[2], workspace: "Fintex") == "Maya", "a person's name from the people list")
        check(v.name(of: v.grants[3], workspace: "Fintex") == "Bidur's PC", "a device's name from the device list")
        check(v.name(of: SharingView.Grant(kind: "everyone", target: "", name: "", level: .see), workspace: "Fintex") == "Everyone in Fintex", "everyone")
        check(v.name(of: SharingView.Grant(kind: "person", target: "gone", name: "", level: .see), workspace: "") == "Someone in your workspace", "an unknown person")
        check(v.name(of: SharingView.Grant(kind: "device", target: "gone", name: "", level: .see), workspace: "Fintex") == "One of my devices", "an unknown device")
        check(v.alone == false, "Maya and Sam can see it")
        check(SharingView.parse("""
        {"device":{"id":"e1"},"grants":[{"kind":"mine","id":"","level":"control"}]}
        """).alone, "only my devices")

        check(v.peopleChoices(workspace: "Fintex").map(\.name) == ["Sam", "Maya", "Someone in Fintex", "Everyone in Fintex"], "people, then everyone")
        check(v.deviceChoices().map(\.id) == ["device:e2", "device:e3"], "my devices; all of them already have a grant")
        check(v.deviceChoices().map(\.name) == ["Bidur's PC", "One of my devices"], "names of my devices")
        check(SharingView.parse("{\"device\":{\"id\":\"e1\"}}").deviceChoices().map(\.name) == ["All my devices"], "all my devices when not shared yet")

        // An iPhone is only ever seen.
        check(SharingWords.seeLine(kind: "mine", name: "My devices") == "Your devices show this iPhone in their list. They can't open it.", "mine")
        check(SharingWords.seeLine(kind: "device", name: "Bidur's PC") == "Bidur's PC shows this iPhone in its list. It can't open it.", "a device")
        check(SharingWords.seeLine(kind: "person", name: "Sam") == "Sam can see that this iPhone is there. They can't open it.", "a person")
        check(SharingWords.stopTitle(kind: "mine", name: "My devices") == "Stop sharing with my devices", "stop mine")
        check(SharingWords.stopTitle(kind: "everyone", name: "Everyone in Fintex") == "Stop sharing with everyone", "stop everyone")
        check(SharingWords.stopTitle(kind: "person", name: "Sam") == "Stop sharing with Sam", "stop a person")
        check(SharingWords.shareTitle(kind: "mine", name: "All my devices") == "Share with all my devices", "share mine")
        check(SharingWords.alone("Fintex") == "Nobody else in Fintex can see this iPhone.", "alone")
        check(SharingWords.cutOff(problem: nil, offline: false) == nil, "answered: nothing to say")
        check(SharingWords.cutOff(problem: nil, offline: true) == "You're offline. You can take access away now. Giving more has to wait.", "offline")
        check(SharingWords.cutOff(problem: "Can't reach Multies right now. Try again.", offline: false) == "Can't reach Multies right now. You can take access away now. Giving more has to wait.", "Multies unreachable")
        check(SharingWords.cutOff(problem: "Not available yet. Try again later.", offline: false) == "Not available yet. Try again later.", "an older server")
        check(SharingWords.notAvailable == "Not available yet. Try again later.", "the contract's sentence")

        check(SharingWords.cleanName("  Bidur's iPhone \n") == "Bidur's iPhone", "spaces trimmed")
        check(SharingWords.cleanName("Bidur\u{0007}'s") == "Bidur's", "control characters removed")
        check(SharingWords.cleanName("   ") == nil, "empty")
        check(SharingWords.cleanName(String(repeating: "a", count: 40)) != nil && SharingWords.cleanName(String(repeating: "a", count: 41)) == nil, "at most 40")

        // History, where there is one.
        check(v.history?.map(\.id) == ["h1"], "history entries need an id")
        let h = v.history![0]
        check(SharingWords.historyLine(h) == "Viewed · 12 minutes, stopped here", "a past session")
        check(SharingWords.historyLine(SharingView.Session(id: "x", viewer: "", viewerDevice: "", level: .control, unattended: false, startedMS: 1, endedMS: 0, endedBy: "")) == "Controlling now", "running")
        check(SharingView.parse("{\"device\":{\"id\":\"e1\"}}").history == nil, "left out until this device is confirmed")

        // Notices.
        check(v.notices.map(\.id) == ["opened:s1", "opened:s2", "joined:e4"], "a notice needs what it is about; never about this device")
        check(SharingWords.noticeTitle(v.notices[0], me: "Bidur") == "Sam controlled Bidur's PC", "opened, controlled")
        check(SharingWords.noticeText(v.notices[0], now: now, zone: utc) == "Today at 9:29 am, for 12 minutes. Opened without asking.", "when and how long")
        check(SharingWords.noticeTitle(v.notices[1], me: "Bidur") == "Bidur's Galaxy S23 is viewing Bidur's PC", "my own device, still going")
        check(SharingWords.noticeText(v.notices[1], now: now, zone: utc) == "Today at 9:29 am. Opened without asking.", "still going")
        check(SharingWords.noticeTitle(v.notices[2], me: "Bidur") == "Pixel 7 joined your account", "joined")
        check(SharingWords.noticeText(v.notices[2], now: now, zone: utc) == "Yesterday at 11:58 pm. It can ask to use your devices. It can't open them by itself.", "joined, when")
        let stopped = SharingView.Notice.opened(SharingView.Session(id: "s3", viewer: "Sam", viewerDevice: "", level: .view, unattended: true, startedMS: 1_797_326_940_000, endedMS: 1_797_326_970_000, endedBy: "host"), device: "Bidur's PC")
        check(SharingWords.noticeText(stopped, now: now, zone: utc) == "Today at 9:29 am, for less than a minute. Opened without asking, then stopped there.", "stopped at the device")
        check(SharingWords.removeTitle("Pixel 7") == "Remove Pixel 7?", "It wasn't me")

        // Time.
        check(SharingWords.when(1_797_152_400_000, now: now, zone: utc) == "13 December at 9:00 am", "an older day")
        check(SharingWords.when(1_797_422_400_000, now: now, zone: utc) == "Tomorrow at 12:00 pm", "noon tomorrow")
        check(SharingWords.when(1_797_292_800_000, now: now, zone: utc) == "Today at 12:00 am", "midnight")
        check(SharingWords.duration(59_999) == "less than a minute" && SharingWords.duration(60_000) == "1 minute", "a minute")
        check(SharingWords.duration(65 * 60_000) == "1 h 5 min" && SharingWords.duration(120 * 60_000) == "2 h", "hours")
        check(SharingWords.duration(-5) == "less than a minute", "a clock set back")

        // What cannot be read is nothing.
        for broken in ["", "{", "[]", "null", "{\"device\":\"e1\"}", "{\"device\":{\"id\":5}}"] {
            let b = SharingView.parse(broken)
            check(!b.loaded && b.grants.isEmpty && b.notices.isEmpty && b.stale && !b.alwaysAllowed, "unreadable: " + broken)
        }
        let odd = SharingView.parse("""
        {"device":{"id":"e1"},"grants":"all","people":{"id":"x"},"policy":{"always_allowed":"yes"},"notices":[{"kind":"joined","id":"e4","at_ms":true}],"stale":"no"}
        """)
        check(odd.loaded && odd.grants.isEmpty && odd.people.isEmpty && !odd.alwaysAllowed && odd.stale, "fields of the wrong kind are nothing")
        if case .joined(_, _, let at)? = odd.notices.first { check(at == 0, "a time that is not a number") } else { check(false, "the join notice stays") }
        print("PASS iPhone sharing view, its sentences, notices, history and unreadable values")
    }
}
