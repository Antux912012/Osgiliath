// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package marketing

import "testing"

func TestCampaignLifecycleAndOptIn(t *testing.T) {
	mgr := NewCampaignManager(10)

	c, err := mgr.Create(Campaign{
		TenantID:      "t-1",
		Name:          "Spring Promo",
		Channel:       "whatsapp",
		Segment:       "vip",
		UTMSource:     "whatsapp",
		UTMCampaign:   "spring_2026",
		VariantA:      "Hello A",
		VariantB:      "Hello B",
		OptInRequired: true,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if c.Status != StatusDraft {
		t.Fatalf("expected draft status, got %s", c.Status)
	}

	// Launching without opt-in verification must fail.
	if err := mgr.Launch(c.ID, false); err == nil {
		t.Fatal("expected opt-in consent error")
	}

	if err := mgr.Launch(c.ID, true); err != nil {
		t.Fatalf("Launch failed: %v", err)
	}

	if err := mgr.RecordSent(c.ID, 100); err != nil {
		t.Fatalf("RecordSent failed: %v", err)
	}
	if err := mgr.RecordConversion(c.ID); err != nil {
		t.Fatalf("RecordConversion failed: %v", err)
	}

	if err := mgr.Pause(c.ID); err != nil {
		t.Fatalf("Pause failed: %v", err)
	}

	stats, err := mgr.Stats(c.ID)
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.Status != StatusPaused || stats.SentCount != 100 || stats.ConvertedCount != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.ConversionRate != 0.01 {
		t.Fatalf("expected conversion rate 0.01, got %v", stats.ConversionRate)
	}

	// Relaunch after pause and complete.
	if err := mgr.Launch(c.ID, true); err != nil {
		t.Fatalf("relaunch failed: %v", err)
	}
	if err := mgr.Complete(c.ID); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if err := mgr.Launch(c.ID, true); err == nil {
		t.Fatal("expected error launching completed campaign")
	}
}

func TestCampaignListAndCapacityBound(t *testing.T) {
	mgr := NewCampaignManager(2)

	if _, err := mgr.Create(Campaign{TenantID: "t-1", Name: "C1", Channel: "email"}); err != nil {
		t.Fatalf("Create C1 failed: %v", err)
	}
	if _, err := mgr.Create(Campaign{TenantID: "t-2", Name: "C2", Channel: "sms"}); err != nil {
		t.Fatalf("Create C2 failed: %v", err)
	}
	if _, err := mgr.Create(Campaign{TenantID: "t-1", Name: "C3", Channel: "email"}); err == nil {
		t.Fatal("expected capacity limit error")
	}

	t1 := mgr.List("t-1")
	if len(t1) != 1 || t1[0].Name != "C1" {
		t.Fatalf("unexpected tenant t-1 list: %+v", t1)
	}
}
