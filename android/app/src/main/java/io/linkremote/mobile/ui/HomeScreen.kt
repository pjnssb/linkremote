package io.linkremote.mobile.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.linkremote.mobile.net.DeviceItem

@Composable
fun HomeScreen(controller: AppController) {
    var showConnect by remember { mutableStateOf(false) }
    var showDirect by remember { mutableStateOf(false) }
    var connectDeviceId by remember { mutableStateOf("") }
    var connectPassword by remember { mutableStateOf("") }
    var directAddress by remember { mutableStateOf(controller.prefs.directUrl) }
    var directPassword by remember { mutableStateOf("") }

    LazyColumn(
        modifier = Modifier
            .fillMaxSize()
            .background(LinkBg)
            .padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        item {
            Spacer(Modifier.height(28.dp))
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("互连远程", color = LinkText, fontSize = 24.sp, fontWeight = FontWeight.Bold)
                    Text("LinkRemote · 安卓控制端", color = LinkMuted2, fontSize = 11.sp)
                }
                Column(horizontalAlignment = Alignment.End) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        StatusDot(if (controller.serverConnected) LinkOk else LinkWarn)
                        Spacer(Modifier.width(6.dp))
                        Text(controller.statusText, color = LinkMuted, fontSize = 11.sp)
                    }
                    Spacer(Modifier.height(6.dp))
                    Text(
                        "设置",
                        color = LinkAccent,
                        fontSize = 13.sp,
                        modifier = Modifier.clickable { controller.screen = Screen.Settings },
                    )
                }
            }
            Spacer(Modifier.height(14.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                PrimaryButton("输入识别码连接", Modifier.weight(1f)) { showConnect = true }
                GhostButton("直连连接", Modifier.weight(1f)) { showDirect = true }
            }
        }

        item { SectionTitle("我的设备", "选择设备发起远程控制，或使用识别码直连") }

        if (controller.devices.isEmpty()) {
            item {
                LinkCard {
                    Column(Modifier.fillMaxWidth().padding(vertical = 10.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                        Text("暂无在线设备", color = LinkText, fontWeight = FontWeight.SemiBold)
                        Spacer(Modifier.height(6.dp))
                        Text(
                            "被控端登录同一服务器后会出现在这里；也可以让被控端把直连地址发给你，用“直连连接”。",
                            color = LinkMuted2,
                            fontSize = 12.sp,
                        )
                    }
                }
            }
        }

        items(controller.devices) { device ->
            DeviceCard(device) {
                connectDeviceId = device.deviceId
                connectPassword = ""
                showConnect = true
            }
        }

        item { SectionTitle("最近连接", "点按可快速回连") }
        if (controller.recent.isEmpty()) {
            item {
                LinkCard { Text("暂无最近连接", color = LinkMuted2, fontSize = 12.sp) }
            }
        } else {
            items(controller.recent) { pair ->
                Row(
                    Modifier
                        .fillMaxWidth()
                        .background(LinkPanel, RoundedCornerShape(12.dp))
                        .padding(14.dp)
                        .clickable {
                            connectDeviceId = pair.first
                            connectPassword = ""
                            showConnect = true
                        },
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(Modifier.weight(1f)) {
                        Text(pair.second, color = LinkText, fontSize = 14.sp)
                        Text(pair.first, color = LinkMuted2, fontSize = 11.sp)
                    }
                    Text("连接", color = LinkAccent, fontSize = 13.sp)
                }
            }
        }

        item {
            Spacer(Modifier.height(6.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                GhostButton(if (controller.scanning) "扫描中…" else "发现局域网设备", Modifier.weight(1f)) { controller.scanLan() }
            }
            if (controller.lanHint.isNotEmpty()) {
                Text(controller.lanHint, color = LinkMuted2, fontSize = 11.sp, modifier = Modifier.padding(top = 8.dp))
            }
            if (controller.lanDevices.isNotEmpty()) {
                LinkCard(Modifier.padding(top = 10.dp)) {
                    Column {
                        Text("局域网设备", color = LinkText, fontWeight = FontWeight.SemiBold)
                        controller.lanDevices.forEach { (name, host) ->
                            Row(
                                Modifier.fillMaxWidth().padding(vertical = 8.dp).clickable {
                                    directAddress = "http://" + host + "/"
                                    showDirect = true
                                },
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Column(Modifier.weight(1f)) {
                                    Text(name, color = LinkText, fontSize = 13.sp)
                                    Text(host, color = LinkMuted2, fontSize = 11.sp)
                                }
                                Text("连接", color = LinkAccent, fontSize = 12.sp)
                            }
                        }
                    }
                }
            }
            Spacer(Modifier.height(30.dp))
        }
    }

    if (showConnect) {
        AlertDialog(
            onDismissRequest = { showConnect = false },
            containerColor = LinkPanel2,
            title = { Text("连接远程设备", color = LinkText) },
            text = {
                Column {
                    LinkTextField(connectDeviceId, { connectDeviceId = it }, "设备识别码", "9 位识别码")
                    Spacer(Modifier.height(10.dp))
                    LinkTextField(connectPassword, { connectPassword = it }, "验证码", "被控端显示的验证码", password = true)
                    if (controller.connectError.isNotEmpty()) {
                        Spacer(Modifier.height(8.dp))
                        Text(controller.connectError, color = LinkDanger, fontSize = 12.sp)
                    }
                    if (controller.connecting) {
                        Spacer(Modifier.height(8.dp))
                        Text("正在等待被控端确认…", color = LinkAccent2, fontSize = 12.sp)
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    controller.connectDevice(connectDeviceId.trim().uppercase(), connectPassword.trim())
                    if (controller.connectError.isEmpty()) showConnect = false
                }) { Text("连接", color = LinkAccent, fontWeight = FontWeight.SemiBold) }
            },
            dismissButton = { TextButton(onClick = { showConnect = false }) { Text("取消", color = LinkMuted) } },
        )
    }

    if (showDirect) {
        AlertDialog(
            onDismissRequest = { showDirect = false },
            containerColor = LinkPanel2,
            title = { Text("直连被控端（无需服务器）", color = LinkText) },
            text = {
                Column {
                    LinkTextField(directAddress, { directAddress = it }, "直连地址", "http://192.168.1.8:64410/")
                    Spacer(Modifier.height(10.dp))
                    LinkTextField(directPassword, { directPassword = it }, "验证码", "被控端显示的验证码", password = true)
                    if (controller.connectError.isNotEmpty()) {
                        Spacer(Modifier.height(8.dp))
                        Text(controller.connectError, color = LinkDanger, fontSize = 12.sp)
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    controller.prefs.directUrl = directAddress.trim()
                    controller.connectDirect(directAddress.trim(), directPassword.trim())
                    showDirect = false
                }) { Text("连接", color = LinkAccent, fontWeight = FontWeight.SemiBold) }
            },
            dismissButton = { TextButton(onClick = { showDirect = false }) { Text("取消", color = LinkMuted) } },
        )
    }
}

@Composable
private fun DeviceCard(device: DeviceItem, onClick: () -> Unit) {
    LinkCard(Modifier.fillMaxWidth().clickable { onClick() }) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(
                Modifier
                    .size(42.dp)
                    .background(LinkPanel2, RoundedCornerShape(12.dp))
            ) { Text("PC", color = LinkAccent, modifier = Modifier.padding(10.dp), fontWeight = FontWeight.Bold) }
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                Text(device.name, color = LinkText, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
                Text(device.deviceId + " · " + device.os + if (device.monitors > 0) " · " + device.monitors + " 屏" else "", color = LinkMuted2, fontSize = 11.sp)
            }
            Column(horizontalAlignment = Alignment.End) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    StatusDot(if (device.online) LinkOk else LinkMuted2)
                    Spacer(Modifier.width(5.dp))
                    Text(if (device.online) "在线" else "离线", color = LinkMuted, fontSize = 11.sp)
                }
                if (device.hardware) Text("硬编", color = LinkAccent2, fontSize = 10.sp)
            }
        }
    }
}
