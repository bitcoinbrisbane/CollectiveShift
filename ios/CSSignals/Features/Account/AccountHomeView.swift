import SwiftUI

// Placeholder until sign-in (#8) and account management (#12) land.
struct AccountHomeView: View {
    @Environment(APIClient.self) private var api

    var body: some View {
        ScreenScaffold(title: "Account") {
            APIStatusCard()

            Card {
                row("Signed in", api.isSignedIn ? "Yes" : "Not yet — sign-in arrives with #8")
                Divider().overlay(Theme.border)
                row("Environment", environmentName)
                Divider().overlay(Theme.border)
                row("Version", appVersion)
            }
        }
    }

    private func row(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(label)
                .font(Theme.body(14))
                .foregroundStyle(Theme.muted)
            Spacer()
            Text(value)
                .font(Theme.body(14, .medium))
                .foregroundStyle(Theme.text)
                .multilineTextAlignment(.trailing)
        }
    }

    private var environmentName: String {
        api.baseURL.host() == "localhost" ? "Local" : "Production"
    }

    private var appVersion: String {
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.0"
        let build = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "0"
        return "\(version) (\(build))"
    }
}

#Preview {
    AccountHomeView().environment(APIClient())
}
