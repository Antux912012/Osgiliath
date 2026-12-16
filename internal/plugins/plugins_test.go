// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package plugins

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWASMRunner(t *testing.T) {
	runner := NewWASMRunner()
	err := runner.Register(PluginManifest{
		ID:      "noop-plugin",
		Name:    "No-Op Plugin",
		Version: "1.0.0",
		Limits:  ResourceLimits{MaxMemoryPages: 16},
	})
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if len(runner.List()) != 1 {
		t.Fatalf("expected 1 manifest, got %d", len(runner.List()))
	}

	// Minimal valid WASM binary header (magic + version 1).
	minimalWASM := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	if _, err := runner.Execute(context.Background(), "noop-plugin", minimalWASM); err != nil {
		t.Fatalf("Execute minimal WASM failed: %v", err)
	}
}

func TestWebhookDispatcherAndConnectors(t *testing.T) {
	secret := "top-secret-key"
	payload := []byte(`{"event":"case.created"}`)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sig := r.Header.Get(SignatureHeader)
		if !VerifySignature(secret, payload, sig) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	d := NewWebhookDispatcher()
	if err := d.Dispatch(context.Background(), ts.URL, secret, payload); err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}

	conns := StarterConnectors()
	if len(conns) != 9 {
		t.Fatalf("expected 9 starter connectors, got %d", len(conns))
	}
}

func TestWebhookAsyncRetryHonorRetryAfterAndDLQ(t *testing.T) {
	secret := "dlq-secret"
	payload := []byte(`{"event":"case.updated"}`)
	var calls atomic.Int32
	var shouldFail atomic.Bool
	shouldFail.Store(true)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if shouldFail.Load() {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()

	d := NewWebhookDispatcher()
	d.BaseBackoff = 5 * time.Millisecond
	d.MaxBackoff = 20 * time.Millisecond
	d.MaxAttempts = 3
	d.StartWorkers(1)
	defer d.Close()

	if err := d.Enqueue(WebhookJob{
		ID:        "job-1",
		TargetURL: ts.URL,
		Secret:    secret,
		Payload:   payload,
	}); err != nil {
		t.Fatalf("Enqueue failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(d.ListDLQ()) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	dlq := d.ListDLQ()
	if len(dlq) != 1 || dlq[0].ID != "job-1" || dlq[0].Attempts != 3 {
		t.Fatalf("expected 1 DLQ entry with 3 attempts, got %+v", dlq)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 delivery attempts, got %d", calls.Load())
	}

	// Verify Retry-After is honored when larger than exponential backoff.
	if delay := d.backoffDelay(0, 2*time.Second); delay < 2*time.Second {
		t.Fatalf("expected Retry-After >= 2s, got %v", delay)
	}

	// Replay DLQ after endpoint recovers.
	shouldFail.Store(false)
	if err := d.ReplayDLQ(context.Background(), "job-1"); err != nil {
		t.Fatalf("ReplayDLQ failed: %v", err)
	}
	if len(d.ListDLQ()) != 0 {
		t.Fatalf("expected DLQ to be empty after replay, got %+v", d.ListDLQ())
	}
}
