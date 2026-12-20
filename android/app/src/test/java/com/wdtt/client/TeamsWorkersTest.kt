package com.wdtt.client

import org.junit.Assert.assertEquals
import org.junit.Test

class TeamsWorkersTest {
    @Test
    fun roundsToWholeGroupsWithinLimits() {
        assertEquals(9, SettingsStore.teamsWorkers(0))
        assertEquals(9, SettingsStore.teamsWorkers(10))
        assertEquals(36, SettingsStore.teamsWorkers(36))
        assertEquals(54, SettingsStore.teamsWorkers(162))
    }

    @Test
    fun manualCallsOverrideProfileUntilReset() {
        for (calls in 1..6) assertEquals(calls * 9, SettingsStore.teamsWorkers(36, calls))
        assertEquals(9, SettingsStore.teamsWorkers(36, 0))
        assertEquals(54, SettingsStore.teamsWorkers(36, 7))
        assertEquals(36, SettingsStore.teamsWorkers(36, null))
    }

    @Test
    fun limitDoesNotDependOnHashes() {
        assertEquals(54, SettingsStore.maxWorkers(accountMode = false, hashCount = 6, teams = true))
        assertEquals(54, SettingsStore.maxWorkers(accountMode = true, hashCount = 1, teams = true))
        assertEquals(162, SettingsStore.maxWorkers(accountMode = false, hashCount = 6))
    }
}
