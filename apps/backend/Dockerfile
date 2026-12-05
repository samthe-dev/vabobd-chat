# vabobd chat backend — Go API + WebSocket + media worker.
# Multi-stage: build with libvips available, run on Debian bookworm-slim
# with libvips-tools (vipsthumbnail) for the media pipeline (§8).
FROM golang:1.23-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/server ./cmd/server

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    libvips-tools ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/*
# Non-root user (§2).
RUN useradd -m -u 10001 vabobd
USER vabobd
WORKDIR /app
COPY --from=build /out/server /app/server
EXPOSE 8567
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/app/server", "-healthcheck"]
ENTRYPOINT ["/app/server"]
