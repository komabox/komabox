// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package eu.kanade.tachiyomi.extension.all.komabox

import android.app.Application
import android.content.SharedPreferences
import androidx.preference.CheckBoxPreference
import androidx.preference.EditTextPreference
import androidx.preference.ListPreference
import androidx.preference.PreferenceCategory
import androidx.preference.PreferenceScreen
import eu.kanade.tachiyomi.network.GET
import eu.kanade.tachiyomi.network.HttpException
import eu.kanade.tachiyomi.network.await
import eu.kanade.tachiyomi.source.ConfigurableSource
import eu.kanade.tachiyomi.source.model.Filter
import eu.kanade.tachiyomi.source.model.FilterList
import eu.kanade.tachiyomi.source.model.MangasPage
import eu.kanade.tachiyomi.source.model.Page
import eu.kanade.tachiyomi.source.model.SChapter
import eu.kanade.tachiyomi.source.model.SManga
import eu.kanade.tachiyomi.source.model.SMangaUpdate
import eu.kanade.tachiyomi.source.online.HttpSource
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import okhttp3.Headers
import okhttp3.Response
import org.json.JSONArray
import org.json.JSONObject
import uy.kohesive.injekt.Injekt
import uy.kohesive.injekt.api.get
import java.io.IOException
import java.net.URLEncoder

class Komabox : HttpSource(), ConfigurableSource {

    override val name = "Komabox"
    override val lang = "all"
    override val supportsLatest = true

    private val preferences: SharedPreferences by lazy {
        Injekt.get<Application>().getSharedPreferences("source_$id", 0x0000)
    }

    private val configuredBaseUrl: String?
        get() = normalizeBaseUrl(preferences.getString(PREF_BASE_URL, null))
            ?: normalizeBaseUrl(DEFAULT_BASE_URL)

    override val baseUrl: String
        get() = configuredBaseUrl.orEmpty()

    private fun requireBaseUrl(): String =
        configuredBaseUrl ?: throw IllegalStateException(MISSING_SERVER_URL_MESSAGE)

    private fun normalizeBaseUrl(raw: String?): String? =
        raw?.trim()?.trimEnd('/')?.ifEmpty { null }

    private suspend fun fetch(url: String, base: String): Response {
        val response = try {
            client.newCall(GET(url, headers)).await()
        } catch (e: IOException) {
            throw IOException(unreachableServerMessage(base), e)
        }
        if (response.code == 401) {
            val body = response.use { it.body.string() }
            throw IOException(authErrorMessage(body))
        }
        if (!response.isSuccessful) {
            val code = response.code
            response.close()
            throw HttpException(code)
        }
        return response
    }

    private val apiToken: String
        get() = preferences.getString(PREF_API_TOKEN, "")?.trim().orEmpty()

    private val nyaaCategory: String
        get() = preferences.getString(PREF_CATEGORY, DEFAULT_CATEGORY)
            ?.trim()
            ?.ifEmpty { DEFAULT_CATEGORY }
            ?: DEFAULT_CATEGORY

    private val uncachedPolicy: String
        get() = preferences.getString(PREF_UNCACHED, DEFAULT_UNCACHED)
            ?.trim()
            ?.ifEmpty { DEFAULT_UNCACHED }
            ?: DEFAULT_UNCACHED

    private val downscaleEnabled: Boolean
        get() = preferences.getBoolean(PREF_DOWNSCALE, false)

    override fun headersBuilder(): Headers.Builder {
        val builder = super.headersBuilder()
        val token = apiToken
        if (token.isNotEmpty()) {
            builder.add("Authorization", "Bearer $token")
        }
        return builder
    }

    private fun appendTokenParam(url: String): String {
        val token = apiToken
        if (token.isEmpty()) return url
        val sep = if ('?' in url) '&' else '?'
        return "$url${sep}token=${encodeSegment(token)}"
    }

    override fun getMangaUrl(manga: SManga): String =
        appendTokenParam("$baseUrl/manga/${encodeSegment(manga.url)}")

