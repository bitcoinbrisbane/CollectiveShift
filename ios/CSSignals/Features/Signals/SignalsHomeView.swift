import SwiftUI

// Placeholder until the signals feed lands (#9). Shows the pieces the feed will be
// built from, wired to the real theme and API client.
struct SignalsHomeView: View {
    var body: some View {
        ScreenScaffold(title: "Signals") {
            APIStatusCard()

            Card {
                HStack {
                    Text("BTC")
                        .font(Theme.heading(20, .bold))
                        .foregroundStyle(Theme.text)
                    Spacer()
                    ActionPill(action: .buy)
                }
                Text("The live feed arrives with #9: influencer-weighted sentiment, confidence and contributors for each asset.")
                    .font(Theme.body(14))
                    .foregroundStyle(Theme.muted)
            }

            DisclaimerFooter()
        }
    }
}

#Preview {
    SignalsHomeView().environment(APIClient())
}
