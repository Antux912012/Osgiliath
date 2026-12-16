// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import { useEffect, useState } from 'react';
import {
  DB_ENGINE_DEFAULTS,
  INITIAL_AI_HARNESSES,
  INITIAL_BRAND_SCORECARD,
  INITIAL_QA_METRICS,
  INITIAL_REDIS_STATUS,
} from '../data/seedData';
import type {
  AiHarness,
  BrandScorecardRow,
  DbEngine,
  DbTestResult,
  QaMetricRow,
  RedisStatus,
} from '../types/osgiliath';

const DB_ENGINES: DbEngine[] = [
  'PostgreSQL',
  'MySQL',
  'SQLite',
  'DuckDB',
  'ClickHouse',
  'MSSQL',
  'Oracle',
  'CockroachDB',
];

/** Infrastructure view for databases, Redis, AI harnesses, BPO SLA scorecard, and QA metrics. */
export function InfraView() {
  const [engine, setEngine] = useState<DbEngine>('PostgreSQL');
  const [dsn, setDsn] = useState<string>(DB_ENGINE_DEFAULTS.PostgreSQL.dsn);
  const [dbResult, setDbResult] = useState<DbTestResult>({
    engine: 'PostgreSQL',
    status: 'idle',
    latencyMs: null,
    message: 'Enter a DSN and run a connection test.',
  });

  const [redis, setRedis] = useState<RedisStatus>(INITIAL_REDIS_STATUS);
  const [harnesses, setHarnesses] = useState<AiHarness[]>(INITIAL_AI_HARNESSES);
  const [scorecard, setScorecard] = useState<BrandScorecardRow[]>(INITIAL_BRAND_SCORECARD);
  const [qaMetrics, setQaMetrics] = useState<QaMetricRow[]>(INITIAL_QA_METRICS);
  const [scanning, setScanning] = useState(false);

  useEffect(() => {
    let active = true;
    (async () => {
      try {
        const [healthRes, scorecardRes, qaRes] = await Promise.all([
          fetch('/api/v1/health'),
          fetch('/api/v1/pipeline/scorecard'),
          fetch('/api/v1/qa/metrics'),
        ]);
        if (!active) return;

        if (healthRes.ok) {
          const h = (await healthRes.json()) as { redis?: RedisStatus };
          if (h.redis) setRedis(h.redis);
        }
        if (scorecardRes.ok) {
          const rows = (await scorecardRes.json()) as BrandScorecardRow[];
          if (Array.isArray(rows) && rows.length > 0) setScorecard(rows);
        }
        if (qaRes.ok) {
          const rows = (await qaRes.json()) as QaMetricRow[];
          if (Array.isArray(rows) && rows.length > 0) setQaMetrics(rows);
        }
      } catch {
        // Keep local fallback snapshots when backend is offline.
      }
    })();
    return () => {
      active = false;
    };
  }, []);

  const handleEngineChange = (nextEngine: DbEngine) => {
    setEngine(nextEngine);
    setDsn(DB_ENGINE_DEFAULTS[nextEngine].dsn);
    setDbResult({
      engine: nextEngine,
      status: 'idle',
      latencyMs: null,
      message: 'DSN updated. Run a connection test.',
    });
  };

  const handleTestDb = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!dsn.trim()) {
      setDbResult({
        engine,
        status: 'error',
        latencyMs: null,
        message: 'Connection failed. Enter a valid DSN string.',
      });
      return;
    }

    setDbResult({
      engine,
      status: 'testing',
      latencyMs: null,
      message: `Testing ${engine} endpoint...`,
    });

    const start = performance.now();
    try {
      const res = await fetch('/api/v1/system/databases', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ engine, dsn }),
      });
      const elapsed = Math.round(performance.now() - start);
      if (res.ok) {
        const data = (await res.json()) as { message?: string; latencyMs?: number };
        setDbResult({
          engine,
          status: 'ok',
          latencyMs: data.latencyMs ?? elapsed,
          message: data.message ?? `${engine} connection verified.`,
        });
      } else {
        setDbResult({
          engine,
          status: 'error',
          latencyMs: elapsed,
          message: `Connection failed with HTTP ${res.status}. Check host and credentials.`,
        });
      }
    } catch {
      const elapsed = Math.round(performance.now() - start);
      setDbResult({
        engine,
        status: 'error',
        latencyMs: elapsed,
        message: 'Backend API unreachable. Start the Osgiliath server to run live probes.',
      });
    }
  };

  const handleRefreshRedis = async () => {
    try {
      const res = await fetch('/api/v1/health');
      if (res.ok) {
        const data = (await res.json()) as { redis?: RedisStatus };
        if (data.redis) {
          setRedis(data.redis);
          return;
        }
      }
    } catch {
      // Keep last known snapshot when offline.
    }
    setRedis((prev) => ({
      ...prev,
      lastChecked: new Date().toISOString().slice(11, 19) + ' UTC',
    }));
  };

  const handleFlushStaleRedis = async () => {
    try {
      const res = await fetch('/api/v1/system/redis/flush', { method: 'POST' });
      if (res.ok) {
        const data = (await res.json()) as { redis?: RedisStatus };
        if (data.redis) {
          setRedis(data.redis);
          return;
        }
      }
    } catch {
      // Fall through to local snapshot update when offline.
    }

    setRedis((prev) => ({
      ...prev,
      usedMemoryMb: Math.max(12, Math.round(prev.usedMemoryMb * 0.65)),
      keyCount: Math.max(120, Math.round(prev.keyCount * 0.7)),
      lastChecked: new Date().toISOString().slice(11, 19) + ' UTC',
    }));
  };

  const handleScanHarnesses = async () => {
    setScanning(true);
    try {
      const res = await fetch('/api/v1/agentic/harnesses');
      if (res.ok) {
        const discovered = (await res.json()) as AiHarness[];
        if (Array.isArray(discovered) && discovered.length > 0) {
          setHarnesses(discovered);
        }
      }
    } catch {
      // Retain current local discovery state when backend is offline.
    } finally {
      setScanning(false);
    }
  };

  const handleModelChange = (harnessId: string, model: string) => {
    setHarnesses((prev) =>
      prev.map((h) => (h.id === harnessId ? { ...h, activeModel: model } : h))
    );
  };

  return (
    <main className="infra-container" aria-label="Infrastructure">
      <section className="infra-panel">
        <div className="infra-panel-head">
          <h2 className="infra-title">BPO multi-brand SLA scorecard</h2>
          <span className="sync-text">/api/v1/pipeline/scorecard</span>
        </div>

        <table className="infra-table">
          <thead>
            <tr>
              <th>Brand</th>
              <th>Open cases</th>
              <th>SLA compliance</th>
              <th>Median first response</th>
              <th>Breaches</th>
            </tr>
          </thead>
          <tbody>
            {scorecard.map((row) => (
              <tr key={row.brand}>
                <td style={{ fontWeight: 600, color: 'var(--nord6)' }}>{row.brand}</td>
                <td className="mono-id">{row.openCases}</td>
                <td className={row.slaCompliancePct >= 95 ? 'ok-text' : 'warn-text'}>
                  {row.slaCompliancePct.toFixed(1)}%
                </td>
                <td className="mono-id">{row.medianFirstResponseMin} min</td>
                <td className={row.breaches > 0 ? 'error-text' : 'ok-text'}>
                  {row.breaches}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      <section className="infra-panel">
        <div className="infra-panel-head">
          <h2 className="infra-title">QA / CSAT / FCR metrics</h2>
          <span className="sync-text">/api/v1/qa/metrics</span>
        </div>

        <table className="infra-table">
          <thead>
            <tr>
              <th>Brand</th>
              <th>QA score</th>
              <th>CSAT</th>
              <th>FCR</th>
              <th>Audited samples</th>
            </tr>
          </thead>
          <tbody>
            {qaMetrics.map((row) => (
              <tr key={row.brand}>
                <td style={{ fontWeight: 600, color: 'var(--nord6)' }}>{row.brand}</td>
                <td className="mono-id">{row.qaScorePct.toFixed(1)}%</td>
                <td className="mono-id">{row.csatPct.toFixed(1)}%</td>
                <td className="mono-id">{row.fcrPct.toFixed(1)}%</td>
                <td className="mono-id">{row.auditedSamples}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      <section className="infra-panel">
        <div className="infra-panel-head">
          <h2 className="infra-title">Universal database connector</h2>
          <span className="sync-text">/api/v1/system/databases</span>
        </div>

        <form className="db-form" onSubmit={handleTestDb}>
          <select
            className="select"
            value={engine}
            onChange={(e) => handleEngineChange(e.target.value as DbEngine)}
            aria-label="Database engine"
          >
            {DB_ENGINES.map((eng) => (
              <option key={eng} value={eng}>
                {eng}
              </option>
            ))}
          </select>

          <input
            type="text"
            className="input"
            style={{ fontFamily: 'var(--font-mono)' }}
            value={dsn}
            onChange={(e) => setDsn(e.target.value)}
            aria-label="Database DSN"
          />

          <button
            type="submit"
            className="btn btn-primary"
            disabled={dbResult.status === 'testing'}
          >
            {dbResult.status === 'testing' ? 'Testing...' : 'Test connection'}
          </button>
        </form>

        <p
          style={{ marginTop: '10px', marginBottom: 0 }}
          className={
            dbResult.status === 'ok'
              ? 'ok-text'
              : dbResult.status === 'error'
                ? 'error-text'
                : 'sync-text'
          }
        >
          {dbResult.message}
          {dbResult.latencyMs !== null ? ` (${dbResult.latencyMs} ms)` : ''}
        </p>
      </section>

      <section className="infra-panel">
        <div className="infra-panel-head">
          <h2 className="infra-title">Redis cache status</h2>
          <div className="topbar-group">
            <button type="button" className="btn btn-sm" onClick={handleRefreshRedis}>
              Refresh
            </button>
            <button type="button" className="btn btn-sm" onClick={handleFlushStaleRedis}>
              Flush stale
            </button>
          </div>
        </div>

        <div className="redis-stats">
          <div>
            <span className="fhir-label">State</span>
            <span className={redis.connected ? 'ok-text' : 'error-text'}>
              {redis.connected ? 'Connected' : 'Disconnected'}
            </span>
          </div>
          <div>
            <span className="fhir-label">Memory</span>
            <span className="fhir-val">
              {redis.usedMemoryMb} / {redis.maxMemoryMb} MB
            </span>
          </div>
          <div>
            <span className="fhir-label">Hit rate</span>
            <span className="fhir-val">{redis.hitRatePct}%</span>
          </div>
          <div>
            <span className="fhir-label">Keys</span>
            <span className="fhir-val">{redis.keyCount}</span>
          </div>
          <div>
            <span className="fhir-label">Checked</span>
            <span className="fhir-val">{redis.lastChecked}</span>
          </div>
        </div>
      </section>

      <section className="infra-panel">
        <div className="infra-panel-head">
          <h2 className="infra-title">AI harness auto-discovery</h2>
          <button
            type="button"
            className="btn btn-sm btn-primary"
            onClick={handleScanHarnesses}
            disabled={scanning}
          >
            {scanning ? 'Scanning...' : 'Scan endpoints'}
          </button>
        </div>

        <table className="infra-table">
          <thead>
            <tr>
              <th>Harness</th>
              <th>Endpoint</th>
              <th>Status</th>
              <th>Active model</th>
            </tr>
          </thead>
          <tbody>
            {harnesses.map((h) => (
              <tr key={h.id}>
                <td style={{ fontWeight: 600, color: 'var(--nord6)' }}>{h.name}</td>
                <td className="mono-id">{h.endpoint}</td>
                <td>
                  <span
                    className={
                      h.status === 'online'
                        ? 'ok-text'
                        : h.status === 'offline'
                          ? 'error-text'
                          : 'sync-text'
                    }
                  >
                    {h.status}
                  </span>
                </td>
                <td>
                  {h.models.length > 0 ? (
                    <select
                      className="select"
                      value={h.activeModel}
                      onChange={(e) => handleModelChange(h.id, e.target.value)}
                      aria-label={`Active model for ${h.name}`}
                    >
                      {h.models.map((m) => (
                        <option key={m} value={m}>
                          {m}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <span className="sync-text">None discovered</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>
    </main>
  );
}
