// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package livechat

import (
	"context"
	"sync"
	"testing"
)

type recordingAdapter struct {
	mu   sync.Mutex
	sent []OutboundMessage
}

func (a *recordingAdapter) Send(_ context.Context, msg OutboundMessage) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sent = append(a.sent, msg)
	return nil
}

func TestNormalizeWebhookAllChannels(t *testing.T) {
	cases := []struct {
		name     string
		channel  Channel
		payload  string
		wantUser string
		wantText string
	}{
		{
			name:     "whatsapp",
			channel:  ChannelWhatsApp,
			payload:  `{"entry":[{"changes":[{"value":{"messages":[{"id":"wamid.1","from":"39333123456","text":{"body":"Hello WA"}}]}}]}]}`,
			wantUser: "39333123456",
			wantText: "Hello WA",
		},
		{
			name:     "viber",
			channel:  ChannelViber,
			payload:  `{"event":"message","message_token":991,"sender":{"id":"viber-u1"},"message":{"text":"Hello Viber"}}`,
			wantUser: "viber-u1",
			wantText: "Hello Viber",
		},
		{
			name:     "telegram",
			channel:  ChannelTelegram,
			payload:  `{"message":{"message_id":77,"from":{"id":555},"chat":{"id":555},"text":"Hello TG"}}`,
			wantUser: "555",
			wantText: "Hello TG",
		},
		{
			name:     "wechat",
			channel:  ChannelWeChat,
			payload:  `{"MsgId":"wc-1","FromUserName":"wx_user_9","Content":"Hello WeChat","MsgType":"text"}`,
			wantUser: "wx_user_9",
			wantText: "Hello WeChat",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := NormalizeWebhook("tenant-1", tc.channel, []byte(tc.payload))
			if err != nil {
				t.Fatalf("NormalizeWebhook failed: %v", err)
			}
			if msg.ExternalUserID != tc.wantUser || msg.Text != tc.wantText {
				t.Fatalf("unexpected normalized message: %+v", msg)
			}
		})
	}

	if _, err := NormalizeWebhook("tenant-1", Channel("sms"), []byte(`{}`)); err == nil {
		t.Fatal("expected error for unsupported channel")
	}
}

func TestChannelRouterSessionsAndDispatch(t *testing.T) {
	router := NewChannelRouter(10)
	adapter := &recordingAdapter{}
	if err := router.RegisterAdapter(ChannelTelegram, adapter); err != nil {
		t.Fatalf("RegisterAdapter failed: %v", err)
	}

	ses, err := router.OpenSession("tenant-1", ChannelTelegram, "555")
	if err != nil {
		t.Fatalf("OpenSession failed: %v", err)
	}
	if ses.State != StateQueued {
		t.Fatalf("expected queued state, got %s", ses.State)
	}

	// Reopening before close returns the same session.
	ses2, err := router.OpenSession("tenant-1", ChannelTelegram, "555")
	if err != nil || ses2.ID != ses.ID {
		t.Fatalf("expected existing session %s, got %+v (err=%v)", ses.ID, ses2, err)
	}

	if err := router.TransitionSession(ses.ID, StateActive); err != nil {
		t.Fatalf("TransitionSession active failed: %v", err)
	}
	if err := router.TransitionSession(ses.ID, StateIdle); err != nil {
		t.Fatalf("TransitionSession idle failed: %v", err)
	}

	out, err := router.Dispatch(context.Background(), OutboundMessage{
		TenantID:    "tenant-1",
		Channel:     ChannelTelegram,
		RecipientID: "555",
		SessionID:   ses.ID,
		Text:        "How can I help?",
	})
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if out.ID == "" || len(adapter.sent) != 1 {
		t.Fatalf("expected 1 sent message, got %d", len(adapter.sent))
	}

	if err := router.TransitionSession(ses.ID, StateClosed); err != nil {
		t.Fatalf("TransitionSession closed failed: %v", err)
	}
	if err := router.TransitionSession(ses.ID, StateActive); err == nil {
		t.Fatal("expected error transitioning closed session")
	}
	if _, err := router.Dispatch(context.Background(), OutboundMessage{
		TenantID:    "tenant-1",
		Channel:     ChannelTelegram,
		RecipientID: "555",
		SessionID:   ses.ID,
		Text:        "Late reply",
	}); err == nil {
		t.Fatal("expected error dispatching to closed session")
	}
}

func TestAIAssistantOps(t *testing.T) {
	router := NewChannelRouter(10)
	adapter := &recordingAdapter{}
	if err := router.RegisterAdapter(ChannelWhatsApp, adapter); err != nil {
		t.Fatalf("RegisterAdapter failed: %v", err)
	}
	ses, err := router.OpenSession("tenant-1", ChannelWhatsApp, "39333123456")
	if err != nil {
		t.Fatalf("OpenSession failed: %v", err)
	}

	ops := NewAIAssistantOps(router, 4)
	ctx := context.Background()

	tests := []struct {
		op     string
		params map[string]string
	}{
		{OpCreateCase, map[string]string{"subject": "Baggage delay", "priority": "high"}},
		{OpUpdateStatus, map[string]string{"case_id": "case_1", "status": "resolved"}},
		{OpLookupPNR, map[string]string{"pnr": "AB12CD"}},
		{OpBookSlot, map[string]string{"resource_id": "desk-2", "slot_time": "2026-12-17T10:00:00Z"}},
		{OpSendReply, map[string]string{"recipient_id": "39333123456", "text": "Your slot is booked."}},
	}

	for _, tc := range tests {
		rcpt, err := ops.Execute(ctx, OperationRequest{
			Operation: tc.op,
			TenantID:  "tenant-1",
			SessionID: ses.ID,
			Channel:   ChannelWhatsApp,
			ActorID:   "agent-ai-1",
			Params:    tc.params,
		})
		if err != nil {
			t.Fatalf("Execute(%s) failed: %v", tc.op, err)
		}
		if rcpt.Status != "succeeded" || rcpt.Audit.TraceID == "" || rcpt.Audit.InputDigest == "" {
			t.Fatalf("unexpected receipt for %s: %+v", tc.op, rcpt)
		}
	}

	// Verify bounded receipt capacity (maxReceipts = 4, 5 executed -> 4 retained).
	if got := len(ops.Receipts()); got != 4 {
		t.Fatalf("expected 4 bounded receipts, got %d", got)
	}
	if len(adapter.sent) != 1 {
		t.Fatalf("expected 1 outbound message from send_reply, got %d", len(adapter.sent))
	}
}
