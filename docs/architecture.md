# Architecture

Osgiliath combines a static Go backend, embedded NATS messaging, and a Nord-themed React frontend.

## Dual-Mode Design

Each tenant selects either `standard` mode or `clinical` mode in the `tenants` table.

- **Standard Mode**: Manage BPO queues, SLA timers, sales pipelines, QA rubrics, and CSAT triggers.
- **Clinical Mode**: Manage FHIR R4 encounters, care pathways, MRN blind indexes, and Break-Glass audits.

Both modes share the same encrypted storage engine and zero-trust RBAC layer.

## Embedded NATS JetStream

Osgiliath embeds `nats-server` directly inside the Go process. This removes external message broker overhead on single-node hosts.

- Internal workers publish case events, SLA alerts, and telephony signals to NATS subjects.
- High-availability Kubernetes deployments can point `OSGILIATH_NATS_URL` to an external NATS cluster.

## Nord UI Frontend

The web interface uses React, TypeScript, and the Nord color palette for low eye strain.

- Build scripts compile static assets into `web/dist`.
- The Go server embeds or serves `web/dist` directly with zero Node.js runtime overhead.
- Virtualized lists render large case tables without high browser memory use.

## Low-RAM Engineering

Osgiliath targets systems with 8 GB RAM or less.

- **Go Memory Limit**: `GOMEMLIMIT=256MiB` and `GOGC=50` keep heap growth bounded.
- **Static Binary**: `CGO_ENABLED=0` produces a single static binary inside `gcr.io/distroless/static-debian12:nonroot`.
- **Bounded Pools**: Database, HTTP, and worker pools enforce strict concurrency caps.
- **Streaming I/O**: Large exports and RAG documents stream in small chunks instead of buffering in RAM.
