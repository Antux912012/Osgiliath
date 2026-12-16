// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package clinical

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFHIRAndMinimumNecessaryRBAC(t *testing.T) {
	var alerted bool
	bg := NewBreakGlassManager(func(a PrivacyOfficerAlert) { alerted = true })
	store := NewFHIRStore(32, bg)

	err := store.Put("Observation", map[string]any{
		"resourceType": "Observation",
		"id":           "obs-1",
		"status":       "final",
		"code":         map[string]any{"text": "BP"},
		"subject":      map[string]any{"reference": "Patient/p1"},
	})
	if err != nil {
		t.Fatalf("Put Observation failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/fhir/r4/Observation/obs-1", nil)
	req.Header.Set("X-Role", "receptionist")
	rec := httptest.NewRecorder()
	store.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for receptionist on Observation, got %d", rec.Code)
	}

	reqBot := httptest.NewRequest(http.MethodGet, "/fhir/r4/Observation/obs-1", nil)
	reqBot.Header.Set("X-Role", "scheduling_bot")
	recBot := httptest.NewRecorder()
	store.ServeHTTP(recBot, reqBot)
	if recBot.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for scheduling_bot on Observation, got %d", recBot.Code)
	}

	tok, err := bg.Activate("dr-smith", "p1", "Emergency cardiac triage", 15*time.Minute)
	if err != nil || !alerted {
		t.Fatalf("Break-glass failed: err=%v alerted=%v", err, alerted)
	}
	reqBG := httptest.NewRequest(http.MethodGet, "/fhir/r4/Observation/obs-1", nil)
	reqBG.Header.Set("X-Role", "receptionist")
	reqBG.Header.Set("X-Break-Glass-Token", tok.Token)
	recBG := httptest.NewRecorder()
	store.ServeHTTP(recBG, reqBG)
	if recBG.Code != http.StatusOK {
		t.Fatalf("expected 200 with break-glass token, got %d", recBG.Code)
	}
}

func TestMultiResourceScheduler(t *testing.T) {
	sched := NewMultiResourceScheduler()
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(30 * time.Minute)

	if _, err := sched.Book("b1", "p1", []string{"dr-1", "room-1"}, t0, t1); err != nil {
		t.Fatalf("initial book failed: %v", err)
	}
	if _, err := sched.Book("b2", "p2", []string{"dr-2", "room-1"}, t0, t1); err == nil {
		t.Fatal("expected conflict on shared room-1")
	}
}

func TestExportSafeHarborNDJSON(t *testing.T) {
	records := []map[string]any{
		{
			"resourceType": "Patient",
			"id":           "p1",
			"name":         []string{"Jane Doe"},
			"birthDate":    "1930-05-12",
			"telecom":      "555-123-4567",
			"note":         "Reach at jane@example.com or 10.0.0.1",
		},
	}
	var buf bytes.Buffer
	n, err := ExportSafeHarborNDJSON(context.Background(), records, &buf)
	if err != nil || n != 1 {
		t.Fatalf("ExportSafeHarborNDJSON failed: n=%d err=%v", n, err)
	}
	out := buf.String()
	if strings.Contains(out, "Jane Doe") || strings.Contains(out, "jane@example.com") || strings.Contains(out, "1930-05-12") {
		t.Fatalf("Safe Harbor identifiers leaked: %s", out)
	}
	if !strings.Contains(out, `"birthYear":"90+"`) {
		t.Fatalf("expected 90+ age generalization: %s", out)
	}
}

func TestFHIRClinicalPharmaSchedulingTypes(t *testing.T) {
	store := NewFHIRStore(16, nil)
	resources := []map[string]any{
		{"resourceType": "MedicationRequest", "id": "mr-1", "status": "active", "subject": map[string]any{"reference": "Patient/p1"}},
		{"resourceType": "AllergyIntolerance", "id": "ai-1", "patient": map[string]any{"reference": "Patient/p1"}},
		{"resourceType": "Schedule", "id": "sch-1", "actor": []any{map[string]any{"reference": "Practitioner/pr1"}}},
		{"resourceType": "Slot", "id": "slot-1", "schedule": map[string]any{"reference": "Schedule/sch-1"}, "status": "free", "start": "2026-12-17T09:00:00Z", "end": "2026-12-17T09:30:00Z"},
	}
	for _, res := range resources {
		rt := res["resourceType"].(string)
		if err := store.Put(rt, res); err != nil {
			t.Fatalf("Put %s failed: %v", rt, err)
		}
		req := httptest.NewRequest(http.MethodGet, "/fhir/r4/"+rt+"/"+res["id"].(string), nil)
		rec := httptest.NewRecorder()
		store.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", rt, rec.Code)
		}
	}
}
