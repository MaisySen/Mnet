import Foundation

// The viewer's stages and what moves it from one to the next, with no screen,
// clock or engine, so every change can be tested (ios-tests/ViewerFlowTest.swift).
//
// Leaving the app does not end a session: Mnet tells the other side it is
// away, holds the connection while iOS allows, and on return carries on, or
// comes back to the same session with the ticket the other side gave it. Only
// End says goodbye. Coming back never asks the other side anything: if it is
// refused, the person decides whether to ask again.

// How long a confirmation by Face ID, Touch ID or the passcode counts. The
// other side trusts it to let this iPhone in without asking anyone there.
enum UserCheckWindow {
    static let seconds: Double = 60

    // elapsed: seconds since the person confirmed, on a clock that keeps
    // counting while the phone sleeps. nil: never confirmed.
    static func fresh(elapsed: Double?) -> Bool {
        guard let elapsed, elapsed.isFinite else { return false }
        return elapsed >= 0 && elapsed < seconds
    }

    // Ask for it only for a device that lets this iPhone in without asking,
    // and not again after the person said no in this viewer.
    static func needed(alwaysForMe: Access, fresh: Bool, declined: Bool) -> Bool {
        alwaysForMe >= .view && !fresh && !declined
    }
}

// Why an attempt did not work, from the engine's error text.
enum ViewerFailure: Equatable {
    case declined   // someone there said no
    case notAllowed // this iPhone may no longer view it
    case notSharing // nothing there takes sessions now
    case ended      // coming back was refused
    case other      // the network, or anything else: worth another try

    init(_ text: String) {
        if text.hasSuffix("session: refused: refused") { self = .declined }
        else if text.hasSuffix("session: refused: not allowed") || text.hasSuffix("This device is not shared with you.") { self = .notAllowed }
        else if text.hasSuffix("session: not sharing") { self = .notSharing }
        else if text.hasSuffix("The session ended.") { self = .ended }
        else { self = .other }
    }
}

enum ViewerEnding: Equatable {
    case declined, noAnswer, unshared, stoppedSharing, sessionEnded
    case notSharing // asked, and the other side was not sharing its screen in all that time
}

enum ViewerStage: Equatable {
    case idle
    case confirming   // Face ID, Touch ID or the passcode, before asking
    case asking       // waiting for the other side to answer
    case viewing
    case away         // Mnet is in the background: no pictures come
    case comingBack   // the last picture, dimmed: back to the same session
    case reconnecting // the other side gives no ticket: asking again, as before
    case ended(ViewerEnding)
    case closed       // End: the page goes away
}

enum ViewerEvent: Equatable {
    case start(needsCheck: Bool)     // the page opened, or Ask again
    case checked                     // the confirmation finished, either way
    case connected(ticket: String)   // a session began, or came back
    case failed(ViewerFailure)       // an attempt to begin or come back did not work
    case lost                        // the session's connection ended
    case answerTimeout
    case retryDue(needsCheck: Bool)
    case background                  // the app left the screen
    case foreground                  // the app is active again
    case back(ticket: String?)       // Back worked (with the new ticket), or nil
    case backgroundExpired           // iOS gives no more time in the background
    case accessGone                  // this iPhone knows it may no longer view the device
    case end                         // End, Cancel or Close
}

enum ViewerEffect: Equatable {
    case confirm
    case connect               // a new request; userVerified is decided at the call
    case resume(String)        // ResumeSession with this ticket
    case back                  // SessionViewer.Back
    case away                  // SessionViewer.Away
    case cancelAttempt         // a pending attempt, never a session
    case release               // forget a session whose connection ended, without a goodbye
    case close                 // SessionViewer.Close: the goodbye. Only End does this.
    case startAnswerTimer
    case stopAnswerTimer
    case retry(after: Double)
    case beginBackgroundTask
    case endBackgroundTask
    case dismiss
}

struct ViewerFlow {
    static let answerSeconds: Double = 30
    // The other side keeps a session for this long after the connection went.
    static let comeBackSeconds: Double = 10 * 60
    static let longestWait: Double = 15

