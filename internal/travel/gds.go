// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package travel

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Antux912012/osgiliath/internal/agentic"
)

// ErrRateLimited indicates that outbound GDS traffic exceeded the configured rate limit.
var ErrRateLimited = errors.New("GDS outbound rate limit exceeded.")

// OfferQuery defines search criteria for GDS or NDC air shopping.
type OfferQuery struct {
	Origin        string
	Dest          string
	DepartureDate time.Time
	Passengers    int
	Cabin         string
}

// Offer represents a priced itinerary returned by a GDS or NDC provider.
type Offer struct {
	ID        string
	Provider  string
	Segments  []Segment
	Fare      FareBreakdown
	ExpiresAt time.Time
}

// ReissueResult summarizes a ticket exchange or involuntary reissue.
type ReissueResult struct {
	RecordLocator    string
	NewTicketNumbers []string
	FareDifference   Money
}

// RefundResult summarizes a ticket or EMD refund transaction.
type RefundResult struct {
	DocumentNumber string
	RefundedAmount Money
	Status         string
}

// GDSAdapter defines the provider contract for GDS and NDC integrations.
type GDSAdapter interface {
	Provider() string
	RetrievePNR(ctx context.Context, recordLocator string) (PNR, error)
	ShopOffers(ctx context.Context, query OfferQuery) ([]Offer, error)
	RebookSegments(ctx context.Context, recordLocator string, segments []Segment) (PNR, error)
	ReissueTicket(ctx context.Context, recordLocator, ticketNumber string, segments []Segment) (ReissueResult, error)
	RefundDocument(ctx context.Context, documentNumber string, amount Money, reason string) (RefundResult, error)
}

type rateLimiter struct {
	mu           sync.Mutex
	tokens       float64
	maxTokens    float64
	refillPerSec float64
	last         time.Time
}

func newRateLimiter(ratePerSec float64, burst int) *rateLimiter {
	if ratePerSec <= 0 {
		ratePerSec = 10
	}
	if burst <= 0 {
		burst = 10
	}
	return &rateLimiter{
		tokens:       float64(burst),
		maxTokens:    float64(burst),
		refillPerSec: ratePerSec,
		last:         time.Now(),
	}
}

func (rl *rateLimiter) allow() bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	elapsed := now.Sub(rl.last).Seconds()
	rl.last = now
	rl.tokens += elapsed * rl.refillPerSec
	if rl.tokens > rl.maxTokens {
		rl.tokens = rl.maxTokens
	}
	if rl.tokens < 1.0 {
		return false
	}
	rl.tokens -= 1.0
	return true
}

type gdsEntry struct {
	adapter GDSAdapter
	breaker *agentic.CircuitBreaker
	limiter *rateLimiter
}

// GDSRegistry wraps GDS adapters with per-provider circuit breakers and rate limiters.
type GDSRegistry struct {
	mu         sync.RWMutex
	adapters   map[string]gdsEntry
	maxSteps   int
	maxRepeats int
	ratePerSec float64
	burst      int
}

// NewGDSRegistry creates a bounded GDS adapter registry.
func NewGDSRegistry(maxSteps, maxRepeats int, ratePerSec float64, burst int) *GDSRegistry {
	return &GDSRegistry{
		adapters:   make(map[string]gdsEntry),
		maxSteps:   maxSteps,
		maxRepeats: maxRepeats,
		ratePerSec: ratePerSec,
		burst:      burst,
	}
}

// Register adds a GDSAdapter under its normalized provider key.
func (r *GDSRegistry) Register(adapter GDSAdapter) error {
	if adapter == nil {
		return errors.New("GDS adapter is required.")
	}
	key := strings.ToLower(strings.TrimSpace(adapter.Provider()))
	if !IsValidGDSProvider(key) {
		return errors.New("GDS provider must be amadeus, sabre, travelport, or ndc_direct.")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adapters[key] = gdsEntry{
		adapter: adapter,
		breaker: agentic.NewCircuitBreaker(r.maxSteps, r.maxRepeats),
		limiter: newRateLimiter(r.ratePerSec, r.burst),
	}
	return nil
}

// ResetCircuit clears circuit breaker state for a provider session.
func (r *GDSRegistry) ResetCircuit(provider, sessionID string) {
	r.mu.RLock()
	entry, ok := r.adapters[strings.ToLower(strings.TrimSpace(provider))]
	r.mu.RUnlock()
	if ok {
		entry.breaker.Reset(sessionID)
	}
}

func (r *GDSRegistry) guard(provider, sessionID, op string) (GDSAdapter, error) {
	key := strings.ToLower(strings.TrimSpace(provider))
	r.mu.RLock()
	entry, ok := r.adapters[key]
	r.mu.RUnlock()
	if !ok {
		return nil, errors.New("GDS provider is not registered.")
	}
	if strings.TrimSpace(sessionID) == "" {
		sessionID = "default"
	}
	if !entry.limiter.allow() {
		return nil, ErrRateLimited
	}
	if err := entry.breaker.Record(sessionID, op); err != nil {
		return nil, err
	}
	return entry.adapter, nil
}

// RetrievePNR fetches a PNR through the provider's circuit breaker and rate limiter.
func (r *GDSRegistry) RetrievePNR(ctx context.Context, provider, sessionID, recordLocator string) (PNR, error) {
	adapter, err := r.guard(provider, sessionID, "retrieve_pnr")
	if err != nil {
		return PNR{}, err
	}
	return adapter.RetrievePNR(ctx, recordLocator)
}

// ShopOffers queries air offers through the provider's circuit breaker and rate limiter.
func (r *GDSRegistry) ShopOffers(ctx context.Context, provider, sessionID string, query OfferQuery) ([]Offer, error) {
	adapter, err := r.guard(provider, sessionID, "shop_offers")
	if err != nil {
		return nil, err
	}
	return adapter.ShopOffers(ctx, query)
}

// RebookSegments rebooks PNR segments through the provider's circuit breaker and rate limiter.
func (r *GDSRegistry) RebookSegments(ctx context.Context, provider, sessionID, recordLocator string, segments []Segment) (PNR, error) {
	adapter, err := r.guard(provider, sessionID, "rebook_segments")
	if err != nil {
		return PNR{}, err
	}
	return adapter.RebookSegments(ctx, recordLocator, segments)
}

// ReissueTicket exchanges a ticket through the provider's circuit breaker and rate limiter.
func (r *GDSRegistry) ReissueTicket(ctx context.Context, provider, sessionID, recordLocator, ticketNumber string, segments []Segment) (ReissueResult, error) {
	adapter, err := r.guard(provider, sessionID, "reissue_ticket")
	if err != nil {
		return ReissueResult{}, err
	}
	return adapter.ReissueTicket(ctx, recordLocator, ticketNumber, segments)
}

// RefundDocument refunds a ticket or EMD through the provider's circuit breaker and rate limiter.
func (r *GDSRegistry) RefundDocument(ctx context.Context, provider, sessionID, documentNumber string, amount Money, reason string) (RefundResult, error) {
	adapter, err := r.guard(provider, sessionID, "refund_document")
	if err != nil {
		return RefundResult{}, err
	}
	return adapter.RefundDocument(ctx, documentNumber, amount, reason)
}
