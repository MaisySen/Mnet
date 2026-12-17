import AuthenticationServices
@preconcurrency import Mnet
import Network
import NetworkExtension
import SwiftUI

// The one owner of joining, the connection and its status. The app joins the
// workspace, because it can show what went wrong, and hands the identity to
// the packet tunnel extension when it starts it (mobile/handover.go). Nothing
// here logs, and no code, key or credential reaches a screen or UserDefaults.
@MainActor
final class Mesh: NSObject, ObservableObject {
    static let control = "https://mnet-control.onrender.com"
    // Keys of what the pages show. None of it is secret.
    private enum Saved { static let workspace = "workspace", device = "device_label", off = "switched_off", explained = "vpn_explained" }

    @Published private(set) var joined = false
    @Published private(set) var workspace = ""
    @Published private(set) var deviceLabel = ""
    @Published private(set) var status: MeshStatus?
    @Published private(set) var vpn: NEVPNStatus = .invalid
    @Published private(set) var busy = false
    @Published private(set) var offline = false
    @Published private(set) var switchedOff = false
    @Published private(set) var needsExplanation = false
    @Published private(set) var removed = false
    @Published var note: String?
    // An add link waits here, unused, until the person agrees.
    @Published var pendingAdd: String?
    @Published var pendingInvite: MnetInvite?
    // Joining with an invite can wait for an administrator, so it can be cancelled.
    @Published private(set) var joining: MobileNode?

    private let path = NWPathMonitor()
    private var manager: NETunnelProviderManager?
    private var session: ASWebAuthenticationSession?
    private var poll: Task<Void, Never>?
    private let defaults = UserDefaults.standard

    private nonisolated static let folder: String = {
        var dir = FileManager.default.urls(for: .libraryDirectory, in: .userDomainMask).first!.appendingPathComponent("identity")
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        // A backup restored on another phone must not be this phone.
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try? dir.setResourceValues(values)
        return dir.path
    }()

    // The app's own folder, where it joined. Sharing (SharingStore) works on
    // it; the extension never does.
    nonisolated static var stateFolder: String { folder }

