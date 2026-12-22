import SwiftUI
import UIKit

// The picture's touch layer while the viewer controls a phone that takes live
// touch (Viewer.swift). It lies over the whole space the picture is fitted in,
// above the page's own pinch and drag, which are off under it: a finger on a
// bar beside the picture starts nothing, and two fingers pinch on the phone.
// Each finger goes to the page with its point in this view and the picture as
// the page shows it in this view's own bounds, zoom and all
// (TouchForwarder.swift).
struct ControlOverlay: UIViewRepresentable {
    let model: ViewerModel
    // The picture's own pixels, and how the page zooms and moves it.
    let frameWidth: Int
    let frameHeight: Int
    let zoom: Double
    let offsetX: Double
    let offsetY: Double
    let label: String

    func makeUIView(context: Context) -> TouchSurface {
        let surface = TouchSurface()
        update(surface)
        return surface
    }

    func updateUIView(_ surface: TouchSurface, context: Context) {
        update(surface)
    }

    // The layer goes (Zoom, control ended, the picture went): every finger on
    // it lets go on the phone.
    static func dismantleUIView(_ surface: TouchSurface, coordinator: ()) {
        surface.letGo()
    }

    private func update(_ surface: TouchSurface) {
        surface.model = model
        surface.accessibilityLabel = label
        surface.show(TouchSurface.Shown(frameWidth: frameWidth, frameHeight: frameHeight,
                                        zoom: zoom, offsetX: offsetX, offsetY: offsetY))
    }
}

final class TouchSurface: UIView {
    // How the page shows the picture in this view.
    struct Shown: Equatable {
        var frameWidth: Int
        var frameHeight: Int
        var zoom: Double
        var offsetX: Double
        var offsetY: Double
    }

    weak var model: ViewerModel?
    private var shown: Shown?
    private var placed: PictureGeometry?
    // A small id for each finger that started one on the phone: the lowest
    // free, as Android's are. One that started nothing is not here, and
    // nothing it does goes anywhere.
    private var ids: [ObjectIdentifier: Int] = [:]

    override init(frame: CGRect) {
        super.init(frame: frame)
        setUp()
    }

    required init?(coder: NSCoder) {
        super.init(coder: coder)
        setUp()
    }

    private func setUp() {
        isMultipleTouchEnabled = true
        backgroundColor = .clear
        // With VoiceOver on, fingers here still go to the phone as they are.
        isAccessibilityElement = true
        accessibilityTraits = .allowsDirectInteraction
    }

    func show(_ next: Shown) {
        shown = next
        place()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        place()
    }

    // The picture as it is shown in this view's own bounds now.
    private var geometry: PictureGeometry? {
        guard let shown else { return nil }
        return PictureGeometry.shown(frameWidth: shown.frameWidth, frameHeight: shown.frameHeight,
                                     spaceWidth: Double(bounds.width), spaceHeight: Double(bounds.height),
                                     zoom: shown.zoom, offsetX: shown.offsetX, offsetY: shown.offsetY)
    }

    // The picture moved under the fingers (the iPhone turned, the keyboard
    // came, the other phone turned): they let go.
    private func place() {
        let now = geometry
        guard now != placed else { return }
        placed = now
        model?.placed(now)
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        for touch in touches {
            let key = ObjectIdentifier(touch)
            guard ids[key] == nil, let id = freeID() else { continue }
            let at = touch.location(in: self)
            if model?.finger(.down, id: id, x: Double(at.x), y: Double(at.y), in: geometry) == true {
                ids[key] = id
            }
        }
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        for touch in touches {
            guard let id = ids[ObjectIdentifier(touch)] else { continue }
            let at = touch.location(in: self)
            model?.finger(.move, id: id, x: Double(at.x), y: Double(at.y), in: geometry)
        }
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
        for touch in touches {
            guard let id = ids.removeValue(forKey: ObjectIdentifier(touch)) else { continue }
            let at = touch.location(in: self)
            model?.finger(.up, id: id, x: Double(at.x), y: Double(at.y), in: geometry)
        }
    }

