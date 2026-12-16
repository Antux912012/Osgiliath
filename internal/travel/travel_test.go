// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package travel

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Antux912012/osgiliath/internal/audit"
	"github.com/Antux912012/osgiliath/internal/cache"
)

type mockGDSAdapter struct {
	provider    string
	rebookCalls int
}

func (m *mockGDSAdapter) Provider() string { return m.provider }

func (m *mockGDSAdapter) RetrievePNR(_ context.Context, recordLocator string) (PNR, error) {
	return PNR{
		RecordLocator: recordLocator,
		GDSProvider:   m.provider,
		Status:        PNRStatusTicketed,
	}, nil
}

func (m *mockGDSAdapter) ShopOffers(_ context.Context, query OfferQuery) ([]Offer, error) {
	base, _ := NewMoney(20000, "EUR", 2)
	return []Offer{{
		ID:       "off-1",
		Provider: m.provider,
		Segments: []Segment{{
			ID:           "s1",
			Carrier:      "AZ",
			FlightNumber: "608",
			Origin:       query.Origin,
			Dest:         query.Dest,
			Cabin:        query.Cabin,
			Status:       "HK",
		}},
		Fare: FareBreakdown{BaseFare: base},
	}}, nil
}

func (m *mockGDSAdapter) RebookSegments(_ context.Context, recordLocator string, segments []Segment) (PNR, error) {
	m.rebookCalls++
	return PNR{
		RecordLocator: recordLocator,
		GDSProvider:   m.provider,
		Segments:      segments,
		Status:        PNRStatusRebooked,
	}, nil
}

func (m *mockGDSAdapter) ReissueTicket(_ context.Context, recordLocator, ticketNumber string, _ []Segment) (ReissueResult, error) {
	diff, _ := NewMoney(0, "EUR", 2)
	return ReissueResult{
		RecordLocator:    recordLocator,
		NewTicketNumbers: []string{ticketNumber + "-R"},
		FareDifference:   diff,
	}, nil
}

func (m *mockGDSAdapter) RefundDocument(_ context.Context, documentNumber string, amount Money, _ string) (RefundResult, error) {
	return RefundResult{
		DocumentNumber: documentNumber,
		RefundedAmount: amount,
		Status:         PNRStatusRefunded,
	}, nil
}

func TestPNRValidation(t *testing.T) {
	valid := PNR{
		RecordLocator: "ABC123",
		GDSProvider:   GDSAmadeus,
		NDCOrderID:    "NDC-99",
		Passengers:    []Passenger{{ID: "p1", GivenName: "Mario", Surname: "Rossi", PTC: "ADT"}},
		Segments: []Segment{{
			ID:           "seg-1",
			Carrier:      "AZ",
			FlightNumber: "608",
			Origin:       "FCO",
			Dest:         "JFK",
			DepartureAt:  time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC),
			ArrivalAt:    time.Date(2026, 7, 1, 18, 30, 0, 0, time.UTC),
			Cabin:        "economy",
			FareBasis:    "YOW",
			Status:       "HK",
		}},
		TicketNumbers: []string{"0551234567890"},
		EMDs:          []string{"0558234567891"},
		Status:        PNRStatusTicketed,
	}
	if err := ValidatePNR(valid); err != nil {
		t.Fatalf("ValidatePNR failed: %v", err)
	}

	invalid := valid
	invalid.GDSProvider = "unknown"
	if err := ValidatePNR(invalid); err == nil {
		t.Fatal("expected error for invalid GDS provider")
	}
}

func TestFareBreakdownAndFXSnapshot(t *testing.T) {
	base, _ := NewMoney(15000, "EUR", 2)
	yq, _ := NewMoney(4500, "EUR", 2)
	fee, _ := NewMoney(1500, "EUR", 2)

	fb := FareBreakdown{
		BaseFare: base,
		Taxes:    []TaxLine{{Code: "YQ", Amount: yq}},
		Fees:     fee,
	}
	total, err := fb.Total()
	if err != nil || total.AmountMinor != 21000 {
		t.Fatalf("unexpected total: %+v err=%v", total, err)
	}

	fx := FXSnapshot{
		BaseCurrency:  "EUR",
		QuoteCurrency: "JPY",
		Rate:          160.0,
		CapturedAt:    time.Now().UTC(),
	}
	converted, err := fx.Convert(total, 0)
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}
	if converted.Currency != "JPY" || converted.AmountMinor != 33600 {
		t.Fatalf("expected 33600 JPY, got %+v", converted)
	}
}

func TestBSPReconcileWithAuditLedger(t *testing.T) {
	ctx := context.Background()
	ledger := audit.NewLedger()
	m100, _ := NewMoney(10000, "EUR", 2)
	m90, _ := NewMoney(9000, "EUR", 2)

	txns := []BSPTransaction{
		{ID: "1", DocumentNumber: "0551111111111", Type: "TKTT", ReportedAmount: m100, SettledAmount: m100, ReportingPeriod: "2026-06-P1"},
		{ID: "2", DocumentNumber: "0552222222222", Type: "TKTT", ReportedAmount: m100, SettledAmount: m90, ReportingPeriod: "2026-06-P1"},
	}

	rep, err := BSPReconcile(ctx, ledger, "t1", "fin-bot", audit.ActorAIBot, "2026-06-P1", txns)
	if err != nil {
		t.Fatalf("BSPReconcile failed: %v", err)
	}
	if rep.Matched != 1 || len(rep.Discrepancies) != 1 || rep.AuditEntrySeq != 1 {
		t.Fatalf("unexpected BSP report: %+v", rep)
	}
	if rep.Discrepancies[0].DeltaMinor != -1000 {
		t.Fatalf("expected -1000 delta, got %d", rep.Discrepancies[0].DeltaMinor)
	}
	if err := ledger.Verify(); err != nil {
		t.Fatalf("ledger verify failed: %v", err)
	}
}

