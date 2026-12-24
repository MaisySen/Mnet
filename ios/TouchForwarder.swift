import Foundation

// Live touch, the other phone's own buttons and typing, for a phone that takes
// them. Nothing here draws or touches a screen: the touch layer
// (ControlOverlay.swift) hands each finger to the page (Viewer.swift), which
// maps it here and sends what comes back on one queue of its own. The rules
// are the Android viewer's (TouchForwarder.java), so both viewers drive a
// phone the same way (ios-tests/TouchForwarderTest.swift).

// What the sharing phone said it takes, in its control status. An older phone
// says nothing, and gets a click for each completed tap, as it always has.
struct ControlInputs: Equatable {
    var touch = false
    var nav = false
    var text = false

    init(touch: Bool = false, nav: Bool = false, text: Bool = false) {
        self.touch = touch
        self.nav = nav
        self.text = text
    }

    // A name it does not know of is no input at all.
    init(_ names: [String]) {
        for name in names {
            switch name.trimmingCharacters(in: .whitespaces) {
            case "touch": touch = true
            case "nav": nav = true
            case "text": text = true
            default: break
            }
        }
    }
}

// The control status as the engine tells it (SessionViewer.controlStatus, and
// each change after it): what the other side allows now, why it stopped, and
// what it takes, all from the one status. Anything unreadable is control
// unavailable.
struct ControlState: Equatable {
    var state = "unavailable"
    var reason = ""
    var inputs = ControlInputs()

    init(json text: String) {
        guard let wire = try? JSONDecoder().decode(Wire.self, from: Data(text.utf8)) else { return }
        state = wire.state ?? "unavailable"
        reason = wire.reason ?? ""
        inputs = ControlInputs(wire.inputs ?? [])
    }

    private struct Wire: Decodable {
        var state: String?
        var reason: String?
        var inputs: [String]?
    }
}

// What the page offers while viewing: only while control is allowed, and only
// what the phone takes.
struct ControlOffer: Equatable {
    var touch = false
    var nav = false
    var text = false

    init() {}

    init(control: String, inputs: ControlInputs) {
        guard control == "allowed" else { return }
        touch = inputs.touch
        nav = inputs.nav
        text = inputs.text
    }

    // Anything more than a tap.
    var any: Bool { touch || nav || text }
    // The phone takes touch or its buttons but no typing (Android 12 and
    // older): the page says so.
    var typingUnavailable: Bool { !text && (touch || nav) }
}

// The events of a finished tap, the other phone's buttons and typing, as JSON
// (session.InputEvent).
enum ControlEvents {
    // The most text one event types, in UTF-16 units as the phone counts them
    // (RemoteKeys.MAX_TEXT on Android).
    static let mostText = 1000

    // One finished tap, as every phone has taken it since 0.11.0: no id and no
    // picture size.
    static func click(x: Int, y: Int) -> String {
        #"{"kind":"pointer","x":\#(x),"y":\#(y),"button":"left","action":"click"}"#
    }

    // Back, home, recents or notifications.
    static func nav(_ key: String) -> String { object(["kind": "nav", "key": key]) }

    // Enter or backspace.
    static func key(_ key: String) -> String { object(["kind": "key", "key": key]) }

    // What the keyboard typed: each line break is Enter, and the text between
    // goes in parts the phone takes at once, never splitting a character.
    static func typed(_ text: String) -> [String] {
        var events: [String] = []
        var part = String.UnicodeScalarView()
        var units = 0
        var afterReturn = false
        func flush() {
            guard !part.isEmpty else { return }
            events.append(object(["kind": "key", "text": String(part)]))
            part = String.UnicodeScalarView()
            units = 0
        }
        for scalar in text.unicodeScalars {
            // \r\n is one line break.
            let pair = afterReturn && scalar == "\n"
            afterReturn = scalar == "\r"
            if pair { continue }
            if scalar == "\n" || scalar == "\r" {
                flush()
                events.append(key("enter"))
                continue
            }
            let width = scalar.value > 0xFFFF ? 2 : 1
            if units + width > mostText { flush() }
            part.append(scalar)
            units += width
        }
        flush()
        return events
    }

    // Strings only, so it never fails.
    private static func object(_ fields: [String: String]) -> String {
        guard let data = try? JSONSerialization.data(withJSONObject: fields, options: [.sortedKeys]) else { return "" }
        return String(decoding: data, as: UTF8.self)
    }
}

