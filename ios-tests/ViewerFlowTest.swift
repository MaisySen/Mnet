import Foundation

// The viewer's stages: asking, confirming who it is, leaving the app, coming
// back with the ticket and ending. No screen, clock or engine.
@main
struct ViewerFlowTest {
    static func check(_ ok: Bool, _ what: String) {
        if !ok { fatalError("FAIL " + what) }
    }

    static func viewing(ticket: String = "t1") -> ViewerFlow {
        var f = ViewerFlow()
        _ = f.handle(.start(needsCheck: false), now: 0)
        _ = f.handle(.connected(ticket: ticket), now: 1)
        return f
    }

    static func main() {
        freshness()
        failures()
        asking()
        leavingTheApp()
        networkDrops()
        ending()
        walks()
        words()
        print("PASS iPhone viewer stages, coming back, confirmation window and endings")
    }

    static func freshness() {
        check(!UserCheckWindow.fresh(elapsed: nil), "never confirmed")
        check(UserCheckWindow.fresh(elapsed: 0) && UserCheckWindow.fresh(elapsed: 59.9), "within a minute")
        check(!UserCheckWindow.fresh(elapsed: 60) && !UserCheckWindow.fresh(elapsed: 3600), "a minute or more")
        check(!UserCheckWindow.fresh(elapsed: -1) && !UserCheckWindow.fresh(elapsed: .nan) && !UserCheckWindow.fresh(elapsed: .infinity), "a clock that cannot be trusted")
        check(UserCheckWindow.needed(alwaysForMe: .view, fresh: false, declined: false), "ask for it before opening without asking")
        check(UserCheckWindow.needed(alwaysForMe: .control, fresh: false, declined: false), "control too")
        check(!UserCheckWindow.needed(alwaysForMe: .none, fresh: false, declined: false), "never for a device that asks anyway")
        check(!UserCheckWindow.needed(alwaysForMe: .see, fresh: false, declined: false), "see is not always")
        check(!UserCheckWindow.needed(alwaysForMe: .view, fresh: true, declined: false), "not twice in a minute")
        check(!UserCheckWindow.needed(alwaysForMe: .view, fresh: false, declined: true), "not again after Cancel")
    }

    static func failures() {
        check(ViewerFailure("session: refused: refused") == .declined, "declined")
        check(ViewerFailure("session: refused: not allowed") == .notAllowed, "not allowed")
        check(ViewerFailure("This device is not shared with you.") == .notAllowed, "not shared")
        check(ViewerFailure("session: not sharing") == .notSharing, "not sharing")
        check(ViewerFailure("The session ended.") == .ended, "coming back refused")
        check(ViewerFailure("dial tcp 100.64.0.3:5909: i/o timeout") == .other, "the network")
        check(ViewerFailure("") == .other, "nothing said")
    }

    static func asking() {
        var f = ViewerFlow()
        check(f.handle(.start(needsCheck: false), now: 0) == [.connect, .startAnswerTimer], "ask at once")
        check(f.stage == .asking, "asking")
        check(f.handle(.connected(ticket: "t1"), now: 2) == [.stopAnswerTimer], "admitted")
        check(f.stage == .viewing && f.ticket == "t1" && f.answered, "viewing, with the ticket")

        // A device that opens without asking: confirm first, and the 30
        // seconds for an answer start only after that.
        f = ViewerFlow()
        check(f.handle(.start(needsCheck: true), now: 0) == [.confirm], "confirm first")
        check(f.stage == .confirming, "confirming")
        check(f.handle(.connected(ticket: "t"), now: 0) == [] && f.stage == .confirming, "nothing connects before the confirmation")
        check(f.handle(.checked, now: 5) == [.connect, .startAnswerTimer], "then ask; a cancelled check asks the other side too")
        check(f.handle(.checked, now: 6) == [], "once")

        f = ViewerFlow()
        _ = f.handle(.start(needsCheck: false), now: 0)
        check(f.handle(.failed(.declined), now: 1) == [.stopAnswerTimer] && f.stage == .ended(.declined), "declined")
        check(f.handle(.start(needsCheck: false), now: 2) == [.connect, .startAnswerTimer], "Ask again")
        check(f.handle(.failed(.notAllowed), now: 3) == [.stopAnswerTimer] && f.stage == .ended(.unshared), "no longer shared")

        f = ViewerFlow()
        _ = f.handle(.start(needsCheck: false), now: 0)
        check(f.handle(.failed(.other), now: 1) == [.retry(after: 1)], "tried again")
        check(f.handle(.retryDue(needsCheck: true), now: 2) == [.connect], "a retry while asking does not ask for Face ID again")
        check(f.handle(.failed(.notSharing), now: 3) == [.retry(after: 2)], "the app there may be starting")
        _ = f.handle(.failed(.other), now: 4)
        _ = f.handle(.failed(.other), now: 5)
        check(f.handle(.failed(.other), now: 6) == [.retry(after: 15)] && f.handle(.failed(.other), now: 7) == [.retry(after: 15)], "waits at most 15 seconds")
        check(f.handle(.answerTimeout, now: 30) == [.cancelAttempt] && f.stage == .ended(.noAnswer), "no answer")
        check(f.handle(.answerTimeout, now: 31) == [], "once")
        var admitted = viewing()
        check(admitted.handle(.answerTimeout, now: 31) == [] && admitted.stage == .viewing, "an answer that came in time stays")

        // Nothing there shares its screen: said while waiting, and at the end.
        f = ViewerFlow()
        _ = f.handle(.start(needsCheck: false), now: 0)
        check(!f.notSharingYet, "nothing known yet")
        _ = f.handle(.failed(.notSharing), now: 1)
        check(f.notSharingYet && f.stage == .asking, "waiting, and saying why")
        _ = f.handle(.failed(.other), now: 3)
        check(!f.notSharingYet, "the last try decides")
        _ = f.handle(.failed(.notSharing), now: 5)
        check(f.handle(.answerTimeout, now: 30) == [.cancelAttempt] && f.stage == .ended(.notSharing), "not sharing, not no answer")
        check(f.handle(.start(needsCheck: false), now: 31) == [.connect, .startAnswerTimer] && !f.notSharingYet, "Ask again starts afresh")
    }

