# syntax=docker/dockerfile:1

ARG VERSION=0.1.0

FROM --platform=$BUILDPLATFORM node:24-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS go-builder
ARG VERSION
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -tags purego \
    -ldflags "-s -w -X agyhub/internal/config.Version=${VERSION}" \
    -o /out/agyhub ./cmd/agyhub

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S agyhub \
    && adduser -S -G agyhub agyhub \
    && mkdir -p /data \
    && chown -R agyhub:agyhub /data

COPY --from=go-builder /out/agyhub /usr/local/bin/agyhub

USER agyhub
WORKDIR /data

ENV AGYHUB_SERVER_LISTEN=":18300" \
    AGYHUB_DATA_DIR="/data"

EXPOSE 18300
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:18300/api/health >/dev/null 2>&1 || exit 1

ENTRYPOINT ["agyhub"]
CMD ["server"]
