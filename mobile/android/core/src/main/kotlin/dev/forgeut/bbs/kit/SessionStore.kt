package dev.forgeut.bbs.kit

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import org.json.JSONObject
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * Keeps the session on the device, encrypted with a key that lives in the
 * Android keystore and never leaves it. The session is a credential: it
 * does not belong in plain preferences or a file, and android:allowBackup
 * is off in the app so that it is not copied anywhere else.
 */
class SessionStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences("session", Context.MODE_PRIVATE)

    fun load(): Session? = try {
        val sealed = prefs.getString(SEALED, null)?.let { Base64.decode(it, Base64.NO_WRAP) }
        val iv = prefs.getString(IV, null)?.let { Base64.decode(it, Base64.NO_WRAP) }
        if (sealed == null || iv == null) {
            null
        } else {
            val cipher = Cipher.getInstance(TRANSFORMATION)
            cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, iv))
            fromJson(String(cipher.doFinal(sealed), Charsets.UTF_8))
        }
    } catch (e: Exception) {
        // A key that was lost with a restore, or something stored by a
        // version that wrote it differently: the member signs in again.
        null
    }

    /**
     * Returns false when the keystore would not take it. The member is
     * still signed in, until the app is next started.
     */
    fun save(session: Session): Boolean = try {
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val sealed = cipher.doFinal(toJson(session).toByteArray(Charsets.UTF_8))
        prefs.edit()
            .putString(SEALED, Base64.encodeToString(sealed, Base64.NO_WRAP))
            .putString(IV, Base64.encodeToString(cipher.iv, Base64.NO_WRAP))
            .apply()
        true
    } catch (e: Exception) {
        false
    }

    fun clear() {
        prefs.edit().clear().apply()
    }

    private fun toJson(session: Session): String {
        val (kind, value) = when (val secret = session.secret) {
            is Session.Secret.ProxySession -> "proxy" to secret.value
            is Session.Secret.Dev -> "dev" to secret.name
        }
        return JSONObject().put("base_url", session.baseUrl).put("kind", kind).put("value", value).toString()
    }

    private fun fromJson(raw: String): Session {
        val o = JSONObject(raw)
        val value = o.getString("value")
        val secret = if (o.getString("kind") == "dev") Session.Secret.Dev(value) else Session.Secret.ProxySession(value)
        return Session(o.getString("base_url"), secret)
    }

    private fun key(): SecretKey {
        val store = KeyStore.getInstance(KEYSTORE).apply { load(null) }
        (store.getKey(ALIAS, null) as? SecretKey)?.let { return it }
        val spec = KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .build()
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, KEYSTORE).run {
            init(spec)
            generateKey()
        }
    }

    private companion object {
        const val KEYSTORE = "AndroidKeyStore"
        const val ALIAS = "dev.forgeut.bbs.session"
        const val TRANSFORMATION = "AES/GCM/NoPadding"
        const val SEALED = "sealed"
        const val IV = "iv"
    }
}
