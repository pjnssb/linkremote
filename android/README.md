# LinkRemote Android 控制端（原生）

## 形态

原生 Kotlin + Jetpack Compose + 官方 WebRTC SDK，**不是 WebView 壳**：

- 设备列表 / 最近连接 / 连接弹窗 / 会话工具栏 / 设置 全部为 Compose 原生界面；
- 远程画面用 SurfaceViewRenderer（H.264 硬件解码），支持触控映射、软键盘 / 中文输入法、双指滚动、右键；
- 信令使用 OkHttp WebSocket，与桌面端共用同一套协议；
- 支持“局域网发现”：向 64401 广播探测，列出被控端直连地址，一键连接；
- 视频编码默认 H.264；设置里可开启“尝试 H.265”（设备/内核支持 HEVC 硬解时可用，失败由被控端自动回退 H.264）；
- 同时支持“服务器模式”和“完全不用服务器”的直连模式。

## 目录

    android/app/src/main/java/io/linkremote/mobile/
    ├── MainActivity.kt           Compose 入口 + WebRTC 引擎生命周期
    ├── Discovery.kt              局域网 UDP 发现
    ├── data/Prefs.kt             设置 / 最近连接
    ├── net/
    │   ├── Proto.kt              协议模型 / ICE / 显示器
    │   └── SignalingClient.kt    WebSocket 信令
    ├── rtc/
    │   ├── WebRtcEngine.kt       PeerConnectionFactory / EglBase 单例
    │   └── RemoteSession.kt      answerer、DataChannel、输入、统计、自适应反馈
    └── ui/
        ├── AppController.kt      UI 与信令/会话的粘合层
        ├── Theme.kt              深色主题（与桌面端同一套配色）
        ├── HomeScreen.kt         设备列表 / 直连 / 最近连接 / 局域网扫描
        ├── SettingsScreen.kt     服务器、访问密钥、画质、STUN
        ├── RemoteScreen.kt       远程画面、手势、工具栏、统计
        └── Components.kt         通用卡片 / 按钮 / 输入框

## 构建（不提交 apk）

用 Android Studio 打开本目录，等待 Gradle Sync：

- Debug：./gradlew :app:assembleDebug
- Release：./gradlew :app:assembleRelease（需签名配置）

主要依赖已在 app/build.gradle 里声明：

- androidx.compose（BOM 2024.06.00）+ activity-compose
- com.squareup.okhttp3:okhttp
- io.github.webrtc-sdk:android（官方 WebRTC Android SDK）

> 仓库约定只写源码、不提交编译产物，所以没有放 gradle wrapper jar、apk 或第三方 SDK 二进制。

## 使用

1. 设置里填服务器地址（例如 ws://你的VPS:8080/ws）与访问密钥；
2. 或连接弹窗选“直连连接”，填被控端面板上的 http://192.168.1.8:64410/ 与验证码；
3. 连接成功后进入会话界面：
   - 单指拖动 = 移动鼠标；轻点 = 左键点击；双指滑动 = 滚轮；双指轻点 = 右键；
   - “键盘”打开软键盘/中文输入法，输入内容直接发到远程；
   - 工具栏可切画质/帧率/屏幕、全屏隐藏状态栏、剪贴板同步、断开；
   - “统计”显示 RTT / 帧率 / 码率 / 丢包 / 分辨率 / 编码器与连接路径（直连 / P2P / 中继）。

## 与桌面端的关系

Android 只是控制端；被控端仍由 Windows 的 linkremote-host（Go + ffmpeg）提供。
两端信令、ICE、DataChannel 协议完全一致（见 ../docs/PROTOCOL.md）。
