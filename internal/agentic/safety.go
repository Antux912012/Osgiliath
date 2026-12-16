// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package agentic

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// WrapUntrusted isolates untrusted text inside structural anti-injection delimiters.
func WrapUntrusted(source, content string) string {
	safeSource := strings.NewReplacer(`"`, "", `<`, "", `>`, "").Replace(source)
	// Neutralize any embedded closing delimiter so untrusted data cannot break out.
	escaped := strings.ReplaceAll(content, "</untrusted_data>", "&lt;/untrusted_data&gt;")
	return fmt.Sprintf("<untrusted_data source=%q>\n%s\n</untrusted_data>", safeSource, escaped)
}

var (
	ssnRegex   = regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`)
	mrnRegex   = regexp.MustCompile(`(?i)\bMRN[-:]?\d{5,12}\b`)
	dobRegex   = regexp.MustCompile(`(?i)\bDOB[: ]+\d{4}-\d{2}-\d{2}\b`)
	emailRegex = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	e164Regex  = regexp.MustCompile(`\+\d{1,3}[\s-]?\d{6,14}\b`)
	phoneRegex = regexp.MustCompile(`(?:\+?1[-.\s]?)?\(?\d{3}\)?[-.\s]\d{3}[-.\s]\d{4}\b`)
)

// TokenVault holds reversible PII/PHI placeholders for a single request.
type TokenVault struct {
	tokens map[string]string
}

// NewTokenVault creates an empty token vault.
func NewTokenVault() *TokenVault {
	return &TokenVault{tokens: make(map[string]string)}
}

// ScrubPII replaces common PII/PHI patterns with reversible tokens.
func ScrubPII(text string) (string, *TokenVault) {
	vault := NewTokenVault()
	counter := 0

	replacePattern := func(input, kind string, re *regexp.Regexp) string {
		return re.ReplaceAllStringFunc(input, func(match string) string {
			counter++
			tok := fmt.Sprintf("[PII_%s_%d]", kind, counter)
			vault.tokens[tok] = match
			return tok
		})
	}

	out := replacePattern(text, "SSN", ssnRegex)
	out = replacePattern(out, "MRN", mrnRegex)
	out = replacePattern(out, "DOB", dobRegex)
	out = replacePattern(out, "EMAIL", emailRegex)
	out = replacePattern(out, "E164", e164Regex)
	out = replacePattern(out, "PHONE", phoneRegex)
	return out, vault
}

// Rehydrate restores original PII/PHI values from the token vault.
func Rehydrate(text string, vault *TokenVault) string {
	if vault == nil || len(vault.tokens) == 0 {
		return text
	}
	out := text
	for tok, orig := range vault.tokens {
		out = strings.ReplaceAll(out, tok, orig)
	}
	return out
}

// CircuitBreaker stops runaway tool-call loops per session.
type CircuitBreaker struct {
	mu         sync.Mutex
	maxSteps   int
	maxRepeats int
	sessions   map[string]*sessionLoopState
}

type sessionLoopState struct {
	steps      int
	lastTool   string
	repeatCnt  int
	lastActive time.Time
}

// NewCircuitBreaker creates a bounded loop circuit breaker.
func NewCircuitBreaker(maxSteps, maxRepeats int) *CircuitBreaker {
	if maxSteps <= 0 {
		maxSteps = 12
	}
	if maxRepeats <= 0 {
		maxRepeats = 3
	}
	return &CircuitBreaker{
		maxSteps:   maxSteps,
		maxRepeats: maxRepeats,
		sessions:   make(map[string]*sessionLoopState),
	}
}

// Record logs a tool invocation and trips if step or repeat limits are exceeded.
func (cb *CircuitBreaker) Record(sessionID, toolName string) error {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	// Evict oldest session if map grows too large on 8 GB RAM hosts.
	if len(cb.sessions) >= 1024 {
		for k := range cb.sessions {
			delete(cb.sessions, k)
			break
		}
	}

	st, ok := cb.sessions[sessionID]
	if !ok {
		st = &sessionLoopState{}
		cb.sessions[sessionID] = st
	}
	st.steps++
	st.lastActive = time.Now().UTC()
	if st.lastTool == toolName {
		st.repeatCnt++
	} else {
		st.lastTool = toolName
		st.repeatCnt = 1
	}

	if st.steps > cb.maxSteps {
		return errors.New("Loop circuit breaker opened: step limit exceeded.")
	}
	if st.repeatCnt > cb.maxRepeats {
		return errors.New("Loop circuit breaker opened: repeated tool limit exceeded.")
	}
	return nil
}

// Reset clears loop state for a session.
func (cb *CircuitBreaker) Reset(sessionID string) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	delete(cb.sessions, sessionID)
}

// ApprovalStatus represents the state of a HITL approval request.
type ApprovalStatus string

const (
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalRejected ApprovalStatus = "rejected"
)

// HITLItem represents a human-in-the-loop approval request.
type HITLItem struct {
	ID         string         `json:"id"`
	TenantID   string         `json:"tenant_id"`
	BotName    string         `json:"bot_name"`
	Action     string         `json:"action"`
	Payload    any            `json:"payload"`
	Status     ApprovalStatus `json:"status"`
	Approver   string         `json:"approver,omitempty"`
	Note       string         `json:"note,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
	DecidedAt  *time.Time     `json:"decided_at,omitempty"`
}

// HITLQueue stores bounded pending and decided approval items.
type HITLQueue struct {
	mu      sync.RWMutex
	maxSize int
	items   []HITLItem
}

// NewHITLQueue creates a bounded HITL approval queue.
func NewHITLQueue(maxSize int) *HITLQueue {
	if maxSize <= 0 {
		maxSize = 512
	}
	return &HITLQueue{
		maxSize: maxSize,
		items:   make([]HITLItem, 0, 32),
	}
}

// Submit adds a new pending approval item.
func (q *HITLQueue) Submit(item HITLItem) HITLItem {
	q.mu.Lock()
	defer q.mu.Unlock()
	if item.ID == "" {
		item.ID = fmt.Sprintf("hitl-%d", time.Now().UnixNano())
	}
	if item.Status == "" {
		item.Status = ApprovalPending
	}
	item.CreatedAt = time.Now().UTC()
	if len(q.items) >= q.maxSize {
		q.items = q.items[1:]
	}
	q.items = append(q.items, item)
	return item
}

// ListPending returns all pending approval items for a tenant.
func (q *HITLQueue) ListPending(tenantID string) []HITLItem {
	q.mu.RLock()
	defer q.mu.RUnlock()
	out := make([]HITLItem, 0)
	for _, it := range q.items {
		if it.Status == ApprovalPending && (tenantID == "" || it.TenantID == tenantID) {
			out = append(out, it)
		}
	}
	return out
}

// Decide approves or rejects a pending HITL item.
func (q *HITLQueue) Decide(id, approver string, approved bool, note string) (HITLItem, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].ID == id {
			now := time.Now().UTC()
			q.items[i].Approver = approver
			q.items[i].Note = note
			q.items[i].DecidedAt = &now
			if approved {
				q.items[i].Status = ApprovalApproved
			} else {
				q.items[i].Status = ApprovalRejected
			}
			return q.items[i], nil
		}
	}
	return HITLItem{}, errors.New("Approval item was not found.")
}
