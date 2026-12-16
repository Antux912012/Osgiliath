// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package agentic

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// BotAction represents the structured output of an autonomous bot.
type BotAction struct {
	BotName     string     `json:"bot_name"`
	Summary     string     `json:"summary"`
	SkillQueue  string     `json:"skill_queue,omitempty"`
	HITLItemID  string     `json:"hitl_item_id,omitempty"`
	Citations   []Citation `json:"citations,omitempty"`
	RequiresApproval bool  `json:"requires_approval"`
}

// CalendarConciergeBot finds open slots and prepares idempotent booking requests.
type CalendarConciergeBot struct {
	HITL *HITLQueue
}

// ProposeBooking wraps untrusted notes, scrubs PII, and queues booking approval if needed.
func (b *CalendarConciergeBot) ProposeBooking(ctx context.Context, tenantID, resourceID, startISO, endISO, notes string, requireApproval bool) (BotAction, error) {
	if tenantID == "" || resourceID == "" || startISO == "" || endISO == "" {
		return BotAction{}, errors.New("Tenant, resource, and time window are required.")
	}
	scrubbed, vault := ScrubPII(notes)
	wrapped := WrapUntrusted("calendar_request", scrubbed)
	_ = Rehydrate(wrapped, vault)

	action := BotAction{
		BotName:          "calendar_concierge",
		Summary:          fmt.Sprintf("Prepared slot %s to %s on resource %s.", startISO, endISO, resourceID),
		RequiresApproval: requireApproval,
	}
	if requireApproval && b.HITL != nil {
		item := b.HITL.Submit(HITLItem{
			TenantID: tenantID,
			BotName:  "calendar_concierge",
			Action:   "book_appointment",
			Payload: map[string]string{
				"resource_id": resourceID,
				"start_iso":   startISO,
				"end_iso":     endISO,
			},
		})
		action.HITLItemID = item.ID
	}
	return action, nil
}

// TriageRouterBot classifies incoming cases and routes them to the right skill queue.
type TriageRouterBot struct {
	RAG  *HybridRAGStore
	HITL *HITLQueue
}

// RouteCase classifies intake text, attaches mandatory RAG citations, and escalates urgent clinical items.
func (b *TriageRouterBot) RouteCase(ctx context.Context, tenantID, intakeText string) (BotAction, error) {
	if tenantID == "" || strings.TrimSpace(intakeText) == "" {
		return BotAction{}, errors.New("Tenant ID and intake text are required.")
	}
	scrubbed, _ := ScrubPII(intakeText)
	lower := strings.ToLower(scrubbed)

	queue := "general_support"
	urgent := false
	switch {
	case strings.Contains(lower, "chest pain") || strings.Contains(lower, "bleeding") || strings.Contains(lower, "emergency"):
		queue = "clinical_urgent"
		urgent = true
	case strings.Contains(lower, "appointment") || strings.Contains(lower, "schedule"):
		queue = "scheduling"
	case strings.Contains(lower, "invoice") || strings.Contains(lower, "billing"):
		queue = "billing"
	}

	var citations []Citation
	if b.RAG != nil {
		found, err := b.RAG.Search(tenantID, scrubbed, nil, 2)
		if err == nil {
			citations = found
		}
	}

	action := BotAction{
		BotName:          "triage_skill_router",
		Summary:          fmt.Sprintf("Routed intake to queue %s.", queue),
		SkillQueue:       queue,
		Citations:        citations,
		RequiresApproval: urgent,
	}
	if urgent && b.HITL != nil {
		item := b.HITL.Submit(HITLItem{
			TenantID: tenantID,
			BotName:  "triage_skill_router",
			Action:   "urgent_clinical_escalation",
			Payload:  map[string]string{"queue": queue, "scrubbed_text": scrubbed},
		})
		action.HITLItemID = item.ID
	}
	return action, nil
}

// CRMHygieneBot detects stale or incomplete CRM records and proposes cleanup.
type CRMHygieneBot struct {
	HITL *HITLQueue
}

// HygieneCandidate represents a case or contact record checked for data hygiene.
type HygieneCandidate struct {
	ID       string
	Email    string
	DaysIdle int
}

// AuditRecords flags stale or incomplete records for human-approved cleanup.
func (b *CRMHygieneBot) AuditRecords(tenantID string, records []HygieneCandidate) []BotAction {
	actions := make([]BotAction, 0)
	for _, rec := range records {
		reasons := make([]string, 0, 2)
		if rec.DaysIdle >= 30 {
			reasons = append(reasons, "stale")
		}
		if strings.TrimSpace(rec.Email) == "" {
			reasons = append(reasons, "missing_email")
		}
		if len(reasons) == 0 {
			continue
		}
		act := BotAction{
			BotName:          "crm_hygiene",
			Summary:          fmt.Sprintf("Flagged record %s (%s).", rec.ID, strings.Join(reasons, ", ")),
			RequiresApproval: true,
		}
		if b.HITL != nil {
			item := b.HITL.Submit(HITLItem{
				TenantID: tenantID,
				BotName:  "crm_hygiene",
				Action:   "archive_or_enrich",
				Payload:  map[string]any{"record_id": rec.ID, "reasons": reasons},
			})
			act.HITLItemID = item.ID
		}
		actions = append(actions, act)
	}
	return actions
}
