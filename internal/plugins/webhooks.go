// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package plugins

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const SignatureHeader = "X-Osgiliath-Signature"

const (
	defaultQueueSize  = 256
	defaultMaxDLQ     = 512
	defaultMaxAttempt = 3
	maxDrainBytes     = 1 << 20 // 1 MiB cap to keep memory bounded on <= 8 GB RAM hosts.
)

// WebhookJob represents an asynchronous webhook delivery task.
type WebhookJob struct {
	ID          string
	TargetURL   string
	Secret      string
	Payload     []byte
	MaxAttempts int
}

// DeadLetterEntry records a webhook job that exhausted all retry attempts.
type DeadLetterEntry struct {
	ID        string
	Job       WebhookJob
	Attempts  int
	LastError string
	FailedAt  time.Time
}

type webhookStatusError struct {
	StatusCode int
	RetryAfter time.Duration
}

func (e *webhookStatusError) Error() string {
	return fmt.Sprintf("Webhook delivery failed with status %d.", e.StatusCode)
}

// SignPayload computes an HMAC-SHA256 signature header value ("sha256=<hex>").
func SignPayload(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature checks an incoming HMAC-SHA256 signature header in constant time.
func VerifySignature(secret string, payload []byte, header string) bool {
	if secret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	expected := SignPayload(secret, payload)
	return hmac.Equal([]byte(expected), []byte(header))
}

// WebhookDispatcher sends signed JSON webhooks with retries and a dead-letter queue.
type WebhookDispatcher struct {
	Client      *http.Client
	BaseBackoff time.Duration
	MaxBackoff  time.Duration
	MaxAttempts int

	mu       sync.RWMutex
	dlq      []DeadLetterEntry
	maxDLQ   int
	queue    chan WebhookJob
	stopOnce sync.Once
	wg       sync.WaitGroup
	ctx      context.Context
	cancel   context.CancelFunc
	closed   bool
}

// NewWebhookDispatcher creates a bounded webhook dispatcher with retry and DLQ support.
func NewWebhookDispatcher() *WebhookDispatcher {
	ctx, cancel := context.WithCancel(context.Background())
	return &WebhookDispatcher{
		Client:      &http.Client{Timeout: 5 * time.Second},
		BaseBackoff: 100 * time.Millisecond,
		MaxBackoff:  5 * time.Second,
		MaxAttempts: defaultMaxAttempt,
		dlq:         make([]DeadLetterEntry, 0, 16),
		maxDLQ:      defaultMaxDLQ,
		queue:       make(chan WebhookJob, defaultQueueSize),
		ctx:         ctx,
		cancel:      cancel,
	}
}

// StartWorkers launches n bounded background workers to process queued webhook jobs.
func (d *WebhookDispatcher) StartWorkers(n int) {
	if n <= 0 {
		n = 1
	}
	for i := 0; i < n; i++ {
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			for {
				select {
				case <-d.ctx.Done():
					return
				case job, ok := <-d.queue:
					if !ok {
						return
					}
					d.deliverWithRetry(d.ctx, job)
				}
			}
		}()
	}
}

// Close stops background workers and waits for active deliveries to finish.
func (d *WebhookDispatcher) Close() {
	d.stopOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		d.mu.Unlock()
		d.cancel()
		close(d.queue)
		d.wg.Wait()
	})
}

// Enqueue submits a webhook job to the bounded async worker queue.
func (d *WebhookDispatcher) Enqueue(job WebhookJob) error {
	if job.TargetURL == "" || job.Secret == "" {
		return errors.New("Target URL and signing secret are required.")
	}
	if job.ID == "" {
		job.ID = fmt.Sprintf("wh-%d", time.Now().UnixNano())
	}
	cp := make([]byte, len(job.Payload))
	copy(cp, job.Payload)
	job.Payload = cp

	d.mu.RLock()
	closed := d.closed
	d.mu.RUnlock()
	if closed {
		return errors.New("Webhook dispatcher is closed.")
	}

	select {
	case d.queue <- job:
		return nil
	default:
		return errors.New("Webhook queue is full.")
	}
}

