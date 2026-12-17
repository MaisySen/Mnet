#if DEBUG
import SwiftUI
import UIKit

// Pictures of every page and state in a simulator, for review
// (.github/workflows/ios.yml): launched with -mnet-preview <page>, and with
// "-xxl" at the end at the largest accessibility text size.
//
// Debug builds only: none of this exists in a release build. The people, the
// workspace and the devices are samples. Nothing is read from or sent to the
// engine, Multies or the network while a picture is shown.
enum Pictures {
    static let page: String? = UserDefaults.standard.string(forKey: "mnet-preview")
    static var largest: Bool { page?.hasSuffix("-xxl") ?? false }
    static var base: String {
        let p = page ?? ""
        return p.hasSuffix("-xxl") ? String(p.dropLast(4)) : p
    }

    private static var now: Int64 { Int64(Date().timeIntervalSince1970 * 1000) }
    private static func ago(minutes: Int64) -> Int64 { now - minutes * 60_000 }

    // Bidur's PC, three devices teammates shared, and one that can only be seen.
    static var status: String {
        """
        {"status":"up","ipv4":"100.64.0.5","workspace_name":"Fintex","self":{"owner_id":"bidur","owner_name":"Bidur","platform":"ios"},"peers":[
        {"name":"pc","ipv4":"100.64.0.2","owner_id":"bidur","device_name":"Bidur's PC","platform":"windows","online":true,"device_id":"e2","your_access":"control","their_access":"see","always_for_me":"control"},
        {"name":"sam","ipv4":"100.64.0.3","owner_id":"sam","owner_name":"Sam","device_name":"Sam's phone","platform":"android","online":true,"device_id":"e3","your_access":"view","their_access":"none"},
        {"name":"office","ipv4":"100.64.0.4","owner_id":"maya","owner_name":"Maya","device_name":"Office laptop","platform":"windows","online":true,"device_id":"e4","your_access":"control","their_access":"none"},
        {"name":"tablet","ipv4":"100.64.0.6","owner_id":"maya","owner_name":"Maya","device_name":"Maya's tablet","platform":"android","online":false,"last_seen_ms":\(ago(minutes: 120)),"device_id":"e6","your_access":"view","their_access":"none"}],
        "seen":[{"device_id":"e5","device_name":"Meeting room PC","owner_id":"maya","owner_name":"Maya","platform":"windows","online":true,"last_seen_ms":0,"your_access":"see"}]}
        """
    }

    // This iPhone's sharing as Sharing.View() would give it, and why the last
    // refresh did not work.
    static var sharing: (view: SharingView, problem: String?) {
        switch base {
        case "phone-alone":
            return (SharingView.parse(view(grants: mine, notices: "[]")), nil)
        case "phone", "phone-offline", "share":
            return (SharingView.parse(view(grants: shared, notices: "[]")), nil)
        case "phone-old":
            return (SharingView(), SharingWords.notAvailable)
        case "home-notices":
            return (SharingView.parse(view(grants: shared, notices: notices)), nil)
        default:
            return (SharingView(), nil)
        }
    }

    private static let mine = #"[{"kind":"mine","id":"","name":"","level":"control"}]"#
    private static let shared = #"[{"kind":"mine","id":"","name":"","level":"control"},{"kind":"person","id":"sam","name":"Sam","level":"see"},{"kind":"everyone","id":"","name":"","level":"see"}]"#

    private static var notices: String {
        """
        [{"kind":"joined","id":"e7","name":"Pixel 7","at_ms":\(ago(minutes: 30))},
         {"kind":"opened","device":"Bidur's PC","session":{"id":"s1","viewer":"Sam","viewer_device":"Sam's phone","level":"view","unattended":true,"started_ms":\(ago(minutes: 52)),"ended_ms":\(ago(minutes: 40)),"ended_by":"viewer"}}]
        """
    }

    private static func view(grants: String, notices: String) -> String {
        """
        {"device":{"id":"e1","name":"Bidur's iPhone","platform":"ios"},"grants":\(grants),
         "people":[{"id":"sam","name":"Sam"},{"id":"maya","name":"Maya"}],
         "devices":[{"id":"e2","name":"Bidur's PC","platform":"windows"}],
         "policy":{"always_allowed":true},"always_stop":0,"history":[],"notices":\(notices),
         "always":[],"paused":false,"stale":false}
        """
    }
}

extension Pictures {
    // Tells the picture step that the page is on the screen and has had time
    // to be drawn: a file in this app's own caches folder, holding the page's
    // name. The step waits for it instead of a fixed time.
    static func appeared() {
        guard let page else { return }
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) {
            guard let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first else { return }
            try? Data(page.utf8).write(to: caches.appendingPathComponent("mnet-picture-ready"), options: .atomic)
        }
    }
}

struct PictureReady: ViewModifier {
    func body(content: Content) -> some View {
        content.onAppear { Pictures.appeared() }
    }
}

// One page or state, alone on the screen.
struct PictureScreen: View {
    let page: String
    @EnvironmentObject private var mesh: Mesh

    init(page: String) {
        self.page = page
    }

    var body: some View {
        screen.dynamicTypeSize(Pictures.largest ? .accessibility5 : .large)
    }

    @ViewBuilder private var screen: some View {
        switch Pictures.base {
        case "phone", "phone-alone", "phone-offline", "phone-old":
            NavigationStack { ThisPhonePage() }
        case "share":
            ShareSheet()
        case "own-device":
            NavigationStack { OwnDevicePage(device: device("e2")) }
        case "see":
            DeviceSheet(device: device("e5"), mine: false) {}
        case "view":
            DeviceSheet(device: device("e3"), mine: false) {}
        case "control":
            DeviceSheet(device: device("e4"), mine: false) {}
        case "remove":
            RemoveSheet(id: "e7", name: "Pixel 7")
        case "asking":
            ViewerPicture(page: "asking", device: device("e3"), mine: false)
        case "viewing", "coming-back", "ended", "cover":
            ViewerPicture(page: Pictures.base, device: device("e2"), mine: true)
        default:
            HomePage()
        }
    }

    private func device(_ id: String) -> TeamDevice {
        TeamList.devices(mesh.status).first(where: { $0.device_id == id }) ?? TeamDevice(seen: SeenDevice(device_id: id))
    }
}
#endif
