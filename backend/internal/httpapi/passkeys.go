package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn"
)

// Passkeys (#4). A member proves Collective Shift membership once (/v1/auth/exchange), then
// registers a passkey and signs in with it. Passkey sign-in still enforces the periodic
// membership re-check, so a cancelled member loses access even with a valid passkey.

const (
	challengeTTL       = 5 * time.Minute
	maxPasskeysPerUser = 10
)

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) newChallenge(r *http.Request, userID, kind string) (string, []byte, error) {
	v, err := webauthn.NewChallenge()
	if err != nil {
		return "", nil, err
	}
	id := newID()
	err = s.Store.CreateChallenge(r.Context(), &store.Challenge{ID: id, UserID: userID, Kind: kind, Value: v, ExpiresAt: time.Now().Add(challengeTTL)})
	return id, v, err
}

// ---- registration (signed in) ----

func (s *Server) passkeyRegisterBegin(w http.ResponseWriter, r *http.Request, u *store.User) {
	existing, err := s.Store.ListPasskeys(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load passkeys")
		return
	}
	if len(existing) >= maxPasskeysPerUser {
		writeErr(w, http.StatusBadRequest, "too many passkeys; remove one first")
		return
	}
	id, ch, err := s.newChallenge(r, u.ID, "register")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not create challenge")
		return
	}
	exclude := make([]map[string]string, 0, len(existing))
	for _, p := range existing {
		exclude = append(exclude, map[string]string{"type": "public-key", "id": p.ID})
	}
	name := u.Email
	if name == "" {
		name = u.Name
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challengeId": id,
		"publicKey": map[string]any{
			"rp":               map[string]string{"id": s.RP.ID, "name": s.RP.Name},
			"user":             map[string]string{"id": webauthn.B64.EncodeToString([]byte(u.ID)), "name": name, "displayName": u.Name},
			"challenge":        webauthn.B64.EncodeToString(ch),
			"pubKeyCredParams": []map[string]any{{"type": "public-key", "alg": webauthn.AlgES256}},
			"timeout":          challengeTTL.Milliseconds(),
			"attestation":      "none",
			"authenticatorSelection": map[string]string{
				"residentKey": "required", "userVerification": "required",
			},
			"excludeCredentials": exclude,
		},
	})
}

func (s *Server) passkeyRegisterFinish(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		ChallengeID       string `json:"challengeId"`
		CredentialID      string `json:"credentialId"`
		ClientDataJSON    string `json:"clientDataJSON"`
		AttestationObject string `json:"attestationObject"`
		Name              string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	ch, err := s.Store.ConsumeChallenge(r.Context(), in.ChallengeID, "register", time.Now())
	if err != nil || ch.UserID != u.ID {
		writeErr(w, http.StatusBadRequest, "challenge expired; try again")
		return
	}
	credID, e1 := webauthn.DecodeB64(in.CredentialID)
	cd, e2 := webauthn.DecodeB64(in.ClientDataJSON)
	att, e3 := webauthn.DecodeB64(in.AttestationObject)
	if errors.Join(e1, e2, e3) != nil || len(credID) == 0 {
		writeErr(w, http.StatusBadRequest, "invalid passkey response")
		return
	}
	cred, err := s.RP.VerifyRegistration(ch.Value, cd, att, credID)
	if err != nil {
		s.Log.Warn("passkey register rejected", "user", u.ID, "err", err)
		writeErr(w, http.StatusBadRequest, "passkey could not be verified")
		return
	}
	name := strings.TrimSpace(in.Name)
	if len(name) > 64 {
		name = name[:64]
	}
	if name == "" {
		name = "Passkey"
	}
	p := &store.Passkey{ID: webauthn.B64.EncodeToString(cred.ID), UserID: u.ID, PublicKey: cred.PublicKey,
		SignCount: cred.SignCount, AAGUID: cred.AAGUID, Name: name, BackedUp: cred.BackedUp}
	if err := s.Store.AddPasskey(r.Context(), p); errors.Is(err, store.ErrConflict) {
		writeErr(w, http.StatusConflict, "this passkey is already registered")
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save passkey")
		return
	}
	s.Log.Info("passkey registered", "user", u.ID, "backedUp", p.BackedUp)
	p.CreatedAt = time.Now()
	writeJSON(w, http.StatusCreated, map[string]any{"passkey": p})
}

