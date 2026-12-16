// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package pipeline

import (
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TrackType selects Sales Kanban or Care Pathway workflow.
type TrackType string

const (
	TrackSales       TrackType = "sales"
	TrackCarePathway TrackType = "care_pathway"
	maxBoardItems              = 50000
)

// Stage represents a column in a Sales Kanban or Care Pathway board.
type Stage struct {
	ID    string
	Name  string
	Order int
	Track TrackType
}

// Item represents a deal or care pathway card.
type Item struct {
	ID              string
	TenantID        string
	AccountID       string
	OrgParentID     string
	Title           string
	Email           string
	Phone           string
	StageID         string
	Track           TrackType
	BatchID         string
	ArrCents        int64
	MrrCents        int64
	RenewalAt       time.Time
	HealthScore     int
	AssignedAgentID string
	Notes           string
	// SMB/Indie Sales fields.
	QuoteCents     int64
	CostCents      int64
	MarginBps      int
	CommissionBps  int
	NextFollowUpAt *time.Time
	// Pharma/Distribution fields.
	LotNumber       string
	GTIN            string
	ExpiryAt        *time.Time
	QuarantineState string // "" | "quarantine" | "released" | "recalled"
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// DuplicateMatch records a skipped CSV row and the item it matched.
type DuplicateMatch struct {
	RowNumber int
	RowTitle  string
	RowEmail  string
	MatchedID string
	Reason    string
	Candidate Item
}

// Scorecard summarizes tenant revenue, SLA state, and agent load.
type Scorecard struct {
	TenantID        string
	TotalItems      int
	TotalArrCents   int64
	TotalMrrCents   int64
	SLAOk           int
	SLAPaused       int
	SLABreach       int
	AgentActiveLoad map[string]int
}

// ImportResult summarizes a CSV batch import.
type ImportResult struct {
	BatchID        string
	ImportedCount  int
	DuplicateCount int
	Duplicates     []DuplicateMatch
}

// Board manages pipeline stages, items, CSV imports, and batch rollbacks.
type Board struct {
	mu         sync.RWMutex
	stages     map[string]Stage
	items      map[string]Item
	duplicates map[string][]DuplicateMatch
}

// NewBoard initializes a Board with default Sales and Care Pathway stages.
func NewBoard() *Board {
	b := &Board{
		stages:     make(map[string]Stage),
		items:      make(map[string]Item),
		duplicates: make(map[string][]DuplicateMatch),
	}
	defaults := []Stage{
		{ID: "lead", Name: "Lead", Order: 1, Track: TrackSales},
		{ID: "qualified", Name: "Qualified", Order: 2, Track: TrackSales},
		{ID: "proposal", Name: "Proposal", Order: 3, Track: TrackSales},
		{ID: "closed_won", Name: "Closed Won", Order: 4, Track: TrackSales},
		{ID: "intake", Name: "Intake", Order: 1, Track: TrackCarePathway},
		{ID: "triage", Name: "Triage", Order: 2, Track: TrackCarePathway},
		{ID: "treatment", Name: "Treatment", Order: 3, Track: TrackCarePathway},
		{ID: "discharge", Name: "Discharge", Order: 4, Track: TrackCarePathway},
	}
	for _, s := range defaults {
		b.stages[s.ID] = s
	}
	return b
}

// AddItem inserts a single pipeline item.
func (b *Board) AddItem(_ context.Context, item Item) (Item, error) {
	if strings.TrimSpace(item.TenantID) == "" || strings.TrimSpace(item.Title) == "" {
		return Item{}, errors.New("tenantID and title are required")
	}
	if item.ID == "" {
		item.ID = newID("itm")
	}
	if item.StageID == "" {
		item.StageID = defaultStageForTrack(item.Track)
	}
	now := time.Now().UTC()
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	item.UpdatedAt = now

	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) >= maxBoardItems {
		return Item{}, errors.New("pipeline board reached item capacity limit")
	}
	if _, ok := b.stages[item.StageID]; !ok {
		return Item{}, errors.New("unknown stage ID")
	}
	b.items[item.ID] = item
	return item, nil
}

// MoveStage transitions an item to a target stage.
func (b *Board) MoveStage(_ context.Context, tenantID, itemID, targetStageID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, ok := b.stages[targetStageID]
	if !ok {
		return errors.New("target stage not found")
	}
	item, ok := b.items[itemID]
	if !ok || item.TenantID != tenantID {
		return errors.New("pipeline item not found")
	}
	item.StageID = st.ID
	item.Track = st.Track
	item.UpdatedAt = time.Now().UTC()
	b.items[itemID] = item
	return nil
}

// ListByStage returns all items for a tenant in a given stage.
func (b *Board) ListByStage(_ context.Context, tenantID, stageID string) []Item {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var out []Item
	for _, it := range b.items {
		if it.TenantID == tenantID && it.StageID == stageID {
			out = append(out, it)
		}
	}
	return out
}

// ImportCSV streams CSV rows, detects fuzzy duplicates against a snapshot, and tags items with a BatchID.
func (b *Board) ImportCSV(ctx context.Context, tenantID string, track TrackType, r io.Reader) (*ImportResult, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, errors.New("tenantID is required")
	}
	cr := csv.NewReader(r)
	cr.ReuseRecord = true

	header, err := cr.Read()
	if err != nil {
		return nil, errors.New("CSV header is missing")
	}
	colIdx := mapHeader(header)
	batchID := newID("batch")
	res := &ImportResult{BatchID: batchID}

	// Snapshot existing tenant items under RLock so Levenshtein runs lock-free.
	b.mu.RLock()
	snapshot := make([]Item, 0, len(b.items))
	for _, it := range b.items {
		if it.TenantID == tenantID {
			snapshot = append(snapshot, it)
		}
	}
	b.mu.RUnlock()

	accepted := make([]Item, 0, 64)
	rowNum := 1
	for {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		rowNum++

		title := fieldAt(rec, colIdx, "title", "name", "company")
		email := fieldAt(rec, colIdx, "email")
		phone := fieldAt(rec, colIdx, "phone")
		stageID := fieldAt(rec, colIdx, "stage_id", "stage")
		accountID := fieldAt(rec, colIdx, "account_id")
		notes := fieldAt(rec, colIdx, "notes")
		quoteCents := parseCents(fieldAt(rec, colIdx, "value"))
		if stageID == "" {
			stageID = defaultStageForTrack(track)
		}
		if title == "" && email == "" {
			continue
		}

		now := time.Now().UTC()
		candidate := Item{
			ID:         newID("itm"),
			TenantID:   tenantID,
			AccountID:  accountID,
			Title:      title,
			Email:      email,
			Phone:      phone,
			StageID:    stageID,
			Track:      track,
			BatchID:    batchID,
			Notes:      notes,
			QuoteCents: quoteCents,
			CreatedAt:  now,
			UpdatedAt:  now,
		}

		if dupID, reason := findFuzzyDuplicateInSlice(snapshot, title, email, phone); dupID != "" {
			res.DuplicateCount++
			res.Duplicates = append(res.Duplicates, DuplicateMatch{
				RowNumber: rowNum,
				RowTitle:  title,
				RowEmail:  email,
				MatchedID: dupID,
				Reason:    reason,
				Candidate: candidate,
			})
			continue
		}

		snapshot = append(snapshot, candidate)
		accepted = append(accepted, candidate)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	for _, it := range accepted {
		if len(b.items) >= maxBoardItems {
			return nil, errors.New("pipeline board reached item capacity limit")
		}
		b.items[it.ID] = it
		res.ImportedCount++
	}
	if len(res.Duplicates) > 0 {
		b.duplicates[tenantID+"|"+batchID] = append([]DuplicateMatch(nil), res.Duplicates...)
	}
	return res, nil
}

// ResolveDuplicate resolves a stored CSV duplicate using "merge", "overwrite", or "create".
func (b *Board) ResolveDuplicate(_ context.Context, tenantID, batchID, matchID, action string) error {
	act := strings.ToLower(strings.TrimSpace(action))
	if act != "merge" && act != "overwrite" && act != "create" {
		return errors.New("action must be merge, overwrite, or create")
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	key := tenantID + "|" + batchID
	dups := b.duplicates[key]
	idx := -1
	for i, d := range dups {
		if d.MatchedID == matchID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("duplicate record not found")
	}

	cand := dups[idx].Candidate
	now := time.Now().UTC()

	switch act {
	case "merge":
		existing, ok := b.items[matchID]
		if !ok || existing.TenantID != tenantID {
			return errors.New("matched item not found")
		}
		if existing.Email == "" {
			existing.Email = cand.Email
		}
		if existing.Phone == "" {
			existing.Phone = cand.Phone
		}
		if existing.AccountID == "" {
			existing.AccountID = cand.AccountID
		}
		existing.UpdatedAt = now
		b.items[matchID] = existing
	case "overwrite":
		existing, ok := b.items[matchID]
		if !ok || existing.TenantID != tenantID {
			return errors.New("matched item not found")
		}
		cand.ID = existing.ID
		cand.TenantID = existing.TenantID
		cand.CreatedAt = existing.CreatedAt
		cand.UpdatedAt = now
		b.items[matchID] = cand
	case "create":
		if len(b.items) >= maxBoardItems {
			return errors.New("pipeline board reached item capacity limit")
		}
		if cand.ID == "" {
			cand.ID = newID("itm")
		}
		cand.UpdatedAt = now
		b.items[cand.ID] = cand
	}

	b.duplicates[key] = append(dups[:idx], dups[idx+1:]...)
	if len(b.duplicates[key]) == 0 {
		delete(b.duplicates, key)
	}
	return nil
}

// TenantScorecard returns SLA counts, ARR/MRR totals, and per-agent load for a tenant.
func (b *Board) TenantScorecard(tenantID string) Scorecard {
	sc := Scorecard{
		TenantID:        tenantID,
		AgentActiveLoad: make(map[string]int),
	}
	now := time.Now().UTC()

	b.mu.RLock()
	defer b.mu.RUnlock()

	for _, it := range b.items {
		if it.TenantID != tenantID {
			continue
		}
		sc.TotalItems++
		sc.TotalArrCents += it.ArrCents
		sc.TotalMrrCents += it.MrrCents
		if it.AssignedAgentID != "" {
			sc.AgentActiveLoad[it.AssignedAgentID]++
		}
		switch {
		case it.StageID == "pending_customer":
			sc.SLAPaused++
		case (!it.RenewalAt.IsZero() && now.After(it.RenewalAt)) || (it.HealthScore > 0 && it.HealthScore < 40):
			sc.SLABreach++
		default:
			sc.SLAOk++
		}
	}
	return sc
}

// RollbackBatch removes all items created by batchID in one operation.
func (b *Board) RollbackBatch(_ context.Context, tenantID, batchID string) (int, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(batchID) == "" {
		return 0, errors.New("tenantID and batchID are required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	removed := 0
	for id, it := range b.items {
		if it.TenantID == tenantID && it.BatchID == batchID {
			delete(b.items, id)
			removed++
		}
	}
	return removed, nil
}

func findFuzzyDuplicateInSlice(items []Item, title, email, phone string) (string, string) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	normPhone := normalizeDigits(phone)
	normTitle := strings.ToLower(strings.TrimSpace(title))

	for _, existing := range items {
		if normPhone != "" && normPhone == normalizeDigits(existing.Phone) {
			return existing.ID, "phone_match"
		}
		exEmail := strings.ToLower(strings.TrimSpace(existing.Email))
		if normEmail != "" && exEmail != "" {
			if normEmail == exEmail {
				return existing.ID, "email_exact"
			}
			if levenshtein(normEmail, exEmail) <= 2 {
				return existing.ID, "email_fuzzy"
			}
		}
		exTitle := strings.ToLower(strings.TrimSpace(existing.Title))
		if normTitle != "" && exTitle != "" && levenshtein(normTitle, exTitle) <= 2 {
			return existing.ID, "title_fuzzy"
		}
	}
	return "", ""
}

func defaultStageForTrack(t TrackType) string {
	if t == TrackCarePathway {
		return "intake"
	}
	return "lead"
}

func mapHeader(header []string) map[string]int {
	m := make(map[string]int, len(header))
	for i, h := range header {
		m[strings.ToLower(strings.TrimSpace(h))] = i
	}
	return m
}

func fieldAt(rec []string, cols map[string]int, names ...string) string {
	for _, n := range names {
		if idx, ok := cols[n]; ok && idx < len(rec) {
			return strings.TrimSpace(rec[idx])
		}
	}
	return ""
}

func normalizeDigits(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			sb.WriteByte(s[i])
		}
	}
	return sb.String()
}

// levenshtein computes edit distance with O(min(m,n)) memory.
func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) < len(rb) {
		ra, rb = rb, ra
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

// ValidateOrderLine checks EAN-13/GTIN-14 check digit and minimum order quantity.
func ValidateOrderLine(gtin string, qty, moq int) error {
	if moq <= 0 {
		return errors.New("moq must be positive")
	}
	if qty < moq {
		return errors.New("quantity is below minimum order quantity")
	}
	clean := strings.TrimSpace(gtin)
	if len(clean) != 13 && len(clean) != 14 {
		return errors.New("gtin must be 13 or 14 digits")
	}
	for i := 0; i < len(clean); i++ {
		if clean[i] < '0' || clean[i] > '9' {
			return errors.New("gtin must contain only digits")
		}
	}

	// GS1 Mod-10 check digit: weights 3, 1, 3, 1... from right to left (excluding check digit).
	sum := 0
	weight := 3
	for i := len(clean) - 2; i >= 0; i-- {
		sum += int(clean[i]-'0') * weight
		if weight == 3 {
			weight = 1
		} else {
			weight = 3
		}
	}
	expected := (10 - (sum % 10)) % 10
	actual := int(clean[len(clean)-1] - '0')
	if actual != expected {
		return errors.New("gtin check digit is invalid")
	}
	return nil
}

func parseCents(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return int64(f * 100)
	}
	return 0
}

func newID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}
