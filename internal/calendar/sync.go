// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package calendar

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Antux912012/osgiliath/internal/cache"
)

// Provider identifies an external calendar backend.
type Provider string

const (
	ProviderOutlookGraph   Provider = "outlook_graph"
	ProviderGoogleCalendar Provider = "google_calendar"
	ProviderCalDAVICS      Provider = "caldav_ics"
)

var (
	// ErrDoubleBooking indicates a time slot overlaps an existing booking.
	ErrDoubleBooking = errors.New("time slot overlaps an existing booking")
	// ErrETagConflict indicates a stale ETag during concurrent update.
	ErrETagConflict = errors.New("calendar event ETag conflict")
	// ErrLockBusy indicates another worker holds the resource booking lock.
	ErrLockBusy = errors.New("calendar resource lock is busy")
)

// Event represents a synchronized calendar booking.
type Event struct {
	ID             string
	ExternalID     string
	TenantID       string
	ResourceID     string
	Provider       Provider
	Title          string
	Start          time.Time
	End            time.Time
	ETag           string
	IdempotencyKey string
	UpdatedAt      time.Time
}

// ProviderAdapter abstracts Outlook Graph, Google Calendar, and CalDAV/ICS APIs.
type ProviderAdapter interface {
	Name() Provider
	FetchEvents(ctx context.Context, resourceID string) ([]Event, error)
	PushEvent(ctx context.Context, ev Event) (Event, error)
}

// SyncReport summarizes a bi-directional sync run.
type SyncReport struct {
	Pulled int
	Pushed int
}

// SyncEngine coordinates bi-directional calendar sync with distributed locks.
type SyncEngine struct {
	cache       *cache.Store
	mu          sync.RWMutex
	adapters    map[Provider]ProviderAdapter
	events      map[string]Event
	idempotency map[string]string // tenantID|key -> eventID
}

// NewSyncEngine creates a SyncEngine backed by cache.Store for distributed locking.
func NewSyncEngine(store *cache.Store) (*SyncEngine, error) {
	if store == nil {
		return nil, errors.New("cache store is required")
	}
	return &SyncEngine{
		cache:       store,
		adapters:    make(map[Provider]ProviderAdapter, 3),
		events:      make(map[string]Event),
		idempotency: make(map[string]string),
	}, nil
}

// RegisterAdapter attaches a provider adapter (Outlook Graph, Google, or CalDAV/ICS).
func (e *SyncEngine) RegisterAdapter(adapter ProviderAdapter) {
	if adapter == nil {
		return
	}
	e.mu.Lock()
	e.adapters[adapter.Name()] = adapter
	e.mu.Unlock()
}

// BookEvent books or updates an event under a distributed lock with ETag and idempotency checks.
func (e *SyncEngine) BookEvent(ctx context.Context, ev Event) (Event, error) {
	if strings.TrimSpace(ev.TenantID) == "" || strings.TrimSpace(ev.ResourceID) == "" {
		return Event{}, errors.New("tenantID and resourceID are required")
	}
	if !ev.Start.Before(ev.End) {
		return Event{}, errors.New("event start must precede end")
	}

	lockKey := fmt.Sprintf("cal:lock:%s:%s", ev.TenantID, ev.ResourceID)
	lockToken := randomHex(8)
	acquired, err := e.cache.AcquireLock(ctx, lockKey, lockToken, 5*time.Second)
	if err != nil {
		return Event{}, err
	}
	if !acquired {
		return Event{}, ErrLockBusy
	}
	defer func() {
		_, _ = e.cache.ReleaseLock(ctx, lockKey, lockToken)
	}()

	e.mu.Lock()
	defer e.mu.Unlock()

	if ev.IdempotencyKey != "" {
		idemKey := ev.TenantID + "|" + ev.IdempotencyKey
		if existingID, ok := e.idempotency[idemKey]; ok {
			if existingEv, found := e.events[existingID]; found {
				return existingEv, nil
			}
		}
	}

	if ev.ID != "" {
		if cur, exists := e.events[ev.ID]; exists {
			if cur.TenantID != ev.TenantID {
				return Event{}, errors.New("event belongs to another tenant")
			}
			if ev.ETag == "" || ev.ETag != cur.ETag {
				return Event{}, ErrETagConflict
			}
		}
	} else {
		ev.ID = "evt_" + randomHex(6)
	}

	for _, other := range e.events {
		if other.ID == ev.ID || other.TenantID != ev.TenantID || other.ResourceID != ev.ResourceID {
			continue
		}
		if ev.Start.Before(other.End) && other.Start.Before(ev.End) {
			return Event{}, ErrDoubleBooking
		}
	}

	ev.ETag = `W/"` + randomHex(6) + `"`
	ev.UpdatedAt = time.Now().UTC()

	if adapter, ok := e.adapters[ev.Provider]; ok {
		pushed, err := adapter.PushEvent(ctx, ev)
		if err != nil {
			return Event{}, err
		}
		if pushed.ExternalID != "" {
			ev.ExternalID = pushed.ExternalID
		}
		if pushed.ETag != "" {
			ev.ETag = pushed.ETag
		}
	}

	e.events[ev.ID] = ev
	if ev.IdempotencyKey != "" {
		e.idempotency[ev.TenantID+"|"+ev.IdempotencyKey] = ev.ID
	}
	return ev, nil
}

