// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package pipeline

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBoardStagesImportCSVAndRollback(t *testing.T) {
	ctx := context.Background()
	board := NewBoard()

	csvData := strings.Join([]string{
		"title,email,phone,stage_id",
		"Acme Corp,sales@acme.com,+1-555-0100,lead",
		"Acme Duplicate,sales@acne.com,+1-555-0999,lead",
		"Beta Clinic,care@beta.org,+1-555-0200,qualified",
	}, "\n")

	res, err := board.ImportCSV(ctx, "t1", TrackSales, strings.NewReader(csvData))
	if err != nil {
		t.Fatalf("ImportCSV failed: %v", err)
	}
	if res.ImportedCount != 2 || res.DuplicateCount != 1 {
		t.Fatalf("unexpected import result: %+v", res)
	}
	if res.Duplicates[0].Reason != "email_fuzzy" {
		t.Fatalf("expected email_fuzzy duplicate, got %+v", res.Duplicates[0])
	}

	leads := board.ListByStage(ctx, "t1", "lead")
	if len(leads) != 1 {
		t.Fatalf("expected 1 lead, got %d", len(leads))
	}
	if err := board.MoveStage(ctx, "t1", leads[0].ID, "proposal"); err != nil {
		t.Fatalf("MoveStage failed: %v", err)
	}
	if len(board.ListByStage(ctx, "t1", "proposal")) != 1 {
		t.Fatal("expected item in proposal stage")
	}

	removed, err := board.RollbackBatch(ctx, "t1", res.BatchID)
	if err != nil || removed != 2 {
		t.Fatalf("RollbackBatch failed: removed=%d err=%v", removed, err)
	}
	if len(board.ListByStage(ctx, "t1", "proposal")) != 0 {
		t.Fatal("expected proposal stage to be empty after rollback")
	}
}

func TestRFC5322Threading(t *testing.T) {
	t0 := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	msgs := []EmailMessage{
		{
			MessageID: "<msg-2@mail.test>",
			InReplyTo: "<msg-1@mail.test>",
			Subject:   "Re: Appointment Request",
			SentAt:    t0.Add(5 * time.Minute),
		},
		{
			MessageID: "<msg-1@mail.test>",
			Subject:   "Appointment Request",
			SentAt:    t0,
		},
		{
			MessageID: "<msg-3@mail.test>",
			InReplyTo: "<msg-2@mail.test>",
			Subject:   "Re: Appointment Request",
			SentAt:    t0.Add(10 * time.Minute),
		},
		{
			MessageID: "<other-1@mail.test>",
			Subject:   "Lab Results",
			SentAt:    t0,
		},
	}

	threads := ThreadEmails(msgs)
	if len(threads) != 2 {
		t.Fatalf("expected 2 threads, got %d", len(threads))
	}

	var appt *EmailThread
	for _, th := range threads {
		if th.RootID == "msg-1@mail.test" {
			appt = th
		}
	}
	if appt == nil || len(appt.Messages) != 3 {
		t.Fatalf("expected 3 messages in msg-1 thread, got %+v", appt)
	}
	if appt.Messages[0].MessageID != "msg-1@mail.test" || appt.Messages[2].MessageID != "msg-3@mail.test" {
		t.Fatalf("messages not sorted chronologically: %+v", appt.Messages)
	}
}

func TestResolveDuplicateAndTenantScorecard(t *testing.T) {
	ctx := context.Background()
	board := NewBoard()

	_, err := board.AddItem(ctx, Item{
		ID:              "acc-1",
		TenantID:        "t1",
		AccountID:       "acct-100",
		OrgParentID:     "org-1",
		Title:           "Acme Corp",
		Email:           "sales@acme.com",
		StageID:         "lead",
		Track:           TrackSales,
		ArrCents:        120000,
		MrrCents:        10000,
		HealthScore:     85,
		AssignedAgentID: "agent-1",
	})
	if err != nil {
		t.Fatalf("AddItem failed: %v", err)
	}
	_, err = board.AddItem(ctx, Item{
		ID:              "acc-2",
		TenantID:        "t1",
		Title:           "At Risk Co",
		StageID:         "proposal",
		Track:           TrackSales,
		ArrCents:        60000,
		MrrCents:        5000,
		HealthScore:     25,
		AssignedAgentID: "agent-1",
	})
	if err != nil {
		t.Fatalf("AddItem 2 failed: %v", err)
	}

	csvData := "title,email,phone,stage_id\nAcme Duplicate,sales@acne.com,+15550199,lead\n"
	res, err := board.ImportCSV(ctx, "t1", TrackSales, strings.NewReader(csvData))
	if err != nil || res.DuplicateCount != 1 {
		t.Fatalf("expected 1 duplicate, got res=%+v err=%v", res, err)
	}

	if err := board.ResolveDuplicate(ctx, "t1", res.BatchID, "acc-1", "merge"); err != nil {
		t.Fatalf("ResolveDuplicate(merge) failed: %v", err)
	}

	sc := board.TenantScorecard("t1")
	if sc.TotalItems != 2 || sc.TotalArrCents != 180000 || sc.TotalMrrCents != 15000 {
		t.Fatalf("unexpected scorecard totals: %+v", sc)
	}
	if sc.SLAOk != 1 || sc.SLABreach != 1 || sc.AgentActiveLoad["agent-1"] != 2 {
		t.Fatalf("unexpected scorecard SLA/load: %+v", sc)
	}
}

func TestValidateOrderLineAndIndustryCSV(t *testing.T) {
	if err := ValidateOrderLine("4006381333931", 10, 5); err != nil {
		t.Fatalf("valid EAN-13 failed: %v", err)
	}
	if err := ValidateOrderLine("10012345678902", 6, 6); err != nil {
		t.Fatalf("valid GTIN-14 failed: %v", err)
	}
	if err := ValidateOrderLine("4006381333939", 10, 5); err == nil {
		t.Fatal("expected error for invalid check digit")
	}
	if err := ValidateOrderLine("4006381333931", 2, 5); err == nil {
		t.Fatal("expected error when qty < moq")
	}

	ctx := context.Background()
	board := NewBoard()
	csvData := "company,email,value,notes\nNordic Pharma,orders@nordic.eu,45000,Cold chain\n"
	res, err := board.ImportCSV(ctx, "t2", TrackSales, strings.NewReader(csvData))
	if err != nil || res.ImportedCount != 1 {
		t.Fatalf("ImportCSV with company/value/notes failed: res=%+v err=%v", res, err)
	}
	items := board.ListByStage(ctx, "t2", "lead")
	if len(items) != 1 || items[0].Title != "Nordic Pharma" || items[0].QuoteCents != 45000 || items[0].Notes != "Cold chain" {
		t.Fatalf("unexpected imported item: %+v", items)
	}
}
