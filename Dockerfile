FROM python:3.11-slim

ENV PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    TZ=Asia/Shanghai \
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

WORKDIR /app
COPY --chmod=755 app/ /app/
# 闭源：只保留编译后的字节码，删除 .py 源码
RUN python3 -m compileall -q -b /app/mma_server.py && rm -f /app/mma_server.py && chmod 755 /app/mma_server.pyc

RUN mkdir -p /data /media

VOLUME ["/data"]
EXPOSE 9212

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD python3 -c "import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:9212/api/capabilities', timeout=3).status==200 else 1)"

CMD ["python3", "/app/mma_server.pyc"]
