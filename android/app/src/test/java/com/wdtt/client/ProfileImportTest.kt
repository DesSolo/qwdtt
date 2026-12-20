package com.wdtt.client

import org.junit.Assert.*
import org.junit.Test
import java.util.Base64

class ProfileImportTest {
    @Test fun panelLinkPreservesEndpointAndDecodesFieldsOnce() {
        val link = "qwdtt://config?name=Test+%2B+1&peer=192.0.2.1%3A56222&hashes=&workers=9" +
            "&port=9005&pass=x%2By%26z%253F&dk=d%2Bk&raw=57000&direct=57001"
        val p = requireNotNull(SubscriptionImport.parsePayload(link)).profiles.single()
        assertEquals("Test + 1", p.name)
        assertEquals("192.0.2.1:56222", p.peer)
        assertEquals("x+y&z%3F", p.password)
        assertEquals(9005, p.listenPort)
        assertEquals("", p.vkHashes)
        assertEquals("d+k", p.diagKey)
    }

    @Test fun handlesLegacyAndDefaultPorts() {
        val p = ProfileLink.parse("wdtt://example.org:56100:56001:9001:test:hash")
        assertEquals("example.org:56100", p?.peer)
        assertEquals("hash", p?.vkHashes)
        assertEquals("example.org:56000", ProfileLink.parse("qwdtt://config?peer=example.org&pass=test")?.peer)
    }

    @Test fun rejectsMalformedEndpointsAndMissingSecrets() {
        for (fields in listOf("peer=example.org","peer=&pass=x","peer=host:0&pass=x",
            "peer=user@host&pass=x", "peer=host:65536&pass=x","peer=host&pass=x&port=0",
            "peer=host&workers=-1&pass=x", "peer=host&pass=%ZZ")) {
            assertNull(fields, SubscriptionImport.parsePayload("qwdtt://config?$fields"))
        }
        assertNull(SubscriptionImport.parsePayload("qwdtt://config-other?peer=example.org&pass=x"))
    }

    @Test fun importsSingleFileAndEncodedSubscription() {
        val file = """{"name":"Local","peer":"example.org:57001","password":"test","diagKey":"d"}"""
        assertEquals("d", SubscriptionImport.parsePayload(file)?.profiles?.single()?.diagKey)
        val sub = """{"subscriptionName":"Local","profiles":[$file,{"peer":"example.org","pass":"test"}]}"""
        val result = SubscriptionImport.parsePayload(Base64.getEncoder().encodeToString(sub.toByteArray()))
        assertEquals("Local", result?.subscriptionName)
        assertEquals(listOf("example.org:57001","example.org:56000"), result?.profiles?.map { it.peer })
    }

    @Test(expected = IllegalArgumentException::class)
    fun rejectsOversizedInput() {
        ByteArray(1024 * 1024 + 1).inputStream().readProfileText()
    }
}