// The picture as the page shows it: fitted in the space it has, then zoomed
// about the middle of that space and moved, as the page's pinch and drag do.
struct PictureGeometry: Equatable {
    // Where the picture is, in the points of the space.
    var x: Double
    var y: Double
    var width: Double
    var height: Double
    // The picture's own pixels: those of the video or the still, whichever shows.
    var frameWidth: Int
    var frameHeight: Int

    // nil without a picture, without room for one, or for sizes that are not numbers.
    static func shown(frameWidth: Int, frameHeight: Int, spaceWidth: Double, spaceHeight: Double,
                      zoom: Double = 1, offsetX: Double = 0, offsetY: Double = 0) -> PictureGeometry? {
        guard frameWidth > 0, frameHeight > 0, spaceWidth.isFinite, spaceHeight.isFinite, spaceWidth > 0, spaceHeight > 0,
              zoom.isFinite, zoom > 0, offsetX.isFinite, offsetY.isFinite else { return nil }
        let fit = min(spaceWidth / Double(frameWidth), spaceHeight / Double(frameHeight))
        let width = Double(frameWidth) * fit * zoom
        let height = Double(frameHeight) * fit * zoom
        guard width.isFinite, height.isFinite, width > 0, height > 0 else { return nil }
        return PictureGeometry(x: (spaceWidth - width) / 2 + offsetX, y: (spaceHeight - height) / 2 + offsetY,
                               width: width, height: height, frameWidth: frameWidth, frameHeight: frameHeight)
    }

    // A point of the space in the picture's own pixels: off it below 0 or past
    // its size. nil for a point that is not a number.
    func toFrame(_ px: Double, _ py: Double) -> (x: Double, y: Double)? {
        guard frameWidth > 0, frameHeight > 0, width > 0, height > 0 else { return nil }
        let sx = (px - x) / width * Double(frameWidth)
        let sy = (py - y) / height * Double(frameHeight)
        guard sx.isFinite, sy.isFinite else { return nil }
        return (x: sx, y: sy)
    }
}

// What a finger did on the touch layer. A cancel is every finger at once.
enum FingerPhase {
    case down
    case move
    case up
}

// One event for the other phone, as JSON. A move may be dropped by a queue
// that is behind: a later one says more.
struct Outgoing: Equatable {
    let json: String
    let move: Bool
}

// Each finger on the picture goes to the phone as it moves: a pointer down,
// move, up or cancel with the finger's id and the size of the picture it was
// mapped through (fw, fh), so the phone can drop one made against a picture it
// has turned away from.
//
// A finger that lands off the picture (on a bar beside it) starts nothing; one
// that slides off it stays on its edge. Moves go at most 60 a second for each
// finger, the newest point winning; an up carries the finger's final point, so
// nothing held back is lost when it lifts. The phone lets go of a finger it
// has heard nothing of for two seconds, so a finger held still says where it
// is again each second. At most ten fingers; more are ignored, and so is
// everything they do.
//
// One thread only (the main thread). The time is the caller's, in
// milliseconds; nextAt says when tick is next needed.
final class TouchForwarder {
    static let maxPointers = 10
    // One move each 17 ms at most: 1/60 s, rounded up.
    static let moveMs = 17
    // A finger held still says where it is again this often.
    static let heldMs = 1_000

    private struct Finger {
        let id: Int
        // The last point sent, and when.
        var x: Int
        var y: Int
        var sentAt: Int
        // The newest point, held back until its turn.
        var nextX = 0
        var nextY = 0
        var waiting = false
    }

    // In the order they went down.
    private var fingers: [Finger] = []
    private var geometry: PictureGeometry?

    var held: Int { fingers.count }

    func holds(_ id: Int) -> Bool { fingers.contains { $0.id == id } }

    // When tick is next needed; nil with no finger down.
    var nextAt: Int? {
        fingers.map { $0.sentAt + ($0.waiting ? Self.moveMs : Self.heldMs) }.min()
    }

    // The picture the fingers are mapped through, as it is shown. When it
    // changes (the phone turned, the space changed, the zoom), every finger
    // lets go, against the picture it was made for.
    func place(_ geometry: PictureGeometry?) -> [Outgoing] {
        guard geometry != self.geometry else { return [] }
        let out = cancelAll()
        self.geometry = geometry
        return out
    }

    // A finger goes down. Nothing starts off the picture, without one, or with
    // ten down already.
    func down(_ id: Int, x: Double, y: Double, at t: Int) -> [Outgoing] {
        // A second down without an up: the finger is where it says.
        if holds(id) { return move(id, x: x, y: y, at: t) }
        guard fingers.count < Self.maxPointers, let geometry, let at = geometry.toFrame(x, y),
              at.x >= 0, at.y >= 0, at.x < Double(geometry.frameWidth), at.y < Double(geometry.frameHeight) else { return [] }
        let finger = Finger(id: id, x: Int(at.x), y: Int(at.y), sentAt: t)
        fingers.append(finger)
        return [event("down", finger, x: finger.x, y: finger.y, move: false)]
    }

