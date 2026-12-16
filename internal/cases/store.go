// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package cases

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxNotesPerCase = 500

// ErrVersionConflict indicates an optimistic locking mismatch on a case mutation.
var ErrVersionConflict = errors.New("case version conflict")

const (
	StatusOpen            = "open"
	StatusInProgress      = "in_progress"
	StatusPendingCustomer = "pending_customer"
	StatusResolved        = "resolved"
)

// PaneNote represents an entry in a split-pane case or clinical encounter.
type PaneNote struct {
	ID              string
	Pane            string // "timeline" | "context" | "soap" | "handoff" | "side_conversation"
	AuthorID        string
	AuthorType      string
	Body            string
	ExpectedVersion *uint64
	CreatedAt       time.Time
}

// CasePatch holds optional fields for updating a case.
type CasePatch struct {
	Status          *string
	Priority        *string
	AssignedActorID *string
	ActorType       *string
	ExpectedVersion *uint64
}

// SLATierAlert reports a case crossing a 75%, 90%, or 100% SLA threshold.
type SLATierAlert struct {
	CaseID         string
	TenantID       string
	Tier           string // "warn_75" | "supervisor_90" | "breach_100"
	PercentElapsed float64
	DueAt          time.Time
}

// Case represents a customer support case or clinical encounter.
type Case struct {
	ID              string
	TenantID        string
	SubjectRef      string
	Title           string
	Status          string
	Priority        string
	SkillTag        string
	Language        string
	SLADueAt        time.Time
	SLAPausedAt     *time.Time
	AssignedActorID string
	ActorType       string
	Mode            string // "standard" | "clinical"
	TerritoryCode   string
	StoreGLN        string
	OrderCutOffAt   *time.Time
	ColdChainCert   bool
	Notes           []PaneNote
	Version         uint64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// BusinessCalendar defines local operating hours for business-minute SLA math.
type BusinessCalendar struct {
	Timezone  string
	Workdays  []time.Weekday
	StartHour int
	EndHour   int
}

// BusinessMinutesDue adds business minutes to start according to cal.
func BusinessMinutesDue(start time.Time, minutes int, cal BusinessCalendar) (time.Time, error) {
	tz := strings.TrimSpace(cal.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.Time{}, err
	}
	if cal.StartHour < 0 || cal.EndHour > 24 || cal.StartHour >= cal.EndHour {
		return time.Time{}, errors.New("Business calendar hours must satisfy 0 <= start < end <= 24.")
	}
	workdays := cal.Workdays
	if len(workdays) == 0 {
		workdays = []time.Weekday{
			time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday,
		}
	}
	var isWorkday [7]bool
	for _, wd := range workdays {
		isWorkday[wd] = true
	}
	if minutes <= 0 {
		return start.In(loc), nil
	}

	cur := start.In(loc)
	remaining := minutes
	for dayOffset := 0; dayOffset < 3650; dayOffset++ {
		if isWorkday[cur.Weekday()] {
			winStart := time.Date(cur.Year(), cur.Month(), cur.Day(), cal.StartHour, 0, 0, 0, loc)
			winEnd := time.Date(cur.Year(), cur.Month(), cur.Day(), cal.EndHour, 0, 0, 0, loc)
			effStart := cur
			if effStart.Before(winStart) {
				effStart = winStart
			}
			if effStart.Before(winEnd) {
				avail := int(winEnd.Sub(effStart) / time.Minute)
				if remaining <= avail {
					return effStart.Add(time.Duration(remaining) * time.Minute), nil
				}
				remaining -= avail
			}
		}
		cur = time.Date(cur.Year(), cur.Month(), cur.Day()+1, 0, 0, 0, 0, loc)
	}
	return time.Time{}, errors.New("Business calendar has no active workdays.")
}

// ShiftWindow defines daily scheduled UTC minutes [0, 1440).
type ShiftWindow struct {
	StartMinute int
	EndMinute   int
}

// Contains reports whether t falls within the scheduled shift window.
func (w ShiftWindow) Contains(t time.Time) bool {
	utc := t.UTC()
	m := utc.Hour()*60 + utc.Minute()
	if w.StartMinute <= w.EndMinute {
		return m >= w.StartMinute && m < w.EndMinute
	}
	// Overnight shift wrapping midnight.
	return m >= w.StartMinute || m < w.EndMinute
}

// ShiftAdherence describes whether an agent matches their scheduled shift.
type ShiftAdherence struct {
	AgentID   string
	Scheduled bool
	OnShift   bool
	Adherent  bool
}

// AgentProfile describes routing capabilities and shift state for an actor.
type AgentProfile struct {
	ID            string
	ActorType     string
	Skills        []string
	Languages     []string
	TerritoryCode string
	StoreGLN      string
	OrderCutOffAt *time.Time
	ColdChainCert bool
	Shift         ShiftWindow
	OnShift       bool
	ActiveCases   int
	MaxCases      int
}

// CheckShiftAdherence evaluates whether an agent's active state matches their schedule.
func CheckShiftAdherence(agent AgentProfile, now time.Time) ShiftAdherence {
	scheduled := agent.Shift.Contains(now)
	return ShiftAdherence{
		AgentID:   agent.ID,
		Scheduled: scheduled,
		OnShift:   agent.OnShift,
		Adherent:  scheduled == agent.OnShift,
	}
}

// Store manages split-pane cases and smart SLA timers in memory.
type Store struct {
	mu    sync.RWMutex
	cases map[string]*Case
}

// NewStore initializes a case store.
func NewStore() *Store {
	return &Store{
		cases: make(map[string]*Case),
	}
}

// Create stores a new case with a default SLA deadline if unset.
func (s *Store) Create(_ context.Context, c Case) (*Case, error) {
	if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.TenantID) == "" {
		return nil, errors.New("case ID and tenant ID are required")
	}
	now := time.Now().UTC()
	if c.Status == "" {
		c.Status = StatusOpen
	}
	if c.SkillTag == "" {
		c.SkillTag = "general"
	}
	if c.Language == "" {
		c.Language = "en"
	}
	if c.SLADueAt.IsZero() {
		c.SLADueAt = now.Add(4 * time.Hour)
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	if c.Version == 0 {
		c.Version = 1
	}
	c.UpdatedAt = now

	cp := c
	if len(c.Notes) > maxNotesPerCase {
		cp.Notes = append([]PaneNote(nil), c.Notes[len(c.Notes)-maxNotesPerCase:]...)
	} else {
		cp.Notes = append([]PaneNote(nil), c.Notes...)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.cases[c.ID]; exists {
		return nil, errors.New("case ID already exists")
	}
	s.cases[c.ID] = &cp
	out := cp
	return &out, nil
}

// Get returns a copy of a case by tenant and ID.
func (s *Store) Get(_ context.Context, tenantID, caseID string) (*Case, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.cases[caseID]
	if !ok || c.TenantID != tenantID {
		return nil, errors.New("case not found")
	}
	out := *c
	out.Notes = append([]PaneNote(nil), c.Notes...)
	return &out, nil
}

// List returns copies of all cases belonging to a tenant.
func (s *Store) List(_ context.Context, tenantID string) []Case {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Case, 0)
	for _, c := range s.cases {
		if c.TenantID != tenantID {
			continue
		}
		cp := *c
		cp.Notes = append([]PaneNote(nil), c.Notes...)
		out = append(out, cp)
	}
	return out
}

// ListPaged returns a bounded page of cases for a tenant and optional status.
func (s *Store) ListPaged(_ context.Context, tenantID, status string, offset, limit int) ([]Case, int) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}

	s.mu.RLock()
	matched := make([]*Case, 0)
	for _, c := range s.cases {
		if c.TenantID != tenantID {
			continue
		}
		if status != "" && c.Status != status {
			continue
		}
		matched = append(matched, c)
	}
	s.mu.RUnlock()

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].ID < matched[j].ID
		}
		return matched[i].CreatedAt.Before(matched[j].CreatedAt)
	})

	total := len(matched)
	if offset >= total {
		return []Case{}, total
	}
	end := offset + limit
	if end > total {
		end = total
	}

	out := make([]Case, 0, end-offset)
	for _, c := range matched[offset:end] {
		cp := *c
		cp.Notes = append([]PaneNote(nil), c.Notes...)
		out = append(out, cp)
	}
	return out, total
}

