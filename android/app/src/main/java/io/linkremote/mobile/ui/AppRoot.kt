package io.linkremote.mobile.ui

import androidx.activity.compose.BackHandler
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext

@Composable
fun AppRoot() {
    val context = LocalContext.current
    val controller = remember { AppController(context.applicationContext) }

    BackHandler(enabled = controller.screen != Screen.Home) { controller.goBack() }

    when (controller.screen) {
        Screen.Home -> HomeScreen(controller)
        Screen.Settings -> SettingsScreen(
            controller = controller,
            onBack = { controller.screen = Screen.Home },
        )
        Screen.Remote -> RemoteScreen(
            controller = controller,
            onExit = { controller.leaveRemote() },
        )
    }
}
