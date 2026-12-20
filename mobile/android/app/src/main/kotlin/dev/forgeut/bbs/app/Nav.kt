package dev.forgeut.bbs.app

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.SnapshotStateList
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.viewmodel.compose.viewModel
import dev.forgeut.bbs.core.Client
import dev.forgeut.bbs.core.Draft
import dev.forgeut.bbs.core.Room

/**
 * Where a tap can lead. Every tab understands all of them, so an @handle
 * in a post opens the person from anywhere.
 */
sealed interface Route {
    data object ToBoards : Route
    data object ToNotes : Route
    data object ToProfile : Route
    data class ToBoard(val slug: String) : Route
    data class ToThread(val id: Long) : Route
    data class ToPerson(val handle: String) : Route
    data class ToRoom(val room: Room) : Route
    data class ToNewPost(val board: String, val draft: Draft? = null) : Route
}

enum class Tab(val label: String, val glyph: String) {
    POSTS("posts", "▤"),
    CHAT("chat", "≋"),
    PEOPLE("people", "@"),
}

/** The screens on top of a tab's first one. */
class Nav(private val stack: SnapshotStateList<Route>) {
    val canGoBack: Boolean get() = stack.isNotEmpty()
    fun go(route: Route) {
        stack.add(route)
    }

    fun back() {
        stack.removeLastOrNull()
    }
}

val LocalNav = staticCompositionLocalOf<Nav> { error("no Nav here") }
val LocalModel = staticCompositionLocalOf<AppModel> { error("no AppModel here") }

/**
 * Loads something for a screen, and again whenever a key changes: pass the
 * model's revision that covers it. What was loaded stays on screen while
 * the next load runs, and if that fails.
 */
@Composable
fun <T : Any> loaded(vararg keys: Any?, work: (Client) -> T): State<T?> {
    val model = LocalModel.current
    val state = remember { mutableStateOf<T?>(null) }
    LaunchedEffect(*keys) {
        model.ask(work)?.let { state.value = it }
    }
    return state
}

/** The whole app. */
@Composable
fun App() {
    val model: AppModel = viewModel()
    LifecycleEventEffect(Lifecycle.Event.ON_START) { model.setActive(true) }
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) { model.setActive(false) }

    CompositionLocalProvider(LocalModel provides model) {
        when (model.phase) {
            Phase.LAUNCHING -> Scaffold { padding ->
                Box(Modifier.fillMaxSize().padding(padding), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator()
                }
            }
            Phase.UNREACHABLE -> Scaffold { padding ->
                Column(
                    Modifier.fillMaxSize().padding(padding).padding(24.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Text(model.unreachable)
                    Button(onClick = model::retry) { Text("Try again") }
                    TextButton(onClick = model::signOut) { Text("Sign in again") }
                }
            }
            Phase.SIGNED_OUT -> Scaffold { padding ->
                Box(Modifier.padding(padding).imePadding()) { SignInScreen() }
            }
            Phase.WELCOME -> Scaffold { padding ->
                CompositionLocalProvider(LocalNav provides Nav(remember { mutableStateListOf() })) {
                    Box(Modifier.padding(padding).imePadding()) { ProfileScreen(first = true) }
                }
            }
            Phase.READY -> Tabs()
        }
        model.problem?.let { problem ->
            AlertDialog(
                onDismissRequest = { model.problem = null },
                confirmButton = { TextButton(onClick = { model.problem = null }) { Text("OK") } },
                text = { Text(problem) },
            )
        }
    }
}

@Composable
private fun Tabs() {
    val model = LocalModel.current
    var tab by rememberSaveable { mutableStateOf(Tab.POSTS) }
    // Each tab keeps its own place.
    val stacks = remember { Tab.entries.associateWith { mutableStateListOf<Route>() } }
    val nav = Nav(stacks.getValue(tab))
    BackHandler(enabled = nav.canGoBack) { nav.back() }

    Scaffold(
        bottomBar = {
            NavigationBar {
                Tab.entries.forEach { each ->
                    val waiting = if (each == Tab.POSTS) model.home?.noteUnread?.toInt() ?: 0 else 0
                    NavigationBarItem(
                        selected = each == tab,
                        // A second tap on the tab you are on goes back to its start.
                        onClick = { if (each == tab) stacks.getValue(each).clear() else tab = each },
                        icon = { Text(each.glyph) },
                        label = { Text(if (waiting > 0) "${each.label} ($waiting)" else each.label) },
                    )
                }
            }
        },
    ) { padding ->
        CompositionLocalProvider(LocalNav provides nav) {
            Box(Modifier.fillMaxSize().padding(padding).consumeWindowInsets(padding).imePadding()) {
                when (val top = stacks.getValue(tab).lastOrNull()) {
                    null -> when (tab) {
                        Tab.POSTS -> PostsScreen()
                        Tab.CHAT -> RoomsScreen()
                        Tab.PEOPLE -> PeopleScreen()
                    }
                    Route.ToBoards -> BoardsScreen()
                    Route.ToNotes -> NotificationsScreen()
                    Route.ToProfile -> ProfileScreen(first = false)
                    is Route.ToBoard -> BoardScreen(top.slug)
                    is Route.ToThread -> ThreadScreen(top.id)
                    is Route.ToPerson -> PersonScreen(top.handle)
                    is Route.ToRoom -> RoomScreen(top.room)
                    is Route.ToNewPost -> NewPostScreen(top.board, top.draft)
                }
            }
        }
    }
}
