// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package db

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListDriversAndDetectDriver(t *testing.T) {
	c := NewConnector()
	drivers := c.ListDrivers()
	if len(drivers) != 9 {
		t.Fatalf("expected 9 drivers, got %d", len(drivers))
	}

	cases := map[string]string{
		"postgres://user:pass@localhost:5432/osg":    "postgres",
		"mysql://user:pass@localhost:3306/osg":       "mysql",
		"mariadb://user:pass@localhost:3306/osg":     "mariadb",
		"sqlite://data.db":                           "sqlite",
		":memory:":                                   "sqlite",
		"duckdb://analytics.duckdb":                  "duckdb",
		"clickhouse://localhost:8123/default":        "clickhouse",
		"sqlserver://sa:pass@localhost:1433?db=test": "mssql",
		"oracle://scott:tiger@localhost:1521/orcl":   "oracle",
		"cockroachdb://root@localhost:26257/default": "cockroachdb",
	}

	for dsn, want := range cases {
		got, err := c.DetectDriver(dsn)
		if err != nil {
			t.Fatalf("DetectDriver(%q) error: %v", dsn, err)
		}
		if got != want {
			t.Fatalf("DetectDriver(%q) = %q, want %q", dsn, got, want)
		}
	}
}

func TestOpenAndHealthCheckProbes(t *testing.T) {
	c := NewConnector()
	ctx := context.Background()

	// Test in-memory sqlite probe.
	memConn, err := c.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("Open(:memory:) failed: %v", err)
	}
	defer memConn.Close()
	if err := c.HealthCheck(ctx, memConn); err != nil {
		t.Fatalf("HealthCheck(:memory:) failed: %v", err)
	}

	// Test HTTP probe for clickhouse.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ping" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Ok.\n"))
	}))
	defer srv.Close()

	chConn, err := c.Open(ctx, srv.URL)
	if err != nil {
		t.Fatalf("Open(clickhouse http) failed: %v", err)
	}
	if err := c.HealthCheck(ctx, chConn); err != nil {
		t.Fatalf("HealthCheck(clickhouse http) failed: %v", err)
	}

	// Test TCP probe for postgres.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			_ = nc.Close()
		}
	}()

	pgConn, err := c.Open(ctx, "postgres://user:pass@"+ln.Addr().String()+"/osg")
	if err != nil {
		t.Fatalf("Open(postgres) failed: %v", err)
	}
	if err := c.HealthCheck(ctx, pgConn); err != nil {
		t.Fatalf("HealthCheck(postgres) failed: %v", err)
	}
}