    static func leavingTheApp() {
        // Another app, a call or a locked phone: away, and back without asking.
        var f = viewing()
        check(f.handle(.background, now: 10) == [.away, .beginBackgroundTask], "away, holding the connection")
        check(f.stage == .away, "away")
        check(f.handle(.background, now: 11) == [], "only once")
        check(f.handle(.foreground, now: 20) == [.endBackgroundTask, .back], "back")
        check(f.stage == .comingBack, "coming back")
        check(f.handle(.back(ticket: "t2"), now: 21) == [] && f.stage == .viewing && f.ticket == "t2", "the connection lived; a new ticket")

        // The connection did not survive: the ticket, never a new question.
        f = viewing()
        _ = f.handle(.background, now: 10)
        _ = f.handle(.foreground, now: 400)
        check(f.handle(.back(ticket: nil), now: 401) == [.release, .resume("t1")], "come back with the ticket")
        check(f.handle(.connected(ticket: "t3"), now: 402) == [] && f.stage == .viewing && f.ticket == "t3", "back in the same session")

        f = viewing()
        _ = f.handle(.background, now: 10)
        _ = f.handle(.foreground, now: 20)
        _ = f.handle(.back(ticket: nil), now: 21)
        check(f.handle(.failed(.ended), now: 22) == [] && f.stage == .ended(.sessionEnded), "refused: The session ended.")
        check(f.ticket.isEmpty, "a refused ticket is gone")

        // It ended while away.
        f = viewing()
        _ = f.handle(.background, now: 10)
        check(f.handle(.lost, now: 30) == [.release] && f.stage == .away, "nothing to show while away")
        check(f.handle(.foreground, now: 60) == [.endBackgroundTask, .resume("t1")] && f.stage == .comingBack, "straight to the ticket")

        // iOS gave no more time: the task ends there, and only once.
        f = viewing()
        _ = f.handle(.background, now: 10)
        check(f.handle(.backgroundExpired, now: 40) == [.endBackgroundTask], "the background task ends when iOS says")
        check(f.handle(.backgroundExpired, now: 41) == [], "once")
        check(f.handle(.foreground, now: 90) == [.back], "and is not ended again on return")

        // A host that gives no ticket: as before, leaving ended the session.
        f = viewing(ticket: "")
        _ = f.handle(.background, now: 10)
        _ = f.handle(.lost, now: 20)
        check(f.handle(.foreground, now: 30) == [.endBackgroundTask] && f.stage == .ended(.sessionEnded), "no ticket: ended, never asks by itself")
        f = viewing(ticket: "")
        _ = f.handle(.background, now: 10)
        _ = f.handle(.foreground, now: 30)
        check(f.handle(.back(ticket: nil), now: 31) == [.release] && f.stage == .ended(.sessionEnded), "no ticket, Back failed")

        // Admitted while in the background: away at once.
        f = ViewerFlow()
        _ = f.handle(.start(needsCheck: false), now: 0)
        check(f.handle(.background, now: 1) == [.beginBackgroundTask], "still asking in the background")
        check(f.handle(.connected(ticket: "t"), now: 2) == [.stopAnswerTimer, .away] && f.stage == .away, "no pictures in the background")

        // Face ID, Control Centre and calls only make the app inactive: the
        // model does not send background for that, and a stray foreground does nothing.
        f = viewing()
        check(f.handle(.foreground, now: 5) == [] && f.stage == .viewing, "active again without leaving")
    }

