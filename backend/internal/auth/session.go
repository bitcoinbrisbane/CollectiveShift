// Package auth handles Collective Shift membership verification and the API's own session tokens.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Claims carried in the session token issued to the iOS app.
type Claims struct {
	Sub  string `json:"sub"`  // internal user ID
	Tier string `json:"tier"` // Collective Shift membership tier at issue time
	Iat  int64  `json:"iat"`
	Exp  int64  `json:"exp"`
}

var ErrInvalidToken = errors.New("invalid or expired session token")

// Sessions issues and verifies compact HS256 JWTs (stdlib only).
type Sessions struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

func NewSessions(secret []byte, ttl time.Duration) *Sessions {
	return &Sessions{secret: secret, ttl: ttl, now: time.Now}
}

var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

func (s *Sessions) Issue(userID, tier string) (string, time.Time, error) {
	now := s.now()
	exp := now.Add(s.ttl)
	body, err := json.Marshal(Claims{Sub: userID, Tier: tier, Iat: now.Unix(), Exp: exp.Unix()})
	if err != nil {
		return "", time.Time{}, err
	}
	signing := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(body)
	return signing + "." + s.sign(signing), exp, nil
}

func (s *Sessions) Verify(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != jwtHeader {
		return nil, ErrInvalidToken
	}
	if !hmac.Equal([]byte(s.sign(parts[0]+"."+parts[1])), []byte(parts[2])) {
		return nil, ErrInvalidToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var c Claims
	if err := json.Unmarshal(raw, &c); err != nil || c.Sub == "" {
		return nil, ErrInvalidToken
	}
	if s.now().Unix() >= c.Exp {
		return nil, ErrInvalidToken
	}
	return &c, nil
}

func (s *Sessions) sign(in string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(in))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
