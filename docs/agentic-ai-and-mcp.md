# Agentic AI and MCP

Osgiliath connects AI agents to CRM and clinical workflows through the Model Context Protocol (MCP).

## MCP Tool Server

Osgiliath exposes typed tools defined in `contracts/mcp/tools.json`.

- `cases_list`: Lists tenant cases or patient intakes under Minimum Necessary RBAC.
- `calendar_free_busy`: Checks open slots across CRM, Outlook, Google, and CalDAV.
- `calendar_book_appointment`: Books appointments using a distributed lock and an `idempotency_key`.

Every tool call records `actor_type` (`HUMAN`, `AI_BOT`, or `CO_PILOT`) in `audit_ledger`.

## Local Harnesses and Cloud SSO

Discover configured AI providers at `GET /api/v1/agentic/harnesses`.

- **Local Harnesses**: Connect Ollama on low-RAM hosts or vLLM on GPU nodes.
- **Cloud SSO**: Route requests to approved cloud providers when `local_ai_only` is `false`.
- **Air-Gapped Lock**: Set `local_ai_only = true` on a tenant to block all external AI traffic.

## PII and PHI Scrubber

`POST /api/v1/agentic/copilot` scrubs prompts before sending text to external models.

1. The scrubber detects names, emails, phone numbers, MRNs, and national IDs.
2. It replaces each sensitive token with a reversible placeholder.
3. The external model processes only anonymized tokens.
4. Osgiliath restores placeholders locally before displaying the response.

## Grounded RAG and HITL Approvals

- **pgvector RAG**: Osgiliath retrieves tenant-scoped knowledge chunks and attaches source citations.
- **Human-in-the-Loop (HITL)**: High-risk AI actions pause in `GET /api/v1/agentic/hitl` until a human operator approves them.
