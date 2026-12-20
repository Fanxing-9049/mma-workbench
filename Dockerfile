# syntax=docker/dockerfile:1

# ---- frontend build stage ----
FROM node:22-alpine AS web
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
COPY web/viewer/package.json ./web/viewer/package.json
COPY web/admin/package.json ./web/admin/package.json
RUN cd web && npm ci --no-audit --no-fund
COPY web/viewer ./web/viewer
COPY web/admin ./web/admin
COPY web/shared ./web/shared
RUN cd web && npm run build

# ---- build stage ----
FROM golang:1.24-alpine AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/web/dist ./internal/web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/mma ./cmd/mma

# ---- runtime stage (static binary + CA certs + tzdata embedded) ----
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/mma /mma

ENV TZ=Asia/Shanghai
WORKDIR /data

VOLUME ["/data"]
EXPOSE 9212

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD ["/mma", "-healthcheck"]

ENTRYPOINT ["/mma"]