    override fun getChapterUrl(chapter: SChapter): String {
        val raw = chapter.url
        val streamPrefix = "/api/v1/stream/"
        val pagesMarker = "/pages"
        val pathPart = raw.substringBefore('?')
        val queryPart = raw.substringAfter('?', "")
        if (pathPart.startsWith(streamPrefix)) {
            val rest = pathPart.removePrefix(streamPrefix)
            val tokEnc = rest.substringBefore(pagesMarker, "")
            if (tokEnc.isNotEmpty()) {
                val seriesEnc = queryPart
                    .split('&')
                    .firstOrNull { it.startsWith("series=") }
                    ?.removePrefix("series=")
                    .orEmpty()
                val target = if (seriesEnc.isNotEmpty()) {
                    "$baseUrl/manga/$seriesEnc?release=$tokEnc"
                } else {
                    "$baseUrl/manga/release/$tokEnc"
                }
                return appendTokenParam(target)
            }
        }
        return appendTokenParam("$baseUrl$raw")
    }

    private fun categoryQueryValue(cat: String): String =
        if (cat.isEmpty() || cat == DEFAULT_CATEGORY) "" else cat

    private fun uncachedQueryValue(): String =
        if (uncachedPolicy.isEmpty() || uncachedPolicy == DEFAULT_UNCACHED) "" else uncachedPolicy

    private fun buildBrowseOrSearchUrl(
        base: String,
        query: String,
        cat: String,
        sort: String,
        page: Int,
    ): String {
        val params = ArrayList<String>(4)
        if (query.isNotEmpty()) {
            params.add("q=${URLEncoder.encode(query, "UTF-8")}")
        }
        val catVal = categoryQueryValue(cat)
        if (catVal.isNotEmpty()) {
            params.add("category=${encodeSegment(catVal)}")
        }
        if (sort.isNotEmpty()) {
            params.add("sort=${encodeSegment(sort)}")
        }
        params.add("page=$page")
        val path = if (query.isNotEmpty()) "/api/v1/search" else "/api/v1/browse"
        return "$base$path?${params.joinToString("&")}"
    }

    override suspend fun getPopularManga(page: Int): MangasPage {
        val base = requireBaseUrl()
        return fetch(buildBrowseOrSearchUrl(base, "", nyaaCategory, "", page), base)
            .use(::parseBrowsePage)
    }

    override suspend fun getLatestUpdates(page: Int): MangasPage {
        val base = requireBaseUrl()
        return fetch(buildBrowseOrSearchUrl(base, "", nyaaCategory, "latest", page), base)
            .use(::parseBrowsePage)
    }

    override suspend fun getSearchManga(page: Int, query: String, filters: FilterList): MangasPage {
        var sort = ""
        var cat = nyaaCategory

        filters.forEach { filter ->
            when (filter) {
                is SortFilter -> sort = filter.selectedValue()
                is CategoryFilter -> {
                    val v = filter.selectedValue()
                    if (v.isNotEmpty()) cat = v
                }
                else -> {}
            }
        }

        val base = requireBaseUrl()
        val url = buildBrowseOrSearchUrl(base, query.trim(), cat, sort, page)
        return fetch(url, base)
            .use(::parseBrowsePage)
    }

    override suspend fun getMangaUpdate(
        manga: SManga,
        chapters: List<SChapter>,
        fetchDetails: Boolean,
        fetchChapters: Boolean,
    ): SMangaUpdate = coroutineScope {
        val base = requireBaseUrl()
        val idSeg = encodeSegment(manga.url)
        val detailsDeferred = if (fetchDetails) {
            async {
                fetch("$base/api/v1/manga/$idSeg", base)
                    .use { resp -> toSManga(JSONObject(resp.body.string())) }
            }
        } else {
            null
        }
        val chaptersDeferred = if (fetchChapters) {
            async {
                val params = ArrayList<String>(2)
                val policy = uncachedQueryValue()
                if (policy.isNotEmpty()) params.add("uncached=${encodeSegment(policy)}")
                val cat = categoryQueryValue(nyaaCategory)
                if (cat.isNotEmpty()) params.add("category=${encodeSegment(cat)}")
                val qs = if (params.isNotEmpty()) "?${params.joinToString("&")}" else ""
                fetch("$base/api/v1/manga/$idSeg/releases$qs", base)
                    .use { resp -> parseReleaseList(resp, idSeg) }
            }
        } else {
            null
        }
        SMangaUpdate(
            manga = detailsDeferred?.await() ?: manga,
            chapters = chaptersDeferred?.await() ?: chapters,
        )
    }

    override suspend fun getPageList(chapter: SChapter): List<Page> {
        val base = requireBaseUrl()
        return fetch("$base${chapter.url}", base)
            .use { resp -> parsePageList(resp, base) }
    }

    override fun getFilterList(): FilterList = FilterList(
        SortFilter(),
        CategoryFilter(),
    )

