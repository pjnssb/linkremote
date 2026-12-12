package io.linkremote.mobile.net

import org.json.JSONArray
import org.json.JSONObject

/** 与 Go 端 internal/protocol 对齐的最小协议模型。 */
object Proto {
    const val VERSION = 1

    const val ROLE_CONTROLLER = "controller"
    const val ROLE_HOST = "host"

    fun envelope(type: String, data: JSONObject?): JSONObject =
        JSONObject().apply {
            put("v", VERSION)
            put("type", type)
            if (data != null) put("data", data)
            put("ts", System.currentTimeMillis())
        }

    fun hello(accessKey: String, clientName: String): JSONObject =
        JSONObject().apply {
            put("role", ROLE_CONTROLLER)
            put("version", VERSION)
            put("accessKey", accessKey)
            put("platform", "android")
            put("clientName", clientName)
            put("clientVersion", "1.0.0")
        }

    fun join(deviceId: String, password: String, requestId: String, clientName: String, codecs: List<String>): JSONObject =
        JSONObject().apply {
            put("deviceId", deviceId)
            put("password", password)
            put("requestId", requestId)
            put("clientName", clientName)
            put("platform", "android")
            put("mode", "control")
            put("codecs", codecsArray(codecs))
        }

    fun directAuth(password: String, clientName: String, requestId: String, codecs: List<String>): JSONObject =
        JSONObject().apply {
            put("password", password)
            put("clientName", clientName)
            put("platform", "android")
            put("requestId", requestId)
            put("mode", "control")
            put("codecs", codecsArray(codecs))
        }

    private fun codecsArray(codecs: List<String>): JSONArray {
        val arr = JSONArray()
        codecs.forEach { arr.put(it) }
        return arr
    }

    fun signal(sessionId: String, kind: String, sdp: String? = null, candidate: JSONObject? = null): JSONObject =
        JSONObject().apply {
            put("sessionId", sessionId)
            put("kind", kind)
            if (sdp != null) put("sdp", sdp)
            if (candidate != null) put("candidate", candidate)
        }

    fun hangup(sessionId: String, reason: String): JSONObject =
        JSONObject().apply {
            put("sessionId", sessionId)
            put("reason", reason)
        }

    fun parseIceServers(root: JSONObject?): List<IceCfg> {
        if (root == null) return emptyList()
        val arr = root.optJSONArray("iceServers") ?: return emptyList()
        val out = ArrayList<IceCfg>()
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            val urls = ArrayList<String>()
            when (val u = o.opt("urls")) {
                is JSONArray -> for (j in 0 until u.length()) urls.add(u.optString(j))
                is String -> urls.add(u)
            }
            out.add(
                IceCfg(
                    urls = urls,
                    username = o.optString("username", ""),
                    credential = o.optString("credential", ""),
                )
            )
        }
        return out
    }

    fun parseMonitors(root: JSONObject?): List<MonitorInfo> {
        val arr = root?.optJSONArray("monitors") ?: return emptyList()
        val out = ArrayList<MonitorInfo>()
        for (i in 0 until arr.length()) {
            val o = arr.optJSONObject(i) ?: continue
            out.add(
                MonitorInfo(
                    index = o.optInt("index", i),
                    name = o.optString("name", "显示器 " + (i + 1)),
                    x = o.optInt("x", 0),
                    y = o.optInt("y", 0),
                    w = o.optInt("w", 1920),
                    h = o.optInt("h", 1080),
                )
            )
        }
        return out
    }
}

data class IceCfg(val urls: List<String>, val username: String, val credential: String)

data class MonitorInfo(val index: Int, val name: String, val x: Int, val y: Int, val w: Int, val h: Int)

data class DeviceItem(
    val deviceId: String,
    val name: String,
    val os: String,
    val online: Boolean,
    val monitors: Int,
    val hardware: Boolean,
)

data class SessionInfo(
    val sessionId: String,
    val hostName: String,
    val hostDeviceId: String,
    val iceServers: List<IceCfg>,
    val monitors: List<MonitorInfo>,
)

/** 一次连接的入参（服务器模式 / 直连共用）。 */
data class ConnectTarget(
    val direct: Boolean,
    val wsUrl: String,
    val serverUrl: String,
    val accessKey: String,
    val deviceId: String,
    val password: String,
)
