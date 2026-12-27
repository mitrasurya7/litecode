package com.litecode.litecode_mobile

import android.Manifest
import android.app.Activity
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.OpenableColumns
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.io.FileOutputStream

class MainActivity : FlutterActivity() {
    companion object {
        private const val CHANNEL = "com.litecode.litecode_mobile/file_picker"
        private const val NOTIF_CHANNEL = "com.litecode.litecode_mobile/notifications"
        private const val REQUEST_PICK_FILES = 9401
        private const val REQUEST_POST_NOTIFICATIONS = 9402
        private const val MAX_FILE_BYTES = 10L * 1024L * 1024L // 10 MB
        private const val EXTRA_SESSION_ID = "litecode_session_id"
        private const val CHANNEL_PERMISSIONS = "litecode_permissions"
        private const val CHANNEL_COMPLETED = "litecode_completed"
    }

    private var pendingResult: MethodChannel.Result? = null
    private var pendingNotifPermResult: MethodChannel.Result? = null
    private var notifChannel: MethodChannel? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL)
            .setMethodCallHandler { call, result ->
                if (call.method == "pickFiles") {
                    if (pendingResult != null) {
                        result.error("ALREADY_ACTIVE", "File picker is already open", null)
                        return@setMethodCallHandler
                    }
                    val mimeType = call.argument<String>("mimeType") ?: "*/*"
                    val allowMultiple = call.argument<Boolean>("allowMultiple") ?: true
                    pendingResult = result
                    try {
                        val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                            addCategory(Intent.CATEGORY_OPENABLE)
                            type = mimeType
                            putExtra(Intent.EXTRA_ALLOW_MULTIPLE, allowMultiple)
                        }
                        @Suppress("DEPRECATION")
                        startActivityForResult(intent, REQUEST_PICK_FILES)
                    } catch (e: Exception) {
                        pendingResult = null
                        result.error("PICKER_ERROR", e.message ?: "Failed to open file picker", null)
                    }
                } else {
                    result.notImplemented()
                }
            }

        ensureNotificationChannels()
        notifChannel = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, NOTIF_CHANNEL)
        notifChannel?.setMethodCallHandler { call, result ->
            when (call.method) {
                "requestPermission" -> requestNotificationPermission(result)
                "show" -> {
                    val id = call.argument<Int>("id") ?: 0
                    val channelId = call.argument<String>("channelId") ?: CHANNEL_COMPLETED
                    val title = call.argument<String>("title") ?: "LiteCode"
                    val body = call.argument<String>("body") ?: ""
                    val sessionId = call.argument<String>("sessionId")
                    val highPriority = call.argument<Boolean>("highPriority") ?: false
                    showNotification(id, channelId, title, body, sessionId, highPriority)
                    result.success(null)
                }
                "cancel" -> {
                    val id = call.argument<Int>("id") ?: 0
                    val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
                    nm.cancel(id)
                    result.success(null)
                }
                "consumeInitialSessionId" -> {
                    val sid = intent?.getStringExtra(EXTRA_SESSION_ID)
                    intent?.removeExtra(EXTRA_SESSION_ID)
                    result.success(sid)
                }
                else -> result.notImplemented()
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val sid = intent.getStringExtra(EXTRA_SESSION_ID)
        if (!sid.isNullOrBlank()) {
            intent.removeExtra(EXTRA_SESSION_ID)
            notifChannel?.invokeMethod("onNotificationTap", sid)
        }
    }

    private fun ensureNotificationChannels() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val permChannel = NotificationChannel(
            CHANNEL_PERMISSIONS,
            "Permission Requests",
            NotificationManager.IMPORTANCE_HIGH,
        ).apply {
            description = "Alerts when an agent needs your approval"
            enableVibration(true)
        }
        val doneChannel = NotificationChannel(
            CHANNEL_COMPLETED,
            "Session Completed",
            NotificationManager.IMPORTANCE_DEFAULT,
        ).apply {
            description = "Alerts when an agent finishes a task"
        }
        nm.createNotificationChannel(permChannel)
        nm.createNotificationChannel(doneChannel)
    }

    private fun requestNotificationPermission(result: MethodChannel.Result) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            result.success(true)
            return
        }
        if (checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) ==
            PackageManager.PERMISSION_GRANTED
        ) {
            result.success(true)
            return
        }
        if (pendingNotifPermResult != null) {
            result.success(false)
            return
        }
        pendingNotifPermResult = result
        requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), REQUEST_POST_NOTIFICATIONS)
    }

    override fun onRequestPermissionsResult(
        requestCode: Int,
        permissions: Array<out String>,
        grantResults: IntArray,
    ) {
        if (requestCode == REQUEST_POST_NOTIFICATIONS) {
            val granted = grantResults.isNotEmpty() &&
                grantResults[0] == PackageManager.PERMISSION_GRANTED
            pendingNotifPermResult?.success(granted)
            pendingNotifPermResult = null
            return
        }
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
    }

    private fun showNotification(
        id: Int,
        channelId: String,
        title: String,
        body: String,
        sessionId: String?,
        highPriority: Boolean,
    ) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) !=
            PackageManager.PERMISSION_GRANTED
        ) {
            return
        }
        ensureNotificationChannels()
        val tapIntent = Intent(this, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
            if (!sessionId.isNullOrBlank()) {
                putExtra(EXTRA_SESSION_ID, sessionId)
            }
        }
        val piFlags = PendingIntent.FLAG_UPDATE_CURRENT or
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) PendingIntent.FLAG_IMMUTABLE else 0
        val pendingIntent = PendingIntent.getActivity(this, id, tapIntent, piFlags)

        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(this, channelId)
        } else {
            @Suppress("DEPRECATION")
            Notification.Builder(this).setPriority(
                if (highPriority) Notification.PRIORITY_HIGH else Notification.PRIORITY_DEFAULT
            )
        }

        val notif = builder
            .setSmallIcon(R.mipmap.ic_launcher)
            .setContentTitle(title)
            .setContentText(body)
            .setStyle(Notification.BigTextStyle().bigText(body))
            .setAutoCancel(true)
            .setContentIntent(pendingIntent)
            .build()

        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        nm.notify(id, notif)
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        if (requestCode != REQUEST_PICK_FILES) {
            super.onActivityResult(requestCode, resultCode, data)
            return
        }
        val result = pendingResult
        pendingResult = null
        if (result == null) return

        if (resultCode != Activity.RESULT_OK || data == null) {
            result.success(emptyList<Map<String, Any>>())
            return
        }

        val uris = mutableListOf<Uri>()
        val clip = data.clipData
        if (clip != null) {
            for (i in 0 until clip.itemCount) {
                clip.getItemAt(i)?.uri?.let { uris.add(it) }
            }
        } else {
            data.data?.let { uris.add(it) }
        }

        Thread {
            val items = mutableListOf<Map<String, Any>>()
            val dir = File(cacheDir, "picked_attachments").apply { mkdirs() }
            for (uri in uris) {
                val entry = copyUriToCache(uri, dir)
                if (entry != null) items.add(entry)
            }
            runOnUiThread { result.success(items) }
        }.start()
    }

    private fun copyUriToCache(uri: Uri, dir: File): Map<String, Any>? {
        val displayName = resolveDisplayName(uri)
        val mimeType = contentResolver.getType(uri) ?: "application/octet-stream"
        val safeName = displayName.replace(Regex("""[^A-Za-z0-9._-]"""), "_")
            .ifBlank { "attachment" }
        val target = File(dir, "${System.currentTimeMillis()}_${safeName.takeLast(64)}")

        var totalBytes = 0L
        var tooLarge = false
        try {
            contentResolver.openInputStream(uri)?.use { input ->
                FileOutputStream(target).use { output ->
                    val buf = ByteArray(16 * 1024)
                    while (true) {
                        val read = input.read(buf)
                        if (read <= 0) break
                        totalBytes += read
                        if (totalBytes > MAX_FILE_BYTES) {
                            tooLarge = true
                            break
                        }
                        output.write(buf, 0, read)
                    }
                }
            } ?: return null
        } catch (_: Exception) {
            target.delete()
            return null
        }

        if (tooLarge) {
            target.delete()
            return mapOf(
                "path" to "",
                "name" to displayName,
                "mimeType" to mimeType,
                "size" to totalBytes,
                "tooLarge" to true,
            )
        }

        return mapOf(
            "path" to target.absolutePath,
            "name" to displayName,
            "mimeType" to mimeType,
            "size" to totalBytes,
            "tooLarge" to false,
        )
    }

    private fun resolveDisplayName(uri: Uri): String {
        try {
            contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)
                ?.use { cursor ->
                    if (cursor.moveToFirst()) {
                        val idx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                        if (idx >= 0) {
                            val name = cursor.getString(idx)
                            if (!name.isNullOrBlank()) return name
                        }
                    }
                }
        } catch (_: Exception) {
        }
        return uri.lastPathSegment?.substringAfterLast('/')?.ifBlank { null }
            ?: "attachment_${System.currentTimeMillis()}"
    }
}
