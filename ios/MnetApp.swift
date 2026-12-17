import SwiftUI

// Mnet for iPhone: your team's devices, one tap away. The engine is the Go
// node of every other platform (Mnet.xcframework, built from mobile/).
@main
struct MnetApp: App {
    @StateObject private var mesh = Mesh()
    @StateObject private var sharing = SharingStore()
    @Environment(\.scenePhase) private var phase

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(mesh)
                .environmentObject(sharing)
                .tint(Ink.accentText)
                .onOpenURL { mesh.open($0.absoluteString) }
                .onChange(of: phase) { now in
                    mesh.active(now == .active)
                    // Notices and who can see this iPhone, at most once a minute.
                    if now == .active && mesh.joined { Task { await sharing.refresh(force: false) } }
                }
                .onAppear {
                    mesh.active(true)
                    Task { await sharing.load() }
                }
        }
    }
}
