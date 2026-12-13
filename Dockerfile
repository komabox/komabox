FROM node:24-bookworm-slim AS web-builder

WORKDIR /web/frontend
RUN npm install -g pnpm
COPY web/frontend/package.json web/frontend/pnpm-lock.yaml web/frontend/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/frontend/ ./
RUN pnpm run build

FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web-builder /web/dist ./web/dist

ARG VERSION=dev
ARG COMMIT=unknown

RUN mkdir -p /data /torrents /repo && touch /torrents/.keep
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X github.com/komabox/komabox/internal/version.Version=${VERSION} -X github.com/komabox/komabox/internal/version.Commit=${COMMIT}" -o /out/komabox ./cmd/server

FROM gcr.io/distroless/static-debian13:nonroot

WORKDIR /
COPY --from=builder /out/komabox /komabox
COPY --from=builder --chown=65532:65532 /data /data
COPY --from=builder --chown=65532:65532 /torrents /torrents
COPY --from=builder --chown=65532:65532 /repo /repo

EXPOSE 4511
ENTRYPOINT ["/komabox"]
