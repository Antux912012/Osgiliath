// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package livechat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Operation names supported by AIAssistantOps inside live chat.
const (
	OpCreateCase   = "create_case"
	OpUpdateStatus = "update_status"
	OpLookupPNR    = "lookup_pnr"
	OpBookSlot     = "book_slot"
	OpSendReply    = "send_reply"

	defaultMaxReceipts = 2048
)

// OperationRequest describes a CRM action requested by the AI assistant.
type OperationRequest struct {
	Operation string            `json:"operation"`
	TenantID  string            `json:"tenant_id"`
	SessionID string            `json:"session_id"`
	Channel   Channel           `json:"channel"`
	ActorID   string            `json:"actor_id"`
	Params    map[string]string `json:"params"`
}

// AuditMetadata records trace and actor context for each executed CRM operation.
type AuditMetadata struct {
	TraceID     string    `json:"trace_id"`
	Operation   string    `json:"operation"`
	TenantID    string    `json:"tenant_id"`
	SessionID   string    `json:"session_id"`
	Channel     Channel   `json:"channel"`
	ActorID     string    `json:"actor_id"`
	InputDigest string    `json:"input_digest"`
	RecordedAt  time.Time `json:"recorded_at"`
}

// ActionReceipt is the structured result returned by AIAssistantOps.Execute.
type ActionReceipt struct {
	ReceiptID  string            `json:"receipt_id"`
	Operation  string            `json:"operation"`
	Status     string            `json:"status"`
	Result     map[string]string `json:"result"`
	Audit      AuditMetadata     `json:"audit"`
	ExecutedAt time.Time         `json:"executed_at"`
}

// OperationHandler executes a custom CRM operation and returns result fields.
type OperationHandler func(ctx context.Context, req OperationRequest) (map[string]string, error)

// AIAssistantOps executes CRM operations inside live chat with audit receipts.
type AIAssistantOps struct {
	mu          sync.RWMutex
	router      *ChannelRouter
	handlers    map[string]OperationHandler
	maxReceipts int
	receipts    []ActionReceipt
}

// NewAIAssistantOps creates an AIAssistantOps instance bound to an optional ChannelRouter.
func NewAIAssistantOps(router *ChannelRouter, maxReceipts int) *AIAssistantOps {
	if maxReceipts <= 0 {
		maxReceipts = defaultMaxReceipts
	}
	ops := &AIAssistantOps{
		router:      router,
		handlers:    make(map[string]OperationHandler),
		maxReceipts: maxReceipts,
		receipts:    make([]ActionReceipt, 0, 64),
	}
	ops.registerDefaults()
	return ops
}

