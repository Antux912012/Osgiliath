// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("CorrectHorse99!")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !strings.HasPrefix(hash, "$pbkdf2-sha256$") {
		t.Fatalf("unexpected hash prefix: %s", hash)
	}
	ok, err := VerifyPassword("CorrectHorse99!", hash)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword failed: ok=%v err=%v", ok, err)
	}
	bad, err := VerifyPassword("WrongPassword1!", hash)
	if err != nil || bad {
		t.Fatalf("expected false for wrong password, got ok=%v err=%v", bad, err)
	}
}

func TestPasskeyTOTPAndOIDC(t *testing.T) {
	now := time.Now().UTC()
	ch, err := CreatePasskeyChallenge("osgiliath.local", "user-1", time.Minute)
	if err != nil {
		t.Fatalf("CreatePasskeyChallenge failed: %v", err)
	}
	if err := VerifyPasskeyStub(ch, ch.Challenge, now); err != nil {
		t.Fatalf("VerifyPasskeyStub failed: %v", err)
	}
	if err := VerifyPasskeyStub(ch, "bad", now); err == nil {
		t.Fatal("expected mismatch error")
	}

	secret := "JBSWY3DPEHPK3PXP"
	code, err := GenerateTOTP(secret, now)
	if err != nil {
		t.Fatalf("GenerateTOTP failed: %v", err)
	}
	ok, err := VerifyTOTP(secret, code, now.Add(25*time.Second))
	if err != nil || !ok {
		t.Fatalf("VerifyTOTP failed: ok=%v err=%v", ok, err)
	}

	oidc := OIDCConfig{
		IssuerURL:   "https://idp.example.com",
		ClientID:    "osgiliath-web",
		RedirectURL: "https://app.example.com/callback",
	}
	authURL, err := oidc.AuthCodeURL("state-1", "nonce-1")
	if err != nil || !strings.Contains(authURL, "client_id=osgiliath-web") {
		t.Fatalf("AuthCodeURL failed: %q err=%v", authURL, err)
	}
}

func TestRBACCanAccess(t *testing.T) {
	if !CanAccess(RoleAdmin, "compliance", "shred") {
		t.Fatal("admin should access everything")
	}
	if !CanAccess(RoleAuditor, "audit", "verify") {
		t.Fatal("auditor should verify audit chain")
	}
	if CanAccess(RoleAIBot, "cases", "delete") {
		t.Fatal("ai_bot must not delete cases")
	}
	if !CanAccess(RoleAIBot, "cases", "triage") {
		t.Fatal("ai_bot should triage cases")
	}
}
