// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const defaultPBKDF2Iterations = 100000

// PasswordHasher defines a pluggable password hashing strategy (PBKDF2 or Argon2).
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(password, encoded string) (bool, error)
}

// PBKDF2Hasher hashes passwords with PBKDF2-HMAC-SHA256 using Go stdlib.
type PBKDF2Hasher struct {
	Iterations int
}

// NewPBKDF2Hasher returns a PBKDF2-HMAC-SHA256 hasher with safe iteration defaults.
func NewPBKDF2Hasher(iterations int) *PBKDF2Hasher {
	if iterations <= 0 {
		iterations = defaultPBKDF2Iterations
	}
	return &PBKDF2Hasher{Iterations: iterations}
}

// Hash derives a salted PBKDF2-HMAC-SHA256 password hash string.
func (h *PBKDF2Hasher) Hash(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", err
	}
	dk := pbkdf2SHA256([]byte(password), salt, h.Iterations, 32)
	return fmt.Sprintf("$pbkdf2-sha256$i=%d$%s$%s",
		h.Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

// Verify checks a plaintext password against a stored PBKDF2-HMAC-SHA256 hash.
func (h *PBKDF2Hasher) Verify(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[1] != "pbkdf2-sha256" {
		return false, errors.New("unsupported password hash format")
	}
	iterStr := strings.TrimPrefix(parts[2], "i=")
	iters, err := strconv.Atoi(iterStr)
	if err != nil || iters <= 0 {
		return false, errors.New("invalid iteration count")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	got := pbkdf2SHA256([]byte(password), salt, iters, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// HashPassword hashes a password using the default PBKDF2-HMAC-SHA256 hasher.
func HashPassword(password string) (string, error) {
	return NewPBKDF2Hasher(defaultPBKDF2Iterations).Hash(password)
}

// VerifyPassword verifies a password against an encoded PBKDF2-HMAC-SHA256 hash.
func VerifyPassword(password, encoded string) (bool, error) {
	return NewPBKDF2Hasher(defaultPBKDF2Iterations).Verify(password, encoded)
}

// pbkdf2SHA256 implements RFC 2898 PBKDF2 with HMAC-SHA256.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	const hashLen = 32
	numBlocks := (keyLen + hashLen - 1) / hashLen
	dk := make([]byte, 0, numBlocks*hashLen)
	u := make([]byte, hashLen)
	t := make([]byte, hashLen)
	blockNum := make([]byte, 4)

	for block := 1; block <= numBlocks; block++ {
		blockNum[0] = byte(block >> 24)
		blockNum[1] = byte(block >> 16)
		blockNum[2] = byte(block >> 8)
		blockNum[3] = byte(block)

		mac := hmac.New(sha256.New, password)
		_, _ = mac.Write(salt)
		_, _ = mac.Write(blockNum)
		copy(u, mac.Sum(nil))
		copy(t, u)

		for i := 2; i <= iter; i++ {
			mac.Reset()
			_, _ = mac.Write(u)
			copy(u, mac.Sum(nil))
			for j := 0; j < hashLen; j++ {
				t[j] ^= u[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}
