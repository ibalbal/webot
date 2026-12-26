# Use the official endpoint explicitly to bypass broken docker.io mirrors.
# Override with --build-arg BASE_REGISTRY=your-registry/library when needed.
ARG BASE_REGISTRY=hub.rat.dev/library
ARG NPM_REGISTRY=https://registry.npmmirror.com
ARG GOPROXY=https://goproxy.cn,direct
# Build the frontend using the repository's pinned pnpm version.
FROM ${BASE_REGISTRY}/node:22.12.0-bookworm-slim AS frontend
ARG NPM_REGISTRY
ENV NPM_CONFIG_REGISTRY=${NPM_REGISTRY}
RUN npm install -g pnpm@10.32.1
WORKDIR /app/web
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile --ignore-scripts
COPY web/ ./
RUN pnpm run build

FROM ${BASE_REGISTRY}/golang:1.25.5-bookworm AS backend
ARG GOPROXY
ENV GOPROXY=${GOPROXY}
WORKDIR /app
RUN for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.sources; do [ -f "$f" ] && sed -i 's|deb.debian.org/debian|mirrors.ustc.edu.cn/debian|g' "$f"; done; \
    apt-get update && apt-get install -y --no-install-recommends g++ && rm -rf /var/lib/apt/lists/*
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /app/internal/web/dist ./internal/web/dist
ARG WEBOT_VERSION=webot4
RUN CGO_ENABLED=1 GOMAXPROCS=2 go build -p 2 -trimpath -ldflags "-X main.version=${WEBOT_VERSION}" -o /webot .

FROM ${BASE_REGISTRY}/debian:bookworm-slim
RUN for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.sources; do [ -f "$f" ] && sed -i 's|deb.debian.org/debian|mirrors.ustc.edu.cn/debian|g' "$f"; done; \
    apt-get update && apt-get install -y --no-install-recommends ca-certificates curl openssl libstdc++6 && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=backend /webot /app/dist/webot
COPY scripts/run-webot.sh /app/scripts/run-webot.sh
RUN chmod +x /app/scripts/run-webot.sh
ENV OIH_DATA_DIR=/data LISTEN=0.0.0.0:9800
EXPOSE 9800
HEALTHCHECK --interval=5s --timeout=3s --start-period=10s --retries=6 CMD curl --fail --silent --max-time 2 http://127.0.0.1:9800/api/info >/dev/null || exit 1
ENTRYPOINT ["/app/scripts/run-webot.sh"]
