// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

// Package admincp provides an isolated encrypted store, auth, and feature flags for the admin control panel.
package admincp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// EnvAdminKEK names the env var that holds the 32-byte admin AES-256-GCM key.
	EnvAdminKEK = "OSGILIATH_ADMIN_KEK"
	// EnvAdminDBDSN names the env var that holds the admin store file path.
	EnvAdminDBDSN = "OSGILIATH_ADMIN_DB_DSN"

	// Industry and market feature flag keys.
	FlagClinicalFHIR      = "clinical_fhir"
	FlagTravelGDS         = "travel_gds"
	FlagMarketingCampaign = "marketing_campaigns"
	FlagLiveChatChannels  = "live_chat_channels"
	FlagPharmaGDP         = "pharma_gdp"
	FlagSMBSales          = "smb_sales"
	FlagTelephonySIP      = "telephony_sip"
	FlagAIAutonomousOps   = "ai_autonomous_ops"

	pbkdf2Iterations = 100000
	aesKeySize       = 32
	gcmNonceSize     = 12
	maxAdminUsers    = 1024
	maxTenantRecords = 10000
	maxAuditEntries  = 2048
)

var knownFlagList = []string{
	FlagClinicalFHIR,
	FlagTravelGDS,
	FlagMarketingCampaign,
	FlagLiveChatChannels,
	FlagPharmaGDP,
	FlagSMBSales,
	FlagTelephonySIP,
	FlagAIAutonomousOps,
}

// FeatureFlags maps each industry or market flag name to its enabled state.
type FeatureFlags map[string]bool

// KnownFlags returns a copy of all supported feature flag names.
func KnownFlags() []string {
	out := make([]string, len(knownFlagList))
	copy(out, knownFlagList)
	return out
}

// IsKnownFlag reports whether flag is a supported feature flag name.
func IsKnownFlag(flag string) bool {
	for _, f := range knownFlagList {
		if f == flag {
			return true
		}
	}
	return false
}

