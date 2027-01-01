package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// NewSessionToken creates an opaque 256-bit bearer credential and its
// SHA-256 digest. Only the digest should be persisted in the database.
func NewSessionToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, HashSessionToken(token), nil
}

// HashSessionToken returns the lowercase hexadecimal digest stored by the
// server instead of the reusable bearer credential.
func HashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CSRFToken derives a session-bound token for browser requests. The session
// cookie remains HttpOnly; the derived value is safe to expose to browser JS.
func CSRFToken(sessionToken string) string {
	mac := hmac.New(sha256.New, []byte(sessionToken))
	_, _ = mac.Write([]byte("music-csrf-v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyCSRF compares a supplied browser CSRF token in constant time.
func VerifyCSRF(sessionToken, supplied string) bool {
	if supplied == "" {
		return false
	}
	expected := CSRFToken(sessionToken)
	return hmac.Equal([]byte(expected), []byte(supplied))
}
