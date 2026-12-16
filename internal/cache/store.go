// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package cache

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type memItem struct {
	val       []byte
	expiresAt time.Time
}

// Store provides unified cache, distributed lock, and pub/sub operations.
type Store struct {
	redis      *resp2Client
	mu         sync.RWMutex
	items      map[string]memItem
	subs       map[string]map[chan []byte]struct{}
	maxEntries int
	drops      atomic.Uint64
}

// NewStore creates a Redis-backed Store when redisURL is set, or an in-memory Store.
func NewStore(redisURL string) (*Store, error) {
	s := &Store{
		items:      make(map[string]memItem),
		subs:       make(map[string]map[chan []byte]struct{}),
		maxEntries: 10000, // Bounded for <= 8 GB RAM systems.
	}
	if strings.TrimSpace(redisURL) != "" {
		client, err := newRESP2Client(redisURL)
		if err != nil {
			return nil, err
		}
		s.redis = client
	}
	return s, nil
}

// IsRemote reports whether the store uses a remote Redis server.
func (s *Store) IsRemote() bool {
	return s.redis != nil
}

// Close releases network resources held by the store.
func (s *Store) Close() error {
	if s.redis != nil {
		return s.redis.close()
	}
	return nil
}

// Ping verifies store availability.
func (s *Store) Ping(ctx context.Context) error {
	if s.redis != nil {
		res, err := s.redis.exec(ctx, "PING")
		if err != nil {
			return err
		}
		if str, ok := res.(string); !ok || !strings.EqualFold(str, "PONG") {
			return errors.New("unexpected PING response")
		}
		return nil
	}
	return nil
}

// Get retrieves a value by key.
func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if s.redis != nil {
		res, err := s.redis.exec(ctx, "GET", key)
		if err != nil {
			return nil, false, err
		}
		if res == nil {
			return nil, false, nil
		}
		b, ok := res.([]byte)
		if !ok {
			return nil, false, errors.New("unexpected GET reply type")
		}
		return b, true, nil
	}

	now := time.Now()
	s.mu.RLock()
	item, ok := s.items[key]
	s.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	if !item.expiresAt.IsZero() && now.After(item.expiresAt) {
		s.mu.Lock()
		delete(s.items, key)
		s.mu.Unlock()
		return nil, false, nil
	}
	cp := make([]byte, len(item.val))
	copy(cp, item.val)
	return cp, true, nil
}

// Set stores a value with an optional TTL.
func (s *Store) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if s.redis != nil {
		if ttl > 0 {
			secs := int64(ttl.Seconds())
			if secs < 1 {
				secs = 1
			}
			_, err := s.redis.exec(ctx, "SET", key, string(val), "EX", strconv.FormatInt(secs, 10))
			return err
		}
		_, err := s.redis.exec(ctx, "SET", key, string(val))
		return err
	}

	cp := make([]byte, len(val))
	copy(cp, val)
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) >= s.maxEntries {
		s.evictOneLocked(time.Now())
	}
	s.items[key] = memItem{val: cp, expiresAt: exp}
	return nil
}

// Del removes a key from the store.
func (s *Store) Del(ctx context.Context, key string) error {
	if s.redis != nil {
		_, err := s.redis.exec(ctx, "DEL", key)
		return err
	}
	s.mu.Lock()
	delete(s.items, key)
	s.mu.Unlock()
	return nil
}

// AcquireLock attempts to acquire a distributed lock using SET NX PX semantics.
func (s *Store) AcquireLock(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	if key == "" || token == "" || ttl <= 0 {
		return false, errors.New("key, token, and positive ttl are required")
	}
	if s.redis != nil {
		ms := ttl.Milliseconds()
		if ms < 1 {
			ms = 1
		}
		res, err := s.redis.exec(ctx, "SET", key, token, "NX", "PX", strconv.FormatInt(ms, 10))
		if err != nil {
			return false, err
		}
		if res == nil {
			return false, nil
		}
		str, ok := res.(string)
		return ok && strings.EqualFold(str, "OK"), nil
	}

	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.items[key]; ok {
		if existing.expiresAt.IsZero() || now.Before(existing.expiresAt) {
			return false, nil
		}
	}
	s.items[key] = memItem{
		val:       []byte(token),
		expiresAt: now.Add(ttl),
	}
	return true, nil
}

