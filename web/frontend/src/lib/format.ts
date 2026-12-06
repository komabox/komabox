export function fmtBytes(n?: number): string {
  if (!n || n <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let idx = 0;
  let val = n;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export function fmtRate(bps?: number): string {
  return `${fmtBytes(bps)}/s`;
}

export function fmtDate(unixSec?: number): string {
  if (!unixSec || unixSec <= 0) return "-";
  return new Date(unixSec * 1000).toLocaleDateString();
}

export function fmtDuration(sec?: number): string {
  if (!sec || sec < 0) return "-";
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${s}s`;
  return `${s}s`;
}

export function fmtCategory(cat?: string): string {
  switch (cat) {
    case "3_0":
      return "All Literature";
    case "3_1":
      return "English";
    case "3_2":
      return "Non-English";
    case "3_3":
      return "Raw";
    default:
      return cat || "";
  }
}

export function cleanDescription(raw?: string): string {
  if (!raw) return "";
  return raw
    .replace(/<br\s*\/?>/gi, "\n")
    .replace(/<[^>]*>/g, "")
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, "\"")
    .replace(/&#039;/g, "'")
    .trim();
}

export function streamPageUrl(
  releaseToken: string,
  pageIndex: number,
  options?: { uncached?: string; token?: string; cacheBust?: number },
): string {
  const params = new URLSearchParams();
  if (options?.uncached) params.set("uncached", options.uncached);
  if (options?.token) params.set("token", options.token);
  if (options?.cacheBust) params.set("_ts", String(options.cacheBust));
  const qs = params.toString();
  return `/api/v1/stream/${encodeURIComponent(releaseToken)}/pages/${pageIndex}${qs ? `?${qs}` : ""}`;
}

export function availabilityBadgeTone(avail: string): string {
  switch (avail) {
    case "local":
    case "debrid_cached":
      return "bg-emerald-500/20 text-emerald-300 border-emerald-500/30";
    case "downloading":
      return "bg-sky-500/20 text-sky-300 border-sky-500/30";
    case "p2p_seeded":
      return "bg-indigo-500/20 text-indigo-300 border-indigo-500/30";
    case "uncached":
      return "bg-amber-500/20 text-amber-300 border-amber-500/30";
    default:
      return "bg-slate-700/60 text-slate-300 border-slate-600";
  }
}
