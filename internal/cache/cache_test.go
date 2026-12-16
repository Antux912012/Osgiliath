// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package cache

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInMemoryStoreCacheLockAndPubSub(t *testing.T) {
	st, err := NewStore("")
	if err != nil {
		t.Fatalf("NewStore empty failed: %v", err)
	}
	defer st.Close()
	if st.IsRemote() {
		t.Fatal("expected embedded store when REDIS_URL is empty")
	}

	ctx := context.Background()
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	if err := st.Set(ctx, "k1", []byte("v1"), 2*time.Second); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	got, ok, err := st.Get(ctx, "k1")
	if err != nil || !ok || !bytes.Equal(got, []byte("v1")) {
		t.Fatalf("Get mismatch: got=%q ok=%v err=%v", got, ok, err)
	}

	ok1, err := st.AcquireLock(ctx, "lock:1", "tokA", time.Second)
	if err != nil || !ok1 {
		t.Fatalf("expected first lock acquire to succeed, ok=%v err=%v", ok1, err)
	}
	ok2, err := st.AcquireLock(ctx, "lock:1", "tokB", time.Second)
	if err != nil || ok2 {
		t.Fatalf("expected second lock acquire to fail, ok=%v err=%v", ok2, err)
	}
	releasedWrong, _ := st.ReleaseLock(ctx, "lock:1", "tokB")
	if releasedWrong {
		t.Fatal("expected release with wrong token to fail")
	}
	released, err := st.ReleaseLock(ctx, "lock:1", "tokA")
	if err != nil || !released {
		t.Fatalf("expected release with matching token to succeed, err=%v", err)
	}

	ch, unsub, err := st.Subscribe(ctx, "events")
	if err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}
	defer unsub()

	n, err := st.Publish(ctx, "events", []byte("hello"))
	if err != nil || n != 1 {
		t.Fatalf("Publish failed: n=%d err=%v", n, err)
	}
	select {
	case msg := <-ch:
		if string(msg) != "hello" {
			t.Fatalf("unexpected pubsub message: %q", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for pubsub message")
	}

	// Test MGet.
	_ = st.Set(ctx, "mk1", []byte("mv1"), time.Minute)
	_ = st.Set(ctx, "mk2", []byte("mv2"), time.Minute)
	mres := st.MGet(ctx, "mk1", "mk2", "missing")
	if len(mres) != 2 || string(mres["mk1"]) != "mv1" || string(mres["mk2"]) != "mv2" {
		t.Fatalf("unexpected MGet result: %+v", mres)
	}

	// Test DropCount when subscriber channel (cap 64) overflows.
	for i := 0; i < 70; i++ {
		_, _ = st.Publish(ctx, "events", []byte("flood"))
	}
	if st.DropCount() == 0 {
		t.Fatal("expected DropCount > 0 when subscriber channel is full")
	}
}

func TestRESP2ClientAgainstMockServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	defer ln.Close()

	var mu sync.Mutex
	kv := make(map[string]string)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					args, err := readRESP2Command(r)
					if err != nil {
						return
					}
					cmd := strings.ToUpper(args[0])
					switch cmd {
					case "PING":
						_, _ = io.WriteString(c, "+PONG\r\n")
					case "SET":
						mu.Lock()
						_, exists := kv[args[1]]
						hasNX := len(args) > 3 && strings.ToUpper(args[3]) == "NX"
						if hasNX && exists {
							mu.Unlock()
							_, _ = io.WriteString(c, "$-1\r\n")
						} else {
							kv[args[1]] = args[2]
							mu.Unlock()
							_, _ = io.WriteString(c, "+OK\r\n")
						}
					case "GET":
						mu.Lock()
						v, ok := kv[args[1]]
						mu.Unlock()
						if !ok {
							_, _ = io.WriteString(c, "$-1\r\n")
						} else {
							_, _ = fmt.Fprintf(c, "$%d\r\n%s\r\n", len(v), v)
						}
					case "DEL":
						mu.Lock()
						delete(kv, args[1])
						mu.Unlock()
						_, _ = io.WriteString(c, ":1\r\n")
					case "PUBLISH":
						_, _ = io.WriteString(c, ":1\r\n")
					default:
						_, _ = io.WriteString(c, "-ERR unknown\r\n")
					}
				}
			}(conn)
		}
	}()

	st, err := NewStore("redis://" + ln.Addr().String())
	if err != nil {
		t.Fatalf("NewStore(redis) failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("RESP2 Ping failed: %v", err)
	}
	if err := st.Set(ctx, "rk", []byte("rv"), 5*time.Second); err != nil {
		t.Fatalf("RESP2 Set failed: %v", err)
	}
	got, ok, err := st.Get(ctx, "rk")
	if err != nil || !ok || string(got) != "rv" {
		t.Fatalf("RESP2 Get mismatch: got=%q ok=%v err=%v", got, ok, err)
	}
	locked, err := st.AcquireLock(ctx, "rlock", "tok1", time.Second)
	if err != nil || !locked {
		t.Fatalf("RESP2 AcquireLock failed: locked=%v err=%v", locked, err)
	}
	lockedAgain, err := st.AcquireLock(ctx, "rlock", "tok2", time.Second)
	if err != nil || lockedAgain {
		t.Fatalf("expected second RESP2 AcquireLock to fail, locked=%v err=%v", lockedAgain, err)
	}
	pubCount, err := st.Publish(ctx, "ch", []byte("msg"))
	if err != nil || pubCount != 1 {
		t.Fatalf("RESP2 Publish failed: count=%d err=%v", pubCount, err)
	}
}

func readRESP2Command(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return nil, fmt.Errorf("expected array")
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	args := make([]string, n)
	for i := 0; i < n; i++ {
		l, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		sz, err := strconv.Atoi(strings.TrimSuffix(l[1:], "\r\n"))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args[i] = string(buf[:sz])
	}
	return args, nil
}
