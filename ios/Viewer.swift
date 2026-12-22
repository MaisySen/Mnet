import Combine
@preconcurrency import Mnet
import SwiftUI
import UIKit

// Viewing another device's screen. The pictures are received and drawn here,
// in the app; the extension only carries the encrypted traffic and says who
// is on the network (mobile/meshviewer.go).
@MainActor
final class ViewerModel: ObservableObject {
    @Published private(set) var stage = ViewerStage.idle
    @Published private(set) var picture: UIImage?
    @Published private(set) var slow = false
    @Published private(set) var control = "unavailable"
    @Published private(set) var controlReason = ""
    // The last request went with a fresh confirmation to a device that lets
    // this iPhone in without asking.
    @Published private(set) var opensItself = false
    // The other side was not sharing at the last try: said while waiting.
    @Published private(set) var notSharingYet = false
    @Published private(set) var broken = false
    // End was pressed: the page goes away.
    @Published private(set) var finished = false
    // The screen as video (VideoRenderer.swift). Each run has a renderer of its
    // own, which gets that run's units; the one shown is the newest that has
    // drawn a keyframe, so an earlier run's last picture stays, dimmed, while
    // the session comes back.
    @Published private(set) var video: VideoRenderer?
    @Published private(set) var videoSize: CGSize?
    // A keyframe came after the last picture: the video shows, not the picture,
    // which in a video stream is a still (the screen there is off).
    @Published private(set) var videoNewer = false
    // What the other phone takes besides taps (ControlState), the keyboard on
    // the screen for it, and Zoom: fingers here pinch and move the picture
    // rather than going to the phone, and a tap goes as a tap.
    @Published private(set) var inputs = ControlInputs()
    @Published private(set) var typing = false
    @Published private(set) var zooming = false

    let device: TeamDevice
    let mine: Bool
    private let mesh: Mesh
    private var flow = ViewerFlow()
    private var viewer: MobileMeshViewer?
    private var pending: MobileSessionConnect?
    private var session: MobileSessionViewer?
    private var run = 0 // a callback of an older attempt or session changes nothing
    private var checkDeclined = false
    private var lastFrame = Date.distantPast
    private var feeding: Task<Void, Never>?
    private var answerTimer: Task<Void, Never>?
    private var retryTimer: Task<Void, Never>?
    private var hold: BackgroundHold?
    private var backTry = 0
    private var observers: [NSObjectProtocol] = []
    private var incoming: VideoRenderer? // the current run's
    private var sizeWatch: AnyCancellable?
    private static let origin = ContinuousClock.now
    // Live touch (TouchForwarder.swift): the fingers down on the phone, and a
    // timer for a move held back or a finger held still. Every input goes out
    // on the one queue, in order.
    private let fingers = TouchForwarder()
    private let input = InputLine()
    private var fingerTimer: Timer?
    private var fingerTimerAt = 0

    init(device: TeamDevice, mine: Bool, mesh: Mesh) {
        self.device = device
        self.mine = mine
        self.mesh = mesh
    }

    // The page is covered: Mnet is not the active app.
    var covered: Bool {
#if DEBUG
        return pictureCovered
#else
        return false
#endif
    }

#if DEBUG
    // Pictures of the viewer's stages in a simulator (Pictures.swift). Nothing
    // connects: open() does nothing for these.
    private var picturing = false
    @Published private(set) var pictureCovered = false

    convenience init(picture page: String, device: TeamDevice, mine: Bool, mesh: Mesh) {
        self.init(device: device, mine: mine, mesh: mesh)
        picturing = true
        picture = Self.samplePicture()
        switch page {
        case "asking":
            stage = .asking
            picture = nil
        case "coming-back":
            stage = .comingBack
        case "ended":
            stage = .ended(.sessionEnded)
            picture = nil
        default:
            stage = .viewing
            control = "allowed"
            // A phone that takes all of it: its buttons and the keyboard show.
            inputs = ControlInputs(touch: true, nav: true, text: true)
        }
        pictureCovered = page == "cover"
    }

    // A made-up desktop: a window with lines of text, and a task bar.
    private static func samplePicture() -> UIImage {
        let size = CGSize(width: 1280, height: 800)
        return UIGraphicsImageRenderer(size: size).image { context in
            UIColor(red: 0.16, green: 0.32, blue: 0.55, alpha: 1).setFill()
            context.fill(CGRect(origin: .zero, size: size))
            UIColor.white.setFill()
            context.fill(CGRect(x: 140, y: 90, width: 1000, height: 560))
            UIColor(white: 0.9, alpha: 1).setFill()
            context.fill(CGRect(x: 140, y: 90, width: 1000, height: 56))
            UIColor(white: 0.8, alpha: 1).setFill()
            for row in 0..<8 {
                context.fill(CGRect(x: 190, y: 190 + row * 52, width: 900 - (row % 3) * 160, height: 22))
            }
            UIColor(white: 0.1, alpha: 0.9).setFill()
            context.fill(CGRect(x: 0, y: 740, width: 1280, height: 60))
        }
    }
#endif