    private(set) var stage = ViewerStage.idle
    // What coming back needs. In memory only, never shown, logged or saved.
    private(set) var ticket = ""
    private(set) var answered = false
    // While asking: the last try found the other side not sharing its screen.
    private(set) var notSharingYet = false
    private(set) var foreground = true
    private(set) var holding = false   // a background task is held
    private(set) var lostAway = false  // the connection ended while away
    private(set) var droppedAt: Double?
    private(set) var wait: Double = 1

    var isEnded: Bool {
        if case .ended = stage { return true }
        return false
    }

    // now: seconds on a clock that keeps counting while the phone sleeps.
    mutating func handle(_ event: ViewerEvent, now: Double) -> [ViewerEffect] {
        switch event {
        case .start(let needsCheck):
            guard stage == .idle || isEnded else { return [] }
            ticket = ""
            answered = false
            notSharingYet = false
            lostAway = false
            droppedAt = nil
            wait = 1
            if needsCheck {
                stage = .confirming
                return [.confirm]
            }
            stage = .asking
            return [.connect, .startAnswerTimer]

        case .checked:
            guard stage == .confirming else { return [] }
            if answered {
                stage = .reconnecting
                return [.connect]
            }
            // The 30 seconds for an answer start after the confirmation.
            stage = .asking
            return [.connect, .startAnswerTimer]

        case .connected(let next):
            guard stage == .asking || stage == .reconnecting || stage == .comingBack else { return [] }
            let effects: [ViewerEffect] = stage == .asking ? [.stopAnswerTimer] : []
            ticket = next
            answered = true
            lostAway = false
            droppedAt = nil
            wait = 1
            if foreground {
                stage = .viewing
                return effects
            }
            stage = .away
            return effects + [.away]

        case .failed(let failure):
            return failed(failure, now: now)

        case .lost:
            switch stage {
            case .viewing:
                if ticket.isEmpty {
                    stage = .reconnecting
                    return [.release] + retry()
                }
                stage = .comingBack
                droppedAt = now
                return [.release, .resume(ticket)]
            case .away:
                lostAway = true
                droppedAt = droppedAt ?? now
                return [.release]
            default:
                return []
            }

        case .answerTimeout:
            guard stage == .asking, !answered else { return [] }
            return end(notSharingYet ? .notSharing : .noAnswer, [.cancelAttempt])

        case .retryDue(let needsCheck):
            switch stage {
            case .asking:
                return [.connect]
            case .reconnecting:
                if needsCheck {
                    stage = .confirming
                    return [.confirm]
                }
                return [.connect]
            case .comingBack:
                return [.resume(ticket)]
            default:
                return []
            }

        case .background:
            guard foreground else { return [] }
            foreground = false
            var effects: [ViewerEffect] = []
            switch stage {
            case .viewing:
                stage = .away
                effects = [.away]
            case .confirming, .asking, .comingBack, .reconnecting, .away:
                break
            case .idle, .ended, .closed:
                return []
            }
            if !holding {
                holding = true
                effects.append(.beginBackgroundTask)
            }
            return effects

        case .foreground:
            guard !foreground else { return [] }
            foreground = true
            var effects: [ViewerEffect] = []
            if holding {
                holding = false
                effects.append(.endBackgroundTask)
            }
            guard stage == .away else { return effects }
            stage = .comingBack
            if !lostAway { return effects + [.back] }
            // The other side cannot take this iPhone back: as before, the
            // session ended when Mnet left the screen.
            if ticket.isEmpty { return effects + end(.sessionEnded, []) }
            return effects + [.resume(ticket)]

        case .back(let next):
            guard stage == .comingBack else { return [] }
            if let next {
                ticket = next
                droppedAt = nil
                wait = 1
                if foreground {
                    stage = .viewing
                    return []
                }
                stage = .away
                return [.away]
            }
            if ticket.isEmpty { return end(.sessionEnded, [.release]) }
            droppedAt = droppedAt ?? now
            return [.release, .resume(ticket)]

        case .backgroundExpired:
            guard holding else { return [] }
            holding = false
            return [.endBackgroundTask]

        case .accessGone:
            // No ticket brings back a session to a device this iPhone may no
            // longer view, or that is gone: say so now, not in ten minutes.
            switch stage {
            case .comingBack, .away, .reconnecting:
                return end(.sessionEnded, [.cancelAttempt, .release])
            default:
                return [] // while viewing, the engine ends the session itself
            }

        case .end:
            guard stage != .closed else { return [] }
            stage = .closed
            ticket = ""
            var effects: [ViewerEffect] = [.cancelAttempt, .stopAnswerTimer, .close]
            if holding {
                holding = false
                effects.append(.endBackgroundTask)
            }
            return effects + [.dismiss]
        }
    }

