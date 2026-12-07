import { useState } from "react";
import { RefreshCw, Trash2 } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { fmtBytes } from "../lib/format";

export function StoragePage() {
  const { overview, refreshOverview, notify, confirm } = useApp();
  const [scanning, setScanning] = useState(false);
  const [purgingScope, setPurgingScope] = useState<string | null>(null);

  const st = overview?.stats;
  const quota = overview?.p2pDiskQuotaBytes || 1;
  const used = st?.p2pCacheBytes || 0;
  const pct = Math.min(100, Math.round((used / quota) * 100));

  const rescanPermanent = async () => {
    setScanning(true);
    try {
      const res = await apiJSON<{ scannedTorrents: number; adoptedEntries: number }>(
        "/admin/api/storage/scan",
        { method: "POST" },
      );
      notify(
        `Scanned ${res.scannedTorrents} .torrent files, adopted ${res.adoptedEntries} entries`,
        "success",
      );
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Scan failed", "error");
    } finally {
      setScanning(false);
    }
  };

  const purgeScope = async (scope: string, label: string, danger: boolean) => {
    const ok = await confirm({
      title: "Confirm Cache Purge",
      message: danger
        ? `Are you sure you want to run "${label}"? Unpinned cache torrents or cached entries will be evicted (permanent storage is never touched).`
        : `Are you sure you want to run "${label}"? Cached entries will be cleared and rebuilt on demand.`,
      confirmLabel: "Purge",
      danger,
    });
    if (!ok) return;

    setPurgingScope(scope);
    try {
      await apiJSON("/admin/api/cache/purge", {
        method: "POST",
        body: JSON.stringify({ scope }),
      });
      notify(`Purged ${label}`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Purge failed", "error");
    } finally {
      setPurgingScope(null);
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h2 className="text-xl font-bold text-slate-100">Storage &amp; Cache</h2>
        <p className="text-xs text-slate-400">
          Permanent storage adoption, LRU cache quota, and SQLite metadata cache statistics
        </p>
      </div>

      {/* Permanent Storage */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4 space-y-3">
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-semibold text-slate-100">Permanent Storage (Non-Evictable)</h3>
          <button
            type="button"
            disabled={scanning}
            onClick={() => void rescanPermanent()}
            className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-500 disabled:opacity-60"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${scanning ? "animate-spin" : ""}`} />
            Rescan &amp; Adopt
          </button>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Status</div>
            <div className="mt-1 text-sm font-semibold text-slate-100">
              {overview?.permanentStorage ? "Enabled (Primary)" : "Disabled"}
            </div>
          </div>
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Directory</div>
            <div className="mt-1 truncate text-sm font-semibold text-slate-100">
              {overview?.permanentStorageDir || "Not configured"}
            </div>
          </div>
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Permanent Torrents</div>
            <div className="mt-1 text-sm font-semibold text-slate-100">
              {st?.p2pPermanentCount || 0} ({fmtBytes(st?.p2pPermanentBytes)})
            </div>
          </div>
        </div>
      </div>

      {/* Cache Quota & Stats */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4 space-y-4">
        <h3 className="text-sm font-semibold text-slate-100">Cache Quota &amp; Statistics</h3>

        <div>
          <div className="mb-1.5 flex items-center justify-between text-xs text-slate-300">
            <span>Cache Disk Usage</span>
            <span>
              {fmtBytes(used)} / {fmtBytes(quota)} ({pct}%)
            </span>
          </div>
          <div className="h-2 w-full overflow-hidden rounded-full bg-slate-950">
            <div className="h-full bg-indigo-500 transition-all" style={{ width: `${pct}%` }} />
          </div>
        </div>

        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
          {[
            ["Known Nyaa Torrents", st?.torrentsCount || 0],
            ["Cached .torrent Blobs", st?.metainfoCount || 0],
            ["Parsed File Entries", st?.torrentFilesCount || 0],
            ["Nyaa Query Cache", st?.nyaaQueryCacheCount || 0],
            ["AniList Metadata Cache", st?.metadataCacheCount || 0],
            ["Debrid Cache", st?.debridCacheCount || 0],
          ].map(([label, value]) => (
            <div key={String(label)} className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
              <div className="text-[11px] text-slate-400">{label}</div>
              <div className="mt-1 text-base font-semibold text-slate-100">{value}</div>
            </div>
          ))}
        </div>

        <div className="flex flex-wrap gap-2 pt-1">
          {[
            { scope: "nyaa", label: "Purge Nyaa Query Cache", danger: false },
            { scope: "metadata", label: "Purge AniList Cache", danger: false },
            { scope: "debrid", label: "Purge Debrid Cache", danger: false },
            { scope: "p2p_cache", label: "Evict Unpinned Cache Torrents", danger: true },
            { scope: "all", label: "Purge All Caches", danger: true },
          ].map((btn) => (
            <button
              key={btn.scope}
              type="button"
              disabled={purgingScope !== null}
              onClick={() => void purgeScope(btn.scope, btn.label, btn.danger)}
              className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium disabled:opacity-50 ${
                btn.danger
                  ? "border-red-500/40 bg-red-500/15 text-red-300 hover:bg-red-500/25"
                  : "border-slate-700 bg-slate-800 text-slate-200 hover:border-slate-500"
              }`}
            >
              <Trash2 className="h-3.5 w-3.5" />
              {btn.label}
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}
