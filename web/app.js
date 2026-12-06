const state = {
  view: "downloads",
  token: localStorage.getItem("komabox_token") || "",
  browse: {
    initialized: false,
    stage: "results", // "results" | "detail" | "reader"
    query: "",
    category: "3_1",
    sort: "seeders",
    page: 1,
    hasNextPage: false,
    source: "",
    items: [],
    lastEndpoint: "/api/v1/browse",
    selectedSeriesId: "",
    seriesDetail: null,
    releases: [],
    reader: {
      releaseToken: "",
      title: "",
      uncached: "",
      result: null,
      pageIndex: 0,
      mode: "single",
      fit: "width",
      pollTimer: null,
      reloadTick: 0,
    },
  },
  explorer: {
    lastBodyText: "",
    lastBlobUrl: "",
  },
};

const viewTitles = {
  downloads: "Downloads & Queue",
  browse: "Browse & Reader",
  explorer: "API Explorer",
  mappings: "Catalog & Mappings",
  storage: "Storage & Cache",
  settings: "Settings & Extensions",
};

const explorerEndpoints = {
  healthz: { params: [] },
  browse: { params: ["category", "sort", "page"] },
  search: { params: ["q", "category", "sort", "page"] },
  manga: { params: ["seriesId"] },
  releases: { params: ["seriesId", "uncached", "category"] },
  pages: { params: ["releaseToken", "uncached"] },
  page: { params: ["releaseToken", "pageIndex", "uncached"], isImage: true },
};

function showToast(msg) {
  const el = document.getElementById("toast");
  el.textContent = msg;
  el.classList.remove("hidden");
  clearTimeout(showToast._timer);
  showToast._timer = setTimeout(() => el.classList.add("hidden"), 2800);
}

async function fetchWithAuth(path, opts = {}) {
  const headers = Object.assign({}, opts.headers || {});
  if (state.token) {
    headers["Authorization"] = "Bearer " + state.token;
  }
  const resp = await fetch(path, Object.assign({}, opts, { headers }));
  if (resp.status === 401) {
    const entered = window.prompt("Komabox API token required:");
    if (entered !== null) {
      state.token = entered.trim();
      localStorage.setItem("komabox_token", state.token);
      updateAuthBadge();
      return fetchWithAuth(path, opts);
    }
    throw new Error("Unauthorized");
  }
  return resp;
}

async function api(path, opts = {}) {
  const headers = Object.assign({ "Content-Type": "application/json" }, opts.headers || {});
  const resp = await fetchWithAuth(path, Object.assign({}, opts, { headers }));
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    throw new Error(data.error || "Request failed: " + resp.status);
  }
  return data;
}

