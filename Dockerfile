# syntax=docker/dockerfile:1

# ---- build stage ----
FROM golang:1.24-alpine AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/mma ./cmd/mma

# ---- runtime stage (static binary + CA certs + tzdata embedded) ----
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/mma /mma

ENV TZ=Asia/Shanghai \
    MMA_PORT=9212 \
    MMA_DATA_DIR=/data \
    MMA_CONFIG=/data/mma_config.json \
    MMA_PROGRESS=/data/progress.json \
    MMA_PATH_MAP=/av1/=/media/115/ \
    MMA_EMBY_MEDIA_PREFIX=/Media/115/ \
    MMA_EMBY_MEDIA_HOST=/media/115/ \
    MMA_EMBY_DB=/emby/library.db \
    MMA_EMBY_AUTH_DB=/emby/authentication.db \
    MMA_EMBY_URL=http://emby:8096 \
    MMA_PS_DB=/ps2115/ps.db \
    MMA_MDC_DB=/mdc/mdc_ng.db \
    MMA_MDC_API=http://mdc:9207 \
    MMA_DISKS=媒体库=/media/115

VOLUME ["/data"]
EXPOSE 9212

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD ["/mma", "-healthcheck"]

ENTRYPOINT ["/mma"]
