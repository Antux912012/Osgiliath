// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package core

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// ComplianceRegion identifies a supported regulatory region.
type ComplianceRegion string

const (
	RegionEU ComplianceRegion = "EU"
	RegionUS ComplianceRegion = "US"
	RegionCA ComplianceRegion = "CA"
	RegionME ComplianceRegion = "ME"
	RegionJP ComplianceRegion = "JP"
	RegionAU ComplianceRegion = "AU"
	RegionNZ ComplianceRegion = "NZ"
)

// CompliancePack defines regional privacy rules and breach timelines.
type CompliancePack struct {
	Region             ComplianceRegion `json:"region"`
	Framework          string           `json:"framework"`
	BreachNotifyWindow time.Duration    `json:"breach_notify_window"`
	DSARWindowDays     int              `json:"dsar_window_days"`
	RequiresLocalAI    bool             `json:"requires_local_ai"`
	DataResidencyNotes string           `json:"data_residency_notes"`
}

var compliancePacks = map[ComplianceRegion]CompliancePack{
	RegionEU: {
		Region:             RegionEU,
		Framework:          "GDPR",
		BreachNotifyWindow: 72 * time.Hour,
		DSARWindowDays:     30,
		RequiresLocalAI:    false,
		DataResidencyNotes: "Keep EU personal data inside EEA borders.",
	},
	RegionUS: {
		Region:             RegionUS,
		Framework:          "HIPAA / CCPA",
		BreachNotifyWindow: 72 * time.Hour,
		DSARWindowDays:     45,
		RequiresLocalAI:    false,
		DataResidencyNotes: "Enforce BAA and state privacy opt-out rules.",
	},
	RegionCA: {
		Region:             RegionCA,
		Framework:          "PIPEDA / Law 25",
		BreachNotifyWindow: 72 * time.Hour,
		DSARWindowDays:     30,
		RequiresLocalAI:    false,
		DataResidencyNotes: "Log cross-border transfers for Canadian subjects.",
	},
	RegionME: {
		Region:             RegionME,
		Framework:          "UAE PDPL / KSA PDPL",
		BreachNotifyWindow: 72 * time.Hour,
		DSARWindowDays:     30,
		RequiresLocalAI:    true,
		DataResidencyNotes: "Store clinical and citizen data within local region.",
	},
	RegionJP: {
		Region:             RegionJP,
		Framework:          "APPI",
		BreachNotifyWindow: 72 * time.Hour,
		DSARWindowDays:     30,
		RequiresLocalAI:    false,
		DataResidencyNotes: "Record third-party transfer consent under APPI.",
	},
	RegionAU: {
		Region:             RegionAU,
		Framework:          "Privacy Act 1988 (APP)",
		BreachNotifyWindow: 72 * time.Hour,
		DSARWindowDays:     30,
		RequiresLocalAI:    false,
		DataResidencyNotes: "Apply Notifiable Data Breaches scheme rules.",
	},
	RegionNZ: {
		Region:             RegionNZ,
		Framework:          "Privacy Act 2020",
		BreachNotifyWindow: 72 * time.Hour,
		DSARWindowDays:     20,
		RequiresLocalAI:    false,
		DataResidencyNotes: "Verify comparable safeguards before overseas transfer.",
	},
}

// GetCompliancePack returns the compliance pack for a region code.
func GetCompliancePack(region string) (CompliancePack, error) {
	r := ComplianceRegion(strings.ToUpper(strings.TrimSpace(region)))
	pack, ok := compliancePacks[r]
	if !ok {
		return CompliancePack{}, errors.New("unsupported compliance region")
	}
	return pack, nil
}

// ListCompliancePacks returns all 7 regional compliance packs sorted by code.
func ListCompliancePacks() []CompliancePack {
	out := make([]CompliancePack, 0, len(compliancePacks))
	for _, p := range compliancePacks {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Region < out[j].Region
	})
	return out
}

// BreachIncident tracks a 72-hour regulatory notification deadline.
type BreachIncident struct {
	TenantID   string           `json:"tenant_id"`
	Region     ComplianceRegion `json:"region"`
	Summary    string           `json:"summary"`
	DetectedAt time.Time        `json:"detected_at"`
	DeadlineAt time.Time        `json:"deadline_at"`
}

