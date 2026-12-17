import LocalAuthentication
@preconcurrency import Mnet
import SwiftUI
import UIKit

// Who may see this iPhone, its notices, and the person's confirmation before
// a device opens without asking.
//
// The app works on its own folder, the one it joined with. The packet tunnel
// extension has another folder of its own (README: how the two parts share
// the work), so the two never write the same file. Every call into the engine
// runs on one queue off the main thread; the ones that ask Multies block for
// up to 30 seconds.
@MainActor
final class SharingStore: ObservableObject {
    @Published private(set) var view = SharingView()
    // Why the last refresh did not work, in the engine's words ("Not
    // available yet. Try again later." from a server without permissions).
    @Published private(set) var problem: String?
    @Published private(set) var refreshing = false
    @Published private(set) var busy = false
    // A short message after a change, read out when it appears.
    @Published var toast: String?

    private var sharing: MobileSharing?
    private let queue = DispatchQueue(label: "au.fintex.mnet.sharing", qos: .userInitiated)
    private var refreshed: ContinuousClock.Instant?

#if DEBUG
    // Pictures of the pages (Pictures.swift): sample data, and the engine is
    // never asked anything.
    private var picturing = false

    init() {
        guard Pictures.page != nil else { return }
        picturing = true
        let sample = Pictures.sharing
        view = sample.view
        problem = sample.problem
    }
#endif

    // Shows what is kept on this iPhone without asking Multies.
    func load() async {
        _ = await call { _ in }
    }

    // At most once a minute unless asked for: the server allows a device
    // 60 requests a minute, and the extension uses them too.
    func refresh(force: Bool) async {
#if DEBUG
        if picturing { return }
#endif
        if !force, let refreshed, refreshed.duration(to: .now) < .seconds(60) { return }
        guard !refreshing else { return }
        refreshing = true
        let failure = await call { try $0.refresh() }
        problem = failure
        if failure == nil { refreshed = .now }
        refreshing = false
    }

    // level "see" or "none" on an iPhone. Less counts at once, offline too.
    func setGrant(kind: String, target: String, level: String) async -> String? {
        await change { try $0.setGrant(kind, id_: target, level: level) }
    }

    func rename(_ name: String) async -> String? {
        await change { try $0.rename(name) }
    }

    func markSeen(sessions: [String], joins: [String]) async -> String? {
        let s = Self.list(sessions), j = Self.list(joins)
        return await change { try $0.markSeen(s, joinsJSON: j) }
    }

    // "It wasn't me": another device of mine that joined after this one.
    func removeDevice(_ id: String) async -> String? {
        await change { try $0.removeDevice(id) }
    }

    // After signing out: the engine forgot it all when the device left.
    func forget() {
        view = SharingView()
        problem = nil
        refreshed = nil
        toast = nil
    }

    func say(_ text: String) {
        toast = text
        UIAccessibility.post(notification: .announcement, argument: text)
        Task { [weak self] in
            try? await Task.sleep(nanoseconds: 3_000_000_000)
            if self?.toast == text { self?.toast = nil }
        }
    }

    private static func list(_ ids: [String]) -> String {
        guard !ids.isEmpty, let data = try? JSONEncoder().encode(ids) else { return "" }
        return String(data: data, encoding: .utf8) ?? ""
    }

    private func change(_ work: @escaping @Sendable (MobileSharing) throws -> Void) async -> String? {
        busy = true
        defer { busy = false }
        return await call(work)
    }

    // Runs work, then reads the view, off the main thread. nil: it worked.
    private func call(_ work: @escaping @Sendable (MobileSharing) throws -> Void) async -> String? {
#if DEBUG
        if picturing { return nil }
#endif
        let folder = Mesh.stateFolder, existing = sharing, queue = queue
        let (opened, text, failure): (MobileSharing?, String, String?) = await withCheckedContinuation { done in
            queue.async {
                var error: NSError?
                guard let s = existing ?? MobileNewSharing(folder, &error) else {
                    done.resume(returning: (nil, "", "Something went wrong. Try again."))
                    return
                }
                var problem: String?
                do { try work(s) } catch { problem = (error as NSError).localizedDescription }
                done.resume(returning: (s, s.view(), problem))
            }
        }
        if let opened {
            sharing = opened
            view = SharingView.parse(text)
        }
        return failure
    }
}

// Face ID, Touch ID or the passcode, and when it last worked. A device with
// Always allow lets this iPhone in without anyone there being asked, trusting
// the word that its person confirmed in the last 60 seconds.
@MainActor
final class UserCheck {
    static let shared = UserCheck()
    // A clock that keeps counting while the phone sleeps.
    private var confirmed: ContinuousClock.Instant?

    var isFresh: Bool {
        guard let confirmed else { return false }
        let elapsed = confirmed.duration(to: .now).components
        return UserCheckWindow.fresh(elapsed: Double(elapsed.seconds) + Double(elapsed.attoseconds) / 1e18)
    }

    // false: cancelled, failed, or nothing to confirm with. The other side is
    // then asked, as for any device.
    func confirm(reason: String) async -> Bool {
        let context = LAContext()
        var error: NSError?
        guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &error) else { return false }
        do {
            guard try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) else { return false }
            confirmed = .now
            return true
        } catch {
            return false
        }
    }
}
