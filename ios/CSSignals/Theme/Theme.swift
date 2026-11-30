import SwiftUI

// Design tokens from design/mockups (see ios/README.md for the table).
enum Theme {
    static let ground = Color(hex: 0x0E1116)
    static let surface = Color(hex: 0x171B22)
    static let border = Color(hex: 0x262C36)
    static let text = Color(hex: 0xE8EAED)
    static let muted = Color(hex: 0x9AA3AF)
    static let accent = Color(hex: 0x7CA4FF)
    static let buy = Color(hex: 0x3DDC97)
    static let sell = Color(hex: 0xFF8A65)
    static let demo = Color(hex: 0xF5B544)

    static let buttonRadius: CGFloat = 14
    static let cardRadius: CGFloat = 16

    // Space Grotesk for headings, Inter for body (bundled, OFL).
    enum HeadingWeight: String {
        case regular = "SpaceGrotesk-Regular"
        case medium = "SpaceGrotesk-Medium"
        case bold = "SpaceGrotesk-Bold"
    }

    enum BodyWeight: String {
        case regular = "Inter-Regular"
        case medium = "Inter-Medium"
        case semibold = "Inter-SemiBold"
        case bold = "Inter-Bold"
    }

    static func heading(_ size: CGFloat, _ weight: HeadingWeight = .medium) -> Font {
        .custom(weight.rawValue, size: size)
    }

    static func body(_ size: CGFloat, _ weight: BodyWeight = .regular) -> Font {
        .custom(weight.rawValue, size: size)
    }

    static func color(for action: Signal.Action) -> Color {
        switch action {
        case .buy: buy
        case .sell: sell
        case .hold: muted
        }
    }
}

extension Color {
    init(hex: UInt32) {
        self.init(
            .sRGB,
            red: Double((hex >> 16) & 0xFF) / 255,
            green: Double((hex >> 8) & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255
        )
    }
}
