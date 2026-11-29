package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn"
	wt "github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn/webauthntest"
)

const uv = wt.FlagUP | wt.FlagUV | wt.FlagBE | wt.FlagBS

type beginResp struct {
	ChallengeID string `json:"challengeId"`
	PublicKey   struct {
		Challenge string `json:"challenge"`
		User      struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"publicKey"`
}

func decode[T any](t *testing.T, rr *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rr.Body, err)
	}
	return v
}

func TestPasskeyRegisterLoginRevoke(t *testing.T) {
	s, _ := newTestServer(t, "pro")
	h := s.Routes()
	tok := login(t, h)
	a := wt.New("signals.example.com", "https://signals.example.com")

	// Register.
	rr := do(t, h, "POST", "/v1/passkeys/register/begin", tok, nil)
	if rr.Code != 200 {
		t.Fatalf("register begin: %d %s", rr.Code, rr.Body)
	}
	b := decode[beginResp](t, rr)
	ch, _ := webauthn.DecodeB64(b.PublicKey.Challenge)
	userHandle := b.PublicKey.User.ID
	cd, att := a.Register(ch, uv)
	finish := map[string]string{"challengeId": b.ChallengeID, "credentialId": webauthn.B64.EncodeToString(a.CredID),
		"clientDataJSON": webauthn.B64.EncodeToString(cd), "attestationObject": webauthn.B64.EncodeToString(att), "name": "Lucas's iPhone"}
	if rr := do(t, h, "POST", "/v1/passkeys/register/finish", tok, finish); rr.Code != 201 {
		t.Fatalf("register finish: %d %s", rr.Code, rr.Body)
	}
	if rr := do(t, h, "POST", "/v1/passkeys/register/finish", tok, finish); rr.Code != 400 {
		t.Fatalf("replayed registration challenge must fail: %d", rr.Code)
	}

	// Sign in with no session.
	loginWith := func(flags byte, uh string) *httptest.ResponseRecorder {
		rr := do(t, h, "POST", "/v1/passkeys/login/begin", "", nil)
		lb := decode[beginResp](t, rr)
		ch, _ := webauthn.DecodeB64(lb.PublicKey.Challenge)
		cd, ad, sig := a.Assert(ch, flags)
		return do(t, h, "POST", "/v1/passkeys/login/finish", "", map[string]string{
			"challengeId": lb.ChallengeID, "credentialId": webauthn.B64.EncodeToString(a.CredID),
			"clientDataJSON": webauthn.B64.EncodeToString(cd), "authenticatorData": webauthn.B64.EncodeToString(ad),
			"signature": webauthn.B64.EncodeToString(sig), "userHandle": uh,
		})
	}
	rr = loginWith(uv, userHandle)
	if rr.Code != 200 {
		t.Fatalf("passkey login: %d %s", rr.Code, rr.Body)
	}
	session := decode[struct{ Token string }](t, rr).Token
	if rr := do(t, h, "GET", "/v1/me", session, nil); rr.Code != 200 {
		t.Fatalf("session from passkey should work: %d", rr.Code)
	}
	if rr := loginWith(wt.FlagUP, userHandle); rr.Code != 401 {
		t.Fatalf("no Face ID (UV) must fail: %d", rr.Code)
	}
	if rr := loginWith(uv, webauthn.B64.EncodeToString([]byte("someone-else"))); rr.Code != 401 {
		t.Fatalf("mismatched user handle must fail: %d", rr.Code)
	}

	// List, then revoke: the passkey stops working.
	list := decode[struct {
		Passkeys []struct{ ID, Name string }
	}](t, do(t, h, "GET", "/v1/passkeys", session, nil))
	if len(list.Passkeys) != 1 || list.Passkeys[0].Name != "Lucas's iPhone" {
		t.Fatalf("list: %+v", list)
	}
	if rr := do(t, h, "DELETE", "/v1/passkeys/"+list.Passkeys[0].ID, session, nil); rr.Code != 204 {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body)
	}
	if rr := loginWith(uv, userHandle); rr.Code != 401 {
		t.Fatalf("revoked passkey must fail: %d", rr.Code)
	}
}

func TestPasskeyLoginStillChecksMembership(t *testing.T) {
	s, _ := newTestServer(t, "pro")
	h := s.Routes()
	tok := login(t, h)
	a := wt.New("signals.example.com", "https://signals.example.com")
	b := decode[beginResp](t, do(t, h, "POST", "/v1/passkeys/register/begin", tok, nil))
	ch, _ := webauthn.DecodeB64(b.PublicKey.Challenge)
	cd, att := a.Register(ch, uv)
	do(t, h, "POST", "/v1/passkeys/register/finish", tok, map[string]string{"challengeId": b.ChallengeID,
		"credentialId": webauthn.B64.EncodeToString(a.CredID), "clientDataJSON": webauthn.B64.EncodeToString(cd),
		"attestationObject": webauthn.B64.EncodeToString(att)})

	// Membership lapses: the next re-check finds the member gone.
	s.Membership = fakeCS{tier: ""}
	s.Recheck = time.Nanosecond
	lb := decode[beginResp](t, do(t, h, "POST", "/v1/passkeys/login/begin", "", nil))
	ch, _ = webauthn.DecodeB64(lb.PublicKey.Challenge)
	cd2, ad, sig := a.Assert(ch, uv)
	rr := do(t, h, "POST", "/v1/passkeys/login/finish", "", map[string]string{"challengeId": lb.ChallengeID,
		"credentialId": webauthn.B64.EncodeToString(a.CredID), "clientDataJSON": webauthn.B64.EncodeToString(cd2),
		"authenticatorData": webauthn.B64.EncodeToString(ad), "signature": webauthn.B64.EncodeToString(sig)})
	if rr.Code != 403 {
		t.Fatalf("lapsed member must be refused even with a valid passkey: %d %s", rr.Code, rr.Body)
	}
}

func TestAppleAppSiteAssociation(t *testing.T) {
	s, _ := newTestServer(t, "pro")
	rr := do(t, s.Routes(), "GET", "/.well-known/apple-app-site-association", "", nil)
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("aasa: %d %s", rr.Code, rr.Header())
	}
	var v struct{ Webcredentials struct{ Apps []string } }
	json.Unmarshal(rr.Body.Bytes(), &v)
	if len(v.Webcredentials.Apps) != 1 {
		t.Fatalf("aasa body: %s", rr.Body)
	}
}
