package dev.forgeut.bbs.app

import android.app.Application
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import dev.forgeut.bbs.core.BbsException
import dev.forgeut.bbs.core.Client
import dev.forgeut.bbs.core.Home
import dev.forgeut.bbs.core.LiveEvent
import dev.forgeut.bbs.core.LiveState
import dev.forgeut.bbs.kit.Bbs
import dev.forgeut.bbs.kit.LiveSignal
import dev.forgeut.bbs.kit.Session
import dev.forgeut.bbs.kit.SessionStore
import dev.forgeut.bbs.kit.forMember
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

enum class Phase {
    /** Finding out whether a stored session still works. */
    LAUNCHING,

    /**
     * There is a stored session, and the server could not be asked about
     * it. Not the same as signed out: try again.
     */
    UNREACHABLE,
    SIGNED_OUT,

    /** Signed in, profile never saved: the welcome step. */
    WELCOME,
    READY,
}

/**
 * What the whole app knows: whether the member is signed in, who they are,
 * and that something changed. Each screen loads its own content and loads
 * it again when a number here moves.
 */
class AppModel(app: Application) : AndroidViewModel(app) {
    var phase by mutableStateOf(Phase.LAUNCHING)
        private set
    var home by mutableStateOf<Home?>(null)
        private set
    var live by mutableStateOf(LiveState.CONNECTING)
        private set

    /** Why the server could not be reached, while [phase] is UNREACHABLE. */
    var unreachable by mutableStateOf("")
        private set

    /** Something to tell the member, shown as a dialog until dismissed. */
    var problem by mutableStateOf<String?>(null)

    // These move when something of the kind changed. Screens reload on them.
    var threadsRev by mutableIntStateOf(0)
        private set
    var peopleRev by mutableIntStateOf(0)
        private set
    private val chatRevs = mutableStateMapOf<String, Int>()

    /** The address the member last signed in to, to offer again. */
    var lastServer by mutableStateOf<String?>(null)
        private set

    private val store = SessionStore(app)
    private var bbs: Bbs? = null
    private var listening: Job? = null
    private var skippedWelcome = false

    init {
        start()
    }

    /** Picks up where the last launch left off. */
    private fun start() {
        viewModelScope.launch {
            val session = withContext(Dispatchers.IO) { store.load() }
            if (session == null) {
                phase = Phase.SIGNED_OUT
                return@launch
            }
            lastServer = session.baseUrl
            val problem = enter(session, remember = false)
            if (problem != null && phase == Phase.LAUNCHING) {
                unreachable = problem
                phase = Phase.UNREACHABLE
            }
        }
    }

    /** Asks again about the stored session, from the unreachable screen. */
    fun retry() {
        phase = Phase.LAUNCHING
        start()
    }

    fun chatRev(room: String): Int = chatRevs[room] ?: 0

    // ------------------------------------------------------------ sign-in

    /** Signs in with a new session. Returns what went wrong, if anything. */
    suspend fun signIn(session: Session): String? = enter(session, remember = true)

    private suspend fun enter(session: Session, remember: Boolean): String? {
        try {
            val opened = Bbs(session)
            val loaded = opened.call { it.home() }
            if (remember) withContext(Dispatchers.IO) { store.save(session) }
            bbs = opened
            home = loaded
            lastServer = session.baseUrl
            phase = if (loaded.onboarded || skippedWelcome) Phase.READY else Phase.WELCOME
            listen()
            return null
        } catch (e: CancellationException) {
            throw e
        } catch (e: BbsException.SignedOut) {
            signedOut()
            return "That sign-in did not take. Try again."
        } catch (e: Exception) {
            // Not reachable is not signed out: a stored session is kept.
            return e.forMember()
        }
    }

    /** Forgets the session on this device. */
    fun signOut() = signedOut()

    private fun signedOut() {
        listening?.cancel()
        listening = null
        store.clear()
        bbs = null
        home = null
        phase = Phase.SIGNED_OUT
    }

    fun skipWelcome() {
        skippedWelcome = true
        phase = Phase.READY
    }

    suspend fun finishedWelcome() {
        refreshHome()
        phase = Phase.READY
    }

    // -------------------------------------------------------------- calls

    /**
     * Runs calls on the BBS and returns what they answer, or null when
     * they fail, having said why in [problem].
     */
    suspend fun <T : Any> ask(work: (Client) -> T): T? = try {
        attempt(work)
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        problem = e.forMember()
        null
    }

    /**
     * Runs calls on the BBS and throws what goes wrong, for a form that
     * shows it beside what was typed.
     */
    suspend fun <T> attempt(work: (Client) -> T): T {
        val open = bbs ?: throw BbsException.SignedOut()
        try {
            return open.call(work)
        } catch (e: BbsException.SignedOut) {
            signedOut()
            throw e
        }
    }

    suspend fun refreshHome() {
        ask { it.home() }?.let { home = it }
    }

    // --------------------------------------------------------------- live

    /**
     * The app came to the front or left it. In the background nothing
     * listens, and the member stops counting as here.
     */
    fun setActive(active: Boolean) {
        if (phase != Phase.READY && phase != Phase.WELCOME) return
        if (active) {
            if (listening != null) return
            listen()
            reloadEverything()
            viewModelScope.launch { refreshHome() }
        } else {
            listening?.cancel()
            listening = null
        }
    }

    private fun listen() {
        val open = bbs ?: return
        listening?.cancel()
        listening = viewModelScope.launch {
            var wasLive = false
            open.events().collect { signal ->
                when (signal) {
                    is LiveSignal.State -> {
                        if (signal.state == LiveState.SIGNED_OUT) {
                            signedOut()
                            return@collect
                        }
                        live = signal.state
                        if (signal.state == LiveState.LIVE) {
                            // Back after a gap: anything may have happened.
                            if (wasLive) reloadEverything()
                            wasLive = true
                        }
                    }
                    is LiveSignal.Event -> onEvent(signal.event)
                }
            }
        }
    }

    private fun onEvent(event: LiveEvent) {
        when (event) {
            is LiveEvent.Chat -> chatRevs[event.room] = chatRev(event.room) + 1
            is LiveEvent.Thread -> {
                threadsRev++
                viewModelScope.launch { refreshHome() }
            }
            is LiveEvent.Presence -> {
                peopleRev++
                viewModelScope.launch { refreshHome() }
            }
            is LiveEvent.Profile -> {
                peopleRev++
                if (event.mine) viewModelScope.launch { refreshHome() }
            }
        }
    }

    private fun reloadEverything() {
        threadsRev++
        peopleRev++
        chatRevs.keys.toList().forEach { chatRevs[it] = chatRev(it) + 1 }
    }

    /**
     * Something this device did that every list should show at once,
     * without waiting for the event to come back round.
     */
    fun changed() {
        threadsRev++
        viewModelScope.launch { refreshHome() }
    }
}
