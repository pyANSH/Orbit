// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.deck

import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.pm.PackageManager
import android.database.Cursor
import android.net.Uri
import android.os.Binder
import android.os.Bundle
import android.os.Process
import dev.orbit.app.service.OrbitPower
import dev.orbit.shared.Deck
import dev.orbit.shared.DeckResult
import kotlinx.coroutines.runBlocking

/**
 * The deck link's door (PROTOCOL 56): Orbit Launcher asks for the deck snapshot and sends deck presses here, with
 * `ContentResolver.call`. Exported, and guarded twice: the manifest asks for the signature permission
 * [Deck.PERMISSION], and every call checks again that the caller is signed with the key this app is signed with
 * ([DeckGuard]). Anyone else gets a SecurityException and nothing more. No token, host or address is ever in an
 * answer (DeckBuild). While Orbit is off the answer is "Orbit is off": nothing is fetched, watched or run.
 */
class DeckProvider : ContentProvider() {
    override fun onCreate(): Boolean = true

    override fun call(method: String, arg: String?, extras: Bundle?): Bundle? {
        val ctx = context?.applicationContext ?: return null
        DeckGuard.require(ctx)
        // The stored switch, read here too: a call may arrive before the application object has finished starting.
        val off = OrbitPower.isOff(ctx)
        return when (method) {
            Deck.STATE -> json(Deck.encode(runBlocking { DeckHost.snapshot(ctx) }))
            Deck.RUN -> {
                val action = Deck.action(extras?.getString(Deck.KEY_JSON))
                val result = if (action == null) DeckResult(ok = false, message = "Not a deck action.") else runBlocking { DeckHost.run(ctx, action) }
                json(Deck.encode(result))
            }
            Deck.BANDS -> json(if (off) "" else DeckSound.ask(ctx))
            Deck.WATCH -> { if (!off) DeckHost.watch(ctx); Bundle.EMPTY }
            Deck.UNWATCH -> { DeckHost.unwatch(); Bundle.EMPTY }
            else -> null
        }
    }

    private fun json(s: String) = Bundle().apply { putString(Deck.KEY_JSON, s) }

    // Only `call` is offered. The rest of a provider's surface answers nothing, to the same callers only.
    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, selectionArgs: Array<out String>?, sortOrder: String?): Cursor? {
        context?.let(DeckGuard::require)
        return null
    }
    override fun getType(uri: Uri): String? = null
    override fun insert(uri: Uri, values: ContentValues?): Uri? { context?.let(DeckGuard::require); return null }
    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int { context?.let(DeckGuard::require); return 0 }
    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int { context?.let(DeckGuard::require); return 0 }
}

/** Who may use the deck link: this app itself, and apps signed with the very key this app is signed with. */
internal object DeckGuard {
    /** [sameUid]: the caller is this app; [signatures]: what `PackageManager.checkSignatures` says about the two. */
    fun allows(sameUid: Boolean, signatures: Int): Boolean = sameUid || signatures == PackageManager.SIGNATURE_MATCH

    /** Throws unless the caller of the Binder call being handled is allowed. */
    fun require(context: Context) {
        val caller = Binder.getCallingUid()
        val mine = Process.myUid()
        val match = if (caller == mine) PackageManager.SIGNATURE_MATCH else context.packageManager.checkSignatures(mine, caller)
        if (!allows(caller == mine, match)) throw SecurityException("The deck link is for apps signed with Orbithread's key")
    }
}
