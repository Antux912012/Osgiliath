// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package travel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Antux912012/osgiliath/internal/cache"
)

// DisruptionType classifies flight disruption events.
const (
	DisruptionDelay             = "delay"
	DisruptionCancellation      = "cancellation"
	DisruptionDeniedBoarding    = "denied_boarding"
	DisruptionSignificantChange = "significant_change"
)

// DisruptionInput describes a flight disruption for regulatory evaluation.
type DisruptionInput struct {
	RecordLocator              string
	Type                       string
	DistanceKM                 int
	DelayMinutes               int
	IsEUCarrierOrDeparture     bool
	IsUSRoute                  bool
	PassengerDeclinedRebook    bool
	ExtraordinaryCircumstances bool
	TicketAmount               Money
}

// DutyOfCareDecision captures EU261 and US DOT passenger rights outcomes.
type DutyOfCareDecision struct {
	EU261Eligible     bool
	EU261CareEligible bool
	EU261Compensation Money
	DOTAutoRefund     bool
	DOTRefundAmount   Money
	RequiresHITL      bool
	Reason            string
}

// EvaluateDutyOfCare computes EU261 care/compensation and US DOT auto-refund rules.
func EvaluateDutyOfCare(in DisruptionInput) (DutyOfCareDecision, error) {
	if in.DistanceKM < 0 || in.DelayMinutes < 0 {
		return DutyOfCareDecision{}, errors.New("Distance and delay minutes must not be negative.")
	}

	decision := DutyOfCareDecision{
		EU261Compensation: Money{AmountMinor: 0, Currency: "EUR", MinorUnit: 2},
		RequiresHITL:      in.ExtraordinaryCircumstances,
	}

	if in.IsEUCarrierOrDeparture {
		decision.EU261Eligible = true
		careThreshold := eu261CareThresholdMinutes(in.DistanceKM)
		if in.Type == DisruptionCancellation || in.Type == DisruptionDeniedBoarding || in.DelayMinutes >= careThreshold {
			decision.EU261CareEligible = true
		}

		compQualifies := in.Type == DisruptionCancellation ||
			in.Type == DisruptionDeniedBoarding ||
			in.DelayMinutes >= 180
		if compQualifies && !in.ExtraordinaryCircumstances {
			decision.EU261Compensation = Money{
				AmountMinor: eu261CompMinor(in.DistanceKM),
				Currency:    "EUR",
				MinorUnit:   2,
			}
		}
	}

	if in.IsUSRoute && in.PassengerDeclinedRebook {
		if in.Type == DisruptionCancellation || in.Type == DisruptionSignificantChange || in.DelayMinutes >= 180 {
			decision.DOTAutoRefund = true
			decision.DOTRefundAmount = in.TicketAmount
		}
	}

	switch {
	case in.ExtraordinaryCircumstances:
		decision.Reason = "Extraordinary circumstances require human review."
	case decision.DOTAutoRefund:
		decision.Reason = "US DOT automatic refund applies."
	case decision.EU261Compensation.AmountMinor > 0:
		decision.Reason = "EU261 compensation and care apply."
	case decision.EU261CareEligible:
		decision.Reason = "EU261 duty of care applies."
	default:
		decision.Reason = "No mandatory compensation or refund triggered."
	}

	return decision, nil
}

func eu261CareThresholdMinutes(distanceKM int) int {
	switch {
	case distanceKM <= 1500:
		return 120 // 2 hours
	case distanceKM <= 3500:
		return 180 // 3 hours
	default:
		return 240 // 4 hours
	}
}

func eu261CompMinor(distanceKM int) int64 {
	switch {
	case distanceKM <= 1500:
		return 25000 // 250 EUR
	case distanceKM <= 3500:
		return 40000 // 400 EUR
	default:
		return 60000 // 600 EUR
	}
}

// RebookRequest defines an idempotent, lock-guarded PNR rebooking request.
type RebookRequest struct {
	TenantID       string
	ActorID        string
	SessionID      string
	RecordLocator  string
	Provider       string
	IdempotencyKey string
	NewSegments    []Segment
	LockTTL        time.Duration
}

// RebookResult returns the updated PNR and whether it came from the idempotency cache.
type RebookResult struct {
	PNR       PNR
	Rebooked  bool
	FromCache bool
}

// RebookPNR rebooks a PNR using distributed locking and idempotency caching.
func RebookPNR(ctx context.Context, store *cache.Store, registry *GDSRegistry, req RebookRequest) (RebookResult, error) {
	if store == nil || registry == nil {
		return RebookResult{}, errors.New("Cache store and GDS registry are required.")
	}
	if strings.TrimSpace(req.RecordLocator) == "" || strings.TrimSpace(req.IdempotencyKey) == "" {
		return RebookResult{}, errors.New("Record locator and idempotency key are required.")
	}
	if len(req.NewSegments) == 0 {
		return RebookResult{}, errors.New("At least one replacement segment is required.")
	}

	idemKey := fmt.Sprintf("travel:rebook:idem:%s:%s", req.TenantID, req.IdempotencyKey)
	if cached, ok, err := store.Get(ctx, idemKey); err == nil && ok {
		var pnr PNR
		if json.Unmarshal(cached, &pnr) == nil {
			return RebookResult{PNR: pnr, Rebooked: true, FromCache: true}, nil
		}
	}

	ttl := req.LockTTL
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	lockKey := "travel:rebook:lock:" + strings.ToUpper(strings.TrimSpace(req.RecordLocator))
	lockToken := fmt.Sprintf("%s-%d", req.ActorID, time.Now().UnixNano())

	acquired, err := store.AcquireLock(ctx, lockKey, lockToken, ttl)
	if err != nil {
		return RebookResult{}, err
	}
	if !acquired {
		return RebookResult{}, errors.New("PNR is locked by another rebook operation.")
	}
	defer func() {
		_, _ = store.ReleaseLock(ctx, lockKey, lockToken)
	}()

	// Re-check idempotency key inside the lock to prevent duplicate GDS mutations.
	if cached, ok, err := store.Get(ctx, idemKey); err == nil && ok {
		var pnr PNR
		if json.Unmarshal(cached, &pnr) == nil {
			return RebookResult{PNR: pnr, Rebooked: true, FromCache: true}, nil
		}
	}

	pnr, err := registry.RebookSegments(ctx, req.Provider, req.SessionID, req.RecordLocator, req.NewSegments)
	if err != nil {
		return RebookResult{}, err
	}
	if data, err := json.Marshal(pnr); err == nil {
		_ = store.Set(ctx, idemKey, data, 24*time.Hour)
	}
	return RebookResult{PNR: pnr, Rebooked: true, FromCache: false}, nil
}
