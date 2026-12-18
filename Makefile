BIN := dist/mma
GO ?= go
LDFLAGS := -s -w

.PHONY: web build test vet run cross clean

web:
	cd web && npm ci --no-audit --no-fund && npm run build

build: web
	$(GO) build -trimpath -o $(BIN) ./cmd/mma

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

run: build
	./$(BIN)

# 交叉编译到 NAS 常用架构（纯 Go，无 cgo）
cross:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/mma-linux-amd64 ./cmd/mma
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/mma-linux-arm64 ./cmd/mma

clean:
	rm -rf dist
