// Package auth implements single-admin password hashing, JWT sessions, and request authentication.
package auth

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"

	"luminavault/backend/internal/domain"
)

// bcryptCost balances brute-force resistance and login latency.
const bcryptCost = 12

// HashPassword returns a bcrypt hash of the plaintext password.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", fmt.Errorf("%w: password is empty", domain.ErrBadRequest)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		if errors.Is(err, bcrypt.ErrPasswordTooLong) {
			return "", fmt.Errorf("%w: password exceeds maximum length of 72 bytes", domain.ErrBadRequest)
		}
		return "", err
	}
	return string(hash), nil
}

// VerifyPassword reports whether the plaintext password matches the bcrypt hash.
func VerifyPassword(hash, password string) bool {
	if hash == "" || password == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// dummyHash is compared against when the user does not exist to equalize timing.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("luminavault-dummy"), bcryptCost)

// BurnPasswordCheck spends the same CPU as a real verification.
func BurnPasswordCheck(password string) {
	_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
}
