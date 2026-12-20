package dev.forgeut.bbs.app

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.unit.dp
import dev.forgeut.bbs.core.Block
import dev.forgeut.bbs.core.Client
import dev.forgeut.bbs.core.Draft
import dev.forgeut.bbs.core.Post
import dev.forgeut.bbs.core.Span
import dev.forgeut.bbs.core.SpanKind
import dev.forgeut.bbs.core.ThreadKind
import dev.forgeut.bbs.core.ThreadPage
import dev.forgeut.bbs.kit.ago
import dev.forgeut.bbs.kit.forMember
import kotlinx.coroutines.launch

/** Replies nest as deep as people take them; the indent stops here. */
private const val DEEPEST = 6

/**
 * Spans as one run of text. A link opens in the browser; a mention opens
 * the person.
 */
fun annotated(spans: List<Span>, onMention: (String) -> Unit): AnnotatedString = buildAnnotatedString {
    for (span in spans) {
        when (span.kind) {
            SpanKind.TEXT -> append(span.text)
            SpanKind.LINK -> withLink(
                LinkAnnotation.Url(
                    span.target,
                    TextLinkStyles(SpanStyle(color = Palette.Cyan, textDecoration = TextDecoration.Underline)),
                ),
            ) { append(span.text) }
            SpanKind.MENTION -> withLink(
                LinkAnnotation.Clickable(
                    span.target,
                    TextLinkStyles(SpanStyle(color = Palette.Ember)),
                ) { onMention(span.target) },
            ) { append(span.text) }
        }
    }
}

/**
 * A post's body: text with its links and mentions, and blocks of code. The
 * server has already read it into these; nothing is parsed here.
 */
@Composable
fun BodyText(blocks: List<Block>) {
    val nav = LocalNav.current
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for (block in blocks) {
            if (block.code) {
                Text(
                    block.text,
                    Modifier
                        .clip(RoundedCornerShape(6.dp))
                        .background(Palette.Raised)
                        .horizontalScroll(rememberScrollState())
                        .padding(10.dp),
                    style = MaterialTheme.typography.bodySmall,
                )
            } else {
                Text(annotated(block.spans) { nav.go(Route.ToPerson(it)) })
            }
        }
    }
}

@Composable
fun ThreadScreen(id: Long) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var page by remember { mutableStateOf<ThreadPage?>(null) }
    var draft by rememberSaveable { mutableStateOf("") }
    // The reply being answered, or null to answer the post itself.
    var replyTo by remember { mutableStateOf<Post?>(null) }
    var sending by remember { mutableStateOf(false) }

    suspend fun load() {
        val first = page == null
        model.ask { it.thread(id) }?.let { page = it }
        // Asking for a thread reads it, which changes the counts elsewhere.
        if (first) model.refreshHome()
    }
    LaunchedEffect(id, model.threadsRev) { load() }

    fun act(post: Post, work: (Client, Long, Long) -> Unit) {
        scope.launch { if (model.ask { work(it, id, post.id) } != null) load() }
    }

    Screen(page?.thread?.board ?: "") {
        Column(Modifier.fillMaxSize()) {
            LazyColumn(Modifier.weight(1f)) {
                page?.let { loaded ->
                    item {
                        Column(Modifier.padding(16.dp)) {
                            Text(
                                loaded.thread.title,
                                style = MaterialTheme.typography.titleLarge,
                                fontWeight = FontWeight.Bold,
                            )
                            Dim(loaded.thread.board + " · " + loaded.thread.meta)
                        }
                    }
                    items(loaded.posts, key = { it.id }) { post ->
                        PostRow(
                            post, canAccept = loaded.canAccept,
                            onReply = { replyTo = if (post.opening) null else post },
                            onHelpful = { act(post) { client, thread, p -> client.toggleHelpful(thread, p) } },
                            onAnswer = { act(post) { client, thread, p -> client.toggleAnswer(thread, p) } },
                        )
                    }
                }
            }
            Column(Modifier.background(Palette.Panel).padding(10.dp)) {
                replyTo?.let { parent ->
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Dim("answering @${parent.author}")
                        TextButton(onClick = { replyTo = null }) { Text("✕") }
                    }
                }
                Row(verticalAlignment = Alignment.Bottom) {
                    OutlinedTextField(
                        draft, { draft = it }, Modifier.weight(1f),
                        maxLines = 6,
                        placeholder = { Text(if (replyTo == null) "reply to the post" else "reply") },
                    )
                    TextButton(
                        enabled = !sending && draft.isNotBlank(),
                        onClick = {
                            val (body, parent) = draft to replyTo?.id
                            sending = true
                            scope.launch {
                                if (model.ask { it.reply(id, parent, body) } != null) {
                                    draft = ""
                                    replyTo = null
                                    load()
                                }
                                sending = false
                            }
                        },
                    ) { Text("send") }
                }
            }
        }
    }
}