function fmtBytes(n) {
  if (!n || n <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let idx = 0;
  let val = n;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return val.toFixed(idx === 0 ? 0 : 1) + " " + units[idx];
}

function fmtDate(unixSec) {
  if (!unixSec || unixSec <= 0) return "-";
  return new Date(unixSec * 1000).toLocaleDateString();
}

function fmtCategory(cat) {
  switch (cat) {
    case "3_0": return "All Literature";
    case "3_1": return "English";
    case "3_2": return "Non-English";
    case "3_3": return "Raw";
    default: return cat || "";
  }
}

function esc(s) {
  return String(s ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function cleanDescription(raw) {
  if (!raw) return "";
  return String(raw)
    .replace(/<br\s*\/?>/gi, "\n")
    .replace(/<[^>]*>/g, "")
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, "\"")
    .replace(/&#039;/g, "'")
    .trim();
}

function updateAuthBadge() {
  document.getElementById("authStatus").textContent = state.token ? "Token set" : "Open / No token";
}

function switchView(name) {
  if (state.view === "browse" && name !== "browse") {
    stopReaderPolling();
  }
  state.view = name;
  document.getElementById("viewTitle").textContent = viewTitles[name] || name;
  document.querySelectorAll(".nav-btn").forEach((b) => b.classList.toggle("active", b.dataset.view === name));
  document.querySelectorAll(".view").forEach((v) => v.classList.toggle("active", v.id === "view-" + name));
  refreshCurrent();
}

async function refreshCurrent() {
  try {
    const ov = await api("/admin/api/overview");
    document.getElementById("tierBadge").textContent =
      ov.permanentStorage ? "Permanent Storage Active" : "Cache LRU Mode";
    updateAuthBadge();

    if (state.view === "downloads") await loadDownloads();
    if (state.view === "browse") await refreshBrowseView();
    if (state.view === "explorer") updateExplorerUI();
    if (state.view === "mappings") await loadMappings();
    if (state.view === "storage") loadStorage(ov);
    if (state.view === "settings") await loadSettings(ov);
  } catch (err) {
    showToast(err.message);
  }
}

/* ---------------- Downloads & Queue ---------------- */

async function loadDownloads() {
  const data = await api("/admin/api/downloads");
  const p2p = data.p2p || [];
  document.getElementById("p2pSummary").textContent = p2p.length + " tracked";
  const p2pRoot = document.getElementById("p2pList");
  if (p2p.length === 0) {
    p2pRoot.innerHTML = `<div class="muted">No active or cached P2P torrents.</div>`;
  } else {
    p2pRoot.innerHTML = p2p.map((t) => {
      const pct = Math.round((t.progress || 0) * 100);
      const ratio = t.bytesDone > 0 ? (t.bytesUploaded / t.bytesDone).toFixed(2) : "0.00";
      const tierCls = t.storageTier === "permanent" ? "perm" : "cache";
      const filesHtml = (t.files || []).length > 1 ? `
        <details>
          <summary class="muted" style="cursor:pointer;margin-top:6px">Files (${t.files.length})</summary>
          <div class="files-list" data-hash="${esc(t.infoHash)}">
            ${t.files.map((f) => {
              const checked = (t.selectedFiles || []).includes(f.fileIndex) ? "checked" : "";
              return `<label class="file-row">
                <input type="checkbox" value="${f.fileIndex}" ${checked} class="file-toggle" />
                <span>${esc(f.path)} (${fmtBytes(f.size)})</span>
              </label>`;
            }).join("")}
            <button class="btn btn-secondary btn-sm apply-files-btn" data-hash="${esc(t.infoHash)}" style="align-self:flex-start;margin-top:4px">Apply File Selection</button>
          </div>
        </details>` : "";
      return `<div class="item-box">
        <div class="item-top">
          <div>
            <div class="item-title">${esc(t.name || t.infoHash)}</div>
            <div class="badges">
              <span class="badge ${tierCls}">${esc(t.storageTier)}</span>
              ${t.external ? `<span class="badge ext">external</span>` : ""}
              ${t.pinned ? `<span class="badge">pinned</span>` : ""}
              <span class="badge">${esc(t.state)}</span>
            </div>
          </div>
          <div class="actions-row">
            <button class="btn btn-secondary btn-sm act-btn" data-act="${t.state === "paused" ? "resume" : "pause"}" data-hash="${esc(t.infoHash)}">${t.state === "paused" ? "Resume" : "Pause"}</button>
            ${t.storageTier === "cache" ? `<button class="btn btn-secondary btn-sm act-pin" data-pinned="${!t.pinned}" data-hash="${esc(t.infoHash)}">${t.pinned ? "Unpin" : "Pin"}</button>` : ""}
            <button class="btn btn-danger btn-sm act-del" data-tier="${esc(t.storageTier)}" data-hash="${esc(t.infoHash)}">Remove</button>
          </div>
        </div>
        <div class="progress"><div style="width:${pct}%"></div></div>
        <div class="muted">${pct}% • ${fmtBytes(t.bytesDone)} • ↓ ${fmtBytes(t.downloadRateBps)}/s • ↑ ${fmtBytes(t.uploadRateBps)}/s • Ratio ${ratio} • Peers ${t.peers} (Seeds ${t.seeders})</div>
        ${filesHtml}
      </div>`;
    }).join("");
  }

  const deb = data.debrid || [];
  const debRoot = document.getElementById("debridList");
  document.getElementById("debridSummary").textContent = data.debridError ? data.debridError : deb.length + " torrents";
  if (deb.length === 0) {
    debRoot.innerHTML = `<div class="muted">${data.debridError ? esc(data.debridError) : "No Debrid transfers."}</div>`;
  } else {
    debRoot.innerHTML = deb.map((d) => `
      <div class="item-box">
        <div class="item-top">
          <div class="item-title">${esc(d.name || d.hash)}</div>
          <span class="badge">${esc(d.state)} (${Math.round((d.progress || 0) * 100)}%)</span>
        </div>
        <div class="muted">${fmtBytes(d.size)} • ${(d.files || []).length} files</div>
      </div>`).join("");
  }
}

/* ---------------- Browse & Reader ---------------- */

async function refreshBrowseView() {
  const b = state.browse;
  if (!b.initialized) {
    b.initialized = true;
    await loadBrowse(false);
    return;
  }
  if (b.stage === "detail" && b.selectedSeriesId) {
    await loadReleasesForSeries(b.selectedSeriesId);
  } else if (b.stage === "reader" && b.reader.releaseToken) {
    await fetchReaderPages(false);
  } else {
    await loadBrowse(false);
  }
}

function setBrowseStage(stage) {
  if (stage !== "reader") {
    stopReaderPolling();
  }
  state.browse.stage = stage;
  document.getElementById("browseResultsWrap").classList.toggle("hidden", stage !== "results");
  document.getElementById("browseDetailWrap").classList.toggle("hidden", stage !== "detail");
  document.getElementById("browseReaderWrap").classList.toggle("hidden", stage !== "reader");
}

function syncBrowseInputsToState() {
  const b = state.browse;
  b.query = document.getElementById("browseQueryInput").value.trim();
  b.category = document.getElementById("browseCategorySelect").value;
  b.sort = document.getElementById("browseSortSelect").value;
}

async function loadBrowse(resetPage) {
  const b = state.browse;
  syncBrowseInputsToState();
  if (resetPage) b.page = 1;

  const params = new URLSearchParams({
    category: b.category,
    sort: b.sort,
    page: String(b.page),
  });
  let endpoint = "/api/v1/browse";
  if (b.query) {
    endpoint = "/api/v1/search";
    params.set("q", b.query);
  }
  b.lastEndpoint = endpoint + "?" + params.toString();

  document.getElementById("browseEndpointBadge").textContent = "GET " + b.lastEndpoint;
  const grid = document.getElementById("browseSeriesGrid");
  grid.innerHTML = `<div class="muted">Loading catalog...</div>`;

  try {
    const res = await api(b.lastEndpoint);
    b.items = res.items || [];
    b.page = res.page || b.page;
    b.hasNextPage = Boolean(res.hasNextPage);
    b.source = res.source || "-";

    document.getElementById("browseSourceBadge").textContent = "source: " + b.source;
    document.getElementById("browseCountBadge").textContent = b.items.length + " series";
    document.getElementById("browsePageLabel").textContent = "Page " + b.page;
    document.getElementById("browsePrevBtn").disabled = b.page <= 1;
    document.getElementById("browseNextBtn").disabled = !b.hasNextPage;

    syncExplorerParams({
      q: b.query,
      category: b.category,
      sort: b.sort,
      page: String(b.page),
    });

    setBrowseStage("results");
    renderBrowseGrid();
  } catch (err) {
    grid.innerHTML = `<div class="muted">Failed to load catalog: ${esc(err.message)}</div>`;
    showToast(err.message);
  }
}

function renderBrowseGrid() {
  const grid = document.getElementById("browseSeriesGrid");
  const items = state.browse.items || [];
  if (items.length === 0) {
    grid.innerHTML = `<div class="muted">No series found for this query/filter.</div>`;
    return;
  }
  grid.innerHTML = items.map((item) => {
    const genres = (item.genres || []).slice(0, 3);
    const coverHtml = item.coverUrl
      ? `<img src="${esc(item.coverUrl)}" alt="" loading="lazy" onerror="this.style.display='none';this.nextElementSibling.style.display='block';" /><span class="cover-fallback" style="display:none">No Cover</span>`
      : `<span class="cover-fallback">No Cover</span>`;
    return `
      <article class="series-card" data-series-id="${esc(item.id)}">
        <div class="series-cover">${coverHtml}</div>
        <div class="series-card-body">
          <div class="series-card-title">${esc(item.title)}</div>
          <div class="badges">
            ${item.matched ? `<span class="badge ok">${esc(item.id)}</span>` : `<span class="badge warn">nyaa fallback</span>`}
            ${item.status ? `<span class="badge">${esc(item.status)}</span>` : ""}
          </div>
          ${genres.length > 0 ? `<div class="badges">${genres.map((g) => `<span class="badge ext">${esc(g)}</span>`).join("")}</div>` : ""}
          <div class="series-card-stats">
            ${item.releaseCount || 0} releases • ${item.maxSeeders || 0} seeds • ${fmtDate(item.latestAt)}
          </div>
        </div>
      </article>`;
  }).join("");
}

async function openSeriesDetail(seriesId) {
  const id = (seriesId || "").trim();
  if (!id) return;
  const b = state.browse;
  b.selectedSeriesId = id;
  syncExplorerParams({ seriesId: id });
  setBrowseStage("detail");

  const detailRoot = document.getElementById("seriesDetailContent");
  const releasesRoot = document.getElementById("releasesList");
  detailRoot.innerHTML = `<div class="muted">Loading series metadata...</div>`;
  releasesRoot.innerHTML = `<div class="muted">Loading releases...</div>`;

  try {
    const [detail] = await Promise.all([
      api(`/api/v1/manga/${encodeURIComponent(id)}`),
      loadReleasesForSeries(id),
    ]);
    b.seriesDetail = detail;
    renderSeriesDetail(detail);
  } catch (err) {
    detailRoot.innerHTML = `<div class="muted">Failed to load series: ${esc(err.message)}</div>`;
    showToast(err.message);
  }
}

function renderSeriesDetail(d) {
  const coverHtml = d.coverUrl
    ? `<img src="${esc(d.coverUrl)}" alt="" onerror="this.style.display='none';this.nextElementSibling.style.display='block';" /><span class="cover-fallback" style="display:none">No Cover</span>`
    : `<span class="cover-fallback">No Cover</span>`;
  const desc = cleanDescription(d.description);
  const altTitles = (d.altTitles || []).filter(Boolean);
  document.getElementById("seriesDetailContent").innerHTML = `
    <div class="series-detail-top">
      <div class="series-detail-cover">${coverHtml}</div>
      <div class="series-detail-info">
        <h2>${esc(d.title)}</h2>
        ${altTitles.length > 0 ? `<div class="muted">Alt: ${esc(altTitles.join(" / "))}</div>` : ""}
        <div class="badges">
          <span class="badge ext">${esc(d.id)}</span>
          ${d.matched ? `<span class="badge ok">AniList Matched</span>` : `<span class="badge warn">Nyaa Fallback</span>`}
          ${d.manualOverride ? `<span class="badge info">Manual Override</span>` : ""}
          ${d.status ? `<span class="badge">${esc(d.status)}</span>` : ""}
          ${d.normalizedKey ? `<span class="badge">key: ${esc(d.normalizedKey)}</span>` : ""}
        </div>
        ${(d.genres || []).length > 0 ? `<div class="badges">${d.genres.map((g) => `<span class="badge">${esc(g)}</span>`).join("")}</div>` : ""}
        ${desc ? `<div class="series-desc">${esc(desc)}</div>` : `<div class="muted">No description available.</div>`}
      </div>
    </div>`;
}

function availabilityBadgeClass(avail) {
  switch (avail) {
    case "local":
    case "debrid_cached":
      return "ok";
    case "downloading":
      return "info";
    case "p2p_seeded":
      return "ext";
    case "uncached":
      return "warn";
    default:
      return "";
  }
}

async function loadReleasesForSeries(seriesId) {
  const uncached = document.getElementById("releasesUncachedSelect").value;
  const cat = document.getElementById("releasesCategorySelect").value;
  const params = new URLSearchParams();
  if (uncached) params.set("uncached", uncached);
  if (cat) params.set("category", cat);
  const qs = params.toString();
  const path = `/api/v1/manga/${encodeURIComponent(seriesId)}/releases` + (qs ? "?" + qs : "");

  syncExplorerParams({ seriesId, uncached, category: cat });

  const root = document.getElementById("releasesList");
  root.innerHTML = `<div class="muted">Expanding releases...</div>`;
  try {
    const res = await api(path);
    const list = res.releases || [];
    state.browse.releases = list;
    document.getElementById("releasesCount").textContent = `(${list.length})`;
    if (list.length === 0) {
      root.innerHTML = `<div class="muted">No releases match the current filter/policy.</div>`;
      return;
    }
    root.innerHTML = list.map((r) => {
      const availCls = availabilityBadgeClass(r.availability);
      const pct = r.downloadProgress > 0 ? ` (${Math.round(r.downloadProgress * 100)}%)` : "";
      const hasVol = Boolean(r.volume) || (typeof r.volumeNumber === "number" && r.volumeNumber > 0);
      const hasCh = Boolean(r.chapter) || (typeof r.chapterNumber === "number" && r.chapterNumber >= 0);
      const volLabel = hasVol ? `Vol. ${r.volume || r.volumeNumber}` : "";
      const chLabel = hasCh ? `Ch. ${r.chapter || r.chapterNumber}` : "";
      return `
        <div class="item-box">
          <div class="item-top">
            <div style="flex:1;min-width:220px">
              <div class="item-title">${esc(r.title)}</div>
              ${r.torrentTitle && r.torrentTitle !== r.title ? `<div class="muted">${esc(r.torrentTitle)}</div>` : ""}
              <div class="badges">
                <span class="badge ${availCls}">${esc(r.availability)}${pct}</span>
                ${r.storageTier ? `<span class="badge ${r.storageTier === "permanent" ? "perm" : "cache"}">${esc(r.storageTier)}</span>` : ""}
                ${r.group ? `<span class="badge">${esc(r.group)}</span>` : ""}
                ${volLabel ? `<span class="badge">${esc(volLabel)}</span>` : ""}
                ${chLabel ? `<span class="badge">${esc(chLabel)}</span>` : ""}
                ${r.format ? `<span class="badge">${esc(r.format)}</span>` : ""}
                ${r.category ? `<span class="badge">${esc(fmtCategory(r.category))}</span>` : ""}
              </div>
            </div>
            <div class="actions-row">
              <button class="btn btn-primary btn-sm read-release-btn" data-token="${esc(r.releaseToken)}" data-title="${esc(r.title)}">Read / Stream</button>
              <button class="btn btn-secondary btn-sm inspect-release-btn" data-token="${esc(r.releaseToken)}">Pages JSON</button>
            </div>
          </div>
          <div class="muted" style="margin-top:6px">
            ${fmtBytes(r.size)} • Seeds ${r.seeders} / Leech ${r.leechers} / Done ${r.completed} • ${fmtDate(r.publishedAt)}${r.filePath ? " • " + esc(r.filePath) : ""}
          </div>
        </div>`;
    }).join("");
  } catch (err) {
    root.innerHTML = `<div class="muted">Failed to load releases: ${esc(err.message)}</div>`;
    showToast(err.message);
  }
}

/* ---------------- Live Stream Reader ---------------- */

function stopReaderPolling() {
  if (state.browse.reader.pollTimer) {
    clearTimeout(state.browse.reader.pollTimer);
    state.browse.reader.pollTimer = null;
  }
}

function streamPageUrl(releaseToken, pageIndex, uncached, cacheBust) {
  const params = new URLSearchParams();
  if (uncached) params.set("uncached", uncached);
  if (state.token) params.set("token", state.token);
  if (cacheBust) params.set("_ts", String(cacheBust));
  const qs = params.toString();
  return `/api/v1/stream/${encodeURIComponent(releaseToken)}/pages/${pageIndex}` + (qs ? "?" + qs : "");
}

async function openReader(releaseToken, title) {
  stopReaderPolling();
  const r = state.browse.reader;
  r.releaseToken = releaseToken;
  r.title = title || "Release Stream";
  r.uncached = document.getElementById("releasesUncachedSelect").value;
  r.result = null;
  r.pageIndex = 0;
  r.reloadTick = 0;

  syncExplorerParams({ releaseToken, uncached: r.uncached, pageIndex: "0" });
  document.getElementById("readerTitle").textContent = r.title;
  setBrowseStage("reader");
  await fetchReaderPages(false);
}

async function fetchReaderPages(isPoll) {
  const r = state.browse.reader;
  if (!r.releaseToken) return;
  stopReaderPolling();

  const params = new URLSearchParams();
  if (r.uncached) params.set("uncached", r.uncached);
  const qs = params.toString();
  const path = `/api/v1/stream/${encodeURIComponent(r.releaseToken)}/pages` + (qs ? "?" + qs : "");

  if (!isPoll) {
    document.getElementById("readerViewport").innerHTML = `<div class="muted">Resolving stream (up to 6s grace window)...</div>`;
  }

  try {
    const wasPlaceholder = Boolean(r.result && r.result.isPlaceholder);
    const res = await api(path);
    r.result = res;

    if (wasPlaceholder && res.ready) {
      r.pageIndex = 0;
      showToast("Archive ready — loaded pages");
    } else if (r.pageIndex >= (res.pageCount || 0)) {
      r.pageIndex = 0;
    }

    r.reloadTick++;
    renderReaderState();

    if (res.isPlaceholder && document.getElementById("readerAutoPollCheck").checked && state.view === "browse" && state.browse.stage === "reader") {
      r.pollTimer = setTimeout(() => fetchReaderPages(true), 3000);
    }
  } catch (err) {
    document.getElementById("readerViewport").innerHTML = `<div class="muted">Stream error: ${esc(err.message)}</div>`;
    showToast(err.message);
  }
}

function renderReaderState() {
  const r = state.browse.reader;
  const res = r.result;
  if (!res) return;

  const pct = Math.round((res.progress || 0) * 100);
  document.getElementById("readerStatusBadges").innerHTML = `
    <span class="badge ${res.ready ? "ok" : "warn"}">${res.ready ? "Ready" : "Placeholder Active"}</span>
    ${res.provider ? `<span class="badge ext">${esc(res.provider)}</span>` : ""}
    ${res.state ? `<span class="badge">${esc(res.state)}</span>` : ""}
    <span class="badge">${res.pageCount || 0} pages</span>
    ${res.isPlaceholder ? `<span class="badge">${pct}% • ${fmtBytes(res.speedBps)}/s • Peers ${res.peers || 0} (Seeds ${res.seeders || 0})</span>` : ""}
  `;

  const banner = document.getElementById("readerPlaceholderBanner");
  banner.classList.toggle("hidden", !res.isPlaceholder);
  if (res.isPlaceholder) {
    document.getElementById("readerPlaceholderInfo").textContent =
      `Provider: ${res.provider || "-"} • State: ${res.state || "buffering"} • ${pct}% (${fmtBytes(res.speedBps)}/s)`;
  }

  const pages = res.pages || [];
  const select = document.getElementById("readerPageSelect");
  select.innerHTML = pages.map((p) =>
    `<option value="${p.index}">${p.index + 1} / ${pages.length} — ${esc(p.name)}</option>`
  ).join("");
  select.value = String(r.pageIndex);

  document.getElementById("readerModeSelect").value = r.mode;
  document.getElementById("readerFitSelect").value = r.fit;
  document.getElementById("readerPrevBtn").disabled = r.pageIndex <= 0;
  document.getElementById("readerNextBtn").disabled = r.pageIndex >= pages.length - 1;

  renderReaderViewport();
}

function renderReaderViewport() {
  const r = state.browse.reader;
  const res = r.result;
  if (!res) return;
  const pages = res.pages || [];
  const vp = document.getElementById("readerViewport");
  vp.className = `reader-viewport fit-${r.fit}`;

  if (pages.length === 0) {
    document.getElementById("readerPageMeta").textContent = "No pages available.";
    vp.innerHTML = `<div class="muted">No readable pages found in archive.</div>`;
    return;
  }

  const tokenForImg = res.releaseToken || r.releaseToken;
  const bust = res.isPlaceholder ? r.reloadTick : 0;

  if (r.mode === "strip" && !res.isPlaceholder) {
    document.getElementById("readerPageMeta").textContent = `Vertical Strip • ${pages.length} pages`;
    vp.innerHTML = pages.map((p) => {
      const src = streamPageUrl(tokenForImg, p.index, r.uncached, 0);
      return `<img class="reader-img" src="${esc(src)}" alt="${esc(p.name)}" loading="lazy" />`;
    }).join("");
    return;
  }

  const cur = pages[r.pageIndex] || pages[0];
  const src = streamPageUrl(tokenForImg, cur.index, r.uncached, bust);
  syncExplorerParams({ pageIndex: String(cur.index) });
  document.getElementById("readerPageMeta").textContent =
    `Page ${cur.index + 1} of ${pages.length} (${cur.name}) • GET ${src.split("?")[0]}`;

  vp.innerHTML = `
    <div class="reader-stage">
      <div class="reader-nav-zone prev" title="Previous page"></div>
      <img class="reader-img" src="${esc(src)}" alt="${esc(cur.name)}" />
      <div class="reader-nav-zone next" title="Next page"></div>
    </div>`;
}

function stepReaderPage(delta) {
  const r = state.browse.reader;
  const pages = (r.result && r.result.pages) || [];
  if (pages.length === 0) return;
  const next = Math.max(0, Math.min(pages.length - 1, r.pageIndex + delta));
  if (next === r.pageIndex) return;
  r.pageIndex = next;
  document.getElementById("readerPageSelect").value = String(next);
  document.getElementById("readerPrevBtn").disabled = next <= 0;
  document.getElementById("readerNextBtn").disabled = next >= pages.length - 1;
  renderReaderViewport();
}

/* ---------------- API Explorer ---------------- */

function syncExplorerParams(overrides = {}) {
  if (overrides.q !== undefined) document.getElementById("apiParamQ").value = overrides.q;
  if (overrides.category !== undefined) document.getElementById("apiParamCategory").value = overrides.category;
  if (overrides.sort !== undefined) document.getElementById("apiParamSort").value = overrides.sort;
  if (overrides.page !== undefined) document.getElementById("apiParamPage").value = overrides.page;
  if (overrides.seriesId !== undefined) document.getElementById("apiParamSeriesId").value = overrides.seriesId;
  if (overrides.uncached !== undefined) document.getElementById("apiParamUncached").value = overrides.uncached;
  if (overrides.releaseToken !== undefined) document.getElementById("apiParamReleaseToken").value = overrides.releaseToken;
  if (overrides.pageIndex !== undefined) document.getElementById("apiParamPageIndex").value = overrides.pageIndex;
  updateExplorerUI();
}

function buildExplorerPath() {
  const key = document.getElementById("apiEndpointSelect").value;
  const q = document.getElementById("apiParamQ").value.trim();
  const cat = document.getElementById("apiParamCategory").value;
  const sort = document.getElementById("apiParamSort").value;
  const page = document.getElementById("apiParamPage").value || "1";
  const seriesId = document.getElementById("apiParamSeriesId").value.trim() || "nyaa:sample-series";
  const uncached = document.getElementById("apiParamUncached").value;
  const releaseToken = document.getElementById("apiParamReleaseToken").value.trim() || "RELEASE_TOKEN";
  const pageIndex = document.getElementById("apiParamPageIndex").value || "0";

  const qs = new URLSearchParams();
  switch (key) {
    case "healthz":
      return "/healthz";
    case "browse":
      if (cat) qs.set("category", cat);
      if (sort) qs.set("sort", sort);
      if (page) qs.set("page", page);
      return "/api/v1/browse?" + qs.toString();
    case "search":
      if (q) qs.set("q", q);
      if (cat) qs.set("category", cat);
      if (sort) qs.set("sort", sort);
      if (page) qs.set("page", page);
      return "/api/v1/search?" + qs.toString();
    case "manga":
      return `/api/v1/manga/${encodeURIComponent(seriesId)}`;
    case "releases":
      if (uncached) qs.set("uncached", uncached);
      if (cat) qs.set("category", cat);
      return `/api/v1/manga/${encodeURIComponent(seriesId)}/releases` + (qs.toString() ? "?" + qs.toString() : "");
    case "pages":
      if (uncached) qs.set("uncached", uncached);
      return `/api/v1/stream/${encodeURIComponent(releaseToken)}/pages` + (qs.toString() ? "?" + qs.toString() : "");
    case "page":
      if (uncached) qs.set("uncached", uncached);
      return `/api/v1/stream/${encodeURIComponent(releaseToken)}/pages/${encodeURIComponent(pageIndex)}` + (qs.toString() ? "?" + qs.toString() : "");
    default:
      return "/healthz";
  }
}

function buildExplorerCurl(path) {
  const fullUrl = window.location.origin + path;
  const key = document.getElementById("apiEndpointSelect").value;
  const parts = ["curl -sS"];
  if (key !== "healthz" && state.token) {
    parts.push(`-H "Authorization: Bearer ${state.token}"`);
  }
  parts.push(`"${fullUrl}"`);
  return { fullUrl, curl: parts.join(" ") };
}

function updateExplorerUI() {
  const key = document.getElementById("apiEndpointSelect").value;
  const spec = explorerEndpoints[key] || { params: [] };
  document.querySelectorAll("#apiParamsGrid [data-param]").forEach((el) => {
    el.classList.toggle("hidden", !spec.params.includes(el.dataset.param));
  });
  const path = buildExplorerPath();
  document.getElementById("apiCurlPreview").textContent = buildExplorerCurl(path).curl;
}

async function sendExplorerRequest() {
  const path = buildExplorerPath();
  const statusEl = document.getElementById("apiRespStatus");
  const timeEl = document.getElementById("apiRespTime");
  const typeEl = document.getElementById("apiRespType");
  const bodyEl = document.getElementById("apiRespBody");

  statusEl.className = "badge";
  statusEl.textContent = "Loading...";
  timeEl.textContent = "-";
  typeEl.textContent = "-";

  if (state.explorer.lastBlobUrl) {
    URL.revokeObjectURL(state.explorer.lastBlobUrl);
    state.explorer.lastBlobUrl = "";
  }

  const started = performance.now();
  try {
    const resp = await fetchWithAuth(path);
    const elapsed = Math.round(performance.now() - started);
    const ct = resp.headers.get("Content-Type") || "unknown";

    statusEl.className = "badge " + (resp.ok ? "ok" : "danger");
    statusEl.textContent = `HTTP ${resp.status}`;
    timeEl.textContent = `${elapsed} ms`;
    typeEl.textContent = ct;

    if (ct.startsWith("image/")) {
      const blob = await resp.blob();
      const url = URL.createObjectURL(blob);
      state.explorer.lastBlobUrl = url;
      state.explorer.lastBodyText = window.location.origin + path;
      bodyEl.innerHTML = `
        <div class="muted" style="margin-bottom:8px">Image payload (${fmtBytes(blob.size)}) • Cache-Control: ${esc(resp.headers.get("Cache-Control") || "-")}</div>
        <img class="explorer-img-preview" src="${url}" alt="Streamed page preview" />`;
      return;
    }

    const rawText = await resp.text();
    let formatted = rawText;
    try {
      formatted = JSON.stringify(JSON.parse(rawText), null, 2);
    } catch {
      // Leave raw text when response is not JSON.
    }
    state.explorer.lastBodyText = formatted;
    bodyEl.innerHTML = `<pre class="json-pre">${esc(formatted)}</pre>`;
  } catch (err) {
    statusEl.className = "badge danger";
    statusEl.textContent = "Error";
    bodyEl.innerHTML = `<pre class="json-pre">${esc(err.message)}</pre>`;
    showToast(err.message);
  }
}

function jumpToExplorer(endpoint, overrides = {}, autoRun = true) {
  document.getElementById("apiEndpointSelect").value = endpoint;
  syncExplorerParams(overrides);
  switchView("explorer");
  if (autoRun) {
    sendExplorerRequest();
  }
}

/* ---------------- Catalog & Mappings ---------------- */

async function loadMappings() {
  const data = await api("/admin/api/mappings");
  const list = data.mappings || [];
  const root = document.getElementById("mappingsList");
  if (list.length === 0) {
    root.innerHTML = `<div class="muted">No cached or manual series mappings yet.</div>`;
    return;
  }
  root.innerHTML = list.map((m) => `
    <div class="item-box">
      <div class="item-top">
        <div>
          <div class="item-title">${esc(m.normalizedTitle)} → ${m.anilistId ? `AniList #${m.anilistId} (${esc(m.matchedTitle || "Matched")})` : "Unmatched Fallback"}</div>
          <div class="badges">
            ${m.manualOverride ? `<span class="badge ext">manual override</span>` : `<span class="badge">auto</span>`}
            ${m.customCoverUrl ? `<span class="badge">custom cover</span>` : ""}
          </div>
        </div>
        <div class="actions-row">
          <button class="btn btn-secondary btn-sm pick-map-btn" data-norm="${esc(m.normalizedTitle)}" data-id="${m.anilistId}" data-cover="${esc(m.customCoverUrl || "")}">Edit</button>
          <button class="btn btn-danger btn-sm del-map-btn" data-norm="${esc(m.normalizedTitle)}">Reset</button>
        </div>
      </div>
    </div>`).join("");
}

/* ---------------- Storage & Cache ---------------- */

function loadStorage(ov) {
  const st = ov.stats || {};
  document.getElementById("permStatus").innerHTML = `
    <div class="kv"><small>Status</small><strong>${ov.permanentStorage ? "Enabled (Primary)" : "Disabled"}</strong></div>
    <div class="kv"><small>Directory</small><strong>${esc(ov.permanentStorageDir || "Not configured")}</strong></div>
    <div class="kv"><small>Permanent Torrents</small><strong>${st.p2pPermanentCount || 0} (${fmtBytes(st.p2pPermanentBytes)})</strong></div>
  `;

  const quota = ov.p2pDiskQuotaBytes || 1;
  const used = st.p2pCacheBytes || 0;
  const pct = Math.min(100, Math.round((used / quota) * 100));
  document.getElementById("cacheQuotaWrap").innerHTML = `
    <div class="item-top"><span>Cache Disk Usage</span><span>${fmtBytes(used)} / ${fmtBytes(quota)} (${pct}%)</span></div>
    <div class="progress"><div style="width:${pct}%"></div></div>
  `;

  document.getElementById("cacheStats").innerHTML = `
    <div class="kv"><small>Known Nyaa Torrents</small><strong>${st.torrentsCount || 0}</strong></div>
    <div class="kv"><small>Cached .torrent Blobs</small><strong>${st.metainfoCount || 0}</strong></div>
    <div class="kv"><small>Parsed File Entries</small><strong>${st.torrentFilesCount || 0}</strong></div>
    <div class="kv"><small>Nyaa Query Cache</small><strong>${st.nyaaQueryCacheCount || 0}</strong></div>
    <div class="kv"><small>AniList Metadata Cache</small><strong>${st.metadataCacheCount || 0}</strong></div>
    <div class="kv"><small>Debrid Cache</small><strong>${st.debridCacheCount || 0}</strong></div>
  `;
}

/* ---------------- Settings & Extensions ---------------- */

async function loadSettings(ov) {
  const repos = ov.repos || {};
  document.getElementById("repoLinks").innerHTML = Object.entries(repos).map(([name, url]) => `
    <div class="item-box item-top">
      <div><strong>${esc(name.toUpperCase())}</strong><div class="muted">${esc(url)}</div></div>
      <button class="btn btn-secondary btn-sm copy-btn" data-copy="${esc(url)}">Copy URL</button>
    </div>`).join("");

  const s = await api("/admin/api/settings");
  const form = document.getElementById("settingsForm");
  form.nyaaUrl.value = s.nyaaUrl || "";
  form.defaultUncachedPolicy.value = s.defaultUncachedPolicy || "p2p";
  form.permanentStorageDir.value = s.permanentStorageDir || "";
  form.torboxApiKey.value = "";
  form.torboxApiKey.placeholder = s.hasTorboxApiKey ? "Configured (" + s.torboxApiKeyMasked + ")" : "Optional TorBox API Key";
  form.p2pDiskQuotaGiB.value = ((s.p2pDiskQuotaBytes || 0) / (1024 * 1024 * 1024)).toFixed(1);
  form.p2pSeedRatio.value = s.p2pSeedRatio ?? 1;
  form.p2pSeedMaxHours.value = Math.round((s.p2pSeedMaxDurationSec || 0) / 3600);
  form.permanentSeedRatio.value = s.permanentSeedRatio ?? 0;
  form.permanentSeedMaxHours.value = Math.round((s.permanentSeedMaxDurationSec || 0) / 3600);
  form.p2pMaxUploadKiB.value = Math.round((s.p2pMaxUploadBps || 0) / 1024);
  form.p2pMaxDownloadKiB.value = Math.round((s.p2pMaxDownloadBps || 0) / 1024);
  form.apiToken.value = "";
  form.apiToken.placeholder = s.hasApiToken ? "Configured (leave blank to keep)" : "Optional bearer token";
}

/* ---------------- Event Listeners ---------------- */

document.getElementById("browseForm").addEventListener("submit", (e) => {
  e.preventDefault();
  loadBrowse(true);
});

document.getElementById("browseCategorySelect").addEventListener("change", () => loadBrowse(true));
document.getElementById("browseSortSelect").addEventListener("change", () => loadBrowse(true));
document.getElementById("releasesUncachedSelect").addEventListener("change", () => {
  if (state.browse.selectedSeriesId) loadReleasesForSeries(state.browse.selectedSeriesId);
});
document.getElementById("releasesCategorySelect").addEventListener("change", () => {
  if (state.browse.selectedSeriesId) loadReleasesForSeries(state.browse.selectedSeriesId);
});

document.getElementById("readerPageSelect").addEventListener("change", (e) => {
  state.browse.reader.pageIndex = Number(e.target.value || 0);
  renderReaderState();
});
document.getElementById("readerModeSelect").addEventListener("change", (e) => {
  state.browse.reader.mode = e.target.value;
  renderReaderViewport();
});
document.getElementById("readerFitSelect").addEventListener("change", (e) => {
  state.browse.reader.fit = e.target.value;
  renderReaderViewport();
});
document.getElementById("readerAutoPollCheck").addEventListener("change", (e) => {
  if (!e.target.checked) {
    stopReaderPolling();
  } else if (state.browse.reader.result && state.browse.reader.result.isPlaceholder) {
    fetchReaderPages(true);
  }
});

document.getElementById("apiEndpointSelect").addEventListener("change", updateExplorerUI);
document.getElementById("apiParamsGrid").addEventListener("input", updateExplorerUI);
document.getElementById("apiParamsGrid").addEventListener("change", updateExplorerUI);

document.addEventListener("keydown", (e) => {
  if (state.view !== "browse" || state.browse.stage !== "reader") return;
  const tag = (e.target && e.target.tagName) || "";
  if (tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA") return;
  if (e.key === "ArrowLeft") stepReaderPage(-1);
  if (e.key === "ArrowRight") stepReaderPage(1);
});

document.addEventListener("click", async (e) => {
  const nav = e.target.closest(".nav-btn");
  if (nav) return switchView(nav.dataset.view);

  if (e.target.id === "refreshBtn") return refreshCurrent();
  if (e.target.id === "tokenBtn") {
    const val = window.prompt("Set API Bearer Token (blank to clear):", state.token);
    if (val !== null) {
      state.token = val.trim();
      localStorage.setItem("komabox_token", state.token);
      updateAuthBadge();
      updateExplorerUI();
      refreshCurrent();
    }
    return;
  }

  /* Browse & Reader clicks */
  if (e.target.id === "browseHealthBtn") {
    return jumpToExplorer("healthz", {}, true);
  }
  if (e.target.id === "openBrowseInExplorerBtn") {
    syncBrowseInputsToState();
    const ep = state.browse.query ? "search" : "browse";
    return jumpToExplorer(ep, {
      q: state.browse.query,
      category: state.browse.category,
      sort: state.browse.sort,
      page: String(state.browse.page),
    }, true);
  }
  if (e.target.id === "directSeriesBtn") {
    const id = document.getElementById("directSeriesInput").value.trim();
    if (!id) return showToast("Enter a seriesId (e.g. al:12345 or nyaa:sample-series)");
    return openSeriesDetail(id);
  }
  if (e.target.id === "browsePrevBtn" && state.browse.page > 1) {
    state.browse.page--;
    return loadBrowse(false);
  }
  if (e.target.id === "browseNextBtn" && state.browse.hasNextPage) {
    state.browse.page++;
    return loadBrowse(false);
  }

  const seriesCard = e.target.closest(".series-card");
  if (seriesCard) {
    return openSeriesDetail(seriesCard.dataset.seriesId);
  }
  if (e.target.id === "backToBrowseBtn") {
    return setBrowseStage("results");
  }
  if (e.target.id === "reloadReleasesBtn" && state.browse.selectedSeriesId) {
    return loadReleasesForSeries(state.browse.selectedSeriesId);
  }
  if (e.target.id === "detailOverrideBtn" && state.browse.seriesDetail) {
    const d = state.browse.seriesDetail;
    document.getElementById("overrideNormInput").value = d.normalizedKey || "";
    document.getElementById("overrideAnilistInput").value = d.anilistId || "";
    document.getElementById("overrideCoverInput").value = d.coverUrl || "";
    return switchView("mappings");
  }
  if (e.target.id === "openSeriesInExplorerBtn" && state.browse.selectedSeriesId) {
    return jumpToExplorer("manga", { seriesId: state.browse.selectedSeriesId }, true);
  }
  if (e.target.id === "openReleasesInExplorerBtn" && state.browse.selectedSeriesId) {
    return jumpToExplorer("releases", {
      seriesId: state.browse.selectedSeriesId,
      uncached: document.getElementById("releasesUncachedSelect").value,
      category: document.getElementById("releasesCategorySelect").value,
    }, true);
  }

  const readBtn = e.target.closest(".read-release-btn");
  if (readBtn) {
    return openReader(readBtn.dataset.token, readBtn.dataset.title);
  }
  const inspectRelBtn = e.target.closest(".inspect-release-btn");
  if (inspectRelBtn) {
    return jumpToExplorer("pages", {
      releaseToken: inspectRelBtn.dataset.token,
      uncached: document.getElementById("releasesUncachedSelect").value,
    }, true);
  }

  if (e.target.id === "backToReleasesBtn") {
    return setBrowseStage("detail");
  }
  if (e.target.id === "copyReleaseTokenBtn" && state.browse.reader.releaseToken) {
    await navigator.clipboard.writeText(state.browse.reader.releaseToken);
    return showToast("Copied releaseToken");
  }
  if (e.target.id === "openStreamInExplorerBtn" && state.browse.reader.releaseToken) {
    return jumpToExplorer("pages", {
      releaseToken: state.browse.reader.releaseToken,
      uncached: state.browse.reader.uncached,
    }, true);
  }
  if (e.target.id === "readerCheckReadyBtn") {
    return fetchReaderPages(true);
  }
  if (e.target.id === "readerPrevBtn") return stepReaderPage(-1);
  if (e.target.id === "readerNextBtn") return stepReaderPage(1);
  if (e.target.id === "readerReloadImgBtn") {
    state.browse.reader.reloadTick++;
    return renderReaderViewport();
  }
  if (e.target.closest(".reader-nav-zone.prev")) return stepReaderPage(-1);
  if (e.target.closest(".reader-nav-zone.next")) return stepReaderPage(1);

  /* API Explorer clicks */
  if (e.target.id === "apiSendBtn") return sendExplorerRequest();
  if (e.target.id === "apiCopyUrlBtn") {
    const url = buildExplorerCurl(buildExplorerPath()).fullUrl;
    await navigator.clipboard.writeText(url);
    return showToast("Copied URL");
  }
  if (e.target.id === "apiCopyCurlBtn") {
    const curl = buildExplorerCurl(buildExplorerPath()).curl;
    await navigator.clipboard.writeText(curl);
    return showToast("Copied cURL");
  }
  if (e.target.id === "apiCopyJsonBtn") {
    if (!state.explorer.lastBodyText) return;
    await navigator.clipboard.writeText(state.explorer.lastBodyText);
    return showToast("Copied response");
  }

  /* Downloads clicks */
  const actBtn = e.target.closest(".act-btn");
  if (actBtn) {
    await api(`/admin/api/downloads/${actBtn.dataset.hash}/${actBtn.dataset.act}`, { method: "POST" });
    showToast("Updated transfer");
    return loadDownloads();
  }
  const pinBtn = e.target.closest(".act-pin");
  if (pinBtn) {
    await api(`/admin/api/downloads/${pinBtn.dataset.hash}/pin`, {
      method: "POST",
      body: JSON.stringify({ pinned: pinBtn.dataset.pinned === "true" }),
    });
    return loadDownloads();
  }
  const delBtn = e.target.closest(".act-del");
  if (delBtn) {
    const isCache = delBtn.dataset.tier === "cache";
    const delFiles = isCache && window.confirm("Also delete cached files on disk?");
    await api(`/admin/api/downloads/${delBtn.dataset.hash}?deleteFiles=${delFiles}`, { method: "DELETE" });
    showToast("Torrent removed");
    return loadDownloads();
  }
  const filesBtn = e.target.closest(".apply-files-btn");
  if (filesBtn) {
    const wrap = filesBtn.closest(".files-list");
    const selected = Array.from(wrap.querySelectorAll(".file-toggle:checked")).map((c) => Number(c.value));
    await api(`/admin/api/downloads/${filesBtn.dataset.hash}/files`, {
      method: "PUT",
      body: JSON.stringify({ selectedFiles: selected }),
    });
    showToast("Updated file priorities");
    return;
  }

  /* Mappings clicks */
  if (e.target.id === "anilistSearchBtn") {
    const q = document.getElementById("anilistSearchInput").value.trim();
    if (!q) return;
    const res = await api(`/admin/api/anilist/search?q=${encodeURIComponent(q)}`);
    document.getElementById("anilistResults").innerHTML = (res.results || []).map((m) => `
      <div class="al-card">
        <img src="${esc(m.coverUrl)}" alt="" />
        <div style="flex:1">
          <div class="item-title">${esc(m.title)}</div>
          <div class="muted">ID #${m.anilistId} • ${esc(m.status)}</div>
          <button class="btn btn-secondary btn-sm use-anilist-btn" data-id="${m.anilistId}" style="margin-top:4px">Use ID</button>
        </div>
      </div>`).join("") || `<div class="muted">No results.</div>`;
    return;
  }
  const useAl = e.target.closest(".use-anilist-btn");
  if (useAl) {
    document.getElementById("overrideAnilistInput").value = useAl.dataset.id;
    return;
  }
  if (e.target.id === "saveMappingBtn") {
    await api("/admin/api/mappings", {
      method: "PUT",
      body: JSON.stringify({
        normalizedTitle: document.getElementById("overrideNormInput").value.trim(),
        anilistId: Number(document.getElementById("overrideAnilistInput").value || 0),
        customCoverUrl: document.getElementById("overrideCoverInput").value.trim(),
      }),
    });
    showToast("Mapping saved");
    return loadMappings();
  }
  const pickMap = e.target.closest(".pick-map-btn");
  if (pickMap) {
    document.getElementById("overrideNormInput").value = pickMap.dataset.norm;
    document.getElementById("overrideAnilistInput").value = pickMap.dataset.id;
    document.getElementById("overrideCoverInput").value = pickMap.dataset.cover;
    return;
  }
  const delMap = e.target.closest(".del-map-btn");
  if (delMap) {
    await api(`/admin/api/mappings/${encodeURIComponent(delMap.dataset.norm)}`, { method: "DELETE" });
    showToast("Mapping reset");
    return loadMappings();
  }

  /* Storage & Settings clicks */
  if (e.target.id === "scanPermBtn") {
    const res = await api("/admin/api/storage/scan", { method: "POST" });
    showToast(`Scanned ${res.scannedTorrents} .torrent files, adopted ${res.adoptedEntries}`);
    return refreshCurrent();
  }
  const purgeBtn = e.target.closest(".purge-btn");
  if (purgeBtn) {
    await api("/admin/api/cache/purge", {
      method: "POST",
      body: JSON.stringify({ scope: purgeBtn.dataset.scope }),
    });
    showToast("Cache purged");
    return refreshCurrent();
  }

  const copyBtn = e.target.closest(".copy-btn");
  if (copyBtn) {
    await navigator.clipboard.writeText(copyBtn.dataset.copy);
    showToast("Copied URL");
    return;
  }

  if (e.target.id === "saveSettingsBtn") {
    const f = document.getElementById("settingsForm");
    const payload = {
      nyaaUrl: f.nyaaUrl.value.trim(),
      defaultUncachedPolicy: f.defaultUncachedPolicy.value,
      permanentStorageDir: f.permanentStorageDir.value.trim(),
      p2pDiskQuotaBytes: Math.round(Number(f.p2pDiskQuotaGiB.value || 20) * 1024 * 1024 * 1024),
      p2pSeedRatio: Number(f.p2pSeedRatio.value || 0),
      p2pSeedMaxDurationSec: Math.round(Number(f.p2pSeedMaxHours.value || 0) * 3600),
      permanentSeedRatio: Number(f.permanentSeedRatio.value || 0),
      permanentSeedMaxDurationSec: Math.round(Number(f.permanentSeedMaxHours.value || 0) * 3600),
      p2pMaxUploadBps: Math.round(Number(f.p2pMaxUploadKiB.value || 0) * 1024),
      p2pMaxDownloadBps: Math.round(Number(f.p2pMaxDownloadKiB.value || 0) * 1024),
    };
    if (f.torboxApiKey.value.trim()) payload.torboxApiKey = f.torboxApiKey.value.trim();
    if (f.apiToken.value.trim()) payload.apiToken = f.apiToken.value.trim();
    await api("/admin/api/settings", { method: "PUT", body: JSON.stringify(payload) });
    showToast("Settings saved");
    return refreshCurrent();
  }
});

updateExplorerUI();
refreshCurrent();
