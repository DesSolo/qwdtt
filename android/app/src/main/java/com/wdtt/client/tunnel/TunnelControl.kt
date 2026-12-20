package com.wdtt.client

import android.content.Context
import android.content.Intent

object TunnelControl {

    fun stop(context: Context) {
        val stopIntent = Intent(context, TunnelService::class.java).apply { action = "STOP" }
        context.startService(stopIntent)
    }

    fun startFromSavedSettings(context: Context) {
        if (TunnelManager.isActiveSession()) return
        TunnelManager.beginConnecting()
        val appContext = context.applicationContext
        val startIntent = Intent(appContext, TunnelService::class.java).apply {
            action = "START_SAVED"
        }
        try {
            appContext.startForegroundService(startIntent)
        } catch (_: IllegalStateException) {
            TunnelManager.cancelConnectingIfNeeded()
            TunnelManager.lastFatalError.value = "Откройте Lino и повторите подключение"
        }
    }
}
