// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package cases

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSplitPaneStoreAndSmartSLA(t *testing.T) {
	ctx := context.Background()
	st := NewStore()
	base := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)

	c, err := st.Create(ctx, Case{
		ID:         "case-1",
		TenantID:   "tenant-1",
		SubjectRef: "subj-1",
		Title:      "Billing question",
		SkillTag:   "billing",
		Language:   "it",
		SLADueAt:   base.Add(2 * time.Hour),
		Mode:       "standard",
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := st.AddNote(ctx, "tenant-1", c.ID, PaneNote{
		ID:       "n1",
		Pane:     "timeline",
		AuthorID: "agent-1",
		Body:     "Asked customer for invoice ID.",
	}); err != nil {
		t.Fatalf("AddNote failed: %v", err)
	}

	if err := st.PauseSLA(c.ID, base.Add(30*time.Minute)); err != nil {
		t.Fatalf("PauseSLA failed: %v", err)
	}
	pausedCase, _ := st.Get(ctx, "tenant-1", c.ID)
	if pausedCase.Status != StatusPendingCustomer || pausedCase.SLAPausedAt == nil {
		t.Fatalf("expected pending_customer with SLAPausedAt set: %+v", pausedCase)
	}

	// Customer replies 45 minutes later; SLA deadline should extend by 45 minutes.
	if err := st.ResumeSLA(c.ID, StatusInProgress, base.Add(75*time.Minute)); err != nil {
		t.Fatalf("ResumeSLA failed: %v", err)
	}
	resumed, _ := st.Get(ctx, "tenant-1", c.ID)
	wantDue := base.Add(2*time.Hour + 45*time.Minute)
	if !resumed.SLADueAt.Equal(wantDue) || resumed.SLAPausedAt != nil {
		t.Fatalf("expected SLADueAt=%v, got=%v", wantDue, resumed.SLADueAt)
	}
}

func TestRouteCaseAndShiftAdherence(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC) // 600th minute of day.

	agents := []AgentProfile{
		{
			ID:          "agent-off",
			ActorType:   "HUMAN",
			Skills:      []string{"clinical"},
			Languages:   []string{"en", "it"},
			Shift:       ShiftWindow{StartMinute: 480, EndMinute: 960},
			OnShift:     false,
			ActiveCases: 0,
			MaxCases:    5,
		},
		{
			ID:          "agent-busy",
			ActorType:   "HUMAN",
			Skills:      []string{"clinical"},
			Languages:   []string{"it"},
			Shift:       ShiftWindow{StartMinute: 480, EndMinute: 960},
			OnShift:     true,
			ActiveCases: 4,
			MaxCases:    5,
		},
		{
			ID:          "agent-best",
			ActorType:   "HUMAN",
			Skills:      []string{"clinical"},
			Languages:   []string{"en", "it"},
			Shift:       ShiftWindow{StartMinute: 480, EndMinute: 960},
			OnShift:     true,
			ActiveCases: 1,
			MaxCases:    5,
		},
	}

	adh := CheckShiftAdherence(agents[0], now)
	if adh.Adherent {
		t.Fatal("expected agent-off to be non-adherent during scheduled shift")
	}

	c := &Case{ID: "c-2", TenantID: "t1", SkillTag: "clinical", Language: "it"}
	picked, err := RouteCase(ctx, c, agents, now)
	if err != nil {
		t.Fatalf("RouteCase failed: %v", err)
	}
	if picked.ID != "agent-best" || c.AssignedActorID != "agent-best" {
		t.Fatalf("expected agent-best, got %+v", picked)
	}
}

