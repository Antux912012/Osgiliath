// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

// Package livechat normalizes omnichannel webhooks, manages chat sessions, and runs AI CRM ops.
package livechat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Channel identifies a supported messaging platform.
type Channel string

const (
	ChannelWhatsApp Channel = "whatsapp"
	ChannelViber    Channel = "viber"
	ChannelTelegram Channel = "telegram"
	ChannelWeChat   Channel = "wechat"

	maxWebhookBytes    = 1 << 20 // 1 MiB cap per inbound webhook payload
	defaultMaxSessions = 10000
)

// SessionState represents the lifecycle state of a live chat session.
type SessionState string

const (
	StateQueued SessionState = "queued"
	StateActive SessionState = "active"
	StateIdle   SessionState = "idle"
	StateClosed SessionState = "closed"
)

// InboundMessage is the normalized message produced from any channel webhook.
type InboundMessage struct {
	ID             string            `json:"id"`
	TenantID       string            `json:"tenant_id"`
	Channel        Channel           `json:"channel"`
	ExternalUserID string            `json:"external_user_id"`
	SessionID      string            `json:"session_id,omitempty"`
	Text           string            `json:"text"`
	Metadata       map[string]string `json:"metadata,omitempty"`
	ReceivedAt     time.Time         `json:"received_at"`
}

// OutboundMessage is a normalized reply dispatched to a messaging channel.
type OutboundMessage struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	Channel     Channel   `json:"channel"`
	RecipientID string    `json:"recipient_id"`
	SessionID   string    `json:"session_id,omitempty"`
	Text        string    `json:"text"`
	SentAt      time.Time `json:"sent_at"`
}

// Session tracks a customer conversation across an omnichannel adapter.
type Session struct {
	ID         string       `json:"id"`
	TenantID   string       `json:"tenant_id"`
	Channel    Channel      `json:"channel"`
	CustomerID string       `json:"customer_id"`
	State      SessionState `json:"state"`
	AssignedTo string       `json:"assigned_to,omitempty"`
	CreatedAt  time.Time    `json:"created_at"`
	UpdatedAt  time.Time    `json:"updated_at"`
}

// ChannelAdapter delivers outbound messages for a specific messaging channel.
type ChannelAdapter interface {
	Send(ctx context.Context, msg OutboundMessage) error
}

// IsSupportedChannel reports whether ch is one of whatsapp, viber, telegram, or wechat.
func IsSupportedChannel(ch Channel) bool {
	switch ch {
	case ChannelWhatsApp, ChannelViber, ChannelTelegram, ChannelWeChat:
		return true
	default:
		return false
	}
}

// NormalizeWebhook parses a channel-specific JSON payload into an InboundMessage.
func NormalizeWebhook(tenantID string, channel Channel, rawPayload []byte) (*InboundMessage, error) {
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return nil, errors.New("tenant id is required")
	}
	if !IsSupportedChannel(channel) {
		return nil, errors.New("unsupported chat channel")
	}
	if len(rawPayload) == 0 {
		return nil, errors.New("webhook payload is empty")
	}
	if len(rawPayload) > maxWebhookBytes {
		return nil, errors.New("webhook payload exceeds size limit")
	}

	var msg *InboundMessage
	var err error
	switch channel {
	case ChannelWhatsApp:
		msg, err = parseWhatsAppWebhook(rawPayload)
	case ChannelViber:
		msg, err = parseViberWebhook(rawPayload)
	case ChannelTelegram:
		msg, err = parseTelegramWebhook(rawPayload)
	case ChannelWeChat:
		msg, err = parseWeChatWebhook(rawPayload)
	}
	if err != nil {
		return nil, err
	}

	msg.TenantID = tenantID
	msg.Channel = channel
	msg.ReceivedAt = time.Now().UTC()
	if msg.ID == "" {
		msg.ID, _ = randomID("msg")
	}
	return msg, nil
}

