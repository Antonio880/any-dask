package com.anydask.app

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.media.MediaRecorder
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.text.InputType
import android.util.Base64
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.webkit.JavascriptInterface
import android.webkit.PermissionRequest
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference

class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private lateinit var nativeOverlay: ScrollView
    private lateinit var statusText: TextView
    private lateinit var urlInput: EditText
    private lateinit var tokenInput: EditText
    private lateinit var chipsContainer: LinearLayout
    private lateinit var connectBtn: Button

    private var isLandscape = false
    private var mediaRecorder: MediaRecorder? = null
    private var voiceFile: File? = null
    private var isRecordingVoice = false
    private val mainHandler = Handler(Looper.getMainLooper())
    private var pageLoadedOk = false
    private var hadLoadError = false
    private var wasPaused = false
    private var loadTimeoutRunnable: Runnable? = null
    private val connectEpoch = AtomicInteger(0)

    companion object {
        private const val PREFS_NAME = "anydask_native_prefs"
        private const val KEY_LAST_URL = "last_host_url"
        private const val KEY_KNOWN_URLS = "known_host_urls"
        private const val KEY_HOSTS_JSON = "saved_hosts_json"
        private const val KEY_SETTINGS_JSON = "saved_settings_json"
        private const val KEY_LAST_HOST_JSON = "last_host_json"
        private const val REQ_AUDIO = 1001
    }

    data class SavedHost(
        val name: String,
        val url: String,
        val urls: List<String>,
        val token: String,
        val os: String
    )

    private fun dp(v: Int): Int =
        TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, v.toFloat(), resources.displayMetrics).toInt()

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        enableImmersiveMode()

        if (ContextCompat.checkSelfPermission(this, Manifest.permission.RECORD_AUDIO)
            != PackageManager.PERMISSION_GRANTED
        ) {
            ActivityCompat.requestPermissions(this, arrayOf(Manifest.permission.RECORD_AUDIO), REQ_AUDIO)
        }

        migrateLegacyHostsIfNeeded()

        val root = FrameLayout(this).apply {
            setBackgroundColor(Color.parseColor("#060811"))
        }

        webView = WebView(this).apply {
            setBackgroundColor(Color.BLACK)
            overScrollMode = View.OVER_SCROLL_NEVER
            isHorizontalScrollBarEnabled = false
            isVerticalScrollBarEnabled = false

            settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true
                @Suppress("DEPRECATION")
                databaseEnabled = true
                cacheMode = WebSettings.LOAD_NO_CACHE
                mediaPlaybackRequiresUserGesture = false
                allowFileAccess = true
                mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
                useWideViewPort = true
                loadWithOverviewMode = true
                setSupportZoom(false)
                builtInZoomControls = false
                displayZoomControls = false
            }

            clearCache(true)
            addJavascriptInterface(NativeBridge(), "AnyDaskNative")

            webViewClient = object : WebViewClient() {
                override fun onPageStarted(view: WebView?, url: String?, favicon: Bitmap?) {
                    super.onPageStarted(view, url, favicon)
                    if (!url.isNullOrBlank() && url.startsWith("http")) {
                        pageLoadedOk = false
                        hadLoadError = false
                        scheduleLoadTimeout(url)
                    }
                }

                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    if (!url.isNullOrBlank() && url.startsWith("http") && !hadLoadError) {
                        pageLoadedOk = true
                        cancelLoadTimeout()
                        // Only persist URLs that carry a token so history.replaceState("/") never strips tokens
                        if (url.contains("token=")) {
                            saveLegacyKnownUrl(url)
                        }
                        runOnUiThread {
                            nativeOverlay.visibility = View.GONE
                        }
                    }
                }

                override fun onReceivedError(
                    view: WebView?,
                    request: WebResourceRequest?,
                    error: WebResourceError?
                ) {
                    super.onReceivedError(view, request, error)
                    if (request == null || request.isForMainFrame) {
                        hadLoadError = true
                        cancelLoadTimeout()
                        val desc = error?.description?.toString() ?: "Host offline ou inacessível"
                        val failed = request?.url?.toString() ?: ""
                        showNativePicker(failed, "Não foi possível conectar ($desc). Escolha outra máquina salva abaixo ou verifique o Tailscale/Wi-Fi.")
                    }
                }

                @Suppress("DEPRECATION")
                override fun onReceivedError(
                    view: WebView?,
                    errorCode: Int,
                    description: String?,
                    failingUrl: String?
                ) {
                    super.onReceivedError(view, errorCode, description, failingUrl)
                    hadLoadError = true
                    cancelLoadTimeout()
                    showNativePicker(
                        failingUrl ?: "",
                        "Não foi possível conectar (${description ?: "erro $errorCode"}). Escolha outra máquina salva ou verifique o Tailscale/Wi-Fi."
                    )
                }
            }

            webChromeClient = object : WebChromeClient() {
                override fun getDefaultVideoPoster(): Bitmap {
                    return Bitmap.createBitmap(1, 1, Bitmap.Config.ARGB_8888)
                }

                override fun onPermissionRequest(request: PermissionRequest?) {
                    runOnUiThread {
                        request?.grant(request.resources)
                    }
                }
            }
        }

        nativeOverlay = buildNativeOverlay()

        root.addView(
            webView,
            FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
            )
        )
        root.addView(
            nativeOverlay,
            FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
            )
        )

        setContentView(root)

        val lastHost = getLastHost()
        if (lastHost != null && lastHost.urls.isNotEmpty()) {
            connectHostSmart(lastHost)
        } else {
            val saved = getSavedHosts()
            if (saved.isNotEmpty()) {
                connectHostSmart(saved[0])
            } else {
                showNativePicker("", "Informe o endereço do seu PC ou Mac (Tailscale ou Wi-Fi local) e o token exibido no terminal.")
            }
        }
    }

    override fun onPause() {
        super.onPause()
        wasPaused = true
    }

    override fun onResume() {
        super.onResume()
        enableImmersiveMode()
        if (wasPaused && pageLoadedOk && nativeOverlay.visibility != View.VISIBLE) {
            wasPaused = false
            webView.evaluateJavascript("window.__onAppResume && window.__onAppResume();", null)
        }
    }

    private fun buildNativeOverlay(): ScrollView {
        val scroll = ScrollView(this).apply {
            isFillViewport = true
            background = GradientDrawable(
                GradientDrawable.Orientation.TOP_BOTTOM,
                intArrayOf(Color.parseColor("#161A33"), Color.parseColor("#060811"))
            )
        }

        val wrapper = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(dp(22), dp(36), dp(22), dp(36))
        }

        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(22), dp(24), dp(22), dp(24))
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#CC141724"))
                cornerRadius = dp(28).toFloat()
                setStroke(dp(1), Color.parseColor("#44FFFFFF"))
            }
        }

        val badge = TextView(this).apply {
            text = "LIQUID GLASS REMOTE"
            setTextColor(Color.parseColor("#9CEBFF"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 10f)
            typeface = Typeface.DEFAULT_BOLD
            letterSpacing = 0.14f
            setPadding(dp(12), dp(5), dp(12), dp(5))
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#2264D2FF"))
                cornerRadius = dp(99).toFloat()
                setStroke(dp(1), Color.parseColor("#4864D2FF"))
            }
        }

        val title = TextView(this).apply {
            text = "AnyDask"
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 26f)
            typeface = Typeface.DEFAULT_BOLD
            setPadding(0, dp(12), 0, dp(4))
        }

        statusText = TextView(this).apply {
            text = "Conectando..."
            setTextColor(Color.parseColor("#B8EBEBF5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13.5f)
            gravity = Gravity.CENTER
            setPadding(0, dp(4), 0, dp(16))
        }

        chipsContainer = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(0, 0, 0, dp(10))
        }

        val inputBg = {
            GradientDrawable().apply {
                setColor(Color.parseColor("#1AFFFFFF"))
                cornerRadius = dp(14).toFloat()
                setStroke(dp(1), Color.parseColor("#33FFFFFF"))
            }
        }

        val urlLabel = TextView(this).apply {
            text = "Endereço do Host (ex: 100.x.y.z:8787 ou 192.168.0.108:8787)"
            setTextColor(Color.parseColor("#A6EBEBF5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(6) }
        }

        urlInput = EditText(this).apply {
            hint = "http://100.x.y.z:8787"
            setHintTextColor(Color.parseColor("#66FFFFFF"))
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            setSingleLine(true)
            setPadding(dp(14), dp(12), dp(14), dp(12))
            background = inputBg()
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(12) }
        }

        val tokenLabel = TextView(this).apply {
            text = "Token de Pareamento (opcional se já incluído na URL)"
            setTextColor(Color.parseColor("#A6EBEBF5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(6) }
        }

        tokenInput = EditText(this).apply {
            hint = "Cole o token exibido no terminal do PC ou Mac"
            setHintTextColor(Color.parseColor("#66FFFFFF"))
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
            setSingleLine(true)
            setPadding(dp(14), dp(12), dp(14), dp(12))
            background = inputBg()
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(16) }
        }

        connectBtn = Button(this).apply {
            text = "Conectar"
            isAllCaps = false
            setTextColor(Color.WHITE)
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
            typeface = Typeface.DEFAULT_BOLD
            setPadding(dp(18), dp(13), dp(18), dp(13))
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#0A84FF"))
                cornerRadius = dp(14).toFloat()
            }
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            )
            setOnClickListener {
                val rawUrl = urlInput.text.toString().trim()
                val tok = tokenInput.text.toString().trim()
                if (rawUrl.isEmpty()) {
                    statusText.text = "Digite o endereço IP e porta do computador."
                    return@setOnClickListener
                }
                var full = rawUrl
                if (!full.startsWith("http://", true) && !full.startsWith("https://", true)) {
                    full = "http://$full"
                }
                if (tok.isNotEmpty() && !full.contains("token=")) {
                    full = full.trimEnd('/') + "/?token=$tok"
                }
                startConnecting(full)
            }
        }

        card.addView(badge)
        card.addView(title)
        card.addView(statusText)
        card.addView(chipsContainer, LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT
        ))
        card.addView(urlLabel)
        card.addView(urlInput)
        card.addView(tokenLabel)
        card.addView(tokenInput)
        card.addView(connectBtn)

        wrapper.addView(
            card,
            LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            )
        )
        scroll.addView(wrapper)
        return scroll
    }

    /**
     * Races all known endpoints (LAN + Tailscale) of a saved machine in parallel (Happy Eyeballs)
     * and opens the fastest reachable route automatically!
     */
    private fun connectHostSmart(host: SavedHost) {
        val epoch = connectEpoch.incrementAndGet()
        val label = if (host.name.isNotBlank()) host.name else host.url.replace(Regex("^https?://"), "")
        runOnUiThread {
            statusText.text = "Buscando rota mais rápida para $label..."
            refreshChips()
            nativeOverlay.visibility = View.VISIBLE
            webView.stopLoading()
        }

        val candidates = host.urls.filter { it.startsWith("http") && !it.contains("100.x.y.z") }.distinct()
        if (candidates.isEmpty()) {
            showNativePicker("", "Endereço inválido para $label.")
            return
        }

        if (candidates.size == 1) {
            val full = buildUrlWithToken(candidates[0], host.token)
            startConnecting(full)
            return
        }

        Thread {
            val winner = raceEndpoints(candidates, 2200)
            if (connectEpoch.get() != epoch) return@Thread
            if (winner != null) {
                val full = buildUrlWithToken(winner, host.token)
                startConnecting(full)
            } else {
                // None responded within fast race -> still try primary or show picker with other machines
                showNativePicker(
                    buildUrlWithToken(host.url, host.token),
                    "$label não respondeu na LAN nem no Tailscale. Escolha outra máquina abaixo ou tente novamente."
                )
            }
        }.start()
    }

    private fun raceEndpoints(urls: List<String>, timeoutMs: Int): String? {
        val winner = AtomicReference<String?>(null)
        val latch = CountDownLatch(urls.size)
        val winnerLatch = CountDownLatch(1)

        for (base in urls) {
            Thread {
                try {
                    val conn = (URL("${base.trimEnd('/')}/api/health").openConnection() as HttpURLConnection).apply {
                        connectTimeout = timeoutMs
                        readTimeout = timeoutMs
                        requestMethod = "GET"
                        useCaches = false
                    }
                    val code = conn.responseCode
                    conn.disconnect()
                    if (code in 200..299) {
                        if (winner.compareAndSet(null, base.trimEnd('/'))) {
                            winnerLatch.countDown()
                        }
                    }
                } catch (_: Exception) {
                } finally {
                    latch.countDown()
                    if (latch.count == 0L) {
                        winnerLatch.countDown()
                    }
                }
            }.start()
        }
        try {
            winnerLatch.await(timeoutMs.toLong() + 250L, TimeUnit.MILLISECONDS)
        } catch (_: InterruptedException) {
        }
        return winner.get()
    }

    private fun buildUrlWithToken(base: String, token: String): String {
        val clean = base.trim().trimEnd('/')
        if (token.isBlank() || clean.contains("token=")) return clean
        val enc = try { URLEncoder.encode(token, "UTF-8") } catch (_: Exception) { token }
        return "$clean/?token=$enc"
    }

    private fun startConnecting(targetUrl: String) {
        connectEpoch.incrementAndGet()
        runOnUiThread {
            val cleanDisplay = targetUrl.replace(Regex("/\\?token=.*$"), "")
            statusText.text = "Conectando em $cleanDisplay..."
            refreshChips()
            nativeOverlay.visibility = View.VISIBLE
            webView.stopLoading()
            webView.loadUrl(targetUrl)
        }
    }

    private fun showNativePicker(failedUrl: String, reason: String) {
        runOnUiThread {
            statusText.text = reason
            if (failedUrl.isNotBlank() && !failedUrl.contains("100.x.y.z")) {
                val base = failedUrl.substringBefore("?").trimEnd('/')
                val tok = if (failedUrl.contains("token=")) failedUrl.substringAfter("token=").substringBefore("&") else ""
                if (urlInput.text.isNullOrBlank()) urlInput.setText(base)
                if (tok.isNotBlank() && tokenInput.text.isNullOrBlank()) tokenInput.setText(tok)
            }
            refreshChips()
            nativeOverlay.visibility = View.VISIBLE
        }
    }

    private fun refreshChips() {
        chipsContainer.removeAllViews()
        val hosts = getSavedHosts()
        if (hosts.isEmpty()) return

        val header = TextView(this).apply {
            text = "Suas máquinas salvas (toque para conectar)"
            setTextColor(Color.parseColor("#99EBEBF5"))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(6) }
        }
        chipsContainer.addView(header)

        for (h in hosts) {
            val hostTitle = if (h.name.isNotBlank() && !h.name.startsWith("http")) {
                h.name
            } else {
                h.url.replace(Regex("^https?://"), "")
            }
            val sub = if (h.urls.size > 1) "${h.urls.size} rotas (LAN + Tailscale)" else h.url.replace(Regex("^https?://"), "")
            val chipBtn = Button(this).apply {
                text = "$hostTitle  ·  $sub"
                isAllCaps = false
                setTextColor(Color.WHITE)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                setPadding(dp(14), dp(10), dp(14), dp(10))
                background = GradientDrawable().apply {
                    setColor(Color.parseColor("#2464D2FF"))
                    cornerRadius = dp(12).toFloat()
                    setStroke(dp(1), Color.parseColor("#6664D2FF"))
                }
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { bottomMargin = dp(8) }
                setOnClickListener {
                    connectHostSmart(h)
                }
            }
            chipsContainer.addView(chipBtn)

            // Live non-blocking reachability badge update
            Thread {
                val reachable = raceEndpoints(h.urls, 1400)
                runOnUiThread {
                    val tag = if (reachable != null) {
                        val isTs = reachable.contains("://100.")
                        if (isTs) "Online (Tailscale)" else "Online (LAN)"
                    } else {
                        "Offline"
                    }
                    chipBtn.text = "$hostTitle  ·  $tag"
                    if (reachable != null) {
                        chipBtn.background = GradientDrawable().apply {
                            setColor(Color.parseColor("#2630D158"))
                            cornerRadius = dp(12).toFloat()
                            setStroke(dp(1), Color.parseColor("#8830D158"))
                        }
                    }
                }
            }.start()
        }
    }

    private fun scheduleLoadTimeout(targetUrl: String) {
        cancelLoadTimeout()
        val r = Runnable {
            if (!pageLoadedOk) {
                hadLoadError = true
                webView.stopLoading()
                showNativePicker(
                    targetUrl,
                    "Tempo esgotado ao conectar. Confira se o Host está aberto no PC/Mac e se o Tailscale ou Wi-Fi está ativo."
                )
            }
        }
        loadTimeoutRunnable = r
        mainHandler.postDelayed(r, 6500L)
    }

    private fun cancelLoadTimeout() {
        loadTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
        loadTimeoutRunnable = null
    }

    // ==================== UNIFIED NATIVE VAULT (SHARED ACROSS ALL ORIGINS) ====================

    private fun migrateLegacyHostsIfNeeded() {
        val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val existing = prefs.getString(KEY_HOSTS_JSON, null)
        if (!existing.isNullOrBlank() && existing != "[]") return

        val legacyUrls = mutableListOf<String>()
        prefs.getString(KEY_LAST_URL, null)?.let { legacyUrls.add(it) }
        prefs.getStringSet(KEY_KNOWN_URLS, emptySet())?.let { legacyUrls.addAll(it) }

        val arr = JSONArray()
        val seenTokens = mutableSetOf<String>()
        val seenBases = mutableSetOf<String>()
        for (raw in legacyUrls) {
            if (!raw.startsWith("http") || raw.contains("100.x.y.z") || !raw.contains("token=")) continue
            val base = raw.substringBefore("?").trimEnd('/')
            val tok = raw.substringAfter("token=").substringBefore("&").trim()
            if (base.isBlank() || tok.isBlank()) continue
            if (seenTokens.contains(tok) || seenBases.contains(base)) continue
            seenTokens.add(tok)
            seenBases.add(base)
            val obj = JSONObject().apply {
                put("name", base.replace(Regex("^https?://"), ""))
                put("url", base)
                put("urls", JSONArray().put(base))
                put("token", tok)
                put("os", "")
            }
            arr.put(obj)
        }
        if (arr.length() > 0) {
            prefs.edit()
                .putString(KEY_HOSTS_JSON, arr.toString())
                .putString(KEY_LAST_HOST_JSON, arr.getJSONObject(0).toString())
                .apply()
        }
    }

    private fun parseHostObj(obj: JSONObject): SavedHost? {
        val url = obj.optString("url", "").trim().trimEnd('/')
        val token = obj.optString("token", "").trim()
        if (!url.startsWith("http") || url.contains("100.x.y.z")) return null
        val name = obj.optString("name", "").trim()
        val os = obj.optString("os", "").trim()
        val urlsList = mutableListOf<String>()
        val uArr = obj.optJSONArray("urls")
        if (uArr != null) {
            for (i in 0 until uArr.length()) {
                val u = uArr.optString(i, "").trim().trimEnd('/')
                if (u.startsWith("http") && !u.contains("100.x.y.z") && !urlsList.contains(u)) {
                    urlsList.add(u)
                }
            }
        }
        if (!urlsList.contains(url)) urlsList.add(0, url)
        return SavedHost(name, url, urlsList, token, os)
    }

    private fun getSavedHosts(): List<SavedHost> {
        val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val raw = prefs.getString(KEY_HOSTS_JSON, "[]") ?: "[]"
        val out = mutableListOf<SavedHost>()
        try {
            val arr = JSONArray(raw)
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                parseHostObj(obj)?.let { out.add(it) }
            }
        } catch (_: Exception) {
        }
        return out
    }

    private fun getLastHost(): SavedHost? {
        val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val raw = prefs.getString(KEY_LAST_HOST_JSON, null)
        if (!raw.isNullOrBlank()) {
            try {
                parseHostObj(JSONObject(raw))?.let { return it }
            } catch (_: Exception) {
            }
        }
        val legacy = prefs.getString(KEY_LAST_URL, null)
        if (!legacy.isNullOrBlank() && legacy.startsWith("http") && !legacy.contains("100.x.y.z")) {
            val base = legacy.substringBefore("?").trimEnd('/')
            val tok = if (legacy.contains("token=")) legacy.substringAfter("token=").substringBefore("&") else ""
            return SavedHost(base.replace(Regex("^https?://"), ""), base, listOf(base), tok, "")
        }
        return null
    }

    private fun saveLegacyKnownUrl(url: String) {
        val clean = url.trim()
        if (!clean.startsWith("http") || clean.contains("100.x.y.z")) return
        val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val current = prefs.getStringSet(KEY_KNOWN_URLS, emptySet())?.toMutableSet() ?: mutableSetOf()
        current.add(clean)
        prefs.edit()
            .putString(KEY_LAST_URL, clean)
            .putStringSet(KEY_KNOWN_URLS, current)
            .apply()
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) enableImmersiveMode()
    }

    private fun enableImmersiveMode() {
        WindowCompat.setDecorFitsSystemWindows(window, false)
        val controller = WindowInsetsControllerCompat(window, window.decorView)
        controller.hide(WindowInsetsCompat.Type.systemBars())
        controller.systemBarsBehavior =
            WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
    }

    private fun stopRecorderQuietly() {
        isRecordingVoice = false
        try {
            mediaRecorder?.stop()
        } catch (_: Exception) {
        }
        try {
            mediaRecorder?.release()
        } catch (_: Exception) {
        }
        mediaRecorder = null
    }

    override fun onDestroy() {
        cancelLoadTimeout()
        stopRecorderQuietly()
        super.onDestroy()
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (!pageLoadedOk || nativeOverlay.visibility == View.VISIBLE) {
            if (!pageLoadedOk) {
                webView.stopLoading()
                cancelLoadTimeout()
                showNativePicker(webView.url ?: "", "Escolha uma máquina ou informe outro endereço.")
                return
            }
        }
        if (webView.canGoBack()) {
            webView.goBack()
        } else {
            super.onBackPressed()
        }
    }

    inner class NativeBridge {
        @JavascriptInterface
        fun isNativeApp(): Boolean = true

        @JavascriptInterface
        fun hasNativeVoice(): Boolean = true

        @JavascriptInterface
        fun getSavedHostsJson(): String {
            val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return prefs.getString(KEY_HOSTS_JSON, "[]") ?: "[]"
        }

        @JavascriptInterface
        fun saveHostsJson(json: String) {
            val trimmed = json.trim()
            if (!trimmed.startsWith("[")) return
            try {
                JSONArray(trimmed) // validate JSON before saving
                getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                    .edit()
                    .putString(KEY_HOSTS_JSON, trimmed)
                    .apply()
            } catch (_: Exception) {
            }
        }

        @JavascriptInterface
        fun getSettingsJson(): String {
            val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return prefs.getString(KEY_SETTINGS_JSON, "{}") ?: "{}"
        }

        @JavascriptInterface
        fun saveSettingsJson(json: String) {
            val trimmed = json.trim()
            if (!trimmed.startsWith("{")) return
            try {
                JSONObject(trimmed)
                getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                    .edit()
                    .putString(KEY_SETTINGS_JSON, trimmed)
                    .apply()
            } catch (_: Exception) {
            }
        }

        @JavascriptInterface
        fun getLastHostJson(): String {
            val prefs = getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return prefs.getString(KEY_LAST_HOST_JSON, "") ?: ""
        }

        @JavascriptInterface
        fun saveLastHostJson(json: String) {
            val trimmed = json.trim()
            if (!trimmed.startsWith("{")) return
            try {
                val obj = JSONObject(trimmed)
                val parsed = parseHostObj(obj) ?: return
                val full = buildUrlWithToken(parsed.url, parsed.token)
                getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                    .edit()
                    .putString(KEY_LAST_HOST_JSON, trimmed)
                    .putString(KEY_LAST_URL, full)
                    .apply()
            } catch (_: Exception) {
            }
        }

        @JavascriptInterface
        fun showNativeHostPicker(reason: String) {
            showNativePicker("", if (reason.isBlank()) "Escolha uma máquina para conectar." else reason)
        }

        @JavascriptInterface
        fun rememberHostUrl(url: String) {
            if (url.contains("token=")) {
                saveLegacyKnownUrl(url)
            }
        }

        @JavascriptInterface
        fun openHostUrl(url: String) {
            startConnecting(url)
        }

        @JavascriptInterface
        fun startNativeVoice(): Boolean {
            if (ContextCompat.checkSelfPermission(this@MainActivity, Manifest.permission.RECORD_AUDIO)
                != PackageManager.PERMISSION_GRANTED
            ) {
                runOnUiThread {
                    ActivityCompat.requestPermissions(
                        this@MainActivity,
                        arrayOf(Manifest.permission.RECORD_AUDIO),
                        REQ_AUDIO
                    )
                }
                return false
            }
            return try {
                stopRecorderQuietly()
                val out = File(cacheDir, "anydask_voice_${System.currentTimeMillis()}.m4a")
                val mr = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                    MediaRecorder(this@MainActivity)
                } else {
                    @Suppress("DEPRECATION")
                    MediaRecorder()
                }
                mr.setAudioSource(MediaRecorder.AudioSource.MIC)
                mr.setOutputFormat(MediaRecorder.OutputFormat.MPEG_4)
                mr.setAudioEncoder(MediaRecorder.AudioEncoder.AAC)
                mr.setAudioSamplingRate(16000)
                mr.setAudioEncodingBitRate(32000)
                mr.setOutputFile(out.absolutePath)
                mr.prepare()
                mr.start()
                mediaRecorder = mr
                voiceFile = out
                isRecordingVoice = true
                true
            } catch (_: Exception) {
                stopRecorderQuietly()
                false
            }
        }

        @JavascriptInterface
        fun stopNativeVoice(cancel: Boolean) {
            val file = voiceFile
            val wasRec = isRecordingVoice
            stopRecorderQuietly()
            if (!wasRec || file == null || !file.exists()) return

            if (cancel) {
                file.delete()
                return
            }

            Thread {
                try {
                    val bytes = file.readBytes()
                    file.delete()
                    if (bytes.size > 512) {
                        val b64 = Base64.encodeToString(bytes, Base64.NO_WRAP)
                        runOnUiThread {
                            webView.evaluateJavascript(
                                "window.__onNativeVoiceAudio && window.__onNativeVoiceAudio('$b64','audio/mp4');",
                                null
                            )
                        }
                    }
                } catch (_: Exception) {
                    try { file.delete() } catch (_: Exception) {}
                }
            }.start()
        }

        @JavascriptInterface
        fun toggleOrientation() {
            runOnUiThread {
                isLandscape = !isLandscape
                requestedOrientation = if (isLandscape) {
                    ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
                } else {
                    ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
                }
                enableImmersiveMode()
            }
        }

        @JavascriptInterface
        fun haptic(ms: Long) {
            val dur = ms.coerceIn(5L, 80L)
            try {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                    val vm = getSystemService(Context.VIBRATOR_MANAGER_SERVICE) as VibratorManager
                    vm.defaultVibrator.vibrate(
                        VibrationEffect.createOneShot(dur, VibrationEffect.DEFAULT_AMPLITUDE)
                    )
                } else {
                    @Suppress("DEPRECATION")
                    val v = getSystemService(Context.VIBRATOR_SERVICE) as Vibrator
                    v.vibrate(VibrationEffect.createOneShot(dur, VibrationEffect.DEFAULT_AMPLITUDE))
                }
            } catch (_: Exception) {
            }
        }
    }
}
