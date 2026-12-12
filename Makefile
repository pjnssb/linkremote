# LinkRemote 常用构建命令。默认不提交编译产物；执行本文件才会生成二进制。
GO ?= go
BIN := bin

.PHONY: all server host fmt vet test clean docker

all: server host

server:
	$(GO) build -trimpath -o $(BIN)/linkremote-server ./cmd/linkremote-server

host:
	$(GO) build -trimpath -o $(BIN)/linkremote-host ./cmd/linkremote-host

fmt:
	gofmt -w .

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

clean:
	rm -rf $(BIN)

docker:
	docker compose -f deploy/docker-compose.yml build
