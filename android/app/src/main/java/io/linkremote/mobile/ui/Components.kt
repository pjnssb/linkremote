package io.linkremote.mobile.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

@Composable
fun StatusDot(color: Color, size: Int = 7) {
    Box(Modifier.size(size.dp).background(color, CircleShape))
}

@Composable
fun LinkCard(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    Card(
        modifier = modifier,
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = LinkPanel),
        border = androidx.compose.foundation.BorderStroke(1.dp, LinkLine),
    ) { Box(Modifier.padding(16.dp)) { content() } }
}

@Composable
fun PrimaryButton(text: String, modifier: Modifier = Modifier, enabled: Boolean = true, onClick: () -> Unit) {
    Button(
        onClick = onClick,
        enabled = enabled,
        modifier = modifier,
        shape = RoundedCornerShape(12.dp),
        colors = ButtonDefaults.buttonColors(
            containerColor = LinkAccent,
            contentColor = Color.White,
            disabledContainerColor = LinkLine,
        ),
    ) { Text(text, fontWeight = FontWeight.SemiBold) }
}

@Composable
fun GhostButton(text: String, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Button(
        onClick = onClick,
        modifier = modifier,
        shape = RoundedCornerShape(12.dp),
        colors = ButtonDefaults.buttonColors(containerColor = LinkPanel2, contentColor = LinkText),
    ) { Text(text) }
}

@Composable
fun LinkTextField(
    value: String,
    onValue: (String) -> Unit,
    label: String,
    placeholder: String = "",
    password: Boolean = false,
    modifier: Modifier = Modifier,
) {
    OutlinedTextField(
        value = value,
        onValueChange = onValue,
        label = { Text(label, color = LinkMuted) },
        placeholder = { Text(placeholder, color = LinkMuted2) },
        singleLine = true,
        modifier = modifier.fillMaxWidth(),
        visualTransformation = if (password) PasswordVisualTransformation() else VisualTransformation.None,
        colors = OutlinedTextFieldDefaults.colors(
            focusedTextColor = LinkText,
            unfocusedTextColor = LinkText,
            focusedBorderColor = LinkAccent,
            unfocusedBorderColor = LinkLine,
            focusedContainerColor = LinkPanel2,
            unfocusedContainerColor = LinkPanel2,
        ),
    )
}

@Composable
fun SectionTitle(title: String, subtitle: String = "") {
    Column(Modifier.fillMaxWidth().padding(vertical = 6.dp)) {
        Text(title, color = LinkText, fontSize = 19.sp, fontWeight = FontWeight.Bold)
        if (subtitle.isNotEmpty()) {
            Spacer(Modifier.height(3.dp))
            Text(subtitle, color = LinkMuted2, fontSize = 12.sp)
        }
    }
}

@Composable
fun TagChip(text: String, active: Boolean = false, onClick: (() -> Unit)? = null) {
    val bg = if (active) Brush.horizontalGradient(listOf(LinkAccent.copy(alpha = 0.35f), LinkAccent2.copy(alpha = 0.18f)))
    else Brush.horizontalGradient(listOf(LinkPanel2, LinkPanel2))
    Box(
        Modifier
            .background(bg, RoundedCornerShape(9.dp))
            .padding(horizontal = 12.dp, vertical = 7.dp),
    ) {
        Text(
            text,
            color = if (active) Color.White else LinkMuted,
            fontSize = 12.sp,
            modifier = Modifier.padding(0.dp),
        )
    }
}
