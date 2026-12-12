# 架构设计

## 组件

    控制端(浏览器/Electron/Android)
       │  WebSocket JSON 信令              ┌──────────────────────────┐
       ├──────────────────────────────────▶│ linkremote-server         │
       │                                   │  · 信令 hub / 设备注册     │
       │                                   │  · 连接确认 / ICE 下发     │
       │  WebRTC SRTP/DTLS/SCTP            │  · 内建 TURN (3478)       │
       ▼                                   │  · Web UI 静态托管         │
    被控端 linkremote-host Agent            └────────────┬─────────────┘
       · ffmpeg 采集+编码 ──RTP──▶ Pion 视频轨            │ WebSocket JSON 信令
       · SendInput 输入注入                              │
       · 直连 HTTP/WS (64410) ◀── 局域网/IPv6 直连 ───────┘
       · UDP 发现广播 (64401)

## 信令流程（服务器模式）

1. 两端连 /ws，先发 hello（角色、协议版本、访问密钥），服务器回 welcome。
2. 被控端发 host.register（识别码、密码哈希、显示器、能力、网络、STUN 测速）；服务器广播 device.list。
3. 控制端发 join（识别码+验证码）；服务器校验哈希后向被控端推 join.request。
4. 被控端确认后回 join.decision；服务器创建会话，下发 join.result（控制端）与 session.start（被控端，含 TURN 临时凭证）。
5. 被控端创建 PeerConnection 并发 offer；控制端 answer；双方 candidate 经服务器 trickle 转发。
6. 会话中服务器只转发信令，不转发媒体；媒体走 WebRTC P2P 或 TURN。

## 纯直连流程（无服务器）

1. 被控端在 0.0.0.0:64410 提供控制端页面 / 与 WebSocket /direct/ws。
2. 控制端浏览器打开 http://被控端IP:64410/，页面通过 /api/discovery 自动识别直连模式。
3. 页面连 /direct/ws 并发 direct.auth（验证码）；被控端本地校验并按配置弹出确认。
4. 通过后返回 direct.auth.result（会话 ID + ICE 配置），同一连接承载 offer/answer/candidate。
5. 媒体走 WebRTC：同局域网用 host 候选直连；双方有公网 IPv6 时用 IPv6 host/srflx 候选直连。

注意：直连页面是 HTTP，没有 TLS；验证码即密码，仅建议可信网络使用，或自行套 HTTPS 反代。

## 媒体管线

    DXGI ddagrab / gdigrab
        │ 指定显示器 + 鼠标
        ▼
    hwdownload / scale / format nv12
        │ 目标分辨率与帧率
        ▼
    h264_nvenc | h264_amf | h264_qsv | libx264
        │ CBR / 零延迟 / 2s GOP
        ▼
    ffmpeg RTP ──▶ 本地 UDP ──▶ 重写 SSRC/PT/seq/ts ──▶ Pion TrackLocalStaticRTP ──▶ DTLS-SRTP

为什么绕一圈 RTP：ffmpeg 负责采集/色彩/编码/切片/时间戳，Pion 只负责 SRTP 与 ICE，避免自己实现 H.264
分片、SPS/PPS 注入与帧边界识别。重启编码器时保留 RTP 时间戳基准，控制端解码器不重置。

## 输入管线

控制端把鼠标坐标归一化为“所选显示器内 (0..1)”，经不可靠 DataChannel 发送（rAF 合并）。
被控端换算到虚拟桌面绝对坐标，用 SendInput(MOUSEEVENTF_ABSOLUTE|MOUSEEVENTF_VIRTUALDESK) 注入。
键盘发送浏览器 KeyboardEvent.code，被控端查扫描码表后用 KEYEVENTF_SCANCODE 注入；中文/emoji 走 KEYEVENTF_UNICODE。

## 状态与容错

- 信令断开：被控端指数退避重连（1s→30s）；控制端 WebSocket 关闭即结束会话。
- ICE 失败：iceconnectionstate=failed 提示配置 TURN；服务器下发的 TURN 凭证带过期时间。
- 采集失败：按“采集方式 × 编码器”矩阵依次回退；ffmpeg 意外退出自动重启一次。
- 编码器切换：每次变更整条管线重启并产生新的 IDR，控制端短暂卡顿通常小于 300ms。
