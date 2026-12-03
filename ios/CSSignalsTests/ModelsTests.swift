import XCTest
@testable import CSSignals

final class ModelsTests: XCTestCase {
    let decoder = APIClient.makeDecoder()

    // Shaped exactly like backend/internal/httpapi listSignals output; Go emits
    // RFC 3339 dates both with and without fractional seconds.
    func testDecodesSignalsResponse() throws {
        let json = Data("""
        {
          "signals": [{
            "id": 42, "asset": "BTC", "action": "BUY",
            "score": 0.31, "zScore": 1.4, "confidence": 0.72, "modelProbUp": 0.64,
            "mentions": 12, "authors": 5, "priceAud": 151200.5,
            "contributors": [{"handle": "alice", "weight": 0.5, "score": 0.8}],
            "windowStart": "2026-11-30T00:00:00Z",
            "windowEnd": "2026-11-30T06:00:00.123456789Z",
            "createdAt": "2026-11-30T06:00:01.5Z"
          }],
          "disclaimer": "General information only."
        }
        """.utf8)
        let res = try decoder.decode(SignalsResponse.self, from: json)
        XCTAssertEqual(res.signals.count, 1)
        let s = try XCTUnwrap(res.signals.first)
        XCTAssertEqual(s.id, 42)
        XCTAssertEqual(s.action, .buy)
        XCTAssertEqual(s.contributors.first?.handle, "alice")
        XCTAssertEqual(s.modelProbUp, 0.64)
        XCTAssertFalse(res.disclaimer.isEmpty)
    }

    func testDecodesSignalWithoutOptionalFields() throws {
        let json = Data("""
        {
          "id": 1, "asset": "ETH", "action": "HOLD",
          "score": 0, "zScore": 0, "confidence": 0,
          "mentions": 0, "authors": 0, "priceAud": 0,
          "contributors": [],
          "windowStart": "2026-11-30T00:00:00Z",
          "windowEnd": "2026-11-30T06:00:00Z",
          "createdAt": "2026-11-30T06:00:00Z"
        }
        """.utf8)
        let s = try decoder.decode(Signal.self, from: json)
        XCTAssertNil(s.modelProbUp)
        XCTAssertEqual(s.action, .hold)
    }

    func testDecodesTrade() throws {
        let json = Data("""
        {
          "trades": [{
            "id": "t-1", "asset": "BTC", "side": "BUY", "amountAud": 100,
            "orderType": "MARKET_BUY", "idempotencyKey": "key-0000000000000001",
            "status": "SUBMITTED", "exchangeRef": "ord-1",
            "createdAt": "2026-11-30T06:00:00.25Z"
          }]
        }
        """.utf8)
        let res = try decoder.decode(TradesResponse.self, from: json)
        let t = try XCTUnwrap(res.trades.first)
        XCTAssertEqual(t.status, .submitted)
        XCTAssertNil(t.signalId)
        XCTAssertNil(t.limitPrice)
    }

    func testDecodesPortfolio() throws {
        let json = Data("""
        {
          "totalAud": 45000,
          "assets": [
            {"code": "BTC", "name": "Bitcoin", "balance": 0.5, "priceAud": 88000, "valueAud": 44000, "share": 0.9777777777777777},
            {"code": "AUD", "name": "Australian Dollars", "balance": 1000, "priceAud": 1, "valueAud": 1000, "share": 0.022222222222222223}
          ],
          "asOf": "2026-12-03T09:30:00.123Z"
        }
        """.utf8)
        let p = try decoder.decode(Portfolio.self, from: json)
        XCTAssertEqual(p.totalAud, 45000)
        XCTAssertEqual(p.assets.first?.code, "BTC")
        XCTAssertEqual(p.assets.map(\.share).reduce(0, +), 1.0, accuracy: 1e-9)
    }

    func testErrorMapping() {
        let body = Data(#"{"error": "connect your Swyftx account first"}"#.utf8)
        XCTAssertNil(APIClient.error(status: 200, data: Data()))
        XCTAssertEqual(APIClient.error(status: 401, data: body), .unauthorized)
        XCTAssertEqual(
            APIClient.error(status: 403, data: body),
            .forbidden("connect your Swyftx account first")
        )
        XCTAssertEqual(
            APIClient.error(status: 428, data: body),
            .api(status: 428, message: "connect your Swyftx account first")
        )
        XCTAssertEqual(
            APIClient.error(status: 500, data: Data()),
            .api(status: 500, message: "request failed (500)")
        )
    }
}