    // The device as the latest status has it: what it allows now.
    var current: TeamDevice { TeamList.devices(mesh.status).first { $0.id == device.id } ?? device }
    // Who is asked: the person, or for my own device its name.
    var who: String { mine ? device.label : device.person }
    var showsVideo: Bool { videoNewer && video != nil && videoSize != nil }
    // The screen as it is shown, in the other screen's own pixels.
    var shownSize: CGSize? { showsVideo ? videoSize : picture?.size }
    // What the page offers now: only while viewing with control allowed, and
    // only what the other phone takes.
    var offer: ControlOffer { stage == .viewing ? ControlOffer(control: control, inputs: inputs) : ControlOffer() }
    // Fingers on the picture go to the phone as they move, once there is a
    // picture to map them through. Otherwise a finished tap goes, as it always has.
    var liveTouch: Bool {
        guard offer.touch, !zooming, let shown = shownSize else { return false }
        return shown.width >= 1 && shown.height >= 1
    }

    // The page opened. One MeshViewer serves the page until End, across
    // every drop and return.
    func open() {
#if DEBUG
        if picturing { return }
#endif
        guard viewer == nil, !finished, !broken else { return }
        guard let viewer = MobileNewMeshViewer() else {
            broken = true
            return
        }
        self.viewer = viewer
        observe()
        feeding = Task { [weak self] in
            // The engine trusts what it hears about the network for a few
            // seconds only, so this goes on in the background too.
            while !Task.isCancelled {
                guard let self else { return }
                await self.feed()
                if self.stage == .viewing { self.slow = Date().timeIntervalSince(self.lastFrame) > 4 }
                if TeamList.lostAccess(to: self.device, in: self.mesh.status) { self.send(.accessGone) }
                try? await Task.sleep(nanoseconds: 1_000_000_000)
            }
        }
        start()
    }

    // Ask again, after the session ended. Never done by itself.
    func askAgain() {
        guard flow.isEnded else { return }
        start()
    }

    // End, Cancel or Close: the only goodbye.
    func end() { send(.end) }

    private func start() {
        picture = nil
        dropVideo()
        opensItself = false
        send(.start(needsCheck: needsCheck()))
    }

    private func needsCheck() -> Bool {
        UserCheckWindow.needed(alwaysForMe: current.alwaysForMe, fresh: UserCheck.shared.isFresh, declined: checkDeclined)
    }

    private func send(_ event: ViewerEvent) {
        let effects = flow.handle(event, now: Self.seconds())
        stage = flow.stage
        notSharingYet = flow.notSharingYet
        // Out of viewing (away, coming back, reconnecting, ended), while the
        // session is still there: no finger stays down on the phone.
        settleOffer()
        for effect in effects { perform(effect) }
    }

    // A clock that keeps counting while the phone sleeps.
    private static func seconds() -> Double {
        let elapsed = origin.duration(to: .now).components
        return Double(elapsed.seconds) + Double(elapsed.attoseconds) / 1e18
    }

    private func perform(_ effect: ViewerEffect) {
        switch effect {
        case .confirm:
            let reason = ViewerWords.confirmReason(device.label)
            Task { [weak self] in
                let confirmed = await UserCheck.shared.confirm(reason: reason)
                guard let self else { return }
                // Cancelled or failed: the other side is asked instead, and
                // Face ID is not asked for again in this viewer.
                if !confirmed { self.checkDeclined = true }
                self.send(.checked)
            }
        case .connect:
            dial(ticket: nil)
        case .resume(let ticket):
            dial(ticket: ticket)
        case .back:
            comeBack()
        case .away:
            if let session { DispatchQueue.global(qos: .userInitiated).async { session.away() } }
        case .cancelAttempt:
            run += 1
            incoming?.stop()
            let attempt = pending
            pending = nil
            DispatchQueue.global().async { attempt?.cancel() }
        case .release:
            // Its connection is gone. No goodbye: that would end the session
            // the ticket comes back to. A finger still down is let go first,
            // while there is a session to tell.
            liftFingers()
            run += 1
            session = nil
            incoming?.stop() // its last picture stays, dimmed, while the session comes back
            control = "unavailable"
            inputs = ControlInputs()
            settleOffer()
        case .close:
            closeAll()
        case .startAnswerTimer:
            answerTimer?.cancel()
            answerTimer = Task { [weak self] in
                try? await Task.sleep(nanoseconds: UInt64(ViewerFlow.answerSeconds * 1_000_000_000))
                guard !Task.isCancelled else { return }
                self?.send(.answerTimeout)
            }
        case .stopAnswerTimer:
            answerTimer?.cancel()
            answerTimer = nil
        case .retry(let after):
            retryTimer?.cancel()
            retryTimer = Task { [weak self] in
                try? await Task.sleep(nanoseconds: UInt64(after * 1_000_000_000))
                guard let self, !Task.isCancelled else { return }
                self.send(.retryDue(needsCheck: self.needsCheck()))
            }
        case .beginBackgroundTask:
            holdOn()
        case .endBackgroundTask:
            letGo()
        case .dismiss:
            finished = true
        }
    }