    private mutating func failed(_ failure: ViewerFailure, now: Double) -> [ViewerEffect] {
        switch stage {
        case .asking:
            switch failure {
            case .declined: return end(.declined, [.stopAnswerTimer])
            case .notAllowed: return end(.unshared, [.stopAnswerTimer])
            default:
                // The app there may be starting to share: tried again until
                // the answer timer runs out, saying why meanwhile.
                notSharingYet = failure == .notSharing
                return retry()
            }
        case .reconnecting:
            switch failure {
            case .declined: return end(.declined, [])
            case .notAllowed: return end(.unshared, [])
            case .notSharing: return end(.stoppedSharing, [])
            default: return retry()
            }
        case .comingBack:
            // Only "The session ended." is final. Anything else may be the
            // network, or a host that cannot reach its server for now: the
            // same ticket is tried again, quietly, for as long as the other
            // side keeps the session.
            if failure == .ended || now - (droppedAt ?? now) >= Self.comeBackSeconds {
                return end(.sessionEnded, [])
            }
            return retry()
        default:
            return []
        }
    }

    private mutating func retry() -> [ViewerEffect] {
        let after = wait
        wait = min(wait * 2, Self.longestWait)
        return [.retry(after: after)]
    }

    private mutating func end(_ why: ViewerEnding, _ effects: [ViewerEffect]) -> [ViewerEffect] {
        stage = .ended(why)
        ticket = ""
        guard holding else { return effects }
        holding = false
        return effects + [.endBackgroundTask]
    }
}

// What the viewer says. who: the person, or for my own device its name.
enum ViewerWords {
    static let comingBack = "Coming back…"
    static let confirmTitle = "Confirm it's you"

    static func confirmReason(_ label: String) -> String { "To open \(label)" }

    static func asking(who: String, label: String, mine: Bool, opensItself: Bool, notSharingYet: Bool = false) -> (title: String, detail: String) {
        if notSharingYet { return ("Waiting for \(label)…", notSharingHow(who: who, mine: mine)) }
        if opensItself { return ("Connecting…", label) }
        return mine ? ("Asking \(label)…", "Someone there has to tap Allow.") : ("Asking \(who)…", label)
    }

    // What makes a screen available: Show my screen now and then Start sharing, on that device.
    static func notSharingHow(who: String, mine: Bool) -> String {
        mine ? "Open Mnet on it, tap Show my screen now, then Start sharing." : "\(who) has to open Mnet there, tap Show my screen now, then Start sharing."
    }

    static func ending(_ why: ViewerEnding, who: String, label: String, mine: Bool) -> (title: String, detail: String, askAgain: Bool) {
        let there = mine ? "Someone there has to tap Allow." : label
        switch why {
        case .declined: return ("\(who) declined.", there, true)
        case .noAnswer: return ("No answer from \(who).", there, true)
        case .notSharing: return ("\(label) isn't sharing its screen.", notSharingHow(who: who, mine: mine), true)
        case .unshared: return ("\(who) stopped sharing this with you", label, false)
        case .stoppedSharing: return ("\(who) stopped sharing.", label, true)
        case .sessionEnded: return ("The session ended.", label, true)
        }
    }
}
