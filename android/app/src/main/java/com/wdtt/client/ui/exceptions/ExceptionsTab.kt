package com.wdtt.client.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.core.graphics.drawable.toBitmap
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.wdtt.client.SettingsStore
import com.wdtt.client.TunnelManager
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

private data class AppItem(val name: String, val packageName: String, val icon: ImageBitmap?)

@Composable
fun ExceptionsTab() {
    val context = LocalContext.current.applicationContext
    val settings = remember { SettingsStore(context) }
    val scope = rememberCoroutineScope()
    val packages by settings.excludedApps.collectAsStateWithLifecycle(initialValue = "")
    val selected = remember(packages) { packages.split(',').filter(String::isNotEmpty).toSet() }
    var query by rememberSaveable { mutableStateOf("") }
    val apps by produceState<List<AppItem>?>(null) {
        value = withContext(Dispatchers.IO) {
            val pm = context.packageManager
            val transport = setOf(context.packageName, "com.vkontakte.android", "com.vk.calls")
            pm.getInstalledApplications(0).asSequence()
                .filter { it.packageName !in transport && pm.getLaunchIntentForPackage(it.packageName) != null }
                .map { app ->
                    val icon = runCatching { app.loadIcon(pm).toBitmap(96, 96).asImageBitmap() }.getOrNull()
                    AppItem(app.loadLabel(pm).toString(), app.packageName, icon)
                }.sortedBy { it.name.lowercase() }.toList()
        }
    }
    Column(Modifier.fillMaxSize().imePadding()) {
        Text("Отмеченные приложения будут работать без VPN.",
            Modifier.padding(horizontal = 20.dp, vertical = 8.dp))
        OutlinedTextField(query, { query = it }, singleLine = true,
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
            placeholder = { Text("Поиск приложений") })
        if (apps == null) LinearProgressIndicator(Modifier.fillMaxWidth())
        val filtered = apps.orEmpty().filter {
            it.name.contains(query, true) || it.packageName.contains(query, true)
        }
        LazyColumn {
            if (apps != null && filtered.isEmpty()) item {
                Text("Приложения не найдены", Modifier.padding(20.dp))
            }
            items(filtered, key = { it.packageName }) { app ->
                AppRow(app, app.packageName in selected) {
                    scope.launch {
                        settings.toggleExcludedApp(app.packageName)
                        TunnelManager.reloadWireGuard()
                    }
                }
            }
        }
    }
}

@Composable
private fun AppRow(app: AppItem, isSelected: Boolean, onClick: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    Surface(
        onClick = onClick,
        modifier = Modifier.fillMaxWidth(),
        color = Color.Transparent,
        contentColor = colors.onSurface,
        tonalElevation = 0.dp,
        shadowElevation = 0.dp
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            if (app.icon != null) {
                Image(
                    bitmap = app.icon,
                    contentDescription = null,
                    modifier = Modifier.size(36.dp).clip(RoundedCornerShape(8.dp))
                )
            } else {
                Box(
                    modifier = Modifier
                        .size(36.dp)
                        .background(colors.surfaceVariant, RoundedCornerShape(8.dp))
                )
            }

            Spacer(modifier = Modifier.width(14.dp))

            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = app.name,
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1
                )
                Text(
                    text = app.packageName,
                    style = MaterialTheme.typography.labelSmall,
                    color = colors.onSurfaceVariant,
                    maxLines = 1
                )
            }

            Checkbox(
                checked = isSelected,
                onCheckedChange = null,
                colors = CheckboxDefaults.colors(checkedColor = colors.primary)
            )
        }
    }
}
