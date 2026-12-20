// Package auth holds transport-agnostic authentication primitives: session
// tokens, the login throttle and shared constants.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// CookieName is the web session cookie name.
const CookieName = "mma_session"

// NewSessionToken returns a 64-hex random session token.
func NewSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// HashToken returns the sha256 hex digest stored in session_token.
func HashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}
