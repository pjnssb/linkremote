# 线上协议

所有信令是 UTF-8 JSON 文本帧，外层固定：

    { "v": 1, "type": "join", "id": "可选", "ts": 1710000000000, "data": { ... } }

v 必须等于 protocol.Version（当前 1），否则服务器关闭连接。新增字段必须可选；删除字段需提升版本。

## 信令消息

| type | 方向 | data |
|---|---|---|
| hello | C→S | {role, version, accessKey?, platform, clientName, clientVersion, deviceId?} |
| welcome | S→C | {serverName, version, protocolVersion, accessKeyRequired, stunServers[], features[], serverTime} |
| error | 双向 | {code, message, detail?} |
| ping/pong | 双向 | – |
| host.register | H→S | {deviceId, passwordHash, name, os, version, monitors[], caps, confirmMode, network, stunStats[], hostUiPort} |
| host.registered | S→H | {deviceId, preferredStun?} |
| host.stats | H→S | {sessionId, path, encoder, width, height, fps, bitrateKbps, encodeMs, rttMs, lossPct} |
| device.list | S→C | {devices[]} |
| join | C→S | {deviceId, password, clientName, platform, mode?, requestId?} |
| join.request | S→H | {requestId, deviceId, controllerName, controllerPlatform, mode, expiresAt} |
| join.decision | H→S | {requestId, accept, reason?} |
| join.result | S→C | {requestId, accepted, reason?, sessionId?, host?, iceServers[], preferredStun?} |
| session.start | S→H | {sessionId, controllerName, controllerPlatform, iceServers[]} |
| session.ended | S→C/H | {sessionId, reason?} |
| hangup | 双向 | {sessionId, reason?} |
| signal | 双向 relay | {sessionId, kind, sdp?, candidate?} |
| ice.config | S→C | 会话外刷新 ICE 配置 |

密码只上传 passwordHash = SHA-256(deviceId + ":" + password)，服务器不保存明文。
服务器对 join 做设备在线、密码哈希、连接确认超时（默认 30s）三重校验。

## 编码协商（H.264 / H.265）

`join` / `direct.auth` 可携带：

    "codecs": ["h265", "h264"]   // 控制端支持/偏好的视频编码，可省略（默认 h264）

服务器把 `codecs` 经 `join.request` 转发给被控端，并在 `session.start` 中原样带回；
被控端据此选择一个编码并只注册该编码的 SDP（H.265 使用 payload type 97，H.264 使用 96）。
若控制端 answer 未选择 H.265，被控端发送 `signal kind=restart`，控制端重建 PeerConnection 后
被控端再发新的 `offer`（回退 H.264），会话保持不中断。

## WebRTC 信令

    { "type": "signal", "data": {
        "sessionId": "...",
        "kind": "offer" | "answer" | "candidate" | "renegotiate" | "bye",
        "sdp": "...",
        "candidate": { "candidate": "...", "sdpMid": "0", "sdpMLineIndex": 0, "usernameFragment": "..." }
    }}

trickle ICE：候选产生即转发；对端在 setRemoteDescription 之前收到候选需缓存。

## ICE 配置

    { "iceServers": [
        { "urls": ["stun:stun.l.google.com:19302"] },
        { "urls": ["turn:relay.example.com:3478?transport=udp"], "username": "1710000000:abc", "credential": "base64hmac" }
    ]}

TURN 临时凭证（coturn REST 兼容）：

    username   = <过期Unix秒>:<会话ID>
    credential = base64(HMAC-SHA1(secret, username))
    服务端校验 key = MD5(username + ":" + realm + ":" + credential)

内建 TURN 与外部 coturn 可共用同一 secret。

## DataChannel

被控端在 offer 中创建三条通道：

| label | 可靠/有序 | 用途 |
|---|---|---|
| ctrl | 可靠有序 | 控制指令、剪贴板、文件元数据、统计、延迟探针 |
| input | 不可靠无序 | 鼠标移动 |
| file | 可靠有序 | 文件二进制分块 |

ctrl 消息统一为 {"t":"类型","d":{...}}，类型见 internal/protocol/dcmessage.go：
hello / settings / settings.ack / client.stats / clipboard / clipboard.req / notify / monitors /
monitor.select / keyframe / latency.probe / latency.pong / file.offer / file.accept / file.begin /
file.end / file.done / file.progress / session.end。

input 消息：

| t | 字段 | 说明 |
|---|---|---|
| m | x, y (0..1) | 鼠标移动（所选显示器内归一化） |
| b | b, d | 鼠标键：0 左 1 中 2 右 3 后退 4 前进 |
| w | x2, y2 | 滚轮横向/纵向像素增量 |
| k | c, d | 键盘 KeyboardEvent.code 按下/抬起 |
| t | v | Unicode 文本 |

file 通道帧：4 字节小端序号 + 数据；file.begin 后从 0 递增，接收端校验连续性。

## 直连 WebSocket

路径 /direct/ws（被控端 64410），先发：

    { "type": "direct.auth", "data": { "password": "ABCDEF", "clientName": "浏览器", "platform": "web", "mode": "control" } }

被控端回：

    { "type": "direct.auth.result", "data": { "ok": true, "sessionId": "...", "host": {...}, "iceServers": [...], "requiresApproval": false } }

随后复用 signal / hangup 完成 WebRTC 协商。直连模式没有 host.register 与服务器。

## HTTP API

被控端本地面板（仅绑定 127.0.0.1）：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | /api/host/info | 状态 |
| POST | /api/host/config | 白名单配置 |
| POST | /api/host/decide | 同意/拒绝 |
| POST | /api/host/password | 更换验证码 |
| GET/POST | /api/host/clipboard | 剪贴板 |
| GET | /api/monitors | 显示器 |
| GET/DELETE | /api/sessions | 会话/断开 |
| WS | /host/ws | 事件推送 |

直连端口（0.0.0.0:64410）：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | / | 控制端页面 |
| GET | /api/discovery | 直连信息 |
| WS | /direct/ws | 直连信令 |

服务器：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | /api/health | 存活与计数 |
| GET | /api/server | 站点信息与功能开关 |
| GET | /api/ice?identity= | 一次性 ICE 配置（含 TURN 凭证，需访问密钥） |
| GET | /api/stun | STUN 列表与测速结果 |
| POST | /api/stun/refresh | 触发重新测速 |

## 局域网发现

被控端每几秒向 255.255.255.255:64401 发 UDP：

    { "svc": "linkremote", "version": 1, "deviceId": "123456789", "name": "PC",
      "os": "Windows", "appVersion": "1.0.0", "httpPort": 64410,
      "directWsPath": "/direct/ws", "ts": 1710000000000 }

桌面/Android 可发送文本 LINKREMOTE? 探测，被控端单播回同一 Beacon。