// SyncBidirectional pulls remote changes and pushes local-only events under a distributed lock.
func (e *SyncEngine) SyncBidirectional(ctx context.Context, tenantID, resourceID string, provider Provider) (*SyncReport, error) {
	e.mu.RLock()
	adapter, ok := e.adapters[provider]
	e.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("adapter %q is not registered", provider)
	}

	lockKey := fmt.Sprintf("cal:lock:%s:%s", tenantID, resourceID)
	lockToken := randomHex(8)
	acquired, err := e.cache.AcquireLock(ctx, lockKey, lockToken, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, ErrLockBusy
	}
	defer func() {
		_, _ = e.cache.ReleaseLock(ctx, lockKey, lockToken)
	}()

	remoteEvents, err := adapter.FetchEvents(ctx, resourceID)
	if err != nil {
		return nil, err
	}

	report := &SyncReport{}

	e.mu.Lock()
	defer e.mu.Unlock()

	for _, rem := range remoteEvents {
		rem.TenantID = tenantID
		rem.ResourceID = resourceID
		rem.Provider = provider
		if rem.ID == "" {
			rem.ID = "evt_" + randomHex(6)
		}
		if rem.ETag == "" {
			rem.ETag = `W/"` + randomHex(6) + `"`
		}
		if !e.hasOverlapLocked(rem) {
			e.events[rem.ID] = rem
			report.Pulled++
		}
	}

	for id, loc := range e.events {
		if loc.TenantID != tenantID || loc.ResourceID != resourceID || loc.Provider != provider {
			continue
		}
		if loc.ExternalID == "" {
			pushed, err := adapter.PushEvent(ctx, loc)
			if err != nil {
				return nil, err
			}
			loc.ExternalID = pushed.ExternalID
			if pushed.ETag != "" {
				loc.ETag = pushed.ETag
			}
			e.events[id] = loc
			report.Pushed++
		}
	}

	return report, nil
}

func (e *SyncEngine) hasOverlapLocked(candidate Event) bool {
	for _, other := range e.events {
		if other.ID == candidate.ID || other.TenantID != candidate.TenantID || other.ResourceID != candidate.ResourceID {
			continue
		}
		if candidate.Start.Before(other.End) && other.Start.Before(candidate.End) {
			return true
		}
	}
	return false
}

// ParseICS parses RFC-5545 VEVENT blocks into Event structs.
func ParseICS(data string) ([]Event, error) {
	lines := strings.Split(strings.ReplaceAll(data, "\r\n", "\n"), "\n")
	var out []Event
	var cur *Event

	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		switch line {
		case "BEGIN:VEVENT":
			cur = &Event{Provider: ProviderCalDAVICS}
		case "END:VEVENT":
			if cur != nil {
				out = append(out, *cur)
				cur = nil
			}
		default:
			if cur == nil {
				continue
			}
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch strings.ToUpper(k) {
			case "UID":
				cur.ExternalID = v
			case "SUMMARY":
				cur.Title = v
			case "DTSTART":
				if t, err := time.Parse("20060102T150405Z", v); err == nil {
					cur.Start = t
				}
			case "DTEND":
				if t, err := time.Parse("20060102T150405Z", v); err == nil {
					cur.End = t
				}
			}
		}
	}
	return out, nil
}

// FormatICS serializes an Event into an RFC-5545 VCALENDAR payload.
func FormatICS(ev Event) string {
	uid := ev.ExternalID
	if uid == "" {
		uid = ev.ID
	}
	return fmt.Sprintf(
		"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:%s\r\nSUMMARY:%s\r\nDTSTART:%s\r\nDTEND:%s\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n",
		uid,
		ev.Title,
		ev.Start.UTC().Format("20060102T150405Z"),
		ev.End.UTC().Format("20060102T150405Z"),
	)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
