import Foundation

// Live touch, the other phone's own buttons and typing, without a screen: what
// the iPhone viewer sends a phone that takes them, and that an older phone
// still gets the taps it always did. The finger cases are the Android viewer's
// (TouchForwarderTest.java), so both viewers drive a phone the same way.
@main
struct TouchForwarderTest {
    static func check(_ ok: Bool, _ what: String) {
        if !ok { fatalError("FAIL " + what) }
    }

    static func main() {
        forwardsDownMoveUpWithIds()
        coalescesMoves()
        aFingerHeldStillSaysWhereItIsEverySecond()
        mapsThroughShownSize()
        tapsOnlyWithoutInputs()
        controlInputs()
        typingGoesInParts()
        inputGoesInOrderOffTheMainThread()
        print("PASS iPhone live touch, navigation and typing, and taps for an older phone")
    }

    // ---- The forwarder on its own -------------------------------------------

    static func forwardsDownMoveUpWithIds() {
        let f = TouchForwarder()
        var sent = f.place(shown(400, 800, in: 400, 800))
        check(sent.isEmpty, "no finger to let go yet")
        sent += f.down(0, x: 10.5, y: 20.5, at: 1000)
        sent += f.down(1, x: 100, y: 200, at: 1000)
        sent += f.move(0, x: 30, y: 40, at: 1020)
        sent += f.move(1, x: 110, y: 210, at: 1020)
        sent += f.up(1, x: 120, y: 220, at: 1040)
        sent += f.move(0, x: 50, y: 60, at: 1040)
        sent += f.up(0, x: 50, y: 60, at: 1060)
        same(sent, [
            pointer("down", 0, 10, 20, 400, 800),
            pointer("down", 1, 100, 200, 400, 800),
            pointer("move", 0, 30, 40, 400, 800),
            pointer("move", 1, 110, 210, 400, 800),
            pointer("up", 1, 120, 220, 400, 800),
            pointer("move", 0, 50, 60, 400, 800),
            pointer("up", 0, 50, 60, 400, 800),
        ], "two fingers down, moving and lifting")
        check(sent.map(\.move) == [false, false, true, true, false, true, false], "only a move may be dropped")
        check(f.held == 0 && f.nextAt == nil, "every finger lifted")
        // Nothing for a finger that is not down.
        check(f.move(3, x: 1, y: 1, at: 1100).isEmpty && f.up(3, x: 1, y: 1, at: 1100).isEmpty, "a finger that is not down")
        // Ten fingers at most: an eleventh is ignored, and so is all it does.
        for id in 0..<TouchForwarder.maxPointers {
            check(f.down(id, x: Double(id), y: Double(id), at: 2000).count == 1 && f.holds(id), "finger \(id)")
        }
        check(f.down(10, x: 50, y: 50, at: 2000).isEmpty && !f.holds(10), "an eleventh finger")
        check(f.move(10, x: 60, y: 60, at: 2100).isEmpty && f.up(10, x: 60, y: 60, at: 2100).isEmpty, "what an eleventh finger does")
        // Every finger lets go, in the order they went down, and nothing follows for them.
        let cancels = f.cancelAll()
        check(cancels.count == TouchForwarder.maxPointers, "a cancel for each finger")
        for (index, one) in cancels.enumerated() {
            let event = fields(one.json)
            check(event["action"] as? String == "cancel" && event["id"] as? Int == index && !one.move, "cancel \(index)")
        }
        check(f.move(0, x: 70, y: 70, at: 2300).isEmpty && f.up(0, x: 70, y: 70, at: 2300).isEmpty, "nothing follows a cancel")
        check(f.held == 0 && f.cancelAll().isEmpty, "nothing left to cancel")
        // A second down for a finger that is down: the finger is where it says.
        let g = TouchForwarder()
        _ = g.place(shown(400, 400, in: 400, 400))
        _ = g.down(5, x: 10, y: 10, at: 0)
        same(g.down(5, x: 30, y: 30, at: 100), [pointer("move", 5, 30, 30, 400, 400)], "a second down")
        check(g.held == 1, "still one finger")
        // A cancel says where the finger was last said to be, not a point held back.
        _ = g.move(5, x: 40, y: 40, at: 105)
        same(g.cancelAll(), [pointer("cancel", 5, 30, 30, 400, 400)], "a cancel at the last point sent")
    }

