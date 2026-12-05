import SwiftUI

struct RootView: View {
    @Environment(APIClient.self) private var api
    @State private var selection = RootView.initialTab

    enum Tab: String {
        case signals, portfolio, trades, account
    }

    var body: some View {
        TabView(selection: $selection) {
            SignalsHomeView()
                .tabItem { Label("Signals", systemImage: "waveform.path.ecg") }
                .tag(Tab.signals)
            PortfolioView()
                .tabItem { Label("Portfolio", systemImage: "chart.pie.fill") }
                .tag(Tab.portfolio)
            TradesHomeView()
                .tabItem { Label("Trades", systemImage: "arrow.left.arrow.right") }
                .tag(Tab.trades)
            AccountHomeView()
                .tabItem { Label("Account", systemImage: "person.crop.circle") }
                .tag(Tab.account)
        }
        .task { await api.checkHealth() }
    }

    // Debug builds can start on a given tab (`-tab portfolio`), used by tooling screenshots.
    static var initialTab: Tab {
        #if DEBUG
        if let i = ProcessInfo.processInfo.arguments.firstIndex(of: "-tab"),
           i + 1 < ProcessInfo.processInfo.arguments.count,
           let tab = Tab(rawValue: ProcessInfo.processInfo.arguments[i + 1]) {
            return tab
        }
        #endif
        return .signals
    }
}

// Shared chrome for the placeholder tabs until their features land (#9, #11, #12).
// The header is drawn in-content with the theme type, like the mockups, rather than
// through the system navigation bar.
struct ScreenScaffold<Content: View>: View {
    let title: String
    @ViewBuilder var content: Content

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    Text(title)
                        .font(Theme.heading(30, .bold))
                        .foregroundStyle(Theme.text)
                        .padding(.top, 8)
                    content
                }
                .padding(16)
            }
            .background(Theme.ground)
            .toolbar(.hidden, for: .navigationBar)
        }
    }
}

struct APIStatusCard: View {
    @Environment(APIClient.self) private var api

    var body: some View {
        Card {
            HStack(spacing: 8) {
                Circle().fill(dotColor).frame(width: 8, height: 8)
                Text(statusText)
                    .font(Theme.body(14, .medium))
                    .foregroundStyle(Theme.text)
                Spacer()
                Button("Retry") {
                    Task { await api.checkHealth() }
                }
                .font(Theme.body(13, .semibold))
                .foregroundStyle(Theme.accent)
            }
            Text(api.baseURL.absoluteString)
                .font(Theme.body(12))
                .foregroundStyle(Theme.muted)
        }
    }

    private var dotColor: Color {
        switch api.health {
        case .unknown: Theme.muted
        case .ok: Theme.buy
        case .down: Theme.sell
        }
    }

    private var statusText: String {
        switch api.health {
        case .unknown: "Checking API…"
        case .ok: "API connected"
        case .down(let reason): "API unreachable — \(reason)"
        }
    }
}