func TestEvaluateDutyOfCare(t *testing.T) {
	// Short-haul 2h delay: care applies, compensation does not (<3h).
	d1, err := EvaluateDutyOfCare(DisruptionInput{
		Type:                   DisruptionDelay,
		DistanceKM:             900,
		DelayMinutes:           120,
		IsEUCarrierOrDeparture: true,
	})
	if err != nil || !d1.EU261CareEligible || d1.EU261Compensation.AmountMinor != 0 {
		t.Fatalf("unexpected short-haul 2h decision: %+v err=%v", d1, err)
	}

	// Medium-haul 3h delay: 400 EUR compensation.
	d2, err := EvaluateDutyOfCare(DisruptionInput{
		Type:                   DisruptionDelay,
		DistanceKM:             2200,
		DelayMinutes:           180,
		IsEUCarrierOrDeparture: true,
	})
	if err != nil || d2.EU261Compensation.AmountMinor != 40000 {
		t.Fatalf("unexpected medium-haul decision: %+v err=%v", d2, err)
	}

	// Long-haul 4h delay with extraordinary circumstances: HITL flag, 0 EUR compensation.
	d3, err := EvaluateDutyOfCare(DisruptionInput{
		Type:                       DisruptionDelay,
		DistanceKM:                 6500,
		DelayMinutes:               240,
		IsEUCarrierOrDeparture:     true,
		ExtraordinaryCircumstances: true,
	})
	if err != nil || !d3.RequiresHITL || !d3.EU261CareEligible || d3.EU261Compensation.AmountMinor != 0 {
		t.Fatalf("unexpected extraordinary decision: %+v err=%v", d3, err)
	}

	// Long-haul cancellation without extraordinary circumstances: 600 EUR.
	d4, err := EvaluateDutyOfCare(DisruptionInput{
		Type:                   DisruptionCancellation,
		DistanceKM:             6500,
		IsEUCarrierOrDeparture: true,
	})
	if err != nil || d4.EU261Compensation.AmountMinor != 60000 {
		t.Fatalf("unexpected long-haul cancellation decision: %+v err=%v", d4, err)
	}

	// US DOT auto-refund when passenger declines rebooking.
	ticket, _ := NewMoney(52000, "USD", 2)
	d5, err := EvaluateDutyOfCare(DisruptionInput{
		Type:                    DisruptionCancellation,
		IsUSRoute:               true,
		PassengerDeclinedRebook: true,
		TicketAmount:            ticket,
	})
	if err != nil || !d5.DOTAutoRefund || d5.DOTRefundAmount.AmountMinor != 52000 {
		t.Fatalf("unexpected DOT decision: %+v err=%v", d5, err)
	}
}

func TestGDSRegistryCircuitBreakerRateLimitAndRebookIdempotency(t *testing.T) {
	ctx := context.Background()
	adapter := &mockGDSAdapter{provider: GDSAmadeus}
	reg := NewGDSRegistry(5, 2, 1000, 10)
	if err := reg.Register(adapter); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	store, err := cache.NewStore("")
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	seg := []Segment{{ID: "s2", Carrier: "AZ", FlightNumber: "610", Origin: "FCO", Dest: "JFK", Status: "HK"}}

	req := RebookRequest{
		TenantID:       "t1",
		ActorID:        "agent-1",
		SessionID:      "sess-1",
		RecordLocator:  "XYZ789",
		Provider:       GDSAmadeus,
		IdempotencyKey: "idem-001",
		NewSegments:    seg,
	}
	res1, err := RebookPNR(ctx, store, reg, req)
	if err != nil || res1.FromCache || adapter.rebookCalls != 1 {
		t.Fatalf("first RebookPNR failed: res=%+v calls=%d err=%v", res1, adapter.rebookCalls, err)
	}
	res2, err := RebookPNR(ctx, store, reg, req)
	if err != nil || !res2.FromCache || adapter.rebookCalls != 1 {
		t.Fatalf("idempotent RebookPNR failed: res=%+v calls=%d err=%v", res2, adapter.rebookCalls, err)
	}

	// Verify lock contention prevents concurrent rebook with a new idempotency key.
	locked, _ := store.AcquireLock(ctx, "travel:rebook:lock:XYZ789", "other-worker", time.Minute)
	if !locked {
		t.Fatal("expected lock acquisition to succeed")
	}
	req.IdempotencyKey = "idem-002"
	if _, err := RebookPNR(ctx, store, reg, req); err == nil {
		t.Fatal("expected lock contention error")
	}
	_, _ = store.ReleaseLock(ctx, "travel:rebook:lock:XYZ789", "other-worker")

	// Verify circuit breaker trips on repeated calls to RetrievePNR (> maxRepeats=2).
	_, _ = reg.RetrievePNR(ctx, GDSAmadeus, "sess-cb", "XYZ789")
	_, _ = reg.RetrievePNR(ctx, GDSAmadeus, "sess-cb", "XYZ789")
	if _, err := reg.RetrievePNR(ctx, GDSAmadeus, "sess-cb", "XYZ789"); err == nil {
		t.Fatal("expected circuit breaker to trip on 3rd repeated call")
	}

	// Verify rate limiter trips when burst=1 and rate is very low.
	rlReg := NewGDSRegistry(10, 10, 0.001, 1)
	_ = rlReg.Register(adapter)
	if _, err := rlReg.RetrievePNR(ctx, GDSAmadeus, "sess-rl", "XYZ789"); err != nil {
		t.Fatalf("first call should pass rate limit: %v", err)
	}
	if _, err := rlReg.RetrievePNR(ctx, GDSAmadeus, "sess-rl", "XYZ789"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
}
