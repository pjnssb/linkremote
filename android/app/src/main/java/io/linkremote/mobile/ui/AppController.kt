package io.linkremote.mobile.ui

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import io.linkremote.mobile.BuildConfig
import io.linkremote.mobile.data.Prefs
import io.linkremote.mobile.net.ConnectTarget
import io.linkremote.mobile.net.DeviceItem
import io.linkremote.mobile.net.Proto
import io.linkremote.mobile.net.SessionInfo
import io.linkremote.mobile.net.SignalingClient
import io.linkremote.mobile.rtc.RemoteSession
import okhttp3.OkHttpClient
import okhttp3.Request
import org.json.JSONObject
import java.net.URLEncoder
import kotlin.concurrent.thread

/** UI 与信令 / 会话之间的粘合层（用 Compose state 暴露给界面）。 */
class AppController(context: Context) {
    private val appContext = context.applicationContext
    val prefs = Prefs(appContext)
    private val main = Handler(Looper.getMainLooper())

    var screen by mutableStateOf(Screen.Home)
    var statusText by mutableStateOf("未连接")
    var serverConnected by mutableStateOf(false)
        private set
    var devices by mutableStateOf<List<DeviceItem>>(emptyList())
        private set
    var recent by mutableStateOf(prefs.recent())
        private set
    var connectError by mutableStateOf("")
    var connecting by mutableStateOf(false)
    var pendingJoinDevice by mutableStateOf("")
        private set

    var remoteTitle by mutableStateOf("")
    var remoteStateText by mutableStateOf("连接中…")
    var remotePath by mutableStateOf("")
    var remoteEncoder by mutableStateOf("")
    var remoteStats by mutableStateOf(RemoteSession.RemoteStats())
    var remoteMonitors by mutableStateOf<List<io.linkremote.mobile.net.MonitorInfo>>(emptyList())
    var remoteClipboard by mutableStateOf("")
    var remoteConnected by mutableStateOf(false)
    var remoteSnackbar by mutableStateOf("")
    var session: RemoteSession? = null
        private set

    private var serverSig: SignalingClient? = null
    private var activeSig: SignalingClient? = null
    private var joinRequestId: String = ""
    var scanning by mutableStateOf(false)
        private set
    var lanDevices by mutableStateOf<List<Pair<String, String>>>(emptyList())
        private set
    var lanHint by mutableStateOf("")
        private set

    init {
        if (prefs.serverUrl.isNotBlank()) connectServer()
    }

    /* ---------------- 服务器信令 ---------------- */

    fun connectServer() {
        val url = normalizeWsUrl(prefs.serverUrl)
        if (url.isEmpty()) {
            statusText = "未配置服务器（可使用直连）"
            return
        }
        serverSig?.close()
        serverSig = SignalingClient(object : SignalingClient.Listener {
            override fun onOpen() {
                serverConnected = true
                statusText = "已连接服务器"
                serverSig?.send("hello", Proto.hello(prefs.accessKey, "Android 控制端"))
            }

            override fun onMessage(type: String, data: JSONObject) {
                when (type) {
                    "welcome" -> statusText = "已连接 " + data.optString("serverName", "服务器")
                    "device.list" -> updateDevices(data)
                    "join.result" -> onJoinResult(data)
                    "signal" -> session?.handleSignal(data)
                    "session.ended" -> closeRemote("被控端结束了会话")
                    "error" -> {
                        val msg = data.optString("message", "服务器错误")
                        if (connecting) { connecting = false; connectError = msg }
                        statusText = msg
                    }
                }
            }

            override fun onClosed(reason: String) {
                serverConnected = false
                statusText = "服务器断开"
            }

            override fun onFailure(message: String) {
                serverConnected = false
                statusText = "服务器连接失败：" + message
                if (connecting) { connecting = false; connectError = message }
            }
        })
        serverSig?.connect(url)
    }

