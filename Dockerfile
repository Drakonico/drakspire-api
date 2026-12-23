# syntax=docker/dockerfile:1

FROM golang:1.27-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:3.25
# Temporary workaround for CVE-2026-124747 (busybox, busybox-binsh, ssl_client < 1.38.0-r12).
# TODO: Remove --upgrade and the explicit busybox/ssl_client constraints once the upstream
# alpine:3.25 base image ships with >= 1.38.0-r12.
RUN apk add --no-cache --upgrade \
    "busybox>=1.38.0-r12" \
    "busybox-binsh>=1.38.0-r12" \
    "ssl_client>=1.38.0-r12" \
    ca-certificates \
  && adduser -D -H -u 10001 appuser

WORKDIR /app
COPY --from=builder /out/server /app/server
COPY config.example.yaml /app/config.example.yaml

USER appuser

ENV PORT=8080 \
  CONFIG_PATH=/app/config.example.yaml

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- "http://127.0.0.1:${PORT}/api/health" >/dev/null || exit 1

ENTRYPOINT ["/app/server"]
