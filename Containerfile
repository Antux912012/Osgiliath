# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Antonio De Gaetano

# Stage 1: Build React frontend assets
FROM docker.io/library/node:22-alpine AS frontend-builder
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Stage 2: Build static Go binary
FROM docker.io/library/golang:1.23-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . ./
COPY --from=frontend-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/osgiliath ./cmd/osgiliath

# Stage 3: Minimal rootless runtime
FROM gcr.io/distroless/static-debian12:nonroot
USER 10001:10001

ENV GOMEMLIMIT=256MiB \
    GOGC=50 \
    OSGILIATH_LISTEN_ADDR=:8080 \
    OSGILIATH_WEB_DIR=/app/web/dist \
    OSGILIATH_DATA_DIR=/var/lib/osgiliath

COPY --from=go-builder /out/osgiliath /usr/local/bin/osgiliath
COPY --from=frontend-builder /src/web/dist /app/web/dist

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/osgiliath"]
