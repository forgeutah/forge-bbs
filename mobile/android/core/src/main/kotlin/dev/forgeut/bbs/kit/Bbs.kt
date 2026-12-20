package dev.forgeut.bbs.kit

import dev.forgeut.bbs.core.BbsException
import dev.forgeut.bbs.core.Client
import dev.forgeut.bbs.core.Config
import dev.forgeut.bbs.core.LiveEvent
import dev.forgeut.bbs.core.LiveListener
import dev.forgeut.bbs.core.LiveState
import dev.forgeut.bbs.core.describe
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.buffer
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.withContext

/**
 * A signed-in member's connection to the BBS, as Kotlin wants it.
 *
 * The core's [Client] blocks until the server answers. This runs each call
 * off the main thread:
 *
 *     val feed = bbs.call { it.feed() }
 *
 * What it throws is a [BbsException]. Show the member [forMember].
 */
class Bbs(val session: Session) {
    /** Throws [BbsException.Config] for an address or credential that cannot be used. */
    private val client = Client(Config(session.baseUrl, session.credential(), USER_AGENT))

    /** Runs one or more calls on the core's client, off the main thread. */
    suspend fun <T> call(work: (Client) -> T): T = withContext(Dispatchers.IO) { work(client) }

    /**
     * The live event stream. It connects when collected, reconnects by
     * itself, and stops when the collector does. While it runs the member
     * counts as here.
     */
    fun events(): Flow<LiveSignal> = callbackFlow {
        val watch = client.watch(object : LiveListener {
            override fun onEvent(event: LiveEvent) {
                trySend(LiveSignal.Event(event))
            }

            override fun onState(state: LiveState) {
                trySend(LiveSignal.State(state))
            }
        })
        awaitClose { watch.stop() }
    }.buffer(64, BufferOverflow.DROP_OLDEST)

    private companion object {
        const val USER_AGENT = "forge-bbs-android/0.1.0"
    }
}

/** One thing the live stream said: something changed, or the connection did. */
sealed interface LiveSignal {
    data class Event(val event: LiveEvent) : LiveSignal
    data class State(val state: LiveState) : LiveSignal
}

/**
 * What to tell the member about this error. For the BBS's own errors the
 * words come from the core; `message` would give the error's name instead.
 */
fun Throwable.forMember(): String =
    if (this is BbsException) describe(this) else (message ?: "Something went wrong.")

/** A Unix time from the server as "now", "5m", "2h", "3d" or "2w". */
fun Long.ago(): String = dev.forgeut.bbs.core.ago(this, System.currentTimeMillis() / 1000)
