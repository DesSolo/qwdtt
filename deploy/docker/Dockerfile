FROM golang:1.25-bookworm AS builder

WORKDIR /src

COPY server/go.mod server/go.sum ./

RUN go mod download
COPY server/ ./

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/wdtt-server ./cmd/wdtt-server

FROM debian:bookworm-slim

LABEL org.opencontainers.image.source="https://github.com/DesSolo/qwdtt" \
      org.opencontainers.image.description="qWDTT server"

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates iproute2 iptables nftables \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /out/wdtt-server /usr/local/bin/wdtt-server
COPY deploy/docker/entrypoint.sh /entrypoint.sh

RUN chmod 0755 /usr/local/bin/wdtt-server /entrypoint.sh \
    && mkdir -p /etc/wdtt

VOLUME ["/etc/wdtt"]

ENTRYPOINT ["/entrypoint.sh"]
