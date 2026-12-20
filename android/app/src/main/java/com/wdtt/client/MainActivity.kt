package com.wdtt.client

import android.Manifest
import android.app.AlertDialog
import android.content.ClipboardManager
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.lifecycleScope
import com.google.mlkit.vision.codescanner.GmsBarcodeScanning
import com.wdtt.client.ui.LinoHome
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class MainActivity : ComponentActivity() {
    private val settings by lazy { SettingsStore(applicationContext) }
    private val store by lazy { ProfilesStore(applicationContext) }
    private var pending by mutableStateOf<ParsedRemoteSubscription?>(null)
    private var busy by mutableStateOf(false)
    private var requesting by mutableStateOf(false)
    private var homeRequest by mutableStateOf(0)

    companion object {
        var currentActivity: MainActivity? = null
            private set
        var isForeground = false
    }

    override fun onStart() {
        super.onStart()
        isForeground = true
        currentActivity = this
        ManlCaptchaWebViewManager.checkAndShowPendingCaptcha(this)
        VkAuthWebViewManager.checkAndShowPendingAuth(this)
    }

    override fun onStop() {
        if (currentActivity === this) {
            currentActivity = null
            isForeground = false
        }
        super.onStop()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            WDTTTheme {
                LinoHome(
                    settings, store, busy || requesting, homeRequest, pending,
                    onConfirm = { pending?.let(::save); pending = null },
                    onDismiss = { pending = null },
                    onPaste = {
                        val clip = getSystemService(ClipboardManager::class.java).primaryClip
                        importText(clip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.text?.toString().orEmpty())
                    },
                    onScan = ::scan,
                    onFile = { filePicker.launch("*/*") },
                    onSelect = { profile -> changeProfiles { settings.selectProfile(profile) } },
                    onRemove = ::remove,
                    onRefresh = ::refresh,
                    onConnect = ::connect,
                    onStop = { TunnelControl.stop(this) },
                )
            }
        }
        if (savedInstanceState == null) handle(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent) {
        when (intent.action) {
            Intent.ACTION_VIEW -> intent.data?.let { uri ->
                homeRequest++
                when (uri.scheme) {
                    "qwdtt", "wdtt" -> importText(uri.toString(), external = true)
                    "content", "file" -> readFile(uri, external = true)
                    else -> notice("Неизвестный формат ссылки")
                }
            }
            AppShortcuts.ACTION_START_TUNNEL -> connect()
            AppShortcuts.ACTION_STOP_TUNNEL -> TunnelControl.stop(this)
            Intent.ACTION_MAIN -> if (intent.hasCategory(Intent.CATEGORY_LAUNCHER)) {
                homeRequest++
                lifecycleScope.launch {
                    if (settings.autoConnect.first() && pending == null) connect()
                }
            }
        }
    }

    private fun notice(text: String) = Toast.makeText(this, text, Toast.LENGTH_LONG).show()

    private val permission = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        requesting = false
        if (VpnService.prepare(this) == null) startVpn() else notice("VPN-подключение не разрешено")
    }
    private val notifications = registerForActivityResult(ActivityResultContracts.RequestPermission()) { }

    private fun connect() {
        if (busy || requesting || TunnelManager.isActiveSession()) return
        requesting = true
        lifecycleScope.launch {
            val current = settings.currentProfileId.first()
            if (current.isBlank() || store.getProfileOnce(current) == null) {
                requesting = false
                notice("Сначала добавьте сервер")
                return@launch
            }
            val consent = VpnService.prepare(this@MainActivity)
            if (consent != null) permission.launch(consent) else startVpn()
        }
    }

    private fun startVpn() {
        requesting = false
        TunnelControl.startFromSavedSettings(this)
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
            != PackageManager.PERMISSION_GRANTED &&
            !getPreferences(MODE_PRIVATE).getBoolean("notificationsAsked", false)) {
            getPreferences(MODE_PRIVATE).edit().putBoolean("notificationsAsked", true).apply()
            notifications.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
    }

    private val filePicker = registerForActivityResult(ActivityResultContracts.GetContent()) { uri ->
        uri?.let { readFile(it, external = false) }
    }

    private fun readFile(uri: Uri, external: Boolean) {
        lifecycleScope.launch {
            val content = withContext(Dispatchers.IO) {
                runCatching { contentResolver.readProfileFile(uri) }.getOrNull()
            }
            if (content == null) {
                notice("В файле не найден профиль или QR-код")
            } else {
                importText(content, external)
            }
        }
    }

    private fun scan() {
        GmsBarcodeScanning.getClient(this).startScan()
            .addOnSuccessListener { if (!isDestroyed) importText(it.rawValue.orEmpty()) }
            .addOnFailureListener {
                if (isFinishing || isDestroyed) return@addOnFailureListener
                AlertDialog.Builder(this)
                    .setTitle("Камера для QR недоступна")
                    .setMessage("Можно выбрать сохранённый QR-код или скриншот.")
                    .setPositiveButton("Выбрать изображение") { _, _ -> filePicker.launch("image/*") }
                    .setNegativeButton("Отмена", null)
                    .show()
            }
    }

    private fun importText(raw: String, external: Boolean = false) {
        val text = raw.trim()
        if (!external && text.startsWith("https://", ignoreCase = true)) {
            changeProfiles {
                val sub = store.addSubscription(text).getOrThrow()
                settings.selectProfile(store.profiles.first().first { it.groupId == sub.groupId })
            }
            return
        }
        val parsed = SubscriptionImport.parsePayload(text)
        when {
            parsed == null -> notice("Не удалось распознать профиль. Проверьте ссылку или файл")
            external -> pending = parsed
            else -> save(parsed)
        }
    }

    private fun save(parsed: ParsedRemoteSubscription) = changeProfiles {
        val existing = store.profiles.first()
        val imported = parsed.profiles.map { profile ->
            val same = existing.firstOrNull {
                it.groupId.isEmpty() && it.peer == profile.peer && it.password == profile.password
            }
            val saved = if (same == null) profile else profile.copy(id = same.id, trafficMb = same.trafficMb)
            store.saveProfile(saved)
            saved
        }
        settings.selectProfile(imported.first())
    }

    private fun remove(profile: ConnectionProfile) = changeProfiles {
        val sub = store.subscriptions.first().find { it.groupId == profile.groupId }
        if (sub != null) store.deleteSubscription(sub.id) else store.deleteProfile(profile.id)
        val remaining = store.profiles.first()
        val selected = settings.currentProfileId.first()
        if (remaining.none { it.id == selected }) settings.selectProfile(remaining.firstOrNull())
    }

    private fun refresh(sub: ProfileSubscription) = changeProfiles {
        val previous = store.getProfileOnce(settings.currentProfileId.first())
        store.refreshSubscription(sub.id).getOrThrow()
        if (previous == null || previous.groupId == sub.groupId) {
            val updated = store.profiles.first().filter { it.groupId == sub.groupId }
            settings.selectProfile(updated.find { it.peer == previous?.peer } ?: updated.firstOrNull())
        }
    }

    private fun changeProfiles(action: suspend () -> Unit) {
        if (busy || requesting) return
        if (TunnelManager.isActiveSession()) return notice("Сначала отключите VPN")
        busy = true
        lifecycleScope.launch {
            try {
                withContext(Dispatchers.IO) { action() }
                TunnelManager.lastFatalError.value = null
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                notice("Не удалось обновить список серверов. Проверьте данные и подключение")
            } finally {
                busy = false
            }
        }
    }
}
