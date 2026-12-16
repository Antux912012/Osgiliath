// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package qa

import "testing"

func TestScoreInteractionBPO(t *testing.T) {
	res, err := ScoreInteraction(ScoreRequest{
		InteractionID: "int-1",
		Domain:        "bpo",
		Channel:       "email",
		Transcript:    "Hello, can I verify your date of birth? Your ticket is resolved. Anything else today?",
	})
	if err != nil {
		t.Fatalf("ScoreInteraction failed: %v", err)
	}
	if !res.Passed || res.Score != 100 {
		t.Fatalf("expected 100 pass, got score=%v passed=%v", res.Score, res.Passed)
	}
	if !res.CSAT.ShouldSend || res.CSAT.SurveyType != "NPS" {
		t.Fatalf("unexpected CSAT trigger: %+v", res.CSAT)
	}
}

func TestScoreInteractionClinicalRequiredFail(t *testing.T) {
	res, err := ScoreInteraction(ScoreRequest{
		InteractionID: "int-2",
		Domain:        "clinical",
		Transcript:    "Patient reports pain. We booked an appointment with a clinician.",
	})
	if err != nil {
		t.Fatalf("ScoreInteraction failed: %v", err)
	}
	if res.Passed {
		t.Fatalf("expected failure when required identity/consent checks are missing")
	}
	if res.CSAT.DelaySeconds != 300 {
		t.Fatalf("expected delayed survey for failed QA, got %d", res.CSAT.DelaySeconds)
	}
}

func TestClassifyNPS(t *testing.T) {
	if ClassifyNPS(10) != "promoter" || ClassifyNPS(8) != "passive" || ClassifyNPS(4) != "detractor" {
		t.Fatal("unexpected NPS classification")
	}
}

func TestMetricsTracker(t *testing.T) {
	tr := NewMetricsTracker()
	tr.RecordOutcome("t1", "voice", "bpo", 5, 10, true)
	tr.RecordOutcome("t1", "chat", "bpo", 3, 4, false)

	s := tr.Summary("t1")
	if s.TotalEvaluations != 2 || s.CSATAvg != 4 || s.NPSScore != 0 || s.FCRPercent != 50 {
		t.Fatalf("unexpected QA metrics summary: %+v", s)
	}
}
