package io.linkremote.mobile.data

import android.content.Context
import android.content.SharedPreferences

/** 设置与最近连接（SharedPreferences 封装）。 */
class Prefs(context: Context) {
    private val sp: SharedPreferences = context.getSharedPreferences("linkremote", Context.MODE_PRIVATE)

    var serverUrl: String
        get() = sp.getString("serverUrl", "") ?: ""
        set(v) = sp.edit().putString("serverUrl", v).apply()

    var accessKey: String
        get() = sp.getString("accessKey", "") ?: ""
        set(v) = sp.edit().putString("accessKey", v).apply()

    var directUrl: String
        get() = sp.getString("directUrl", "") ?: ""
        set(v) = sp.edit().putString("directUrl", v).apply()

    var quality: String
        get() = sp.getString("quality", "balanced") ?: "balanced"
        set(v) = sp.edit().putString("quality", v).apply()

    var fps: Int
        get() = sp.getInt("fps", 60)
        set(v) = sp.edit().putInt("fps", v).apply()

    var stunList: String
        get() = sp.getString("stunList", "") ?: ""
        set(v) = sp.edit().putString("stunList", v).apply()

    // h264（默认，兼容最好）/ h265（实验：设备与 WebRTC 内核支持 H.265 解码时）
    var codecPref: String
        get() = sp.getString("codecPref", "h264") ?: "h264"
        set(v) = sp.edit().putString("codecPref", v).apply()

    var lastDeviceId: String
        get() = sp.getString("lastDeviceId", "") ?: ""
        set(v) = sp.edit().putString("lastDeviceId", v).apply()

    fun saveRecent(name: String, deviceId: String) {
        val old = sp.getString("recent", "") ?: ""
        val fresh = (deviceId + "\u0001" + name).replace("\u0002", " ")
        if (old.isNotEmpty() && old.split("\u0002").firstOrNull() == fresh) return
        val list = old.split("\u0002").filter { it.isNotEmpty() }.take(9).toMutableList()
        list.add(0, fresh)
        sp.edit().putString("recent", list.joinToString("\u0002")).apply()
    }

    fun recent(): List<Pair<String, String>> {
        val old = sp.getString("recent", "") ?: ""
        return old.split("\u0002").filter { it.contains("\u0001") }.map {
            val parts = it.split("\u0001")
            Pair(parts.getOrElse(0) { "" }, parts.getOrElse(1) { "远程设备" })
        }
    }
}
