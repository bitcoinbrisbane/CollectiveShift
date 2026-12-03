# iOS app

SwiftUI, iOS 17+. Scaffold, theme and API client are in (#7); sign-in is #8.

## Run

```sh
brew install xcodegen   # once
cd ios && xcodegen generate
open CSSignals.xcodeproj
```

The Debug config points `API_BASE_URL` at `http://localhost:8080`; start the backend first:

```sh
cd backend
SESSION_SECRET=$(openssl rand -base64 32) ENCRYPTION_KEY=$(openssl rand -base64 32) \
DATABASE_URL=memory go run -tags nopg ./cmd/api
```

The Signals and Account tabs show a live `/healthz` indicator. Release points at
production (`API_BASE_URL` in `project.yml`).

## Structure

```
ios/
  project.yml              XcodeGen spec (the .xcodeproj is generated, not committed)
  CSSignals/
    App/                   App entry, tab bar, UIKit appearance
    Theme/                 Tokens and components from design/mockups
    API/                   APIClient (async/await, typed APIError), models
    Auth/                  Keychain (session token); CS sign-in + passkeys arrive with #8
    Features/
      Signals/             Feed + detail            (#9)
      Wallet/              Asset donut + net worth
      Trades/              History                  (#11)
      Account/             Swyftx key, passkeys     (#12)
    Resources/Fonts/       Space Grotesk + Inter (OFL, licences alongside)
  CSSignalsTests/          Model decoding and error mapping
```

## Rules

- Talk only to our API (`API_BASE_URL` per build config). Never call Swyftx, X or
  Collective Shift directly, except the Collective Shift sign-in page in
  `ASWebAuthenticationSession`.
- The session token lives in the Keychain; nothing sensitive goes in `UserDefaults`.
- Every trade is confirmed with a passkey assertion (#5) and uses a new idempotency
  key per tap.
- Keep the disclaimer visible wherever signals or trades appear; prefer the server's
  copy from the response over `DisclaimerFooter.fallback`.

## Design

Source of truth: [design canvas](https://claude.ai/artifact/LKHQvuH79q7nwZSbCWym61) and `../design/mockups/`.

| Token | Value |
|---|---|
| Ground | `#0E1116` |
| Surface | `#171B22` |
| Border | `#262C36` |
| Text / muted | `#E8EAED` / `#9AA3AF` |
| Accent | `#7CA4FF` |
| Buy / Sell / Demo | `#3DDC97` / `#FF8A65` / `#F5B544` |
| Type | Space Grotesk (headings), Inter (body) |
| Radius | 14 (buttons), 16 (cards) |

Tokens live in `CSSignals/Theme/Theme.swift`; keep the two in sync.
