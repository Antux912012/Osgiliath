// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ActorType identifies who performed an audited action.
type ActorType string

const (
	ActorHuman   ActorType = "HUMAN"
	ActorAIBot   ActorType = "AI_BOT"
	ActorCoPilot ActorType = "CO_PILOT"
)

// GenesisHash seeds the first entry in an audit ledger.
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Entry represents one immutable record in the hash-chained ledger.
type Entry struct {
	Seq          int64
	TenantID     string
	ActorID      string
	ActorType    ActorType
	Action       string
	ResourceType string
	ResourceID   string
	PrevHash     string
	EntryHash    string
	CreatedAt    time.Time
}

// Ledger is an append-only SHA-256 hash-chained audit log.
type Ledger struct {
	mu      sync.RWMutex
	entries []Entry
}

// NewLedger initializes an empty append-only audit ledger.
func NewLedger() *Ledger {
	return &Ledger{
		entries: make([]Entry, 0, 128),
	}
}

// Append validates the actor type, computes the chained SHA-256 hash, and appends the entry.
func (l *Ledger) Append(_ context.Context, tenantID, actorID string, actorType ActorType, action, resourceType, resourceID string) (Entry, error) {
	if !isValidActorType(actorType) {
		return Entry{}, errors.New("actor_type must be HUMAN, AI_BOT, or CO_PILOT")
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(actorID) == "" || strings.TrimSpace(action) == "" {
		return Entry{}, errors.New("tenantID, actorID, and action are required")
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	seq := int64(len(l.entries) + 1)
	prevHash := GenesisHash
	if len(l.entries) > 0 {
		prevHash = l.entries[len(l.entries)-1].EntryHash
	}

	now := time.Now().UTC()
	entry := Entry{
		Seq:          seq,
		TenantID:     tenantID,
		ActorID:      actorID,
		ActorType:    actorType,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		PrevHash:     prevHash,
		CreatedAt:    now,
	}
	entry.EntryHash = computeEntryHash(entry)
	l.entries = append(l.entries, entry)
	return entry, nil
}

// Entries returns a copy of all ledger entries.
func (l *Ledger) Entries() []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Entry, len(l.entries))
	copy(out, l.entries)
	return out
}

// Verify checks the integrity of the ledger's hash chain.
func (l *Ledger) Verify() error {
	return VerifyChain(l.Entries())
}

// VerifyChain validates sequential order, prev_hash links, and SHA-256 digests.
func VerifyChain(entries []Entry) error {
	expectedPrev := GenesisHash
	for i, e := range entries {
		if e.Seq != int64(i+1) {
			return fmt.Errorf("sequence gap at index %d: got %d", i, e.Seq)
		}
		if !isValidActorType(e.ActorType) {
			return fmt.Errorf("invalid actor_type at seq %d", e.Seq)
		}
		if e.PrevHash != expectedPrev {
			return fmt.Errorf("broken prev_hash link at seq %d", e.Seq)
		}
		wantHash := computeEntryHash(e)
		if e.EntryHash != wantHash {
			return fmt.Errorf("hash mismatch at seq %d", e.Seq)
		}
		expectedPrev = e.EntryHash
	}
	return nil
}

func computeEntryHash(e Entry) string {
	payload := fmt.Sprintf("%d|%s|%s|%s|%s|%s|%s|%s|%d",
		e.Seq,
		e.TenantID,
		e.ActorID,
		e.ActorType,
		e.Action,
		e.ResourceType,
		e.ResourceID,
		e.PrevHash,
		e.CreatedAt.UTC().UnixNano(),
	)
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func isValidActorType(t ActorType) bool {
	return t == ActorHuman || t == ActorAIBot || t == ActorCoPilot
}
