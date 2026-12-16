// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package core

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"
)

func TestLoadConfigDefaultsAndValidation(t *testing.T) {
	t.Setenv("OSGILIATH_PORT", "")
	t.Setenv("OSGILIATH_MODE", "")
	t.Setenv("OSGILIATH_REGION", "")
	t.Setenv("OSGILIATH_MASTER_KEY", "")
	t.Setenv("OSGILIATH_BLIND_KEY", "")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.Port != "8080" || cfg.Mode != "standard" || cfg.ComplianceRegion != "EU" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if !cfg.EphemeralKeys || len(cfg.MasterKey) != 32 || len(cfg.BlindIndexKey) != 32 {
		t.Fatal("expected ephemeral 32-byte keys")
	}

	validHex := hex.EncodeToString(bytes.Repeat([]byte{0xab}, 32))
	t.Setenv("OSGILIATH_MASTER_KEY", validHex)
	t.Setenv("OSGILIATH_BLIND_KEY", validHex)
	t.Setenv("OSGILIATH_MODE", "clinical")
	t.Setenv("OSGILIATH_REGION", "JP")
	t.Setenv("OSGILIATH_LOCAL_AI_ONLY", "true")

	cfg, err = LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig with explicit env failed: %v", err)
	}
	if cfg.EphemeralKeys || cfg.Mode != "clinical" || cfg.ComplianceRegion != "JP" || !cfg.LocalAIOnly {
		t.Fatalf("unexpected explicit config: %+v", cfg)
	}

	t.Setenv("OSGILIATH_MODE", "invalid")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected error for invalid mode")
	}
}

func TestTenantRLSContext(t *testing.T) {
	ctx := context.Background()
	if _, err := MustTenant(ctx); !errors.Is(err, ErrMissingTenant) {
		t.Fatalf("expected ErrMissingTenant, got %v", err)
	}

	tid := "11111111-2222-3333-4444-555555555555"
	ctx = WithTenant(ctx, tid)
	got, err := MustTenant(ctx)
	if err != nil || got != tid {
		t.Fatalf("unexpected tenant from context: %q, err=%v", got, err)
	}

	sqlStmt, err := RLSSetLocalSQL(tid)
	if err != nil {
		t.Fatalf("RLSSetLocalSQL failed: %v", err)
	}
	if sqlStmt != "SET LOCAL app.tenant_id = '11111111-2222-3333-4444-555555555555'" {
		t.Fatalf("unexpected SQL: %s", sqlStmt)
	}

	if _, err := RLSSetLocalSQL("bad'; DROP TABLE cases;--"); !errors.Is(err, ErrInvalidTenantID) {
		t.Fatalf("expected ErrInvalidTenantID, got %v", err)
	}
}

func TestCryptoShreddingAndBlindIndex(t *testing.T) {
	masterKey := bytes.Repeat([]byte{0x11}, 32)
	vault, err := NewKeyVault(masterKey)
	if err != nil {
		t.Fatalf("NewKeyVault failed: %v", err)
	}

	ctx := context.Background()
	tenantID := "11111111-2222-3333-4444-555555555555"
	subject := "patient-42"
	secret := []byte("sensitive clinical record")

	ct, nonce, err := vault.EncryptRecord(ctx, tenantID, subject, secret)
	if err != nil {
		t.Fatalf("EncryptRecord failed: %v", err)
	}
	if bytes.Equal(ct, secret) {
		t.Fatal("ciphertext must not equal plaintext")
	}

	pt, err := vault.DecryptRecord(ctx, tenantID, subject, ct, nonce)
	if err != nil {
		t.Fatalf("DecryptRecord failed: %v", err)
	}
	if !bytes.Equal(pt, secret) {
		t.Fatalf("plaintext mismatch: got %q", pt)
	}

	if err := vault.ShredSubject(ctx, tenantID, subject); err != nil {
		t.Fatalf("ShredSubject failed: %v", err)
	}
	if !vault.IsShredded(tenantID, subject) {
		t.Fatal("expected subject to be marked shredded")
	}
	if _, err := vault.DecryptRecord(ctx, tenantID, subject, ct, nonce); !errors.Is(err, ErrSubjectShredded) {
		t.Fatalf("expected ErrSubjectShredded after shred, got %v", err)
	}
	if _, _, err := vault.EncryptRecord(ctx, tenantID, subject, secret); !errors.Is(err, ErrSubjectShredded) {
		t.Fatalf("expected ErrSubjectShredded on re-encrypt, got %v", err)
	}

	idx1, err := BlindIndex(masterKey, "  Alice@Example.com ")
	if err != nil {
		t.Fatalf("BlindIndex failed: %v", err)
	}
	idx2, err := BlindIndex(masterKey, "alice@example.com")
	if err != nil {
		t.Fatalf("BlindIndex failed: %v", err)
	}
	if idx1 != idx2 || len(idx1) != 64 {
		t.Fatalf("expected deterministic 64-char hex blind index, got %q vs %q", idx1, idx2)
	}
}

func TestCompliancePacksDSARAndBreachTimer(t *testing.T) {
	packs := ListCompliancePacks()
	if len(packs) != 7 {
		t.Fatalf("expected 7 compliance packs, got %d", len(packs))
	}

	for _, code := range []string{"EU", "US", "CA", "ME", "JP", "AU", "NZ"} {
		p, err := GetCompliancePack(code)
		if err != nil {
			t.Fatalf("GetCompliancePack(%s) failed: %v", code, err)
		}
		if p.BreachNotifyWindow != 72*time.Hour {
			t.Fatalf("expected 72h breach window for %s, got %v", code, p.BreachNotifyWindow)
		}
	}

	detected := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	inc, err := StartBreachTimer("tenant-1", "EU", "Unauthorized export", detected)
	if err != nil {
		t.Fatalf("StartBreachTimer failed: %v", err)
	}
	if inc.RemainingTime(detected.Add(24*time.Hour)) != 48*time.Hour {
		t.Fatal("expected 48h remaining after 24h")
	}
	if inc.IsOverdue(detected.Add(71 * time.Hour)) {
		t.Fatal("should not be overdue at 71h")
	}
	if !inc.IsOverdue(detected.Add(73 * time.Hour)) {
		t.Fatal("should be overdue at 73h")
	}

	dsar, err := BuildDSARExport("tenant-1", "subj-1", "AU", map[string]any{"cases": 2})
	if err != nil {
		t.Fatalf("BuildDSARExport failed: %v", err)
	}
	raw, err := dsar.MarshalJSONBytes()
	if err != nil || len(raw) == 0 {
		t.Fatalf("MarshalJSONBytes failed: %v", err)
	}

	qbr, err := BuildQBRExport("tenant-1", "acct-1", 12, 240000, 20000, 92)
	if err != nil || !bytes.Contains(qbr, []byte(`"account_id":"acct-1"`)) {
		t.Fatalf("BuildQBRExport failed: %s err=%v", qbr, err)
	}

	if exc, sev := EvaluateColdChain(4.5, 2.0, 8.0); exc || sev != "none" {
		t.Fatalf("expected in-range cold chain, got exc=%v sev=%q", exc, sev)
	}
	if exc, sev := EvaluateColdChain(9.0, 2.0, 8.0); !exc || sev != "minor" {
		t.Fatalf("expected minor excursion, got exc=%v sev=%q", exc, sev)
	}
	if exc, sev := EvaluateColdChain(-3.5, 2.0, 8.0); !exc || sev != "critical" {
		t.Fatalf("expected critical excursion, got exc=%v sev=%q", exc, sev)
	}
}