    override init() {
        super.init()
        workspace = defaults.string(forKey: Saved.workspace) ?? ""
        deviceLabel = defaults.string(forKey: Saved.device) ?? ""
        switchedOff = defaults.bool(forKey: Saved.off)
        joined = Self.identity() != nil
        needsExplanation = joined && !defaults.bool(forKey: Saved.explained)
#if DEBUG
        if let page = defaults.string(forKey: "mnet-preview") { preview(page); return }
#endif
        path.pathUpdateHandler = { [weak self] p in
            let offline = p.status != .satisfied
            Task { @MainActor in self?.offline = offline }
        }
        path.start(queue: .global(qos: .utility))
        NotificationCenter.default.addObserver(forName: .NEVPNStatusDidChange, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.vpnChanged() }
        }
    }

    private nonisolated static func identity() -> String? {
        var error: NSError?
        let text = MobileExportIdentity(folder, &error)
        return error == nil && !text.isEmpty ? text : nil
    }

    var workspaceName: String { workspace.isEmpty ? "your workspace" : workspace }
    // A Multies workspace, as far as this iPhone can tell (MeshStatus.isWorkspace).
    var isWorkspace: Bool { status?.isWorkspace ?? false }

    func isMine(_ device: TeamDevice) -> Bool {
        let me = status?.me?.owner_id ?? ""
        return !me.isEmpty && device.owner_id == me
    }
    var connected: Bool { vpn == .connected && status?.status == "up" }

    // MARK: Joining

    // Blocking engine calls run off the main thread, one at a time.
    private func engine(_ work: @escaping @Sendable (NSErrorPointer) -> String) async -> Result<String, NSError> {
        await withCheckedContinuation { done in
            DispatchQueue.global(qos: .userInitiated).async {
                var error: NSError?
                let text = work(&error)
                done.resume(returning: error.map { .failure($0) } ?? .success(text))
            }
        }
    }

    func signIn() {
        guard !busy, !joined else { return }
        busy = true
        note = nil
        Task {
            let control = Self.control, folder = Self.folder, name = suggestedName
            // The first call also wakes the server, which sleeps when nobody uses it.
            switch await engine({ MobileMultiesConfig(control, $0) }) {
            case .failure(let e): fail(e, adding: false)
            case .success(let text):
                struct Config: Decodable { var enabled: Bool?; var multies_url: String? }
                guard let c = try? JSONDecoder().decode(Config.self, from: Data(text.utf8)), c.enabled == true,
                      let page = c.multies_url, !page.isEmpty else {
                    stopJoining(JoinProblem.words("not-enabled", adding: false, offline: offline))
                    return
                }
                switch await engine({ MobileMultiesBeginSignIn(folder, control, page, name, $0) }) {
                case .failure(let e): fail(e, adding: false)
                case .success(let address):
                    guard let url = URL(string: address), url.scheme == "https" else { stopJoining(JoinProblem.cantReach); return }
                    guard let answer = await approve(url) else {
                        MobileMultiesCancelSignIn(folder)
                        stopJoining(nil)
                        return
                    }
                    finish(await engine({ MobileMultiesCompleteSignIn(folder, answer, $0) }), adding: false)
                }
            }
        }
    }

    // Apple's sign-in sheet. Only this app receives the answer, and the
    // person's Multies sign-in in Safari is used when there is one.
    private func approve(_ url: URL) async -> String? {
        await withCheckedContinuation { done in
            let s = ASWebAuthenticationSession(url: url, callbackURLScheme: "mnet") { [weak self] answer, _ in
                Task { @MainActor in self?.session = nil }
                done.resume(returning: answer?.absoluteString)
            }
            s.presentationContextProvider = self
            session = s
            // A session that cannot start calls the handler itself.
            s.start()
        }
    }

    // A link Multies opened. Nothing is used until the person agrees.
    func open(_ link: String) {
        guard link.hasPrefix("mnet://multies") else {
            if joined { note = "This iPhone is already in \(workspaceName). Sign out in Settings first, then open the invite again." }
            else if let invite = MnetInvite.parse(link) { pendingInvite = invite }
            else { note = MnetInvite.refusal }
            return
        }
        if joined {
            note = "This iPhone is already in \(workspaceName). To add it to another workspace, sign out in Settings first."
        } else if MobileMultiesAddCode(link).isEmpty {
            note = JoinProblem.words("bad-link", adding: true, offline: offline)
        } else {
            pendingAdd = link
        }
    }

    func join(_ invite: MnetInvite) {
        guard !busy, !joined else { return }
        pendingInvite = nil
        note = nil
        var error: NSError?
        guard let node = MobileNewNode(Self.folder, &error) else {
            note = JoinProblem.words("failed", adding: true, offline: offline)
            return
        }
        busy = true
        joining = node
        Task {
            let result = await engine { failure in
                // The whole engine is not needed to join: it starts in the extension.
                defer { node.close() }
                _ = node.prepare(invite.server, network: invite.network, name: "iphone", authKey: invite.key, error: failure)
                return failure?.pointee == nil ? "" : node.lastFailureCode()
            }
            let cancelled = joining == nil
            joining = nil
            busy = false
            if Self.identity() != nil, case .success = result {
                welcome(workspace: invite.network, device: "")
            } else if !cancelled {
                note = InviteProblem.words(node.lastFailureCode())
            }
        }
    }

    func cancelJoin() {
        let node = joining
        joining = nil
        DispatchQueue.global().async { node?.close() }
    }

    func add(_ link: String, name: String) {
        guard !busy, !joined else { return }
        busy = true
        note = nil
        pendingAdd = nil
        let control = Self.control, folder = Self.folder
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? suggestedName : name
        Task {
            finish(await engine({ MobileMultiesAddDevice(folder, control, link, name, $0) }), adding: true)
        }
    }

    // The name was changed with Multies' agreement.
    func renamed(_ name: String) {
        deviceLabel = name
        defaults.set(name, forKey: Saved.device)
    }

    // iOS gives an app only "iPhone", so the person can change it.
    var suggestedName: String { UIDevice.current.name.isEmpty ? "iPhone" : UIDevice.current.name }

    private func stopJoining(_ words: String?) {
        busy = false
        note = words
    }

    private func fail(_ error: NSError, adding: Bool) {
        busy = false
        note = JoinProblem.words(error.localizedDescription, adding: adding, offline: offline)
    }

    private func finish(_ result: Result<String, NSError>, adding: Bool) {
        switch result {
        case .failure(let e): fail(e, adding: adding)
        case .success(let text):
            struct Joined: Decodable { var workspace_name: String?; var device_name: String? }
            let j = try? JSONDecoder().decode(Joined.self, from: Data(text.utf8))
            busy = false
            welcome(workspace: j?.workspace_name ?? "", device: j?.device_name ?? "")
        }
    }

    private func welcome(workspace name: String, device: String) {
        workspace = name
        deviceLabel = device
        defaults.set(name, forKey: Saved.workspace)
        defaults.set(device, forKey: Saved.device)
        defaults.set(false, forKey: Saved.off)
        switchedOff = false
        removed = false
        joined = true
        needsExplanation = !defaults.bool(forKey: Saved.explained)
        if !needsExplanation { turnOn() }
    }

    // MARK: The connection

    func explained() {
        defaults.set(true, forKey: Saved.explained)
        needsExplanation = false
        turnOn()
    }

    private func load() async throws -> NETunnelProviderManager? {
        let all = try await NETunnelProviderManager.loadAllFromPreferences()
        let ids = all.map { ($0.protocolConfiguration as? NETunnelProviderProtocol)?.providerBundleIdentifier }
        return try TunnelManagerPolicy.selectedIndex(in: ids).map { all[$0] }
    }

    func turnOn() {
        guard joined, !busy, let identity = Self.identity() else { return }
        busy = true
        note = nil
        Task {
            defer { busy = false }
            do {
                let m = try await load() ?? NETunnelProviderManager()
                let proto = NETunnelProviderProtocol()
                proto.providerBundleIdentifier = TunnelManagerPolicy.providerBundleIdentifier
                proto.serverAddress = "Mnet"
                m.protocolConfiguration = proto
                m.localizedDescription = "Mnet"
                m.isEnabled = true
                // iOS brings Mnet back by itself after a restart or a lost network.
                m.onDemandRules = [NEOnDemandRuleConnect()]
                m.isOnDemandEnabled = true
                try await m.saveToPreferences()
                try await m.loadFromPreferences()
                manager = m
                defaults.set(false, forKey: Saved.off)
                switchedOff = false
                try m.connection.startVPNTunnel(options: ["identity": identity as NSObject])
                vpnChanged()
            } catch let error as NEVPNError where error.code == .configurationReadWriteFailed {
                // The person tapped Don't Allow.
                needsExplanation = true
                defaults.set(false, forKey: Saved.explained)
                note = "Mnet needs the VPN permission to work."
            } catch {
                note = "Mnet could not connect. Try again. \(error.localizedDescription)"
            }
        }
    }

    func turnOff() {
        guard !busy else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                try await stop()
                defaults.set(true, forKey: Saved.off)
                switchedOff = true
            } catch { note = "Mnet could not be switched off. \(error.localizedDescription)" }
        }
    }

    // On-demand goes off first, or iOS would start the tunnel again at once.
    private func stop() async throws {
        guard let m = try await load() else { return }
        m.isOnDemandEnabled = false
        try await m.saveToPreferences()
        m.connection.stopVPNTunnel()
        for _ in 0..<50 where m.connection.status != .disconnected && m.connection.status != .invalid {
            try await Task.sleep(nanoseconds: 100_000_000)
        }
    }

    // Leaves the workspace: the device is removed there, then everything here.
    func signOut() {
        guard !busy else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                try await stop()
                let folder = Self.folder
                let left = await engine { error in
                    guard let node = MobileNewNode(folder, error) else { return "" }
                    defer { node.close() }
                    do { try node.leave() } catch let e as NSError { error?.pointee = e }
                    return ""
                }
                if case .failure = left {
                    note = "Mnet could not finish removing this iPhone from \(workspaceName). Try again."
                    return
                }
                // Removing the VPN also removes the extension's way to start.
                try await load()?.removeFromPreferences()
                manager = nil
                for key in [Saved.workspace, Saved.device, Saved.off, Saved.explained] { defaults.removeObject(forKey: key) }
                workspace = ""; deviceLabel = ""; status = nil; switchedOff = false; removed = false
                joined = false
                vpn = .invalid
            } catch { note = "Mnet could not stop the connection, so this iPhone is still in \(workspaceName). Try again." }
        }
    }

    // MARK: Status

