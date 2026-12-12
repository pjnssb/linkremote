# 优化设计（为什么低延迟 / 为什么稳）

## 1. 采集

- 首选 DXGI Desktop Duplication（ffmpeg 的 ddagrab 过滤器）：直接从 GPU 取帧，支持光标合成，
  在高分屏/高帧率下 CPU 占用远低于 GDI。
- 回退 gdigrab：按显示器虚拟坐标 offset 抓取，兼容旧系统、虚拟机与没有 D3D11 的环境。
- 采集方式在启动时真实抓一帧验证，失败自动切换；运行中 ffmpeg 异常退出会重启一次并回退。
- 采集帧率与编码帧率一致，帧输出用 fps 过滤器限制；不用的旧帧不会堆积（ffmpeg 内部只保留最新帧）。

## 2. 编码

- 启动时先枚举编码器，再**真实编码一帧**验证硬件可用性：NVENC → AMF → QSV → libx264。
  这样避免“编码器列表里有、但驱动/硬件不可用”导致会话黑屏。
- 低延迟参数：
  - NVENC: preset p1、tune ll、CBR、无 B 帧、baseline
  - AMF: usage lowlatency、quality speed、CBR、无 B 帧
  - QSV: veryfast、CBR、无 lookahead、baseline
  - x264: ultrafast、zerolatency、bframes=0、ref=1、no-scenecut、repeat_headers
- GOP = 2 秒；关键帧前通过 dump_extra 注入 SPS/PPS，保证任何时刻接入的新解码器都能出图。
- 分辨率：按档位上限 + 显示器原尺寸 + 缩放百分比计算，保持宽高比且宽高均为偶数。

## 3. H.265 / HEVC（可选，自动回退）

- 被控端同时探测 H.264 与 H.265 编码器：hevc_nvenc / hevc_amf / hevc_qsv / libx265。
- 控制端在加入会话时声明自己支持的编码（浏览器通过 RTCRtpReceiver.getCapabilities 检测；
  Android 端默认只声明 H.264，可在设置中开启“尝试 H.265”）。
- 选择顺序：控制端声明支持 H.265 且被控端有 H.265 编码器 → H.265；否则 H.264。
- H.265 offer 使用 payload type 97（RFC 7798），ffmpeg 直接输出 H.265 RTP，Pion 只做
  SSRC/PT/seq/ts 归一化与 SRTP 加密。
- 若控制端最终 answer 未选择 H.265（例如浏览器没有 HEVC 硬解/授权），被控端自动发送
  restart 信令，两端重建 PeerConnection 并切回 H.264，整个过程约 1 秒，不会断开会话。
- 降码率/升码率仍沿用自适应算法；H.265 在相同画质下通常可节省 20%~40% 带宽。

## 4. 传输

- WebRTC（DTLS-SRTP）：H.264 视频、Opus 音频、SCTP DataChannel。
- ICE 同时收集 host / srflx（STUN）/ relay（TURN）候选：
  - 同局域网：host 候选直接连通，零中继流量；
  - 双方有公网 IPv6：IPv6 host/srflx 候选直连；
  - 对称 NAT：自动切 TURN。
- STUN 自动优选：被控端启动时对内置公共列表并发测速（3 次采样取中位数），把延迟最低的前 N 个
  写入注册信息，服务器在下发 ICE 配置时优先使用。
- TURN 凭证是临时 HMAC（默认 1 小时过期），同一套算法兼容 coturn。
- 服务器只转发信令，不转发媒体。

## 5. 接收端与自适应

控制端每秒从 pc.getStats() 采集：

- candidate-pair.currentRoundTripTime → RTT
- inbound-rtp.jitter / packetsLost / packetsReceived → 抖动、丢包率
- inbound-rtp.framesPerSecond / bytesReceived → 接收帧率、接收码率
- 应用层 latency.probe/pong → 端到端延迟

通过 ctrl DataChannel 回传 client.stats。被控端自适应算法（internal/quality）：

1. 差评：丢包 ≥ 4% 或 RTT ≥ 220ms 或接收帧率 < 目标 60%，连续 2 次或非常差（丢包 ≥ 10% /
   RTT ≥ 400ms / 帧率 < 40%）立即处理。
2. 降档顺序：先码率 ×0.65（最低 25% 上限）；持续拥塞再缩放 ×0.85、帧率 ×0.85（有下限）。
3. 好评：丢包 < 1% 且 RTT < 90ms 且帧率达标，连续 4 次后码率 ×1.15 缓慢回升，再恢复分辨率/帧率。
4. 任意调整间隔 ≥ 3 秒，避免频繁重启 ffmpeg；重启时 RTP 时间戳保持单调，控制端不花屏。
5. 控制端把 receiver.jitterBufferTarget = 0，并设置 video.playoutDelayHint = 0，尽量降低缓冲。

## 6. 输入

- 鼠标移动走不可靠 DataChannel（maxRetransmits=0），前端用 requestAnimationFrame 合并，最多 60~120 次/秒；
  丢包不会补发旧坐标，避免“橡皮筋”。
- 键盘/按键/文本走可靠通道，避免丢键。
- 绝对坐标：控制端归一化到所选显示器 (0..1)，被控端换算到虚拟桌面绝对坐标，
  使用 MOUSEEVENTF_ABSOLUTE | MOUSEEVENTF_VIRTUALDESK，支持多屏、负坐标、不同 DPI。
- 键盘发扫描码（KEYEVENTF_SCANCODE），不受被控端输入法/键盘布局影响；中文/emoji 走 KEYEVENTF_UNICODE。
- 组合键（Ctrl+Alt+Delete）通过连续按键事件发送；Windows 安全桌面（UAC/登录界面）无法被普通注入，
  这是系统限制，不是软件问题。

## 7. 其他

- 直连页与服务器页共用同一套前端，减少维护成本；直连时零中心服务器。
- 局域网 UDP 发现让桌面/Android 不用手输 IP。
- 文件传输：独立可靠通道 + 4 字节序号 + 流控（bufferedAmount 上限 1 MB），接收端 SHA-256 校验。
- 剪贴板轮询 700ms，只有变化才同步，避免无意义流量。

## 8. 可调参数速查（被控端 config）

| 字段 | 说明 | 建议 |
|---|---|---|
| capture.fps | 采集/编码帧率 | 30/60/120/144 |
| capture.bitrateKbps | 初始码率 | 1080p60 约 3500~6000 |
| capture.maxBitrateKbps | 自适应上限 | 按上行带宽 80% |
| capture.encoder | auto / h264_nvenc / h264_amf / h264_qsv / libx264 等 | 有硬编用 auto |
| capture.codec | auto / h264 / h265 | 控制端支持且追求带宽时用 auto |
| capture.method | auto / ddagrab / gdigrab | auto |
| capture.adaptive | 自适应开关 | true |
| capture.keyframeSec | GOP 秒数 | 2 |
| ice.probe.autoSelect | STUN 自动优选 | true |
