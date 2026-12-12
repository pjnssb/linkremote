# LinkRemote 服务器镜像（多阶段构建）
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/linkremote-server ./cmd/linkremote-server

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 linkremote
WORKDIR /data
COPY --from=build /out/linkremote-server /usr/local/bin/linkremote-server
# 配置文件挂载到 /data/server.json
EXPOSE 8080/tcp 3478/udp 3478/tcp 5349/tcp
USER linkremote
ENTRYPOINT ["/usr/local/bin/linkremote-server", "-config", "/data/server.json"]
