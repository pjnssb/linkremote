package io.linkremote.mobile

import android.content.Context
import android.net.wifi.WifiManager
import org.json.JSONObject
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.SocketTimeoutException

/** 局域网 UDP 发现：被控端每 5 秒广播 beacon，这里被动监听 + 主动探测。 */
object Discovery {

    data class Device(val name: String, val deviceId: String, val address: String)

    const val QUERY_PORT = 64401
    const val BEACON_PORT = 64402

    fun scan(context: Context, timeoutMs: Int): List<Device> {
        val queryPort = QUERY_PORT
        val listenPort = BEACON_PORT
        val out = LinkedHashMap<String, Device>()
        var lock: WifiManager.MulticastLock? = null
        var socket: DatagramSocket? = null
        try {
            try {
                val wifi = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
                lock = wifi?.createMulticastLock("linkremote-discovery")?.apply {
                    setReferenceCounted(false)
                    acquire()
                }
            } catch (_: Exception) {
            }
            socket = null
            val sock = try {
                DatagramSocket(null as java.net.SocketAddress?).apply {
                    reuseAddress = true
                    broadcast = true
                    bind(InetSocketAddress(listenPort))
                }
            } catch (_: Exception) {
                DatagramSocket().apply {
                    reuseAddress = true
                    broadcast = true
                }
            }
            socket = sock
            sock.soTimeout = 350
            val payload = "LINKREMOTE?".toByteArray()
            val broadcast = InetAddress.getByName("255.255.255.255")
            val deadline = System.currentTimeMillis() + timeoutMs
            var lastSend = 0L
            while (System.currentTimeMillis() < deadline) {
                val now = System.currentTimeMillis()
                if (now - lastSend > 700) {
                    lastSend = now
                    repeat(3) {
                        try {
                            sock.send(DatagramPacket(payload, payload.size, broadcast, queryPort))
                        } catch (_: Exception) {
                        }
                    }
                }
                try {
                    val packet = DatagramPacket(ByteArray(2048), 2048)
                    sock.receive(packet)
                    val text = String(packet.data, 0, packet.length)
                    if (text.indexOf("\"svc\"") < 0) continue
                    val json = JSONObject(text)
                    if (json.optString("svc") != "linkremote") continue
                    val host = packet.address?.hostAddress ?: continue
                    val httpPort = json.optInt("httpPort", 64410)
                    val addr = if (host.contains(":")) {
                        "http://[" + host + "]:" + httpPort + "/"
                    } else {
                        "http://" + host + ":" + httpPort + "/"
                    }
                    val device = Device(json.optString("name", "LinkRemote"), json.optString("deviceId", ""), addr)
                    out[device.deviceId.ifEmpty { device.address }] = device
                } catch (_: SocketTimeoutException) {
                } catch (_: Exception) {
                }
            }
        } catch (_: Exception) {
        } finally {
            try { socket?.close() } catch (_: Exception) {}
            try { lock?.release() } catch (_: Exception) {}
        }
        return out.values.toList()
    }
}