// StartBreachTimer creates a breach incident with a 72-hour notification deadline.
func StartBreachTimer(tenantID, region, summary string, detectedAt time.Time) (*BreachIncident, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, errors.New("tenant ID is required")
	}
	pack, err := GetCompliancePack(region)
	if err != nil {
		return nil, err
	}
	if detectedAt.IsZero() {
		detectedAt = time.Now().UTC()
	}
	return &BreachIncident{
		TenantID:   tenantID,
		Region:     pack.Region,
		Summary:    summary,
		DetectedAt: detectedAt.UTC(),
		DeadlineAt: detectedAt.UTC().Add(pack.BreachNotifyWindow),
	}, nil
}

// RemainingTime returns the duration left before the notification deadline.
func (b *BreachIncident) RemainingTime(now time.Time) time.Duration {
	if b == nil {
		return 0
	}
	return b.DeadlineAt.Sub(now.UTC())
}

// IsOverdue reports whether the 72-hour notification deadline has passed.
func (b *BreachIncident) IsOverdue(now time.Time) bool {
	return b.RemainingTime(now) < 0
}

// DSARExport represents a portable Data Subject Access Request bundle.
type DSARExport struct {
	TenantID   string           `json:"tenant_id"`
	SubjectRef string           `json:"subject_ref"`
	Region     ComplianceRegion `json:"region"`
	Framework  string           `json:"framework"`
	ExportedAt time.Time        `json:"exported_at"`
	Records    map[string]any   `json:"records"`
}

// BuildDSARExport creates a DSAR export bundle for a data subject.
func BuildDSARExport(tenantID, subjectRef, region string, records map[string]any) (*DSARExport, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(subjectRef) == "" {
		return nil, errors.New("tenant ID and subject ref are required")
	}
	pack, err := GetCompliancePack(region)
	if err != nil {
		return nil, err
	}
	if records == nil {
		records = map[string]any{}
	}
	return &DSARExport{
		TenantID:   tenantID,
		SubjectRef: subjectRef,
		Region:     pack.Region,
		Framework:  pack.Framework,
		ExportedAt: time.Now().UTC(),
		Records:    records,
	}, nil
}

// MarshalJSONBytes serializes the DSAR export to JSON.
func (d *DSARExport) MarshalJSONBytes() ([]byte, error) {
	return json.Marshal(d)
}

// AccountSummary holds Quarterly Business Review metrics for an enterprise account.
type AccountSummary struct {
	TenantID    string    `json:"tenant_id"`
	AccountID   string    `json:"account_id"`
	CasesCount  int       `json:"cases_count"`
	ArrCents    int64     `json:"arr_cents"`
	MrrCents    int64     `json:"mrr_cents"`
	HealthScore int       `json:"health_score"`
	ExportedAt  time.Time `json:"exported_at"`
}

// BuildQBRExport builds a JSON QBR bundle for an enterprise account.
func BuildQBRExport(tenantID, accountID string, casesCount int, arrCents, mrrCents int64, healthScore int) ([]byte, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(accountID) == "" {
		return nil, errors.New("tenant ID and account ID are required")
	}
	if casesCount < 0 || arrCents < 0 || mrrCents < 0 {
		return nil, errors.New("metrics must be non-negative")
	}
	summary := AccountSummary{
		TenantID:    tenantID,
		AccountID:   accountID,
		CasesCount:  casesCount,
		ArrCents:    arrCents,
		MrrCents:    mrrCents,
		HealthScore: healthScore,
		ExportedAt:  time.Now().UTC(),
	}
	return json.Marshal(summary)
}

// ColdChainExcursion records a GDP temperature excursion evaluation.
type ColdChainExcursion struct {
	TempC     float64   `json:"temp_c"`
	MinC      float64   `json:"min_c"`
	MaxC      float64   `json:"max_c"`
	Excursion bool      `json:"excursion"`
	Severity  string    `json:"severity"` // "none" | "minor" | "major" | "critical"
	CheckedAt time.Time `json:"checked_at"`
}

// EvaluateColdChain evaluates GDP cold-chain temperature bounds and excursion severity.
func EvaluateColdChain(tempC, minC, maxC float64) (excursion bool, severity string) {
	if tempC >= minC && tempC <= maxC {
		return false, "none"
	}
	var delta float64
	if tempC < minC {
		delta = minC - tempC
	} else {
		delta = tempC - maxC
	}
	switch {
	case delta >= 5.0:
		return true, "critical"
	case delta >= 2.0:
		return true, "major"
	default:
		return true, "minor"
	}
}