    // One attempt: a new request, or with a ticket back to the same session.
    private func dial(ticket: String?) {
        guard let viewer else { return }
        run += 1
        let mine = run
        guard let attempt = try? viewer.newSessionConnect() else {
            Task { [weak self] in self?.failed(mine, "") }
            return
        }
        pending = attempt
        let renderer = newRenderer(mine)
        let events = ViewerEvents(
            frame: { [weak self] image in ViewerModel.onMain { self?.show(image, mine) } },
            video: { [weak self] data, key in
                // Told before the unit is handed on, so the main queue hears of
                // a keyframe before its size.
                ViewerModel.onMain { self?.videoUnit(key, mine) }
                renderer.enqueue(data, key: key)
            },
            closed: { [weak self] in Task { @MainActor in self?.lost(mine) } },
            control: { [weak self] text in Task { @MainActor in self?.controlChanged(text, mine) } })
        let address = device.address
        Task { [weak self] in
            await self?.feed()
            guard let self, self.run == mine else {
                DispatchQueue.global().async { attempt.cancel() }
                return
            }
            // Decided at the call, never earlier: true only within a minute of
            // Face ID, Touch ID or the passcode. The other side lets this
            // iPhone in without asking anyone there because of it.
            let verified = ticket == nil && UserCheck.shared.isFresh
            if ticket == nil { self.opensItself = verified && self.current.alwaysForMe >= .view }
            DispatchQueue.global(qos: .userInitiated).async { [weak self] in
                do {
                    let session: MobileSessionViewer
                    if let ticket {
                        session = try attempt.resumeSession(address, ticket: ticket, cb: events, control: events)
                    } else {
                        session = try attempt.connectSessionVerified(address, userVerified: verified, cb: events, control: events)
                    }
                    let next = session.resumeTicket()
                    Task { @MainActor in
                        guard let self, self.run == mine, self.viewer != nil else {
                            session.close() // it arrived after End
                            return
                        }
                        self.started(session, ticket: next)
                    }
                } catch {
                    let why = error.localizedDescription
                    Task { @MainActor in self?.failed(mine, why) }
                }
            }
        }
    }

    // From the engine's thread to the main actor, in the order the engine
    // called: a still and the keyframe after it must not change places.
    nonisolated private static func onMain(_ work: @escaping @MainActor @Sendable () -> Void) {
        DispatchQueue.main.async { MainActor.assumeIsolated { work() } }
    }

    // A renderer for one run, made before its session so that no unit waits.
    private func newRenderer(_ mine: Int) -> VideoRenderer {
        incoming?.stop()
        let renderer = VideoRenderer { [weak self] asking in
            Task { @MainActor in self?.askKeyFrame(asking, mine) }
        }
        incoming = renderer
        // The renderer tells its size on the main queue.
        sizeWatch = renderer.$size.sink { [weak self, weak renderer] size in
            MainActor.assumeIsolated {
                guard let self, let renderer else { return }
                self.videoSized(renderer, size, mine)
            }
        }
        return renderer
    }

    private func started(_ session: MobileSessionViewer, ticket: String) {
        pending = nil
        self.session = session
        lastFrame = Date()
        controlChanged(session.controlStatus(), run)
        send(.connected(ticket: ticket))
    }

    private func failed(_ from: Int, _ why: String) {
        guard from == run, viewer != nil else { return }
        pending = nil
        send(.failed(ViewerFailure(why)))
    }

    private func lost(_ from: Int) {
        guard from == run, session != nil else { return }
        send(.lost)
    }

    // Mnet is on the screen again: the connection may still be there.
    private func comeBack() {
        guard let session else {
            Task { [weak self] in self?.send(.back(ticket: nil)) }
            return
        }
        let mine = run
        backTry += 1
        let tryNumber = backTry
        // The system may have taken the video's decoder away while Mnet was
        // away: decoding starts again at the next keyframe.
        incoming?.flush()
        Task { [weak self] in
            await self?.feed()
            DispatchQueue.global(qos: .userInitiated).async { [weak self] in
                var next: String?
                do {
                    try session.back()
                    next = session.resumeTicket()
                } catch {
                    next = nil
                }
                Task { @MainActor in self?.backAnswered(tryNumber, mine, next) }
            }
            // After the phone was frozen the old connection can look alive for
            // a while. Do not wait for it: the ticket works either way, and the
            // new connection replaces the old one.
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            self?.backAnswered(tryNumber, mine, nil)
        }
    }