// Update applies a partial patch and manages SLA pause/resume transitions.
func (s *Store) Update(_ context.Context, tenantID, caseID string, patch CasePatch) (*Case, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cases[caseID]
	if !ok || c.TenantID != tenantID {
		return nil, errors.New("case not found")
	}
	if patch.ExpectedVersion != nil && c.Version != *patch.ExpectedVersion {
		return nil, ErrVersionConflict
	}

	now := time.Now().UTC()
	if patch.Priority != nil {
		c.Priority = *patch.Priority
	}
	if patch.AssignedActorID != nil {
		c.AssignedActorID = *patch.AssignedActorID
	}
	if patch.ActorType != nil {
		c.ActorType = *patch.ActorType
	}
	if patch.Status != nil {
		nextStatus := strings.TrimSpace(*patch.Status)
		if nextStatus == StatusPendingCustomer && c.SLAPausedAt == nil {
			ts := now
			c.SLAPausedAt = &ts
		} else if nextStatus != StatusPendingCustomer && c.SLAPausedAt != nil {
			pausedDur := now.Sub(*c.SLAPausedAt)
			if pausedDur > 0 {
				c.SLADueAt = c.SLADueAt.Add(pausedDur)
			}
			c.SLAPausedAt = nil
		}
		c.Status = nextStatus
	}
	c.Version++
	c.UpdatedAt = now

	out := *c
	out.Notes = append([]PaneNote(nil), c.Notes...)
	return &out, nil
}