func TestListPagedUpdateSLATiersAndBulkReassign(t *testing.T) {
	ctx := context.Background()
	st := NewStore()
	base := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)

	for _, id := range []string{"c1", "c2", "c3"} {
		_, err := st.Create(ctx, Case{
			ID:        id,
			TenantID:  "t1",
			Status:    StatusOpen,
			CreatedAt: base,
			SLADueAt:  base.Add(100 * time.Minute),
		})
		if err != nil {
			t.Fatalf("Create(%s) failed: %v", id, err)
		}
	}

	page, total := st.ListPaged(ctx, "t1", StatusOpen, 1, 2)
	if total != 3 || len(page) != 2 || page[0].ID != "c2" || page[1].ID != "c3" {
		t.Fatalf("unexpected ListPaged result: total=%d page=%+v", total, page)
	}

	// Test Update auto-pausing SLA on pending_customer and resuming on in_progress.
	pending := StatusPendingCustomer
	patched, err := st.Update(ctx, "t1", "c1", CasePatch{Status: &pending})
	if err != nil || patched.SLAPausedAt == nil {
		t.Fatalf("expected SLAPausedAt set on Update: %+v err=%v", patched, err)
	}
	inProg := StatusInProgress
	resumed, err := st.Update(ctx, "t1", "c1", CasePatch{Status: &inProg})
	if err != nil || resumed.SLAPausedAt != nil {
		t.Fatalf("expected SLAPausedAt cleared on resume: %+v err=%v", resumed, err)
	}

	// Test handoff note and 500-note cap.
	if err := st.AddNote(ctx, "t1", "c1", PaneNote{ID: "h1", Pane: "handoff", Body: "Shift handoff"}); err != nil {
		t.Fatalf("handoff AddNote failed: %v", err)
	}
	for i := 0; i < 510; i++ {
		_ = st.AddNote(ctx, "t1", "c2", PaneNote{ID: "n", Pane: "timeline", Body: "entry"})
	}
	c2, _ := st.Get(ctx, "t1", "c2")
	if len(c2.Notes) != maxNotesPerCase {
		t.Fatalf("expected notes capped at %d, got %d", maxNotesPerCase, len(c2.Notes))
	}

	// EvaluateSLATiers at 80% elapsed on c2/c3 (c1 has slightly shifted due date).
	alerts := st.EvaluateSLATiers("t1", base.Add(80*time.Minute))
	if len(alerts) == 0 || alerts[0].Tier != "warn_75" {
		t.Fatalf("expected warn_75 alert, got %+v", alerts)
	}
	alerts90 := st.EvaluateSLATiers("t1", base.Add(92*time.Minute))
	found90 := false
	for _, a := range alerts90 {
		if a.CaseID == "c2" && a.Tier == "supervisor_90" {
			found90 = true
		}
	}
	if !found90 {
		t.Fatalf("expected supervisor_90 alert for c2, got %+v", alerts90)
	}

	// BulkReassign.
	n, err := st.BulkReassign(ctx, "t1", []string{"c1", "c2"}, "agent-99", "HUMAN")
	if err != nil || n != 2 {
		t.Fatalf("BulkReassign failed: n=%d err=%v", n, err)
	}
	c1, _ := st.Get(ctx, "t1", "c1")
	if c1.AssignedActorID != "agent-99" {
		t.Fatalf("expected c1 assigned to agent-99, got %q", c1.AssignedActorID)
	}
}

func TestTerritoryAndColdChainRouting(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	agents := []AgentProfile{
		{
			ID:            "rep-wrong-terr",
			ActorType:     "HUMAN",
			Skills:        []string{"pharma"},
			Languages:     []string{"en"},
			TerritoryCode: "IT-SOUTH",
			ColdChainCert: true,
			Shift:         ShiftWindow{StartMinute: 480, EndMinute: 960},
			OnShift:       true,
			MaxCases:      5,
		},
		{
			ID:            "rep-no-coldchain",
			ActorType:     "HUMAN",
			Skills:        []string{"pharma"},
			Languages:     []string{"en"},
			TerritoryCode: "IT-NORTH",
			ColdChainCert: false,
			Shift:         ShiftWindow{StartMinute: 480, EndMinute: 960},
			OnShift:       true,
			MaxCases:      5,
		},
		{
			ID:            "rep-qualified",
			ActorType:     "HUMAN",
			Skills:        []string{"pharma"},
			Languages:     []string{"en"},
			TerritoryCode: "IT-NORTH",
			ColdChainCert: true,
			Shift:         ShiftWindow{StartMinute: 480, EndMinute: 960},
			OnShift:       true,
			ActiveCases:   1,
			MaxCases:      5,
		},
	}

	c := &Case{
		ID:            "pharma-1",
		TenantID:      "t1",
		SkillTag:      "pharma",
		Language:      "en",
		TerritoryCode: "IT-NORTH",
		StoreGLN:      "8012345000012",
		ColdChainCert: true,
	}
	picked, err := RouteCase(ctx, c, agents, now)
	if err != nil {
		t.Fatalf("RouteCase failed: %v", err)
	}
	if picked.ID != "rep-qualified" {
		t.Fatalf("expected rep-qualified, got %q", picked.ID)
	}
}