// RegisterHandler overrides or registers a handler for a supported CRM operation.
func (a *AIAssistantOps) RegisterHandler(operation string, handler OperationHandler) error {
	if !isSupportedOperation(operation) {
		return errors.New("unsupported crm operation")
	}
	if handler == nil {
		return errors.New("operation handler is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.handlers[operation] = handler
	return nil
}

// Execute validates and runs a CRM operation, returning a structured ActionReceipt.
func (a *AIAssistantOps) Execute(ctx context.Context, req OperationRequest) (*ActionReceipt, error) {
	req.Operation = strings.TrimSpace(req.Operation)
	req.TenantID = strings.TrimSpace(req.TenantID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.ActorID = strings.TrimSpace(req.ActorID)

	if !isSupportedOperation(req.Operation) {
		return nil, errors.New("unsupported crm operation")
	}
	if req.TenantID == "" {
		return nil, errors.New("tenant id is required")
	}
	if req.SessionID == "" {
		return nil, errors.New("session id is required")
	}
	if req.ActorID == "" {
		req.ActorID = "ai_assistant"
	}

	a.mu.RLock()
	handler := a.handlers[req.Operation]
	a.mu.RUnlock()
	if handler == nil {
		return nil, errors.New("operation handler not configured")
	}

	result, err := handler(ctx, req)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	receiptID, err := randomID("rcpt")
	if err != nil {
		return nil, err
	}
	traceID, err := randomID("trc")
	if err != nil {
		return nil, err
	}

	receipt := ActionReceipt{
		ReceiptID: receiptID,
		Operation: req.Operation,
		Status:    "succeeded",
		Result:    result,
		Audit: AuditMetadata{
			TraceID:     traceID,
			Operation:   req.Operation,
			TenantID:    req.TenantID,
			SessionID:   req.SessionID,
			Channel:     req.Channel,
			ActorID:     req.ActorID,
			InputDigest: digestParams(req.Params),
			RecordedAt:  now,
		},
		ExecutedAt: now,
	}

	a.mu.Lock()
	if len(a.receipts) >= a.maxReceipts {
		copy(a.receipts, a.receipts[1:])
		a.receipts[len(a.receipts)-1] = receipt
	} else {
		a.receipts = append(a.receipts, receipt)
	}
	a.mu.Unlock()

	copyOut := receipt
	return &copyOut, nil
}

// Receipts returns a bounded copy of recorded action receipts.
func (a *AIAssistantOps) Receipts() []ActionReceipt {
	a.mu.RLock()
	defer a.mu.RUnlock()

	out := make([]ActionReceipt, len(a.receipts))
	copy(out, a.receipts)
	return out
}

func (a *AIAssistantOps) registerDefaults() {
	a.handlers[OpCreateCase] = func(_ context.Context, req OperationRequest) (map[string]string, error) {
		subject := strings.TrimSpace(req.Params["subject"])
		if subject == "" {
			return nil, errors.New("case subject is required")
		}
		caseID, err := randomID("case")
		if err != nil {
			return nil, err
		}
		priority := strings.TrimSpace(req.Params["priority"])
		if priority == "" {
			priority = "normal"
		}
		return map[string]string{
			"case_id":  caseID,
			"subject":  subject,
			"priority": priority,
			"status":   "open",
		}, nil
	}

	a.handlers[OpUpdateStatus] = func(_ context.Context, req OperationRequest) (map[string]string, error) {
		caseID := strings.TrimSpace(req.Params["case_id"])
		status := strings.TrimSpace(req.Params["status"])
		if caseID == "" || status == "" {
			return nil, errors.New("case id and status are required")
		}
		return map[string]string{
			"case_id": caseID,
			"status":  status,
		}, nil
	}

	a.handlers[OpLookupPNR] = func(_ context.Context, req OperationRequest) (map[string]string, error) {
		pnr := strings.ToUpper(strings.TrimSpace(req.Params["pnr"]))
		if len(pnr) < 5 || len(pnr) > 8 {
			return nil, errors.New("pnr code must be 5 to 8 characters")
		}
		return map[string]string{
			"pnr":    pnr,
			"status": "confirmed",
		}, nil
	}

	a.handlers[OpBookSlot] = func(_ context.Context, req OperationRequest) (map[string]string, error) {
		slotTime := strings.TrimSpace(req.Params["slot_time"])
		resourceID := strings.TrimSpace(req.Params["resource_id"])
		if slotTime == "" || resourceID == "" {
			return nil, errors.New("slot time and resource id are required")
		}
		bookingID, err := randomID("bkg")
		if err != nil {
			return nil, err
		}
		return map[string]string{
			"booking_id":  bookingID,
			"resource_id": resourceID,
			"slot_time":   slotTime,
			"status":      "booked",
		}, nil
	}

	a.handlers[OpSendReply] = func(ctx context.Context, req OperationRequest) (map[string]string, error) {
		recipientID := strings.TrimSpace(req.Params["recipient_id"])
		text := strings.TrimSpace(req.Params["text"])
		if recipientID == "" || text == "" {
			return nil, errors.New("recipient id and reply text are required")
		}
		if a.router == nil {
			return map[string]string{
				"recipient_id": recipientID,
				"delivery":     "queued",
			}, nil
		}
		sent, err := a.router.Dispatch(ctx, OutboundMessage{
			TenantID:    req.TenantID,
			Channel:     req.Channel,
			RecipientID: recipientID,
			SessionID:   req.SessionID,
			Text:        text,
		})
		if err != nil {
			return nil, err
		}
		return map[string]string{
			"message_id":   sent.ID,
			"recipient_id": sent.RecipientID,
			"delivery":     "sent",
		}, nil
	}
}

func isSupportedOperation(op string) bool {
	switch op {
	case OpCreateCase, OpUpdateStatus, OpLookupPNR, OpBookSlot, OpSendReply:
		return true
	default:
		return false
	}
}

func digestParams(params map[string]string) string {
	if len(params) == 0 {
		return ""
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	ordered := make(map[string]string, len(params))
	for _, k := range keys {
		ordered[k] = params[k]
	}
	raw, _ := json.Marshal(ordered)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
