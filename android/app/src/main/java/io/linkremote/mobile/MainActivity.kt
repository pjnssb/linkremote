package io.linkremote.mobile

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import io.linkremote.mobile.ui.AppRoot
import io.linkremote.mobile.ui.LinkRemoteTheme

/**
 * LinkRemote Android 控制端。
 *
 * 采用原生 Jetpack Compose + 官方 WebRTC SDK：
 *  - 设备列表 / 连接流程 / 会话工具栏均为原生 UI（不是 WebView 壳）；
 *  - 远程画面用 SurfaceViewRenderer（H.264 硬解）；
 *  - 触控映射为鼠标，软键盘/中文输入法映射为远程键盘，滚动/右键均有手势；
 *  - 与桌面端共用同一套信令与 DataChannel 协议。
 */
class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        io.linkremote.mobile.rtc.WebRtcEngine.init(this)
        enableEdgeToEdge()
        setContent {
            var darkTheme by remember { mutableStateOf(true) }
            LinkRemoteTheme(darkTheme = darkTheme) {
                AppRoot()
            }
        }
    }

    override fun onDestroy() {
        io.linkremote.mobile.rtc.WebRtcEngine.release()
        super.onDestroy()
    }
}
