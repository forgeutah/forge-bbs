package dev.forgeut.bbs.app

import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import dev.forgeut.bbs.core.LiveState
import dev.forgeut.bbs.core.Mark
import dev.forgeut.bbs.core.ReadScope
import dev.forgeut.bbs.core.ThreadSummary
import dev.forgeut.bbs.kit.ago
import kotlinx.coroutines.launch

private fun Mark.glyph(): String = when (this) {
    Mark.NEW -> "●"
    Mark.ANSWERED -> "✓"
    Mark.QUESTION -> "?"
    Mark.SHOW -> "★"
    Mark.PLAIN -> "·"
}

private fun Mark.colour(): Color = when (this) {
    Mark.NEW -> Palette.Ember
    Mark.ANSWERED -> Palette.Green
    Mark.QUESTION -> Palette.Amber
    Mark.SHOW -> Palette.Cyan
    Mark.PLAIN -> Palette.Dim
}

/** One thread in a list. withBoard says which board it is on: yes in the feed, no on a board. */
@Composable
private fun ThreadRow(thread: ThreadSummary, withBoard: Boolean = false) {
    val nav = LocalNav.current
    ListRow(
        title = thread.title,
        onClick = { nav.go(Route.ToThread(thread.id)) },
        lead = thread.mark.glyph(),
        leadColor = thread.mark.colour(),
        meta = (if (withBoard) thread.board + " · " else "") + thread.meta,
        end = thread.createdAt.ago(),
        bold = thread.unread,
    )
}

/** How many members are here, and whether this app can tell. */
@Composable
private fun Presence() {
    val model = LocalModel.current
    val isLive = model.live == LiveState.LIVE
    Text(
        if (isLive) "● ${model.home?.online ?: 0u} here" else "● reconnecting",
        Modifier.padding(end = 12.dp),
        color = if (isLive) Palette.Green else Palette.Amber,
    )
}

/** The first tab: notifications, the member's boards, and their feed. */
@Composable
fun PostsScreen() {
    val model = LocalModel.current
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val boards by loaded(model.threadsRev) { it.boards() }
    val feed by loaded(model.threadsRev) { it.feed() }

    Screen("posts", actions = {
        Presence()
        TextButton(onClick = {
            scope.launch { if (model.ask { it.markRead(ReadScope.Feed) } != null) model.changed() }
        }) { Text("mark read") }
    }) {
        LazyColumn {
            item {
                val waiting = model.home?.noteUnread?.toInt() ?: 0
                ListRow(
                    "notifications",
                    onClick = { nav.go(Route.ToNotes) },
                    end = if (waiting > 0) "$waiting new" else "",
                    endColor = Palette.Ember,
                )
            }
            item { Dim("your boards", Modifier.padding(start = 16.dp, top = 12.dp)) }
            items(boards.orEmpty().filter { it.joined }, key = { "board-${it.id}" }) { board ->
                ListRow(
                    board.slug,
                    onClick = { nav.go(Route.ToBoard(board.slug)) },
                    end = if (board.unread > 0u) board.unread.toString() else "",
                    endColor = Palette.Ember,
                )
            }
            item { ListRow("all boards…", onClick = { nav.go(Route.ToBoards) }) }
            item { Dim("your feed", Modifier.padding(start = 16.dp, top = 12.dp)) }
            if (feed?.isEmpty() == true) {
                item { Empty("Nothing on your boards yet.", "See every board and join more.") }
            }
            items(feed.orEmpty(), key = { "thread-${it.id}" }) { ThreadRow(it, withBoard = true) }
        }
    }
}

@Composable
fun NotificationsScreen() {
    val model = LocalModel.current
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val notes by loaded(model.threadsRev) { it.notifications() }

    Screen("notifications", actions = {
        TextButton(
            enabled = (notes?.unread ?: 0u) > 0u,
            onClick = {
                scope.launch { if (model.ask { it.markRead(ReadScope.Notifications) } != null) model.changed() }
            },
        ) { Text("mark read") }
    }) {
        val rows = notes?.rows.orEmpty()
        LazyColumn {
            if (notes != null && rows.isEmpty()) {
                item { Empty("Nothing for you yet.", "Replies to what you write, and @mentions, show up here.") }
            }
            itemsIndexed(rows, key = { _, row -> row.threadId }) { index, row ->
                // The rows come grouped by board: say the board when it changes.
                if (index == 0 || rows[index - 1].board != row.board) {
                    Dim(row.board, Modifier.padding(start = 16.dp, top = 12.dp))
                }
                val fresh = row.unread > 0u
                ListRow(
                    row.title,
                    onClick = { nav.go(Route.ToThread(row.threadId)) },
                    lead = if (fresh) "●" else "·",
                    leadColor = if (fresh) Palette.Ember else Palette.Dim,
                    meta = row.summary,
                    end = row.at.ago(),
                    bold = fresh,
                )
            }
        }
    }
}

/** Every board, with a switch to join or leave it. */
@Composable
fun BoardsScreen() {
    val model = LocalModel.current
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val boards by loaded(model.threadsRev) { it.boards() }

    Screen("boards") {
        LazyColumn {
            items(boards.orEmpty(), key = { it.id }) { board ->
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Row(Modifier.weight(1f)) {
                        ListRow(
                            board.slug,
                            onClick = { nav.go(Route.ToBoard(board.slug)) },
                            meta = board.about + "\n" + board.members + if (board.members == 1u) " member" else " members",
                            bold = true,
                        )
                    }
                    Switch(
                        checked = board.joined,
                        modifier = Modifier.padding(end = 16.dp),
                        onCheckedChange = { joined ->
                            scope.launch {
                                if (model.ask { it.setJoined(board.slug, joined) } != null) model.changed()
                            }
                        },
                    )
                }
            }
        }
    }
}

@Composable
fun BoardScreen(slug: String) {
    val model = LocalModel.current
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val page by loaded(slug, model.threadsRev) { it.board(slug) }

    Screen(slug, actions = {
        page?.board?.let { board ->
            TextButton(onClick = {
                scope.launch {
                    if (model.ask { it.setJoined(slug, !board.joined) } != null) model.changed()
                }
            }) { Text(if (board.joined) "leave" else "join") }
        }
        TextButton(onClick = {
            scope.launch { if (model.ask { it.markRead(ReadScope.Board(slug)) } != null) model.changed() }
        }) { Text("mark read") }
        TextButton(onClick = { nav.go(Route.ToNewPost(slug)) }) { Text("+ post") }
    }) {
        LazyColumn {
            page?.let { loaded ->
                item { Dim(loaded.board.about, Modifier.padding(horizontal = 16.dp, vertical = 8.dp)) }
                if (loaded.threads.isEmpty()) item { Empty("No posts here yet.", "Start the first one.") }
                items(loaded.threads, key = { it.id }) { ThreadRow(it) }
            }
        }
    }
}
