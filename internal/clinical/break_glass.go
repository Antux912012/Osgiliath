// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package clinical

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// BreakGlassToken represents a temporary audited emergency chart access grant.
type BreakGlassToken struct {
	Token     string    `json:"token"`
	ActorID   string    `json:"actor_id"`
	PatientID string    `json:"patient_id"`
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expires_at"`
}

// PrivacyOfficerAlert is emitted whenever break-glass access is activated.
type PrivacyOfficerAlert struct {
	ActorID   string    `json:"actor_id"`
	PatientID string    `json:"patient_id"`
	Reason    string    `json:"reason"`
	Timestamp time.Time `json:"timestamp"`
}

// BreakGlassManager manages emergency chart access tokens and privacy alerts.
type BreakGlassManager struct {
	mu      sync.Mutex
	tokens  map[string]BreakGlassToken
	alerts  []PrivacyOfficerAlert
	onAlert func(PrivacyOfficerAlert)
}

// NewBreakGlassManager creates a break-glass manager with an optional alert callback.
func NewBreakGlassManager(onAlert func(PrivacyOfficerAlert)) *BreakGlassManager {
	return &BreakGlassManager{
		tokens:  make(map[string]BreakGlassToken),
		alerts:  make([]PrivacyOfficerAlert, 0, 16),
		onAlert: onAlert,
	}
}

// Activate issues a short-lived emergency token and alerts the Privacy Officer.
func (m *BreakGlassManager) Activate(actorID, patientID, reason string, ttl time.Duration) (BreakGlassToken, error) {
	if strings.TrimSpace(actorID) == "" || strings.TrimSpace(patientID) == "" || strings.TrimSpace(reason) == "" {
		return BreakGlassToken{}, errors.New("Actor ID, patient ID, and clinical reason are required.")
	}
	if ttl <= 0 || ttl > 4*time.Hour {
		ttl = 30 * time.Minute
	}

	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	tok := BreakGlassToken{
		Token:     "bg_" + hex.EncodeToString(raw),
		ActorID:   actorID,
		PatientID: patientID,
		Reason:    reason,
		ExpiresAt: time.Now().UTC().Add(ttl),
	}

	alert := PrivacyOfficerAlert{
		ActorID:   actorID,
		PatientID: patientID,
		Reason:    reason,
		Timestamp: time.Now().UTC(),
	}

	m.mu.Lock()
	m.tokens[tok.Token] = tok
	if len(m.alerts) >= 256 {
		m.alerts = m.alerts[1:]
	}
	m.alerts = append(m.alerts, alert)
	cb := m.onAlert
	m.mu.Unlock()

	if cb != nil {
		cb(alert)
	}
	return tok, nil
}

// Validate checks whether a break-glass token exists and has not expired.
func (m *BreakGlassManager) Validate(token string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[token]
	if !ok {
		return false
	}
	if time.Now().UTC().After(t.ExpiresAt) {
		delete(m.tokens, token)
		return false
	}
	return true
}

// Alerts returns recorded Privacy Officer alerts.
func (m *BreakGlassManager) Alerts() []PrivacyOfficerAlert {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PrivacyOfficerAlert, len(m.alerts))
	copy(out, m.alerts)
	return out
}
