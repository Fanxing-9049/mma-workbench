FROM golang:1.27.5-bookworm AS build

WORKDIR /src
COPY go/go.mod go/go.sum ./
RUN go mod download
COPY go/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags '-s -w' -o /out/mma-go .

FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata curl cifs-utils && rm -rf /var/lib/apt/lists/*

ENV TZ=Asia/Shanghai

WORKDIR /app
COPY --from=build --chmod=755 /out/mma-go /app/mma-go
COPY --chmod=644 app/mma.html app/sw.js app/manifest.webmanifest app/artplayer.js app/dplayer.js app/icon-192.png app/icon-512.png app/apple-touch-icon.png /app/

RUN mkdir -p /data /media

# 配置文件默认从当前工作目录 /data/mma.yaml 读取，所有路径在 YAML 里配置
WORKDIR /data
VOLUME ["/data"]
EXPOSE 9212

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD curl -fsS http://127.0.0.1:9212/healthz >/dev/null || exit 1

CMD ["/app/mma-go"]
