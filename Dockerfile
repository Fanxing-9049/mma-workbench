FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata curl cifs-utils && rm -rf /var/lib/apt/lists/*

ENV TZ=Asia/Shanghai \
    MMA_PORT=9212 \
    MMA_HOST=0.0.0.0 \
    MMA_DATA_DIR=/data \
    MMA_CONFIG=/data/mma_config.json \
    MMA_SYSTEM_CONFIG=/data/mma_system.json \
    MMA_INDEX_DB=/data/mma_index.db \
    MMA_PROGRESS=/data/progress.json \
    MMA_HTML=/app/mma.html \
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

WORKDIR /app
COPY --chmod=755 app/mma-go /app/mma-go
COPY --chmod=644 app/mma.html app/sw.js app/manifest.webmanifest app/artplayer.js app/dplayer.js app/icon-192.png app/icon-512.png app/apple-touch-icon.png /app/

RUN mkdir -p /data /media

VOLUME ["/data"]
EXPOSE 9212

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD curl -fsS http://127.0.0.1:9212/api/capabilities >/dev/null || exit 1

CMD ["/app/mma-go"]
