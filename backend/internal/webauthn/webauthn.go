// Package webauthn verifies passkey (WebAuthn Level 2/3) registrations and assertions.
//
// Scope, deliberately small: ES256 (P-256) credentials, which is what iCloud Keychain and other
// platform passkeys use; user verification required; attestation statements are not checked
// (we request attestation "none": a passkey proves possession, not device make). Discoverable
// credentials are expected, so login needs no username.
package webauthn

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// RP is the relying party: this API.
type RP struct {
	ID      string   // e.g. "signals.example.com"; must match the iOS associated domain
	Name    string   // shown in the passkey sheet
	Origins []string // allowed clientDataJSON origins, e.g. "https://signals.example.com"
}

const (
	flagUP = 0x01 // user present
	flagUV = 0x04 // user verified (Face ID / passcode)
	flagBE = 0x08 // backup eligible (synced passkey)
	flagBS = 0x10 // backed up
	flagAT = 0x40 // attested credential data included
)

const AlgES256 = -7

var (
	ErrChallenge   = errors.New("webauthn: challenge mismatch")
	ErrOrigin      = errors.New("webauthn: origin not allowed")
	ErrRPID        = errors.New("webauthn: rp id hash mismatch")
	ErrUserVerify  = errors.New("webauthn: user presence and verification required")
	ErrSignature   = errors.New("webauthn: bad signature")
	ErrSignCount   = errors.New("webauthn: sign count did not increase (possible cloned authenticator)")
	ErrUnsupported = errors.New("webauthn: unsupported credential")
	ErrMalformed   = errors.New("webauthn: malformed response")
)

// NewChallenge returns 32 random bytes.
func NewChallenge() ([]byte, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return b, err
}

// B64 is unpadded base64url, the WebAuthn wire encoding.
var B64 = base64.RawURLEncoding

// DecodeB64 accepts base64url with or without padding (clients differ).
func DecodeB64(s string) ([]byte, error) {
	return B64.DecodeString(strings.TrimRight(s, "="))
}

// Credential is a registered passkey.
type Credential struct {
	ID             []byte
	PublicKey      []byte // COSE_Key bytes
	SignCount      uint32
	AAGUID         []byte
	BackupEligible bool
	BackedUp       bool
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

func (rp *RP) checkClientData(raw []byte, wantType string, challenge []byte) error {
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return ErrMalformed
	}
	if cd.Type != wantType {
		return fmt.Errorf("%w: type %q", ErrMalformed, cd.Type)
	}
	got, err := DecodeB64(cd.Challenge)
	if err != nil || subtle.ConstantTimeCompare(got, challenge) != 1 {
		return ErrChallenge
	}
	if cd.CrossOrigin || !slices.Contains(rp.Origins, cd.Origin) {
		return ErrOrigin
	}
	return nil
}

type authData struct {
	rpIDHash  []byte
	flags     byte
	signCount uint32
	aaguid    []byte
	credID    []byte
	credKey   []byte
}

func parseAuthData(b []byte) (*authData, error) {
	if len(b) < 37 {
		return nil, ErrMalformed
	}
	ad := &authData{rpIDHash: b[:32], flags: b[32], signCount: binary.BigEndian.Uint32(b[33:37])}
	if ad.flags&flagAT == 0 {
		return ad, nil
	}
	rest := b[37:]
	if len(rest) < 18 {
		return nil, ErrMalformed
	}
	ad.aaguid = rest[:16]
	n := int(binary.BigEndian.Uint16(rest[16:18]))
	rest = rest[18:]
	if n == 0 || n > 1023 || len(rest) < n {
		return nil, ErrMalformed
	}
	ad.credID = rest[:n]
	rest = rest[n:]
	_, used, err := decodeCBOR(rest)
	if err != nil {
		return nil, ErrMalformed
	}
	ad.credKey = rest[:used]
	return ad, nil
}