func TestOptimisticLockingSideConversationBusinessCalendarMergeSplit(t *testing.T) {
	ctx := context.Background()
	st := NewStore()

	c1, err := st.Create(ctx, Case{ID: "m1", TenantID: "t1", Title: "Primary"})
	if err != nil || c1.Version != 1 {
		t.Fatalf("Create m1 failed: c1=%+v err=%v", c1, err)
	}
	c2, err := st.Create(ctx, Case{ID: "m2", TenantID: "t1", Title: "Duplicate"})
	if err != nil {
		t.Fatalf("Create m2 failed: %v", err)
	}

	// Side conversation note with expected version 1 -> bumps to 2.
	v1 := uint64(1)
	if err := st.AddNote(ctx, "t1", "m1", PaneNote{
		ID:              "sc-1",
		Pane:            "side_conversation",
		Body:            "Checked with airline desk.",
		ExpectedVersion: &v1,
	}); err != nil {
		t.Fatalf("AddNote side_conversation failed: %v", err)
	}

	// Stale expected version in AddNote and Update must return ErrVersionConflict.
	if err := st.AddNote(ctx, "t1", "m1", PaneNote{
		ID:              "sc-stale",
		Pane:            "timeline",
		Body:            "Stale",
		ExpectedVersion: &v1,
	}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict in AddNote, got %v", err)
	}
	prio := "high"
	if _, err := st.Update(ctx, "t1", "m1", CasePatch{Priority: &prio, ExpectedVersion: &v1}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict in Update, got %v", err)
	}

	v2 := uint64(2)
	updated, err := st.Update(ctx, "t1", "m1", CasePatch{Priority: &prio, ExpectedVersion: &v2})
	if err != nil || updated.Version != 3 {
		t.Fatalf("Update with v2 failed: updated=%+v err=%v", updated, err)
	}

	// Add notes to m2 and merge m2 into m1.
	_ = st.AddNote(ctx, "t1", c2.ID, PaneNote{ID: "n-m2", Pane: "timeline", Body: "Extra context"})
	merged, err := st.MergeCases(ctx, "t1", "m1", []string{"m2"})
	if err != nil {
		t.Fatalf("MergeCases failed: %v", err)
	}
	if len(merged.Notes) < 3 {
		t.Fatalf("expected merged notes >= 3, got %d", len(merged.Notes))
	}
	m2After, _ := st.Get(ctx, "t1", "m2")
	if m2After.Status != StatusResolved {
		t.Fatalf("expected m2 resolved after merge, got %q", m2After.Status)
	}

	// Split n-m2 out of m1 into m3.
	split, err := st.SplitCase(ctx, "t1", "m1", "m3", "Follow-up", []string{"n-m2"})
	if err != nil {
		t.Fatalf("SplitCase failed: %v", err)
	}
	if split.ID != "m3" || len(split.Notes) != 1 || split.Notes[0].ID != "n-m2" {
		t.Fatalf("unexpected split case: %+v", split)
	}

	// BusinessMinutesDue: Friday 16:30 UTC + 90 business minutes (9-17 Mon-Fri) -> Monday 10:00 UTC.
	cal := BusinessCalendar{Timezone: "UTC", StartHour: 9, EndHour: 17}
	fri := time.Date(2026, 6, 5, 16, 30, 0, 0, time.UTC) // Friday
	due, err := BusinessMinutesDue(fri, 90, cal)
	if err != nil {
		t.Fatalf("BusinessMinutesDue failed: %v", err)
	}
	want := time.Date(2026, 6, 8, 10, 0, 0, 0, time.UTC) // Monday
	if !due.Equal(want) {
		t.Fatalf("expected %v, got %v", want, due)
	}
}