@Composable
private fun PostRow(post: Post, canAccept: Boolean, onReply: () -> Unit, onHelpful: () -> Unit, onAnswer: () -> Unit) {
    val nav = LocalNav.current
    val indent = minOf(post.depth.toInt(), DEEPEST) * 12
    Column(
        Modifier.fillMaxWidth().padding(start = (16 + indent).dp, end = 16.dp, top = 8.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            TextButton(onClick = { nav.go(Route.ToPerson(post.author)) }) {
                Text("@" + post.author, fontWeight = FontWeight.Bold)
            }
            Dim(post.createdAt.ago())
            if (post.answer) Text("✓ answer", color = Palette.Green, style = MaterialTheme.typography.bodySmall)
            if (post.helpful > 0u) Dim("+${post.helpful} helpful")
        }
        BodyText(post.blocks)
        Row {
            TextButton(onClick = onReply) { Text("reply", color = Palette.Dim) }
            if (!post.mine) {
                TextButton(onClick = onHelpful) {
                    Text(if (post.markedByMe) "helpful ✓" else "helpful", color = Palette.Dim)
                }
            }
            if (canAccept && !post.opening) {
                TextButton(onClick = onAnswer) {
                    Text(if (post.answer) "not the answer" else "accept", color = Palette.Dim)
                }
            }
        }
    }
}

/** Starting a post on a board, from nothing or from a draft made of chat. */
@Composable
fun NewPostScreen(board: String, from: Draft?) {
    val model = LocalModel.current
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    var title by rememberSaveable { mutableStateOf(from?.title ?: "") }
    var text by rememberSaveable { mutableStateOf(from?.body ?: "") }
    var kind by rememberSaveable { mutableStateOf(ThreadKind.DISCUSSION) }
    var problem by remember { mutableStateOf<String?>(null) }
    var sending by remember { mutableStateOf(false) }

    Screen("new post in $board", actions = {
        TextButton(
            enabled = !sending,
            onClick = {
                sending = true
                scope.launch {
                    try {
                        model.attempt { it.createThread(board, title, kind, text) }
                        model.changed()
                        nav.back()
                    } catch (e: Exception) {
                        problem = e.forMember()
                    }
                    sending = false
                }
            },
        ) { Text("post") }
    }) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            OutlinedTextField(title, { title = it }, Modifier.fillMaxWidth(), singleLine = true, label = { Text("title") })
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for ((each, label) in listOf(
                    ThreadKind.DISCUSSION to "discussion",
                    ThreadKind.QUESTION to "question",
                    ThreadKind.SHOW to "show",
                )) {
                    FilterChip(selected = kind == each, onClick = { kind = each }, label = { Text(label) })
                }
            }
            OutlinedTextField(
                text, { text = it }, Modifier.fillMaxWidth(),
                minLines = 6,
                label = { Text("what is on your mind? ``` fences code.") },
            )
            problem?.let { Text(it, color = Palette.Amber) }
        }
    }
}
