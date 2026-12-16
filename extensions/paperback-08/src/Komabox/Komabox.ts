// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  BadgeColor,
  Chapter,
  ChapterDetails,
  ChapterProviding,
  ContentRating,
  DUISection,
  HomePageSectionsProviding,
  HomeSection,
  HomeSectionType,
  MangaProviding,
  PagedResults,
  PartialSourceManga,
  Request,
  Response,
  SearchRequest,
  SearchResultsProviding,
  SourceInfo,
  SourceIntents,
  SourceManga,
  TagSection,
} from "@paperback/types";
import {
  authErrorMessage,
  createSettingsSection,
  DEFAULT_SERVER_URL,
  loadPrefs,
  requireServerUrl,
} from "./KomaboxSettings";
import {
  CATEGORY_LABEL,
  CATEGORY_OPTIONS,
  EXAMPLE_SERVER_URL,
  RELEASE_BADGE_DEBRID,
  RELEASE_BADGE_LOCAL,
  RELEASE_BADGE_UNCACHED,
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

const HOME_SECTIONS: Array<{ id: string; title: string }> = [
  { id: "seeders", title: "Popular — Seeders" },
  { id: "latest", title: "Latest Releases" },
  { id: "recent", title: SORT_LABEL_RECENT },
  { id: "leechers", title: "Active — Leechers" },
  { id: "downloads", title: SORT_LABEL_DOWNLOADS },
];

export const KomaboxInfo: SourceInfo = {
  version: "1.0.0",
  name: "Komabox",
  icon: "icon.png",
  author: "Komabox",
  authorWebsite: "https://github.com/komabox/komabox",
  description: "Self-hosted P2P and Debrid manga streaming server",
  contentRating: ContentRating.EVERYONE,
  websiteBaseURL: DEFAULT_SERVER_URL || EXAMPLE_SERVER_URL,
  language: "multi",
  sourceTags: [
    {
      text: "Self-Hosted",
      type: BadgeColor.BLUE,
    },
  ],
  intents:
    SourceIntents.MANGA_CHAPTERS |
    SourceIntents.HOMEPAGE_SECTIONS |
    SourceIntents.SETTINGS_UI,
};

export class Komabox
  implements
    HomePageSectionsProviding,
    SearchResultsProviding,
    MangaProviding,
    ChapterProviding
{
  stateManager = App.createSourceStateManager();

  requestManager = App.createRequestManager({
    requestsPerSecond: 10,
    requestTimeout: 30000,
    interceptor: {
      interceptRequest: async (request: Request): Promise<Request> => {
        const prefs = await loadPrefs(this.stateManager);
        request.headers = {
          ...(request.headers ?? {}),
        };
        if (prefs.apiToken && !request.headers["Authorization"]) {
          request.headers["Authorization"] = `Bearer ${prefs.apiToken}`;
        }
        return request;
      },
      interceptResponse: async (response: Response): Promise<Response> => {
        return response;
      },
    },
  });

  async getSourceMenu(): Promise<DUISection> {
    return createSettingsSection(this.stateManager);
  }

  private async fetchJSON<T>(path: string): Promise<T> {
    const prefs = await loadPrefs(this.stateManager);
    const baseUrl = requireServerUrl(prefs);
    const headers: Record<string, string> = { Accept: "application/json" };
    if (prefs.apiToken) {
      headers["Authorization"] = `Bearer ${prefs.apiToken}`;
    }
    const request = App.createRequest({
      url: `${baseUrl}${path}`,
      method: "GET",
      headers,
    });
    let response: Response;
    try {
      response = await this.requestManager.schedule(request, 1);
    } catch {
      throw new Error(unreachableServerMessage(baseUrl));
    }
    if (response.status === 401) {
      throw new Error(authErrorMessage(response.data ?? ""));
    }
    return JSON.parse(response.data ?? "{}") as T;
  }

  private toPartialManga(items: ApiSeriesSummary[] | undefined): PartialSourceManga[] {
    return (items ?? []).map((m) =>
      App.createPartialSourceManga({
        mangaId: m.id,
        title: m.title,
        image: m.coverUrl || "",
      }),
    );
  }

  async getHomePageSections(
    sectionCallback: (section: HomeSection) => void,
  ): Promise<void> {
    const prefs = await loadPrefs(this.stateManager);
    const catParam =
      prefs.category && prefs.category !== "default"
        ? `&category=${encodeURIComponent(prefs.category)}`
        : "";

    const sections = HOME_SECTIONS.map((def) =>
      App.createHomeSection({
        id: def.id,
        title: def.title,
        type: HomeSectionType.singleRowNormal,
        items: [],
        containsMoreItems: true,
      }),
    );

    for (const section of sections) {
      sectionCallback(section);
    }

    await Promise.all(
      sections.map(async (section) => {
        const data = await this.fetchJSON<ApiBrowseResponse>(
          `/api/v1/browse?sort=${encodeURIComponent(section.id)}${catParam}&page=1`,
        );
        section.items = this.toPartialManga(data.items);
        section.containsMoreItems = Boolean(data.hasNextPage);
        sectionCallback(section);
      }),
    );
  }

  async getViewMoreItems(
    homepageSectionId: string,
    metadata: { page?: number } | undefined,
  ): Promise<PagedResults> {
    const prefs = await loadPrefs(this.stateManager);
    const page = metadata?.page ?? 1;
    const catParam =
      prefs.category && prefs.category !== "default"
        ? `&category=${encodeURIComponent(prefs.category)}`
        : "";
    const data = await this.fetchJSON<ApiBrowseResponse>(
      `/api/v1/browse?sort=${encodeURIComponent(homepageSectionId)}${catParam}&page=${page}`,
    );
    return App.createPagedResults({
      results: this.toPartialManga(data.items),
      metadata: data.hasNextPage ? { page: page + 1 } : undefined,
    });
  }

  async getSearchTags(): Promise<TagSection[]> {
    return [
      App.createTagSection({
        id: "sort",
        label: SORT_BY_LABEL,
        tags: [
          App.createTag({ id: "sort:seeders", label: SORT_LABEL_SEEDERS }),
          App.createTag({ id: "sort:latest", label: SORT_LABEL_LATEST }),
          App.createTag({ id: "sort:recent", label: SORT_LABEL_RECENT }),
          App.createTag({ id: "sort:leechers", label: SORT_LABEL_LEECHERS }),
          App.createTag({ id: "sort:downloads", label: SORT_LABEL_DOWNLOADS }),
        ],
      }),
      App.createTagSection({
        id: "category",
        label: CATEGORY_LABEL,
        tags: CATEGORY_OPTIONS.slice(1).map(({ id, label }) =>
          App.createTag({ id: `cat:${id}`, label }),
        ),
      }),
    ];
  }

  async getSearchResults(
    query: SearchRequest,
    metadata: { page?: number } | undefined,
  ): Promise<PagedResults> {
    const prefs = await loadPrefs(this.stateManager);
    const page = metadata?.page ?? 1;
    const sortTag = query.includedTags?.find((t) => t.id.startsWith("sort:"));
    const catTag = query.includedTags?.find((t) => t.id.startsWith("cat:"));
    const sort = sortTag ? sortTag.id.slice("sort:".length) : "";
    const cat = catTag ? catTag.id.slice("cat:".length) : prefs.category;
    const q = (query.title ?? "").trim();

    const sortParam = sort ? `&sort=${encodeURIComponent(sort)}` : "";
    const catParam =
      cat && cat !== "default" ? `&category=${encodeURIComponent(cat)}` : "";
    const endpoint = q
      ? `/api/v1/search?q=${encodeURIComponent(q)}${catParam}&page=${page}${sortParam}`
      : `/api/v1/browse?page=${page}${catParam}${sortParam}`;

    const data = await this.fetchJSON<ApiBrowseResponse>(endpoint);
    return App.createPagedResults({
      results: this.toPartialManga(data.items),
      metadata: data.hasNextPage ? { page: page + 1 } : undefined,
    });
  }

  async getMangaDetails(mangaId: string): Promise<SourceManga> {
    const detail = await this.fetchJSON<ApiSeriesDetail>(
      `/api/v1/manga/${encodeURIComponent(mangaId)}`,
    );
    return App.createSourceManga({
      id: detail.id,
      mangaInfo: App.createMangaInfo({
        titles: [detail.title],
        image: detail.coverUrl || "",
        desc: detail.description || "",
        status: detail.status || "UNKNOWN",
        tags: detail.genres?.length
          ? [
              App.createTagSection({
                id: "genres",
                label: "Genres",
                tags: detail.genres.map((g) =>
                  App.createTag({ id: g.toLowerCase(), label: g }),
                ),
              }),
            ]
          : [],
      }),
    });
  }

  async getChapters(mangaId: string): Promise<Chapter[]> {
    const prefs = await loadPrefs(this.stateManager);
    const qs: string[] = [];
    if (prefs.uncachedPolicy && prefs.uncachedPolicy !== "default") {
      qs.push(`uncached=${encodeURIComponent(prefs.uncachedPolicy)}`);
    }
    if (prefs.category && prefs.category !== "default") {
      qs.push(`category=${encodeURIComponent(prefs.category)}`);
    }
    const querySuffix = qs.length > 0 ? `?${qs.join("&")}` : "";
    const data = await this.fetchJSON<ApiReleasesResponse>(
      `/api/v1/manga/${encodeURIComponent(mangaId)}/releases${querySuffix}`,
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

      return App.createChapter({
        id: rel.releaseToken,
        langCode: "en",
        chapNum:
          rel.chapterNumber !== undefined && rel.chapterNumber >= 0
            ? rel.chapterNumber
            : 0,
        volume:
          rel.volumeNumber !== undefined && rel.volumeNumber >= 0
            ? rel.volumeNumber
            : undefined,
        name: title,
        group: parts.join(" "),
        time: rel.publishedAt ? new Date(rel.publishedAt * 1000) : undefined,
        sortingIndex: idx,
      });
    });
  }

  async getChapterDetails(
    mangaId: string,
    chapterId: string,
  ): Promise<ChapterDetails> {
    const prefs = await loadPrefs(this.stateManager);
    const baseUrl = requireServerUrl(prefs);
    const hasPolicy = Boolean(
      prefs.uncachedPolicy && prefs.uncachedPolicy !== "default",
    );
    const policyParam = hasPolicy
      ? `uncached=${encodeURIComponent(prefs.uncachedPolicy)}`
      : "";
    const pagesQS = policyParam ? `?${policyParam}` : "";
    const data = await this.fetchJSON<ApiPagesResponse>(
      `/api/v1/stream/${encodeURIComponent(chapterId)}/pages${pagesQS}`,
    );
    const pageParams = [
      ...(policyParam ? [policyParam] : []),
      ...(prefs.downscale ? ["downscale=1"] : []),
      ...(prefs.apiToken ? [`token=${encodeURIComponent(prefs.apiToken)}`] : []),
    ];
    const pageQS = pageParams.length > 0 ? `?${pageParams.join("&")}` : "";
    const pages = (data.pages ?? []).map(
      (p) =>
        `${baseUrl}/api/v1/stream/${encodeURIComponent(data.releaseToken)}/pages/${p.index}${pageQS}`,
    );
    return App.createChapterDetails({
      id: chapterId,
      mangaId,
      pages,
    });
  }
}
