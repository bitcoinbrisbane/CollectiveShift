import Charts
import SwiftUI

// Portfolio: total net worth and an asset donut from GET /v1/swyftx/portfolio, which values
// the user's Swyftx balances at indicative sell prices in AUD.
struct PortfolioView: View {
    @Environment(APIClient.self) private var api
    @State private var state: LoadState = .loading

    enum LoadState: Equatable {
        case loading
        case loaded(Portfolio)
        case signedOut
        case needsSwyftx
        case failed(String)
    }

    var body: some View {
        ScreenScaffold(title: "Portfolio") {
            switch state {
            case .loading:
                Card {
                    HStack(spacing: 10) {
                        ProgressView()
                        Text("Loading portfolio…")
                            .font(Theme.body(14))
                            .foregroundStyle(Theme.muted)
                    }
                }
            case .loaded(let portfolio):
                PortfolioDonut(portfolio: portfolio)
                HoldingsList(assets: portfolio.assets)
                Text("Valued at indicative Swyftx sell prices, \(portfolio.asOf.formatted(date: .omitted, time: .shortened)).")
                    .font(Theme.body(12))
                    .foregroundStyle(Theme.muted)
            case .signedOut:
                message("Sign in to see your portfolio",
                        "Your balances come from your own Swyftx account. Sign-in arrives with #8.")
            case .needsSwyftx:
                message("Connect your Swyftx account",
                        "Add your Swyftx API key under Account to see balances and net worth.")
            case .failed(let reason):
                Card {
                    Text(reason)
                        .font(Theme.body(14))
                        .foregroundStyle(Theme.sell)
                    Button("Retry") { Task { await load() } }
                        .font(Theme.body(14, .semibold))
                        .foregroundStyle(Theme.accent)
                }
            }
        }
        .task { await load() }
    }

    private func message(_ title: String, _ detail: String) -> some View {
        Card {
            Text(title)
                .font(Theme.heading(17, .medium))
                .foregroundStyle(Theme.text)
            Text(detail)
                .font(Theme.body(14))
                .foregroundStyle(Theme.muted)
        }
    }

    private func load() async {
        #if DEBUG
        // `-demoPortfolio` shows sample data in the simulator until sign-in (#8) lands.
        if ProcessInfo.processInfo.arguments.contains("-demoPortfolio") {
            state = .loaded(.demo)
            return
        }
        #endif
        guard api.isSignedIn else {
            state = .signedOut
            return
        }
        do {
            state = .loaded(try await api.portfolio())
        } catch APIError.unauthorized {
            state = .signedOut
        } catch APIError.api(428, _) {
            state = .needsSwyftx
        } catch {
            state = .failed(error.localizedDescription)
        }
    }
}

struct PortfolioDonut: View {
    let portfolio: Portfolio

    var body: some View {
        Card {
            Chart(Array(portfolio.assets.enumerated()), id: \.element.id) { index, asset in
                SectorMark(
                    angle: .value("Value", asset.valueAud),
                    innerRadius: .ratio(0.72),
                    angularInset: 1.5
                )
                .cornerRadius(3)
                .foregroundStyle(Theme.donutPalette[index % Theme.donutPalette.count])
            }
            .frame(height: 220)
            .overlay {
                VStack(spacing: 4) {
                    Text("Net worth")
                        .font(Theme.body(13))
                        .foregroundStyle(Theme.muted)
                    Text(portfolio.totalAud, format: .aud)
                        .font(Theme.heading(26, .bold))
                        .foregroundStyle(Theme.text)
                }
            }
        }
    }
}

struct HoldingsList: View {
    let assets: [PortfolioAsset]

    var body: some View {
        Card {
            ForEach(Array(assets.enumerated()), id: \.element.id) { index, asset in
                if index > 0 {
                    Divider().overlay(Theme.border)
                }
                HStack(spacing: 10) {
                    Circle()
                        .fill(Theme.donutPalette[index % Theme.donutPalette.count])
                        .frame(width: 10, height: 10)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(asset.code)
                            .font(Theme.body(15, .semibold))
                            .foregroundStyle(Theme.text)
                        Text(asset.balance, format: .number.precision(.significantDigits(1...8)))
                            .font(Theme.body(12))
                            .foregroundStyle(Theme.muted)
                    }
                    Spacer()
                    VStack(alignment: .trailing, spacing: 2) {
                        Text(asset.valueAud, format: .aud)
                            .font(Theme.body(15, .medium))
                            .foregroundStyle(Theme.text)
                        Text(asset.share, format: .percent.precision(.fractionLength(1)))
                            .font(Theme.body(12))
                            .foregroundStyle(Theme.muted)
                    }
                }
            }
        }
    }
}

extension FormatStyle where Self == FloatingPointFormatStyle<Double>.Currency {
    // The API is AUD throughout; pin the locale so it renders as $ not A$.
    static var aud: Self {
        .currency(code: "AUD").locale(Locale(identifier: "en_AU"))
    }
}

extension Theme {
    static let donutPalette: [Color] = [
        accent, buy, demo, sell,
        Color(hex: 0xB48CFF), // violet
        Color(hex: 0x5BD0C7), // teal
        Color(hex: 0xE878B2), // pink
        muted,
    ]
}

#if DEBUG
extension Portfolio {
    static let demo = Portfolio(
        totalAud: 48_230.55,
        assets: [
            PortfolioAsset(code: "BTC", name: "Bitcoin", balance: 0.31, priceAud: 88_601.52, valueAud: 27_466.47, share: 0.569),
            PortfolioAsset(code: "ETH", name: "Ethereum", balance: 3.2, priceAud: 2_514.10, valueAud: 8_045.12, share: 0.167),
            PortfolioAsset(code: "AUD", name: "Australian Dollars", balance: 6_950.00, priceAud: 1, valueAud: 6_950.00, share: 0.144),
            PortfolioAsset(code: "SOL", name: "Solana", balance: 24.0, priceAud: 198.50, valueAud: 4_764.00, share: 0.099),
            PortfolioAsset(code: "XRP", name: "XRP", balance: 310.0, priceAud: 3.24, valueAud: 1_004.96, share: 0.021),
        ],
        asOf: .now
    )
}

#Preview {
    PortfolioView().environment(APIClient())
}
#endif