    private func backAnswered(_ tryNumber: Int, _ from: Int, _ next: String?) {
        guard tryNumber == backTry, from == run else { return }
        backTry += 1 // the later of the two answers changes nothing
        send(.back(ticket: next))
    }

    private func feed() async {
        guard let viewer, let map = await mesh.ask("viewer-map") else { return }
        viewer.update(map)
    }

    // The connection is held for as long as iOS allows in the background.
    private func holdOn() {
        guard hold == nil else { return }
        hold = BackgroundHold("Viewing") { [weak self] in
            guard let self else { return }
            self.hold = nil
            self.send(.backgroundExpired)
        }
    }

    private func letGo() {
        hold?.end()
        hold = nil
    }

    // Only leaving the app counts. Face ID, Control Centre and a call coming
    // in only make it inactive: the page is covered, a finger on it lets go on
    // the other phone and the keyboard goes; nothing else happens.
    private func observe() {
        let center = NotificationCenter.default
        observers = [
            center.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    self.send(.background)
                }
            },
            center.addObserver(forName: UIApplication.willResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    self.liftFingers()
                    self.stopTyping()
                }
            },
            center.addObserver(forName: UIApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    self.send(.foreground)
                }
            },
        ]
    }

    private func closeAll() {
        // A finger still down is let go first, while there is a session to tell.
        liftFingers()
        run += 1
        feeding?.cancel()
        answerTimer?.cancel()
        retryTimer?.cancel()
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers = []
        letGo()
        let attempt = pending, old = session, oldViewer = viewer
        pending = nil
        session = nil
        viewer = nil
        picture = nil
        dropVideo()
        incoming?.stop()
        incoming = nil
        sizeWatch = nil
        control = "unavailable"
        inputs = ControlInputs()
        settleOffer()
        DispatchQueue.global().async { attempt?.cancel() }
        guard let old else {
            DispatchQueue.global().async { oldViewer?.close() }
            return
        }
        // Close says goodbye in the background, for a few seconds. When Mnet
        // leaves the screen right after End, iOS keeps it running that long;
        // without the goodbye the other side shows this iPhone as away for
        // ten minutes. The MeshViewer is closed after it, as it would cut it off.
        let goodbye = BackgroundHold("Goodbye")
        DispatchQueue.global().async { old.close() }
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 7_000_000_000)
            DispatchQueue.global().async { oldViewer?.close() }
            goodbye.end()
        }
    }

    private func show(_ image: UIImage, _ from: Int) {
        guard from == run else { return }
        picture = image
        lastFrame = Date()
        slow = false
        // A still shows until the next keyframe, and an earlier run's video is over.
        if videoNewer { videoNewer = false }
        if video != nil && video !== incoming { dropVideo() }
    }

    // One unit of the screen's video: the screen is coming through, and a
    // keyframe shows the video again, over the last still.
    private func videoUnit(_ key: Bool, _ from: Int) {
        guard from == run else { return }
        lastFrame = Date()
        if slow { slow = false }
        if key && !videoNewer { videoNewer = true }
    }

    // The run's video drew its first keyframe, or changed size: it is what
    // shows from now on.
    private func videoSized(_ renderer: VideoRenderer, _ size: CGSize?, _ from: Int) {
        guard from == run, renderer === incoming, let size, size.width > 0, size.height > 0 else { return }
        if video !== renderer {
            video?.stop()
            video = renderer
        }
        if videoSize != size { videoSize = size }
    }

    private func dropVideo() {
        video?.stop()
        video = nil
        videoSize = nil
        videoNewer = false
    }

    // A renderer lost the picture: the other side is asked for a keyframe, off
    // the main thread, as taps are sent. A refusal (the screen is not video,
    // the session ended) is nothing to act on and does not count against the
    // next request.
    private func askKeyFrame(_ renderer: VideoRenderer, _ from: Int) {
        guard from == run, renderer === incoming, let session else { return }
        DispatchQueue.global(qos: .userInitiated).async {
            do {
                try session.requestKeyFrame()
            } catch {
                renderer.askFailed()
            }
        }
    }

    // The state, its reason and what the other phone takes all come from the
    // one status, so they change together.
    private func controlChanged(_ text: String, _ from: Int) {
        guard from == run else { return }
        let next = ControlState(json: text)
        control = next.state
        controlReason = next.reason
        if inputs != next.inputs { inputs = next.inputs }
        settleOffer()
    }

    func toggleControl() {
        guard stage == .viewing, let session else { return }
        let cancel = control == "pending"
        DispatchQueue.global(qos: .userInitiated).async {
            if cancel { try? session.cancelControlRequest() } else { try? session.requestControl() }
        }
    }

    // One finished tap, in the other screen's own pixels: those of the video or
    // the picture, whichever is shown. Only after its owner allowed control,
    // and not while the fingers go live (Zoom keeps the tap).
    func tap(_ point: CGPoint, in size: CGSize) {
        guard stage == .viewing, control == "allowed", !liveTouch, session != nil, let shown = shownSize,
              shown.width > 0, shown.height > 0, size.width > 0, size.height > 0 else { return }
        let x = Int(point.x / size.width * shown.width)
        let y = Int(point.y / size.height * shown.height)
        guard x >= 0, y >= 0, x < Int(shown.width), y < Int(shown.height) else { return }
        sendInput(ControlEvents.click(x: x, y: y), move: false)
    }

    // ---- Live touch, the other phone's buttons and typing -------------------

    // A finger on the touch layer (ControlOverlay.swift), at its point there,
    // with the picture as it is shown there. True when a finger that went down
    // started one on the phone.
    @discardableResult
    func finger(_ phase: FingerPhase, id: Int, x: Double, y: Double, in geometry: PictureGeometry?) -> Bool {
        let now = Self.millis()
        var out = fingers.place(geometry)
        if liveTouch && session != nil {
            switch phase {
            case .down: out += fingers.down(id, x: x, y: y, at: now)
            case .move: out += fingers.move(id, x: x, y: y, at: now)
            case .up: out += fingers.up(id, x: x, y: y, at: now)
            }
        } else {
            out += fingers.cancelAll()
        }
        forward(out)
        wake()
        return phase == .down && fingers.holds(id)
    }

    // The picture moved under the fingers: they let go. Called while the page
    // updates, so nothing published changes here.
    func placed(_ geometry: PictureGeometry?) {
        forward(fingers.place(geometry))
        wake()
    }

    // Every finger down on the other phone lets go, without a tap.
    func liftFingers() {
        forward(fingers.cancelAll())
        wake()
    }

    // Zoom on: fingers here pinch and move the picture, and a tap goes as a
    // tap. Off: they go to the phone again.
    func toggleZoom() {
        guard offer.touch else { return }
        liftFingers()
        zooming.toggle()
    }

    func navigate(_ key: String) {
        guard offer.nav else { return }
        sendInput(ControlEvents.nav(key), move: false)
    }

    func toggleTyping() {
        if typing {
            typing = false
        } else if offer.text {
            typing = true
        }
    }

    // The keyboard went without the Keyboard button.
    func keyboardClosed() {
        stopTyping()
    }

    func type(_ text: String) {
        guard offer.text else { return }
        for json in ControlEvents.typed(text) { sendInput(json, move: false) }
    }

    // Enter or backspace.
    func typeKey(_ key: String) {
        guard offer.text else { return }
        sendInput(ControlEvents.key(key), move: false)
    }

    private func stopTyping() {
        if typing { typing = false }
    }

    // What the page offers changed: what is no longer offered goes with it. A
    // finger stays down while control stays allowed for touch, the other
    // phone's word on it again in the middle of a swipe too.
    private func settleOffer() {
        let offered = offer
        if !offered.touch {
            liftFingers()
            if zooming { zooming = false }
        }
        if !offered.text { stopTyping() }
    }

    private func forward(_ out: [Outgoing]) {
        for one in out { sendInput(one.json, move: one.move) }
    }

    // Off the main thread, in order, on the one queue: a send can wait on a
    // slow link. A refusal (control ended, the session did) is nothing to act on.
    private func sendInput(_ json: String, move: Bool) {
        guard let session, !json.isEmpty else { return }
        input.send(json, move: move) { event in _ = try? session.sendInputJSON(event) }
    }

    // A move held back for its turn, or a finger held still saying where it is
    // again, when the forwarder next needs it. Kept in the common modes, so it
    // fires while a finger is tracked too.
    private func wake() {
        guard let at = fingers.nextAt else {
            fingerTimer?.invalidate()
            fingerTimer = nil
            return
        }
        if let timer = fingerTimer, timer.isValid, fingerTimerAt == at { return }
        fingerTimer?.invalidate()
        fingerTimerAt = at
        let timer = Timer(timeInterval: Double(max(0, at - Self.millis())) / 1000, repeats: false) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.fingerTimer = nil
                self.forward(self.fingers.tick(at: ViewerModel.millis()))
                self.wake()
            }
        }
        RunLoop.main.add(timer, forMode: .common)
        fingerTimer = timer
    }

    // Milliseconds of the clock the fingers are timed on.
    private static func millis() -> Int {
        Int(ProcessInfo.processInfo.systemUptime * 1000)
    }
}