    static func coalescesMoves() {
        let f = TouchForwarder()
        _ = f.place(shown(1000, 1000, in: 1000, 1000))
        var sent = f.down(0, x: 0, y: 0, at: 1000)
        // Within 1/60 s of the down: held back, the newest point winning.
        sent += f.move(0, x: 1, y: 1, at: 1001)
        sent += f.move(0, x: 2, y: 2, at: 1005)
        check(sent.count == 1, "moves within 1/60 s are held back")
        check(f.nextAt == 1000 + TouchForwarder.moveMs, "the held move is due 1/60 s after the down")
        sent += f.tick(at: 1010)
        check(sent.count == 1, "not due yet")
        sent += f.tick(at: 1000 + TouchForwarder.moveMs)
        same(Array(sent.dropFirst()), [pointer("move", 0, 2, 2, 1000, 1000)], "the newest point wins")
        check(sent[1].move, "a move")
        // Held back again, then the finger lifts: the up carries the final point,
        // and the point that was held back is not sent after it.
        sent += f.move(0, x: 3, y: 3, at: 1020)
        sent += f.move(0, x: 4, y: 4, at: 1030)
        sent += f.up(0, x: 5, y: 5, at: 1032)
        same(Array(sent.dropFirst(2)), [pointer("up", 0, 5, 5, 1000, 1000)], "the up carries the final point")
        sent += f.tick(at: 1100)
        check(sent.count == 3 && f.nextAt == nil, "nothing after the up")
        // Back where it was last said to be: nothing new, and nothing held back.
        let back = TouchForwarder()
        _ = back.place(shown(1000, 1000, in: 1000, 1000))
        _ = back.down(0, x: 10, y: 10, at: 0)
        check(back.move(0, x: 20, y: 20, at: 5).isEmpty, "held back")
        check(back.move(0, x: 10, y: 10, at: 8).isEmpty && back.tick(at: 30).isEmpty, "back where it was")
        // A finger dragged for a second, a point every 4 ms: at most 60 moves,
        // never two within 1/60 s, and the last point it reached is sent.
        let g = TouchForwarder()
        _ = g.place(shown(1000, 1000, in: 1000, 1000))
        var drag = g.down(4, x: 0, y: 500, at: 5000)
        var times: [Int] = []
        for t in stride(from: 5004, through: 6000, by: 4) {
            let before = drag.count
            drag += g.move(4, x: Double(t - 5000) / 2, y: 500, at: t)
            drag += g.tick(at: t)
            if drag.count > before { times.append(t) }
        }
        drag += g.tick(at: 6100)
        let moves = drag.count - 1
        check(moves <= 60 && moves >= 50, "moves in a second: \(moves)")
        for i in 1..<times.count {
            check(times[i] - times[i - 1] >= TouchForwarder.moveMs, "two moves within 1/60 s")
        }
        check(fields(drag[drag.count - 1].json)["x"] as? Int == 500, "the last point reached is sent")
        // Each finger has its own allowance.
        let h = TouchForwarder()
        _ = h.place(shown(1000, 1000, in: 1000, 1000))
        var two = h.down(0, x: 10, y: 10, at: 7000)
        two += h.down(1, x: 20, y: 20, at: 7000)
        two += h.move(0, x: 11, y: 11, at: 7020)
        two += h.move(1, x: 21, y: 21, at: 7020)
        check(two.count == 4, "each finger has its own allowance")
    }

