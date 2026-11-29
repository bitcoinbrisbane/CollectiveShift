# iOS app

SwiftUI, iOS 17+. Not started yet; the scaffold is issue #7.

## Planned structure

```
ios/
  project.yml              XcodeGen spec (generate with `xcodegen`)
  CSSignals/
    App/                   App entry, tab bar, environment
    Theme/                 Colors, fonts, components from design/mockups
    API/                   APIClient, models, errors
    Auth/                  Collective Shift web sign-in (PKCE), passkeys, Keychain
    Features/
      Signals/             Feed + detail            (#9)
      Trade/               Trade sheet              (#10)
      Trades/              History                  (#11)
      Account/             Swyftx key, passkeys     (#12)
      Notifications/       Push permission, token, prefs, deep links (#19)
  CSSignalsTests/
```

## Rules

- Talk only to our API (`BASE_URL` per scheme). Never call Swyftx, X or Collective Shift directly, except the Collective Shift sign-in page in `ASWebAuthenticationSession`.
- The session token lives in the Keychain; nothing sensitive goes in `UserDefaults`.
- Every trade is confirmed with a passkey assertion (#5) and uses a new idempotency key per tap.
- Keep the disclaimer visible wherever signals or trades appear.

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
