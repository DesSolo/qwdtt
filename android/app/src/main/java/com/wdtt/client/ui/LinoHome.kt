package com.wdtt.client.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.wdtt.client.*
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private enum class Page(val title: String) {
    Home("Lino"), Settings("Настройки"), Connection("Подключение"),
    Apps("Исключения приложений"), Logs("Диагностика")
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LinoHome(
    settings: SettingsStore, store: ProfilesStore, busy: Boolean, homeRequest: Int,
    pending: ParsedRemoteSubscription?, onConfirm: () -> Unit, onDismiss: () -> Unit,
    onPaste: () -> Unit, onScan: () -> Unit, onFile: () -> Unit,
    onSelect: (ConnectionProfile) -> Unit, onRemove: (ConnectionProfile) -> Unit,
    onRefresh: (ProfileSubscription) -> Unit, onConnect: () -> Unit, onStop: () -> Unit,
) {
    val profiles by store.profiles.collectAsStateWithLifecycle(initialValue = null)
    val subs by store.subscriptions.collectAsStateWithLifecycle(initialValue = emptyList())
    val selected by settings.currentProfileId.collectAsStateWithLifecycle(initialValue = "")
    val auto by settings.autoConnect.collectAsStateWithLifecycle(initialValue = false)
    val running by TunnelManager.running.collectAsStateWithLifecycle()
    val starting by TunnelManager.isConnecting.collectAsStateWithLifecycle()
    val recovering by TunnelManager.isReconnecting.collectAsStateWithLifecycle()
    val since by TunnelManager.connectedSinceMs.collectAsStateWithLifecycle()
    val error by TunnelManager.lastFatalError.collectAsStateWithLifecycle()
    val active = running || starting || recovering
    val canEdit = !active && !busy
    val scope = rememberCoroutineScope()
    var page by rememberSaveable(homeRequest) { mutableStateOf(Page.Home) }
    var adding by remember { mutableStateOf(false) }
    var removing by remember { mutableStateOf<ConnectionProfile?>(null) }
    val back = { page = if (page == Page.Settings) Page.Home else Page.Settings }
    BackHandler(enabled = page != Page.Home, onBack = back)
    val colors = MaterialTheme.colorScheme

    Scaffold(containerColor = colors.background) { insets ->
        Column(Modifier.fillMaxSize().padding(insets)) {
            Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically) {
                if (page != Page.Home) IconButton(onClick = back) {
                    Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Назад")
                }
                Text(page.title, Modifier.weight(1f).padding(start = 8.dp),
                    fontWeight = FontWeight.Bold, fontSize = if (page == Page.Home) 29.sp else 20.sp)
                if (page == Page.Home) {
                    IconButton(onClick = { adding = true }, enabled = canEdit) {
                        Icon(Icons.Outlined.Add, "Добавить сервер")
                    }
                    IconButton(onClick = { page = Page.Settings }) {
                        Icon(Icons.Outlined.Settings, "Настройки")
                    }
                }
            }
            if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
            when (page) {
                Page.Settings -> {
                    MenuRow("Подключение", Icons.Outlined.Tune) { page = Page.Connection }
                    MenuRow("Исключения приложений", Icons.Outlined.Apps) { page = Page.Apps }
                    ListItem(
                        headlineContent = { Text("Автоподключение") },
                        supportingContent = { Text("При запуске с иконки Lino") },
                        leadingContent = { Icon(Icons.Outlined.Bolt, null) },
                        trailingContent = {
                            Switch(auto, onCheckedChange = { scope.launch { settings.saveAutoConnect(it) } })
                        }
                    )
                    MenuRow("Диагностика", Icons.Outlined.MonitorHeart) { page = Page.Logs }
                }
                Page.Connection -> {
                    val mode by settings.obfsMode.collectAsStateWithLifecycle(initialValue = "audio")
                    val calls by settings.teamsCalls.collectAsStateWithLifecycle(initialValue = null)
                    ConnectionSettings(
                        mode, calls, profiles?.find { it.id == selected }?.workersPerHash,
                        onMode = { scope.launch { settings.saveObfsMode(it) } },
                        onCalls = { scope.launch { settings.saveTeamsCalls(it) } },
                        onReset = { scope.launch { settings.resetConnectionSettings() } }
                    )
                }
                Page.Apps -> ExceptionsTab()
                Page.Logs -> LogsTab()
                Page.Home -> when {
                    profiles == null -> Unit
                    profiles.isNullOrEmpty() -> Column(
                        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 28.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.Center
                    ) {
                        Icon(Icons.Outlined.Public, null, Modifier.size(82.dp)
                            .background(colors.primaryContainer, CircleShape).padding(20.dp), colors.primary)
                        Spacer(Modifier.height(24.dp))
                        Text("Добавьте первый сервер", fontSize = 23.sp, fontWeight = FontWeight.Bold,
                            textAlign = TextAlign.Center)
                        Text("Используйте ссылку или QR-код\nот администратора",
                            Modifier.padding(top = 10.dp, bottom = 28.dp),
                            color = colors.onSurfaceVariant, textAlign = TextAlign.Center)
                        Button(onPaste, Modifier.fillMaxWidth().heightIn(min = 54.dp), enabled = !busy) {
                            Icon(Icons.Outlined.ContentPaste, null)
                            Spacer(Modifier.width(10.dp))
                            Text("Вставить ссылку")
                        }
                        Spacer(Modifier.height(10.dp))
                        OutlinedButton(onScan, Modifier.fillMaxWidth().heightIn(min = 54.dp), enabled = !busy) {
                            Icon(Icons.Outlined.QrCodeScanner, null)
                            Spacer(Modifier.width(10.dp))
                            Text("Сканировать QR")
                        }
                        TextButton(onFile, enabled = !busy) { Text("Открыть файл или QR из галереи") }
                        Spacer(Modifier.height(48.dp))
                    }
                    else -> LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(20.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        item {
                            ConnectionButton(active, recovering, since, error, !busy && selected.isNotBlank(),
                                onClick = if (active) onStop else onConnect)
                        }
                        val grouped = profiles.orEmpty().groupBy { it.groupId }
                        grouped.forEach { (group, entries) ->
                            val sub = subs.find { it.groupId == group }
                            item {
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    Text(sub?.name ?: "Серверы", Modifier.weight(1f), fontWeight = FontWeight.SemiBold)
                                    if (sub != null) {
                                        IconButton(onClick = { onRefresh(sub) }, enabled = canEdit) {
                                            Icon(Icons.Outlined.Refresh, "Обновить подписку")
                                        }
                                        IconButton(onClick = { removing = entries.first() }, enabled = canEdit) {
                                            Icon(Icons.Outlined.DeleteOutline, "Удалить подписку")
                                        }
                                    }
                                }
                            }
                            items(entries, key = { it.id }) { profile ->
                                val chosen = selected == profile.id
                                Surface(shape = RoundedCornerShape(18.dp),
                                    color = if (chosen) colors.primaryContainer else colors.surfaceVariant) {
                                    Row(Modifier.fillMaxWidth().clickable(enabled = canEdit) { onSelect(profile) }
                                        .padding(start = 14.dp, top = 7.dp, bottom = 7.dp, end = 4.dp),
                                        verticalAlignment = Alignment.CenterVertically) {
                                        RadioButton(chosen, null, enabled = chosen || canEdit)
                                        Text(profile.name, Modifier.weight(1f).padding(horizontal = 12.dp),
                                            maxLines = 2, overflow = TextOverflow.Ellipsis, fontWeight = FontWeight.Medium)
                                        if (group.isEmpty()) {
                                            IconButton(onClick = { removing = profile }, enabled = canEdit) {
                                                Icon(Icons.Outlined.DeleteOutline, "Удалить сервер", Modifier.size(20.dp))
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    if (adding) ModalBottomSheet(onDismissRequest = { adding = false }) {
        MenuRow("Вставить ссылку", Icons.Outlined.ContentPaste) { adding = false; onPaste() }
        MenuRow("Сканировать QR", Icons.Outlined.QrCodeScanner) { adding = false; onScan() }
        MenuRow("Открыть файл или QR из галереи", Icons.Outlined.FolderOpen) { adding = false; onFile() }
    }
    if (pending != null) AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Добавить в Lino?") },
        text = {
            LazyColumn {
                items(pending.profiles) { Text("${it.name}\n${it.peer}", Modifier.padding(vertical = 6.dp)) }
                if (active) item { Text("Сначала отключите VPN") }
            }
        },
        confirmButton = { TextButton(onConfirm, enabled = canEdit) { Text("Добавить") } },
        dismissButton = { TextButton(onDismiss) { Text("Отмена") } }
    )
    removing?.let { profile ->
        val sub = subs.find { it.groupId == profile.groupId }
        AlertDialog(
            onDismissRequest = { removing = null },
            title = { Text(if (sub == null) "Удалить сервер?" else "Удалить подписку?") },
            text = { Text(if (sub == null) profile.name else "Будут удалены все серверы подписки «${sub.name}».") },
            confirmButton = {
                TextButton({ onRemove(profile); removing = null }, enabled = canEdit) { Text("Удалить") }
            },
            dismissButton = { TextButton({ removing = null }) { Text("Отмена") } }
        )
    }
}

@Composable
private fun MenuRow(text: String, icon: ImageVector, action: () -> Unit) {
    ListItem(headlineContent = { Text(text) }, modifier = Modifier.clickable(onClick = action),
        leadingContent = { Icon(icon, null) }, trailingContent = { Icon(Icons.Outlined.ChevronRight, null) })
}

@Composable
private fun ConnectionButton(
    active: Boolean, recovering: Boolean, since: Long, error: String?, enabled: Boolean, onClick: () -> Unit
) {
    val ready = active && !recovering && since > 0
    var uptime by remember(since) { mutableStateOf("00:00") }
    LaunchedEffect(ready, since) {
        while (ready) {
            uptime = TunnelManager.formatUptime(System.currentTimeMillis() - since)
            delay(1000)
        }
    }
    val action = when {
        ready -> "Отключить"
        active -> "Отменить"
        error != null -> "Повторить"
        else -> "Подключить"
    }
    val status = when {
        ready -> "Подключено  ·  $uptime"
        recovering -> "Переподключение…"
        active -> "Подключение…"
        else -> error ?: "VPN отключён"
    }
    val accent = if (ready) Color(0xFF087C63) else MaterialTheme.colorScheme.primary
    Column(Modifier.fillMaxWidth().padding(vertical = 30.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        Box(Modifier.size(166.dp).background(accent.copy(alpha = 0.09f), CircleShape),
            contentAlignment = Alignment.Center) {
            if (active && !ready) CircularProgressIndicator(Modifier.fillMaxSize(), color = accent)
            FilledIconButton(onClick, Modifier.size(138.dp), enabled = enabled || active,
                colors = IconButtonDefaults.filledIconButtonColors(containerColor = accent,
                    contentColor = if (ready) Color.White else MaterialTheme.colorScheme.onPrimary)) {
                Icon(Icons.Outlined.PowerSettingsNew, action, Modifier.size(62.dp))
            }
        }
        TextButton(onClick, enabled = enabled || active) {
            Text(action, fontSize = 22.sp, fontWeight = FontWeight.SemiBold)
        }
        Text(status, textAlign = TextAlign.Center,
            color = if (!active && error != null) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun ConnectionSettings(
    mode: String, calls: Int?, profileWorkers: Int?,
    onMode: (String) -> Unit, onCalls: (Int?) -> Unit, onReset: () -> Unit
) {
    val workers = SettingsStore.teamsWorkers(profileWorkers ?: SettingsStore.WORKERS_PER_VK_GROUP, calls)
    val count = workers / SettingsStore.WORKERS_PER_VK_GROUP
    val colors = MaterialTheme.colorScheme
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        Text("Маскировка", style = MaterialTheme.typography.titleMedium)
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for ((value, label) in listOf("audio" to "Аудио", "video" to "Видео", "unified" to "Микс")) {
                FilterChip(mode == value, { onMode(value) }, label = { Text(label) })
            }
        }
        HorizontalDivider()
        Text("Количество звонков", style = MaterialTheme.typography.titleMedium)
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text("Как в профиле")
                Text("Потоков: $workers", color = colors.onSurfaceVariant)
            }
            Switch(calls == null, onCheckedChange = { onCalls(if (it) null else count) })
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly,
            verticalAlignment = Alignment.CenterVertically) {
            FilledTonalIconButton({ onCalls(count - 1) }, enabled = count > 1) {
                Icon(Icons.Outlined.Remove, "Уменьшить количество звонков")
            }
            Text(count.toString(), style = MaterialTheme.typography.headlineMedium)
            FilledTonalIconButton({ onCalls(count + 1) }, enabled = count < SettingsStore.TEAMS_MAX_CALLS) {
                Icon(Icons.Outlined.Add, "Увеличить количество звонков")
            }
        }
        Text("Один звонок VK Teams использует 9 потоков. Ручные настройки действуют для всех серверов со следующего подключения.",
            color = colors.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
        TextButton(onReset, enabled = mode != "audio" || calls != null) {
            Text("Сбросить настройки")
        }
    }
}
