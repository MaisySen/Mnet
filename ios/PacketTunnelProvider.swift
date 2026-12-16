import Mnet
import Network
import NetworkExtension

// Owns exactly one node from creation through prepare/settings/start or terminal
// failure/stop. No callback closes or starts a node belonging to a later run.
//
// The app joins the network and passes the joined identity in the start
// request (mobile/handover.go). It is kept in this extension's own private
// folder, so iOS can also start the tunnel without the app, after a restart.
final class PacketTunnelProvider: NEPacketTunnelProvider {
    private let lifecycle = TunnelLifecycle<MobileNode, NEPacketTunnelNetworkSettings>(close: { $0.close() })
    private let path = NWPathMonitor()
    private var lastPath: String?

    private static func failure(_ code: String) -> NSError {
        NSError(domain: "au.fintex.mnet", code: 5, userInfo: [NSLocalizedDescriptionKey: "mnet:" + code])
    }

    private static func stateFolder() throws -> String {
        var dir = FileManager.default.urls(for: .libraryDirectory, in: .userDomainMask).first!.appendingPathComponent("state")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try dir.setResourceValues(values)
        return dir.path
    }

    override func startTunnel(options: [String: NSObject]?, completionHandler: @escaping (Error?) -> Void) {
        let identity = options?["identity"] as? String
        var server = "", network = "", name = ""

        lifecycle.start(make: {
            let dir = try Self.stateFolder()
            var error: NSError?
            if let identity = identity, !MobileImportIdentity(dir, identity, &error) { throw Self.failure("other") }
            server = MobileSavedServer(dir)
            network = MobileSavedNetwork(dir)
            name = MobileSavedName(dir)
            // Without an identity there is nothing to connect to.
            guard !server.isEmpty else { throw Self.failure("other") }
            guard let node = MobileNewNode(dir, &error) else { throw Self.failure("other") }
            return node
        }, prepare: { node in
            var prepareError: NSError?
            let ipv4 = node.prepare(server, network: network, name: name, authKey: "", error: &prepareError)
            if prepareError != nil { throw Self.failure(node.lastFailureCode()) }
            let settings = NEPacketTunnelNetworkSettings(tunnelRemoteAddress: "127.0.0.1")
            settings.mtu = 1280
            let v4 = NEIPv4Settings(addresses: [ipv4], subnetMasks: ["255.192.0.0"])
            v4.includedRoutes = [NEIPv4Route(destinationAddress: "100.64.0.0", subnetMask: "255.192.0.0"),
                                 NEIPv4Route(destinationAddress: "198.18.0.53", subnetMask: "255.255.255.255")]
            settings.ipv4Settings = v4
            settings.dnsSettings = NEDNSSettings(servers: ["198.18.0.53"])
            settings.dnsSettings?.matchDomains = ["mnet"]
            return settings
        }, apply: { settings, done in
            self.setTunnelNetworkSettings(settings, completionHandler: done)
        }, activate: { node in
            do {
                try node.start(Flow(self.packetFlow), server: server, network: network, name: name, authKey: "")
            } catch { throw Self.failure(node.lastFailureCode()) }
        }, completion: { error in
            if error == nil { self.watchNetwork() }
            completionHandler(error)
        })
    }

    // Wi-Fi to mobile data and back: the node replaces its connections at once
    // instead of waiting for the old ones to time out.
    private func watchNetwork() {
        path.pathUpdateHandler = { [weak self] now in
            guard let self = self else { return }
            let description = "\(now.status) " + now.availableInterfaces.filter { $0.type != .other }.map(\.name).joined(separator: " ")
            defer { self.lastPath = description }
            guard let last = self.lastPath, last != description, now.status == .satisfied else { return }
            self.lifecycle.withCurrent { $0?.networkChanged() }
        }
        path.start(queue: DispatchQueue(label: "au.fintex.mnet.path"))
    }

    override func wake() { lifecycle.withCurrent { $0?.networkChanged() } }

    // The app asks for the status to show and, while viewing a screen, for
    // the devices on the network. Neither answer holds a key or credential.
    override func handleAppMessage(_ message: Data, completionHandler: ((Data?) -> Void)?) {
        guard let completionHandler = completionHandler else { return }
        let question = String(data: message, encoding: .utf8)
        lifecycle.withCurrent { node in
            switch question {
            case "status": completionHandler(node.map { Data($0.status().utf8) })
            case "viewer-map": completionHandler(node.map { Data($0.viewerMap().utf8) })
            default: completionHandler(nil)
            }
        }
    }

    override func stopTunnel(with reason: NEProviderStopReason, completionHandler: @escaping () -> Void) {
        path.cancel()
        lifecycle.stop(completion: completionHandler)
    }
}