    static func networkDrops() {
        var f = viewing()
        check(f.handle(.lost, now: 100) == [.release, .resume("t1")] && f.stage == .comingBack, "the network went: the ticket")
        check(f.handle(.failed(.other), now: 101) == [.retry(after: 1)], "network again: the same ticket, later")
        check(f.handle(.retryDue(needsCheck: true), now: 102) == [.resume("t1")], "coming back never asks for anything")
        check(f.handle(.failed(.other), now: 699) == [.retry(after: 2)], "within ten minutes")
        check(f.handle(.failed(.other), now: 700) == [] && f.stage == .ended(.sessionEnded), "ten minutes after the drop it has ended")

        // Anything but "The session ended." keeps the ticket and tries again,
        // also a host that cannot reach its server for now.
        for failure in [ViewerFailure.notSharing, .notAllowed, .declined, .other] {
            f = viewing()
            _ = f.handle(.lost, now: 100)
            check(f.handle(.failed(failure), now: 101) == [.retry(after: 1)] && f.stage == .comingBack && f.ticket == "t1", "only The session ended. is final")
            check(f.handle(.retryDue(needsCheck: false), now: 102) == [.resume("t1")], "the same ticket")
        }
        f = viewing()
        _ = f.handle(.lost, now: 100)
        _ = f.handle(.failed(.notSharing), now: 101)
        check(f.handle(.failed(.ended), now: 103) == [] && f.stage == .ended(.sessionEnded), "refused: ended")

        // This iPhone knows it may no longer view the device, or the device is
        // gone: The session ended. at once, not after ten minutes.
        f = viewing()
        _ = f.handle(.lost, now: 100)
        check(f.handle(.accessGone, now: 101) == [.cancelAttempt, .release] && f.stage == .ended(.sessionEnded) && f.ticket.isEmpty, "coming back: ended at once")
        f = viewing()
        _ = f.handle(.background, now: 100)
        check(f.handle(.accessGone, now: 101) == [.cancelAttempt, .release, .endBackgroundTask] && f.stage == .ended(.sessionEnded), "away: ended, task let go")
        f = viewing(ticket: "")
        _ = f.handle(.lost, now: 100)
        check(f.handle(.accessGone, now: 101) == [.cancelAttempt, .release] && f.stage == .ended(.sessionEnded), "reconnecting to an older host")
        f = viewing()
        check(f.handle(.accessGone, now: 101) == [] && f.stage == .viewing, "while viewing the engine ends it")
        f = ViewerFlow()
        _ = f.handle(.start(needsCheck: false), now: 0)
        check(f.handle(.accessGone, now: 1) == [] && f.stage == .asking, "asking: the answer says it")

        // An older host: ask again, as before, confirming first when needed.
        f = viewing(ticket: "")
        check(f.handle(.lost, now: 100) == [.release, .retry(after: 1)] && f.stage == .reconnecting, "no ticket: as before")
        check(f.handle(.retryDue(needsCheck: true), now: 101) == [.confirm] && f.stage == .confirming, "confirm again after a minute")
        check(f.handle(.checked, now: 102) == [.connect] && f.stage == .reconnecting, "no answer timer while reconnecting")
        check(f.handle(.failed(.other), now: 103) == [.retry(after: 2)], "tries again")
        check(f.handle(.retryDue(needsCheck: false), now: 105) == [.connect], "still fresh")
        check(f.handle(.connected(ticket: ""), now: 106) == [] && f.stage == .viewing, "back")
        f = viewing(ticket: "")
        _ = f.handle(.lost, now: 100)
        check(f.handle(.failed(.declined), now: 101) == [] && f.stage == .ended(.declined), "declined this time")
    }

    static func ending() {
        var f = viewing()
        _ = f.handle(.background, now: 1)
        check(f.handle(.end, now: 2) == [.cancelAttempt, .stopAnswerTimer, .close, .endBackgroundTask, .dismiss], "End says goodbye and lets go of everything")
        check(f.stage == .closed && f.ticket.isEmpty, "closed")
        check(f.handle(.end, now: 3) == [], "once")
        check(f.handle(.start(needsCheck: false), now: 4) == [], "a closed page does not start again")

        f = ViewerFlow()
        _ = f.handle(.start(needsCheck: false), now: 0)
        check(f.handle(.end, now: 1) == [.cancelAttempt, .stopAnswerTimer, .close, .dismiss], "Cancel while asking")

        f = viewing()
        _ = f.handle(.background, now: 1)
        _ = f.handle(.foreground, now: 2)
        _ = f.handle(.back(ticket: nil), now: 3)
        _ = f.handle(.background, now: 4)
        check(f.handle(.failed(.ended), now: 5) == [.endBackgroundTask], "an ending in the background lets the task go")
    }

