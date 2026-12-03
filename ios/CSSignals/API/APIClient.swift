import Foundation
import Observation

enum APIError: Error, Equatable, LocalizedError {
    case unauthorized
    case forbidden(String)
    case api(status: Int, message: String)
    case network(String)
    case decoding

    var errorDescription: String? {
        switch self {
        case .unauthorized: "Please sign in again."
        case .forbidden(let message): message
        case .api(_, let message): message
        case .network: "Could not reach the server."
        case .decoding: "Unexpected response from the server."
        }
    }
}

// The app's only upstream: our Go API. Everything else (Swyftx, X, Collective Shift)
// is proxied server-side; see the root README.
@Observable
final class APIClient {
    enum Health: Equatable {
        case unknown
        case ok
        case down(String)
    }

    private(set) var health: Health = .unknown

    let baseURL: URL
    private let session: URLSession
    private let decoder = APIClient.makeDecoder()

    init(baseURL: URL? = nil, session: URLSession = .shared) {
        self.baseURL = baseURL ?? Self.configuredBaseURL
        self.session = session
    }

    // Injected into Info.plist from the Debug/Release build config (ios/project.yml).
    static var configuredBaseURL: URL {
        guard let raw = Bundle.main.object(forInfoDictionaryKey: "APIBaseURL") as? String,
              let url = URL(string: raw)
        else { return URL(string: "http://localhost:8080")! }
        return url
    }

    var sessionToken: String? {
        get { Keychain.string(for: Keychain.sessionTokenKey) }
        set {
            if let newValue {
                Keychain.set(newValue, for: Keychain.sessionTokenKey)
            } else {
                Keychain.delete(Keychain.sessionTokenKey)
            }
        }
    }

    var isSignedIn: Bool { sessionToken != nil }

    // MARK: - Endpoints

    @discardableResult
    func checkHealth() async -> Health {
        do {
            let (data, response) = try await session.data(for: request("GET", "/healthz", authorized: false))
            if let http = response as? HTTPURLResponse, http.statusCode == 200,
               String(data: data, encoding: .utf8) == "ok" {
                health = .ok
            } else {
                health = .down("unexpected response")
            }
        } catch {
            health = .down(error.localizedDescription)
        }
        return health
    }

    func authConfig() async throws -> AuthConfig {
        try await get("/v1/auth/config", authorized: false)
    }

    func me() async throws -> User {
        try await get("/v1/me")
    }

    func signals() async throws -> SignalsResponse {
        try await get("/v1/signals")
    }

    func signalHistory(asset: String, limit: Int = 100) async throws -> SignalHistoryResponse {
        try await get("/v1/signals/\(asset)?limit=\(limit)")
    }

    func influencers() async throws -> InfluencersResponse {
        try await get("/v1/influencers")
    }

    func trades() async throws -> TradesResponse {
        try await get("/v1/trades")
    }

    func swyftxStatus() async throws -> SwyftxStatus {
        try await get("/v1/swyftx/status")
    }

    func portfolio() async throws -> Portfolio {
        try await get("/v1/swyftx/portfolio")
    }

    // MARK: - Transport

    private func get<T: Decodable>(_ path: String, authorized: Bool = true) async throws -> T {
        try await send(request("GET", path, authorized: authorized))
    }

    func post<T: Decodable>(_ path: String, body: some Encodable, authorized: Bool = true) async throws -> T {
        var req = request("POST", path, authorized: authorized)
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONEncoder().encode(body)
        return try await send(req)
    }

    private func request(_ method: String, _ path: String, authorized: Bool) -> URLRequest {
        var req = URLRequest(url: URL(string: path, relativeTo: baseURL)!)
        req.httpMethod = method
        req.timeoutInterval = 15
        if authorized, let token = sessionToken {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        return req
    }

    private func send<T: Decodable>(_ req: URLRequest) async throws -> T {
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: req)
        } catch {
            throw APIError.network(error.localizedDescription)
        }
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        if let failure = Self.error(status: status, data: data) {
            if failure == .unauthorized { sessionToken = nil }
            throw failure
        }
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw APIError.decoding
        }
    }

    // Maps the API's {"error": "..."} envelope to a typed error; nil means success.
    static func error(status: Int, data: Data) -> APIError? {
        guard status < 200 || status >= 300 else { return nil }
        let message = (try? JSONDecoder().decode([String: String].self, from: data))?["error"]
            ?? "request failed (\(status))"
        switch status {
        case 401: return .unauthorized
        case 403: return .forbidden(message)
        default: return .api(status: status, message: message)
        }
    }

    // Go's time.Time marshals RFC 3339 with or without fractional seconds.
    static func makeDecoder() -> JSONDecoder {
        let plain = ISO8601DateFormatter()
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { dec in
            let raw = try dec.singleValueContainer().decode(String.self)
            if let date = fractional.date(from: raw) ?? plain.date(from: raw) {
                return date
            }
            throw DecodingError.dataCorrupted(.init(
                codingPath: dec.codingPath,
                debugDescription: "unrecognised date: \(raw)"
            ))
        }
        return decoder
    }
}
