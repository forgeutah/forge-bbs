package dev.forgeut.bbs.app

import android.annotation.SuppressLint
import android.graphics.Bitmap
import android.webkit.CookieManager
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import dev.forgeut.bbs.core.sessionCookieName
import dev.forgeut.bbs.core.signInFinished
import dev.forgeut.bbs.core.signInUrl
import dev.forgeut.bbs.kit.Session
import dev.forgeut.bbs.kit.forMember
import kotlinx.coroutines.launch

/**
 * Signing in is forge-proxy's: the member does it in a web view, with
 * Slack, and the app keeps the session the proxy gives the web view. See
 * `session.rs` in the core for the whole of it.
 */
@Composable
fun SignInScreen() {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var server by rememberSaveable { mutableStateOf(model.lastServer ?: "https://bbs.forgeut.dev") }
    var devName by rememberSaveable { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var problem by remember { mutableStateOf<String?>(null) }
    // The address being signed in to in the web view, with where to start.
    var web by remember { mutableStateOf<Pair<String, String>?>(null) }

    // A plain http address can only be a server in dev mode, which takes a
    // name and no sign-in.
    val isDev = server.trim().startsWith("http://", ignoreCase = true)

    fun enter(session: Session) {
        busy = true
        scope.launch {
            problem = model.signIn(session)
            busy = false
        }
    }

    web?.let { (base, start) ->
        WebSignIn(base, start, onCancel = { web = null }) { value ->
            web = null
            if (value != null) {
                enter(Session(base, Session.Secret.ProxySession(value)))
            } else {
                problem = "Signing in finished without a session. Try again."
            }
        }
        return
    }

    Column(
        Modifier.fillMaxSize().padding(24.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp, alignment = androidx.compose.ui.Alignment.CenterVertically),
    ) {
        Text(
            "forge-bbs",
            color = Palette.Ember,
            style = MaterialTheme.typography.headlineLarge,
            fontWeight = FontWeight.Bold,
        )
        Dim("The Forge Utah community BBS: posts, chat and people.")
        OutlinedTextField(server, { server = it }, Modifier.fillMaxWidth(), singleLine = true, label = { Text("server") })
        if (isDev) {
            OutlinedTextField(
                devName, { devName = it }, Modifier.fillMaxWidth(),
                singleLine = true, label = { Text("sign in as (dev mode)") },
            )
        }
        Button(
            enabled = !busy && (!isDev || devName.isNotBlank()),
            modifier = Modifier.fillMaxWidth(),
            onClick = {
                problem = null
                val base = server.trim()
                if (isDev) {
                    enter(Session(base, Session.Secret.Dev(devName)))
                } else {
                    try {
                        web = base to signInUrl(base)
                    } catch (e: Exception) {
                        problem = e.forMember()
                    }
                }
            },
        ) { Text(if (isDev) "Sign in" else "Sign in with Slack") }
        if (busy) CircularProgressIndicator()
        problem?.let { Text(it, color = Palette.Amber, style = MaterialTheme.typography.bodySmall) }
        Dim("Also at ssh bbs.forgeut.dev")
    }
}

/**
 * A web view that walks through forge-proxy's sign-in and reports the
 * session cookie it ends up with, or null if there is none.
 */
@SuppressLint("SetJavaScriptEnabled") // Slack's sign-in pages need it.
@Composable
private fun WebSignIn(base: String, start: String, onCancel: () -> Unit, done: (String?) -> Unit) {
    BackHandler(onBack = onCancel)
    Column(Modifier.fillMaxSize()) {
        TextButton(onClick = onCancel) { Text("‹ cancel") }
        AndroidView(
            modifier = Modifier.fillMaxSize(),
            factory = { context ->
                val cookies = CookieManager.getInstance()
                // Start from nothing, so the session found at the end is
                // the one this sign-in made.
                cookies.removeAllCookies(null)
                WebView(context).apply {
                    settings.javaScriptEnabled = true
                    webViewClient = object : WebViewClient() {
                        private var finished = false

                        override fun onPageStarted(view: WebView, url: String, favicon: Bitmap?) {
                            if (finished || !signInFinished(base, url)) return
                            // Back on the BBS, past the proxy. There is
                            // nothing here to show: take the session and go.
                            finished = true
                            view.stopLoading()
                            val name = sessionCookieName()
                            val value = cookies.getCookie(url).orEmpty()
                                .split(";")
                                .map { it.trim() }
                                .firstOrNull { it.startsWith("$name=") }
                                ?.substringAfter("=")
                            // The session goes to the keystore. The web
                            // view's own copy is thrown away.
                            cookies.removeAllCookies(null)
                            done(value?.takeIf { it.isNotEmpty() })
                        }
                    }
                    loadUrl(start)
                }
            },
        )
    }
}