    private fun parseBrowsePage(response: Response): MangasPage {
        val root = JSONObject(response.body.string())
        val items = root.optJSONArray("items") ?: JSONArray()
        val list = ArrayList<SManga>(items.length())
        for (i in 0 until items.length()) {
            list.add(toSManga(items.getJSONObject(i)))
        }
        return MangasPage(list, root.optBoolean("hasNextPage", false))
    }

    private fun toSManga(obj: JSONObject): SManga = SManga.create().apply {
        url = obj.optString("id")
        title = obj.optString("title")
        thumbnail_url = obj.optString("coverUrl").ifEmpty { null }
        description = obj.optString("description").ifEmpty { null }
        val genres = obj.optJSONArray("genres")
        if (genres != null && genres.length() > 0) {
            val list = ArrayList<String>(genres.length())
            for (i in 0 until genres.length()) {
                val g = genres.optString(i)
                if (g.isNotEmpty()) list.add(g)
            }
            genre = list.joinToString(", ")
        }
        status = when (obj.optString("status")) {
            "RELEASING" -> SManga.ONGOING
            "FINISHED" -> SManga.COMPLETED
            "CANCELLED" -> SManga.CANCELLED
            "HIATUS" -> SManga.ON_HIATUS
            else -> SManga.UNKNOWN
        }
        initialized = obj.has("description")
    }

    private fun parseReleaseList(response: Response, seriesSeg: String): List<SChapter> {
        val root = JSONObject(response.body.string())
        val arr = root.optJSONArray("releases") ?: JSONArray()
        val chapters = ArrayList<SChapter>(arr.length())
        val policy = uncachedQueryValue()
        val policyPrefix = if (policy.isNotEmpty()) "uncached=${encodeSegment(policy)}&" else ""

        for (i in 0 until arr.length()) {
            val rel = arr.getJSONObject(i)
            val tok = rel.optString("releaseToken")
            val avail = rel.optString("availability")
            val dlProg = rel.optDouble("downloadProgress", 0.0)
            val seeders = rel.optInt("seeders", 0)
            val group = rel.optString("group")
            val format = rel.optString("format").uppercase()

            val badge = when (avail) {
                "local" -> "Local"
                "debrid_cached" -> "Debrid"
                "downloading" -> "Downloading · ${(dlProg * 100.0).coerceIn(0.0, 100.0).toInt()}%"
                "p2p_seeded" -> "P2P · $seeders seeds"
                else -> "Uncached"
            }
            val metaParts = ArrayList<String>(2)
            metaParts.add("[$badge]")
            if (group.isNotEmpty()) metaParts.add(group)
            val baseName = rel.optString("title").ifEmpty { rel.optString("torrentTitle") }
            val displayName = if ((format == "CBR" || format == "RAR") && !baseName.contains(format, ignoreCase = true)) {
                "$baseName ($format)"
            } else {
                baseName
            }

            chapters.add(
                SChapter.create().apply {
                    url = "/api/v1/stream/${encodeSegment(tok)}/pages?${policyPrefix}series=$seriesSeg"
                    name = displayName
                    scanlator = metaParts.joinToString(" ")
                    // Volume-only releases keep chapter_number = -1f so Vol. N never collides with Ch. N.
                    val chNum = rel.optDouble("chapterNumber", -1.0)
                    chapter_number = if (chNum >= 0.0) chNum.toFloat() else -1f
                    date_upload = rel.optLong("publishedAt", 0L) * 1000L
                },
            )
        }
        return chapters
    }

    private fun parsePageList(response: Response, base: String): List<Page> {
        val root = JSONObject(response.body.string())
        val tok = root.optString("releaseToken")
        val arr = root.optJSONArray("pages") ?: JSONArray()
        val policy = uncachedQueryValue()
        val pageParams = ArrayList<String>(2)
        if (policy.isNotEmpty()) pageParams.add("uncached=${encodeSegment(policy)}")
        if (downscaleEnabled) pageParams.add("downscale=1")
        val pageSuffix = if (pageParams.isNotEmpty()) "?${pageParams.joinToString("&")}" else ""
        val pages = ArrayList<Page>(arr.length())
        for (i in 0 until arr.length()) {
            val item = arr.getJSONObject(i)
            val idx = item.optInt("index", i)
            pages.add(Page(idx, imageUrl = "$base/api/v1/stream/${encodeSegment(tok)}/pages/$idx$pageSuffix"))
        }
        return pages
    }

