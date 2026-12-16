@preconcurrency import Mnet
import SwiftUI
import UIKit

// Viewing another device's screen. The pictures are received and drawn here,
// in the app; the extension only carries the encrypted traffic and says who
// is on the network (mobile/meshviewer.go).
@MainActor
final class ViewerModel: ObservableObject {
    enum Stage: Equatable { case asking, viewing, reconnecting, ended(String) }
    @Published private(set) var stage = Stage.asking
    @Published private(set) var picture: UIImage?
    @Published private(set) var slow = false
    @Published private(set) var control = "unavailable"
    @Published private(set) var controlReason = ""

    let device: TeamDevice
    private let mesh: Mesh
    private var viewer: MobileMeshViewer?
    private var pending: MobileSessionConnect?
    private var session: MobileSessionViewer?
    private var run = 0 // a callback of an older attempt changes nothing
    private var answered = false
    private var retry: UInt64 = 1
    private var lastFrame = Date.distantPast
    private var tasks: [Task<Void, Never>] = []

    init(device: TeamDevice, mesh: Mesh) {
        self.device = device
        self.mesh = mesh
    }

    func ask() {
        close()
        guard let viewer = MobileNewMeshViewer() else {
            stage = .ended("Something went wrong. Try again.")
            return
        }
        self.viewer = viewer
        answered = false
        retry = 1
        stage = .asking
        tasks.append(Task { [weak self] in
            // The engine trusts what it hears about the network for a few seconds only.
            var first = true
            while !Task.isCancelled {
                guard let self else { return }
                if let map = await self.mesh.ask("viewer-map") { viewer.update(map) }
                if Task.isCancelled { return }
                if first {
                    first = false
                    self.connect()
                }
                self.slow = Date().timeIntervalSince(self.lastFrame) > 4
                try? await Task.sleep(nanoseconds: 1_000_000_000)
            }
        })
        tasks.append(Task { [weak self] in
            try? await Task.sleep(nanoseconds: 30_000_000_000)
            guard let self, !Task.isCancelled, !self.answered else { return }
            self.end("No answer from \(self.device.person).")
        })
    }

    private func connect() {
        guard let viewer else { return }
        run += 1
        let mine = run
        guard let attempt = try? viewer.newSessionConnect() else {
            end("Something went wrong. Try again.")
            return
        }
        pending = attempt
        let events = ViewerEvents(
            frame: { [weak self] image in Task { @MainActor in self?.show(image, mine) } },
            closed: { [weak self] in Task { @MainActor in self?.dropped(mine, "") } },
            control: { [weak self] text in Task { @MainActor in self?.controlChanged(text, mine) } })
        let address = device.address
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            do {
                let session = try attempt.connect(withControl: address, cb: events, controlCB: events)
                Task { @MainActor in
                    guard let self, self.run == mine, self.viewer != nil else {
                        session.close()
                        return
                    }
                    self.started(session, mine)
                }
            } catch {
                let why = error.localizedDescription
                Task { @MainActor in self?.dropped(mine, why) }
            }
        }
    }

    private func started(_ session: MobileSessionViewer, _ mine: Int) {
        pending = nil
        self.session = session
        answered = true
        retry = 1
        stage = .viewing
        lastFrame = Date()
        controlChanged(session.controlStatus(), mine)
    }

    private func dropped(_ from: Int, _ why: String) {
        guard from == run, viewer != nil else { return }
        // These two endings are answers from the other side, not failures.
        if why.hasSuffix("session: refused: refused") {
            end("\(device.person) declined.")
            return
        }
        if why.hasSuffix("session: not sharing"), answered {
            end("\(device.person) stopped sharing.")
            return
        }
        run += 1
        pending = nil
        let old = session
        session = nil
        DispatchQueue.global().async { old?.close() }
        control = "unavailable"
        if answered { stage = .reconnecting }
        let wait = retry
        retry = min(retry * 2, 15)
        let expected = run
        tasks.append(Task { [weak self] in
            try? await Task.sleep(nanoseconds: wait * 1_000_000_000)
            guard let self, !Task.isCancelled, self.run == expected else { return }
            self.connect()
        })
    }

    private func show(_ image: UIImage, _ from: Int) {
        guard from == run else { return }
        picture = image
        lastFrame = Date()
        slow = false
    }

    private func controlChanged(_ text: String, _ from: Int) {
        struct State: Decodable { var state: String?; var reason: String? }
        guard from == run else { return }
        let next = try? JSONDecoder().decode(State.self, from: Data(text.utf8))
        control = next?.state ?? "unavailable"
        controlReason = next?.reason ?? ""
    }

    func toggleControl() {
        guard let session else { return }
        let cancel = control == "pending"
        DispatchQueue.global(qos: .userInitiated).async {
            if cancel { try? session.cancelControlRequest() } else { try? session.requestControl() }
        }
    }

    // One finished tap, in the other screen's own pixels. Only after its owner allowed control.
    func tap(_ point: CGPoint, in size: CGSize) {
        guard control == "allowed", let session, let picture, size.width > 0, size.height > 0 else { return }
        let x = Int(point.x / size.width * picture.size.width)
        let y = Int(point.y / size.height * picture.size.height)
        guard x >= 0, y >= 0, x < Int(picture.size.width), y < Int(picture.size.height) else { return }
        DispatchQueue.global(qos: .userInitiated).async {
            try? session.sendInputJSON("{\"kind\":\"pointer\",\"x\":\(x),\"y\":\(y),\"button\":\"left\",\"action\":\"click\"}")
        }
    }

    private func end(_ words: String) {
        close()
        stage = .ended(words)
    }

    func close() {
        run += 1
        tasks.forEach { $0.cancel() }
        tasks = []
        let oldPending = pending, oldSession = session, oldViewer = viewer
        pending = nil
        session = nil
        viewer = nil
        picture = nil
        control = "unavailable"
        DispatchQueue.global().async {
            oldPending?.cancel()
            oldSession?.close()
            oldViewer?.close()
        }
    }
}

