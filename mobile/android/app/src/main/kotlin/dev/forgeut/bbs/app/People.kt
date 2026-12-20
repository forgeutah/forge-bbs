package dev.forgeut.bbs.app

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import dev.forgeut.bbs.core.People
import dev.forgeut.bbs.core.ProfileEdit
import dev.forgeut.bbs.kit.forMember
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** The directory: everyone, or whoever matches a skill, name or handle. */
@Composable
fun PeopleScreen() {
    val model = LocalModel.current
    val nav = LocalNav.current
    var query by rememberSaveable { mutableStateOf("") }
    var people by remember { mutableStateOf<People?>(null) }

    LaunchedEffect(query, model.peopleRev) {
        // Wait for a pause in the typing.
        delay(250)
        model.ask { it.people(query) }?.let { people = it }
    }

    Screen("people", actions = {
        TextButton(onClick = { nav.go(Route.ToProfile) }) { Text("@" + (model.home?.member?.handle ?: "me")) }
    }) {
        Column {
            OutlinedTextField(
                query, { query = it },
                Modifier.fillMaxWidth().padding(horizontal = 16.dp),
                singleLine = true,
                placeholder = { Text("skill, name or handle") },
            )
            LazyColumn {
                people?.let { found ->
                    if (found.query.isEmpty() && found.learning.isNotEmpty()) {
                        item {
                            Dim(
                                "You are learning ${found.learning.joinToString(", ")}: " +
                                    "${found.helpers} can help, ${found.mentors} would mentor.",
                                Modifier.padding(16.dp),
                            )
                        }
                    }
                    if (found.people.isEmpty()) item { Empty("Nobody matches.", "Try a skill, a name or a handle.") }
                    items(found.people, key = { it.id }) { member ->
                        ListRow(
                            "@" + member.handle,
                            onClick = { nav.go(Route.ToPerson(member.handle)) },
                            lead = if (member.online) "●" else null,
                            leadColor = Palette.Green,
                            meta = listOf(member.name, member.helps.joinToString(", "))
                                .filter { it.isNotEmpty() }.joinToString("\n"),
                            end = member.openTo,
                            bold = true,
                        )
                    }
                }
            }
        }
    }
}

@Composable
fun PersonScreen(handle: String) {
    val model = LocalModel.current
    val nav = LocalNav.current
    val page by loaded(handle, model.peopleRev) { it.person(handle) }

    Screen("@$handle") {
        page?.let { loaded ->
            val member = loaded.member
            Column(Modifier.verticalScroll(rememberScrollState()).padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Column {
                    Text("@" + member.handle, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                    Dim(member.name + if (member.online) " · here now" else "")
                }
                Field("can help with", member.helps.joinToString(", "))
                Field("is learning", member.learning.joinToString(", "))
                Field("open to", member.openTo)
                Field("boards", loaded.stats.boards.joinToString(", "))
                Field("lately", "${loaded.stats.threads} posts · ${loaded.stats.posts} messages · ${loaded.stats.helpful} helpful")
                if (loaded.isMe) TextButton(onClick = { nav.go(Route.ToProfile) }) { Text("edit your profile") }
            }
        }
    }
}

@Composable
private fun Field(name: String, value: String) {
    Column {
        Dim(name)
        Text(value.ifEmpty { "—" })
    }
}

/**
 * The member's own profile. `first` is the welcome step a new member sees
 * once: the same form, with a way past it.
 */
@Composable
fun ProfileScreen(first: Boolean) {
    val model = LocalModel.current
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val me = model.home?.member
    var handle by rememberSaveable { mutableStateOf(me?.handle ?: "") }
    var helps by rememberSaveable { mutableStateOf(me?.helps?.joinToString(", ") ?: "") }
    var learning by rememberSaveable { mutableStateOf(me?.learning?.joinToString(", ") ?: "") }
    var mentor by rememberSaveable { mutableStateOf(me?.openMentor ?: false) }
    var pair by rememberSaveable { mutableStateOf(me?.openPair ?: false) }
    var talk by rememberSaveable { mutableStateOf(me?.openTalk ?: false) }
    var problem by remember { mutableStateOf<String?>(null) }
    var saving by remember { mutableStateOf(false) }

    Screen(if (first) "welcome" else "your profile", actions = {
        if (first) TextButton(onClick = model::skipWelcome) { Text("skip") }
        TextButton(
            enabled = !saving,
            onClick = {
                saving = true
                scope.launch {
                    try {
                        val edit = ProfileEdit(handle, helps, learning, mentor, pair, talk)
                        model.attempt { it.saveProfile(edit) }
                        if (first) {
                            model.finishedWelcome()
                        } else {
                            model.refreshHome()
                            nav.back()
                        }
                    } catch (e: Exception) {
                        problem = e.forMember()
                    }
                    saving = false
                }
            },
        ) { Text("save") }
    }) {
        Column(
            Modifier.verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (first) {
                Text("Welcome to forge-bbs.", style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                Dim(
                    "Say what you can help with and what you are learning, so people can find you. " +
                        "You are in general already.",
                )
            }
            OutlinedTextField(handle, { handle = it }, Modifier.fillMaxWidth(), singleLine = true, label = { Text("handle") })
            OutlinedTextField(helps, { helps = it }, Modifier.fillMaxWidth(), singleLine = true, label = { Text("can help with: go, sqlite, …") })
            OutlinedTextField(learning, { learning = it }, Modifier.fillMaxWidth(), singleLine = true, label = { Text("learning: rust, …") })
            Dim("open to")
            OpenTo("mentoring", mentor) { mentor = it }
            OpenTo("pairing", pair) { pair = it }
            OpenTo("giving a talk", talk) { talk = it }
            problem?.let { Text(it, color = Palette.Amber) }
            if (!first) {
                TextButton(onClick = model::signOut) { Text("sign out of this device", color = Palette.Flame) }
                Dim("This forgets you here. To end your session everywhere, sign out at auth.forgeut.dev.")
            }
        }
    }
}

@Composable
private fun OpenTo(label: String, on: Boolean, set: (Boolean) -> Unit) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Text(label, Modifier.weight(1f))
        Switch(checked = on, onCheckedChange = set)
    }
}
