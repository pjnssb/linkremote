package io.linkremote.mobile

import org.json.JSONObject
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import java.net.SocketTimeoutException

/** 局域网 UDP 发现（与桌面端 protocol.Beacon 对齐）。 */
object Discovery {

    data class Device(val name: String, val deviceId: String, val address: String)

    fun scan(port: Int, timeoutMs: Int): List<Device> {
        val out = mutableListOf<Device>()
        try {
            DatagramSocket().use { socket ->
                socket.broadcast = true
                socket.soTimeout = 300
                val payload = "LINKREMOTE?".toByteArray()
                val broadcast = DatagramPacket(payload, payload.size, InetAddress.getByName("255.255.255.255"), port)
                socket.send(broadcast)
                val deadline = System.currentTimeMillis() + timeoutMs
                val buf = ByteArray(1500)
                while (System.currentTimeMillis() < deadline) {
                    try {
                        val packet = DatagramPacket(buf, buf.size)
                        socket.receive(packet)
                        val text = String(packet.data, 0, packet.length)
                        val json = JSONObject(text)
                        if (json.optString("svc") != "linkremote") continue
                        val host = packet.address.hostAddress ?: continue
                        val httpPort = json.optInt("httpPort", 64410)
                        val addr = if (host.contains(":")) "http://[" + host + "]:" + httpPort + "/" else "http://" + host + ":" + httpPort + "/"
                        out.add(Device(json.optString("name", "LinkRemote"), json.optString("deviceId", ""), addr))
                    } catch (_: SocketTimeoutException) {
                        // 继续等待直到 deadline
                    } catch (_: Exception) {
                    }
                }
            }
        } catch (_: Exception) {
        }
        return out.distinctBy { it.deviceId.ifEmpty { it.address } }
    }
}