    func move(_ id: Int, x: Double, y: Double, at t: Int) -> [Outgoing] {
        guard let index = fingers.firstIndex(where: { $0.id == id }), let at = onEdge(x, y) else { return [] }
        if at.x == fingers[index].x && at.y == fingers[index].y {
            // Back where it was last said to be: nothing new.
            fingers[index].waiting = false
            return []
        }
        fingers[index].nextX = at.x
        fingers[index].nextY = at.y
        fingers[index].waiting = true
        guard t - fingers[index].sentAt >= Self.moveMs else { return [] }
        return [moveNow(index, at: t)]
    }

    // The finger lifts at this point (on the picture's edge if it is off it).
    func up(_ id: Int, x: Double, y: Double, at t: Int) -> [Outgoing] {
        guard let index = fingers.firstIndex(where: { $0.id == id }) else { return [] }
        let finger = fingers.remove(at: index)
        var point = finger.waiting ? (x: finger.nextX, y: finger.nextY) : (x: finger.x, y: finger.y)
        if let edge = onEdge(x, y) { point = edge }
        return [event("up", finger, x: point.x, y: point.y, move: false)]
    }

    // Every finger lets go, without a tap, and nothing more is sent for them.
    func cancelAll() -> [Outgoing] {
        let all = fingers
        fingers = []
        return all.map { event("cancel", $0, x: $0.x, y: $0.y, move: false) }
    }

    // What is due by now: a move that was held back, or a still finger's point again.
    func tick(at t: Int) -> [Outgoing] {
        var out: [Outgoing] = []
        for index in fingers.indices {
            if fingers[index].waiting {
                if t - fingers[index].sentAt >= Self.moveMs { out.append(moveNow(index, at: t)) }
            } else if t - fingers[index].sentAt >= Self.heldMs {
                fingers[index].sentAt = t
                let finger = fingers[index]
                out.append(event("move", finger, x: finger.x, y: finger.y, move: true))
            }
        }
        return out
    }

    // The point in whole pixels of the picture, kept on it.
    private func onEdge(_ x: Double, _ y: Double) -> (x: Int, y: Int)? {
        guard let geometry, let at = geometry.toFrame(x, y) else { return nil }
        let px = min(max(at.x.rounded(.down), 0), Double(geometry.frameWidth - 1))
        let py = min(max(at.y.rounded(.down), 0), Double(geometry.frameHeight - 1))
        return (x: Int(px), y: Int(py))
    }

    private func moveNow(_ index: Int, at t: Int) -> Outgoing {
        fingers[index].x = fingers[index].nextX
        fingers[index].y = fingers[index].nextY
        fingers[index].waiting = false
        fingers[index].sentAt = t
        let finger = fingers[index]
        return event("move", finger, x: finger.x, y: finger.y, move: true)
    }

    private func event(_ action: String, _ finger: Finger, x: Int, y: Int, move: Bool) -> Outgoing {
        let fw = geometry?.frameWidth ?? 0
        let fh = geometry?.frameHeight ?? 0
        return Outgoing(json: #"{"kind":"pointer","id":\#(finger.id),"x":\#(x),"y":\#(y),"button":"left","action":"\#(action)","fw":\#(fw),"fh":\#(fh)}"#,
                        move: move)
    }
}

// Input for the other phone goes out in order, on one queue of its own, never
// on the main thread: a send can wait on a slow link. While the queue is far
// behind, moves are dropped (the next one says where the finger is); nothing
// else ever is.
final class InputLine: @unchecked Sendable {
    // As on Android (ViewerActivity.INPUT_BACKLOG).
    static let backlog = 32

    private let queue = DispatchQueue(label: "au.fintex.mnet.input", qos: .userInteractive)
    // Guards waiting: counted here as each event is handed over, and on the
    // queue as each one has gone.
    private let lock = NSLock()
    private var waiting = 0

    // False for a move dropped because the queue is behind.
    @discardableResult
    func send(_ json: String, move: Bool, by deliver: @escaping @Sendable (String) -> Void) -> Bool {
        lock.lock()
        if move && waiting >= Self.backlog {
            lock.unlock()
            return false
        }
        waiting += 1
        lock.unlock()
        queue.async {
            deliver(json)
            self.lock.lock()
            self.waiting -= 1
            self.lock.unlock()
        }
        return true
    }
}
