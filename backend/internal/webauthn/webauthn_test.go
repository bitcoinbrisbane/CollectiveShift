package webauthn_test

import (
	"errors"
	"testing"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn"
	wt "github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn/webauthntest"
)

var rp = &webauthn.RP{ID: "signals.example.com", Name: "CS Signals", Origins: []string{"https://signals.example.com"}}

func register(t *testing.T, a *wt.Authenticator) *webauthn.Credential {
	t.Helper()
	ch, _ := webauthn.NewChallenge()
	cd, att := a.Register(ch, wt.FlagUP|wt.FlagUV|wt.FlagBE|wt.FlagBS)
	cred, err := rp.VerifyRegistration(ch, cd, att, a.CredID)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return cred
}

func TestRegisterAndAssert(t *testing.T) {
	a := wt.New(rp.ID, rp.Origins[0])
	cred := register(t, a)
	if !cred.BackupEligible || !cred.BackedUp || string(cred.ID) != string(a.CredID) {
		t.Fatalf("credential: %+v", cred)
	}
	for i := 0; i < 2; i++ { // synced passkeys keep sign count 0: allowed repeatedly
		ch, _ := webauthn.NewChallenge()
		cd, ad, sig := a.Assert(ch, wt.FlagUP|wt.FlagUV)
		if _, err := rp.VerifyAssertion(ch, cred, cd, ad, sig); err != nil {
			t.Fatalf("assert %d: %v", i, err)
		}
	}
}

func TestRegistrationRejections(t *testing.T) {
	a := wt.New(rp.ID, rp.Origins[0])
	ch, _ := webauthn.NewChallenge()
	other, _ := webauthn.NewChallenge()

	cd, att := a.Register(ch, wt.FlagUP|wt.FlagUV)
	if _, err := rp.VerifyRegistration(other, cd, att, nil); !errors.Is(err, webauthn.ErrChallenge) {
		t.Errorf("wrong challenge: %v", err)
	}
	if _, err := rp.VerifyRegistration(ch, cd, att, []byte("different")); !errors.Is(err, webauthn.ErrMalformed) {
		t.Errorf("credential id mismatch: %v", err)
	}
	cd, att = a.Register(ch, wt.FlagUP) // no user verification
	if _, err := rp.VerifyRegistration(ch, cd, att, nil); !errors.Is(err, webauthn.ErrUserVerify) {
		t.Errorf("no UV: %v", err)
	}
	evil := wt.New(rp.ID, "https://evil.example")
	cd, att = evil.Register(ch, wt.FlagUP|wt.FlagUV)
	if _, err := rp.VerifyRegistration(ch, cd, att, nil); !errors.Is(err, webauthn.ErrOrigin) {
		t.Errorf("wrong origin: %v", err)
	}
	wrongRP := wt.New("evil.example", rp.Origins[0])
	cd, att = wrongRP.Register(ch, wt.FlagUP|wt.FlagUV)
	if _, err := rp.VerifyRegistration(ch, cd, att, nil); !errors.Is(err, webauthn.ErrRPID) {
		t.Errorf("wrong rp id: %v", err)
	}
	cdGet, _, _ := a.Assert(ch, wt.FlagUP|wt.FlagUV)
	if _, err := rp.VerifyRegistration(ch, cdGet, att, nil); !errors.Is(err, webauthn.ErrMalformed) {
		t.Errorf("get clientData used for create: %v", err)
	}
	if _, err := rp.VerifyRegistration(ch, cd, []byte{0xff, 0x00}, nil); err == nil {
		t.Error("garbage attestation should fail")
	}
}

func TestAssertionRejections(t *testing.T) {
	a := wt.New(rp.ID, rp.Origins[0])
	cred := register(t, a)
	ch, _ := webauthn.NewChallenge()

	cd, ad, sig := a.Assert(ch, wt.FlagUP|wt.FlagUV)
	sig[len(sig)-1] ^= 0xff
	if _, err := rp.VerifyAssertion(ch, cred, cd, ad, sig); err == nil {
		t.Error("tampered signature should fail")
	}
	other := wt.New(rp.ID, rp.Origins[0]) // different key, same cred record
	cd, ad, sig = other.Assert(ch, wt.FlagUP|wt.FlagUV)
	if _, err := rp.VerifyAssertion(ch, cred, cd, ad, sig); !errors.Is(err, webauthn.ErrSignature) {
		t.Errorf("wrong key: %v", err)
	}
	cd, ad, sig = a.Assert(ch, wt.FlagUP)
	if _, err := rp.VerifyAssertion(ch, cred, cd, ad, sig); !errors.Is(err, webauthn.ErrUserVerify) {
		t.Errorf("no UV: %v", err)
	}
}

func TestSignCountRegression(t *testing.T) {
	a := wt.New(rp.ID, rp.Origins[0])
	a.Counting = true
	cred := register(t, a)
	ch, _ := webauthn.NewChallenge()
	cd, ad, sig := a.Assert(ch, wt.FlagUP|wt.FlagUV)
	n, err := rp.VerifyAssertion(ch, cred, cd, ad, sig)
	if err != nil || n != cred.SignCount+1 {
		t.Fatalf("counting assert: %d %v", n, err)
	}
	cred.SignCount = n + 5 // stored counter ahead of the authenticator: clone signal
	cd, ad, sig = a.Assert(ch, wt.FlagUP|wt.FlagUV)
	if _, err := rp.VerifyAssertion(ch, cred, cd, ad, sig); !errors.Is(err, webauthn.ErrSignCount) {
		t.Fatalf("regression: %v", err)
	}
}

func FuzzCBOR(f *testing.F) {
	f.Add(wt.Encode(map[string]any{"fmt": "none", "authData": []byte{1, 2, 3}}))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = webauthn.ParseES256(b) // must never panic
	})
}
