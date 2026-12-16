-- MIT License - Copyright (c) 2026 Antonio De Gaetano
-- +goose Up
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE tenants (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    mode TEXT NOT NULL DEFAULT 'standard', -- 'standard' | 'clinical'
    compliance_region TEXT NOT NULL DEFAULT 'EU',
    local_ai_only BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE subject_keys (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    subject_ref TEXT NOT NULL,
    wrapped_dek BYTEA NOT NULL,
    shredded_at TIMESTAMPTZ,
    UNIQUE (tenant_id, subject_ref)
);

CREATE TABLE cases (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    subject_ref TEXT NOT NULL,
    email_blind_idx TEXT,
    phone_blind_idx TEXT,
    mrn_blind_idx TEXT,
    encrypted_payload BYTEA NOT NULL,
    payload_nonce BYTEA NOT NULL,
    status TEXT NOT NULL DEFAULT 'open',
    priority TEXT NOT NULL DEFAULT 'normal',
    skill_tag TEXT NOT NULL DEFAULT 'general',
    language TEXT NOT NULL DEFAULT 'en',
    sla_due_at TIMESTAMPTZ,
    sla_paused_at TIMESTAMPTZ,
    assigned_actor_id TEXT,
    actor_type TEXT NOT NULL DEFAULT 'HUMAN',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_cases_email_blind ON cases(tenant_id, email_blind_idx);
CREATE INDEX idx_cases_mrn_blind ON cases(tenant_id, mrn_blind_idx);

CREATE TABLE audit_ledger (
    seq BIGSERIAL PRIMARY KEY,
    tenant_id UUID NOT NULL,
    actor_id TEXT NOT NULL,
    actor_type TEXT NOT NULL, -- HUMAN | AI_BOT | CO_PILOT
    action TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    prev_hash TEXT NOT NULL,
    entry_hash TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE knowledge_chunks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    source_title TEXT NOT NULL,
    source_uri TEXT NOT NULL,
    content TEXT NOT NULL,
    embedding vector(384),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE subject_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE cases ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_ledger ENABLE ROW LEVEL SECURITY;
ALTER TABLE knowledge_chunks ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_iso_subject_keys ON subject_keys USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
CREATE POLICY tenant_iso_cases ON cases USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
CREATE POLICY tenant_iso_audit ON audit_ledger USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
CREATE POLICY tenant_iso_kb ON knowledge_chunks USING (tenant_id = current_setting('app.tenant_id', true)::uuid);

-- +goose Down
DROP TABLE IF EXISTS knowledge_chunks;
DROP TABLE IF EXISTS audit_ledger;
DROP TABLE IF EXISTS cases;
DROP TABLE IF EXISTS subject_keys;
DROP TABLE IF EXISTS tenants;
