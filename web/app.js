const state = {
  view: "downloads",
  token: localStorage.getItem("komabox_token") || "",
};

const viewTitles = {
  downloads: "Downloads & Queue",
  mappings: "Catalog & Mappings",
  storage: "Storage & Cache",
  settings: "Settings & Extensions",
};

function showToast(msg) {
  const el = document.getElementById("toast");
  el.textContent = msg;
  el.classList.remove("hidden");
  setTimeout(() => el.classList.add("hidden"), 2800);
}

async function api(path, opts = {}) {
  const headers = Object.assign({ "Content-Type": "application/json" }, opts.headers || {});
  if (state.token) {
    headers["Authorization"] = "Bearer " + state.token;
  }
  const resp = await fetch(path, Object.assign({}, opts, { headers }));
  if (resp.status === 401) {
    const entered = window.prompt("Komabox API token required:");
    if (entered !== null) {
      state.token = entered.trim();
      localStorage.setItem("komabox_token", state.token);
      return api(path, opts);
    }
    throw new Error("Unauthorized");
  }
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

function esc(s) {
  return String(s ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function switchView(name) {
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
    document.getElementById("authStatus").textContent = state.token ? "Token set" : "Open / No token";

    if (state.view === "downloads") await loadDownloads();
    if (state.view === "mappings") await loadMappings();
    if (state.view === "storage") loadStorage(ov);
    if (state.view === "settings") await loadSettings(ov);
  } catch (err) {
    showToast(err.message);
  }
}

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

document.addEventListener("click", async (e) => {
  const nav = e.target.closest(".nav-btn");
  if (nav) return switchView(nav.dataset.view);

  if (e.target.id === "refreshBtn") return refreshCurrent();
  if (e.target.id === "tokenBtn") {
    const val = window.prompt("Set API Bearer Token (blank to clear):", state.token);
    if (val !== null) {
      state.token = val.trim();
      localStorage.setItem("komabox_token", state.token);
      refreshCurrent();
    }
    return;
  }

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

refreshCurrent();
