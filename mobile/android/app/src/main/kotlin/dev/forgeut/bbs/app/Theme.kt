package dev.forgeut.bbs.app

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

/**
 * The BBS's colours, as in the terminal (`internal/tui/styles.go`) and the
 * web front end.
 */
object Palette {
    val Background = Color(0xFF0B0E13)
    val Panel = Color(0xFF11151C)
    val Raised = Color(0xFF181D26)
    val Line = Color(0xFF2E3645)
    val Text = Color(0xFFC8CFDB)
    val Dim = Color(0xFF97A1B3)
    val Flame = Color(0xFFC04058)
    val Ember = Color(0xFFF26B7A)
    val Green = Color(0xFF4ADE80)
    val Cyan = Color(0xFF67E8F9)
    val Amber = Color(0xFFFBBF24)
}

private val Colors = darkColorScheme(
    primary = Palette.Ember,
    onPrimary = Palette.Background,
    secondary = Palette.Cyan,
    background = Palette.Background,
    onBackground = Palette.Text,
    surface = Palette.Panel,
    onSurface = Palette.Text,
    surfaceVariant = Palette.Raised,
    onSurfaceVariant = Palette.Dim,
    surfaceContainer = Palette.Panel,
    outline = Palette.Line,
    outlineVariant = Palette.Line,
    error = Palette.Amber,
)

// It is a BBS: everything is set in a fixed-width face.
private fun TextStyle.mono() = copy(fontFamily = FontFamily.Monospace)

private val Type = Typography().run {
    copy(
        displayLarge = displayLarge.mono(), displayMedium = displayMedium.mono(), displaySmall = displaySmall.mono(),
        headlineLarge = headlineLarge.mono(), headlineMedium = headlineMedium.mono(), headlineSmall = headlineSmall.mono(),
        titleLarge = titleLarge.mono(), titleMedium = titleMedium.mono(), titleSmall = titleSmall.mono(),
        bodyLarge = bodyLarge.mono().copy(fontSize = 15.sp), bodyMedium = bodyMedium.mono(), bodySmall = bodySmall.mono(),
        labelLarge = labelLarge.mono(), labelMedium = labelMedium.mono(), labelSmall = labelSmall.mono(),
    )
}

@Composable
fun BbsTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = Colors, typography = Type, content = content)
}

/** The quiet line: under a title, beside a row, over a section. */
@Composable
fun Dim(text: String, modifier: Modifier = Modifier) {
    Text(text, modifier, color = Palette.Dim, style = MaterialTheme.typography.bodySmall)
}

/** A screen: a header with the way back and the screen's actions, then its content. */
@Composable
fun Screen(
    title: String,
    actions: @Composable () -> Unit = {},
    content: @Composable () -> Unit,
) {
    val nav = LocalNav.current
    Column(Modifier.fillMaxSize()) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (nav.canGoBack) {
                TextButton(onClick = nav::back) { Text("‹") }
            }
            Text(
                title,
                Modifier.weight(1f).padding(horizontal = 8.dp, vertical = 12.dp),
                fontWeight = FontWeight.Bold,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            actions()
        }
        content()
    }
}

/** One line of a list: something to tap, with a quiet line under it and a note at the end. */
@Composable
fun ListRow(
    title: String,
    onClick: (() -> Unit)? = null,
    lead: String? = null,
    leadColor: Color = Palette.Dim,
    meta: String = "",
    end: String = "",
    endColor: Color = Palette.Dim,
    bold: Boolean = false,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier)
            .padding(horizontal = 16.dp, vertical = 10.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        if (lead != null) Text(lead, color = leadColor)
        Column(Modifier.weight(1f)) {
            Text(title, fontWeight = if (bold) FontWeight.Bold else FontWeight.Normal)
            if (meta.isNotEmpty()) Dim(meta)
        }
        if (end.isNotEmpty()) Text(end, color = endColor, style = MaterialTheme.typography.bodySmall)
    }
}

/** What to show where a list has nothing in it. */
@Composable
fun Empty(head: String, body: String) {
    Column(Modifier.padding(16.dp)) {
        Text(head)
        Dim(body)
    }
}