#if DEBUG
    // Pictures of the pages in a simulator, which cannot run a VPN. Not in a release build.
    private var previewing = false
    private func preview(_ page: String) {
        previewing = true
        joined = page != "welcome"
        needsExplanation = page == "explain"
        workspace = "Fintex"
        deviceLabel = "Bidur's iPhone"
        vpn = .connected
        status = MeshStatus.parse("""
        {"status":"up","ipv4":"100.64.0.5","workspace_name":"Fintex","self":{"owner_id":"a","owner_name":"Bidur","platform":"ios"},"peers":[
        {"name":"pc","ipv4":"100.64.0.2","owner_id":"a","device_name":"Bidur's PC","platform":"windows","online":true,"device_id":"e2","your_access":"control","their_access":"see","always_for_me":"control"},
        {"name":"sam","ipv4":"100.64.0.3","owner_id":"b","owner_name":"Sam","device_name":"Sam's phone","platform":"android","online":true,"device_id":"e3","your_access":"view","their_access":"none"},
        {"name":"office","ipv4":"100.64.0.4","owner_id":"c","owner_name":"Maya","device_name":"Office laptop","platform":"windows","online":false,"last_seen_ms":0,"device_id":"e4","your_access":"control","their_access":"none"}],
        "seen":[{"device_id":"e5","device_name":"Meeting room PC","owner_id":"c","owner_name":"Maya","platform":"windows","online":true,"last_seen_ms":0,"your_access":"see"}]}
        """)
    }