#if DEBUG
// One stage of the viewer, for a picture (Pictures.swift).
struct ViewerPicture: View {
    let page: String
    let device: TeamDevice
    let mine: Bool
    @EnvironmentObject private var mesh: Mesh

    init(page: String, device: TeamDevice, mine: Bool) {
        self.page = page
        self.device = device
        self.mine = mine
    }

    var body: some View { ViewerScreen(model: ViewerModel(picture: page, device: device, mine: mine, mesh: mesh)) }
}
#endif

// One background task: iOS lets Mnet run on for a while after it leaves the
// screen. It ends once, by end() or when iOS says the time is up.
@MainActor
final class BackgroundHold {
    private var id = UIBackgroundTaskIdentifier.invalid

    init(_ name: String, expired: (@MainActor () -> Void)? = nil) {
        id = UIApplication.shared.beginBackgroundTask(withName: name) {
            // Called on the main thread. The task must end before this returns.
            MainActor.assumeIsolated {
                self.end()
                expired?()
            }
        }
    }

    func end() {
        guard id != .invalid else { return }
        UIApplication.shared.endBackgroundTask(id)
        id = .invalid
    }
}

// The engine calls these on its own threads. Nothing in it changes after it is
// made, and each closure only hands its value on, to the main actor or to the
// run's renderer, which has a queue of its own, so it is Sendable and can go to
// the queue that dials.
private final class ViewerEvents: NSObject, MobileViewerCallbacksProtocol, MobileControlCallbacksProtocol, Sendable {
    private let frame: @Sendable (UIImage) -> Void
    private let video: @Sendable (Data, Bool) -> Void
    private let closed: @Sendable () -> Void
    private let control: @Sendable (String) -> Void