// AdminUser describes an authenticated control panel administrator.
type AdminUser struct {
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

type storedAdmin struct {
	Email        string    `json:"email"`
	Role         string    `json:"role"`
	PasswordHash string    `json:"password_hash"`
	CreatedAt    time.Time `json:"created_at"`
}

// AdminClaims holds verified session token claims for an administrator.
type AdminClaims struct {
	Email     string `json:"email"`
	Role      string `json:"role"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	Nonce     string `json:"nonce"`
}

// FlagAuditEntry records a feature flag change by an administrator.
type FlagAuditEntry struct {
	TenantID   string    `json:"tenant_id"`
	Flag       string    `json:"flag"`
	Enabled    bool      `json:"enabled"`
	AdminEmail string    `json:"admin_email"`
	ChangedAt  time.Time `json:"changed_at"`
}

type adminSnapshot struct {
	Admins map[string]storedAdmin  `json:"admins"`
	Flags  map[string]FeatureFlags `json:"flags"`
	Audit  []FlagAuditEntry        `json:"audit"`
}

// AdminStore manages the dedicated encrypted admin control panel database.
type AdminStore struct {
	mu       sync.RWMutex
	dsn      string
	kek      []byte
	tokenKey []byte
	admins   map[string]storedAdmin
	flags    map[string]FeatureFlags
	audit    []FlagAuditEntry
}

// NewAdminStoreFromEnv opens an AdminStore using OSGILIATH_ADMIN_DB_DSN and OSGILIATH_ADMIN_KEK.
func NewAdminStoreFromEnv() (*AdminStore, error) {
	dsn := strings.TrimSpace(os.Getenv(EnvAdminDBDSN))
	if dsn == "" {
		return nil, errors.New("OSGILIATH_ADMIN_DB_DSN is required")
	}
	rawKEK := strings.TrimSpace(os.Getenv(EnvAdminKEK))
	if rawKEK == "" {
		return nil, errors.New("OSGILIATH_ADMIN_KEK is required")
	}
	kek, err := parseKEK(rawKEK)
	if err != nil {
		return nil, err
	}
	return NewAdminStore(dsn, kek)
}

// NewAdminStore opens or initializes an encrypted AdminStore at dsn with a 32-byte key.
func NewAdminStore(dsn string, kek []byte) (*AdminStore, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("admin database path is required")
	}
	if len(kek) != aesKeySize {
		return nil, errors.New("admin encryption key must be 32 bytes")
	}
	kekCopy := make([]byte, aesKeySize)
	copy(kekCopy, kek)

	// Derive a separate HMAC key for session tokens so KEK is not reused directly.
	mac := hmac.New(sha256.New, kekCopy)
	mac.Write([]byte("osgiliath-admin-session-key"))
	tokenKey := mac.Sum(nil)

	s := &AdminStore{
		dsn:      dsn,
		kek:      kekCopy,
		tokenKey: tokenKey,
		admins:   make(map[string]storedAdmin),
		flags:    make(map[string]FeatureFlags),
		audit:    make([]FlagAuditEntry, 0, 64),
	}

	if _, err := os.Stat(dsn); err == nil {
		if err := s.load(); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read admin database: %w", err)
	}
	return s, nil
}

// CreateAdmin registers a new administrator with a PBKDF2-HMAC-SHA256 password hash.
func (s *AdminStore) CreateAdmin(email, password, role string) error {
	email = normalizeEmail(email)
	if email == "" {
		return errors.New("admin email is required")
	}
	if len(password) < 8 {
		return errors.New("password must have at least 8 characters")
	}
	if strings.TrimSpace(role) == "" {
		role = "admin"
	}

	hash, err := hashPasswordPBKDF2(password)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.admins[email]; exists {
		return errors.New("admin account already exists")
	}
	if len(s.admins) >= maxAdminUsers {
		return errors.New("admin account limit reached")
	}

	s.admins[email] = storedAdmin{
		Email:        email,
		Role:         strings.TrimSpace(role),
		PasswordHash: hash,
		CreatedAt:    time.Now().UTC(),
	}
	return s.persistLocked()
}

// Authenticate verifies admin credentials and returns the matching AdminUser.
func (s *AdminStore) Authenticate(email, password string) (*AdminUser, error) {
	email = normalizeEmail(email)
	if email == "" || password == "" {
		return nil, errors.New("invalid admin credentials")
	}

	s.mu.RLock()
	rec, ok := s.admins[email]
	s.mu.RUnlock()
	if !ok {
		return nil, errors.New("invalid admin credentials")
	}

	valid, err := verifyPasswordPBKDF2(password, rec.PasswordHash)
	if err != nil || !valid {
		return nil, errors.New("invalid admin credentials")
	}

	return &AdminUser{
		Email:     rec.Email,
		Role:      rec.Role,
		CreatedAt: rec.CreatedAt,
	}, nil
}

// IssueToken creates a signed HMAC-SHA256 session token for an existing admin.
func (s *AdminStore) IssueToken(email string, ttl time.Duration) (string, error) {
	email = normalizeEmail(email)
	if ttl <= 0 {
		return "", errors.New("token ttl must be positive")
	}

	s.mu.RLock()
	rec, ok := s.admins[email]
	s.mu.RUnlock()
	if !ok {
		return "", errors.New("admin account not found")
	}

	nonceBytes := make([]byte, 12)
	if _, err := io.ReadFull(rand.Reader, nonceBytes); err != nil {
		return "", err
	}

	now := time.Now().UTC()
	claims := AdminClaims{
		Email:     rec.Email,
		Role:      rec.Role,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(ttl).Unix(),
		Nonce:     base64.RawURLEncoding.EncodeToString(nonceBytes),
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}

	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	sig := s.signTokenPayload(encodedPayload)
	return encodedPayload + "." + sig, nil
}

// VerifyToken validates an HMAC-SHA256 admin session token and returns its claims.
func (s *AdminStore) VerifyToken(token string) (*AdminClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, errors.New("invalid admin token")
	}

	expectedSig := s.signTokenPayload(parts[0])
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return nil, errors.New("invalid admin token signature")
	}

	rawPayload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid admin token payload")
	}

	var claims AdminClaims
	if err := json.Unmarshal(rawPayload, &claims); err != nil {
		return nil, errors.New("invalid admin token claims")
	}
	if time.Now().UTC().Unix() > claims.ExpiresAt {
		return nil, errors.New("admin token expired")
	}
	return &claims, nil
}

// GetFlags returns all feature flags for tenantID with false defaults for unset flags.
func (s *AdminStore) GetFlags(tenantID string) (FeatureFlags, error) {
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return nil, errors.New("tenant id is required")
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(FeatureFlags, len(knownFlagList))
	for _, f := range knownFlagList {
		out[f] = false
	}
	if existing, ok := s.flags[tenantID]; ok {
		for k, v := range existing {
			out[k] = v
		}
	}
	return out, nil
}

// SetFlag updates a feature flag for tenantID, records an audit entry, and persists atomically.
func (s *AdminStore) SetFlag(tenantID, flag string, enabled bool, adminEmail string) error {
	tenantID = strings.TrimSpace(tenantID)
	adminEmail = normalizeEmail(adminEmail)
	if tenantID == "" {
		return errors.New("tenant id is required")
	}
	if !IsKnownFlag(flag) {
		return errors.New("unknown feature flag")
	}
	if adminEmail == "" {
		return errors.New("admin email is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tenantFlags, ok := s.flags[tenantID]
	if !ok {
		if len(s.flags) >= maxTenantRecords {
			return errors.New("tenant flag limit reached")
		}
		tenantFlags = make(FeatureFlags, len(knownFlagList))
		s.flags[tenantID] = tenantFlags
	}
	tenantFlags[flag] = enabled

	entry := FlagAuditEntry{
		TenantID:   tenantID,
		Flag:       flag,
		Enabled:    enabled,
		AdminEmail: adminEmail,
		ChangedAt:  time.Now().UTC(),
	}
	if len(s.audit) >= maxAuditEntries {
		copy(s.audit, s.audit[1:])
		s.audit[len(s.audit)-1] = entry
	} else {
		s.audit = append(s.audit, entry)
	}

	return s.persistLocked()
}

// AuditLog returns a bounded copy of recorded feature flag changes.
func (s *AdminStore) AuditLog() []FlagAuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]FlagAuditEntry, len(s.audit))
	copy(out, s.audit)
	return out
}

func (s *AdminStore) signTokenPayload(encodedPayload string) string {
	mac := hmac.New(sha256.New, s.tokenKey)
	mac.Write([]byte(encodedPayload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *AdminStore) persistLocked() error {
	snap := adminSnapshot{
		Admins: s.admins,
		Flags:  s.flags,
		Audit:  s.audit,
	}
	plaintext, err := json.Marshal(snap)
	if err != nil {
		return err
	}

	block, err := aes.NewCipher(s.kek)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}

	nonce := make([]byte, gcmNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, nil)

	dir := filepath.Dir(s.dsn)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".admincp-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(sealed); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmpPath, s.dsn); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *AdminStore) load() error {
	raw, err := os.ReadFile(s.dsn)
	if err != nil {
		return err
	}
	if len(raw) < gcmNonceSize {
		return errors.New("admin database file is corrupt")
	}

	block, err := aes.NewCipher(s.kek)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}

	plaintext, err := gcm.Open(nil, raw[:gcmNonceSize], raw[gcmNonceSize:], nil)
	if err != nil {
		return errors.New("admin database decryption failed")
	}

	var snap adminSnapshot
	if err := json.Unmarshal(plaintext, &snap); err != nil {
		return errors.New("admin database decode failed")
	}

	if snap.Admins != nil {
		s.admins = snap.Admins
	}
	if snap.Flags != nil {
		s.flags = snap.Flags
	}
	if snap.Audit != nil {
		if len(snap.Audit) > maxAuditEntries {
			snap.Audit = snap.Audit[len(snap.Audit)-maxAuditEntries:]
		}
		s.audit = snap.Audit
	}
	return nil
}

func parseKEK(raw string) ([]byte, error) {
	if len(raw) == aesKeySize {
		return []byte(raw), nil
	}
	if b, err := hex.DecodeString(raw); err == nil && len(b) == aesKeySize {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == aesKeySize {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(raw); err == nil && len(b) == aesKeySize {
		return b, nil
	}
	return nil, errors.New("OSGILIATH_ADMIN_KEK must decode to 32 bytes")
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func hashPasswordPBKDF2(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", err
	}
	dk := pbkdf2HMACSHA256([]byte(password), salt, pbkdf2Iterations, 32)
	return fmt.Sprintf("$pbkdf2-sha256$i=%d$%s$%s",
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

func verifyPasswordPBKDF2(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[1] != "pbkdf2-sha256" {
		return false, errors.New("invalid password hash format")
	}
	var iter int
	if _, err := fmt.Sscanf(parts[2], "i=%d", &iter); err != nil || iter <= 0 {
		return false, errors.New("invalid password hash parameters")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false, err
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	actual := pbkdf2HMACSHA256([]byte(password), salt, iter, len(expected))
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}

// pbkdf2HMACSHA256 derives a key using RFC 2898 PBKDF2 with HMAC-SHA256.
func pbkdf2HMACSHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen
	var dk []byte
	u := make([]byte, hashLen)
	t := make([]byte, hashLen)
	var blockIdx [4]byte

	for block := 1; block <= numBlocks; block++ {
		blockIdx[0] = byte(block >> 24)
		blockIdx[1] = byte(block >> 16)
		blockIdx[2] = byte(block >> 8)
		blockIdx[3] = byte(block)

		prf.Reset()
		prf.Write(salt)
		prf.Write(blockIdx[:])
		sum := prf.Sum(u[:0])
		copy(t, sum)

		for i := 2; i <= iter; i++ {
			prf.Reset()
			prf.Write(u)
			sum = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= sum[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}
