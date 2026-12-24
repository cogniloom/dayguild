package com.teraniq.dayguild

import android.Manifest
import android.annotation.SuppressLint
import android.app.*
import android.content.*
import android.graphics.Bitmap
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.view.WindowInsets
import android.webkit.*
import android.widget.Toast
import androidx.webkit.WebSettingsCompat
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import com.google.firebase.FirebaseApp
import com.google.firebase.messaging.FirebaseMessaging
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import org.json.JSONObject
import java.net.URI
import java.util.UUID
import java.lang.ref.WeakReference

private const val APP = "app.${BuildConfig.DOMAIN}"
private const val SSO = "accounts.${BuildConfig.DOMAIN}"
private const val HOME = "https://$APP/"
private const val NOTICES = "dayguild"
private const val PREFS = "push"
private var foreground: WeakReference<MainActivity>? = null

private fun allowed(url: String?, vararg hosts: String): Boolean {
    val parsed = runCatching { URI(url ?: return false) }.getOrNull() ?: return false
    return parsed.scheme == "https" && parsed.host in hosts &&
        parsed.rawUserInfo == null && parsed.port in listOf(-1, 443)
}

class MainActivity : Activity() {
    private lateinit var web: WebView
    private val prefs by lazy { getSharedPreferences(PREFS, MODE_PRIVATE) }
    private val notifications by lazy { getSystemService(NotificationManager::class.java) }
    private val configured by lazy { FirebaseApp.getApps(this).isNotEmpty() }
    private var user = ""
    private var requestedBy = ""
    private var pending = ""
    private var pendingToken: String? = null
    private val owner get() = user.isNotEmpty() && prefs.getString("owner", "") == user
    private val enabled get() = owner && !prefs.getBoolean("remove", false)

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        web = WebView(this)
        setContentView(web)
        if (Build.VERSION.SDK_INT >= 30) {
            web.setOnApplyWindowInsetsListener { view, wi ->
                val edges = wi.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout() or WindowInsets.Type.ime())
                view.setPadding(edges.left, edges.top, edges.right, edges.bottom)
                wi
            }
        }
        web.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
        }
        if (WebViewFeature.isFeatureSupported(WebViewFeature.WEB_AUTHENTICATION)) {
            WebSettingsCompat.setWebAuthenticationSupport(web.settings, WebSettingsCompat.WEB_AUTHENTICATION_SUPPORT_FOR_APP)
        }
        if (configured && WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) {
            WebViewCompat.addWebMessageListener(web, "DayguildPush", setOf("https://$APP")) { _, message, origin, main, _ ->
                if (main && allowed(origin.toString(), APP) && allowed(web.url, APP)) {
                    handle(message.data ?: "")
                }
            }
        }
        web.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                val url = request.url
                if (allowed(url.toString(), APP, SSO)) return false
                if (request.isForMainFrame && request.hasGesture() && url.scheme == "https") {
                    runCatching { startActivity(Intent(Intent.ACTION_VIEW, url).addCategory(Intent.CATEGORY_BROWSABLE)) }
                }
                return true
            }
            override fun onPageStarted(view: WebView, url: String, icon: Bitmap?) {
                user = ""
                pending = ""
                requestedBy = ""
                if (!allowed(url, APP, SSO)) view.stopLoading()
            }
            override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
                if (request.isForMainFrame && !isFinishing) {
                    AlertDialog.Builder(this@MainActivity).setTitle("Dayguild is unavailable")
                        .setMessage("Check your connection.")
                        .setPositiveButton("Retry") { _, _ -> view.loadUrl(HOME) }.show()
                }
            }
        }
        open(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        open(intent)
    }

    private fun open(intent: Intent) {
        val link = intent.data
        web.loadUrl(if (link != null && allowed(link.toString(), APP) && link.path == "/" && link.query == null)
            link.toString() else HOME)
    }

    @Deprecated("Web history fallback")
    override fun onBackPressed() {
        if (web.canGoBack()) web.goBack() else finish()
    }

    override fun onResume() {
        super.onResume()
        foreground = WeakReference(this)
        refresh()
    }

    override fun onPause() {
        if (foreground?.get() === this) foreground = null
        super.onPause()
    }

    override fun onDestroy() {
        user = ""
        web.destroy()
        super.onDestroy()
    }

    private fun handle(action: String) {
        when {
            action.startsWith("ready:") -> {
                user = action.substringAfter(':')
                refresh()
            }
            action == "enable" && user.isNotEmpty() -> {
                requestedBy = user
                if (Build.VERSION.SDK_INT >= 33 && !notifications.areNotificationsEnabled()) {
                    requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
                } else enable()
            }
            action == "disable" -> disable()
            pending.isNotEmpty() && action == "saved:$pending" && owner -> {
                pending = ""
                val edit = prefs.edit().putString("token", pendingToken)
                if (pendingToken == null) edit.remove("owner")
                edit.apply()
                state(pendingToken != null)
            }
        }
    }

    override fun onRequestPermissionsResult(code: Int, permissions: Array<out String>, results: IntArray) {
        super.onRequestPermissionsResult(code, permissions, results)
        if (code == 1) enable()
    }

    private fun enable() {
        if (requestedBy != user || user.isEmpty() || !notifications.areNotificationsEnabled()) {
            Toast.makeText(this, "Allow notifications in Android settings.", Toast.LENGTH_LONG).show()
            state(false)
            return
        }
        prefs.edit().putString("owner", user).putBoolean("remove", false).apply()
        FirebaseMessaging.getInstance().isAutoInitEnabled = true
        refresh()
    }

    fun refresh() {
        if (!configured || user.isEmpty()) return
        if (!owner) { state(false); return }
        if (!enabled || !notifications.areNotificationsEnabled()) { disable(); return }
        val expected = user
        FirebaseMessaging.getInstance().token.addOnCompleteListener(this) { result ->
            if (enabled && user == expected) {
                if (result.isSuccessful) update(result.result)
                else state(false)
            }
        }
    }

    private fun disable() {
        requestedBy = ""
        if (!owner) { state(false); return }
        prefs.edit().putBoolean("remove", true).apply()
        notifications.cancelAll()
        FirebaseMessaging.getInstance().apply {
            isAutoInitEnabled = false
            deleteToken()
        }
        update(null)
    }

    private fun state(enabled: Boolean) {
        web.evaluateJavascript("if(location.origin==='https://$APP')window.dayguildNativeState?.($enabled)", null)
    }

    private fun update(token: String?) {
        pending = UUID.randomUUID().toString()
        pendingToken = token
        val old = JSONObject.quote(prefs.getString("token", ""))
        val next = JSONObject.quote(token ?: "")
        val id = JSONObject.quote(user)
        web.evaluateJavascript("""
          (async () => {
            if (location.origin !== 'https://$APP' || !window.dayguildNativeToken) return;
            if ($old && $old !== $next && !await window.dayguildNativeToken('android',$old,true,$id)) return;
            if ($next && !await window.dayguildNativeToken('android',$next,false,$id)) return;
            window.DayguildPush.postMessage("saved:$pending");
          })();void 0;
        """.trimIndent(), null)
    }
}

class Notices : FirebaseMessagingService() {
    override fun onNewToken(token: String) {
        // Refresh now if active. Background rotation syncs at the next foreground login.
        android.os.Handler(mainLooper).post { foreground?.get()?.refresh() }
    }

    override fun onMessageReceived(message: RemoteMessage) {
        val prefs = getSharedPreferences(PREFS, MODE_PRIVATE)
        val manager = getSystemService(NotificationManager::class.java)
        if (!prefs.contains("owner") || prefs.getBoolean("remove", false) || !manager.areNotificationsEnabled()) return
        manager.createNotificationChannel(NotificationChannel(NOTICES, "Dayguild", NotificationManager.IMPORTANCE_DEFAULT))
        val intent = Intent(this, MainActivity::class.java).setData(Uri.parse(HOME + "#notifications"))
        val tap = PendingIntent.getActivity(this, 0, intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        manager.notify(1, Notification.Builder(this, NOTICES).setSmallIcon(R.drawable.ic_notification)
            .setContentTitle("Dayguild").setContentText("Open your notifications").setContentIntent(tap)
            .setAutoCancel(true).build())
    }
}
