package app.foldersync

import android.database.Cursor
import android.database.MatrixCursor
import android.os.CancellationSignal
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.DocumentsContract.Root
import android.provider.DocumentsProvider
import android.webkit.MimeTypeMap
import java.io.File
import java.io.FileNotFoundException

/**
 * The files kept of the room's folders (Core.filesRoot), in the system's
 * Files app and every app's file picker: open, edit, add, rename, delete. A
 * change made here is synced to the computers as one made in the app.
 * Documents are named by their path under the root. The root holds one
 * folder per room folder: those are not renamed or deleted here (that would
 * delete every file of it on the computers too; the app stops keeping one),
 * and nothing is made beside them (it would not be synced).
 */
class FilesProvider : DocumentsProvider() {
  private val root: File get() = Core.filesRoot(context!!).also { it.mkdirs() }

  private fun file(id: String): File {
    val file = if (id == ROOT_ID) root else File(root, id)
    if (!file.canonicalPath.startsWith(root.canonicalPath)) throw FileNotFoundException(id)
    return file
  }

  private fun idOf(file: File): String =
    if (file.canonicalPath == root.canonicalPath) ROOT_ID else file.canonicalPath.removePrefix(root.canonicalPath + File.separator)

  override fun onCreate() = true

  override fun queryRoots(projection: Array<out String>?): Cursor =
    MatrixCursor(projection ?: ROOT_COLUMNS).apply {
      newRow().add(Root.COLUMN_ROOT_ID, ROOT_ID)
        .add(Root.COLUMN_DOCUMENT_ID, ROOT_ID)
        .add(Root.COLUMN_TITLE, "FolderSync")
        .add(Root.COLUMN_SUMMARY, context!!.getString(R.string.files_provider_summary))
        .add(Root.COLUMN_ICON, R.mipmap.ic_launcher)
        .add(Root.COLUMN_FLAGS, Root.FLAG_SUPPORTS_IS_CHILD or Root.FLAG_LOCAL_ONLY)
        .add(Root.COLUMN_AVAILABLE_BYTES, root.usableSpace)
    }

  override fun queryDocument(documentId: String, projection: Array<out String>?): Cursor =
    MatrixCursor(projection ?: DOCUMENT_COLUMNS).apply { row(this, file(documentId)) }

  override fun queryChildDocuments(parentDocumentId: String, projection: Array<out String>?, sortOrder: String?): Cursor {
    val parent = file(parentDocumentId)
    return MatrixCursor(projection ?: DOCUMENT_COLUMNS).apply {
      for (child in LocalFiles.list(parent)) row(this, child)
      setNotificationUri(context!!.contentResolver, DocumentsContract.buildChildDocumentsUri(AUTHORITY, parentDocumentId))
    }
  }

  private fun row(cursor: MatrixCursor, file: File) {
    val dir = file.isDirectory
    var flags = Document.FLAG_SUPPORTS_DELETE or Document.FLAG_SUPPORTS_RENAME
    flags = flags or if (dir) Document.FLAG_DIR_SUPPORTS_CREATE else Document.FLAG_SUPPORTS_WRITE
    val id = idOf(file)
    if (id == ROOT_ID) flags = 0
    else if (file.parentFile?.canonicalPath == root.canonicalPath) flags = Document.FLAG_DIR_SUPPORTS_CREATE
    cursor.newRow().add(Document.COLUMN_DOCUMENT_ID, id)
      .add(Document.COLUMN_DISPLAY_NAME, if (id == ROOT_ID) "FolderSync" else file.name)
      .add(Document.COLUMN_MIME_TYPE, if (dir) Document.MIME_TYPE_DIR else mimeOf(file.name))
      .add(Document.COLUMN_SIZE, if (dir) null else file.length())
      .add(Document.COLUMN_LAST_MODIFIED, file.lastModified())
      .add(Document.COLUMN_FLAGS, flags)
  }

  override fun isChildDocument(parentDocumentId: String, documentId: String): Boolean =
    runCatching { file(documentId).canonicalPath.startsWith(file(parentDocumentId).canonicalPath + File.separator) }.getOrDefault(false)

  override fun openDocument(documentId: String, mode: String, signal: CancellationSignal?): ParcelFileDescriptor {
    val file = file(documentId)
    val access = ParcelFileDescriptor.parseMode(mode)
    if (access and ParcelFileDescriptor.MODE_WRITE_ONLY == 0 && access and ParcelFileDescriptor.MODE_READ_WRITE == 0) {
      return ParcelFileDescriptor.open(file, access)
    }
    // Written: the folder's listing changes when the writer is done.
    return ParcelFileDescriptor.open(file, access, Handler(Looper.getMainLooper())) { changed(file.parentFile) }
  }

  override fun createDocument(parentDocumentId: String, mimeType: String, displayName: String): String {
    val parent = file(parentDocumentId)
    if (parentDocumentId == ROOT_ID) throw FileNotFoundException(displayName)
    val name = displayName.map { if (it < ' ' || it in "/\\:*?\"<>|") '_' else it }.joinToString("").trimStart('.').ifEmpty { "file" }
    var target = File(parent, name)
    var n = 2
    while (target.exists()) {
      val dot = name.lastIndexOf('.')
      target = File(parent, if (dot > 0 && mimeType != Document.MIME_TYPE_DIR) "${name.substring(0, dot)} ($n)${name.substring(dot)}" else "$name ($n)")
      n++
    }
    val made = if (mimeType == Document.MIME_TYPE_DIR) target.mkdirs() else target.createNewFile()
    if (!made) throw FileNotFoundException(displayName)
    changed(parent)
    return idOf(target)
  }

  override fun deleteDocument(documentId: String) {
    val file = file(documentId)
    if (documentId == ROOT_ID || file.parentFile?.canonicalPath == root.canonicalPath || !file.deleteRecursively()) throw FileNotFoundException(documentId)
    changed(file.parentFile)
  }

  override fun renameDocument(documentId: String, displayName: String): String {
    val file = file(documentId)
    if (documentId == ROOT_ID || file.parentFile?.canonicalPath == root.canonicalPath || !LocalFiles.validName(displayName)) throw FileNotFoundException(displayName)
    val target = File(file.parentFile, displayName)
    if (target.exists() || !file.renameTo(target)) throw FileNotFoundException(displayName)
    changed(file.parentFile)
    return idOf(target)
  }

  private fun changed(dir: File?) {
    dir ?: return
    val context = context ?: return
    context.contentResolver.notifyChange(DocumentsContract.buildChildDocumentsUri(AUTHORITY, idOf(dir)), null)
    // To the computers soon, whether or not the app is open.
    Backup.soon(context)
  }

  companion object {
    const val AUTHORITY = "app.foldersync.files"
    const val ROOT_ID = "root"
    private val ROOT_COLUMNS = arrayOf(
      Root.COLUMN_ROOT_ID, Root.COLUMN_DOCUMENT_ID, Root.COLUMN_TITLE, Root.COLUMN_SUMMARY,
      Root.COLUMN_ICON, Root.COLUMN_FLAGS, Root.COLUMN_AVAILABLE_BYTES,
    )
    private val DOCUMENT_COLUMNS = arrayOf(
      Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME, Document.COLUMN_MIME_TYPE,
      Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED, Document.COLUMN_FLAGS,
    )

    fun mimeOf(name: String): String =
      MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substringAfterLast('.', "").lowercase()) ?: "application/octet-stream"
  }
}