func (rp *RP) checkAuthData(ad *authData) error {
	want := sha256.Sum256([]byte(rp.ID))
	if subtle.ConstantTimeCompare(ad.rpIDHash, want[:]) != 1 {
		return ErrRPID
	}
	if ad.flags&flagUP == 0 || ad.flags&flagUV == 0 {
		return ErrUserVerify
	}
	return nil
}

// ParseES256 decodes a COSE EC2 P-256 key.
func ParseES256(cose []byte) (*ecdsa.PublicKey, error) {
	v, _, err := decodeCBOR(cose)
	if err != nil {
		return nil, ErrMalformed
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, ErrMalformed
	}
	if m[int64(1)] != int64(2) || m[int64(3)] != int64(AlgES256) || m[int64(-1)] != int64(1) {
		return nil, ErrUnsupported
	}
	x, _ := m[int64(-2)].([]byte)
	y, _ := m[int64(-3)].([]byte)
	if len(x) != 32 || len(y) != 32 {
		return nil, ErrMalformed
	}
	pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
	if !pub.Curve.IsOnCurve(pub.X, pub.Y) {
		return nil, ErrMalformed
	}
	return pub, nil
}

// VerifyRegistration checks a navigator.credentials.create() response and returns the new credential.
func (rp *RP) VerifyRegistration(challenge, clientDataJSON, attestationObject, credentialID []byte) (*Credential, error) {
	if err := rp.checkClientData(clientDataJSON, "webauthn.create", challenge); err != nil {
		return nil, err
	}
	v, _, err := decodeCBOR(attestationObject)
	if err != nil {
		return nil, ErrMalformed
	}
	att, ok := v.(map[any]any)
	if !ok {
		return nil, ErrMalformed
	}
	raw, _ := att["authData"].([]byte)
	ad, err := parseAuthData(raw)
	if err != nil {
		return nil, err
	}
	if err := rp.checkAuthData(ad); err != nil {
		return nil, err
	}
	if ad.credID == nil {
		return nil, fmt.Errorf("%w: no attested credential", ErrMalformed)
	}
	if len(credentialID) > 0 && !bytes.Equal(credentialID, ad.credID) {
		return nil, fmt.Errorf("%w: credential id mismatch", ErrMalformed)
	}
	if _, err := ParseES256(ad.credKey); err != nil {
		return nil, err
	}
	return &Credential{
		ID: append([]byte(nil), ad.credID...), PublicKey: append([]byte(nil), ad.credKey...),
		SignCount: ad.signCount, AAGUID: append([]byte(nil), ad.aaguid...),
		BackupEligible: ad.flags&flagBE != 0, BackedUp: ad.flags&flagBS != 0,
	}, nil
}

// VerifyAssertion checks a navigator.credentials.get() response against a stored credential.
// It returns the new sign count to store.
func (rp *RP) VerifyAssertion(challenge []byte, cred *Credential, clientDataJSON, authenticatorData, signature []byte) (uint32, error) {
	if err := rp.checkClientData(clientDataJSON, "webauthn.get", challenge); err != nil {
		return 0, err
	}
	ad, err := parseAuthData(authenticatorData)
	if err != nil {
		return 0, err
	}
	if err := rp.checkAuthData(ad); err != nil {
		return 0, err
	}
	pub, err := ParseES256(cred.PublicKey)
	if err != nil {
		return 0, err
	}
	cdHash := sha256.Sum256(clientDataJSON)
	digest := sha256.Sum256(append(append([]byte(nil), authenticatorData...), cdHash[:]...))
	if !ecdsa.VerifyASN1(pub, digest[:], signature) {
		return 0, ErrSignature
	}
	// Synced passkeys (iCloud Keychain) always report 0; only enforce when counters are in use.
	if (ad.signCount != 0 || cred.SignCount != 0) && ad.signCount <= cred.SignCount {
		return 0, ErrSignCount
	}
	return ad.signCount, nil
}
