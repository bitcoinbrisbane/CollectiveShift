import Foundation

// Mirrors of the Go API's JSON (backend/internal/httpapi, backend/internal/store).

struct Signal: Decodable, Identifiable, Equatable {
    enum Action: String, Decodable {
        case buy = "BUY"
        case sell = "SELL"
        case hold = "HOLD"
    }

    let id: Int64
    let asset: String
    let action: Action
    let score: Double
    let zScore: Double
    let confidence: Double
    let modelProbUp: Double?
    let mentions: Int
    let authors: Int
    let priceAud: Double
    let contributors: [Contributor]
    let windowStart: Date
    let windowEnd: Date
    let createdAt: Date
}

struct Contributor: Decodable, Equatable {
    let handle: String
    let weight: Double
    let score: Double
}

struct SignalsResponse: Decodable {
    let signals: [Signal]
    let disclaimer: String
}

struct SignalHistoryResponse: Decodable {
    let asset: String
    let signals: [Signal]
}

struct Influencer: Decodable, Identifiable, Equatable {
    var id: String { handle }
    let handle: String
    let weight: Double
    let hits: Int
    let misses: Int
    let followers: Int
}

struct InfluencersResponse: Decodable {
    let influencers: [Influencer]
}

struct User: Decodable, Equatable {
    let id: String
    let name: String
    let email: String
    let tier: String
}

struct AuthConfig: Decodable, Equatable {
    let authorizeUrl: String
    let clientId: String
    let redirectUri: String
    let scopes: [String]
}

struct SessionResponse: Decodable {
    let token: String
    let expiresAt: Date
    let user: User
}

struct Trade: Decodable, Identifiable, Equatable {
    enum Status: String, Decodable {
        case pending = "PENDING"
        case submitted = "SUBMITTED"
        case failed = "FAILED"
    }

    let id: String
    let signalId: Int64?
    let asset: String
    let side: String
    let amountAud: Double
    let orderType: String
    let limitPrice: String?
    let idempotencyKey: String
    let status: Status
    let exchangeRef: String?
    let error: String?
    let createdAt: Date
}

struct TradesResponse: Decodable {
    let trades: [Trade]
}

struct Balance: Decodable, Equatable {
    let assetId: Int
    let availableBalance: String
}

struct BalancesResponse: Decodable {
    let balances: [Balance]
}

struct Quote: Decodable, Equatable {
    let mid: String?
    let price: String
    let amount: String?
    let total: String?
    let feePerUnit: String?
}

struct QuoteResponse: Decodable {
    let quote: Quote
    let disclaimer: String
}

struct SwyftxStatus: Decodable, Equatable {
    let connected: Bool
}

struct PortfolioAsset: Decodable, Equatable, Identifiable {
    var id: String { code }
    let code: String
    let name: String
    let balance: Double
    let priceAud: Double
    let valueAud: Double
    let share: Double // of total, 0..1
}

struct Portfolio: Decodable, Equatable {
    let totalAud: Double
    let assets: [PortfolioAsset]
    let asOf: Date
}
