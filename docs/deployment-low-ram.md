# Low-RAM Deployment Guide

Osgiliath runs reliably on 8 GB RAM servers, edge nodes, and single-board clusters.

## Memory Budget on 8 GB Hosts

| Component | Memory Limit | Notes |
| :--- | :--- | :--- |
| **Osgiliath Server** | `256MiB` (`GOMEMLIMIT=256MiB`) | Static Go binary with `GOGC=50` |
| **PostgreSQL 16 + pgvector** | `384 MB` (`shared_buffers=128MB`) | `max_connections=50`, `work_mem=4MB` |
| **Caddy HTTPS Proxy** | `64 MB` | Automatic TLS and zstd compression |
| **Optional Redis 7** | `96 MB` (`--maxmemory 64mb`) | Enable only when running multiple replicas |
| **Optional Ollama** | `4096 MB` | Use quantized `3B` or `7B` models |

## Docker and Podman Compose

1. Open `deploy/compose`.
2. Set `POSTGRES_PASSWORD` and `OSGILIATH_MASTER_KEY` in `.env`.
3. Start the core stack:

```bash
podman compose up -d
```

4. Add Redis if you need distributed calendar locks:

```bash
podman compose --profile redis up -d
```

5. Add Ollama only if 4 GB free RAM remains:

```bash
podman compose --profile local-ai up -d
```

## Rootless Podman Notes

- The `Containerfile` uses `gcr.io/distroless/static-debian12:nonroot` with `USER 10001:10001`.
- The container mounts `/tmp` as `tmpfs` and runs with `read_only: true`.
- On SELinux hosts, keep the `:Z` volume flag on `Caddyfile`.

## Kubernetes (k3s and Helm)

1. Install k3s on your low-RAM node.
2. Deploy the Helm chart from `deploy/helm`:

```bash
helm upgrade --install osgiliath ./deploy/helm \
  --namespace osgiliath --create-namespace
```

3. Enable `vllm.enabled=true` only when a GPU node with `accelerator=nvidia-gpu` exists.
4. Enable `pgbackrest.enabled=true` for scheduled database backups.

## Browser Performance Tips

- Use Chromium or Firefox with hardware acceleration enabled.
- Close unused WebRTC tabs to keep client audio buffers under 100 MB.
