# syntax=docker/dockerfile:1.7

# ---- Frontend build ----
FROM node:22-alpine AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

# ---- Go build (pure Go SQLite, frontend embedded) ----
FROM golang:1.27-alpine AS backend
WORKDIR /src
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /src/frontend/dist ./internal/webui/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/blackbox ./cmd/blackbox \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/blackbox-recorder ./cmd/blackbox-recorder

# ---- Runtime (non-root, minimal) ----
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget \
 && addgroup -g 10001 -S blackbox \
 && adduser -u 10001 -S -G blackbox -h /data blackbox \
 && mkdir -p /data && chown -R blackbox:blackbox /data
COPY --from=backend /out/blackbox /usr/local/bin/blackbox
COPY --from=backend /out/blackbox-recorder /usr/local/bin/blackbox-recorder
USER 10001:10001
ENV BLACKBOX_DATA_DIR=/data \
    BLACKBOX_ADDR=0.0.0.0:7070
VOLUME ["/data"]
EXPOSE 7070
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:7070/healthz >/dev/null 2>&1 || exit 1
ENTRYPOINT ["/usr/local/bin/blackbox"]
CMD ["serve"]