func parseWhatsAppWebhook(raw []byte) (*InboundMessage, error) {
	var payload struct {
		Entry []struct {
			Changes []struct {
				Value struct {
					Messages []struct {
						ID   string `json:"id"`
						From string `json:"from"`
						Text struct {
							Body string `json:"body"`
						} `json:"text"`
					} `json:"messages"`
				} `json:"value"`
			} `json:"changes"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, errors.New("invalid whatsapp webhook json")
	}
	for _, e := range payload.Entry {
		for _, c := range e.Changes {
			for _, m := range c.Value.Messages {
				if strings.TrimSpace(m.From) == "" {
					return nil, errors.New("whatsapp sender id is missing")
				}
				return &InboundMessage{
					ID:             m.ID,
					ExternalUserID: m.From,
					Text:           m.Text.Body,
				}, nil
			}
		}
	}
	return nil, errors.New("whatsapp message not found in payload")
}

func parseViberWebhook(raw []byte) (*InboundMessage, error) {
	var payload struct {
		Event        string `json:"event"`
		MessageToken int64  `json:"message_token"`
		Sender       struct {
			ID string `json:"id"`
		} `json:"sender"`
		Message struct {
			Text string `json:"text"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, errors.New("invalid viber webhook json")
	}
	if strings.TrimSpace(payload.Sender.ID) == "" {
		return nil, errors.New("viber sender id is missing")
	}
	var id string
	if payload.MessageToken != 0 {
		id = strconv.FormatInt(payload.MessageToken, 10)
	}
	return &InboundMessage{
		ID:             id,
		ExternalUserID: payload.Sender.ID,
		Text:           payload.Message.Text,
	}, nil
}

func parseTelegramWebhook(raw []byte) (*InboundMessage, error) {
	var payload struct {
		Message struct {
			MessageID int64 `json:"message_id"`
			From      struct {
				ID int64 `json:"id"`
			} `json:"from"`
			Chat struct {
				ID int64 `json:"id"`
			} `json:"chat"`
			Text string `json:"text"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, errors.New("invalid telegram webhook json")
	}
	userID := payload.Message.From.ID
	if userID == 0 {
		userID = payload.Message.Chat.ID
	}
	if userID == 0 {
		return nil, errors.New("telegram sender id is missing")
	}
	var id string
	if payload.Message.MessageID != 0 {
		id = strconv.FormatInt(payload.Message.MessageID, 10)
	}
	return &InboundMessage{
		ID:             id,
		ExternalUserID: strconv.FormatInt(userID, 10),
		Text:           payload.Message.Text,
		Metadata: map[string]string{
			"chat_id": strconv.FormatInt(payload.Message.Chat.ID, 10),
		},
	}, nil
}

func parseWeChatWebhook(raw []byte) (*InboundMessage, error) {
	var payload struct {
		MsgID        string `json:"MsgId"`
		FromUserName string `json:"FromUserName"`
		Content      string `json:"Content"`
		MsgType      string `json:"MsgType"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, errors.New("invalid wechat webhook json")
	}
	if strings.TrimSpace(payload.FromUserName) == "" {
		return nil, errors.New("wechat sender id is missing")
	}
	return &InboundMessage{
		ID:             payload.MsgID,
		ExternalUserID: payload.FromUserName,
		Text:           payload.Content,
		Metadata: map[string]string{
			"msg_type": payload.MsgType,
		},
	}, nil
}

// ChannelRouter manages bounded chat sessions and outbound channel dispatch.
type ChannelRouter struct {
	mu          sync.RWMutex
	maxSessions int
	sessions    map[string]*Session
	adapters    map[Channel]ChannelAdapter
}

// NewChannelRouter creates a ChannelRouter with bounded session capacity.
func NewChannelRouter(maxSessions int) *ChannelRouter {
	if maxSessions <= 0 {
		maxSessions = defaultMaxSessions
	}
	return &ChannelRouter{
		maxSessions: maxSessions,
		sessions:    make(map[string]*Session),
		adapters:    make(map[Channel]ChannelAdapter),
	}
}

// RegisterAdapter binds an outbound ChannelAdapter to a supported channel.
func (r *ChannelRouter) RegisterAdapter(ch Channel, adapter ChannelAdapter) error {
	if !IsSupportedChannel(ch) {
		return errors.New("unsupported chat channel")
	}
	if adapter == nil {
		return errors.New("channel adapter is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adapters[ch] = adapter
	return nil
}

// OpenSession returns an existing non-closed session or creates a new queued session.
func (r *ChannelRouter) OpenSession(tenantID string, ch Channel, customerID string) (*Session, error) {
	tenantID = strings.TrimSpace(tenantID)
	customerID = strings.TrimSpace(customerID)
	if tenantID == "" || customerID == "" {
		return nil, errors.New("tenant id and customer id are required")
	}
	if !IsSupportedChannel(ch) {
		return nil, errors.New("unsupported chat channel")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, s := range r.sessions {
		if s.TenantID == tenantID && s.Channel == ch && s.CustomerID == customerID && s.State != StateClosed {
			copyOut := *s
			return &copyOut, nil
		}
	}

	if len(r.sessions) >= r.maxSessions {
		return nil, errors.New("session capacity limit reached")
	}

	id, err := randomID("ses")
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	s := &Session{
		ID:         id,
		TenantID:   tenantID,
		Channel:    ch,
		CustomerID: customerID,
		State:      StateQueued,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	r.sessions[id] = s
	copyOut := *s
	return &copyOut, nil
}

// TransitionSession updates a session state following valid lifecycle rules.
func (r *ChannelRouter) TransitionSession(sessionID string, next SessionState) error {
	switch next {
	case StateQueued, StateActive, StateIdle, StateClosed:
	default:
		return errors.New("invalid session state")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.sessions[strings.TrimSpace(sessionID)]
	if !ok {
		return errors.New("session not found")
	}
	if s.State == StateClosed {
		return errors.New("closed session cannot change state")
	}
	s.State = next
	s.UpdatedAt = time.Now().UTC()
	return nil
}

// GetSession returns a copy of the session with sessionID.
func (r *ChannelRouter) GetSession(sessionID string) (*Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	s, ok := r.sessions[strings.TrimSpace(sessionID)]
	if !ok {
		return nil, errors.New("session not found")
	}
	copyOut := *s
	return &copyOut, nil
}

// Dispatch sends an outbound message through the registered channel adapter.
func (r *ChannelRouter) Dispatch(ctx context.Context, msg OutboundMessage) (*OutboundMessage, error) {
	if strings.TrimSpace(msg.TenantID) == "" {
		return nil, errors.New("tenant id is required")
	}
	if !IsSupportedChannel(msg.Channel) {
		return nil, errors.New("unsupported chat channel")
	}
	if strings.TrimSpace(msg.RecipientID) == "" {
		return nil, errors.New("recipient id is required")
	}
	if strings.TrimSpace(msg.Text) == "" {
		return nil, errors.New("message text is required")
	}

	r.mu.RLock()
	if msg.SessionID != "" {
		s, ok := r.sessions[msg.SessionID]
		if !ok {
			r.mu.RUnlock()
			return nil, errors.New("session not found")
		}
		if s.State == StateClosed {
			r.mu.RUnlock()
			return nil, errors.New("cannot dispatch to closed session")
		}
	}
	adapter, ok := r.adapters[msg.Channel]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("no adapter registered for channel %s", msg.Channel)
	}

	if msg.ID == "" {
		id, err := randomID("out")
		if err != nil {
			return nil, err
		}
		msg.ID = id
	}
	msg.SentAt = time.Now().UTC()

	if err := adapter.Send(ctx, msg); err != nil {
		return nil, err
	}
	out := msg
	return &out, nil
}

func randomID(prefix string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(buf), nil
}
