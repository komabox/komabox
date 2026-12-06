package eu.kanade.tachiyomi.extension.all.komabox

import android.app.Application
import android.content.SharedPreferences
import androidx.preference.EditTextPreference
import androidx.preference.ListPreference
import androidx.preference.PreferenceScreen
import eu.kanade.tachiyomi.network.GET
import eu.kanade.tachiyomi.network.awaitSuccess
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
import java.net.URLEncoder

class Komabox : HttpSource(), ConfigurableSource {

    override val name = "Komabox"
    override val lang = "all"
    override val supportsLatest = true

    private val preferences: SharedPreferences by lazy {
        Injekt.get<Application>().getSharedPreferences("source_$id", 0x0000)
    }

    override val baseUrl: String
        get() = preferences.getString(PREF_BASE_URL, DEFAULT_BASE_URL)!!
            .trim()
            .trimEnd('/')
            .ifEmpty { DEFAULT_BASE_URL }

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

    private val defaultBrowseOrder: String
        get() = preferences.getString(PREF_BROWSE_ORDER, DEFAULT_BROWSE_ORDER)
            ?.trim()
            ?.ifEmpty { DEFAULT_BROWSE_ORDER }
            ?: DEFAULT_BROWSE_ORDER

    override fun headersBuilder(): Headers.Builder {
        val builder = super.headersBuilder()
        val token = apiToken
        if (token.isNotEmpty()) {
            builder.add("Authorization", "Bearer $token")
        }
        return builder
    }

    override fun getMangaUrl(manga: SManga): String =
        "$baseUrl/api/v1/manga/${encodeSegment(manga.url)}"

    override fun getChapterUrl(chapter: SChapter): String =
        "$baseUrl${chapter.url}"

    override suspend fun getPopularManga(page: Int): MangasPage {
        val sort = if (defaultBrowseOrder == "latest") "latest" else "seeders"
        return client.newCall(GET("$baseUrl/api/v1/browse?sort=$sort&category=$nyaaCategory&page=$page", headers))
            .awaitSuccess()
            .use(::parseBrowsePage)
    }

    override suspend fun getLatestUpdates(page: Int): MangasPage =
        client.newCall(GET("$baseUrl/api/v1/browse?sort=latest&category=$nyaaCategory&page=$page", headers))
            .awaitSuccess()
            .use(::parseBrowsePage)

    override suspend fun getSearchManga(page: Int, query: String, filters: FilterList): MangasPage {
        var sort = if (defaultBrowseOrder == "latest") "latest" else "seeders"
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

        val trimmed = query.trim()
        val url = if (trimmed.isEmpty()) {
            "$baseUrl/api/v1/browse?sort=$sort&category=$cat&page=$page"
        } else {
            val encoded = URLEncoder.encode(trimmed, "UTF-8")
            "$baseUrl/api/v1/search?q=$encoded&sort=$sort&category=$cat&page=$page"
        }
        return client.newCall(GET(url, headers))
            .awaitSuccess()
            .use(::parseBrowsePage)
    }

    override suspend fun getMangaUpdate(
        manga: SManga,
        chapters: List<SChapter>,
        fetchDetails: Boolean,
        fetchChapters: Boolean,
    ): SMangaUpdate = coroutineScope {
        val idSeg = encodeSegment(manga.url)
        val detailsDeferred = if (fetchDetails) {
            async {
                client.newCall(GET("$baseUrl/api/v1/manga/$idSeg", headers))
                    .awaitSuccess()
                    .use { resp -> toSManga(JSONObject(resp.body.string())) }
            }
        } else {
            null
        }
        val chaptersDeferred = if (fetchChapters) {
            async {
                val policy = encodeSegment(uncachedPolicy)
                val cat = encodeSegment(nyaaCategory)
                client.newCall(GET("$baseUrl/api/v1/manga/$idSeg/releases?uncached=$policy&category=$cat", headers))
                    .awaitSuccess()
                    .use(::parseReleaseList)
            }
        } else {
            null
        }
        SMangaUpdate(
            manga = detailsDeferred?.await() ?: manga,
            chapters = chaptersDeferred?.await() ?: chapters,
        )
    }

    override suspend fun getPageList(chapter: SChapter): List<Page> =
        client.newCall(GET("$baseUrl${chapter.url}", headers))
            .awaitSuccess()
            .use { resp -> parsePageList(resp) }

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

    private fun parseReleaseList(response: Response): List<SChapter> {
        val root = JSONObject(response.body.string())
        val arr = root.optJSONArray("releases") ?: JSONArray()
        val chapters = ArrayList<SChapter>(arr.length())
        val policy = encodeSegment(uncachedPolicy)

        for (i in 0 until arr.length()) {
            val rel = arr.getJSONObject(i)
            val tok = rel.optString("releaseToken")
            val avail = rel.optString("availability")
            val seeders = rel.optInt("seeders", 0)
            val group = rel.optString("group")
            val format = rel.optString("format").uppercase()

            val badge = when (avail) {
                "local" -> "Local"
                "debrid_cached" -> "Debrid"
                "p2p_seeded" -> "P2P · $seeders seeds"
                else -> "Uncached"
            }
            val metaParts = ArrayList<String>(3)
            metaParts.add("[$badge]")
            if (format.isNotEmpty()) metaParts.add(format)
            if (group.isNotEmpty()) metaParts.add(group)

            chapters.add(
                SChapter.create().apply {
                    url = "/api/v1/stream/${encodeSegment(tok)}/pages?uncached=$policy"
                    name = rel.optString("title").ifEmpty { rel.optString("torrentTitle") }
                    scanlator = metaParts.joinToString(" · ")
                    // Volume-only releases keep chapter_number = -1f so Vol. N never collides with Ch. N.
                    val chNum = rel.optDouble("chapterNumber", -1.0)
                    chapter_number = if (chNum >= 0.0) chNum.toFloat() else -1f
                    date_upload = rel.optLong("publishedAt", 0L) * 1000L
                },
            )
        }
        return chapters
    }

