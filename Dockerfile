FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .

RUN mkdir -p /data /data/torrents /repo
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/komabox ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /out/komabox /komabox
COPY --from=builder --chown=65532:65532 /data /data
COPY --from=builder --chown=65532:65532 /repo /repo

EXPOSE 8080
ENTRYPOINT ["/komabox"]
