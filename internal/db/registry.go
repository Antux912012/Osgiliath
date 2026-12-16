// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// DriverInfo describes a supported database engine.
type DriverInfo struct {
	Name        string
	DisplayName string
	Protocol    string // "sql" or "http"
	DefaultPort int
	Schemes     []string
}

// ProbeFunc checks connectivity for a DSN without CGo.
type ProbeFunc func(ctx context.Context, dsn string) error

// Connection represents an opened database handle or probe connection.
type Connection struct {
	Driver   string
	DSN      string
	Protocol string
	SQL      *sql.DB
	HTTP     *http.Client
	probe    ProbeFunc
}

// Close releases underlying connection resources.
func (c *Connection) Close() error {
	if c == nil {
		return nil
	}
	if c.SQL != nil {
		return c.SQL.Close()
	}
	return nil
}

// PoolOptions bounds connection pool usage for <= 8 GB RAM hosts.
type PoolOptions struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	DialTimeout     time.Duration
}

// DefaultPoolOptions returns memory-safe pool defaults.
func DefaultPoolOptions() PoolOptions {
	return PoolOptions{
		MaxOpenConns:    10,
		MaxIdleConns:    2,
		ConnMaxLifetime: 15 * time.Minute,
		DialTimeout:     3 * time.Second,
	}
}

// Connector is a pluggable registry for universal database drivers.
type Connector struct {
	mu      sync.RWMutex
	drivers map[string]DriverInfo
	probes  map[string]ProbeFunc
	pool    PoolOptions
}

// NewConnector initializes a registry with all 9 supported drivers.
func NewConnector(opts ...PoolOptions) *Connector {
	pool := DefaultPoolOptions()
	if len(opts) > 0 {
		if opts[0].MaxOpenConns > 0 {
			pool.MaxOpenConns = opts[0].MaxOpenConns
		}
		if opts[0].MaxIdleConns > 0 {
			pool.MaxIdleConns = opts[0].MaxIdleConns
		}
		if opts[0].ConnMaxLifetime > 0 {
			pool.ConnMaxLifetime = opts[0].ConnMaxLifetime
		}
		if opts[0].DialTimeout > 0 {
			pool.DialTimeout = opts[0].DialTimeout
		}
	}

	c := &Connector{
		drivers: make(map[string]DriverInfo, 9),
		probes:  make(map[string]ProbeFunc, 9),
		pool:    pool,
	}
	for _, d := range defaultDrivers() {
		c.drivers[d.Name] = d
	}
	return c
}

func defaultDrivers() []DriverInfo {
	return []DriverInfo{
		{Name: "postgres", DisplayName: "PostgreSQL", Protocol: "sql", DefaultPort: 5432, Schemes: []string{"postgres", "postgresql"}},
		{Name: "mysql", DisplayName: "MySQL", Protocol: "sql", DefaultPort: 3306, Schemes: []string{"mysql"}},
		{Name: "mariadb", DisplayName: "MariaDB", Protocol: "sql", DefaultPort: 3306, Schemes: []string{"mariadb"}},
		{Name: "sqlite", DisplayName: "SQLite", Protocol: "sql", DefaultPort: 0, Schemes: []string{"sqlite", "sqlite3", "file"}},
		{Name: "duckdb", DisplayName: "DuckDB", Protocol: "sql", DefaultPort: 0, Schemes: []string{"duckdb"}},
		{Name: "clickhouse", DisplayName: "ClickHouse", Protocol: "http", DefaultPort: 8123, Schemes: []string{"clickhouse", "http", "https"}},
		{Name: "mssql", DisplayName: "Microsoft SQL Server", Protocol: "sql", DefaultPort: 1433, Schemes: []string{"mssql", "sqlserver"}},
		{Name: "oracle", DisplayName: "Oracle Database", Protocol: "sql", DefaultPort: 1521, Schemes: []string{"oracle"}},
		{Name: "cockroachdb", DisplayName: "CockroachDB", Protocol: "sql", DefaultPort: 26257, Schemes: []string{"cockroachdb", "cockroach"}},
	}
}

// RegisterDriver adds or replaces a driver descriptor and optional probe.
func (c *Connector) RegisterDriver(info DriverInfo, probe ProbeFunc) error {
	name := strings.ToLower(strings.TrimSpace(info.Name))
	if name == "" {
		return errors.New("driver name is required")
	}
	info.Name = name
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drivers[name] = info
	if probe != nil {
		c.probes[name] = probe
	}
	return nil
}