// Dispatch posts payload to targetURL with an HMAC-SHA256 signature header.
func (d *WebhookDispatcher) Dispatch(ctx context.Context, targetURL, secret string, payload []byte) error {
	if targetURL == "" || secret == "" {
		return errors.New("Target URL and signing secret are required.")
	}
	client := d.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(SignatureHeader, SignPayload(secret, payload))

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	// Drain body before closing so HTTP keep-alive connections can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes))
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		ra, _ := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		return &webhookStatusError{StatusCode: resp.StatusCode, RetryAfter: ra}
	}
	return nil
}

func (d *WebhookDispatcher) deliverWithRetry(ctx context.Context, job WebhookJob) {
	attempts := job.MaxAttempts
	if attempts <= 0 {
		attempts = d.MaxAttempts
	}
	if attempts <= 0 {
		attempts = defaultMaxAttempt
	}

	var lastErr error
	for i := 0; i < attempts; i++ {
		lastErr = d.Dispatch(ctx, job.TargetURL, job.Secret, job.Payload)
		if lastErr == nil {
			return
		}
		if i == attempts-1 {
			break
		}
		var retryAfter time.Duration
		var statusErr *webhookStatusError
		if errors.As(lastErr, &statusErr) {
			retryAfter = statusErr.RetryAfter
		}
		delay := d.backoffDelay(i, retryAfter)
		select {
		case <-ctx.Done():
			lastErr = ctx.Err()
			d.pushDLQ(job, i+1, lastErr.Error())
			return
		case <-time.After(delay):
		}
	}
	d.pushDLQ(job, attempts, lastErr.Error())
}

func (d *WebhookDispatcher) backoffDelay(attempt int, retryAfter time.Duration) time.Duration {
	base := d.BaseBackoff
	if base <= 0 {
		base = 100 * time.Millisecond
	}
	maxD := d.MaxBackoff
	if maxD <= 0 {
		maxD = 5 * time.Second
	}
	exp := base << attempt
	if exp > maxD || exp <= 0 {
		exp = maxD
	}
	jitter := time.Duration(0)
	if half := exp / 2; half > 0 {
		jitter = time.Duration(rand.Int64N(int64(half)))
	}
	delay := exp + jitter
	if retryAfter > delay {
		return retryAfter
	}
	return delay
}

func parseRetryAfter(val string, now time.Time) (time.Duration, bool) {
	s := strings.TrimSpace(val)
	if s == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(s); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if ts, err := http.ParseTime(s); err == nil {
		if d := ts.Sub(now); d > 0 {
			return d, true
		}
		return 0, false
	}
	return 0, false
}

func (d *WebhookDispatcher) pushDLQ(job WebhookJob, attempts int, lastErr string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.dlq) >= d.maxDLQ {
		copy(d.dlq, d.dlq[1:])
		d.dlq = d.dlq[:len(d.dlq)-1]
	}
	id := job.ID
	if id == "" {
		id = fmt.Sprintf("dlq-%d", time.Now().UnixNano())
	}
	d.dlq = append(d.dlq, DeadLetterEntry{
		ID:        id,
		Job:       job,
		Attempts:  attempts,
		LastError: lastErr,
		FailedAt:  time.Now().UTC(),
	})
}

// ListDLQ returns a copy of all dead-lettered webhook entries.
func (d *WebhookDispatcher) ListDLQ() []DeadLetterEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]DeadLetterEntry, len(d.dlq))
	copy(out, d.dlq)
	return out
}

// ReplayDLQ retries a dead-lettered webhook entry and removes it on success.
func (d *WebhookDispatcher) ReplayDLQ(ctx context.Context, id string) error {
	d.mu.Lock()
	idx := -1
	for i := range d.dlq {
		if d.dlq[i].ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		d.mu.Unlock()
		return errors.New("DLQ entry was not found.")
	}
	entry := d.dlq[idx]
	d.mu.Unlock()

	if err := d.Dispatch(ctx, entry.Job.TargetURL, entry.Job.Secret, entry.Job.Payload); err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.dlq {
		if d.dlq[i].ID == id {
			d.dlq = append(d.dlq[:i], d.dlq[i+1:]...)
			break
		}
	}
	return nil
}
