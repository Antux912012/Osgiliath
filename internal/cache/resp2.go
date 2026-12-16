// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package cache

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type resp2Client struct {
	addr     string
	password string
	pool     chan net.Conn
	timeout  time.Duration
	mu       sync.Mutex
	closed   bool
}

func newRESP2Client(redisURL string) (*resp2Client, error) {
	addr := strings.TrimSpace(redisURL)
	var password string

	if strings.Contains(addr, "://") {
		u, err := url.Parse(addr)
		if err != nil || u.Host == "" {
			return nil, errors.New("invalid REDIS_URL")
		}
		addr = u.Host
		if u.User != nil {
			password, _ = u.User.Password()
		}
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, "6379")
	}

	return &resp2Client{
		addr:     addr,
		password: password,
		pool:     make(chan net.Conn, 8), // Bounded pool for <= 8 GB RAM.
		timeout:  3 * time.Second,
	}, nil
}

func (c *resp2Client) getConn(ctx context.Context) (net.Conn, error) {
	select {
	case conn := <-c.pool:
		return conn, nil
	default:
	}

	dialer := net.Dialer{Timeout: c.timeout}
	conn, err := dialer.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return nil, err
	}
	if c.password != "" {
		if _, err := c.execOnConn(ctx, conn, "AUTH", c.password); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return conn, nil
}

func (c *resp2Client) putConn(conn net.Conn) {
	if conn == nil {
		return
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		_ = conn.Close()
		return
	}
	select {
	case c.pool <- conn:
	default:
		_ = conn.Close()
	}
}

func (c *resp2Client) close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	for {
		select {
		case conn := <-c.pool:
			_ = conn.Close()
		default:
			return nil
		}
	}
}

func (c *resp2Client) exec(ctx context.Context, args ...string) (any, error) {
	conn, err := c.getConn(ctx)
	if err != nil {
		return nil, err
	}
	res, err := c.execOnConn(ctx, conn, args...)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	c.putConn(conn)
	return res, nil
}

func (c *resp2Client) execOnConn(ctx context.Context, conn net.Conn, args ...string) (any, error) {
	deadline := time.Now().Add(c.timeout)
	if ctx != nil {
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
	}
	_ = conn.SetDeadline(deadline)

	var sb strings.Builder
	sb.WriteString("*")
	sb.WriteString(strconv.Itoa(len(args)))
	sb.WriteString("\r\n")
	for _, a := range args {
		sb.WriteString("$")
		sb.WriteString(strconv.Itoa(len(a)))
		sb.WriteString("\r\n")
		sb.WriteString(a)
		sb.WriteString("\r\n")
	}

	if _, err := io.WriteString(conn, sb.String()); err != nil {
		return nil, err
	}
	return readRESP2Reply(bufio.NewReader(conn))
}

func readRESP2Reply(r *bufio.Reader) (any, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(line, "\r\n")
	if len(line) == 0 {
		return nil, errors.New("empty RESP2 reply")
	}

	prefix := line[0]
	body := line[1:]

	switch prefix {
	case '+':
		return body, nil
	case '-':
		return nil, errors.New(body)
	case ':':
		n, err := strconv.ParseInt(body, 10, 64)
		if err != nil {
			return nil, err
		}
		return n, nil
	case '$':
		n, err := strconv.Atoi(body)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return buf[:n], nil
	case '*':
		n, err := strconv.Atoi(body)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		arr := make([]any, n)
		for i := 0; i < n; i++ {
			v, err := readRESP2Reply(r)
			if err != nil {
				return nil, err
			}
			arr[i] = v
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("unexpected RESP2 prefix %q", prefix)
	}
}
