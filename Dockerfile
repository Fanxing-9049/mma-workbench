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

ENV TZ=Asia/Shanghai
WORKDIR /data

VOLUME ["/data"]
EXPOSE 9212

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD ["/mma", "-healthcheck"]

ENTRYPOINT ["/mma"]
