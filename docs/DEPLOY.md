# 部署指南

## 方案 A：单机 VPS（推荐）

一台有公网 IP 的 Linux VPS 同时跑信令、TURN 与 Web UI。

### 1. 准备

    # 放行端口（以 ufw 为例）
    ufw allow 8080/tcp
    ufw allow 3478/udp
    ufw allow 3478/tcp
    # 如果启用 TURN over TLS
    ufw allow 5349/tcp

### 2. 配置

复制 configs/server.example.json 为 /etc/linkremote/server.json，至少修改：

- accessKey：改成随机长字符串（客户端填写同一个）。
- ice.turn.publicHost：服务器公网域名或 IP（TURN 对外通告地址）。
- ice.turn.secret：留空则每次启动随机生成；生产建议写入固定值，方便以后切 coturn。
- ice.turn.externalIps：如果服务器在 NAT 后（云厂商内网映射），填公网 IP。

### 3. systemd

见 deploy/systemd/linkremote-server.service，安装：

    cp bin/linkremote-server /usr/local/bin/
    cp deploy/systemd/linkremote-server.service /etc/systemd/system/
    systemctl daemon-reload
    systemctl enable --now linkremote-server

### 4. nginx + TLS（强烈建议）

WebRTC 媒体本身是加密的，但信令与验证码走 WebSocket/HTTP，公网裸奔不安全。
用 nginx 终结 TLS，并把 /ws 反代到 8080：

见 deploy/nginx/linkremote.conf。被控端把 serverUrl 填 wss://你的域名/ws。

### 5. 验证

    curl https://你的域名/api/health
    curl "https://你的域名/api/stun?key=你的访问密钥"

## 方案 B：Docker

    docker compose -f deploy/docker-compose.yml up -d --build

注意 TURN 需要 host 网络或显式映射大量 UDP 端口；示例采用 host 网络模式（Linux）。

## 方案 C：完全不用服务器

被控端不填 serverUrl（或 -no-server）。适用条件：

- 双方在同一局域网；或
- 双方都有可路由的公网 IPv6，且防火墙放行 64410/TCP 与 WebRTC UDP 端口。

此时浏览器直接打开被控端面板显示的直连地址即可。若双方都在 NAT 后，没有公网 IPv6，
则必须有服务器做信令 + TURN，否则无法连通。

## TURN 说明

- 内建 TURN 与 coturn 兼容同一套 HMAC 临时凭证算法。
- 服务器位于 NAT 后时，RelayAddress 必须是对外可达 IP（externalIps/publicHost），否则客户端拿到
  的是内网 relay 地址，中继不可用。
- 云服务器安全组需要放行 3478 与 TURN 分配的 relay 端口段（默认由系统随机分配；如需固定，
  可在 TURN 配置中扩展或前置 coturn 的 min-port/max-port）。

## Android / 桌面端发布

- Android：Android Studio 打开 android/ 构建，或命令行 gradle :app:assembleDebug。
- 桌面端：desktop/ 下 npm install && npm run dist；打包前把 linkremote-host.exe 放到 bin/。

## 反向代理要点

- /ws 需要 Upgrade/Connection 头透传，并关闭 proxy_buffering。
- 如果 nginx 在服务器本机，TURN 仍走 UDP 3478，不经过 nginx。
- 证书可用 Let's Encrypt：certbot --nginx -d remote.example.com。