// ListDrivers returns all registered database drivers sorted by name.
func (c *Connector) ListDrivers() []DriverInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]DriverInfo, 0, len(c.drivers))
	for _, d := range c.drivers {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// DetectDriver inspects a DSN and returns the matching driver name.
func (c *Connector) DetectDriver(dsn string) (string, error) {
	raw := strings.TrimSpace(dsn)
	if raw == "" {
		return "", errors.New("database DSN is empty")
	}
	lower := strings.ToLower(raw)

	if lower == ":memory:" || strings.HasSuffix(lower, ".sqlite") || strings.HasSuffix(lower, ".sqlite3") {
		return "sqlite", nil
	}
	if strings.HasSuffix(lower, ".duckdb") {
		return "duckdb", nil
	}
	if strings.HasPrefix(lower, "file:") {
		return "sqlite", nil
	}

	if idx := strings.Index(lower, "://"); idx > 0 {
		scheme := lower[:idx]
		c.mu.RLock()
		for _, d := range c.drivers {
			if slices.Contains(d.Schemes, scheme) {
				c.mu.RUnlock()
				return d.Name, nil
			}
		}
		c.mu.RUnlock()
	}

	// Handle key-value DSNs without URL schemes.
	if strings.Contains(lower, "server=") && strings.Contains(lower, "database=") {
		return "mssql", nil
	}
	if strings.Contains(lower, "host=") && strings.Contains(lower, "dbname=") {
		return "postgres", nil
	}

	return "", fmt.Errorf("cannot detect database driver from DSN")
}

// Open inspects the DSN and opens a database/sql handle or probe connection.
func (c *Connector) Open(ctx context.Context, dsn string) (*Connection, error) {
	driver, err := c.DetectDriver(dsn)
	if err != nil {
		return nil, err
	}

	c.mu.RLock()
	info, ok := c.drivers[driver]
	probe := c.probes[driver]
	c.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("driver %q is not registered", driver)
	}

	conn := &Connection{
		Driver:   driver,
		DSN:      dsn,
		Protocol: info.Protocol,
		HTTP:     &http.Client{Timeout: c.pool.DialTimeout},
		probe:    probe,
	}

	// Attach *sql.DB only if a matching database/sql driver is linked.
	if slices.Contains(sql.Drivers(), driver) {
		db, err := sql.Open(driver, dsn)
		if err != nil {
			return nil, err
		}
		db.SetMaxOpenConns(c.pool.MaxOpenConns)
		db.SetMaxIdleConns(c.pool.MaxIdleConns)
		db.SetConnMaxLifetime(c.pool.ConnMaxLifetime)
		conn.SQL = db
	}

	if ctx != nil && ctx.Err() != nil {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	return conn, nil
}

// HealthCheck verifies database reachability via sql.DB, custom probe, HTTP, or TCP.
func (c *Connector) HealthCheck(ctx context.Context, conn *Connection) error {
	if conn == nil {
		return errors.New("connection is nil")
	}
	if conn.SQL != nil {
		return conn.SQL.PingContext(ctx)
	}
	if conn.probe != nil {
		return conn.probe(ctx, conn.DSN)
	}

	if conn.Driver == "sqlite" || conn.Driver == "duckdb" {
		if strings.Contains(strings.ToLower(conn.DSN), ":memory:") {
			return nil
		}
	}

	if conn.Protocol == "http" {
		return c.httpPing(ctx, conn)
	}
	return c.tcpPing(ctx, conn)
}

func (c *Connector) httpPing(ctx context.Context, conn *Connection) error {
	u, err := url.Parse(conn.DSN)
	if err != nil || u.Host == "" {
		return errors.New("invalid HTTP database DSN")
	}
	scheme := u.Scheme
	if scheme == "clickhouse" {
		scheme = "http"
	}
	pingURL := fmt.Sprintf("%s://%s/ping", scheme, u.Host)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pingURL, nil)
	if err != nil {
		return err
	}
	resp, err := conn.HTTP.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("database HTTP probe returned status %d", resp.StatusCode)
	}
	return nil
}

func (c *Connector) tcpPing(ctx context.Context, conn *Connection) error {
	u, err := url.Parse(conn.DSN)
	if err != nil || u.Host == "" {
		return errors.New("cannot extract host from DSN for TCP probe")
	}
	host := u.Host
	if _, _, err := net.SplitHostPort(host); err != nil {
		c.mu.RLock()
		port := c.drivers[conn.Driver].DefaultPort
		c.mu.RUnlock()
		if port == 0 {
			return errors.New("database port is missing from DSN")
		}
		host = net.JoinHostPort(host, fmt.Sprintf("%d", port))
	}
	dialer := net.Dialer{Timeout: c.pool.DialTimeout}
	nc, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		return err
	}
	return nc.Close()
}