// ---- sign-in (public) ----

func (s *Server) passkeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	id, ch, err := s.newChallenge(r, "", "login")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not create challenge")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challengeId": id,
		"publicKey": map[string]any{
			"rpId": s.RP.ID, "challenge": webauthn.B64.EncodeToString(ch),
			"timeout": challengeTTL.Milliseconds(), "userVerification": "required",
			"allowCredentials": []any{}, // discoverable: the device picks the account
		},
	})
}

func (s *Server) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ChallengeID       string `json:"challengeId"`
		CredentialID      string `json:"credentialId"`
		ClientDataJSON    string `json:"clientDataJSON"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
		UserHandle        string `json:"userHandle"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	fail := func() { writeErr(w, http.StatusUnauthorized, "passkey sign-in failed") }

	ch, err := s.Store.ConsumeChallenge(r.Context(), in.ChallengeID, "login", time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, "challenge expired; try again")
		return
	}
	pk, err := s.Store.GetPasskey(r.Context(), strings.TrimRight(in.CredentialID, "="))
	if err != nil {
		fail()
		return
	}
	if in.UserHandle != "" {
		if uh, err := webauthn.DecodeB64(in.UserHandle); err != nil || string(uh) != pk.UserID {
			fail()
			return
		}
	}
	cd, e1 := webauthn.DecodeB64(in.ClientDataJSON)
	ad, e2 := webauthn.DecodeB64(in.AuthenticatorData)
	sig, e3 := webauthn.DecodeB64(in.Signature)
	if errors.Join(e1, e2, e3) != nil {
		fail()
		return
	}
	n, err := s.RP.VerifyAssertion(ch.Value, &webauthn.Credential{PublicKey: pk.PublicKey, SignCount: pk.SignCount}, cd, ad, sig)
	if err != nil {
		s.Log.Warn("passkey login rejected", "passkey", pk.ID, "err", err)
		fail()
		return
	}
	u, err := s.Store.GetUser(r.Context(), pk.UserID)
	if err != nil || u.Disabled {
		writeErr(w, http.StatusForbidden, "membership inactive")
		return
	}
	if time.Since(u.VerifiedAt) > s.Recheck {
		if u, err = s.recheck(r.Context(), u); err != nil {
			writeErr(w, http.StatusForbidden, "membership inactive")
			return
		}
	}
	if err := s.Store.TouchPasskey(r.Context(), pk.ID, n, time.Now()); err != nil {
		s.Log.Error("touch passkey", "err", err)
	}
	tok, exp, err := s.Sessions.Issue(u.ID, u.Tier)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not issue session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "expiresAt": exp, "user": publicUser(u, u.Tier)})
}

// ---- manage (signed in) ----

func (s *Server) listPasskeys(w http.ResponseWriter, r *http.Request, u *store.User) {
	ps, err := s.Store.ListPasskeys(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load passkeys")
		return
	}
	if ps == nil {
		ps = []store.Passkey{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"passkeys": ps})
}

func (s *Server) deletePasskey(w http.ResponseWriter, r *http.Request, u *store.User) {
	if err := s.Store.DeletePasskey(r.Context(), u.ID, r.PathValue("id")); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "passkey not found")
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not remove passkey")
		return
	}
	s.Log.Info("passkey removed", "user", u.ID)
	w.WriteHeader(http.StatusNoContent)
}

// appleAppSiteAssociation lets the iOS app use passkeys for this RP ID (webcredentials).
func (s *Server) appleAppSiteAssociation(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"webcredentials": map[string]any{"apps": s.AppleAppIDs}})
}
