import SwiftUI
import UIKit

// Multies colours from brand/multies/tokens.json, light and dark.
enum Ink {
    private static func pair(_ light: UInt32, _ dark: UInt32) -> Color {
        Color(UIColor { $0.userInterfaceStyle == .dark ? hex(dark) : hex(light) })
    }
    private static func hex(_ v: UInt32) -> UIColor {
        UIColor(red: CGFloat(v >> 16 & 255) / 255, green: CGFloat(v >> 8 & 255) / 255, blue: CGFloat(v & 255) / 255, alpha: 1)
    }
    static let canvas = pair(0xF5F5F7, 0x0C0C0D)
    static let surface = pair(0xFFFFFF, 0x161618)
    static let fill = pair(0xE8E8ED, 0x2C2C2F)
    static let label = pair(0x1D1D1F, 0xF5F5F7)
    static let muted = pair(0x5A5A5F, 0xAEAEB2)
    static let accent = pair(0x0066CC, 0x0071E3)
    static let accentText = pair(0x0066CC, 0x5EA4FF)
    static let success = pair(0x17692C, 0x30D158)
    static let danger = pair(0xB00017, 0xFF7A72)
    private static let people: [UInt32] = [0x5B7FA6, 0x4F8A8B, 0x5E8C61, 0xA3824A, 0xA65E5E, 0x7D6B9E]

    // The same person always has the same colour.
    static func person(_ key: String) -> Color {
        let sum = key.unicodeScalars.reduce(UInt32(0)) { $0 &* 31 &+ $1.value }
        return Color(hex(people[Int(sum % UInt32(people.count))]))
    }
}

struct BigButton: ButtonStyle {
    var primary = true
    // Something that cannot be undone: the danger colour on the quiet fill.
    var danger = false

    func makeBody(configuration: Configuration) -> some View {
        Face(configuration: configuration, primary: primary && !danger, danger: danger)
    }

    private struct Face: View {
        let configuration: Configuration
        let primary: Bool
        let danger: Bool
        @Environment(\.isEnabled) private var enabled

        var body: some View {
            configuration.label
                .font(.headline)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 16)
                .frame(maxWidth: .infinity, minHeight: 52)
                .background(primary ? Ink.accent : Ink.fill)
                .foregroundStyle(primary ? Color.white : danger ? Ink.danger : Ink.label)
                .clipShape(RoundedRectangle(cornerRadius: 14))
                .opacity(!enabled ? 0.5 : configuration.isPressed ? 0.8 : 1)
        }
    }
}

struct Avatar: View {
    let name: String
    let key: String
    var size: CGFloat = 36
    var grey = false

    var body: some View {
        Text(String(name.prefix(1)).uppercased())
            .font(.system(size: size * 0.42, weight: .semibold))
            .foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(grey ? Color.gray : Ink.person(key))
            .clipShape(Circle())
            .accessibilityHidden(true)
    }
}

// The Mnet mark: the MnetMark image, brand/mnet/Mnet-Portal-Mark.svg in light
// mode and Mnet-Portal-Mark-Dark.svg in dark mode, kept as vectors.
struct BrandMark: View {
    var body: some View {
        Image(decorative: "MnetMark")
            .resizable()
            .scaledToFit()
            .accessibilityHidden(true)
    }
}

// A symbol beside its text. At the accessibility text sizes the symbol grows
// with the text, so it goes above the text, where it cannot press against it.
struct SymbolRow<Symbol: View, Content: View>: View {
    @Environment(\.dynamicTypeSize) private var size
    private let width: CGFloat
    private let spacing: CGFloat
    private let alignment: VerticalAlignment
    private let symbol: Symbol
    private let content: Content

    init(width: CGFloat = 28, spacing: CGFloat = 14, alignment: VerticalAlignment = .center,
         @ViewBuilder symbol: () -> Symbol, @ViewBuilder content: () -> Content) {
        self.width = width
        self.spacing = spacing
        self.alignment = alignment
        self.symbol = symbol()
        self.content = content()
    }

    var body: some View {
        if size.isAccessibilitySize {
            VStack(alignment: .leading, spacing: 8) {
                symbol
                content
            }
        } else {
            HStack(alignment: alignment, spacing: spacing) {
                symbol.frame(width: width)
                content
            }
        }
    }
}

#if !DEBUG
// Debug builds tell the simulator picture step when a page is on the screen.
// A release build has nothing to tell.
struct PictureReady: ViewModifier {
    func body(content: Content) -> some View { content }
}
#endif
