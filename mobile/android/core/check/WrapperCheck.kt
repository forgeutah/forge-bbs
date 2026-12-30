// A check of the Kotlin wrapper that runs on this machine's JVM, against a
// real forge-bbs in dev mode: ../../../scripts/test-android.sh runs it. It
// needs no Android SDK, because Bbs.kt and Session.kt have no Android in
// them. It is not part of the Gradle build.

import dev.forgeut.bbs.core.BbsException
import dev.forgeut.bbs.core.LiveEvent
import dev.forgeut.bbs.core.LiveState
import dev.forgeut.bbs.core.Mark
import dev.forgeut.bbs.core.ReadScope
import dev.forgeut.bbs.core.ThreadKind
import dev.forgeut.bbs.core.sessionCookieName
import dev.forgeut.bbs.core.signInFinished
import dev.forgeut.bbs.core.signInUrl
import dev.forgeut.bbs.kit.Bbs
import dev.forgeut.bbs.kit.LiveSignal
import dev.forgeut.bbs.kit.Session
import dev.forgeut.bbs.kit.ago
import dev.forgeut.bbs.kit.forMember
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.onEach
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout

fun main(): Unit = runBlocking {
    val base = System.getenv("FORGE_BBS_TEST_URL")
    check(signInUrl("https://bbs.forgeut.dev") == "https://bbs.forgeut.dev/api/v1/me")
    check(signInFinished("https://bbs.forgeut.dev", "https://bbs.forgeut.dev/api/v1/me"))
    check(sessionCookieName() == "forge_session")
    try {
        Bbs(Session("http://bbs.forgeut.dev", Session.Secret.ProxySession("abc")))
        error("a session in the clear was accepted")
    } catch (e: BbsException.Config) {
        check(e.forMember() == "A session is only sent over https://.") { e.forMember() }
    }
    check(BbsException.SignedOut().forMember() == "You are signed out.")

    val listener = Bbs(Session(base, Session.Secret.Dev("kt-listener")))
    val speaker = Bbs(Session(base, Session.Secret.Dev("kt-speaker")))
    val home = listener.call { it.home() }
    check(home.member.handle == "kt-listener" && home.rooms.first().name == "lobby" && home.noteUnread == 0u)

    try {
        listener.call { it.board("nope") }
        error("an unknown board was found")
    } catch (e: BbsException.NotFound) {
        check(e.forMember() == "There is no board called nope.") { e.forMember() }
    }

    val states = mutableListOf<LiveState>()
    val heard = withTimeout(10_000) {
        listener.events().onEach { signal ->
            if (signal is LiveSignal.State) {
                states += signal.state
                if (signal.state == LiveState.LIVE) {
                    launch { speaker.call { it.say("lobby", "hello from kotlin") } }
                }
            }
        }.first { it is LiveSignal.Event && it.event is LiveEvent.Chat }
    }
    check(heard == LiveSignal.Event(LiveEvent.Chat("lobby", false))) { heard.toString() }
    check(states == listOf(LiveState.CONNECTING, LiveState.LIVE)) { states.toString() }

    val id = speaker.call { it.createThread("general", "From Kotlin", ThreadKind.QUESTION, "does it work?") }
    val feed = listener.call { it.feed() }
    check(feed.first().id == id && feed.first().mark == Mark.NEW && feed.first().createdAt.ago() == "now")
    listener.call { it.markRead(ReadScope.All) }
    check(listener.call { it.feed() }.none { it.unread })
    println("kotlin wrapper: ok")
    kotlin.system.exitProcess(0)
}
