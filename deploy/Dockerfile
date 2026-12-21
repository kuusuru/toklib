# Multi-stage build: static Go binary + bundled Node/Chromium collector in a small Node runtime.
# Build from the toklib project root: docker build -f deploy/Dockerfile .
FROM golang:1.26 AS build
WORKDIR /src
COPY src/go.mod src/go.sum ./
RUN go mod download
COPY src/ ./
ARG COMMIT=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.commitSHA=$COMMIT" -o /out/toklib .

FROM node:22-bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends chromium ca-certificates fonts-liberation \
 && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/toklib /usr/local/bin/toklib
COPY src/collector /opt/toklib/collector
RUN cd /opt/toklib/collector && npm install --omit=dev
ENV TOKLIB_ADDR=0.0.0.0:8787 \
    TOKLIB_DATA_DIR=/data \
    TOKLIB_COLLECTOR=/opt/toklib/collector/collect.js \
    TOKLIB_CHROME=/usr/bin/chromium \
    TOKLIB_NO_SANDBOX=1
VOLUME ["/data"]
EXPOSE 8787
ENTRYPOINT ["/usr/local/bin/toklib"]
# Publish via Cloudflare Tunnel/Tailscale to 127.0.0.1:8787; never map a public origin port.
