package com.wdtt.client

import java.net.URI
import java.net.URLDecoder
import java.util.UUID

internal object ProfileLink {
    fun parse(text: String): ConnectionProfile? = runCatching {
        if (text.startsWith("wdtt://")) {
            val parts = text.removePrefix("wdtt://").split(':', limit = 6)
            require(parts.size == 6)
            return@runCatching ConnectionProfile(
                UUID.randomUUID().toString(), parts[0], "${parts[0]}:${parts[1]}",
                parts[5], 9, parts[3].toInt(), parts[4]
            ).validated()
        }
        val uri = URI(text.replaceFirst("qwdtt:config?", "qwdtt://config?"))
        require(uri.scheme == "qwdtt" && uri.rawAuthority == "config" && uri.path.isEmpty())
        val query = uri.rawQuery.split('&').associate {
            it.substringBefore('=') to URLDecoder.decode(it.substringAfter('=', ""), "UTF-8")
        }
        val peer = query.getValue("peer")
        val port = (query["dtls_port"] ?: query["server_port"])?.toInt() ?: 56000
        ConnectionProfile(
            id = UUID.randomUUID().toString(),
            name = query["name"].orEmpty().ifBlank { PeerAddress.host(peer) },
            peer = PeerAddress.ensurePort(peer, port),
            vkHashes = query["hashes"].orEmpty(),
            workersPerHash = query["workers"]?.toInt() ?: 9,
            listenPort = query["port"]?.toInt() ?: 9000,
            password = query["pass"] ?: query["password"].orEmpty(),
            diagKey = query["dk"].orEmpty()
        ).validated()
    }.getOrNull()
}

internal fun ConnectionProfile.validated(): ConnectionProfile? {
    if (peer.isBlank() || password.isBlank() || listenPort !in 1..65535 ||
        workersPerHash !in 1..SettingsStore.MAX_TOTAL_WORKERS) return null
    val endpoint = PeerAddress.ensurePort(peer, 56000)
    val uri = runCatching { URI("udp://$endpoint") }.getOrNull() ?: return null
    if (uri.host == null || uri.port !in 1..65535 || uri.userInfo != null ||
        uri.rawAuthority != endpoint || uri.rawPath.isNotEmpty()) return null
    return copy(peer = endpoint, name = name.trim().ifBlank { PeerAddress.host(endpoint) })
}
