# Database and Redis

Osgiliath stores core state in PostgreSQL 16 with `pgvector` and supports optional Redis caching.

## Universal Database Connectors

Operators inspect active connectors via `GET /api/v1/system/databases`.

- **PostgreSQL 16**: Primary transactional store with `pgcrypto`, `pgvector`, and Row-Level Security.
- **External Connectors**: Query read-only external SQL or warehouse sources through bounded connector pools.
- **Connection Limits**: Set `max_connections=50` on 8 GB hosts to protect system memory.

## PostgreSQL Row-Level Security (RLS)

Osgiliath isolates every tenant at the database layer.

1. The API middleware extracts the verified `tenant_id` from the session token.
2. The database wrapper sets the session variable before executing queries.
3. PostgreSQL RLS policies block cross-tenant reads and writes even if application logic fails.

## Envelope Encryption and Blind Indexes

Osgiliath encrypts sensitive case payloads before writing them to PostgreSQL.

- Each subject receives a unique Data Encryption Key (DEK) in `subject_keys`.
- Osgiliath wraps each DEK with the tenant master key.
- Deterministic HMAC blind indexes (`email_blind_idx`, `phone_blind_idx`, `mrn_blind_idx`) enable exact lookups without decrypting rows.

## Optional Redis Cache and Locks

Redis is optional. Enable the `redis` compose profile when you need shared state across multiple replicas.

- **Memory Cap**: Osgiliath configures Redis with `--maxmemory 64mb` and `allkeys-lru` eviction.
- **Distributed Locks**: `POST /api/v1/calendar/events` and `calendar_book_appointment` acquire a Redis lock to prevent double-booking.
- **Session Cache**: Redis caches short-lived RBAC permissions and rate-limit counters.
