// Package webauthntest is a software passkey authenticator for tests.
package webauthntest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"sort"
)

const (
	FlagUP = 0x01
	FlagUV = 0x04
	FlagBE = 0x08
	FlagBS = 0x10
	FlagAT = 0x40
)

type Authenticator struct {
	RPID      string
	Origin    string
	Key       *ecdsa.PrivateKey
	CredID    []byte
	UserID    []byte
	SignCount uint32 // 0 = behave like a synced passkey (never increments)
	Counting  bool
}

func New(rpID, origin string) *Authenticator {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 16)
	rand.Read(id)
	return &Authenticator{RPID: rpID, Origin: origin, Key: k, CredID: id}
}

func (a *Authenticator) ClientData(typ string, challenge []byte) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": base64.RawURLEncoding.EncodeToString(challenge), "origin": a.Origin})
	return b
}

func (a *Authenticator) COSEKey() []byte {
	x, y := a.Key.PublicKey.X.FillBytes(make([]byte, 32)), a.Key.PublicKey.Y.FillBytes(make([]byte, 32))
	return Encode(map[int64]any{1: int64(2), 3: int64(-7), -1: int64(1), -2: x, -3: y})
}

func (a *Authenticator) authData(flags byte, attested bool) []byte {
	h := sha256.Sum256([]byte(a.RPID))
	out := append([]byte{}, h[:]...)
	out = append(out, flags)
	if a.Counting {
		a.SignCount++
	}
	out = binary.BigEndian.AppendUint32(out, a.SignCount)
	if attested {
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.CredID)))
		out = append(out, a.CredID...)
		out = append(out, a.COSEKey()...)
	}
	return out
}

// Register returns (clientDataJSON, attestationObject) for a create() call.
func (a *Authenticator) Register(challenge []byte, flags byte) ([]byte, []byte) {
	cd := a.ClientData("webauthn.create", challenge)
	ad := a.authData(flags|FlagAT, true)
	att := Encode(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": ad})
	return cd, att
}

// Assert returns (clientDataJSON, authenticatorData, signature) for a get() call.
func (a *Authenticator) Assert(challenge []byte, flags byte) ([]byte, []byte, []byte) {
	cd := a.ClientData("webauthn.get", challenge)
	ad := a.authData(flags, false)
	cdh := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), cdh[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, a.Key, digest[:])
	return cd, ad, sig
}

// Encode is a tiny CBOR encoder for test fixtures (ints, []byte, string, maps).
func Encode(v any) []byte {
	head := func(major byte, n uint64) []byte {
		switch {
		case n < 24:
			return []byte{major<<5 | byte(n)}
		case n < 256:
			return []byte{major<<5 | 24, byte(n)}
		case n < 65536:
			return binary.BigEndian.AppendUint16([]byte{major<<5 | 25}, uint16(n))
		default:
			return binary.BigEndian.AppendUint32([]byte{major<<5 | 26}, uint32(n))
		}
	}
	switch t := v.(type) {
	case int64:
		if t >= 0 {
			return head(0, uint64(t))
		}
		return head(1, uint64(-1-t))
	case []byte:
		return append(head(2, uint64(len(t))), t...)
	case string:
		return append(head(3, uint64(len(t))), t...)
	case map[int64]any:
		keys := make([]int64, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		out := head(5, uint64(len(t)))
		for _, k := range keys {
			out = append(out, Encode(k)...)
			out = append(out, Encode(t[k])...)
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := head(5, uint64(len(t)))
		for _, k := range keys {
			out = append(out, Encode(k)...)
			out = append(out, Encode(t[k])...)
		}
		return out
	}
	panic("webauthntest: unsupported type")
}