// The engine calls these on its own threads.
private final class ViewerEvents: NSObject, MobileViewerCallbacksProtocol, MobileControlCallbacksProtocol {
    private let frame: (UIImage) -> Void
    private let closed: () -> Void
    private let control: (String) -> Void

    init(frame: @escaping (UIImage) -> Void, closed: @escaping () -> Void, control: @escaping (String) -> Void) {
        self.frame = frame
        self.closed = closed
        self.control = control
    }

    func onFrame(_ jpeg: Data?) {
        // Decoded here so the main thread only draws.
        guard let jpeg, let image = UIImage(data: jpeg, scale: 1) else { return }
        frame(image.preparingForDisplay() ?? image)
    }
    func onChat(_ msgJSON: String?) {}
    func onClosed() { closed() }
    func onControl(_ stateJSON: String?) { control(stateJSON ?? "") }
}

struct ViewerPage: View {
    let device: TeamDevice
    @EnvironmentObject private var mesh: Mesh
    var body: some View { ViewerScreen(model: ViewerModel(device: device, mesh: mesh)) }
}

private struct ViewerScreen: View {
    @StateObject private var model: ViewerModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    @State private var zoom: CGFloat = 1
    @State private var zoomed: CGFloat = 1
    @State private var offset = CGSize.zero
    @State private var moved = CGSize.zero

    init(model: @autoclosure @escaping () -> ViewerModel) {
        _model = StateObject(wrappedValue: model())
    }

    var body: some View {
        Group {
            switch model.stage {
            case .asking: answer("Asking \(model.device.person)…", waiting: true)
            case .ended(let words): answer(words, waiting: false)
            case .viewing, .reconnecting: viewing
            }
        }
        .onAppear { model.ask() }
        .onDisappear { model.close() }
        // iOS stops the app in the background, so the session ends there openly.
        .onChange(of: phase) { now in
            if now == .background { dismiss() }
        }
    }

