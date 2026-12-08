FROM node:26-alpine AS web-builder

WORKDIR /web/frontend
COPY web/frontend/package*.json ./
RUN if [ -f package-lock.json ]; then npm ci; else npm install --no-audit --no-fund; fi
COPY web/frontend/ ./
RUN npm run build

FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web-builder /web/dist ./web/dist

RUN mkdir -p /data /torrents /repo && touch /torrents/.keep
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/komabox ./cmd/server

FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=builder /out/komabox /komabox
COPY --from=builder --chown=65532:65532 /data /data
COPY --from=builder --chown=65532:65532 /torrents /torrents
COPY --from=builder --chown=65532:65532 /repo /repo

EXPOSE 8080
ENTRYPOINT ["/komabox"]
