package io.linkremote.mobile.rtc

import android.os.Handler
import android.os.Looper
import android.util.Log
import io.linkremote.mobile.net.IceCfg
import io.linkremote.mobile.net.MonitorInfo
import io.linkremote.mobile.net.Proto
import io.linkremote.mobile.net.SessionInfo
import io.linkremote.mobile.net.SignalingClient
import org.json.JSONArray
import org.json.JSONObject
import org.webrtc.DataChannel
import org.webrtc.IceCandidate
import org.webrtc.MediaConstraints
import org.webrtc.MediaStreamTrack
import org.webrtc.PeerConnection
import org.webrtc.RTCStats
import org.webrtc.RTCStatsReport
import org.webrtc.SdpObserver
import org.webrtc.SessionDescription
import org.webrtc.SurfaceViewRenderer
import org.webrtc.VideoFrame
import org.webrtc.VideoSink
import org.webrtc.VideoTrack
import java.nio.ByteBuffer
import java.util.concurrent.atomic.AtomicBoolean

/** 控制端 WebRTC 会话：answerer + DataChannel 输入/剪贴板/统计。 */
class RemoteSession(
    private val info: SessionInfo,
    private val signaling: SignalingClient,
    private val callback: Callback,
) {
    interface Callback {
        fun onState(text: String)
        fun onConnected()
        fun onClosed(reason: String)
        fun onHostHello(name: String, monitors: List<MonitorInfo>, encoder: String, caps: JSONObject?)
        fun onClipboard(text: String)
        fun onStats(stats: RemoteStats)
        fun onPath(path: String)
    }

    data class RemoteStats(
        val rttMs: Int = 0,
        val fps: Int = 0,
        val bitrateKbps: Int = 0,
        val lossPct: Float = 0f,
        val width: Int = 0,
        val height: Int = 0,
        val path: String = "p2p",
        val encoder: String = "",
    )

    private val main = Handler(Looper.getMainLooper())
    private val pcLock = Any()
    private var pc: PeerConnection? = null
    private var ctrl: DataChannel? = null
    private var input: DataChannel? = null
    private var file: DataChannel? = null

    private var renderer: SurfaceViewRenderer? = null
    private var videoSink: VideoSink? = null
    private var videoTrack: VideoTrack? = null

    @Volatile
    private var remoteSet = false
    private val pendingCandidates = ArrayList<IceCandidate>()
    private val pendingSignals = ArrayList<JSONObject>()

    private val closed = AtomicBoolean(false)
    private var statsHandler: Handler? = null
    private var peerThread: Handler? = null
    private var stats: RemoteStats = RemoteStats()
    private var lastBytes: Long = 0
    private var lastStatsAt: Long = 0
    private var appRttMs: Int = 0
    private var lastProbeAt: Long = 0
    private var currentPath: String = "p2p"
    private var encoderName: String = ""
    private var monitors: List<MonitorInfo> = emptyList()
    private var selectedMonitor: Int = 0
    private var audioEnabled: Boolean = false
    private var videoWidth: Int = 0
    private var videoHeight: Int = 0

    private val settings: JSONObject = JSONObject().apply {
        put("profile", "balanced")
        put("fps", 60)
        put("bitrateKbps", 3500)
        put("scalePercent", 100)
        put("monitorIndex", 0)
        put("preferHardware", true)
        put("audio", false)
        put("cursor", true)
        put("adaptive", true)
    }

    /* ---------------- 生命周期 ---------------- */

    fun start() {
        callback.onState("正在建立 WebRTC 会话…")
        val iceServers = info.iceServers.map { it.toPeerIceServer() }
        val cfg = PeerConnection.RTCConfiguration(iceServers).apply {
            sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
            bundlePolicy = PeerConnection.BundlePolicy.MAXBUNDLE
            iceTransportsType = PeerConnection.IceTransportsType.ALL
            continualGatheringPolicy = PeerConnection.ContinualGatheringPolicy.GATHER_CONTINUALLY
            enableCpuOveruseDetection = true
        }
        val peer = WebRtcEngine.factory.createPeerConnection(cfg, observer)
        if (peer == null) {
            callback.onClosed("创建 PeerConnection 失败")
            return
        }
        pc = peer
        statsHandler = Handler(Looper.getMainLooper())
        scheduleStats()
        scheduleLatencyProbe()
    }

    fun attachRenderer(view: SurfaceViewRenderer) {
        renderer = view
        try {
            view.init(WebRtcEngine.egl.eglBaseContext, null)
            view.setMirror(false)
            view.setEnableHardwareScaler(true)
        } catch (e: Exception) {
            Log.w("LinkRemote", "renderer init failed", e)
        }
        videoTrack?.let { track -> track.addSink(view) }
    }

    fun detachRenderer() {
        try {
            videoTrack?.removeSink(renderer)
        } catch (_: Exception) {
        }
        try {
            renderer?.release()
        } catch (_: Exception) {
        }
        renderer = null
    }

    fun close(reason: String) {
        if (!closed.compareAndSet(false, true)) return
        stopTimers()
        try {
            input?.close()
            ctrl?.close()
            file?.close()
        } catch (_: Exception) {
        }
        try {
            pc?.close()
        } catch (_: Exception) {
        }
        pc = null
        detachRenderer()
        callback.onClosed(reason)
    }

    /* ---------------- 信令 ---------------- */

    fun handleSignal(msg: JSONObject) {
        val kind = msg.optString("kind", "")
        when (kind) {
            "offer" -> handleOffer(msg.optString("sdp", ""))
            "candidate" -> {
                val c = msg.optJSONObject("candidate") ?: return
                addRemoteCandidate(c)
            }
            "bye" -> close("被控端已断开")
            "restart" -> restartPeer()
        }
    }

    /** 被控端从 H.265 回退 H.264 时重建 PeerConnection。 */
    /** H.265 协商失败时请求被控端回退 H.264，并重建本地 PeerConnection。 */
    private fun requestCodecFallback(reason: String) {
        if (codecFellBack) {
            callback.onClosed(reason)
            return
        }
        codecFellBack = true
        callback.onState("H.265 协商失败，正在回退 H.264…")
        signaling.send("signal", Proto.signal(info.sessionId, "restart"))
        restartPeer()
    }

    private fun restartPeer() {
        try {
            ctrl?.close()
            input?.close()
            file?.close()
            pc?.close()
        } catch (_: Exception) {
        }
        ctrl = null
        input = null
        file = null
        pc = null
        remoteSet = false
        pendingCandidates.clear()
        pendingSignals.clear()
        connectedDone = false
        stopTimers()
        callback.onState("编码回退，重新协商…")
        start()
    }

    private fun handleOffer(sdp: String) {
        if (sdp.isEmpty()) return
        val peer = pc ?: return
        peer.setRemoteDescription(object : SdpObserver {
            override fun onCreateSuccess(p0: SessionDescription?) {}
            override fun onSetSuccess() {
                remoteSet = true
                flushPendingCandidates()
                createAnswer()
            }
            override fun onCreateFailure(p0: String?) { requestCodecFallback("SDP 失败: " + p0) }
            override fun onSetFailure(p0: String?) { requestCodecFallback("SDP 失败: " + p0) }
        }, SessionDescription(SessionDescription.Type.OFFER, sdp))
    }

    private fun createAnswer() {
        val peer = pc ?: return
        peer.createAnswer(object : SdpObserver {
            override fun onCreateSuccess(sdp: SessionDescription?) {
                val desc = sdp ?: return
                peer.setLocalDescription(object : SdpObserver {
                    override fun onCreateSuccess(p0: SessionDescription?) {}
                    override fun onSetSuccess() {
                        signaling.send("signal", Proto.signal(info.sessionId, "answer", desc.description))
                        flushPendingSignals()
                        callback.onState("等待被控端媒体…")
                    }
                    override fun onCreateFailure(p0: String?) {}
                    override fun onSetFailure(p0: String?) {}
                }, desc)
            }
            override fun onSetSuccess() {}
            override fun onCreateFailure(p0: String?) { callback.onClosed("创建 Answer 失败: " + p0) }
            override fun onSetFailure(p0: String?) {}
        }, MediaConstraints())
    }

    private fun flushPendingCandidates() {
        val peer = pc ?: return
        synchronized(pendingCandidates) {
            for (c in pendingCandidates) peer.addIceCandidate(c)
            pendingCandidates.clear()
        }
    }

    private fun flushPendingSignals() {
        val list = ArrayList(pendingSignals)
        pendingSignals.clear()
        for (m in list) handleSignal(m)
    }

    private fun addRemoteCandidate(o: JSONObject) {
        val peer = pc ?: return
        val sdp = o.optString("candidate", "")
        if (sdp.isEmpty()) return
        val cand = IceCandidate(
            o.optString("sdpMid", ""),
            o.optInt("sdpMLineIndex", 0),
            sdp,
        )
        if (remoteSet) {
            peer.addIceCandidate(cand)
        } else {
            synchronized(pendingCandidates) { pendingCandidates.add(cand) }
        }
    }

    private fun sendLocalCandidate(candidate: IceCandidate) {
        val c = JSONObject().apply {
            put("candidate", candidate.sdp)
            put("sdpMid", candidate.sdpMid ?: "")
            put("sdpMLineIndex", candidate.sdpMLineIndex)
        }
        signaling.send("signal", Proto.signal(info.sessionId, "candidate", candidate = c))
    }

    /* ---------------- PeerConnection 回调 ---------------- */

    private val observer = object : PeerConnection.Observer {
        override fun onSignalingChange(newState: PeerConnection.SignalingState?) {}
        override fun onIceConnectionChange(newState: PeerConnection.IceConnectionState?) {
            main.post {
                when (newState) {
                    PeerConnection.IceConnectionState.CONNECTED,
                    PeerConnection.IceConnectionState.COMPLETED -> onTransportReady()
                    PeerConnection.IceConnectionState.FAILED -> callback.onState("连接失败（可能需要在服务器配置 TURN）")
                    PeerConnection.IceConnectionState.DISCONNECTED -> callback.onState("连接中断，正在恢复…")
                    else -> {}
                }
            }
        }

        override fun onIceConnectionReceivingChange(receiving: Boolean) {}
        override fun onIceGatheringChange(newState: PeerConnection.IceGatheringState?) {}

        override fun onIceCandidate(candidate: IceCandidate?) {
            main.post { candidate?.let { sendLocalCandidate(it) } }
        }

        override fun onIceCandidatesRemoved(candidates: Array<out IceCandidate>?) {}

        override fun onAddStream(stream: org.webrtc.MediaStream?) {}

        override fun onRemoveStream(stream: org.webrtc.MediaStream?) {}

        override fun onDataChannel(channel: DataChannel) {
            main.post { bindDataChannel(channel) }
        }

        override fun onRenegotiationNeeded() {
            main.post { requestKeyFrame() }
        }

        override fun onAddTrack(receiver: org.webrtc.RtpReceiver?, mediaStreams: Array<org.webrtc.MediaStream>?) {}

        override fun onTrack(track: MediaStreamTrack?) {
            main.post { attachTrack(track) }
        }


        override fun onConnectionChange(newState: PeerConnection.PeerConnectionState?) {
            main.post {
                when (newState) {
                    PeerConnection.PeerConnectionState.CONNECTED -> onTransportReady()
                    PeerConnection.PeerConnectionState.FAILED -> callback.onState("WebRTC 连接失败")
                    else -> {}
                }
            }
        }

    }

    private fun attachTrack(track: MediaStreamTrack?) {
        if (track is VideoTrack) {
            val oldTrack = videoTrack
            if (oldTrack != null && oldTrack !== track) {
                try {
                    renderer?.let { oldTrack.removeSink(it) }
                    videoSink?.let { oldTrack.removeSink(it) }
                } catch (_: Exception) {
                }
            }
            if (videoSink == null) {
                videoSink = VideoSink { frame: VideoFrame ->
                    videoWidth = frame.buffer.width
                    videoHeight = frame.buffer.height
                }
            }
            videoTrack = track
            track.addSink(videoSink)
            renderer?.let { track.addSink(it) }
        } else if (track is org.webrtc.AudioTrack) {
            track.setEnabled(true)
        }
    }

    private fun onTransportReady() {
        if (connectedDone) return
        connectedDone = true
        callback.onConnected()
        callback.onState("已连接")
        sendCtrl("hello", JSONObject())
        sendCtrl("settings", settings)
        sendCtrl("clipboard.req", JSONObject())
        requestKeyFrame()
        refreshStatsOnce()
    }

    private var connectedDone = false
    private var codecFellBack = false

    /* ---------------- DataChannel ---------------- */

    private fun bindDataChannel(channel: DataChannel) {
        when (channel.label()) {
            "ctrl" -> {
                ctrl = channel
                channel.registerObserver(object : DataChannel.Observer {
                    override fun onBufferedAmountChange(previousAmount: Long) {}
                    override fun onStateChange() {
                        main.post { if (channel.state() == DataChannel.State.OPEN) { sendCtrl("hello", JSONObject()); sendCtrl("settings", settings) } }
                    }
                    override fun onMessage(buffer: DataChannel.Buffer) {
                        if (buffer.binary) return
                        val bytes = ByteArray(buffer.data.remaining())
                        buffer.data.get(bytes)
                        val text = String(bytes, Charsets.UTF_8)
                        main.post { onCtrlMessage(text) }
                    }
                })
            }
            "input" -> {
                input = channel
            }
            "file" -> {
                file = channel
            }
        }
    }

    private fun onCtrlMessage(raw: String) {
        val msg = try { JSONObject(raw) } catch (_: Exception) { return }
        val type = msg.optString("t", "")
        val d = msg.optJSONObject("d") ?: JSONObject()
        when (type) {
            "hello" -> {
                encoderName = d.optString("encoder", "")
                monitors = Proto.parseMonitors(d)
                if (monitors.isEmpty() && info.monitors.isNotEmpty()) monitors = info.monitors
                callback.onHostHello(d.optString("name", info.hostName), monitors, encoderName, d.optJSONObject("caps"))
                sendCtrl("settings", settings)
                callback.onState("已连接" + if (encoderName.isNotEmpty()) " · " + encoderName else "")
            }
            "stats" -> {
                currentPath = d.optString("path", currentPath)
                if (d.optString("encoder", "").isNotEmpty()) encoderName = d.optString("encoder", "")
                val kbps = d.optDouble("bitrateKbps", 0.0)
                val fps = d.optDouble("fps", 0.0)
                val w = d.optInt("width", videoWidth)
                val h = d.optInt("height", videoHeight)
                stats = stats.copy(bitrateKbps = kbps.toInt(), fps = fps.toInt(), width = w, height = h, path = currentPath, encoder = encoderName)
                callback.onStats(stats)
                callback.onPath(currentPath)
            }
            "settings.ack" -> {
                if (d.has("encoder")) encoderName = d.optString("encoder", encoderName)
                if (d.has("width")) videoWidth = d.optInt("width", videoWidth)
                if (d.has("height")) videoHeight = d.optInt("height", videoHeight)
            }
            "clipboard" -> callback.onClipboard(d.optString("text", ""))
            "notify" -> callback.onState(d.optString("message", ""))
            "monitors" -> {
                val arr = d.optJSONArray("monitors")
                if (arr != null) {
                    val out = ArrayList<MonitorInfo>()
                    for (i in 0 until arr.length()) {
                        val o = arr.optJSONObject(i) ?: continue
                        out.add(MonitorInfo(o.optInt("index", i), o.optString("name", "显示器 " + (i + 1)), o.optInt("x", 0), o.optInt("y", 0), o.optInt("w", 1920), o.optInt("h", 1080)))
                    }
                    if (out.isNotEmpty()) monitors = out
                }
            }
            "latency.pong" -> {
                val ts = d.optLong("ts", 0)
                if (ts > 0) appRttMs = (System.currentTimeMillis() - ts).toInt()
            }
            "ping" -> sendCtrl("pong", JSONObject())
        }
    }

    private fun sendCtrl(type: String, data: JSONObject) {
        val dc = ctrl ?: return
        if (dc.state() != DataChannel.State.OPEN) return
        val obj = JSONObject().apply { put("t", type); put("d", data) }
        val bytes = obj.toString().toByteArray(Charsets.UTF_8)
        dc.send(DataChannel.Buffer(ByteBuffer.wrap(bytes), false))
    }

    private fun sendInput(type: String, data: JSONObject) {
        val dc = input ?: return
        if (dc.state() != DataChannel.State.OPEN) return
        val obj = JSONObject().apply { put("t", type); put("d", data) }
        val bytes = obj.toString().toByteArray(Charsets.UTF_8)
        dc.send(DataChannel.Buffer(ByteBuffer.wrap(bytes), false))
    }

    /* ---------------- 输入 / 设置 / 剪贴板 ---------------- */

    private var lastX: Float = 0.5f
    private var lastY: Float = 0.5f

    fun mouseMove(x: Float, y: Float) {
        lastX = x
        lastY = y
        sendInput("m", JSONObject().apply { put("x", x.toDouble()); put("y", y.toDouble()) })
    }

    /** 在上次位置点击右键（工具栏用）。 */
    fun rightClickLast() {
        mouseMove(lastX, lastY)
        mouseButton(2, true)
        mouseButton(2, false)
    }

    fun mouseButton(button: Int, down: Boolean) {
        sendCtrl("b", JSONObject().apply { put("b", button); put("d", down) })
    }

    fun wheel(dx: Float, dy: Float) {
        sendCtrl("w", JSONObject().apply { put("x2", dx.toDouble()); put("y2", dy.toDouble()) })
    }

    fun key(code: String, down: Boolean) {
        sendCtrl("k", JSONObject().apply { put("c", code); put("d", down) })
    }

    fun text(value: String) {
        if (value.isEmpty()) return
        sendCtrl("t", JSONObject().apply { put("v", value) })
    }

    fun updateQuality(profile: String, fps: Int) {
        settings.put("profile", profile)
        settings.put("fps", fps)
        sendCtrl("settings", settings)
        callback.onState("画质：" + profile + " / " + fps + "fps")
    }

    fun setAudio(enabled: Boolean) {
        audioEnabled = enabled
        settings.put("audio", enabled)
        sendCtrl("settings", settings)
    }

    fun setAdaptive(enabled: Boolean) {
        settings.put("adaptive", enabled)
        sendCtrl("settings", settings)
    }

    fun selectMonitor(index: Int) {
        selectedMonitor = index
        settings.put("monitorIndex", index)
        sendCtrl("monitor.select", JSONObject().apply { put("index", index) })
        sendCtrl("settings", settings)
    }

    fun requestKeyFrame() {
        sendCtrl("keyframe", JSONObject())
    }

    fun requestClipboard() {
        sendCtrl("clipboard.req", JSONObject())
    }

    fun sendClipboardText(text: String) {
        sendCtrl("clipboard", JSONObject().apply { put("text", text) })
    }

    fun cameras(): List<MonitorInfo> = monitors

    /* ---------------- 统计 ---------------- */

    private fun scheduleStats() {
        val handler = statsHandler ?: return
        handler.postDelayed(object : Runnable {
            override fun run() {
                if (closed.get()) return
                collectStats()
                handler.postDelayed(this, 1000)
            }
        }, 1000)
    }

    private fun scheduleLatencyProbe() {
        val handler = statsHandler ?: return
        handler.postDelayed(object : Runnable {
            override fun run() {
                if (closed.get()) return
                lastProbeAt = System.currentTimeMillis()
                sendCtrl("latency.probe", JSONObject().apply { put("ts", lastProbeAt) })
                handler.postDelayed(this, 2000)
            }
        }, 2000)
    }

    private fun stopTimers() {
        statsHandler?.removeCallbacksAndMessages(null)
        statsHandler = null
    }

    private fun collectStats() {
        val peer = pc ?: return
        peer.getStats { report: RTCStatsReport ->
            main.post { applyStats(report) }
        }
    }

    private fun refreshStatsOnce() = collectStats()

    private fun applyStats(report: RTCStatsReport) {
        var rtt = 0.0
        var jitter = 0.0
        var lossPct = 0.0
        var fps = 0.0
        var bytes = 0L
        var w = videoWidth
        var h = videoHeight
        try {
            for (s in report.statsMap.values) {
                when (s.type) {
                    "candidate-pair" -> {
                        val m = s.members ?: continue
                        val v = m["currentRoundTripTime"]
                        if (v is Number) rtt = v.toDouble() * 1000
                    }
                    "inbound-rtp" -> {
                        val m = s.members ?: continue
                        val kind = m["kind"] ?: m["mediaType"]
                        if (kind != null && kind.toString() != "video") continue
                        val j = m["jitter"]
                        if (j is Number) jitter = j.toDouble()
                        val f = m["framesPerSecond"]
                        if (f is Number) fps = f.toDouble()
                        val lost = (m["packetsLost"] as? Number)?.toDouble() ?: 0.0
                        val recv = (m["packetsReceived"] as? Number)?.toDouble() ?: 0.0
                        if (lost + recv > 0) lossPct = lost / (lost + recv) * 100.0
                        val b = m["bytesReceived"]
                        if (b is Number) bytes = b.toLong()
                        val fw = (m["frameWidth"] as? Number)?.toInt()
                        val fh = (m["frameHeight"] as? Number)?.toInt()
                        if (fw != null && fw > 0) w = fw
                        if (fh != null && fh > 0) h = fh
                    }
                }
            }
        } catch (_: Exception) {
        }
        val now = System.currentTimeMillis()
        var kbps = 0.0
        if (lastStatsAt > 0 && bytes >= lastBytes) {
            kbps = (bytes - lastBytes) * 8.0 / ((now - lastStatsAt) / 1000.0) / 1000.0
        }
        lastBytes = bytes
        lastStatsAt = now
        val effectiveRtt = if (appRttMs > 0) appRttMs else rtt.toInt()
        stats = stats.copy(
            rttMs = effectiveRtt,
            fps = fps.toInt(),
            bitrateKbps = kbps.toInt(),
            lossPct = lossPct.toFloat(),
            width = w,
            height = h,
            path = currentPath,
            encoder = encoderName,
        )
        callback.onStats(stats)
        val feedback = JSONObject().apply {
            put("rttMs", rtt)
            put("jitterMs", jitter * 1000)
            put("lossPct", lossPct)
            put("fps", fps)
            put("recvKbps", kbps)
            put("droppedFrames", 0)
            put("width", w)
            put("height", h)
            put("path", currentPath)
        }
        sendCtrl("client.stats", feedback)
    }

    private fun IceCfg.toPeerIceServer(): PeerConnection.IceServer {
        val builder = PeerConnection.IceServer.builder(urls)
        if (username.isNotEmpty()) builder.setUsername(username)
        if (credential.isNotEmpty()) builder.setPassword(credential)
        return builder.createIceServer()
    }
}
