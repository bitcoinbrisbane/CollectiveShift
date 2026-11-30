import SwiftUI

// Shared building blocks matching the mockups: cards on `surface` with a hairline
// border, pill badges for signal actions, and the ever-present disclaimer.

struct Card<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 12) { content }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(16)
            .background(Theme.surface)
            .clipShape(RoundedRectangle(cornerRadius: Theme.cardRadius))
            .overlay(
                RoundedRectangle(cornerRadius: Theme.cardRadius)
                    .strokeBorder(Theme.border)
            )
    }
}

struct ActionPill: View {
    let action: Signal.Action

    var body: some View {
        Text(action.rawValue)
            .font(Theme.body(12, .semibold))
            .foregroundStyle(Theme.color(for: action))
            .padding(.horizontal, 10)
            .padding(.vertical, 4)
            .background(Theme.color(for: action).opacity(0.14))
            .clipShape(Capsule())
    }
}

struct PrimaryButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(Theme.body(16, .semibold))
            .foregroundStyle(Theme.ground)
            .frame(maxWidth: .infinity)
            .padding(.vertical, 14)
            .background(Theme.accent.opacity(configuration.isPressed ? 0.8 : 1))
            .clipShape(RoundedRectangle(cornerRadius: Theme.buttonRadius))
    }
}

struct DisclaimerFooter: View {
    // The API repeats this with every signals/quote response; screens that load data
    // should show the server's copy. This is the fallback for static screens.
    static let fallback = "Signals are generated automatically from public social media sentiment. They are general information only, not financial advice. Crypto is volatile; only trade what you can afford to lose."

    var text: String = Self.fallback

    var body: some View {
        Text(text)
            .font(Theme.body(12))
            .foregroundStyle(Theme.muted)
            .multilineTextAlignment(.leading)
    }
}