    init(frame: @escaping @Sendable (UIImage) -> Void, video: @escaping @Sendable (Data, Bool) -> Void,
         closed: @escaping @Sendable () -> Void, control: @escaping @Sendable (String) -> Void) {
        self.frame = frame
        self.video = video
        self.closed = closed
        self.control = control
    }

    func onFrame(_ jpeg: Data?) {
        // The bytes are the engine's, lent for this call only, and an image
        // may read them later: they are copied first. Decoded here so the main
        // thread only draws.
        guard let jpeg else { return }
        let owned = Data([UInt8](jpeg))
        guard let image = UIImage(data: owned, scale: 1) else { return }
        frame(image.preparingForDisplay() ?? image)
    }
    // Read once per connection: the display layer decodes H.264 in hardware.
    func videoCodecs() -> String { "h264" }
    // In order with onFrame, from a keyframe, which carries its SPS and PPS in
    // front. The bytes are the engine's, lent for this call only.
    func onVideo(_ data: Data?, key: Bool) {
        guard let data, !data.isEmpty else { return }
        video(data, key)
    }
    func onChat(_ msgJSON: String?) {}
    func onClosed() { closed() }
    func onControl(_ stateJSON: String?) { control(stateJSON ?? "") }
}

struct ViewerPage: View {
    let device: TeamDevice
    @EnvironmentObject private var mesh: Mesh
    var body: some View { ViewerScreen(model: ViewerModel(device: device, mine: mesh.isMine(device), mesh: mesh)) }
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
            if model.broken {
                answer("Something went wrong. Try again.", model.device.label, waiting: false, askAgain: false)
            } else {
                switch model.stage {
                case .idle, .confirming, .asking:
                    waiting
                case .ended(let why):
                    ended(why)
                case .viewing, .away, .comingBack, .reconnecting, .closed:
                    viewing
                }
            }
        }
        // Leaving the app does not end the session. Whenever Mnet is not the
        // active app, the other screen is covered, so the app switcher and
        // anyone looking never see it.
        .overlay {
            if phase != .active || model.covered { cover }
        }
        .onAppear { model.open() }
        .onDisappear { model.end() }
        .onChange(of: model.finished) { done in
            if done { dismiss() }
        }
    }

    private var cover: some View {
        ZStack {
            Ink.canvas.ignoresSafeArea()
            VStack(spacing: 16) {
                BrandMark().frame(width: 96, height: 96)
                Text("Mnet").font(.largeTitle.bold()).foregroundStyle(Ink.label)
            }
        }
        .accessibilityHidden(true)
    }

    private func ended(_ why: ViewerEnding) -> some View {
        let words = ViewerWords.ending(why, who: model.who, label: model.device.label, mine: model.mine)
        return answer(words.title, words.detail, waiting: false, askAgain: words.askAgain)
    }

    private var waiting: some View {
        let words = model.stage == .confirming
            ? (title: ViewerWords.confirmTitle, detail: ViewerWords.confirmReason(model.device.label))
            : ViewerWords.asking(who: model.who, label: model.device.label, mine: model.mine, opensItself: model.opensItself, notSharingYet: model.notSharingYet)
        return answer(words.title, words.detail, waiting: true, askAgain: false)
    }

    private func answer(_ title: String, _ detail: String, waiting: Bool, askAgain: Bool) -> some View {
        VStack(spacing: 16) {
            Spacer()
            Avatar(name: model.device.person, key: "p-" + (model.device.owner_id ?? model.device.name), size: 88, grey: !waiting)
                .padding(18)
                .overlay(Circle().stroke(Ink.accentText.opacity(waiting ? 0.3 : 0), lineWidth: 2))
            Text(title).font(.title2.bold()).multilineTextAlignment(.center).accessibilityAddTraits(.isHeader)
            Text(detail).foregroundStyle(Ink.muted).multilineTextAlignment(.center)
            Spacer()
            if askAgain { Button("Ask again") { model.askAgain() }.buttonStyle(BigButton()) }
            Button(waiting ? "Cancel" : "Close") { model.end() }.buttonStyle(BigButton(primary: false))
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .foregroundStyle(Ink.label)
        .background(Ink.canvas)
    }

    // The picture stays, dimmed, while the session comes back.
    private var returning: Bool { model.stage == .comingBack || model.stage == .reconnecting }
    private var viewOnly: String? { DeviceWords.viewOnly(model.current, mine: model.mine) }

    private var viewing: some View {
        VStack(spacing: 8) {
            bar
            GeometryReader { space in screen(in: space.size) }
                .opacity(returning ? 0.35 : 1)
                .overlay {
                    if returning {
                        VStack(spacing: 12) {
                            ProgressView().tint(.white)
                            Text(model.stage == .comingBack ? ViewerWords.comingBack : "Reconnecting…").font(.headline)
                        }
                        .accessibilityElement(children: .combine)
                    }
                }
                // Only drawn: a swipe from the picture's edge (Back on a phone
                // with gesture navigation) goes to the picture under it.
                .overlay(Rectangle().stroke(model.control == "allowed" && !returning ? Color.green : Color.clear, lineWidth: 2).allowsHitTesting(false))
            if model.offer.any { tools }
            hint
        }
        .foregroundStyle(.white)
        .background(Color.black.ignoresSafeArea())
    }

    // The line at the foot. Where Zoom is offered, the room its words need is
    // kept whether it is on or not, so the picture does not change size with it.
    private var hint: some View {
        ZStack(alignment: .top) {
            if model.offer.touch { Text(controlHint(zooming: true)).hidden() }
            Text(controlHint(zooming: model.zooming))
        }
        .font(.footnote).foregroundStyle(Color.white.opacity(0.75))
        .multilineTextAlignment(.center).padding(.horizontal, 16)
    }

    // Under the picture, as on the phone itself, while control is on: Zoom for
    // a phone that takes live touch, its Back, Home, Recents and Notifications
    // for one that takes them, and the keyboard for one that takes typing.
    private var tools: some View {
        let offer = model.offer
        return HStack(spacing: 6) {
            if offer.touch {
                tool("plus.magnifyingglass", "Zoom", on: model.zooming) { model.toggleZoom() }
            }
            if offer.nav {
                tool("chevron.backward", "Back") { model.navigate("back") }
                tool("house", "Home") { model.navigate("home") }
                tool("square.on.square", "Recents") { model.navigate("recents") }
                tool("bell", "Notifications") { model.navigate("notifications") }
            }
            if offer.text {
                tool(model.typing ? "keyboard.chevron.compact.down" : "keyboard", "Keyboard", on: model.typing) { model.toggleTyping() }
                    // The field the keyboard types into, never seen.
                    .background { KeyInput(model: model, typing: model.typing).frame(width: 1, height: 1) }
            }
        }
        .padding(.horizontal, 12)
    }

    private func tool(_ symbol: String, _ label: String, on: Bool = false, action: @escaping @MainActor () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.title3)
                .frame(maxWidth: .infinity, minHeight: 44)
                .foregroundStyle(on ? Color.black : Color.white)
                .background(on ? Color.white : Color.white.opacity(0.16))
                .clipShape(Capsule())
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
        .accessibilityAddTraits(on ? AccessibilityTraits.isSelected : AccessibilityTraits())
    }

    private var bar: some View {
        let poor = model.slow || returning
        return HStack(spacing: 10) {
            Button("End") { model.end() }
                .padding(.horizontal, 18)
                .frame(minHeight: 44)
                .background(Color(red: 0.84, green: 0, blue: 0.08))
                .clipShape(Capsule())
                .accessibilityLabel("End viewing")
            VStack(spacing: 2) {
                Text(model.device.label).font(.subheadline.weight(.medium)).lineLimit(1)
                Text(model.stage == .comingBack ? ViewerWords.comingBack : model.stage == .reconnecting ? "Reconnecting…" : model.slow ? "Slow" : "Good")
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
                .disabled(model.stage != .viewing || viewOnly != nil || !["available", "pending", "declined", "revoked"].contains(model.control))
        }
        .padding(.horizontal, 12)
    }

    private func screen(in space: CGSize) -> some View {
        // Live touch: the touch layer lies over it all, and this page's own
        // pinch and drag are off, so two fingers pinch on the phone instead.
        let live = model.liveTouch
        let mask: GestureMask = live ? .subviews : .all
        return ZStack {
            if model.showsVideo, let renderer = model.video, let video = model.videoSize {
                let size = Self.fitted(video, in: space)
                VideoLayerView(renderer: renderer)
                    .frame(width: size.width, height: size.height)
                    // The video's own view takes no touches: a clear view of
                    // the same size takes the taps.
                    .overlay {
                        Color.clear.contentShape(Rectangle())
                            .gesture(SpatialTapGesture().onEnded { model.tap($0.location, in: size) })
                    }
                    .scaleEffect(zoom)
                    .offset(offset)
                    .accessibilityElement()
                    .accessibilityLabel("The screen of \(model.device.label)")
                    .accessibilityAddTraits(.isImage)
            } else if let picture = model.picture, picture.size.width > 0, picture.size.height > 0 {
                let size = Self.fitted(picture.size, in: space)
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
        .simultaneousGesture(pinch, including: mask)
        .simultaneousGesture(drag(in: space), including: mask)
        // One screen, one element: under the touch layer VoiceOver finds that alone.
        .accessibilityHidden(live)
        // A pinch or drag that the change cuts off never says it ended: the
        // next one goes on from what is shown.
        .onChange(of: live) { _ in
            zoomed = zoom
            if zoom == 1 { offset = .zero }
            moved = offset
        }
        // Less room (the keyboard, a turn): the picture is not left out of it.
        .onChange(of: space) { now in
            offset = kept(offset, in: now)
            moved = kept(moved, in: now)
        }
        .overlay {
            if live, let shown = model.shownSize {
                // Through the picture as it is shown, zoomed and moved as Zoom left it.
                ControlOverlay(model: model, frameWidth: Int(shown.width), frameHeight: Int(shown.height),
                               zoom: Double(zoom), offsetX: Double(offset.width), offsetY: Double(offset.height),
                               label: "Control the screen of \(model.device.label)")
            }
        }
    }

    // The largest size of the screen's shape that fits the space.
    private static func fitted(_ screen: CGSize, in space: CGSize) -> CGSize {
        let fit = min(space.width / screen.width, space.height / screen.height)
        return CGSize(width: screen.width * fit, height: screen.height * fit)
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
                offset = kept(CGSize(width: moved.width + change.translation.width,
                                     height: moved.height + change.translation.height), in: space)
            }
            .onEnded { _ in moved = offset }
    }

    // An offset in this space that never goes far enough to lose the picture.
    private func kept(_ offset: CGSize, in space: CGSize) -> CGSize {
        let x = space.width * (zoom - 1) / 2, y = space.height * (zoom - 1) / 2
        return CGSize(width: min(max(offset.width, -x), x), height: min(max(offset.height, -y), y))
    }

    private var controlLabel: String {
        if viewOnly != nil { return "View only" }
        switch model.control {
        case "pending": return "Cancel request"
        case "allowed": return "Control on"
        case "paused": return "Control paused"
        case "unavailable": return "View only"
        default: return "Ask for control"
        }
    }

    private func controlHint(zooming: Bool) -> String {
        // Control was not given: say who to ask.
        if let text = viewOnly { return text }
        let person = model.device.person
        if model.controlReason == "host-setting", model.control == "declined" || model.control == "revoked" {
            return "\(person) needs to turn on a setting first. Viewing continues."
        }
        switch model.control {
        case "pending": return "Waiting for \(person) to allow control."
        case "allowed":
            var words = "Control is on. \(person) can stop it at any time."
            if model.offer.typingUnavailable { words += " Typing is not available on \(model.device.label)." }
            if zooming { words += " Zoom is on: pinch and drag to look closer; a tap still goes to \(model.device.label)." }
            return words
        case "paused": return "Control is paused. Viewing continues."
        case "declined": return "Control was declined. Viewing continues."
        case "revoked": return "\(person) stopped control. Viewing continues."
        default: return "View only. Pinch to zoom."
        }
    }
}
