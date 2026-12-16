// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

#![no_std]

use aidoku::{
	alloc::{vec, String, Vec},
	helpers::uri::encode_uri_component,
	imports::{defaults::defaults_get, net::Request, std::send_partial_result},
	prelude::*,
	AidokuError, Chapter, ContentRating, FilterValue, Home, HomeComponent, HomeComponentValue,
	HomeLayout, HomePartialResult, Link, Listing, ListingProvider, Manga, MangaPageResult,
	MangaStatus, MangaWithChapter, Page, PageContent, Result, Source, Viewer,
};
use serde::{de::DeserializeOwned, Deserialize};

const DEFAULT_BASE_URL: &str = "";
const MISSING_SERVER_URL_MESSAGE: &str =
	"Komabox server URL is not set. Please configure in the extension settings.";
const ACCESS_TOKEN_REQUIRED_MESSAGE: &str =
	"Komabox access token is not set. Please configure in the extension settings.";
const INVALID_ACCESS_TOKEN_MESSAGE: &str =
	"Komabox access token is invalid. Please recheck the token in the extension settings.";

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ApiSeriesSummary {
	id: String,
	#[serde(default)]
	title: String,
	#[serde(default)]
	cover_url: String,
	#[serde(default)]
	status: String,
	#[serde(default)]
	genres: Vec<String>,
	#[serde(default)]
	latest_at: i64,
	#[serde(default)]
	latest_title: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ApiSeriesDetail {
	id: String,
	#[serde(default)]
	title: String,
	#[serde(default)]
	cover_url: String,
	#[serde(default)]
	description: String,
	#[serde(default)]
	status: String,
	#[serde(default)]
	genres: Vec<String>,
	#[serde(default)]
	latest_at: i64,
	#[serde(default)]
	latest_title: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ApiBrowseResponse {
	#[serde(default)]
	items: Vec<ApiSeriesSummary>,
	#[serde(default)]
	has_next_page: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ApiRelease {
	release_token: String,
	#[serde(default)]
	series_title: String,
	#[serde(default)]
	title: String,
	#[serde(default)]
	torrent_title: String,
	#[serde(default)]
	group: String,
	#[serde(default)]
	volume_number: f32,
	#[serde(default)]
	chapter_number: f32,
	#[serde(default)]
	seeders: i32,
	#[serde(default)]
	published_at: i64,
	#[serde(default)]
	availability: String,
	#[serde(default)]
	download_progress: f32,
	#[serde(default)]
	format: String,
}

#[derive(Deserialize)]
struct ApiReleasesResponse {
	#[serde(default)]
	releases: Vec<ApiRelease>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ApiPageInfo {
	index: i32,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ApiPagesResponse {
	release_token: String,
	#[serde(default)]
	pages: Vec<ApiPageInfo>,
}

#[derive(Deserialize)]
struct ApiErrorBody {
	#[serde(default)]
	code: String,
}

struct Komabox;

fn pref_string(key: &str, fallback: &str) -> String {
	let raw = defaults_get::<String>(key).unwrap_or_else(|| String::from(fallback));
	let trimmed = raw.trim();
	if trimmed.is_empty() {
		String::from(fallback)
	} else {
		String::from(trimmed)
	}
}

fn normalize_base_url(raw: &str) -> Option<String> {
	let trimmed = raw.trim().trim_end_matches('/');
	if trimmed.is_empty() {
		None
	} else {
		Some(String::from(trimmed))
	}
}

fn configured_base_url() -> Option<String> {
	let stored = defaults_get::<String>("server_url").unwrap_or_default();
	normalize_base_url(&stored).or_else(|| normalize_base_url(DEFAULT_BASE_URL))
}

fn require_base_url() -> Result<String> {
	configured_base_url().ok_or_else(|| AidokuError::message(MISSING_SERVER_URL_MESSAGE))
}

fn network_error(base: &str) -> AidokuError {
	AidokuError::message(format!(
		"Couldn't reach Komabox at {base}. Check that the server is running and that the Server URL in the extension settings is correct."
	))
}

fn map_request_error<T>(base: &str, result: Result<T>) -> Result<T> {
	result.map_err(|err| match err {
		AidokuError::RequestError(_) => network_error(base),
		other => other,
	})
}

fn auth_error(code: &str) -> AidokuError {
	let message = if code == "access_token_required" {
		ACCESS_TOKEN_REQUIRED_MESSAGE
	} else {
		INVALID_ACCESS_TOKEN_MESSAGE
	};
	AidokuError::message(message)
}

fn parse_json_response<T: DeserializeOwned>(
	response: aidoku::imports::net::Response,
	base: &str,
) -> Result<T> {
	if response.status_code() == 401 {
		let code = response
			.get_json_owned::<ApiErrorBody>()
			.map(|body| body.code)
			.unwrap_or_default();
		return Err(auth_error(&code));
	}
	map_request_error(base, response.get_json_owned::<T>())
}

fn fetch_json<T: DeserializeOwned>(url: &str, base: &str) -> Result<T> {
	let request = map_request_error(base, authorized_get(url))?;
	let response = request.send().map_err(|_| network_error(base))?;
	parse_json_response(response, base)
}

fn api_token() -> String {
	defaults_get::<String>("api_token")
		.map(|s| String::from(s.trim()))
		.unwrap_or_default()
}

fn nyaa_category() -> String {
	pref_string("nyaa_category", "default")
}

fn uncached_policy() -> String {
	pref_string("uncached_policy", "default")
}

fn downscale_enabled() -> bool {
	defaults_get::<bool>("downscale").unwrap_or(false)
}

fn build_browse_url(base: &str, query: &str, cat: &str, sort: &str, page: i32) -> String {
	let mut url = if query.is_empty() {
		format!("{base}/api/v1/browse?page={page}")
	} else {
		format!(
			"{base}/api/v1/search?q={}&page={page}",
			encode_uri_component(query)
		)
	};
	if !cat.is_empty() && cat != "default" {
		url.push_str("&category=");
		url.push_str(&encode_uri_component(cat));
	}
	if !sort.is_empty() {
		url.push_str("&sort=");
		url.push_str(&encode_uri_component(sort));
	}
	url
}

fn authorized_get(url: &str) -> Result<Request> {
	let mut req = Request::get(url)?;
	let token = api_token();
	if !token.is_empty() {
		req = req.header("Authorization", &format!("Bearer {token}"));
	}
	Ok(req)
}

fn parse_status(status: &str) -> MangaStatus {
	match status {
		"RELEASING" => MangaStatus::Ongoing,
		"FINISHED" => MangaStatus::Completed,
		"CANCELLED" => MangaStatus::Cancelled,
		"HIATUS" => MangaStatus::Hiatus,
		_ => MangaStatus::Unknown,
	}
}

fn manga_web_url(base: &str, key: &str, release_token: Option<&str>) -> String {
	let mut url = format!("{base}/manga/{}", encode_uri_component(key));
	let mut has_query = false;
	if let Some(tok) = release_token {
		if !tok.is_empty() {
			url.push_str("?release=");
			url.push_str(&encode_uri_component(tok));
			has_query = true;
		}
	}
	let token = api_token();
	if !token.is_empty() {
		url.push(if has_query { '&' } else { '?' });
		url.push_str("token=");
		url.push_str(&encode_uri_component(&token));
	}
	url
}

fn summary_to_manga(m: ApiSeriesSummary, base: &str) -> Manga {
	let key = m.id;
	let web_url = manga_web_url(base, &key, None);
	Manga {
		key,
		title: m.title,
		cover: (!m.cover_url.is_empty()).then_some(m.cover_url),
		url: Some(web_url),
		tags: (!m.genres.is_empty()).then_some(m.genres),
		status: parse_status(&m.status),
		content_rating: ContentRating::Safe,
		viewer: Viewer::RightToLeft,
		..Default::default()
	}
}

fn summary_to_link(m: ApiSeriesSummary, base: &str) -> Link {
	Link::from(summary_to_manga(m, base))
}

fn summary_to_manga_with_chapter(m: ApiSeriesSummary, base: &str) -> MangaWithChapter {
	let date_uploaded = (m.latest_at > 0).then_some(m.latest_at);
	let title = (!m.latest_title.is_empty()).then(|| m.latest_title.clone());
	let manga = summary_to_manga(m, base);
	MangaWithChapter {
		manga,
		chapter: Chapter {
			title,
			date_uploaded,
			..Default::default()
		},
	}
}

fn detail_to_manga(m: ApiSeriesDetail, base: &str) -> Manga {
	let key = m.id;
	let web_url = manga_web_url(base, &key, None);
	Manga {
		key,
		title: m.title,
		cover: (!m.cover_url.is_empty()).then_some(m.cover_url),
		description: (!m.description.is_empty()).then_some(m.description),
		url: Some(web_url),
		tags: (!m.genres.is_empty()).then_some(m.genres),
		status: parse_status(&m.status),
		content_rating: ContentRating::Safe,
		viewer: Viewer::RightToLeft,
		..Default::default()
	}
}

impl Source for Komabox {
	fn new() -> Self {
		Self
	}

	fn get_search_manga_list(
		&self,
		query: Option<String>,
		page: i32,
		filters: Vec<FilterValue>,
	) -> Result<MangaPageResult> {
		let base = require_base_url()?;
		let mut sort = String::new();
		let mut cat = nyaa_category();

		for f in filters {
			if let FilterValue::Select { id, value } = f {
				if id == "sort" && !value.is_empty() {
					sort = value;
				} else if id == "category" && !value.is_empty() {
					cat = value;
				}
			}
		}

		let trimmed = query.as_deref().unwrap_or("").trim();
		let url = build_browse_url(&base, trimmed, &cat, &sort, page);

		let resp: ApiBrowseResponse = fetch_json(&url, &base)?;
		let entries = resp
			.items
			.into_iter()
			.map(|m| summary_to_manga(m, &base))
			.collect();
		Ok(MangaPageResult {
			entries,
			has_next_page: resp.has_next_page,
		})
	}

	fn get_manga_update(
		&self,
		mut manga: Manga,
		needs_details: bool,
		needs_chapters: bool,
	) -> Result<Manga> {
		let base = require_base_url()?;
		let key_enc = encode_uri_component(&manga.key);
		if needs_details {
			let url = format!("{base}/api/v1/manga/{key_enc}");
			let detail: ApiSeriesDetail = fetch_json(&url, &base)?;
			let detail_manga = detail_to_manga(detail, &base);
			let title = detail_manga.title.clone();
			manga.copy_from(detail_manga);
			if !title.is_empty() {
				manga.title = title;
			}
		}
		if needs_chapters {
			let policy = uncached_policy();
			let cat = nyaa_category();
			let mut params: Vec<String> = Vec::new();
			if !policy.is_empty() && policy != "default" {
				params.push(format!("uncached={}", encode_uri_component(&policy)));
			}
			if !cat.is_empty() && cat != "default" {
				params.push(format!("category={}", encode_uri_component(&cat)));
			}
			let qs = if params.is_empty() {
				String::new()
			} else {
				format!("?{}", params.join("&"))
			};
			let url = format!("{base}/api/v1/manga/{key_enc}/releases{qs}");
			let resp: ApiReleasesResponse = fetch_json(&url, &base)?;
			let chapters = resp
				.releases
				.into_iter()
				.map(|rel| {
					let badge = match rel.availability.as_str() {
						"local" => String::from("Local"),
						"debrid_cached" => String::from("Debrid"),
						"downloading" => {
							let pct = (rel.download_progress * 100.0).clamp(0.0, 100.0) as i32;
							format!("Downloading · {pct}%")
						}
						"p2p_seeded" => format!("P2P · {} seeds", rel.seeders),
						_ => String::from("Uncached"),
					};
					let mut scan_parts = vec![format!("[{badge}]")];
					if !rel.group.is_empty() {
						scan_parts.push(rel.group);
					}
					let format = rel.format.to_uppercase();
					let is_rar = format == "CBR" || format == "RAR";
					let chapter_number = (rel.chapter_number >= 0.0).then_some(rel.chapter_number);
					let volume_number = (rel.volume_number >= 0.0).then_some(rel.volume_number);
					let base_title = if chapter_number.is_some() || volume_number.is_some() {
						// Aidoku already formats Vol./Ch. numbers and displays group in scanlators,
						// so keep only series context (for multi-series packs) and/or loose-dir page count.
						let page_hint = rel
							.title
							.rfind(" (")
							.filter(|_| rel.title.ends_with(" pages)"))
							.map(|idx| rel.title[idx + 2..rel.title.len() - 1].trim());
						match (rel.series_title.is_empty(), page_hint) {
							(false, Some(pages)) => Some(format!("{} ({pages})", rel.series_title)),
							(false, None) => Some(rel.series_title),
							(true, Some(pages)) => Some(String::from(pages)),
							(true, None) => None,
						}
					} else if !rel.title.is_empty() {
						Some(rel.title)
					} else if !rel.torrent_title.is_empty() {
						Some(rel.torrent_title)
					} else {
						None
					};
					let title = if is_rar {
						match base_title {
							Some(t) if !t.to_uppercase().contains(&format) => {
								Some(format!("{t} ({format})"))
							}
							Some(t) => Some(t),
							None => Some(format),
						}
					} else {
						base_title
					};

					let chapter_url = manga_web_url(&base, &manga.key, Some(&rel.release_token));
					Chapter {
						key: rel.release_token,
						title,
						chapter_number,
						volume_number,
						scanlators: Some(vec![scan_parts.join(" ")]),
						url: Some(chapter_url),
						date_uploaded: (rel.published_at > 0).then_some(rel.published_at),
						..Default::default()
					}
				})
				.collect();
			manga.chapters = Some(chapters);
		}
		Ok(manga)
	}

	fn get_page_list(&self, _manga: Manga, chapter: Chapter) -> Result<Vec<Page>> {
		let base = require_base_url()?;
		let policy = uncached_policy();
		let has_policy = !policy.is_empty() && policy != "default";
		let policy_query = if has_policy {
			format!("?uncached={}", encode_uri_component(&policy))
		} else {
			String::new()
		};
		let url = format!(
			"{base}/api/v1/stream/{}/pages{policy_query}",
			encode_uri_component(&chapter.key),
		);
		let resp: ApiPagesResponse = fetch_json(&url, &base)?;
		let token = api_token();
		let tok_enc = encode_uri_component(&resp.release_token);
		let mut page_query_parts: Vec<String> = Vec::new();
		if has_policy {
			page_query_parts.push(format!("uncached={}", encode_uri_component(&policy)));
		}
		if downscale_enabled() {
			page_query_parts.push(String::from("downscale=1"));
		}
		if !token.is_empty() {
			page_query_parts.push(format!("token={}", encode_uri_component(&token)));
		}
		let page_query = if page_query_parts.is_empty() {
			String::new()
		} else {
			format!("?{}", page_query_parts.join("&"))
		};

		let pages = resp
			.pages
			.into_iter()
			.map(|p| {
				let img_url = format!("{base}/api/v1/stream/{tok_enc}/pages/{}{page_query}", p.index);
				Page {
					content: PageContent::url(img_url),
					..Default::default()
				}
			})
			.collect();
		Ok(pages)
	}
}

impl Home for Komabox {
	fn get_home(&self) -> Result<HomeLayout> {
		send_partial_result(&HomePartialResult::Layout(HomeLayout {
			components: vec![
				HomeComponent {
					title: Some(String::from("Popular")),
					subtitle: None,
					value: HomeComponentValue::empty_scroller(),
				},
				HomeComponent {
					title: Some(String::from("Latest")),
					subtitle: None,
					value: HomeComponentValue::empty_manga_chapter_list(),
				},
				HomeComponent {
					title: Some(String::from("Recently Added")),
					subtitle: None,
					value: HomeComponentValue::empty_scroller(),
				},
			],
		}));

		let base = require_base_url()?;
		let cat = nyaa_category();
		let popular_url = build_browse_url(&base, "", &cat, "seeders", 1);
		let latest_url = build_browse_url(&base, "", &cat, "latest", 1);
		let recent_url = build_browse_url(&base, "", &cat, "recent", 1);

		let mut responses = Request::send_all([
			map_request_error(&base, authorized_get(&popular_url))?,
			map_request_error(&base, authorized_get(&latest_url))?,
			map_request_error(&base, authorized_get(&recent_url))?,
		])
		.into_iter();

		let popular_res = responses.next();
		let latest_res = responses.next();
		let recent_res = responses.next();

		let mut first_err = None;
		let mut parse_items =
			|resp: Option<core::result::Result<aidoku::imports::net::Response, aidoku::imports::net::RequestError>>| -> Vec<ApiSeriesSummary> {
				match resp {
					Some(Ok(r)) => match parse_json_response::<ApiBrowseResponse>(r, &base) {
						Ok(body) => body.items,
						Err(err) => {
							if first_err.is_none() {
								first_err = Some(err);
							}
							Vec::new()
						}
					},
					Some(Err(_)) => {
						if first_err.is_none() {
							first_err = Some(network_error(&base));
						}
						Vec::new()
					}
					None => Vec::new(),
				}
			};

		let popular_entries: Vec<Link> = parse_items(popular_res)
			.into_iter()
			.map(|m| summary_to_link(m, &base))
			.collect();
		let latest_entries: Vec<MangaWithChapter> = parse_items(latest_res)
			.into_iter()
			.map(|m| summary_to_manga_with_chapter(m, &base))
			.collect();
		let recent_entries: Vec<Link> = parse_items(recent_res)
			.into_iter()
			.map(|m| summary_to_link(m, &base))
			.collect();

		let mut components = Vec::new();
		if !popular_entries.is_empty() {
			components.push(HomeComponent {
				title: Some(String::from("Popular")),
				subtitle: None,
				value: HomeComponentValue::Scroller {
					entries: popular_entries,
					listing: Some(Listing {
						id: String::from("seeders"),
						name: String::from("Popular (Seeders)"),
						..Default::default()
					}),
				},
			});
		}
		if !latest_entries.is_empty() {
			components.push(HomeComponent {
				title: Some(String::from("Latest")),
				subtitle: None,
				value: HomeComponentValue::MangaChapterList {
					page_size: Some(3),
					entries: latest_entries,
					listing: Some(Listing {
						id: String::from("latest"),
						name: String::from("Latest"),
						..Default::default()
					}),
				},
			});
		}
		if !recent_entries.is_empty() {
			components.push(HomeComponent {
				title: Some(String::from("Recently Added")),
				subtitle: None,
				value: HomeComponentValue::Scroller {
					entries: recent_entries,
					listing: Some(Listing {
						id: String::from("recent"),
						name: String::from("Recently Added"),
						..Default::default()
					}),
				},
			});
		}

		if components.is_empty() {
			if let Some(err) = first_err {
				return Err(err);
			}
		}

		Ok(HomeLayout { components })
	}
}

impl ListingProvider for Komabox {
	fn get_manga_list(&self, listing: Listing, page: i32) -> Result<MangaPageResult> {
		let base = require_base_url()?;
		let cat = nyaa_category();
		let sort = match listing.id.as_str() {
			"recent" | "latest" | "seeders" | "leechers" | "downloads" => listing.id.as_str(),
			_ => "",
		};
		let url = build_browse_url(&base, "", &cat, sort, page);
		let resp: ApiBrowseResponse = fetch_json(&url, &base)?;
		let entries = resp
			.items
			.into_iter()
			.map(|m| summary_to_manga(m, &base))
			.collect();
		Ok(MangaPageResult {
			entries,
			has_next_page: resp.has_next_page,
		})
	}
}

register_source!(Komabox, Home, ListingProvider);
