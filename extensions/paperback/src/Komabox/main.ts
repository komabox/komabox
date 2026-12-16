// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  Chapter,
  ChapterDetails,
  ChapterProviding,
  ContentRating,
  DiscoverSection,
  DiscoverSectionItem,
  DiscoverSectionProviding,
  DiscoverSectionType,
  Extension,
  Form,
  MangaProviding,
  PagedResults,
  SearchFilter,
  SearchQuery,
  SearchResultItem,
  SearchResultsProviding,
  SettingsFormProviding,
  SourceManga,
} from "@paperback/types";
import {
  authErrorMessage,
  KomaboxSettingsForm,
  loadPrefs,
  requireServerUrl,
} from "./KomaboxSettings";
import {
  CATEGORY_LABEL,
  CATEGORY_OPTIONS,
  RELEASE_BADGE_DEBRID,
  RELEASE_BADGE_LOCAL,
  RELEASE_BADGE_UNCACHED,
  SETTINGS_DEFAULT_LABEL,
  SORT_BY_LABEL,
  SORT_LABEL_DOWNLOADS,
  SORT_LABEL_LEECHERS,
  SORT_LABEL_LATEST,
  SORT_LABEL_RECENT,
  SORT_LABEL_SEEDERS,
  releaseDownloadingBadge,
  releaseP2pSeededBadge,
  unreachableServerMessage,
} from "./messages";

interface ApiSeriesSummary {
  id: string;
  title: string;
  coverUrl?: string;
  status?: string;
  genres?: string[];
}

interface ApiSeriesDetail extends ApiSeriesSummary {
  description?: string;
}

interface ApiBrowseResponse {
  items?: ApiSeriesSummary[];
  hasNextPage?: boolean;
}

interface ApiRelease {
  releaseToken: string;
  title?: string;
  torrentTitle?: string;
  group?: string;
  volumeNumber?: number;
  chapterNumber?: number;
  seeders?: number;
  publishedAt?: number;
  availability?: string;
  downloadProgress?: number;
  format?: string;
}

interface ApiReleasesResponse {
  releases?: ApiRelease[];
}

interface ApiPagesResponse {
  releaseToken: string;
  pages?: Array<{ index: number; name?: string }>;
}

