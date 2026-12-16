// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package admincp

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testKEK(t *testing.T) []byte {
	t.Helper()
	kek := make([]byte, 32)
	if _, err := rand.Read(kek); err != nil {
		t.Fatalf("generate kek: %v", err)
	}
	return kek
}

func TestAdminStoreAuthAndTokens(t *testing.T) {
	dir := t.TempDir()
	dsn := filepath.Join(dir, "admin.enc")
	kek := testKEK(t)

	store, err := NewAdminStore(dsn, kek)
	if err != nil {
		t.Fatalf("NewAdminStore failed: %v", err)
	}

	if err := store.CreateAdmin("Ops@Osgiliath.IO", "StrongPass!123", "superadmin"); err != nil {
		t.Fatalf("CreateAdmin failed: %v", err)
	}

	if err := store.CreateAdmin("weak@osgiliath.io", "short", "admin"); err == nil {
		t.Fatal("expected error for short password")
	}

	user, err := store.Authenticate("ops@osgiliath.io", "StrongPass!123")
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if user.Email != "ops@osgiliath.io" || user.Role != "superadmin" {
		t.Fatalf("unexpected user: %+v", user)
	}

	if _, err := store.Authenticate("ops@osgiliath.io", "WrongPass!123"); err == nil {
		t.Fatal("expected error for wrong password")
	}

	tok, err := store.IssueToken("ops@osgiliath.io", time.Minute)
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}

	claims, err := store.VerifyToken(tok)
	if err != nil {
		t.Fatalf("VerifyToken failed: %v", err)
	}
	if claims.Email != "ops@osgiliath.io" || claims.Role != "superadmin" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	tampered := tok[:len(tok)-1] + "X"
	if _, err := store.VerifyToken(tampered); err == nil {
		t.Fatal("expected error for tampered token")
	}
}

func TestAdminStoreEncryptionAndPersistence(t *testing.T) {
	dir := t.TempDir()
	dsn := filepath.Join(dir, "admin.enc")
	kek := testKEK(t)

	store, err := NewAdminStore(dsn, kek)
	if err != nil {
		t.Fatalf("NewAdminStore failed: %v", err)
	}
	if err := store.CreateAdmin("admin@osgiliath.io", "StrongPass!123", "admin"); err != nil {
		t.Fatalf("CreateAdmin failed: %v", err)
	}
	if err := store.SetFlag("tenant-1", FlagClinicalFHIR, true, "admin@osgiliath.io"); err != nil {
		t.Fatalf("SetFlag failed: %v", err)
	}

	// Ensure on-disk bytes are encrypted and do not contain plaintext markers.
	raw, err := os.ReadFile(dsn)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if strings.Contains(string(raw), "admin@osgiliath.io") || strings.Contains(string(raw), "clinical_fhir") {
		t.Fatal("admin store file must not contain plaintext data")
	}

	// Wrong key must fail decryption.
	wrongKEK := testKEK(t)
	if _, err := NewAdminStore(dsn, wrongKEK); err == nil {
		t.Fatal("expected decryption failure with wrong key")
	}

	// Reopen with correct key and verify persisted state.
	reopened, err := NewAdminStore(dsn, kek)
	if err != nil {
		t.Fatalf("reopen NewAdminStore failed: %v", err)
	}
	if _, err := reopened.Authenticate("admin@osgiliath.io", "StrongPass!123"); err != nil {
		t.Fatalf("reopened Authenticate failed: %v", err)
	}
	flags, err := reopened.GetFlags("tenant-1")
	if err != nil {
		t.Fatalf("reopened GetFlags failed: %v", err)
	}
	if !flags[FlagClinicalFHIR] {
		t.Fatal("expected clinical_fhir flag to remain enabled")
	}
}

func TestFeatureFlagsAndEnvInit(t *testing.T) {
	dir := t.TempDir()
	dsn := filepath.Join(dir, "env_admin.enc")
	kek := testKEK(t)

	t.Setenv(EnvAdminDBDSN, dsn)
	t.Setenv(EnvAdminKEK, hex.EncodeToString(kek))

	store, err := NewAdminStoreFromEnv()
	if err != nil {
		t.Fatalf("NewAdminStoreFromEnv failed: %v", err)
	}

	flags, err := store.GetFlags("tenant-99")
	if err != nil {
		t.Fatalf("GetFlags failed: %v", err)
	}
	if len(flags) != 8 {
		t.Fatalf("expected 8 known flags, got %d", len(flags))
	}
	for _, f := range KnownFlags() {
		if flags[f] {
			t.Fatalf("expected flag %s to default to false", f)
		}
	}

	if err := store.SetFlag("tenant-99", "invalid_flag", true, "admin@osgiliath.io"); err == nil {
		t.Fatal("expected error for unknown feature flag")
	}

	for _, f := range KnownFlags() {
		if err := store.SetFlag("tenant-99", f, true, "admin@osgiliath.io"); err != nil {
			t.Fatalf("SetFlag(%s) failed: %v", f, err)
		}
	}

	updated, err := store.GetFlags("tenant-99")
	if err != nil {
		t.Fatalf("GetFlags after update failed: %v", err)
	}
	for _, f := range KnownFlags() {
		if !updated[f] {
			t.Fatalf("expected flag %s to be true", f)
		}
	}

	if len(store.AuditLog()) != len(KnownFlags()) {
		t.Fatalf("expected %d audit entries, got %d", len(KnownFlags()), len(store.AuditLog()))
	}
}