    private func answer(_ words: String, waiting: Bool) -> some View {
        VStack(spacing: 16) {
            Spacer()
            Avatar(name: model.device.person, key: "p-" + (model.device.owner_id ?? model.device.name), size: 88, grey: !waiting)
                .padding(18)
                .overlay(Circle().stroke(Ink.accentText.opacity(waiting ? 0.3 : 0), lineWidth: 2))
            Text(words).font(.title2.bold()).multilineTextAlignment(.center).accessibilityAddTraits(.isHeader)
            Text(model.device.label).foregroundStyle(Ink.muted)
            Spacer()
            if !waiting { Button("Ask again") { model.ask() }.buttonStyle(BigButton()) }
            Button(waiting ? "Cancel" : "Close") { dismiss() }.buttonStyle(BigButton(primary: false))
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .foregroundStyle(Ink.label)
        .background(Ink.canvas)
    }

    private var viewing: some View {
        VStack(spacing: 8) {
            bar
            GeometryReader { space in screen(in: space.size) }
                .overlay(Rectangle().stroke(model.control == "allowed" ? Color.green : Color.clear, lineWidth: 2))
            Text(controlHint).font(.footnote).foregroundStyle(Color.white.opacity(0.75))
                .multilineTextAlignment(.center).padding(.horizontal, 16)
        }
        .foregroundStyle(.white)
        .background(Color.black.ignoresSafeArea())
    }

    private var bar: some View {
        let poor = model.slow || model.stage == .reconnecting
        return HStack(spacing: 10) {
            Button("End") { dismiss() }
                .padding(.horizontal, 18)
                .frame(minHeight: 44)
                .background(Color(red: 0.84, green: 0, blue: 0.08))
                .clipShape(Capsule())
                .accessibilityLabel("End viewing")
            VStack(spacing: 2) {
                Text(model.device.label).font(.subheadline.weight(.medium)).lineLimit(1)
                Text(model.stage == .reconnecting ? "Reconnecting…" : model.slow ? "Slow" : "Good")
                    .font(.caption).foregroundStyle(poor ? Color.orange : Color.green)
            }
            .frame(maxWidth: .infinity)
            .accessibilityElement(children: .combine)
            Button(controlLabel) { model.toggleControl() }
                .font(.subheadline.weight(.medium))
                .padding(.horizontal, 14)
                .frame(minHeight: 44)
                .background(Color.white.opacity(0.16))
                .clipShape(Capsule())
                .disabled(!["available", "pending", "declined", "revoked"].contains(model.control))
        }
        .padding(.horizontal, 12)
    }

    private func screen(in space: CGSize) -> some View {
        ZStack {
            if let picture = model.picture, picture.size.width > 0, picture.size.height > 0 {
                let fit = min(space.width / picture.size.width, space.height / picture.size.height)
                let size = CGSize(width: picture.size.width * fit, height: picture.size.height * fit)
                Image(uiImage: picture).resizable().interpolation(.high)
                    .frame(width: size.width, height: size.height)
                    .gesture(SpatialTapGesture().onEnded { model.tap($0.location, in: size) })
                    .scaleEffect(zoom)
                    .offset(offset)
                    .accessibilityLabel("The screen of \(model.device.label)")
            } else {
                Text("Waiting for \(model.device.person)'s screen…")
            }
        }
        .frame(width: space.width, height: space.height)
        .contentShape(Rectangle())
        .clipped()
        .simultaneousGesture(pinch)
        .simultaneousGesture(drag(in: space))
    }

    private var pinch: some Gesture {
        MagnificationGesture()
            .onChanged { zoom = min(max(zoomed * $0, 1), 6) }
            .onEnded { _ in
                zoomed = zoom
                if zoom == 1 {
                    offset = .zero
                    moved = .zero
                }
            }
    }

    private func drag(in space: CGSize) -> some Gesture {
        DragGesture(minimumDistance: 12)
            .onChanged { change in
                guard zoom > 1 else { return }
                // Never far enough to lose the picture.
                let x = space.width * (zoom - 1) / 2, y = space.height * (zoom - 1) / 2
                offset = CGSize(width: min(max(moved.width + change.translation.width, -x), x),
                                height: min(max(moved.height + change.translation.height, -y), y))
            }
            .onEnded { _ in moved = offset }
    }

    private var controlLabel: String {
        switch model.control {
        case "pending": return "Cancel request"
        case "allowed": return "Control on"
        case "paused": return "Control paused"
        case "unavailable": return "View only"
        default: return "Ask for control"
        }
    }

    private var controlHint: String {
        let person = model.device.person
        if model.controlReason == "host-setting", model.control == "declined" || model.control == "revoked" {
            return "\(person) needs to turn on a setting first. Viewing continues."
        }
        switch model.control {
        case "pending": return "Waiting for \(person) to allow control."
        case "allowed": return "Control is on. \(person) can stop it at any time."
        case "paused": return "Control is paused. Viewing continues."
        case "declined": return "Control was declined. Viewing continues."
        case "revoked": return "\(person) stopped control. Viewing continues."
        default: return "View only. Pinch to zoom."
        }
    }
}