    private fun parsePageList(response: Response): List<Page> {
        val root = JSONObject(response.body.string())
        val tok = root.optString("releaseToken")
        val arr = root.optJSONArray("pages") ?: JSONArray()
        val policy = encodeSegment(uncachedPolicy)
        val pages = ArrayList<Page>(arr.length())
        for (i in 0 until arr.length()) {
            val item = arr.getJSONObject(i)
            val idx = item.optInt("index", i)
            pages.add(Page(idx, imageUrl = "$baseUrl/api/v1/stream/${encodeSegment(tok)}/pages/$idx?uncached=$policy"))
        }
        return pages
    }

    override fun setupPreferenceScreen(screen: PreferenceScreen) {
        EditTextPreference(screen.context).apply {
            key = PREF_BASE_URL
            title = "Komabox Server URL"
            summary = "Base URL of your Komabox instance (e.g. http://192.168.1.10:8080)"
            setDefaultValue(DEFAULT_BASE_URL)
            dialogTitle = "Server URL"
        }.let(screen::addPreference)

        EditTextPreference(screen.context).apply {
            key = PREF_API_TOKEN
            title = "API Token (Optional)"
            summary = "Bearer token if KOMABOX_API_TOKEN is enabled on the server"
            setDefaultValue("")
            dialogTitle = "API Token"
        }.let(screen::addPreference)

        ListPreference(screen.context).apply {
            key = PREF_CATEGORY
            title = "Nyaa Category"
            entries = arrayOf("All Literature (3_0)", "English (3_1)", "Non-English (3_2)", "Raw (3_3)")
            entryValues = arrayOf("3_0", "3_1", "3_2", "3_3")
            setDefaultValue(DEFAULT_CATEGORY)
            summary = "%s"
        }.let(screen::addPreference)

        ListPreference(screen.context).apply {
            key = PREF_UNCACHED
            title = "Uncached Torrent Policy"
            entries = arrayOf(
                "P2P Fallback — Stream cached from Debrid; uncached via P2P",
                "Debrid-Only — Queue uncached on Debrid; keep IP off P2P swarms",
                "Hide Uncached — Only show cached or local releases",
            )
            entryValues = arrayOf("p2p", "debrid", "hide")
            setDefaultValue(DEFAULT_UNCACHED)
            summary = "%s"
        }.let(screen::addPreference)

        ListPreference(screen.context).apply {
            key = PREF_BROWSE_ORDER
            title = "Default Browse Order"
            entries = arrayOf("Popular First (Seeders)", "Latest First")
            entryValues = arrayOf("seeders", "latest")
            setDefaultValue(DEFAULT_BROWSE_ORDER)
            summary = "%s"
        }.let(screen::addPreference)
    }

    private class SortFilter : Filter.Select<String>(
        "Sort By",
        arrayOf("Popular (Seeders)", "Latest", "Active (Leechers)", "Most Completed"),
    ) {
        private val values = arrayOf("seeders", "latest", "leechers", "downloads")
        fun selectedValue(): String = values.getOrElse(state) { "seeders" }
    }

    private class CategoryFilter : Filter.Select<String>(
        "Category",
        arrayOf("Settings Default", "All Literature (3_0)", "English (3_1)", "Non-English (3_2)", "Raw (3_3)"),
    ) {
        private val values = arrayOf("", "3_0", "3_1", "3_2", "3_3")
        fun selectedValue(): String = values.getOrElse(state) { "" }
    }

    // Legacy abstract overrides unused when suspend overrides are implemented.
    override fun popularMangaRequest(page: Int) = throw UnsupportedOperationException("Not used")
    override fun popularMangaParse(response: Response) = throw UnsupportedOperationException("Not used")
    override fun latestUpdatesRequest(page: Int) = throw UnsupportedOperationException("Not used")
    override fun latestUpdatesParse(response: Response) = throw UnsupportedOperationException("Not used")
    override fun searchMangaRequest(page: Int, query: String, filters: FilterList) = throw UnsupportedOperationException("Not used")
    override fun searchMangaParse(response: Response) = throw UnsupportedOperationException("Not used")
    override fun mangaDetailsParse(response: Response) = throw UnsupportedOperationException("Not used")
    override fun chapterListParse(response: Response) = throw UnsupportedOperationException("Not used")
    override fun pageListParse(response: Response) = throw UnsupportedOperationException("Not used")
    override fun imageUrlParse(response: Response) = throw UnsupportedOperationException("Not used")

    private fun encodeSegment(v: String): String =
        URLEncoder.encode(v, "UTF-8").replace("+", "%20")

    companion object {
        private const val PREF_BASE_URL = "komabox_base_url"
        private const val PREF_API_TOKEN = "komabox_api_token"
        private const val PREF_CATEGORY = "komabox_category"
        private const val PREF_UNCACHED = "komabox_uncached"
        private const val PREF_BROWSE_ORDER = "komabox_browse_order"

        private const val DEFAULT_BASE_URL = "http://10.0.2.2:8080"
        private const val DEFAULT_CATEGORY = "3_1"
        private const val DEFAULT_UNCACHED = "p2p"
        private const val DEFAULT_BROWSE_ORDER = "seeders"
    }
}
