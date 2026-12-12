# 互连远程 · LinkRemote

[![build](https://github.com/pjnssb/linkremote/actions/workflows/build.yml/badge.svg)](https://github.com/pjnssb/linkremote/actions/workflows/build.yml)


自建、可脱离服务器运行的远程桌面软件：自建信令服务器 + 内建 TURN 中继 + 公共 STUN 打洞，支持局域网直连、
公网 IPv6 直连、H.264 硬件编码与自适应码率。界面版式对齐同类远控软件的常用布局。

> 本仓库为**原创实现**（Go + WebRTC + Web UI），不包含、不复制任何第三方程序的代码、图标、字体或二进制组件。
> 品牌、图标、文案均为原创。远程控制仅可用于**自己的设备**或**已获得明确授权的设备**；
> 严禁用于盗号、诈骗、偷窥、商业远控等违法用途。

## 功能

| 模块 | 能力 |
|---|---|
| 连接 | 自建服务器信令、公共 STUN 打洞、内建 TURN 中继、局域网直连、公网 IPv6 直连、纯直连模式（完全不用服务器） |
| 画面 | H.264/H.265(HEVC)，硬编优先 NVENC/AMF/QSV，自动回退 x264/x265；H.265 不可解码时自动回退 H.264；画质档位：流畅/均衡/高清/超清/原画/游戏高刷 |
| 低延迟 | DXGI Desktop Duplication 采集、零延迟编码参数、无 B 帧、按需关键帧、接收端缓冲最小化 |
| 自适应 | 控制端回传 RTT/丢包/帧率/码率，被控端自动升降码率/分辨率/帧率（带迟滞） |
| 输入 | 鼠标绝对坐标、多屏、多 DPI、滚轮、键盘扫描码、Unicode 文本、Ctrl+Alt+Del 组合 |
| 多屏 | 枚举显示器、远程切换屏幕、按显示器坐标映射输入 |
| 文件 | 拖拽文件上传到被控端下载目录（16 GiB 上限、SHA-256 校验） |
| 剪贴板 | 文本剪贴板双向同步 |
| 声音 | 可选：DirectShow 回环设备采集，Opus 编码（需启用立体声混音） |
| 安全 | 识别码+验证码、连接确认、密码哈希、TURN 临时凭证、访问密钥、直连风险提示 |
| 客户端 | 浏览器控制端、Electron 桌面端、原生 Android 控制端（Compose + WebRTC，含局域网发现） |
| 后台/更新 | 桌面关闭窗口隐藏到托盘，被控端后台常驻、可开机自启；设置页“检查更新”从 GitHub Release 升级 |

## 更新与后台运行

- **桌面端**：关闭主窗口会隐藏到系统托盘，被控端继续后台运行；托盘菜单提供“显示主窗口 / 打开被控面板 / 开机自启 / 退出”。
- **检查更新**：桌面与 Android 设置页点“检查更新”，对比 GitHub Release 最新版本；有新版本时显示下载入口，覆盖安装即可（桌面配置、识别码、验证码保留）。
- **Android 签名**：APK 使用仓库内固定 keystore（`android/app/linkremote.keystore`，仅本项目自用分发）签名，后续版本可覆盖安装；从早期 debug 签名版本升级需要先卸载一次。
- **服务器/独立被控端**：下载新二进制替换旧文件并重启即可，配置文件不变。

## 架构

    ┌────────────┐   WebSocket(JSON信令)   ┌──────────────────────┐
    │ 控制端      │◀──────────────────────▶│ linkremote-server     │
    │ 浏览器/桌面 │                        │ 信令 hub / 设备注册    │
    │ /Android   │                        │ ICE 下发 / 内建 TURN   │
    └─────┬──────┘                        │ Web UI 托管            │
          │  WebRTC(SRTP/DTLS/SCTP)        └──────────┬───────────┘
          │  H.264 + Opus + DataChannel               │
          ▼                                           │
    ┌────────────┐   WebSocket(JSON信令)              │
    │ host Agent │◀──────────────────────────────────┘
    │ ffmpeg 采集+编码 ──RTP──▶ Pion 视频轨  直连 HTTP/WS(64410) ◀── 局域网/IPv6
    │ SendInput 输入注入   UDP 发现(64401)
    └────────────┘

- **最省事**：一台 VPS 跑 linkremote-server（自带 TURN 与 Web UI），被控端只填服务器地址。
- **零服务器**：不填 serverUrl 或用 -no-server，被控端照样监听直连端口，对方打开直连页即可控制。
- **NAT 打洞**：双方使用同一批公共 STUN（可在设置改列表或自动选延迟最低），直连失败自动走内建 TURN。

## 快速开始

### 1. 构建（仓库不含编译产物，需要自行构建）

    go build -o bin/linkremote-server ./cmd/linkremote-server
    go build -o bin/linkremote-host   ./cmd/linkremote-host

桌面安装包已内置 ffmpeg；若单独运行 host 二进制，则需要自备 ffmpeg（8.x 推荐，带 ddagrab 与 h264_nvenc/h264_amf/h264_qsv/libx264），
放入 PATH 或在配置里指定 ffmpegPath。

### 2. 自建服务器（可选）

    ./bin/linkremote-server -gen -config configs/server.json
    ./bin/linkremote-server -config configs/server.json

| 端口 | 协议 | 用途 |
|---|---|---|
| 8080 | TCP | HTTP / WebSocket 信令 / Web 控制端 |
| 3478 | UDP+TCP | 内建 TURN 中继 |
| 5349 | TCP | TURN over TLS（可选） |
| 64410 | TCP | 被控端直连 Web 与 /direct/ws |
| 64400 | TCP | 被控端本地面板（仅 127.0.0.1） |
| 64401 | UDP | 局域网设备发现 |

生产环境建议用 nginx 终结 TLS（见 docs/DEPLOY.md），并把 ice.turn.publicHost 设为公网可达域名/IP。

### 3. 启动被控端

    ./bin/linkremote-host -config configs/host.json

首次启动自动生成 9 位识别码与 6 位验证码并写入配置。打开 http://127.0.0.1:64400/host 查看本机面板、
直连地址与连接确认弹窗。

### 4. 连接

- **浏览器**：打开 http://服务器:8080/ ，输入访问密钥（若已设置），点设备卡“远程控制”；或手动输入识别码+验证码。
- **纯直连**：把被控端面板上的 http://192.168.x.x:64410/ 或 IPv6 地址发给对方，对方浏览器打开后输入验证码。
  此时**完全没有任何服务器**。
- **桌面端**：cd desktop && npm install && npm start（需先把被控端 Agent 构建到 bin/）。
- **Android**：Android Studio 打开 android/ 构建安装原生 App；填服务器或直连地址，支持局域网扫描，触控/软键盘直接映射远程鼠标键盘。

## 优化点

1. **DXGI Desktop Duplication**：ddagrab 直接拿 GPU 纹理，失败自动回退 GDI，不阻塞渲染线程。
2. **编码器自检**：启动时真实编码一帧验证 NVENC/AMF/QSV（避免有编码器但无驱动），失败按序回退 x264。
3. **零延迟参数**：tune ll / zerolatency、无 B 帧、CBR、2 秒 GOP、dump_extra 让 SPS/PPS 随关键帧下发。
4. **RTP 时间戳连续**：切码率/分辨率重启 ffmpeg 时保持时间戳单调，控制端不花屏、不等待。
5. **自适应码率**：控制端每秒从 getStats() 回传 RTT/丢包/帧率，被控端带迟滞调整（最多每 3 秒一次），
   优先降码率，持续拥塞才降分辨率/帧率。
6. **低延迟播放**：控制端把 jitterBufferTarget 设为 0；鼠标移动走不可靠 DataChannel，键盘/剪贴板走可靠通道。
7. **直连优先**：ICE 同时收集 host/srflx/relay 候选；同局域网或双方都有公网 IPv6 时直接 P2P，TURN 只兜底。
8. **STUN 自动优选**：被控端启动后并发测速公共 STUN 列表，取延迟最低的若干台并把结果下发给控制端。
9. **输入直通**：鼠标绝对坐标按“所选显示器 + 虚拟桌面”换算；键盘发扫描码而非虚拟键，兼容游戏与输入法。

详见 docs/OPTIMIZATION.md。

## 目录结构

    linkremote/
    ├── cmd/                    linkremote-server / linkremote-host 入口
    ├── server/                 自建服务器：信令 hub、设备注册、TURN、HTTP API
    ├── internal/protocol/      全部线上协议（信令 / DataChannel / 文件帧）
    ├── internal/config/        服务器与被控端配置
    ├── internal/hostagent/     被控端：采集编码、WebRTC、输入、剪贴板、文件、直连、发现
    ├── internal/stunx/         公共 STUN 列表与延迟探测
    ├── internal/quality/       画质档位与自适应算法
    ├── internal/auth/          TURN 临时凭证 / 访问密钥
    ├── internal/identity/      识别码 / 验证码 / 机器指纹
    ├── internal/logx/          日志
    ├── web/                    控制端与被控端 UI（内嵌进 Go 二进制）
    ├── desktop/                Electron 桌面壳
    ├── android/                Android WebView 控制端
    ├── configs/                配置示例
    ├── deploy/                 Docker / systemd / nginx 示例
    └── docs/                   架构 / 协议 / 优化 / 部署 / 安全 / UI

## 配置摘要

服务器（configs/server.example.json）：

- accessKey：访问密钥，留空 = 开放（仅建议内网）。
- ice.stunServers：留空自动使用内置公共列表；ice.stunListUrl 可指向公共 STUN 列表（默认已内置 mondain 公共列表）。
- ice.turn：内建 TURN；publicHost/turn.publicHost 必须对外可达，否则不下发 TURN 配置。
- limits：设备数、并发会话、连接确认超时等。

被控端（configs/host.example.json）：

- serverUrl：信令服务器；留空 = 纯直连。
- device.confirmMode：ask 需要确认 / auto 自动同意 / deny 拒绝。
- direct：直连监听地址；capture：画质、码率、编码器、采集方式；ice：STUN/TURN。

## 常见问题

**Q：一定要有服务器吗？** 不。局域网或双方都有公网 IPv6 时，被控端直连端口即可工作。若双方都在 NAT 后且没有
公网 IPv6，需要服务器交换 SDP/ICE 候选并提供 TURN 兜底。

**Q：硬件编码不可用？** 看被控端面板“编码器”一栏；虚拟机/远程桌面通常没有可用硬编，会自动回退 x264。
也可把 capture.encoder 固定为 libx264。

**Q：没有声音？** 需要被控端有可采集回环设备（立体声混音或 screen-capture-recorder 的 virtual-audio-capturer），
并在配置中把 capture.audio 设为 true。

**Q：提示需要 TURN？** 双方对称 NAT 无法打洞，必须中继。把服务器 ice.turn.publicHost 配好并放行 3478，
或改成双方直连（同局域网 / 都有公网 IPv6）。

**Q：安全吗？** 验证码只保存在被控端（服务器仅存哈希）；直连模式在局域网内是明文 HTTP（通常没有证书），
请只在自己可信网络使用；公网部署强烈建议上 TLS。详见 docs/SECURITY.md。

## 许可

代码以 MIT 许可发布（见 LICENSE）。第三方依赖（Pion、gorilla/websocket 等）遵循各自许可。
本项目不含任何网易 UU 远程的代码、资源或商标；如需使用“UU远程”品牌/界面素材，请自行取得权利方授权。
