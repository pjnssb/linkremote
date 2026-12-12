package io.linkremote.mobile.net

import android.os.Handler
import android.os.Looper
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject
import java.util.concurrent.TimeUnit

/** 信令客户端：OkHttp WebSocket + JSON Envelope。所有回调切回主线程。 */
class SignalingClient(private val listener: Listener) {

    interface Listener {
        fun onOpen()
        fun onMessage(type: String, data: JSONObject)
        fun onClosed(reason: String)
        fun onFailure(message: String)
    }

    private val main = Handler(Looper.getMainLooper())
    private val client = OkHttpClient.Builder()
        .pingInterval(20, TimeUnit.SECONDS)
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .build()

    @Volatile
    private var ws: WebSocket? = null

    @Volatile
    var connected: Boolean = false
        private set

    fun connect(url: String) {
        close()
        val req = Request.Builder().url(url).build()
        ws = client.newWebSocket(req, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                connected = true
                main.post { listener.onOpen() }
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                var type = ""
                var data = JSONObject()
                try {
                    val env = JSONObject(text)
                    type = env.optString("type", "")
                    data = env.optJSONObject("data") ?: JSONObject()
                } catch (_: Exception) {
                    return
                }
                main.post { if (type.isNotEmpty()) listener.onMessage(type, data) }
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                connected = false
                main.post { listener.onFailure(t.message ?: "连接失败") }
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                connected = false
                main.post { listener.onClosed(reason) }
            }
        })
    }

    fun send(type: String, data: JSONObject) {
        val socket = ws ?: return
        if (!connected) return
        socket.send(Proto.envelope(type, data).toString())
    }

    fun close() {
        connected = false
        try {
            ws?.close(1000, "bye")
        } catch (_: Exception) {
        }
        ws = null
    }
}