    // The system took the touches (a call, Control Centre, an alert): every
    // finger lets go, as on Android.
    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
        letGo()
    }

    // This layer has no recognisers of its own. None of the views around it
    // (the page's pinch and drag among them) may take a finger from the phone
    // in the middle of a swipe.
    override func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
        gestureRecognizer.view === self
    }

    override func willMove(toWindow newWindow: UIWindow?) {
        super.willMove(toWindow: newWindow)
        if newWindow == nil { letGo() }
    }

    // Every finger on the phone lets go, and the touches still on this layer
    // send nothing more.
    func letGo() {
        ids = [:]
        model?.liftFingers()
    }

    private func freeID() -> Int? {
        let taken = Set(ids.values)
        return (0..<TouchForwarder.maxPointers).first { !taken.contains($0) }
    }
}

// The keyboard's field, never seen: what the keyboard types goes to the other
// phone at once (Viewer.swift), Return as Enter and the delete key as
// Backspace. Mnet keeps nothing typed here, so the delete key always has
// something to delete on the other phone. It is the first responder while the
// page is typing.
struct KeyInput: UIViewRepresentable {
    let model: ViewerModel
    let typing: Bool

    func makeUIView(context: Context) -> KeyField {
        let field = KeyField()
        field.model = model
        field.want(typing)
        return field
    }

    func updateUIView(_ field: KeyField, context: Context) {
        field.model = model
        field.want(typing)
    }

    static func dismantleUIView(_ field: KeyField, coordinator: ()) {
        field.want(false)
    }
}

final class KeyField: UIView, UIKeyInput {
    weak var model: ViewerModel?
    // The page wants the keyboard.
    private var wanted = false

    // UITextInputTraits: the keyboard is asked to send letters one by one, as
    // typed, and to correct nothing. These say nothing about what a keyboard
    // remembers: one from another maker may keep what is typed on it.
    var autocorrectionType = UITextAutocorrectionType.no
    var autocapitalizationType = UITextAutocapitalizationType.none
    var spellCheckingType = UITextSpellCheckingType.no
    var smartQuotesType = UITextSmartQuotesType.no
    var smartDashesType = UITextSmartDashesType.no
    var smartInsertDeleteType = UITextSmartInsertDeleteType.no
    var keyboardType = UIKeyboardType.default
    var keyboardAppearance = UIKeyboardAppearance.dark
    var returnKeyType = UIReturnKeyType.default

    override init(frame: CGRect) {
        super.init(frame: frame)
        setUp()
    }

    required init?(coder: NSCoder) {
        super.init(coder: coder)
        setUp()
    }

    private func setUp() {
        backgroundColor = .clear
        isAccessibilityElement = false
        accessibilityElementsHidden = true
    }

    override var canBecomeFirstResponder: Bool { true }

    // Always: what the delete key deletes is on the other phone.
    var hasText: Bool { true }

    func insertText(_ text: String) {
        model?.type(text)
    }

    func deleteBackward() {
        model?.typeKey("backspace")
    }

    // After the page's update, once in a window: the keyboard comes and goes then.
    func want(_ on: Bool) {
        wanted = on
        Task { @MainActor in self.apply() }
    }

    private func apply() {
        if wanted {
            if window != nil && !isFirstResponder { _ = becomeFirstResponder() }
        } else if isFirstResponder {
            _ = resignFirstResponder()
        }
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil { apply() }
    }

    // The keyboard went without the page asking (the field left the screen,
    // another took the keyboard): the page hears of it, so its button is right.
    @discardableResult
    override func resignFirstResponder() -> Bool {
        let done = super.resignFirstResponder()
        if done && wanted {
            wanted = false
            let model = self.model
            Task { @MainActor in model?.keyboardClosed() }
        }
        return done
    }
}
