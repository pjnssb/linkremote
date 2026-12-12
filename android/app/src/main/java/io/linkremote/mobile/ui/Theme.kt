package io.linkremote.mobile.ui

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp
import androidx.compose.material3.Typography

val LinkBg = Color(0xFF060A12)
val LinkBg2 = Color(0xFF0A1120)
val LinkPanel = Color(0xFF101A2D)
val LinkPanel2 = Color(0xFF152238)
val LinkLine = Color(0xFF1E2D49)
val LinkText = Color(0xFFE8EEFC)
val LinkMuted = Color(0xFF8B9BB8)
val LinkMuted2 = Color(0xFF6B7B98)
val LinkAccent = Color(0xFF3B82F6)
val LinkAccent2 = Color(0xFF22D3EE)
val LinkOk = Color(0xFF22C55E)
val LinkWarn = Color(0xFFF59E0B)
val LinkDanger = Color(0xFFEF4444)

private val DarkColors = darkColorScheme(
    primary = LinkAccent,
    onPrimary = Color.White,
    secondary = LinkAccent2,
    background = LinkBg,
    onBackground = LinkText,
    surface = LinkPanel,
    onSurface = LinkText,
    surfaceVariant = LinkPanel2,
    onSurfaceVariant = LinkMuted,
    outline = LinkLine,
    error = LinkDanger,
)

private val LightColors = lightColorScheme(
    primary = Color(0xFF2563EB),
    background = Color(0xFFF6F8FC),
    surface = Color.White,
)

private val AppTypography = Typography(
    titleLarge = TextStyle(fontSize = 20.sp, fontWeight = FontWeight.Bold),
    titleMedium = TextStyle(fontSize = 16.sp, fontWeight = FontWeight.SemiBold),
    bodyMedium = TextStyle(fontSize = 14.sp),
    bodySmall = TextStyle(fontSize = 12.sp),
    labelSmall = TextStyle(fontSize = 11.sp),
)

@Composable
fun LinkRemoteTheme(darkTheme: Boolean = true, content: @Composable () -> Unit) {
    MaterialTheme(
        colorScheme = if (darkTheme) DarkColors else LightColors,
        typography = AppTypography,
        content = content,
    )
}
