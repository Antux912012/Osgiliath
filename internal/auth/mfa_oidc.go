// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
)

// PasskeyChallenge holds a WebAuthn registration or assertion challenge.
type PasskeyChallenge struct {
	Challenge string
	RPID      string
	UserID    string
	ExpiresAt time.Time
}

// CreatePasskeyChallenge generates a WebAuthn passkey challenge stub.
func CreatePasskeyChallenge(rpID, userID string, ttl time.Duration) (*PasskeyChallenge, error) {
	if strings.TrimSpace(rpID) == "" || strings.TrimSpace(userID) == "" {
		return nil, errors.New("rpID and userID are required")
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	raw := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return nil, err
	}
	return &PasskeyChallenge{
		Challenge: base64.RawURLEncoding.EncodeToString(raw),
		RPID:      rpID,
		UserID:    userID,
		ExpiresAt: time.Now().UTC().Add(ttl),
	}, nil
}

// VerifyPasskeyStub validates the challenge token and expiration for a WebAuthn assertion.
func VerifyPasskeyStub(c *PasskeyChallenge, clientChallenge string, now time.Time) error {
	if c == nil {
		return errors.New("passkey challenge is nil")
	}
	if now.UTC().After(c.ExpiresAt) {
		return errors.New("passkey challenge expired")
	}
	if subtle.ConstantTimeCompare([]byte(c.Challenge), []byte(clientChallenge)) != 1 {
		return errors.New("passkey challenge mismatch")
	}
	return nil
}

// GenerateTOTP computes a 6-digit RFC 6238 TOTP code for a base32 secret.
func GenerateTOTP(secretBase32 string, at time.Time) (string, error) {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secretBase32), " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(clean)
	if err != nil {
		return "", errors.New("invalid base32 TOTP secret")
	}
	counter := uint64(at.UTC().Unix() / 30)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)

	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	codeInt := (int(sum[offset]&0x7f) << 24) |
		(int(sum[offset+1]&0xff) << 16) |
		(int(sum[offset+2]&0xff) << 8) |
		int(sum[offset+3]&0xff)
	return fmt.Sprintf("%06d", codeInt%1000000), nil
}

// VerifyTOTP checks a 6-digit TOTP code with +/- 30s clock skew tolerance.
func VerifyTOTP(secretBase32, code string, now time.Time) (bool, error) {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false, nil
	}
	for _, skew := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		expected, err := GenerateTOTP(secretBase32, now.Add(skew))
		if err != nil {
			return false, err
		}
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return true, nil
		}
	}
	return false, nil
}

// OIDCConfig holds OpenID Connect provider settings.
type OIDCConfig struct {
	IssuerURL    string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
}

// Validate checks required OIDC fields.
func (o OIDCConfig) Validate() error {
	if strings.TrimSpace(o.IssuerURL) == "" || strings.TrimSpace(o.ClientID) == "" || strings.TrimSpace(o.RedirectURL) == "" {
		return errors.New("issuer URL, client ID, and redirect URL are required")
	}
	u, err := url.Parse(o.IssuerURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("issuer URL must be a valid HTTP(S) URL")
	}
	return nil
}

// AuthCodeURL builds an OIDC authorization redirect URL.
func (o OIDCConfig) AuthCodeURL(state, nonce string) (string, error) {
	if err := o.Validate(); err != nil {
		return "", err
	}
	scopes := o.Scopes
	if len(scopes) == 0 {
		scopes = []string{"openid", "profile", "email"}
	}
	base := strings.TrimRight(o.IssuerURL, "/") + "/authorize"
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", o.ClientID)
	q.Set("redirect_uri", o.RedirectURL)
	q.Set("scope", strings.Join(scopes, " "))
	if state != "" {
		q.Set("state", state)
	}
	if nonce != "" {
		q.Set("nonce", nonce)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
