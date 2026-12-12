package io.linkremote.mobile.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.linkremote.mobile.BuildConfig

@Composable
fun SettingsScreen(controller: AppController, onBack: () -> Unit) {
    val prefs = controller.prefs
    var serverUrl by remember { mutableStateOf(prefs.serverUrl) }
    var accessKey by remember { mutableStateOf(prefs.accessKey) }
    var directUrl by remember { mutableStateOf(prefs.directUrl) }
    var stunList by remember { mutableStateOf(prefs.stunList) }
    var quality by remember { mutableStateOf(prefs.quality) }
    var fps by remember { mutableStateOf(prefs.fps) }
    var codecPref by remember { mutableStateOf(prefs.codecPref) }
    var savedTip by remember { mutableStateOf("") }

    Column(
        Modifier
            .fillMaxSize()
            .background(LinkBg)
            .verticalScroll(rememberScrollState())
            .padding(16.dp),
    ) {
        Spacer(Modifier.height(24.dp))
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("‹ 返回", color = LinkAccent, modifier = Modifier.clickable { onBack() })
            Spacer(Modifier.width(12.dp))
            Text("设置", color = LinkText, fontSize = 22.sp, fontWeight = FontWeight.Bold)
        }
        Spacer(Modifier.height(16.dp))

        LinkCard(Modifier.fillMaxWidth()) {
            Column {
                Text("服务器", color = LinkText, fontWeight = FontWeight.SemiBold)
                Spacer(Modifier.height(10.dp))
                LinkTextField(serverUrl, { serverUrl = it }, "信令服务器", "ws://服务器IP:8080/ws")
                Spacer(Modifier.height(10.dp))
                LinkTextField(accessKey, { accessKey = it }, "访问密钥", "服务器未设置则留空", password = true)
                Spacer(Modifier.height(10.dp))
                LinkTextField(directUrl, { directUrl = it }, "直连地址（可选）", "http://192.168.1.8:64410/")
                Spacer(Modifier.height(6.dp))
                Text("留空服务器地址时只能使用直连。", color = LinkMuted2, fontSize = 11.sp)
            }
        }

        Spacer(Modifier.height(12.dp))
        LinkCard(Modifier.fillMaxWidth()) {
            Column {
                Text("画质偏好", color = LinkText, fontWeight = FontWeight.SemiBold)
                Spacer(Modifier.height(10.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf(
                        "smooth" to "流畅", "balanced" to "均衡", "hd" to "高清",
                        "ultra" to "超清", "original" to "原画", "game" to "游戏高刷",
                    ).forEach { (id, label) ->
                        Text(
                            label,
                            color = if (quality == id) LinkText else LinkMuted,
                            fontSize = 12.sp,
                            modifier = Modifier
                                .background(
                                    if (quality == id) LinkAccent.copy(alpha = 0.3f) else LinkPanel2,
                                    RoundedCornerShape(9.dp),
                                )
                                .clickable { quality = id }
                                .padding(horizontal = 9.dp, vertical = 7.dp),
                        )
                    }
                }
                Spacer(Modifier.height(12.dp))
                Text("视频编码（H.265 需要设备/内核支持，失败会自动回退）", color = LinkMuted, fontSize = 12.sp)
                Spacer(Modifier.height(6.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf("h264" to "H.264（兼容最好）", "h265" to "尝试 H.265").forEach { (id, label) ->
                        Text(
                            label,
                            color = if (codecPref == id) LinkText else LinkMuted,
                            fontSize = 12.sp,
                            modifier = Modifier
                                .background(if (codecPref == id) LinkAccent.copy(alpha = 0.3f) else LinkPanel2, RoundedCornerShape(9.dp))
                                .clickable { codecPref = id }
                                .padding(horizontal = 10.dp, vertical = 7.dp),
                        )
                    }
                }
                Spacer(Modifier.height(12.dp))
                Text("帧率上限", color = LinkMuted, fontSize = 12.sp)
                Spacer(Modifier.height(6.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf(30, 60, 90, 120, 144).forEach { v ->
                        Text(
                            "" + v,
                            color = if (fps == v) LinkText else LinkMuted,
                            fontSize = 12.sp,
                            modifier = Modifier
                                .background(if (fps == v) LinkAccent.copy(alpha = 0.3f) else LinkPanel2, RoundedCornerShape(9.dp))
                                .clickable { fps = v }
                                .padding(horizontal = 12.dp, vertical = 7.dp),
                        )
                    }
                }
            }
        }

        Spacer(Modifier.height(12.dp))
        LinkCard(Modifier.fillMaxWidth()) {
            Column {
                Text("STUN 服务器（每行一个）", color = LinkText, fontWeight = FontWeight.SemiBold)
                Spacer(Modifier.height(8.dp))
                Text("被控端会自动测速选择延迟最低的服务器；留空使用默认公共列表。", color = LinkMuted2, fontSize = 11.sp)
                Spacer(Modifier.height(8.dp))
                OutlinedTextField(
                    value = stunList,
                    onValueChange = { stunList = it },
                    modifier = Modifier.fillMaxWidth().height(120.dp),
                    textStyle = TextStyle(color = LinkText, fontSize = 12.sp),
                    placeholder = { Text("stun:stun.l.google.com:19302", color = LinkMuted2, fontSize = 12.sp) },
                )
            }
        }

        Spacer(Modifier.height(16.dp))
        PrimaryButton("保存设置", Modifier.fillMaxWidth()) {
            prefs.serverUrl = serverUrl.trim()
            prefs.accessKey = accessKey.trim()
            prefs.directUrl = directUrl.trim()
            prefs.stunList = stunList.trim()
            prefs.quality = quality
            prefs.fps = fps
            prefs.codecPref = codecPref
            controller.connectServer()
            savedTip = "已保存"
        }
        if (savedTip.isNotEmpty()) {
            Spacer(Modifier.height(8.dp))
            Text(savedTip, color = LinkOk, fontSize = 12.sp)
        }

        Spacer(Modifier.height(16.dp))
        LinkCard(Modifier.fillMaxWidth()) {
            Column {
                Text("版本与更新", color = LinkText, fontWeight = FontWeight.SemiBold)
                Spacer(Modifier.height(6.dp))
                Text("当前版本 " + BuildConfig.VERSION_NAME, color = LinkMuted, fontSize = 12.sp)
                val upd = controller.updateInfo
                Text(
                    if (upd == null) "从 GitHub Release 检查最新版本" else upd.message,
                    color = if (upd?.hasUpdate == true) LinkOk else LinkMuted2,
                    fontSize = 12.sp,
                )
                Spacer(Modifier.height(10.dp))
                Row(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                    Text(
                        if (controller.updateChecking) "检查中…" else "检查更新",
                        color = LinkAccent,
                        fontSize = 13.sp,
                        modifier = Modifier.clickable { controller.checkUpdate() }.padding(vertical = 4.dp),
                    )
                    if (upd?.hasUpdate == true) {
                        Text(
                            "打开下载页",
                            color = LinkAccent,
                            fontSize = 13.sp,
                            modifier = Modifier.clickable { controller.openDownload(upd.url) }.padding(vertical = 4.dp),
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(24.dp))
        Text(
            "本软件为原创实现，界面版式参考同类远控软件；请仅控制自己的设备或已获授权的设备。",
            color = LinkMuted2,
            fontSize = 11.sp,
        )
        Spacer(Modifier.height(40.dp))
    }
}