// BulkReassign assigns multiple cases in a tenant to a target actor.
func (s *Store) BulkReassign(_ context.Context, tenantID string, caseIDs []string, assigneeID, actorType string) (int, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(assigneeID) == "" {
		return 0, errors.New("tenant ID and assignee ID are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	updated := 0
	for _, id := range caseIDs {
		c, ok := s.cases[id]
		if !ok || c.TenantID != tenantID {
			continue
		}
		c.AssignedActorID = assigneeID
		if actorType != "" {
			c.ActorType = actorType
		}
		c.Version++
		c.UpdatedAt = now
		updated++
	}
	return updated, nil
}

// EvaluateSLATiers returns alerts for active cases at 75%, 90%, or 100% SLA elapsed.
func (s *Store) EvaluateSLATiers(tenantID string, now time.Time) []SLATierAlert {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var alerts []SLATierAlert
	for _, c := range s.cases {
		if c.TenantID != tenantID || c.Status == StatusResolved || c.SLAPausedAt != nil {
			continue
		}
		total := c.SLADueAt.Sub(c.CreatedAt)
		if total <= 0 {
			continue
		}
		pct := float64(now.UTC().Sub(c.CreatedAt)) / float64(total) * 100.0
		var tier string
		switch {
		case pct >= 100.0:
			tier = "breach_100"
		case pct >= 90.0:
			tier = "supervisor_90"
		case pct >= 75.0:
			tier = "warn_75"
		default:
			continue
		}
		alerts = append(alerts, SLATierAlert{
			CaseID:         c.ID,
			TenantID:       c.TenantID,
			Tier:           tier,
			PercentElapsed: pct,
			DueAt:          c.SLADueAt,
		})
	}
	sort.Slice(alerts, func(i, j int) bool {
		return alerts[i].CaseID < alerts[j].CaseID
	})
	return alerts
}

// AddNote appends a note to a specific UI pane on the case.
func (s *Store) AddNote(_ context.Context, tenantID, caseID string, note PaneNote) error {
	if note.Pane != "" && !isValidPane(note.Pane) {
		return errors.New("Pane must be timeline, context, soap, handoff, or side_conversation.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cases[caseID]
	if !ok || c.TenantID != tenantID {
		return errors.New("case not found")
	}
	if note.ExpectedVersion != nil && c.Version != *note.ExpectedVersion {
		return ErrVersionConflict
	}
	if note.CreatedAt.IsZero() {
		note.CreatedAt = time.Now().UTC()
	}
	if len(c.Notes) >= maxNotesPerCase {
		copy(c.Notes, c.Notes[1:])
		c.Notes[len(c.Notes)-1] = note
	} else {
		c.Notes = append(c.Notes, note)
	}
	c.Version++
	c.UpdatedAt = note.CreatedAt
	return nil
}

func isValidPane(pane string) bool {
	switch pane {
	case "timeline", "context", "soap", "handoff", "side_conversation":
		return true
	default:
		return false
	}
}

// MergeCases merges sourceIDs into targetID, consolidating notes and resolving sources.
func (s *Store) MergeCases(_ context.Context, tenantID, targetID string, sourceIDs []string) (*Case, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(targetID) == "" || len(sourceIDs) == 0 {
		return nil, errors.New("Tenant ID, target case ID, and source IDs are required.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	target, ok := s.cases[targetID]
	if !ok || target.TenantID != tenantID {
		return nil, errors.New("Target case not found.")
	}

	sources := make([]*Case, 0, len(sourceIDs))
	for _, srcID := range sourceIDs {
		if srcID == targetID {
			continue
		}
		src, exists := s.cases[srcID]
		if !exists || src.TenantID != tenantID {
			return nil, errors.New("Source case not found.")
		}
		sources = append(sources, src)
	}

	now := time.Now().UTC()
	for _, src := range sources {
		target.Notes = append(target.Notes, src.Notes...)
		target.Notes = append(target.Notes, PaneNote{
			ID:        "merge-" + src.ID,
			Pane:      "timeline",
			Body:      "Merged case " + src.ID + " into " + targetID + ".",
			CreatedAt: now,
		})
		src.Status = StatusResolved
		src.Version++
		src.UpdatedAt = now
	}
	sort.SliceStable(target.Notes, func(i, j int) bool {
		return target.Notes[i].CreatedAt.Before(target.Notes[j].CreatedAt)
	})
	if len(target.Notes) > maxNotesPerCase {
		target.Notes = append([]PaneNote(nil), target.Notes[len(target.Notes)-maxNotesPerCase:]...)
	}
	target.Version++
	target.UpdatedAt = now

	out := *target
	out.Notes = append([]PaneNote(nil), target.Notes...)
	return &out, nil
}

// SplitCase moves selected notes from sourceID into a newly created case.
func (s *Store) SplitCase(_ context.Context, tenantID, sourceID, newCaseID, newTitle string, noteIDs []string) (*Case, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(sourceID) == "" || strings.TrimSpace(newCaseID) == "" {
		return nil, errors.New("Tenant ID, source ID, and new case ID are required.")
	}
	if len(noteIDs) == 0 {
		return nil, errors.New("At least one note ID is required to split a case.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	src, ok := s.cases[sourceID]
	if !ok || src.TenantID != tenantID {
		return nil, errors.New("Source case not found.")
	}
	if _, exists := s.cases[newCaseID]; exists {
		return nil, errors.New("New case ID already exists.")
	}

	moveSet := make(map[string]struct{}, len(noteIDs))
	for _, id := range noteIDs {
		moveSet[id] = struct{}{}
	}
	moved := make([]PaneNote, 0, len(noteIDs))
	kept := make([]PaneNote, 0, len(src.Notes))
	for _, n := range src.Notes {
		if _, hit := moveSet[n.ID]; hit {
			moved = append(moved, n)
		} else {
			kept = append(kept, n)
		}
	}
	if len(moved) == 0 {
		return nil, errors.New("No matching notes found to split.")
	}

	now := time.Now().UTC()
	title := strings.TrimSpace(newTitle)
	if title == "" {
		title = src.Title + " (Split)"
	}
	created := &Case{
		ID:            newCaseID,
		TenantID:      tenantID,
		SubjectRef:    src.SubjectRef,
		Title:         title,
		Status:        StatusOpen,
		Priority:      src.Priority,
		SkillTag:      src.SkillTag,
		Language:      src.Language,
		SLADueAt:      now.Add(4 * time.Hour),
		Mode:          src.Mode,
		TerritoryCode: src.TerritoryCode,
		StoreGLN:      src.StoreGLN,
		ColdChainCert: src.ColdChainCert,
		Notes:         moved,
		Version:       1,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	s.cases[newCaseID] = created
	src.Notes = kept
	src.Version++
	src.UpdatedAt = now

	out := *created
	out.Notes = append([]PaneNote(nil), created.Notes...)
	return &out, nil
}

// PauseSLA pauses the SLA timer when a case enters pending_customer.
func (s *Store) PauseSLA(caseID string, now time.Time) error {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cases[caseID]
	if !ok {
		return errors.New("case not found")
	}
	if c.SLAPausedAt != nil {
		return nil
	}
	ts := now.UTC()
	c.Status = StatusPendingCustomer
	c.SLAPausedAt = &ts
	c.Version++
	c.UpdatedAt = ts
	return nil
}

// ResumeSLA shifts the SLA deadline forward by the paused duration.
func (s *Store) ResumeSLA(caseID, nextStatus string, now time.Time) error {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if nextStatus == "" || nextStatus == StatusPendingCustomer {
		nextStatus = StatusInProgress
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cases[caseID]
	if !ok {
		return errors.New("case not found")
	}
	if c.SLAPausedAt != nil {
		pausedDur := now.UTC().Sub(*c.SLAPausedAt)
		if pausedDur > 0 {
			c.SLADueAt = c.SLADueAt.Add(pausedDur)
		}
		c.SLAPausedAt = nil
	}
	c.Status = nextStatus
	c.Version++
	c.UpdatedAt = now.UTC()
	return nil
}

// RouteCase selects the least-loaded on-shift agent matching skill and language.
func RouteCase(_ context.Context, c *Case, agents []AgentProfile, now time.Time) (*AgentProfile, error) {
	if c == nil {
		return nil, errors.New("case is nil")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var best *AgentProfile
	for i := range agents {
		a := &agents[i]
		if !a.OnShift || !a.Shift.Contains(now) {
			continue
		}
		if a.MaxCases > 0 && a.ActiveCases >= a.MaxCases {
			continue
		}
		if c.SkillTag != "" && !containsFold(a.Skills, c.SkillTag) {
			continue
		}
		if c.Language != "" && !containsFold(a.Languages, c.Language) {
			continue
		}
		if c.TerritoryCode != "" && !strings.EqualFold(strings.TrimSpace(a.TerritoryCode), strings.TrimSpace(c.TerritoryCode)) {
			continue
		}
		if c.ColdChainCert && !a.ColdChainCert {
			continue
		}
		if best == nil || a.ActiveCases < best.ActiveCases {
			best = a
		}
	}
	if best == nil {
		return nil, errors.New("no eligible agent matches skill, language, and shift")
	}

	c.AssignedActorID = best.ID
	if best.ActorType != "" {
		c.ActorType = best.ActorType
	}
	return best, nil
}

func containsFold(list []string, target string) bool {
	return slices.ContainsFunc(list, func(item string) bool {
		return strings.EqualFold(strings.TrimSpace(item), strings.TrimSpace(target))
	})
}
