// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package qa

import (
	"errors"
	"math"
	"strings"
	"sync"
)

// RubricCriterion defines a single weighted check inside a QA rubric.
type RubricCriterion struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Weight   float64  `json:"weight"`
	Keywords []string `json:"keywords"`
	Required bool     `json:"required"`
}

// Rubric defines a domain-specific evaluation standard.
type Rubric struct {
	ID            string            `json:"id"`
	Domain        string            `json:"domain"`
	PassThreshold float64           `json:"pass_threshold"`
	Criteria      []RubricCriterion `json:"criteria"`
}

// ScoreRequest is the input to ScoreInteraction.
type ScoreRequest struct {
	InteractionID string  `json:"interaction_id"`
	TenantID      string  `json:"tenant_id"`
	Domain        string  `json:"domain"`
	Channel       string  `json:"channel"`
	Transcript    string  `json:"transcript"`
	Rubric        *Rubric `json:"rubric,omitempty"`
}

// CriterionOutcome records whether a single criterion passed.
type CriterionOutcome struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Passed  bool    `json:"passed"`
	Weight  float64 `json:"weight"`
	Matched string  `json:"matched,omitempty"`
}

// CSATTrigger describes an automated post-interaction survey dispatch.
type CSATTrigger struct {
	ShouldSend   bool   `json:"should_send"`
	SurveyType   string `json:"survey_type"`
	Channel      string `json:"channel"`
	DelaySeconds int    `json:"delay_seconds"`
	Reason       string `json:"reason"`
}

// ScoreResult holds the automated QA evaluation and survey trigger.
type ScoreResult struct {
	InteractionID string             `json:"interaction_id"`
	Domain        string             `json:"domain"`
	Score         float64            `json:"score"`
	Passed        bool               `json:"passed"`
	Outcomes      []CriterionOutcome `json:"outcomes"`
	CSAT          CSATTrigger        `json:"csat_trigger"`
}

// DefaultBPORubric returns the standard contact-center QA rubric.
func DefaultBPORubric() Rubric {
	return Rubric{
		ID:            "bpo-default-v1",
		Domain:        "bpo",
		PassThreshold: 75,
		Criteria: []RubricCriterion{
			{ID: "greeting", Name: "Polite Greeting", Weight: 20, Keywords: []string{"hello", "thank you for calling", "how can i help"}},
			{ID: "verify", Name: "Identity Verification", Weight: 30, Keywords: []string{"verify", "date of birth", "account"}, Required: true},
			{ID: "resolution", Name: "Clear Resolution", Weight: 30, Keywords: []string{"resolved", "confirmed", "booked", "ticket"}},
			{ID: "closing", Name: "Professional Closing", Weight: 20, Keywords: []string{"anything else", "have a great day", "goodbye"}},
		},
	}
}

// DefaultClinicalRubric returns the standard clinical intake QA rubric.
func DefaultClinicalRubric() Rubric {
	return Rubric{
		ID:            "clinical-default-v1",
		Domain:        "clinical",
		PassThreshold: 80,
		Criteria: []RubricCriterion{
			{ID: "patient_id", Name: "Two-Identifier Check", Weight: 30, Keywords: []string{"date of birth", "full name", "verify"}, Required: true},
			{ID: "consent", Name: "Consent Confirmation", Weight: 25, Keywords: []string{"consent", "permission", "agree"}, Required: true},
			{ID: "triage", Name: "Symptom Triage", Weight: 25, Keywords: []string{"symptom", "pain", "urgent", "allergy"}},
			{ID: "next_steps", Name: "Care Next Steps", Weight: 20, Keywords: []string{"appointment", "follow up", "clinician"}},
		},
	}
}

