import SwiftUI

// Placeholder until trade history lands (#11); placing trades is #10.
struct TradesHomeView: View {
    var body: some View {
        ScreenScaffold(title: "Trades") {
            Card {
                Text("No trades yet")
                    .font(Theme.heading(17, .medium))
                    .foregroundStyle(Theme.text)
                Text("Trade history arrives with #11. Every order is confirmed with Face ID and runs against Swyftx demo until you opt in to live trading.")
                    .font(Theme.body(14))
                    .foregroundStyle(Theme.muted)
            }

            DisclaimerFooter()
        }
    }
}

#Preview {
    TradesHomeView().environment(APIClient())
}
