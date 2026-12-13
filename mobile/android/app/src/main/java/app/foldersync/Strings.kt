package app.foldersync

import android.content.Context

/**
 * The app's text in the phone's language (the strings.xml of res/values-xx,
 * made from the tables in ../../strings by strings/generate.py).
 */
object Strings {
  /** The app's, set first thing (FolderSyncApp). */
  lateinit var context: Context
}

/** A text, its places ("{0}", "{1}" in the tables) filled with [values] in order. */
fun t(id: Int, vararg values: Any): String = Strings.context.getString(id, *values)