// ScoreInteraction evaluates a transcript against a rubric and builds a CSAT/NPS trigger.
func ScoreInteraction(req ScoreRequest) (ScoreResult, error) {
	if strings.TrimSpace(req.Transcript) == "" {
		return ScoreResult{}, errors.New("Transcript is required for QA scoring.")
	}
	rubric := req.Rubric
	if rubric == nil {
		if strings.EqualFold(req.Domain, "clinical") {
			r := DefaultClinicalRubric()
			rubric = &r
		} else {
			r := DefaultBPORubric()
			rubric = &r
		}
	}

	lower := strings.ToLower(req.Transcript)
	totalWeight := 0.0
	earnedWeight := 0.0
	requiredFailed := false
	outcomes := make([]CriterionOutcome, 0, len(rubric.Criteria))

	for _, c := range rubric.Criteria {
		totalWeight += c.Weight
		matched := ""
		for _, kw := range c.Keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				matched = kw
				break
			}
		}
		passed := matched != ""
		if passed {
			earnedWeight += c.Weight
		} else if c.Required {
			requiredFailed = true
		}
		outcomes = append(outcomes, CriterionOutcome{
			ID:      c.ID,
			Name:    c.Name,
			Passed:  passed,
			Weight:  c.Weight,
			Matched: matched,
		})
	}

	score := 0.0
	if totalWeight > 0 {
		score = math.Round((earnedWeight/totalWeight)*1000) / 10
	}
	passed := !requiredFailed && score >= rubric.PassThreshold

	channel := req.Channel
	if channel == "" {
		channel = "sms"
	}
	csat := CSATTrigger{
		ShouldSend:   true,
		SurveyType:   "CSAT",
		Channel:      channel,
		DelaySeconds: 120,
		Reason:       "Interaction completed.",
	}
	if strings.EqualFold(rubric.Domain, "bpo") && passed {
		csat.SurveyType = "NPS"
	}
	if !passed {
		csat.DelaySeconds = 300
		csat.Reason = "Supervisor review recommended before survey."
	}

	return ScoreResult{
		InteractionID: req.InteractionID,
		Domain:        rubric.Domain,
		Score:         score,
		Passed:        passed,
		Outcomes:      outcomes,
		CSAT:          csat,
	}, nil
}

// ClassifyNPS categorizes a 0-10 NPS score.
func ClassifyNPS(score int) string {
	switch {
	case score >= 9:
		return "promoter"
	case score >= 7:
		return "passive"
	default:
		return "detractor"
	}
}

// QAMetrics aggregates CSAT average, Net Promoter Score, and First Contact Resolution rate.
type QAMetrics struct {
	TenantID         string  `json:"tenant_id"`
	TotalEvaluations int     `json:"total_evaluations"`
	CSATAvg          float64 `json:"csat_avg"`
	NPSScore         float64 `json:"nps_score"`
	FCRPercent       float64 `json:"fcr_percent"`
}

type tenantMetricsAgg struct {
	count     int
	csatSum   int
	promoters int
	detractors int
	fcrCount  int
}

// MetricsTracker tracks bounded per-tenant QA, CSAT, NPS, and FCR metrics.
type MetricsTracker struct {
	mu      sync.RWMutex
	tenants map[string]*tenantMetricsAgg
}

// NewMetricsTracker creates a QA metrics tracker.
func NewMetricsTracker() *MetricsTracker {
	return &MetricsTracker{
		tenants: make(map[string]*tenantMetricsAgg),
	}
}

// RecordOutcome records CSAT (1-5), NPS (0-10), and FCR for a completed interaction.
func (t *MetricsTracker) RecordOutcome(tenantID, channel, domain string, csat, nps int, fcr bool) {
	if strings.TrimSpace(tenantID) == "" {
		tenantID = "default"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.tenants) >= 1024 {
		for k := range t.tenants {
			delete(t.tenants, k)
			break
		}
	}
	agg, ok := t.tenants[tenantID]
	if !ok {
		agg = &tenantMetricsAgg{}
		t.tenants[tenantID] = agg
	}
	agg.count++
	agg.csatSum += csat
	switch ClassifyNPS(nps) {
	case "promoter":
		agg.promoters++
	case "detractor":
		agg.detractors++
	}
	if fcr {
		agg.fcrCount++
	}
}

// Summary computes CSAT average, NPS (-100 to +100), and FCR% for a tenant.
func (t *MetricsTracker) Summary(tenantID string) QAMetrics {
	if strings.TrimSpace(tenantID) == "" {
		tenantID = "default"
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	agg, ok := t.tenants[tenantID]
	if !ok || agg.count == 0 {
		return QAMetrics{TenantID: tenantID}
	}
	n := float64(agg.count)
	csatAvg := math.Round((float64(agg.csatSum)/n)*100) / 100
	npsScore := math.Round(((float64(agg.promoters-agg.detractors)/n)*100)*10) / 10
	fcrPct := math.Round(((float64(agg.fcrCount)/n)*100)*10) / 10
	return QAMetrics{
		TenantID:         tenantID,
		TotalEvaluations: agg.count,
		CSATAvg:          csatAvg,
		NPSScore:         npsScore,
		FCRPercent:       fcrPct,
	}
}
