package dev.forgeut.bbs.app

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import dev.forgeut.bbs.core.ChatMessage
import dev.forgeut.bbs.core.Room
import dev.forgeut.bbs.kit.ago
import kotlinx.coroutines.launch

/** The member's rooms: the lobby, and one for each board they have joined. */
@Composable
fun RoomsScreen() {
    val model = LocalModel.current
    val nav = LocalNav.current
    // Joining a board adds a room; someone arriving changes who is here.
    val rooms by loaded(model.threadsRev, model.peopleRev) { it.rooms() }

    Screen("chat") {
        LazyColumn {
            items(rooms?.rooms.orEmpty(), key = { it.key }) { room ->
                ListRow("# " + room.label, onClick = { nav.go(Route.ToRoom(room)) })
            }
            item {
                Dim(
                    "Rooms come with boards. Chat is kept for seven days.",
                    Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
                )
            }
            val online = rooms?.online.orEmpty()
            if (online.isNotEmpty()) {
                item { Dim("here now", Modifier.padding(start = 16.dp, top = 12.dp)) }
                items(online, key = { "here-$it" }) { handle ->
                    ListRow("@$handle", onClick = { nav.go(Route.ToPerson(handle)) }, lead = "●", leadColor = Palette.Green)
                }
            }
        }
    }
}

@Composable
fun RoomScreen(room: Room) {
    val model = LocalModel.current
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val messages = remember(room.key) { mutableStateListOf<ChatMessage>() }
    var draft by rememberSaveable { mutableStateOf("") }
    var sending by remember { mutableStateOf(false) }
    // Picking messages to make a post from.
    var picking by remember { mutableStateOf(false) }
    val picked = remember { mutableStateListOf<Long>() }
    val list = rememberLazyListState()

    fun add(new: List<ChatMessage>) {
        val have = messages.map { it.id }.toSet()
        messages.addAll(new.filter { it.id !in have })
        messages.sortBy { it.id }
    }

    // Loads the room, or once it is loaded only what is newer.
    LaunchedEffect(room.key, model.chatRev(room.key)) {
        val after = messages.lastOrNull()?.id
        model.ask { it.chat(room.name, after) }?.let { add(it.messages) }
    }
    LaunchedEffect(messages.lastOrNull()?.id) {
        if (messages.isNotEmpty()) list.animateScrollToItem(messages.lastIndex)
    }

    Screen("# " + room.label, actions = {
        if (picking) {
            TextButton(onClick = { picking = false; picked.clear() }) { Text("cancel") }
            TextButton(
                enabled = picked.isNotEmpty(),
                onClick = {
                    val ids = picked.toList()
                    scope.launch {
                        model.ask { it.chatDraft(room.name, ids) }?.let { made ->
                            picking = false
                            picked.clear()
                            nav.go(Route.ToNewPost(made.board, made))
                        }
                    }
                },
            ) { Text("make a post") }
        } else {
            TextButton(onClick = { picking = true }) { Text("select") }
        }
    }) {
        Column(Modifier.fillMaxSize()) {
            LazyColumn(Modifier.weight(1f), state = list) {
                items(messages, key = { it.id }) { message ->
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .then(
                                if (picking) {
                                    Modifier.clickable {
                                        if (!picked.remove(message.id)) picked.add(message.id)
                                    }
                                } else {
                                    Modifier
                                },
                            )
                            .padding(horizontal = 16.dp, vertical = 5.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        if (picking) Text(if (message.id in picked) "◉" else "○", color = Palette.Ember)
                        Text(
                            buildAnnotatedString {
                                withStyle(SpanStyle(color = if (message.mine) Palette.Dim else Palette.Ember)) {
                                    append("@" + message.author + " ")
                                }
                                append(annotated(message.spans) { nav.go(Route.ToPerson(it)) })
                            },
                            Modifier.weight(1f),
                        )
                        Dim(message.createdAt.ago())
                    }
                }
            }
            Row(Modifier.background(Palette.Panel).padding(10.dp), verticalAlignment = Alignment.CenterVertically) {
                OutlinedTextField(
                    draft, { draft = it }, Modifier.weight(1f),
                    singleLine = true,
                    placeholder = { Text("say something in ${room.label}") },
                )
                TextButton(
                    enabled = !sending && draft.isNotBlank(),
                    onClick = {
                        val body = draft
                        sending = true
                        scope.launch {
                            model.ask { it.say(room.name, body) }?.let { sent ->
                                draft = ""
                                add(listOf(sent))
                            }
                            sending = false
                        }
                    },
                ) { Text("send") }
            }
        }
    }
}