// ReleaseLock releases a lock only if the stored token matches.
func (s *Store) ReleaseLock(ctx context.Context, key, token string) (bool, error) {
	if key == "" || token == "" {
		return false, errors.New("key and token are required")
	}
	if s.redis != nil {
		val, ok, err := s.Get(ctx, key)
		if err != nil || !ok {
			return false, err
		}
		if string(val) != token {
			return false, nil
		}
		if err := s.Del(ctx, key); err != nil {
			return false, err
		}
		return true, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.items[key]
	if !ok || string(existing.val) != token {
		return false, nil
	}
	delete(s.items, key)
	return true, nil
}

// Publish sends a message to a pub/sub channel and returns subscriber count.
func (s *Store) Publish(ctx context.Context, channel string, payload []byte) (int64, error) {
	if s.redis != nil {
		res, err := s.redis.exec(ctx, "PUBLISH", channel, string(payload))
		if err != nil {
			return 0, err
		}
		n, _ := res.(int64)
		return n, nil
	}

	s.mu.RLock()
	subs := s.subs[channel]
	var count int64
	for ch := range subs {
		cp := make([]byte, len(payload))
		copy(cp, payload)
		select {
		case ch <- cp:
			count++
		default:
			// Drop for slow consumers to keep memory bounded.
			s.drops.Add(1)
		}
	}
	s.mu.RUnlock()
	return count, nil
}

// DropCount returns the number of pub/sub messages dropped due to full subscriber channels.
func (s *Store) DropCount() uint64 {
	return s.drops.Load()
}

// MGet retrieves multiple keys in a single operation.
func (s *Store) MGet(ctx context.Context, keys ...string) map[string][]byte {
	out := make(map[string][]byte, len(keys))
	if len(keys) == 0 {
		return out
	}
	if s.redis != nil {
		args := make([]string, 0, len(keys)+1)
		args = append(args, "MGET")
		args = append(args, keys...)
		res, err := s.redis.exec(ctx, args...)
		if err != nil {
			return out
		}
		if arr, ok := res.([]any); ok {
			for i, item := range arr {
				if i >= len(keys) || item == nil {
					continue
				}
				if b, ok := item.([]byte); ok {
					out[keys[i]] = b
				}
			}
		}
		return out
	}

	now := time.Now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range keys {
		item, ok := s.items[k]
		if !ok {
			continue
		}
		if !item.expiresAt.IsZero() && now.After(item.expiresAt) {
			continue
		}
		cp := make([]byte, len(item.val))
		copy(cp, item.val)
		out[k] = cp
	}
	return out
}

// Subscribe registers an in-memory subscriber for channel and returns an unsubscribe func.
func (s *Store) Subscribe(_ context.Context, channel string) (<-chan []byte, func(), error) {
	ch := make(chan []byte, 64)
	s.mu.Lock()
	if s.subs[channel] == nil {
		s.subs[channel] = make(map[chan []byte]struct{})
	}
	s.subs[channel][ch] = struct{}{}
	s.mu.Unlock()

	unsub := func() {
		s.mu.Lock()
		if m, ok := s.subs[channel]; ok {
			delete(m, ch)
			if len(m) == 0 {
				delete(s.subs, channel)
			}
		}
		s.mu.Unlock()
		close(ch)
	}
	return ch, unsub, nil
}

func (s *Store) evictOneLocked(now time.Time) {
	for k, v := range s.items {
		if !v.expiresAt.IsZero() && now.After(v.expiresAt) {
			delete(s.items, k)
			return
		}
	}
	for k := range s.items {
		delete(s.items, k)
		return
	}
}