    // The phone lets go of a finger it has not heard of for two seconds: a
    // finger held still says where it is again every second, and one that
    // moves need not.
    static func aFingerHeldStillSaysWhereItIsEverySecond() {
        let f = TouchForwarder()
        _ = f.place(shown(500, 500, in: 500, 500))
        var sent = f.down(2, x: 100, y: 100, at: 1000)
        check(f.nextAt == 1000 + TouchForwarder.heldMs, "said again after a second")
        sent += f.tick(at: 1999)
        check(sent.count == 1, "not before a second")
        sent += f.tick(at: 2000)
        same([sent[1]], [pointer("move", 2, 100, 100, 500, 500)], "where it is, again")
        check(sent[1].move, "as a move")
        check(f.nextAt == 3000, "and again a second later")
        sent += f.move(2, x: 120, y: 100, at: 2500)
        check(sent.count == 3 && f.nextAt == 3500, "a move puts it off")
        sent += f.tick(at: 3000)
        check(sent.count == 3, "nothing while it moved within the second")
        sent += f.tick(at: 3500)
        same([sent[3]], [pointer("move", 2, 120, 100, 500, 500)], "held still after moving")
        sent += f.up(2, x: 120, y: 100, at: 3600)
        check(f.nextAt == nil, "nothing to say for a finger that lifted")
    }

    // Through the picture's own size as the page shows it in its space, bars,
    // zoom and all, as a tap always was.
    static func mapsThroughShownSize() {
        let f = TouchForwarder()
        // A space of the video's own shape: 360 by 800 for 720 by 1600.
        var sent = f.place(shown(720, 1600, in: 360, 800))
        sent += f.down(0, x: 180, y: 400, at: 1000)
        sent += f.up(0, x: 359.9, y: 799.9, at: 1010)
        same(sent, [pointer("down", 0, 360, 800, 720, 1600), pointer("up", 0, 719, 1599, 720, 1600)], "a picture that fills its space")
        // The same video in a square space: bars beside it. A finger on a bar starts nothing.
        check(f.place(shown(720, 1600, in: 400, 400)).isEmpty, "no finger down to let go")
        check(f.down(0, x: 50, y: 200, at: 2000).isEmpty && !f.holds(0), "a finger on a bar starts nothing")
        same(f.down(0, x: 200, y: 200, at: 2000), [pointer("down", 0, 360, 800, 720, 1600)], "the middle of a letterboxed picture")
        // Dragged off the picture it stays on the edge.
        same(f.move(0, x: 500, y: 200, at: 2020), [pointer("move", 0, 719, 800, 720, 1600)], "off the right edge")
        same(f.move(0, x: 200, y: -50, at: 2040), [pointer("move", 0, 360, 0, 720, 1600)], "off the top edge")
        // The picture changed under the finger (the phone turned): it lets go,
        // with the size it was made against, and nothing follows.
        same(f.place(shown(1600, 720, in: 400, 400)), [pointer("cancel", 0, 360, 0, 720, 1600)], "a turn lets go")
        check(f.move(0, x: 200, y: 200, at: 2080).isEmpty, "nothing follows a turn")
        check(f.place(shown(1600, 720, in: 400, 400)).isEmpty, "the same picture again changes nothing")
        // Zoomed in twice about the middle: the middle stays, the rest spreads.
        let zoomed = PictureGeometry.shown(frameWidth: 720, frameHeight: 1600, spaceWidth: 400, spaceHeight: 400, zoom: 2)
        check(f.place(zoomed).isEmpty, "a zoom with no finger down")
        same(f.down(1, x: 200, y: 200, at: 3000), [pointer("down", 1, 360, 800, 720, 1600)], "the middle, zoomed")
        same(f.up(1, x: 110, y: 0, at: 3010), [pointer("up", 1, 180, 400, 720, 1600)], "a quarter in, zoomed")
        // Zoomed and moved: by 50 to the right and 100 up.
        let moved = PictureGeometry.shown(frameWidth: 720, frameHeight: 1600, spaceWidth: 400, spaceHeight: 400, zoom: 2, offsetX: 50, offsetY: -100)
        _ = f.place(moved)
        same(f.down(2, x: 115, y: 100, at: 4000), [pointer("down", 2, 90, 800, 720, 1600)], "zoomed and moved")
        check(moved?.x == 70 && moved?.y == -300 && moved?.width == 360 && moved?.height == 800, "where the moved picture is")
        // No picture, or no room for one: nothing.
        check(PictureGeometry.shown(frameWidth: 0, frameHeight: 0, spaceWidth: 400, spaceHeight: 400) == nil, "no picture")
        check(PictureGeometry.shown(frameWidth: 720, frameHeight: 1600, spaceWidth: 0, spaceHeight: 400) == nil, "no space")
        check(PictureGeometry.shown(frameWidth: 720, frameHeight: 1600, spaceWidth: .nan, spaceHeight: 400) == nil, "a space that is not a number")
        check(PictureGeometry.shown(frameWidth: 720, frameHeight: 1600, spaceWidth: 400, spaceHeight: 400, zoom: .infinity) == nil, "an endless zoom")
        let none = TouchForwarder()
        _ = none.place(nil)
        check(none.down(0, x: 10, y: 10, at: 0).isEmpty, "no picture to map a finger through")
        // A point that is not a number never becomes a pixel.
        let g = TouchForwarder()
        _ = g.place(shown(400, 400, in: 400, 400))
        check(g.down(0, x: .nan, y: 10, at: 0).isEmpty, "a down that is not a number")
        _ = g.down(1, x: 10, y: 10, at: 0)
        check(g.move(1, x: .infinity, y: 10, at: 100).isEmpty, "a move that is not a number")
        same(g.up(1, x: .nan, y: .nan, at: 200), [pointer("up", 1, 10, 10, 400, 400)], "an up that is not a number lifts where it was")
    }