    private fun updateDevices(data: JSONObject) {
        val arr = data.optJSONArray("devices") ?: return
        val out = ArrayList<DeviceItem>()
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            val caps = o.optJSONObject("caps")
            out.add(
                DeviceItem(
                    deviceId = o.optString("deviceId", ""),
                    name = o.optString("name", "未命名设备"),
                    os = o.optString("os", "Windows"),
                    online = o.optBoolean("online", true),
                    monitors = o.optJSONArray("monitors")?.length() ?: 0,
                    hardware = caps?.optString("hardwareCodec", "")?.let { it.isNotEmpty() && it != "none" } ?: false,
                )
            )
        }
        devices = out
    }

    /* ---------------- 连接流程 ---------------- */

    fun connectDevice(deviceId: String, password: String) {
        connectError = ""
        val sig = serverSig
        if (sig == null || !sig.connected) {
            connectError = "未连接服务器，请先在设置中填写服务器地址"
            return
        }
        connecting = true
        joinRequestId = "android-" + System.currentTimeMillis()
        pendingJoinDevice = deviceId
        sig.send("join", Proto.join(deviceId, password, joinRequestId, "Android 控制端", clientCodecs()))
        statusText = "已发送连接请求，等待被控端确认…"
    }

    private fun onJoinResult(data: JSONObject) {
        if (!connecting) return
        if (!data.optBoolean("accepted", false)) {
            connecting = false
            connectError = data.optString("reason", "被控端拒绝了连接")
            return
        }
        val host = data.optJSONObject("host")
        val sessionId = data.optString("sessionId", "")
        if (sessionId.isEmpty()) { connecting = false; connectError = "会话创建失败"; return }
        val ice = Proto.parseIceServers(data)
        val monitors = Proto.parseMonitors(host)
        val info = SessionInfo(
            sessionId = sessionId,
            hostName = host?.optString("name", "远程设备") ?: "远程设备",
            hostDeviceId = host?.optString("deviceId", pendingJoinDevice) ?: pendingJoinDevice,
            iceServers = ice,
            monitors = monitors,
        )
        pendingJoinDevice = ""
        connecting = false
        prefs.saveRecent(info.hostName, info.hostDeviceId)
        recent = prefs.recent()
        startSession(info, serverSig)
    }

    fun connectDirect(address: String, password: String) {
        connectError = ""
        val base = normalizeDirectUrl(address)
        if (base.isEmpty()) { connectError = "请输入直连地址"; return }
        val wsUrl = base.replace("http://", "ws://").replace("https://", "wss://") + "/direct/ws"
        activeSig = SignalingClient(object : SignalingClient.Listener {
            override fun onOpen() {
                activeSig?.send("direct.auth", Proto.directAuth(password, "Android 控制端", "android-" + System.currentTimeMillis(), clientCodecs()))
                statusText = "直连验证中…"
            }

            override fun onMessage(type: String, data: JSONObject) {
                when (type) {
                    "direct.auth.result" -> {
                        if (!data.optBoolean("ok", false)) {
                            connectError = data.optString("reason", "直连认证失败")
                            activeSig?.close()
                            return
                        }
                        val host = data.optJSONObject("host")
                        val sessionId = data.optString("sessionId", "")
                        val ice = Proto.parseIceServers(data)
                        val info = SessionInfo(
                            sessionId = sessionId,
                            hostName = host?.optString("name", "直连设备") ?: "直连设备",
                            hostDeviceId = host?.optString("deviceId", "") ?: "",
                            iceServers = ice,
                            monitors = Proto.parseMonitors(host),
                        )
                        if (info.hostDeviceId.isNotEmpty()) prefs.saveRecent(info.hostName, info.hostDeviceId)
                        recent = prefs.recent()
                        startSession(info, activeSig)
                    }
                    "signal" -> session?.handleSignal(data)
                    "session.ended" -> closeRemote("被控端结束了会话")
                    "error" -> connectError = data.optString("message", "直连错误")
                }
            }

            override fun onClosed(reason: String) {
                if (remoteConnected) closeRemote("直连断开")
            }

            override fun onFailure(message: String) {
                connectError = "直连失败：" + message
                statusText = "直连失败"
            }
        })
        activeSig?.connect(wsUrl)
    }

    private fun startSession(info: SessionInfo, sig: SignalingClient?) {
        if (sig == null) return
        activeSig = sig
        val remote = RemoteSession(info, sig, object : RemoteSession.Callback {
            override fun onState(text: String) {
                remoteStateText = text
                if (text.contains("已连接")) remoteConnected = true
            }

            override fun onConnected() {
                remoteConnected = true
                remoteTitle = info.hostName
                screen = Screen.Remote
            }

            override fun onClosed(reason: String) { closeRemote(reason) }

            override fun onHostHello(name: String, monitors: List<io.linkremote.mobile.net.MonitorInfo>, encoder: String, caps: JSONObject?) {
                remoteTitle = if (name.isNotEmpty()) name else info.hostName
                remoteMonitors = monitors
                remoteEncoder = encoder
            }

            override fun onClipboard(text: String) {
                remoteClipboard = text
                remoteSnackbar = "已同步远程剪贴板"
            }

            override fun onStats(stats: RemoteSession.RemoteStats) { remoteStats = stats }

            override fun onPath(path: String) { remotePath = path }
        })
        session = remote
        remoteTitle = info.hostName
        remotePath = ""
        remoteStateText = "连接中…"
        screen = Screen.Remote
        remote.start()
        // 先尝试主动协商（部分实现会先发 offer，被控端也会主动发，二者都可处理）。
    }

    fun closeRemote(reason: String) {
        val s = session ?: return
        session = null
        remoteConnected = false
        try {
            activeSig?.send("hangup", Proto.hangup("", reason))
        } catch (_: Exception) {
        }
        s.close(reason)
        if (activeSig != null && activeSig !== serverSig) {
            activeSig?.close()
            activeSig = null
        }
        screen = Screen.Home
        statusText = if (reason.isNotEmpty()) reason else statusText
    }

    fun leaveRemote() = closeRemote("你已断开连接")

    /** 系统返回键：远程页→断开回首页；设置页→首页；首页交给系统退出。 */
    fun goBack() {
        when (screen) {
            Screen.Remote -> leaveRemote()
            Screen.Settings -> screen = Screen.Home
            Screen.Home -> {}
        }
    }

    /** 本端支持的视频编码列表：默认仅 H.264；开启“尝试 H.265”后声明 H.265（失败由被控端自动回退）。 */
    private fun clientCodecs(): List<String> =
        if (prefs.codecPref.equals("h265", ignoreCase = true)) listOf("h265", "h264") else listOf("h264")

    /** 版本更新检查（GitHub Release）。
     */
    data class UpdateInfo(val latest: String = "", val url: String = "", val hasUpdate: Boolean = false, val message: String = "")

    var updateChecking by mutableStateOf(false)
        private set
    var updateInfo by mutableStateOf<UpdateInfo?>(null)
        private set

    fun checkUpdate() {
        if (updateChecking) return
        updateChecking = true
        updateInfo = UpdateInfo(message = "正在检查更新…")
        thread(name = "linkremote-update") {
            var result: UpdateInfo
            try {
                val req = Request.Builder()
                    .url("https://api.github.com/repos/pjnssb/linkremote/releases/latest")
                    .header("Accept", "application/vnd.github+json")
                    .header("User-Agent", "LinkRemote-Android")
                    .build()
                OkHttpClient().newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) error("GitHub HTTP " + resp.code)
                    val body = JSONObject(resp.body?.string() ?: "{}")
                    val tag = body.optString("tag_name", "").removePrefix("v")
                    val url = body.optString("html_url", "")
                    result = if (isNewerVersion(tag, BuildConfig.VERSION_NAME)) {
                        UpdateInfo(tag, url, true, "发现新版本 " + tag + "（当前 " + BuildConfig.VERSION_NAME + "）")
                    } else {
                        UpdateInfo(tag, url, false, "已是最新版本（" + BuildConfig.VERSION_NAME + "）")
                    }
                }
            } catch (e: Exception) {
                result = UpdateInfo(message = "检查更新失败：" + (e.message ?: e.toString()))
            }
            main.post {
                updateChecking = false
                updateInfo = result
            }
        }
    }

    fun openDownload(url: String) {
        if (url.isBlank()) return
        try {
            appContext.startActivity(
                Intent(Intent.ACTION_VIEW, Uri.parse(url)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            )
        } catch (_: Exception) {
        }
    }

    private fun isNewerVersion(latest: String, current: String): Boolean {
        val a = latest.split(Regex("[^0-9]")).filter { it.isNotEmpty() }.mapNotNull { it.toIntOrNull() }
        val b = current.split(Regex("[^0-9]")).filter { it.isNotEmpty() }.mapNotNull { it.toIntOrNull() }
        for (i in 0 until maxOf(a.size, b.size)) {
            val x = a.getOrElse(i) { 0 }
            val y = b.getOrElse(i) { 0 }
            if (x != y) return x > y
        }
        return false
    }
    /* ---------------- 局域网发现 ---------------- */

    fun scanLan() {
        if (scanning) return
        scanning = true
        lanHint = ""
        Thread {
            val found = io.linkremote.mobile.Discovery.scan(appContext, 6500)
            val list = found.map { dev ->
                val host = dev.address.removePrefix("http://").removeSuffix("/")
                Pair(dev.name, host)
            }
            main.post {
                lanDevices = list
                scanning = false
                lanHint = if (list.isEmpty()) {
                    "未发现设备：确认手机与被控端在同一 Wi-Fi，并放行 Windows 防火墙 UDP 64401。"
                } else ""
            }
        }.start()
    }

    /* ---------------- 工具 ---------------- */

    fun normalizeWsUrl(input: String): String {
        var s = input.trim()
        if (s.isEmpty()) return ""
        if (!s.startsWith("ws://") && !s.startsWith("wss://")) {
            s = if (s.startsWith("https://")) "wss://" + s.removePrefix("https://")
            else if (s.startsWith("http://")) "ws://" + s.removePrefix("http://")
            else "ws://" + s
        }
        if (!s.endsWith("/ws")) s = s.trimEnd('/') + "/ws"
        return s
    }

    fun normalizeDirectUrl(input: String): String {
        var s = input.trim()
        if (s.isEmpty()) return ""
        if (!s.startsWith("http://") && !s.startsWith("https://")) s = "http://" + s
        return s.trimEnd('/')
    }
}

enum class Screen { Home, Settings, Remote }
