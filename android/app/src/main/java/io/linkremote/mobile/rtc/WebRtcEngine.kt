package io.linkremote.mobile.rtc

import android.content.Context
import org.webrtc.EglBase
import org.webrtc.PeerConnectionFactory

/** WebRTC 全局单例：PeerConnectionFactory 与 EglBase 必须全局唯一。 */
object WebRtcEngine {
    @Volatile
    private var initialized = false

    lateinit var factory: PeerConnectionFactory
        private set

    lateinit var egl: EglBase
        private set

    fun init(context: Context) {
        if (initialized) return
        synchronized(this) {
            if (initialized) return
            PeerConnectionFactory.initialize(
                PeerConnectionFactory.InitializationOptions.builder(context.applicationContext)
                    .setEnableInternalTracer(false)
                    .createInitializationOptions()
            )
            factory = PeerConnectionFactory.builder().createPeerConnectionFactory()
            egl = EglBase.create()
            initialized = true
        }
    }

    fun release() {
        if (!initialized) return
        try {
            factory.dispose()
        } catch (_: Exception) {
        }
        try {
            egl.release()
        } catch (_: Exception) {
        }
        initialized = false
    }
}