    // ---- What the other phone takes ------------------------------------------

    // A phone that says nothing about its inputs (Mnet 0.11.0) gets a click for
    // a completed tap, as before: no live touch, no buttons, no keyboard.
    static func tapsOnlyWithoutInputs() {
        let old = ControlState(json: #"{"session":"s1","request":"r1","revision":3,"state":"allowed"}"#)
        check(old.state == "allowed" && old.reason == "", "an older phone's control status")
        check(old.inputs == ControlInputs(), "an older phone takes nothing new")
        let offer = ControlOffer(control: old.state, inputs: old.inputs)
        check(!offer.touch && !offer.nav && !offer.text && !offer.any, "no live touch, buttons or keyboard for it")
        check(!offer.typingUnavailable, "and nothing said about typing")
        // A finished tap, byte for byte what it always was.
        check(ControlEvents.click(x: 200, y: 120) == #"{"kind":"pointer","x":200,"y":120,"button":"left","action":"click"}"#, "the click it always was")
        let click = fields(ControlEvents.click(x: 0, y: 0))
        check(click["id"] == nil && click["fw"] == nil && click["fh"] == nil, "a click has no id and no picture size")
    }

    static func controlInputs() {
        let all = ControlState(json: #"{"session":"s1","revision":4,"state":"allowed","inputs":["touch","nav","text"]}"#)
        check(all.inputs == ControlInputs(touch: true, nav: true, text: true), "touch, nav and text")
        let offer = ControlOffer(control: all.state, inputs: all.inputs)
        check(offer.touch && offer.nav && offer.text && offer.any && !offer.typingUnavailable, "all of it, while allowed")
        // Android 12 and older: touch and its buttons, no typing. The page says so.
        let twelve = ControlState(json: #"{"state":"allowed","inputs":["touch","nav"]}"#)
        let noTyping = ControlOffer(control: twelve.state, inputs: twelve.inputs)
        check(noTyping.touch && noTyping.nav && !noTyping.text && noTyping.typingUnavailable, "typing is not available")
        let touchOnly = ControlOffer(control: "allowed", inputs: ControlInputs(touch: true))
        check(touchOnly.typingUnavailable && !touchOnly.nav, "touch alone")
        // Only while control is allowed.
        for state in ["available", "pending", "paused", "declined", "revoked", "unavailable", ""] {
            let not = ControlOffer(control: state, inputs: all.inputs)
            check(!not.any && !not.typingUnavailable, "nothing offered while control is \(state)")
        }
        check(!ControlOffer().any, "nothing offered outside viewing")
        // Names it does not know of, spaces and repeats.
        check(ControlInputs(["touch", " nav ", "mouse", "touch", ""]) == ControlInputs(touch: true, nav: true), "unknown names are no input")
        // The reason a host stopped control comes with the state.
        let revoked = ControlState(json: #"{"state":"revoked","reason":"host-setting","inputs":["touch"]}"#)
        check(revoked.state == "revoked" && revoked.reason == "host-setting" && revoked.inputs.touch, "a revoked status")
        // Anything unreadable is control unavailable.
        for text in ["", "not json", "[]", "{}", #"{"state":7}"#, #"{"state":"allowed","inputs":"touch"}"#] {
            let unreadable = ControlState(json: text)
            check(unreadable.state == "unavailable" && unreadable.reason == "" && unreadable.inputs == ControlInputs(), "unreadable: \(text)")
        }
    }

    // ---- Buttons and typing ----------------------------------------------------

    static func typingGoesInParts() {
        for key in ["back", "home", "recents", "notifications"] {
            check(fields(ControlEvents.nav(key)).isEqual(["kind": "nav", "key": key]), "nav " + key)
        }
        check(fields(ControlEvents.key("enter")).isEqual(["kind": "key", "key": "enter"]), "Enter")
        check(fields(ControlEvents.key("backspace")).isEqual(["kind": "key", "key": "backspace"]), "Backspace")
        check(ControlEvents.typed("").isEmpty, "nothing typed")
        typed("Hi", [text("Hi")], "a word")
        // Each line break is Enter, however the keyboard wrote it.
        typed("one\ntwo", [text("one"), key("enter"), text("two")], "two lines")
        typed("\n", [key("enter")], "Return")
        typed("a\r\nb\rc\n\n", [text("a"), key("enter"), text("b"), key("enter"), text("c"), key("enter"), key("enter")], "every kind of line break")
        // Quotes, backslashes, slashes, tabs and every script arrive as typed.
        let odd = "say \"hi\" \\ / \t \u{E9} \u{4E2D} \u{1F600}"
        let oddParts = ControlEvents.typed(odd)
        check(oddParts.count == 1 && fields(oddParts[0])["text"] as? String == odd, "text as typed")
        // Long text goes in parts the phone takes at once: at most 1000 UTF-16
        // units each, as it counts them, never splitting a character.
        let long = String(repeating: "abcdefghijklmnopqrstuvwxyz", count: 100)
        joined(long, parts: 3, "2600 letters")
        let edge = String(repeating: "a", count: 999) + "\u{1F600}" + "b"
        let edgeParts = ControlEvents.typed(edge).map { fields($0)["text"] as? String ?? "" }
        check(edgeParts == [String(repeating: "a", count: 999), "\u{1F600}b"], "an emoji at the limit goes whole into the next part")
        joined(String(repeating: "\u{1F600}", count: 600), parts: 2, "600 emoji")
        joined(String(repeating: "a", count: 1000), parts: 1, "exactly the limit")
    }

    // Input goes out in order on one queue, never the main thread. While the
    // queue is far behind, moves are dropped; nothing else ever is.
    static func inputGoesInOrderOffTheMainThread() {
        let line = InputLine()
        let got = Delivered()
        let gate = DispatchSemaphore(value: 0)
        let done = DispatchSemaphore(value: 0)
        // The first waits, as a send on a slow link does.
        check(line.send("first", move: false, by: { got.add($0); gate.wait() }), "the first is taken")
        var accepted = 0
        for i in 0..<40 {
            if line.send("move \(i)", move: true, by: { got.add($0) }) { accepted += 1 }
        }
        check(accepted == InputLine.backlog - 1, "moves taken while behind: \(accepted)")
        check(line.send("up", move: false, by: { got.add($0) }), "an up is never dropped")
        check(line.send("last", move: false, by: { got.add($0); done.signal() }), "nor anything else")
        gate.signal()
        check(done.wait(timeout: .now() + 10) == .success, "everything went")
        let want = ["first"] + (0..<(InputLine.backlog - 1)).map { "move \($0)" } + ["up", "last"]
        check(got.all == want, "in order: \(got.all)")
        check(!got.onMain, "sent off the main thread")
        // Caught up: moves are taken again.
        check(line.send("move again", move: true, by: { _ in _ = done.signal() }), "a move once caught up")
        check(done.wait(timeout: .now() + 10) == .success, "and it went")
    }

    // ---- Fixtures --------------------------------------------------------------

    final class Delivered: @unchecked Sendable {
        private let lock = NSLock()
        private var items: [String] = []
        private var main = false

        func add(_ json: String) {
            lock.lock()
            items.append(json)
            if Thread.isMainThread { main = true }
            lock.unlock()
        }

        var all: [String] {
            lock.lock()
            defer { lock.unlock() }
            return items
        }

        var onMain: Bool {
            lock.lock()
            defer { lock.unlock() }
            return main
        }
    }

    // The picture of this many pixels fitted in a space of this many points.
    static func shown(_ frameWidth: Int, _ frameHeight: Int, in spaceWidth: Double, _ spaceHeight: Double) -> PictureGeometry? {
        PictureGeometry.shown(frameWidth: frameWidth, frameHeight: frameHeight, spaceWidth: spaceWidth, spaceHeight: spaceHeight)
    }

    static func fields(_ json: String) -> NSDictionary {
        guard let data = json.data(using: .utf8),
              let object = try? JSONSerialization.jsonObject(with: data),
              let event = object as? NSDictionary else {
            fatalError("FAIL not a JSON object: " + json)
        }
        return event
    }

    static func pointer(_ action: String, _ id: Int, _ x: Int, _ y: Int, _ fw: Int, _ fh: Int) -> NSDictionary {
        ["kind": "pointer", "id": id, "x": x, "y": y, "button": "left", "action": action, "fw": fw, "fh": fh]
    }

    static func text(_ text: String) -> NSDictionary { ["kind": "key", "text": text] }
    static func key(_ key: String) -> NSDictionary { ["kind": "key", "key": key] }

    static func same(_ sent: [Outgoing], _ expected: [NSDictionary], _ what: String) {
        check(sent.count == expected.count, "\(what): \(sent.count) sent, not \(expected.count): \(sent.map(\.json))")
        for (one, want) in zip(sent, expected) {
            check(fields(one.json).isEqual(want), "\(what): \(one.json)")
        }
    }

    static func typed(_ typed: String, _ expected: [NSDictionary], _ what: String) {
        let sent = ControlEvents.typed(typed)
        check(sent.count == expected.count, "\(what): \(sent)")
        for (one, want) in zip(sent, expected) {
            check(fields(one).isEqual(want), "\(what): \(one)")
        }
    }

    static func joined(_ long: String, parts: Int, _ what: String) {
        let sent = ControlEvents.typed(long).map { fields($0)["text"] as? String ?? "" }
        check(sent.count == parts, "\(what): \(sent.count) parts")
        check(sent.allSatisfy { !$0.isEmpty && $0.utf16.count <= ControlEvents.mostText }, "\(what): a part over the limit")
        check(sent.joined() == long, "\(what): the parts are the text")
    }
}
