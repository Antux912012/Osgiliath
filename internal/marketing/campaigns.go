// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

// Package marketing manages multi-variant campaigns, consent checks, and conversion metrics.
package marketing

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// CampaignStatus represents the lifecycle state of a marketing campaign.
type CampaignStatus string

const (
	StatusDraft     CampaignStatus = "draft"
	StatusActive    CampaignStatus = "active"
	StatusPaused    CampaignStatus = "paused"
	StatusCompleted CampaignStatus = "completed"

	defaultMaxCampaigns = 10000
)

// Campaign defines a targeted marketing campaign with A/B variants and UTM tracking.
type Campaign struct {
	ID             string         `json:"id"`
	TenantID       string         `json:"tenant_id"`
	Name           string         `json:"name"`
	Channel        string         `json:"channel"`
	Segment        string         `json:"segment"`
	UTMSource      string         `json:"utm_source"`
	UTMCampaign    string         `json:"utm_campaign"`
	VariantA       string         `json:"variant_a"`
	VariantB       string         `json:"variant_b"`
	Status         CampaignStatus `json:"status"`
	SentCount      int64          `json:"sent_count"`
	ConvertedCount int64          `json:"converted_count"`
	OptInRequired  bool           `json:"opt_in_required"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// CampaignStats summarizes delivery and conversion performance for a campaign.
type CampaignStats struct {
	CampaignID     string         `json:"campaign_id"`
	TenantID       string         `json:"tenant_id"`
	Status         CampaignStatus `json:"status"`
	SentCount      int64          `json:"sent_count"`
	ConvertedCount int64          `json:"converted_count"`
	ConversionRate float64        `json:"conversion_rate"`
}

// CampaignManager stores and controls campaigns with bounded in-memory capacity.
type CampaignManager struct {
	mu           sync.RWMutex
	maxCampaigns int
	campaigns    map[string]*Campaign
}

// NewCampaignManager returns a CampaignManager with a bounded campaign capacity.
func NewCampaignManager(maxCampaigns int) *CampaignManager {
	if maxCampaigns <= 0 {
		maxCampaigns = defaultMaxCampaigns
	}
	return &CampaignManager{
		maxCampaigns: maxCampaigns,
		campaigns:    make(map[string]*Campaign),
	}
}

// Create validates and registers a new campaign in draft status.
func (m *CampaignManager) Create(c Campaign) (*Campaign, error) {
	c.TenantID = strings.TrimSpace(c.TenantID)
	c.Name = strings.TrimSpace(c.Name)
	c.Channel = strings.TrimSpace(c.Channel)
	if c.TenantID == "" {
		return nil, errors.New("tenant id is required")
	}
	if c.Name == "" {
		return nil, errors.New("campaign name is required")
	}
	if c.Channel == "" {
		return nil, errors.New("campaign channel is required")
	}

	if strings.TrimSpace(c.ID) == "" {
		id, err := newCampaignID()
		if err != nil {
			return nil, err
		}
		c.ID = id
	} else {
		c.ID = strings.TrimSpace(c.ID)
	}

	now := time.Now().UTC()
	c.Status = StatusDraft
	c.SentCount = 0
	c.ConvertedCount = 0
	c.CreatedAt = now
	c.UpdatedAt = now

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.campaigns[c.ID]; exists {
		return nil, errors.New("campaign id already exists")
	}
	if len(m.campaigns) >= m.maxCampaigns {
		return nil, errors.New("campaign capacity limit reached")
	}

	stored := c
	m.campaigns[c.ID] = &stored
	copyOut := stored
	return &copyOut, nil
}

// List returns all campaigns belonging to tenantID.
func (m *CampaignManager) List(tenantID string) []Campaign {
	tenantID = strings.TrimSpace(tenantID)
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Campaign, 0)
	for _, c := range m.campaigns {
		if tenantID == "" || c.TenantID == tenantID {
			out = append(out, *c)
		}
	}
	return out
}

// Launch activates a draft or paused campaign after verifying opt-in consent.
func (m *CampaignManager) Launch(id string, optInVerified bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.campaigns[strings.TrimSpace(id)]
	if !ok {
		return errors.New("campaign not found")
	}
	if c.Status == StatusCompleted {
		return errors.New("completed campaign cannot launch")
	}
	if c.Status == StatusActive {
		return errors.New("campaign is already active")
	}
	if c.OptInRequired && !optInVerified {
		return errors.New("recipient opt-in consent is required")
	}

	c.Status = StatusActive
	c.UpdatedAt = time.Now().UTC()
	return nil
}

// Pause moves an active campaign to paused status.
func (m *CampaignManager) Pause(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.campaigns[strings.TrimSpace(id)]
	if !ok {
		return errors.New("campaign not found")
	}
	if c.Status != StatusActive {
		return errors.New("only active campaigns can pause")
	}

	c.Status = StatusPaused
	c.UpdatedAt = time.Now().UTC()
	return nil
}

// Complete marks an active or paused campaign as completed.
func (m *CampaignManager) Complete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.campaigns[strings.TrimSpace(id)]
	if !ok {
		return errors.New("campaign not found")
	}
	if c.Status != StatusActive && c.Status != StatusPaused {
		return errors.New("campaign cannot complete from draft status")
	}

	c.Status = StatusCompleted
	c.UpdatedAt = time.Now().UTC()
	return nil
}

// RecordSent increments the sent message counter for an active campaign.
func (m *CampaignManager) RecordSent(id string, count int64) error {
	if count <= 0 {
		return errors.New("sent count must be positive")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.campaigns[strings.TrimSpace(id)]
	if !ok {
		return errors.New("campaign not found")
	}
	if c.Status != StatusActive {
		return errors.New("campaign must be active to record sends")
	}

	c.SentCount += count
	c.UpdatedAt = time.Now().UTC()
	return nil
}

// RecordConversion increments the conversion counter for a launched campaign.
func (m *CampaignManager) RecordConversion(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.campaigns[strings.TrimSpace(id)]
	if !ok {
		return errors.New("campaign not found")
	}
	if c.Status == StatusDraft {
		return errors.New("draft campaign cannot record conversions")
	}

	c.ConvertedCount++
	c.UpdatedAt = time.Now().UTC()
	return nil
}

// Stats returns delivery and conversion metrics for campaign id.
func (m *CampaignManager) Stats(id string) (CampaignStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	c, ok := m.campaigns[strings.TrimSpace(id)]
	if !ok {
		return CampaignStats{}, errors.New("campaign not found")
	}

	var rate float64
	if c.SentCount > 0 {
		rate = float64(c.ConvertedCount) / float64(c.SentCount)
	}
	return CampaignStats{
		CampaignID:     c.ID,
		TenantID:       c.TenantID,
		Status:         c.Status,
		SentCount:      c.SentCount,
		ConvertedCount: c.ConvertedCount,
		ConversionRate: rate,
	}, nil
}

func newCampaignID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "cmp_" + hex.EncodeToString(buf), nil
}
