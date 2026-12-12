package io.linkremote.mobile.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import io.linkremote.mobile.rtc.RemoteSession
import kotlinx.coroutines.delay
import org.webrtc.SurfaceViewRenderer
import java.util.Locale

@Composable
fun RemoteScreen(controller: AppController, onExit: () -> Unit) {
    val session = controller.session
    if (session == null) {
        Box(Modifier.fillMaxSize().background(LinkBg), contentAlignment = Alignment.Center) {
            Text("会话已结束", color = LinkText)
        }
        return
    }

    var chromeVisible by remember { mutableStateOf(true) }
    var showStats by remember { mutableStateOf(false) }
    var menu by remember { mutableStateOf("") }
    var keyboardOn by remember { mutableStateOf(false) }
    var keyText by remember { mutableStateOf(TextFieldValue("")) }
    val focusRequester = remember { FocusRequester() }
    val keyboard = LocalSoftwareKeyboardController.current
    val clipboard = LocalClipboardManager.current

    LaunchedEffect(controller.remoteClipboard) {
        if (controller.remoteClipboard.isNotEmpty()) {
            clipboard.setText(AnnotatedString(controller.remoteClipboard))
        }
    }
    LaunchedEffect(keyboardOn) {
        if (keyboardOn) {
            delay(150)
            focusRequester.requestFocus()
            keyboard?.show()
        }
    }
    LaunchedEffect(controller.remoteSnackbar) {
        if (controller.remoteSnackbar.isNotEmpty()) {
            delay(1800)
            controller.remoteSnackbar = ""
        }
    }

    Box(Modifier.fillMaxSize().background(Color.Black)) {
        AndroidView(
            modifier = Modifier
                .fillMaxSize()
                .pointerInput(session) { touchGestures(session) },
            factory = { ctx ->
                SurfaceViewRenderer(ctx).also { renderer ->
                    session.attachRenderer(renderer)
                }
            },
        )
        DisposableEffect(session) {
            onDispose { session.detachRenderer() }
        }

        if (chromeVisible) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .background(Color(0xCC0A1120))
                    .padding(horizontal = 14.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(Modifier.weight(1f)) {
                    Text(controller.remoteTitle.ifEmpty { "远程会话" }, color = LinkText, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                    Text(controller.remoteStateText, color = LinkMuted, fontSize = 11.sp)
                }
                PathBadge(controller.remotePath)
                Spacer(Modifier.width(8.dp))
                Text("${controller.remoteStats.rttMs}ms", color = LinkMuted, fontSize = 11.sp)
                Spacer(Modifier.width(8.dp))
                Text("${controller.remoteStats.fps}fps", color = LinkMuted, fontSize = 11.sp)
                Spacer(Modifier.width(8.dp))
                Text("${controller.remoteStats.bitrateKbps}Kbps", color = LinkMuted, fontSize = 11.sp)
            }
        }

        if (showStats) {
            Column(
                Modifier
                    .align(Alignment.TopEnd)
                    .padding(top = 64.dp, end = 14.dp)
                    .width(236.dp)
                    .background(Color(0xE60A1120), RoundedCornerShape(12.dp))
                    .padding(12.dp),
            ) {
                Text("连接统计", color = LinkText, fontWeight = FontWeight.SemiBold, fontSize = 13.sp)
                StatRow("路径", pathLabel(controller.remotePath))
                StatRow("RTT", "${controller.remoteStats.rttMs} ms")
                StatRow("帧率", "${controller.remoteStats.fps} fps")
                StatRow("码率", "${controller.remoteStats.bitrateKbps} Kbps")
                StatRow("丢包", String.format(Locale.US, "%.1f", controller.remoteStats.lossPct) + "%")
                StatRow("分辨率", "" + controller.remoteStats.width + "×" + controller.remoteStats.height)
                StatRow("编码器", controller.remoteStats.encoder.ifEmpty { controller.remoteEncoder.ifEmpty { "--" } })
            }
        }

        if (chromeVisible) {
            Column(
                Modifier.align(Alignment.BottomCenter).padding(bottom = 18.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                if (menu.isNotEmpty()) {
                    LinkToolbarMenu(
                        menu = menu,
                        controller = controller,
                        onSelectQuality = { q, f ->
                            session.updateQuality(q, f)
                            controller.prefs.quality = q
                            controller.prefs.fps = f
                            menu = ""
                        },
                        onSelectMonitor = { idx ->
                            session.selectMonitor(idx)
                            menu = ""
                        },
                    )
                    Spacer(Modifier.height(8.dp))
                }
                Row(
                    Modifier
                        .horizontalScroll(rememberScrollState())
                        .background(Color(0xE60A1120), RoundedCornerShape(16.dp))
                        .padding(horizontal = 8.dp, vertical = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    ToolButton("画质") { menu = "quality" }
                    ToolButton("帧率") { menu = "fps" }
                    ToolButton("屏幕") { menu = "monitor" }
                    ToolButton("键盘") { keyboardOn = !keyboardOn }
                    ToolButton("全屏") { chromeVisible = false }
                    ToolButton("统计") { showStats = !showStats }
                    ToolButton("剪贴板") {
                        clipboard.getText()?.text?.let { text ->
                            if (text.isNotEmpty()) session.sendClipboardText(text)
                        }
                        session.requestClipboard()
                        controller.remoteSnackbar = "已发送本机剪贴板，并请求远程剪贴板"
                    }
                    ToolButton("右键") { session.rightClickLast() }
                    ToolButton("断开", danger = true) { onExit() }
                }
            }
        }

        // 始终保留 1dp 隐藏输入框，避免 FocusRequester 未初始化。
        Box(Modifier.size(1.dp).align(Alignment.BottomStart)) {
            BasicTextField(
                value = keyText,
                onValueChange = { newValue ->
                    val old = keyText.text
                    val new = newValue.text
                    // 输入法合成中不发送，等候选词上屏后再发整段文本，避免把拼音发给远程。
                    if (newValue.composition == null && new.length > old.length) {
                        session.text(new.substring(old.length))
                    } else if (newValue.composition == null && new.length < old.length) {
                        repeat(old.length - new.length) {
                            session.key("Backspace", true)
                            session.key("Backspace", false)
                        }
                    }
                    keyText = newValue
                },
                modifier = Modifier.focusRequester(focusRequester).width(1.dp).height(1.dp),
                textStyle = TextStyle(color = Color.Transparent, fontSize = 1.sp),
            )
        }

        if (keyboardOn) {
            Row(
                Modifier
                    .align(Alignment.BottomCenter)
                    .padding(bottom = 88.dp)
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                SpecialKey("Esc", session, "Escape")
                SpecialKey("Tab", session, "Tab")
                SpecialKey("Enter", session, "Enter")
                SpecialKey("Ctrl", session, "ControlLeft")
                SpecialKey("Alt", session, "AltLeft")
                SpecialKey("←", session, "ArrowLeft")
                SpecialKey("→", session, "ArrowRight")
                SpecialKey("↑", session, "ArrowUp")
                SpecialKey("↓", session, "ArrowDown")
                SpecialKey("Win", session, "MetaLeft")
            }
        }

        if (controller.remoteSnackbar.isNotEmpty()) {
            Box(
                Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 74.dp)
                    .background(Color(0xEE101A2D), RoundedCornerShape(10.dp))
                    .padding(horizontal = 14.dp, vertical = 8.dp),
            ) { Text(controller.remoteSnackbar, color = LinkText, fontSize = 12.sp) }
        }
    }
}

@Composable
private fun ToolButton(text: String, danger: Boolean = false, onClick: () -> Unit) {
    Text(
        text,
        color = if (danger) Color(0xFFFCA5A5) else LinkText,
        fontSize = 12.sp,
        modifier = Modifier
            .background(if (danger) Color(0x33EF4444) else Color(0x14FFFFFF), RoundedCornerShape(9.dp))
            .clickable { onClick() }
            .padding(horizontal = 9.dp, vertical = 8.dp),
    )
}

@Composable
private fun PathBadge(path: String) {
    val label: String
    val color: Color
    when (path) {
        "relay" -> { label = "中继"; color = Color(0xFFFCD34D) }
        "direct" -> { label = "直连"; color = Color(0xFF86EFAC) }
        "p2p" -> { label = "P2P"; color = Color(0xFFA9C1E8) }
        else -> { label = "连接中"; color = LinkMuted }
    }
    Text(
        label,
        color = color,
        fontSize = 11.sp,
        modifier = Modifier
            .background(Color(0x1AFFFFFF), RoundedCornerShape(999.dp))
            .padding(horizontal = 8.dp, vertical = 3.dp),
    )
}

private fun pathLabel(path: String): String = when (path) {
    "relay" -> "中继转发"
    "direct" -> "局域网 / IPv6 直连"
    "p2p" -> "P2P 打洞"
    else -> "连接中"
}

@Composable
private fun StatRow(key: String, value: String) {
    Row(
        Modifier.fillMaxWidth().padding(vertical = 3.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(key, color = LinkMuted, fontSize = 11.sp, modifier = Modifier.weight(1f))
        Text(value, color = LinkText, fontSize = 11.sp)
    }
}

@Composable
private fun SpecialKey(label: String, session: RemoteSession, code: String) {
    Text(
        label,
        color = LinkText,
        fontSize = 12.sp,
        modifier = Modifier
            .background(Color(0x1AFFFFFF), RoundedCornerShape(8.dp))
            .clickable {
                session.key(code, true)
                session.key(code, false)
            }
            .padding(horizontal = 10.dp, vertical = 8.dp),
    )
}

@Composable
private fun LinkToolbarMenu(
    menu: String,
    controller: AppController,
    onSelectQuality: (String, Int) -> Unit,
    onSelectMonitor: (Int) -> Unit,
) {
    val items: List<Pair<String, () -> Unit>> = when (menu) {
        "quality" -> listOf(
            "流畅" to "smooth", "均衡" to "balanced", "高清" to "hd",
            "超清" to "ultra", "原画" to "original", "游戏高刷" to "game",
        ).map { (label, id) -> label to { onSelectQuality(id, controller.prefs.fps) } }
        "fps" -> listOf(30, 60, 90, 120, 144).map { f ->
            ("" + f + " FPS") to { onSelectQuality(controller.prefs.quality, f) }
        }
        else -> controller.remoteMonitors.map { m ->
            (m.name + " " + m.w + "×" + m.h) to { onSelectMonitor(m.index) }
        }
    }
    Column(
        Modifier
            .background(Color(0xF2101A2D), RoundedCornerShape(14.dp))
            .padding(6.dp),
    ) {
        items.forEach { (label, action) ->
            Text(
                label,
                color = LinkText,
                fontSize = 12.sp,
                modifier = Modifier
                    .fillMaxWidth()
                    .clickable { action() }
                    .background(Color(0x0AFFFFFF), RoundedCornerShape(8.dp))
                    .padding(horizontal = 14.dp, vertical = 10.dp),
            )
        }
    }
}

/** 触摸手势：单指移动=鼠标，拖动=按住左键，单击=左键点击，双指=滚轮，双指轻点=右键。 */
private suspend fun androidx.compose.ui.input.pointer.PointerInputScope.touchGestures(session: RemoteSession) {
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false)
        val sizeW = size.width.toFloat()
        val sizeH = size.height.toFloat()
        fun moveTo(p: Offset) {
            val x = (p.x / sizeW).coerceIn(0f, 1f)
            val y = (p.y / sizeH).coerceIn(0f, 1f)
            session.mouseMove(x, y)
        }
        moveTo(down.position)
        var last = down.position
        var leftDown = false
        var twoFinger = false
        var lastTwoAt = 0L
        val tapStart = System.currentTimeMillis()
        while (true) {
            val event = awaitPointerEvent()
            val pressedCount = event.changes.count { it.pressed }
            val change = event.changes.firstOrNull { it.id == down.id }
            if (pressedCount >= 2) {
                twoFinger = true
                lastTwoAt = System.currentTimeMillis()
                if (change != null && change.pressed) {
                    val delta = change.position - last
                    session.wheel(0f, delta.y * 3f)
                    last = change.position
                }
            } else if (change != null && change.pressed) {
                if (!twoFinger) {
                    val delta = change.position - last
                    if (!leftDown && delta.getDistance() > 4f) {
                        leftDown = true
                        session.mouseButton(0, true)
                    }
                    moveTo(change.position)
                }
                last = change.position
            }
            if (event.changes.all { it.pressed.not() }) break
        }
        if (twoFinger) {
            if (System.currentTimeMillis() - lastTwoAt < 150) {
                session.mouseButton(2, true)
                session.mouseButton(2, false)
            }
        } else if (leftDown) {
            session.mouseButton(0, false)
        } else if (System.currentTimeMillis() - tapStart < 500) {
            session.mouseButton(0, true)
            session.mouseButton(0, false)
        }
    }
}
