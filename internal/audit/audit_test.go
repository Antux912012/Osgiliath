// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package audit

import (
	"context"
	"testing"
)

func TestLedgerAppendAndVerifyChain(t *testing.T) {
	ctx := context.Background()
	ledger := NewLedger()

	if _, err := ledger.Append(ctx, "t1", "u1", ActorType("UNKNOWN"), "read", "case", "c1"); err == nil {
		t.Fatal("expected error for invalid actor_type")
	}

	e1, err := ledger.Append(ctx, "t1", "user-1", ActorHuman, "case.create", "case", "c-100")
	if err != nil {
		t.Fatalf("Append HUMAN failed: %v", err)
	}
	if e1.PrevHash != GenesisHash || e1.Seq != 1 {
		t.Fatalf("unexpected genesis entry: %+v", e1)
	}

	e2, err := ledger.Append(ctx, "t1", "bot-1", ActorAIBot, "case.triage", "case", "c-100")
	if err != nil {
		t.Fatalf("Append AI_BOT failed: %v", err)
	}
	if e2.PrevHash != e1.EntryHash || e2.Seq != 2 {
		t.Fatalf("unexpected chained entry: %+v", e2)
	}

	if _, err := ledger.Append(ctx, "t1", "agent-2", ActorCoPilot, "case.reply", "case", "c-100"); err != nil {
		t.Fatalf("Append CO_PILOT failed: %v", err)
	}

	if err := ledger.Verify(); err != nil {
		t.Fatalf("Verify failed on valid chain: %v", err)
	}

	// Tamper with an entry and confirm VerifyChain catches it.
	entries := ledger.Entries()
	entries[1].Action = "case.delete"
	if err := VerifyChain(entries); err == nil {
		t.Fatal("expected VerifyChain to detect tampered action")
	}
}