#endif

    func active(_ on: Bool) {
#if DEBUG
        if previewing { return }
#endif
        poll?.cancel()
        poll = nil
        guard on else { return }
        poll = Task { [weak self] in
            if let self, self.manager == nil { self.manager = try? await self.load() }
            while !Task.isCancelled {
                guard let self else { return }
                await self.refresh()
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
        }
    }

    private func vpnChanged() {
        let next = manager?.connection.status ?? .invalid
        let was = vpn
        vpn = next
        if next == .disconnected || next == .invalid {
            status = nil
            if was == .connecting || was == .connected || was == .reasserting { explainStop() }
        } else if next == .connected { Task { await refresh() } }
    }

    private func explainStop() {
        guard !switchedOff, let connection = manager?.connection else { return }
        connection.fetchLastDisconnectError { [weak self] error in
            // The extension ends a failed start with "mnet:" and the engine's code.
            let text = (error as NSError?)?.localizedDescription ?? ""
            guard text.hasPrefix("mnet:") else { return }
            let code = String(text.dropFirst(5))
            Task { @MainActor in
                guard let self, self.joined, !self.busy else { return }
                if StartProblem.removed(code) { self.wasRemoved() }
                else { self.note = StartProblem.words(code, workspace: self.workspaceName) }
            }
        }
    }

    private func wasRemoved() {
        guard !removed else { return }
        removed = true
        // Nothing to come back to: stop iOS from starting the tunnel over and over.
        Task { try? await stop() }
    }

    func refresh() async {
        vpn = manager?.connection.status ?? .invalid
        guard vpn == .connected, let text = await ask("status"), let next = MeshStatus.parse(text) else { return }
        status = next
        if let name = next.workspace_name, !name.isEmpty, name != workspace {
            workspace = name
            defaults.set(name, forKey: Saved.workspace)
        }
        if let name = next.me?.device_name, !name.isEmpty, name != deviceLabel {
            deviceLabel = name
            defaults.set(name, forKey: Saved.device)
        }
        if next.removed == true { wasRemoved() }
    }

    // One question to the extension, which holds the engine.
    func ask(_ question: String) async -> String? {
        guard let s = manager?.connection as? NETunnelProviderSession, s.status == .connected else { return nil }
        return await withCheckedContinuation { done in
            do {
                try s.sendProviderMessage(Data(question.utf8)) { reply in
                    done.resume(returning: reply.flatMap { String(data: $0, encoding: .utf8) })
                }
            } catch { done.resume(returning: nil) }
        }
    }

    // MARK: What the pages say

    var headline: String {
        if removed { return "Removed from \(workspaceName)" }
        if switchedOff { return "Mnet is off" }
        if offline { return "Offline · \(workspaceName)" }
        return connected ? "Connected · \(workspaceName)" : "Connecting…"
    }

    var hint: String? {
        if removed { return "This iPhone was removed from \(workspaceName)." }
        if switchedOff { return "Turn it on to reach your team's devices." }
        if offline { return "You're offline. Mnet will reconnect by itself." }
        if status?.paused == true { return "Mnet is checking with Multies. Your devices will be back in a moment." }
        return connected ? nil : "The first connection can take up to a minute."
    }
}

extension Mesh: ASWebAuthenticationPresentationContextProviding {
    nonisolated func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        MainActor.assumeIsolated {
            let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            return scenes.flatMap(\.windows).first { $0.isKeyWindow } ?? ASPresentationAnchor()
        }
    }
}
