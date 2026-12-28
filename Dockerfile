# syntax=docker/dockerfile:1
FROM alpine:3.21 AS runtime-base
RUN apk add --no-cache ca-certificates wget \
 && addgroup -g 10001 -S wall \
 && adduser -u 10001 -S -G wall -H -s /sbin/nologin wall \
 && mkdir -p /data && chown wall:wall /data && chmod 0700 /data
ENV WALL_DATA_DIR=/data WALL_LISTEN=:8080
VOLUME ["/data"]
EXPOSE 8080
USER 10001:10001
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 \
 CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/wall"]
CMD ["serve"]

FROM runtime-base AS goreleaser
ARG TARGETPLATFORM
COPY --chmod=755 $TARGETPLATFORM/wall /usr/local/bin/wall

FROM golang:1.25-alpine AS builder
ARG WALL_VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$WALL_VERSION" -o /out/wall ./cmd/wall

FROM runtime-base AS local
COPY --from=builder --chmod=755 /out/wall /usr/local/bin/wall
