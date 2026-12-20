package dev.forgeut.bbs.kit

import dev.forgeut.bbs.core.Credential

/**
 * Where the server is and who the member is to it. This is what the app
 * remembers between launches.
 */
data class Session(
    /** The server's address with no path: `https://bbs.forgeut.dev`. */
    val baseUrl: String,
    val secret: Secret,
) {
    sealed interface Secret {
        /**
         * The value of forge-proxy's session cookie, read from the web view
         * once the member has signed in.
         */
        data class ProxySession(val value: String) : Secret

        /** A name, for a server in dev mode. */
        data class Dev(val name: String) : Secret
    }

    internal fun credential(): Credential = when (secret) {
        is Secret.ProxySession -> Credential.ProxySession(secret.value)
        is Secret.Dev -> Credential.Dev(secret.name)
    }
}
