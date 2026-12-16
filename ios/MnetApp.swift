import SwiftUI

// Mnet for iPhone: your team's devices, one tap away. The engine is the Go
// node of every other platform (Mnet.xcframework, built from mobile/).
@main
struct MnetApp: App {
    @StateObject private var mesh = Mesh()
    @Environment(\.scenePhase) private var phase

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(mesh)
                .tint(Ink.accentText)
                .onOpenURL { mesh.open($0.absoluteString) }
                .onChange(of: phase) { mesh.active($0 == .active) }
                .onAppear { mesh.active(true) }
        }
    }
}
