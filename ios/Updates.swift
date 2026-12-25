@preconcurrency import Mnet
import SwiftUI

// A newer Mnet for this iPhone: the control server says which version is the
// newest (mobile/updates.go checks the answer), and Apple's TestFlight or App
// Store installs it. An app cannot install its own update on an iPhone.
@MainActor
final class Updates: ObservableObject {
    struct Offer: Decodable, Equatable {
        let build: Int
        let version: String
        let url: String
        let notes: String?
        var link: URL? { URL(string: url) }
    }

    @Published private(set) var offer: Offer?
    @Published private(set) var closed = UserDefaults.standard.integer(forKey: "update_closed")
    private var asked: Date?
    private static let every: TimeInterval = 6 * 60 * 60

    // The card on the first page, unless it was closed for this version.
    var card: Offer? { offer.flatMap { $0.build == closed || $0.link == nil ? nil : $0 } }

    func close() {
        guard let offer else { return }
        closed = offer.build
        UserDefaults.standard.set(closed, forKey: "update_closed")
    }

    // Asks at most every few hours. When the server cannot be reached nothing is said:
    // the page already shows that Mnet is not connected.
    func check() async {
#if DEBUG
        if Pictures.page != nil {
            if Pictures.base == "home-notices" {
                offer = Offer(build: Int.max, version: "1.0.0", url: "https://testflight.apple.com/", notes: "Clearer pictures.")
            }
            return
        }
#endif
        if let asked, abs(asked.timeIntervalSinceNow) < Self.every { return }
        guard let build = Int(Bundle.main.infoDictionary?["CFBundleVersion"] as? String ?? "") else { return }
        let control = Mesh.control
        let found: String? = await withCheckedContinuation { done in
            DispatchQueue.global(qos: .utility).async {
                var error: NSError?
                let text = MobileCheckForUpdate(control, "ios", build, &error)
                done.resume(returning: error == nil ? text : nil)
            }
        }
        guard let found else { return }
        asked = Date()
        offer = try? JSONDecoder().decode(Offer.self, from: Data(found.utf8))
    }
}

struct UpdateCard: View {
    let offer: Updates.Offer
    let close: () -> Void
    @Environment(\.openURL) private var openURL

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top, spacing: 12) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Mnet \(offer.version) is ready").font(.headline)
                    Text(offer.notes ?? "It takes about a minute.").font(.subheadline).foregroundStyle(Ink.muted)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityElement(children: .combine)
                Button(action: close) {
                    Image(systemName: "xmark").font(.footnote.weight(.semibold)).foregroundStyle(Ink.muted)
                        .frame(minWidth: 44, minHeight: 44)
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Dismiss")
            }
            Button("Update") { if let link = offer.link { openURL(link) } }
                .buttonStyle(BigButton())
        }
        .padding(.vertical, 4)
    }
}
