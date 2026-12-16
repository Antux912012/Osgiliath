// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package core

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
)

var (
	// ErrSubjectShredded indicates the subject key was destroyed.
	ErrSubjectShredded = errors.New("subject key is shredded")
	// ErrKeyNotFound indicates no key exists for the subject.
	ErrKeyNotFound = errors.New("subject key not found")
	// ErrInvalidKeySize indicates a key is not 32 bytes.
	ErrInvalidKeySize = errors.New("key must be 32 bytes")
)

type subjectKeyEntry struct {
	wrappedDEK []byte
	shreddedAt *time.Time
}

// KeyVault manages per-subject DEKs wrapped by a 32-byte master KEK.
type KeyVault struct {
	mu      sync.RWMutex
	kek     []byte
	keys    map[string]subjectKeyEntry
	maxKeys int
}

// NewKeyVault initializes a KeyVault with a 32-byte KEK.
func NewKeyVault(masterKey []byte) (*KeyVault, error) {
	if len(masterKey) != 32 {
		return nil, ErrInvalidKeySize
	}
	kek := make([]byte, 32)
	copy(kek, masterKey)
	return &KeyVault{
		kek:     kek,
		keys:    make(map[string]subjectKeyEntry),
		maxKeys: 100000, // Bounded for <= 8 GB RAM systems.
	}, nil
}

func subjectMapKey(tenantID, subjectRef string) string {
	return tenantID + "\x00" + subjectRef
}

// EncryptRecord encrypts plaintext using the subject's AES-256-GCM DEK.
func (v *KeyVault) EncryptRecord(_ context.Context, tenantID, subjectRef string, plaintext []byte) (ciphertext, nonce []byte, err error) {
	if tenantID == "" || subjectRef == "" {
		return nil, nil, errors.New("tenant and subject are required")
	}
	dek, err := v.getOrCreateDEK(tenantID, subjectRef)
	if err != nil {
		return nil, nil, err
	}
	defer clear(dek)

	return sealAESGCM(dek, plaintext)
}

// DecryptRecord decrypts ciphertext using the subject's AES-256-GCM DEK.
func (v *KeyVault) DecryptRecord(_ context.Context, tenantID, subjectRef string, ciphertext, nonce []byte) ([]byte, error) {
	if tenantID == "" || subjectRef == "" {
		return nil, errors.New("tenant and subject are required")
	}
	dek, err := v.getDEK(tenantID, subjectRef)
	if err != nil {
		return nil, err
	}
	defer clear(dek)

	return openAESGCM(dek, ciphertext, nonce)
}

// ShredSubject permanently destroys the wrapped DEK for a subject.
func (v *KeyVault) ShredSubject(_ context.Context, tenantID, subjectRef string) error {
	if tenantID == "" || subjectRef == "" {
		return errors.New("tenant and subject are required")
	}
	k := subjectMapKey(tenantID, subjectRef)

	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.keys[k]
	if ok && entry.wrappedDEK != nil {
		clear(entry.wrappedDEK)
	}
	now := time.Now().UTC()
	v.keys[k] = subjectKeyEntry{
		wrappedDEK: nil,
		shreddedAt: &now,
	}
	return nil
}

// IsShredded reports whether a subject has been crypto-shredded.
func (v *KeyVault) IsShredded(tenantID, subjectRef string) bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	entry, ok := v.keys[subjectMapKey(tenantID, subjectRef)]
	return ok && entry.shreddedAt != nil
}

func (v *KeyVault) getOrCreateDEK(tenantID, subjectRef string) ([]byte, error) {
	k := subjectMapKey(tenantID, subjectRef)

	v.mu.RLock()
	entry, ok := v.keys[k]
	v.mu.RUnlock()
	if ok {
		if entry.shreddedAt != nil {
			return nil, ErrSubjectShredded
		}
		return unwrapDEK(v.kek, entry.wrappedDEK)
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if entry, ok = v.keys[k]; ok {
		if entry.shreddedAt != nil {
			return nil, ErrSubjectShredded
		}
		return unwrapDEK(v.kek, entry.wrappedDEK)
	}
	if len(v.keys) >= v.maxKeys {
		return nil, errors.New("key vault reached capacity limit")
	}

	dek := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return nil, err
	}
	wrapped, err := wrapDEK(v.kek, dek)
	if err != nil {
		clear(dek)
		return nil, err
	}
	v.keys[k] = subjectKeyEntry{wrappedDEK: wrapped}
	return dek, nil
}

func (v *KeyVault) getDEK(tenantID, subjectRef string) ([]byte, error) {
	k := subjectMapKey(tenantID, subjectRef)

	v.mu.RLock()
	entry, ok := v.keys[k]
	v.mu.RUnlock()
	if !ok {
		return nil, ErrKeyNotFound
	}
	if entry.shreddedAt != nil || len(entry.wrappedDEK) == 0 {
		return nil, ErrSubjectShredded
	}
	return unwrapDEK(v.kek, entry.wrappedDEK)
}

// wrapDEK stores nonce || ciphertext in a single slice.
func wrapDEK(kek, dek []byte) ([]byte, error) {
	ct, nonce, err := sealAESGCM(kek, dek)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(nonce)+len(ct))
	copy(out, nonce)
	copy(out[len(nonce):], ct)
	return out, nil
}

func unwrapDEK(kek, wrapped []byte) ([]byte, error) {
	if len(wrapped) < 12 {
		return nil, errors.New("wrapped DEK is malformed")
	}
	nonce := wrapped[:12]
	ct := wrapped[12:]
	return openAESGCM(kek, ct, nonce)
}

func sealAESGCM(key, plaintext []byte) (ciphertext, nonce []byte, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, err
	}
	ciphertext = gcm.Seal(nil, nonce, plaintext, nil)
	return ciphertext, nonce, nil
}

func openAESGCM(key, ciphertext, nonce []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, errors.New("invalid nonce size")
	}
	return gcm.Open(nil, nonce, ciphertext, nil)
}

// BlindIndex computes a deterministic HMAC-SHA256 hex digest for searchable PII.
func BlindIndex(key []byte, value string) (string, error) {
	if len(key) < 16 {
		return "", errors.New("blind index key must be at least 16 bytes")
	}
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "" {
		return "", errors.New("blind index value cannot be empty")
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(normalized))
	return hex.EncodeToString(mac.Sum(nil)), nil
}
