// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package calendar

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Antux912012/osgiliath/internal/cache"
)

type mockAdapter struct {
	provider Provider
	remote   []Event
	pushed   int
}

func (m *mockAdapter) Name() Provider { return m.provider }

func (m *mockAdapter) FetchEvents(_ context.Context, _ string) ([]Event, error) {
	return append([]Event(nil), m.remote...), nil
}

func (m *mockAdapter) PushEvent(_ context.Context, ev Event) (Event, error) {
	m.pushed++
	ev.ExternalID = "ext-" + ev.ID
	return ev, nil
}

func TestCalendarBookingLocksETagIdempotencyAndDoubleBook(t *testing.T) {
	ctx := context.Background()
	st, err := cache.NewStore("")
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	defer st.Close()

	eng, err := NewSyncEngine(st)
	if err != nil {
		t.Fatalf("NewSyncEngine failed: %v", err)
	}

	t0 := time.Date(2026, 8, 1, 14, 0, 0, 0, time.UTC)
	ev1, err := eng.BookEvent(ctx, Event{
		TenantID:       "t1",
		ResourceID:     "dr-smith",
		Provider:       ProviderOutlookGraph,
		Title:          "Consult A",
		Start:          t0,
		End:            t0.Add(30 * time.Minute),
		IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("BookEvent failed: %v", err)
	}

	// Idempotent retry returns the same event without double-booking error.
	retry, err := eng.BookEvent(ctx, Event{
		TenantID:       "t1",
		ResourceID:     "dr-smith",
		Provider:       ProviderOutlookGraph,
		Title:          "Consult A",
		Start:          t0,
		End:            t0.Add(30 * time.Minute),
		IdempotencyKey: "idem-1",
	})
	if err != nil || retry.ID != ev1.ID {
		t.Fatalf("expected idempotent hit, got id=%q err=%v", retry.ID, err)
	}

	// Overlapping booking with new idempotency key must fail with ErrDoubleBooking.
	if _, err := eng.BookEvent(ctx, Event{
		TenantID:       "t1",
		ResourceID:     "dr-smith",
		Provider:       ProviderGoogleCalendar,
		Title:          "Overlap",
		Start:          t0.Add(15 * time.Minute),
		End:            t0.Add(45 * time.Minute),
		IdempotencyKey: "idem-2",
	}); !errors.Is(err, ErrDoubleBooking) {
		t.Fatalf("expected ErrDoubleBooking, got %v", err)
	}

	// Stale ETag update must fail with ErrETagConflict.
	if _, err := eng.BookEvent(ctx, Event{
		ID:         ev1.ID,
		TenantID:   "t1",
		ResourceID: "dr-smith",
		Provider:   ProviderOutlookGraph,
		Title:      "Consult A Updated",
		Start:      t0,
		End:        t0.Add(30 * time.Minute),
		ETag:       `W/"stale"`,
	}); !errors.Is(err, ErrETagConflict) {
		t.Fatalf("expected ErrETagConflict, got %v", err)
	}
}

func TestBidirectionalSyncAndICS(t *testing.T) {
	ctx := context.Background()
	st, _ := cache.NewStore("")
	defer st.Close()

	eng, _ := NewSyncEngine(st)
	t0 := time.Date(2026, 8, 2, 9, 0, 0, 0, time.UTC)

	adapter := &mockAdapter{
		provider: ProviderCalDAVICS,
		remote: []Event{
			{ExternalID: "ics-1", Title: "Remote Follow-up", Start: t0, End: t0.Add(time.Hour)},
		},
	}
	eng.RegisterAdapter(adapter)

	rep, err := eng.SyncBidirectional(ctx, "t1", "room-1", ProviderCalDAVICS)
	if err != nil {
		t.Fatalf("SyncBidirectional failed: %v", err)
	}
	if rep.Pulled != 1 {
		t.Fatalf("expected 1 pulled event, got %+v", rep)
	}

	icsStr := FormatICS(Event{
		ID:    "evt-9",
		Title: "ICS Check",
		Start: t0,
		End:   t0.Add(30 * time.Minute),
	})
	parsed, err := ParseICS(icsStr)
	if err != nil || len(parsed) != 1 || parsed[0].Title != "ICS Check" {
		t.Fatalf("ICS roundtrip failed: parsed=%+v err=%v", parsed, err)
	}
}