export class KomaboxExtension
  implements
    Extension,
    DiscoverSectionProviding,
    SearchResultsProviding,
    MangaProviding,
    ChapterProviding,
    SettingsFormProviding
{
  async initialise(): Promise<void> {}

  async getSettingsForm(): Promise<Form> {
    return new KomaboxSettingsForm();
  }

  private async fetchJSON<T>(path: string): Promise<T> {
    const prefs = loadPrefs();
    const baseUrl = requireServerUrl(prefs);
    const headers: Record<string, string> = { Accept: "application/json" };
    if (prefs.apiToken) {
      headers["Authorization"] = `Bearer ${prefs.apiToken}`;
    }
    let responseStatus: number;
    let buffer: ArrayBuffer;
    try {
      const [response, responseBuffer] = await Application.scheduleRequest({
        url: `${baseUrl}${path}`,
        method: "GET",
        headers,
      });
      responseStatus = response.status;
      buffer = responseBuffer;
    } catch {
      throw new Error(unreachableServerMessage(baseUrl));
    }
    if (responseStatus === 401) {
      throw new Error(authErrorMessage(Application.arrayBufferToUTF8String(buffer)));
    }
    return JSON.parse(Application.arrayBufferToUTF8String(buffer)) as T;
  }

  async getDiscoverSections(): Promise<DiscoverSection[]> {
    return [
      { id: "seeders", title: "Popular — Seeders", type: DiscoverSectionType.simpleCarousel },
      { id: "latest", title: "Latest Releases", type: DiscoverSectionType.simpleCarousel },
      { id: "recent", title: SORT_LABEL_RECENT, type: DiscoverSectionType.simpleCarousel },
      { id: "leechers", title: "Active — Leechers", type: DiscoverSectionType.simpleCarousel },
      { id: "downloads", title: SORT_LABEL_DOWNLOADS, type: DiscoverSectionType.simpleCarousel },
    ];
  }

  async getDiscoverSectionItems(
    section: DiscoverSection,
    metadata: { page?: number } | undefined,
  ): Promise<PagedResults<DiscoverSectionItem>> {
    const prefs = loadPrefs();
    const page = metadata?.page ?? 1;
    const catParam =
      prefs.category && prefs.category !== "default"
        ? `&category=${encodeURIComponent(prefs.category)}`
        : "";
    const data = await this.fetchJSON<ApiBrowseResponse>(
      `/api/v1/browse?sort=${encodeURIComponent(section.id)}${catParam}&page=${page}`,
    );
    const items: DiscoverSectionItem[] = (data.items ?? []).map((m) => ({
      type: "simpleCarouselItem",
      mangaId: m.id,
      title: m.title,
      imageUrl: m.coverUrl || "",
      contentRating: ContentRating.EVERYONE,
    }));
    return {
      items,
      metadata: data.hasNextPage ? { page: page + 1 } : undefined,
    };
  }

  async getSearchFilters(): Promise<SearchFilter[]> {
    return [
      {
        id: "sort",
        type: "dropdown",
        title: SORT_BY_LABEL,
        options: [
          { id: "", value: SETTINGS_DEFAULT_LABEL },
          { id: "seeders", value: SORT_LABEL_SEEDERS },
          { id: "latest", value: SORT_LABEL_LATEST },
          { id: "recent", value: SORT_LABEL_RECENT },
          { id: "leechers", value: SORT_LABEL_LEECHERS },
          { id: "downloads", value: SORT_LABEL_DOWNLOADS },
        ],
        value: "",
      },
      {
        id: "category",
        type: "dropdown",
        title: CATEGORY_LABEL,
        options: [
          { id: "", value: SETTINGS_DEFAULT_LABEL },
          ...CATEGORY_OPTIONS.slice(1).map(({ id, label }) => ({ id, value: label })),
        ],
        value: "",
      },
    ];
  }

  async getSearchResults(
    query: SearchQuery,
    metadata: { page?: number } | undefined,
  ): Promise<PagedResults<SearchResultItem>> {
    const prefs = loadPrefs();
    const page = metadata?.page ?? 1;
    const sortFilter = query.filters?.find((f) => f.id === "sort")?.value as string | undefined;
    const catFilter = query.filters?.find((f) => f.id === "category")?.value as string | undefined;
    const sort = sortFilter || "";
    const cat = catFilter || prefs.category;
    const q = (query.title ?? "").trim();

    const sortParam = sort ? `&sort=${encodeURIComponent(sort)}` : "";
    const catParam = cat && cat !== "default" ? `&category=${encodeURIComponent(cat)}` : "";
    const endpoint = q
      ? `/api/v1/search?q=${encodeURIComponent(q)}${catParam}&page=${page}${sortParam}`
      : `/api/v1/browse?page=${page}${catParam}${sortParam}`;

    const data = await this.fetchJSON<ApiBrowseResponse>(endpoint);
    const items: SearchResultItem[] = (data.items ?? []).map((m) => ({
      mangaId: m.id,
      title: m.title,
      imageUrl: m.coverUrl || "",
      contentRating: ContentRating.EVERYONE,
    }));
    return {
      items,
      metadata: data.hasNextPage ? { page: page + 1 } : undefined,
    };
  }

  async getMangaDetails(mangaId: string): Promise<SourceManga> {
    const detail = await this.fetchJSON<ApiSeriesDetail>(`/api/v1/manga/${encodeURIComponent(mangaId)}`);
    return {
      mangaId: detail.id,
      mangaInfo: {
        primaryTitle: detail.title,
        secondaryTitles: [],
        thumbnailUrl: detail.coverUrl || "",
        synopsis: detail.description || "",
        status: detail.status || "UNKNOWN",
        contentRating: ContentRating.EVERYONE,
        tagGroups: detail.genres?.length
          ? [{ id: "genres", title: "Genres", tags: detail.genres.map((g) => ({ id: g.toLowerCase(), title: g })) }]
          : [],
      },
    };
  }

  async getChapters(sourceManga: SourceManga): Promise<Chapter[]> {
    const prefs = loadPrefs();
    const qs: string[] = [];
    if (prefs.uncachedPolicy && prefs.uncachedPolicy !== "default") {
      qs.push(`uncached=${encodeURIComponent(prefs.uncachedPolicy)}`);
    }
    if (prefs.category && prefs.category !== "default") {
      qs.push(`category=${encodeURIComponent(prefs.category)}`);
    }
    const querySuffix = qs.length > 0 ? `?${qs.join("&")}` : "";
    const data = await this.fetchJSON<ApiReleasesResponse>(
      `/api/v1/manga/${encodeURIComponent(sourceManga.mangaId)}/releases${querySuffix}`,
    );
    return (data.releases ?? []).map((rel, idx) => {
      const badge =
        rel.availability === "local"
          ? RELEASE_BADGE_LOCAL
          : rel.availability === "debrid_cached"
            ? RELEASE_BADGE_DEBRID
            : rel.availability === "downloading"
              ? releaseDownloadingBadge(
                  Math.min(100, Math.max(0, Math.floor((rel.downloadProgress ?? 0) * 100))),
                )
              : rel.availability === "p2p_seeded"
                ? releaseP2pSeededBadge(rel.seeders ?? 0)
                : RELEASE_BADGE_UNCACHED;
      const parts = [`[${badge}]`];
      if (rel.group) parts.push(rel.group);
      const format = rel.format?.toUpperCase() ?? "";
      const baseTitle = rel.title || rel.torrentTitle || `Release ${idx + 1}`;
      const title =
        (format === "CBR" || format === "RAR") &&
        !baseTitle.toUpperCase().includes(format)
          ? `${baseTitle} (${format})`
          : baseTitle;

      return {
        chapterId: rel.releaseToken,
        sourceManga,
        langCode: "en",
        chapNum: rel.chapterNumber !== undefined && rel.chapterNumber >= 0 ? rel.chapterNumber : 0,
        volume: rel.volumeNumber !== undefined && rel.volumeNumber >= 0 ? rel.volumeNumber : undefined,
        title,
        version: parts.join(" "),
        publishDate: rel.publishedAt ? new Date(rel.publishedAt * 1000) : undefined,
        sortingIndex: idx,
      };
    });
  }

  async getChapterDetails(chapter: Chapter): Promise<ChapterDetails> {
    const prefs = loadPrefs();
    const baseUrl = requireServerUrl(prefs);
    const hasPolicy = Boolean(prefs.uncachedPolicy && prefs.uncachedPolicy !== "default");
    const policyParam = hasPolicy ? `uncached=${encodeURIComponent(prefs.uncachedPolicy)}` : "";
    const pagesQS = policyParam ? `?${policyParam}` : "";
    const data = await this.fetchJSON<ApiPagesResponse>(
      `/api/v1/stream/${encodeURIComponent(chapter.chapterId)}/pages${pagesQS}`,
    );
    const pageParams = [
      ...(policyParam ? [policyParam] : []),
      ...(prefs.downscale ? ["downscale=1"] : []),
      ...(prefs.apiToken ? [`token=${encodeURIComponent(prefs.apiToken)}`] : []),
    ];
    const pageQS = pageParams.length > 0 ? `?${pageParams.join("&")}` : "";
    const pages = (data.pages ?? []).map(
      (p) => `${baseUrl}/api/v1/stream/${encodeURIComponent(data.releaseToken)}/pages/${p.index}${pageQS}`,
    );
    return {
      id: chapter.chapterId,
      mangaId: chapter.sourceManga.mangaId,
      pages,
    };
  }
}

export const Komabox = new KomaboxExtension();
