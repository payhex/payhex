# Stage 1: Build embedded Checkout & Admin frontends
FROM node:24-alpine AS web-builder
WORKDIR /src
RUN corepack enable && corepack prepare pnpm@10.33.0 --activate

COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY web/packages/shared/package.json ./web/packages/shared/
COPY web/packages/ui/package.json ./web/packages/ui/
COPY web/apps/checkout/package.json ./web/apps/checkout/
COPY web/apps/admin/package.json ./web/apps/admin/
RUN pnpm install --frozen-lockfile

COPY web/packages ./web/packages
COPY web/apps/checkout ./web/apps/checkout
COPY web/apps/admin ./web/apps/admin
RUN pnpm build:checkout && pnpm build:admin

# Stage 2: Build zero-CGO single static Go binary with embedded frontends
FROM golang:1.27-alpine AS go-builder
WORKDIR /src/backend

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend ./
COPY --from=web-builder /src/backend/internal/webui/dist ./internal/webui/dist

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/payhex ./cmd/payhex

# Stage 3: Minimal non-root runtime
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget \
 && addgroup -g 10001 -S payhex \
 && adduser -u 10001 -S -G payhex -h /var/lib/payhex payhex \
 && mkdir -p /var/lib/payhex /etc/payhex \
 && chown -R 10001:10001 /var/lib/payhex /etc/payhex

COPY --from=go-builder /out/payhex /usr/local/bin/payhex

USER 10001:10001
WORKDIR /var/lib/payhex

ENV PAYHEX_DATA_DIR=/var/lib/payhex \
    PAYHEX_DEPLOYMENTS_FILE=/etc/payhex/deployments.json \
    PAYHEX_PUBLIC_ADDR=0.0.0.0:8080 \
    PAYHEX_ADMIN_ADDR=0.0.0.0:8090

EXPOSE 8080 8090

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/health >/dev/null 2>&1 && wget -qO- http://127.0.0.1:8090/health/ready >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/payhex"]
CMD ["serve"]