    // Random walks: only End closes, the background task is always balanced,
    // and once a session had a ticket nothing asks the other side by itself.
    static func walks() {
        var seed: UInt64 = 0x9E37_79B9_7F4A_7C15
        func next(_ n: Int) -> Int {
            seed = seed &* 6_364_136_223_846_793_005 &+ 1_442_695_040_888_963_407
            return Int((seed >> 33) % UInt64(n))
        }
        let failures: [ViewerFailure] = [.declined, .notAllowed, .notSharing, .ended, .other]
        for _ in 0..<3000 {
            var f = ViewerFlow()
            var now: Double = 0
            var held = 0
            var askedBySelf = false
            for step in 0..<60 {
                now += Double(next(120))
                let event: ViewerEvent
                switch next(14) {
                case 0: event = .start(needsCheck: next(2) == 0)
                case 1: event = .checked
                case 2: event = .connected(ticket: next(3) == 0 ? "" : "t\(step)")
                case 3: event = .failed(failures[next(failures.count)])
                case 4: event = .lost
                case 5: event = .answerTimeout
                case 6: event = .retryDue(needsCheck: next(2) == 0)
                case 7: event = .background
                case 8: event = .foreground
                case 9: event = .back(ticket: next(2) == 0 ? nil : "b\(step)")
                case 10: event = .backgroundExpired
                case 11: event = next(8) == 0 ? .end : .foreground
                case 12: event = .accessGone
                default: event = .lost
                }
                let hadTicket = !f.ticket.isEmpty && f.stage != .reconnecting
                let effects = f.handle(event, now: now)
                if effects.contains(.close) { check(event == .end, "only End closes") }
                if case .start = event {} else if hadTicket && effects.contains(.connect) { askedBySelf = true }
                for e in effects {
                    if e == .beginBackgroundTask { held += 1 }
                    if e == .endBackgroundTask { held -= 1 }
                }
                check(held == (f.holding ? 1 : 0), "background task balanced")
                check(held >= 0 && held <= 1, "never two background tasks")
                if f.isEnded || f.stage == .closed { check(f.ticket.isEmpty && !f.holding, "an ended session keeps no ticket or task") }
                if f.stage == .viewing { check(f.foreground, "pictures only while Mnet is on the screen") }
                if f.stage == .away { check(!f.foreground, "away is the background") }
            }
            check(!askedBySelf, "a session with a ticket never asks again by itself")
        }
    }

    static func words() {
        let mine = ViewerWords.asking(who: "Bidur's PC", label: "Bidur's PC", mine: true, opensItself: false)
        check(mine.title == "Asking Bidur's PC…" && mine.detail == "Someone there has to tap Allow.", "my own device")
        let sam = ViewerWords.asking(who: "Sam", label: "Sam's phone", mine: false, opensItself: false)
        check(sam.title == "Asking Sam…" && sam.detail == "Sam's phone", "a person")
        check(ViewerWords.asking(who: "Bidur's PC", label: "Bidur's PC", mine: true, opensItself: true).title == "Connecting…", "opens without asking")
        check(ViewerWords.confirmReason("Bidur's PC") == "To open Bidur's PC", "why Face ID is asked")
        check(ViewerWords.ending(.declined, who: "Sam", label: "Sam's phone", mine: false) == ("Sam declined.", "Sam's phone", true), "declined")
        check(ViewerWords.ending(.noAnswer, who: "Bidur's PC", label: "Bidur's PC", mine: true) == ("No answer from Bidur's PC.", "Someone there has to tap Allow.", true), "no answer")
        check(ViewerWords.ending(.unshared, who: "Sam", label: "Sam's phone", mine: false) == ("Sam stopped sharing this with you", "Sam's phone", false), "unshared: nothing to ask")
        check(ViewerWords.ending(.sessionEnded, who: "Sam", label: "Sam's phone", mine: false) == ("The session ended.", "Sam's phone", true), "ended: Ask again")
        check(ViewerWords.ending(.notSharing, who: "Bidur's PC", label: "Bidur's PC", mine: true) == ("Bidur's PC isn't sharing its screen.", "Open Mnet on it, tap Show my screen now, then Start sharing.", true), "not sharing, own device")
        check(ViewerWords.ending(.notSharing, who: "Sam", label: "Sam's phone", mine: false) == ("Sam's phone isn't sharing its screen.", "Sam has to open Mnet there, tap Show my screen now, then Start sharing.", true), "not sharing, someone else's")
        check(ViewerWords.asking(who: "Sam", label: "Sam's phone", mine: false, opensItself: false, notSharingYet: true) == (title: "Waiting for Sam's phone…", detail: "Sam has to open Mnet there, tap Show my screen now, then Start sharing."), "waiting for sharing")
        check(ViewerWords.comingBack == "Coming back…", "coming back")
    }
}