    override fun setupPreferenceScreen(screen: PreferenceScreen) {
        val category = PreferenceCategory(screen.context).apply {
            title = "Server Configuration"
        }
        screen.addPreference(category)

        EditTextPreference(screen.context).apply {
            key = PREF_BASE_URL
            title = "Server URL"
            summary = "Base URL of your Komabox instance (e.g. http://192.168.1.10:4511)"
            setDefaultValue(DEFAULT_BASE_URL)
            dialogTitle = "Server URL"
        }.let(category::addPreference)

        EditTextPreference(screen.context).apply {
            key = PREF_API_TOKEN
            title = "Access Token"
            summary = "Bearer token if KOMABOX_ACCESS_TOKEN is enabled on the server"
            setDefaultValue("")
            dialogTitle = "Access Token"
        }.let(category::addPreference)

        ListPreference(screen.context).apply {
            key = PREF_CATEGORY
            title = "Category"
            entries = arrayOf("Default", "All Literature", "English", "Non-English", "Raw")
            entryValues = arrayOf("default", "3_0", "3_1", "3_2", "3_3")
            setDefaultValue(DEFAULT_CATEGORY)
            summary = "%s"
        }.let(category::addPreference)

        ListPreference(screen.context).apply {
            key = PREF_UNCACHED
            title = "Uncached Torrent Policy"
            entries = arrayOf(
                "Default",
                "P2P Fallback — Stream cached from Debrid; uncached via P2P",
                "Debrid-only — Queue uncached on Debrid; keep IP off P2P swarms",
                "Hide Uncached — Only show cached or local releases",
            )
            entryValues = arrayOf("default", "p2p", "debrid", "hide")
            setDefaultValue(DEFAULT_UNCACHED)
            summary = "%s"
        }.let(category::addPreference)

        CheckBoxPreference(screen.context).apply {
            key = PREF_DOWNSCALE
            title = "Downscale Images"
            setDefaultValue(false)
        }.let(category::addPreference)
    }

    private class SortFilter : Filter.Select<String>(
        "Sort By",
        arrayOf("Settings Default", "Popular (Seeders)", "Latest", "Active (Leechers)", "Most Completed"),
    ) {
        private val optionValues = arrayOf("", "seeders", "latest", "leechers", "downloads")
        fun selectedValue(): String = optionValues.getOrElse(state) { "" }
    }

    private class CategoryFilter : Filter.Select<String>(
        "Category",
        arrayOf("Settings Default", "All Literature", "English", "Non-English", "Raw"),
    ) {
        private val optionValues = arrayOf("", "3_0", "3_1", "3_2", "3_3")
        fun selectedValue(): String = optionValues.getOrElse(state) { "" }
    }

    private fun encodeSegment(v: String): String =
        URLEncoder.encode(v, "UTF-8").replace("+", "%20")

    companion object {
        private const val PREF_BASE_URL = "komabox_base_url"
        private const val PREF_API_TOKEN = "komabox_api_token"
        private const val PREF_CATEGORY = "komabox_category"
        private const val PREF_UNCACHED = "komabox_uncached"
        private const val PREF_DOWNSCALE = "komabox_downscale"

        private const val DEFAULT_BASE_URL = ""
        private const val DEFAULT_CATEGORY = "default"
        private const val DEFAULT_UNCACHED = "default"
        private const val MISSING_SERVER_URL_MESSAGE =
            "Komabox server URL is not set. Please configure in the extension settings."
        private const val ACCESS_TOKEN_REQUIRED_MESSAGE =
            "Komabox access token is not set. Please configure in the extension settings."
        private const val INVALID_ACCESS_TOKEN_MESSAGE =
            "Komabox access token is invalid. Please recheck the token in the extension settings."
        private const val AUTH_CODE_ACCESS_TOKEN_REQUIRED = "access_token_required"

        private fun unreachableServerMessage(base: String): String =
            "Couldn't reach Komabox at $base. Check that the server is running and that the Server URL in the extension settings is correct."

        private fun authErrorMessage(body: String): String {
            val code = try {
                JSONObject(body).optString("code")
            } catch (_: Exception) {
                ""
            }
            return if (code == AUTH_CODE_ACCESS_TOKEN_REQUIRED) {
                ACCESS_TOKEN_REQUIRED_MESSAGE
            } else {
                INVALID_ACCESS_TOKEN_MESSAGE
            }
        }
    }
}
