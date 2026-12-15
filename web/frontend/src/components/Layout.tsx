// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useState } from "react";
import { Link, Navigate, NavLink, Outlet, useLocation } from "react-router-dom";
import {
  Cloud,
  Compass,
  Download,
  HardDrive,
  Home,
  KeyRound,
  Link2,
  Menu,
  ScrollText,
  Search,
  Settings,
  Terminal,
  X,
} from "lucide-react";
import { useApp } from "../context/AppContext";
import { fetchHealthz } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { fmtDuration, fmtProviderName } from "../lib/format";

const navItems = [
  { to: "/admin", label: "Home", icon: Home, end: true },
  { to: "/admin/downloads", label: "Downloads & Queue", icon: Download, end: false },
  { to: "/admin/browse", label: "Browse & Search", icon: Compass, end: false },
  { to: "/admin/indexer", label: "Indexer Search", icon: Search, end: false },
  { to: "/admin/services", label: "Services", icon: Cloud, end: false },
  { to: "/admin/storage", label: "Storage & Cache", icon: HardDrive, end: false },
  { to: "/admin/mappings", label: "Catalog & Mappings", icon: Link2, end: false },
  { to: "/admin/logs", label: "Logs", icon: ScrollText, end: false },
  { to: "/admin/explorer", label: "API Explorer", icon: Terminal, end: false },
];

const settingsItem = { to: "/admin/settings", label: "Settings & Extensions", icon: Settings };

const navLinkClass = ({ isActive }: { isActive: boolean }) =>
  `flex items-center gap-2.5 rounded-lg border px-3 py-2 text-sm transition-colors ${
    isActive
      ? "border-brand-500/40 bg-brand-500/15 font-semibold text-white"
      : "border-transparent text-neutral-400 hover:bg-neutral-800/70 hover:text-neutral-100"
  }`;

function AdminDisabledScreen() {
  useDocumentTitle("Disabled", "Komabox Admin");
  return (
    <div className="flex min-h-screen items-center justify-center bg-neutral-950 p-4 text-neutral-100">
      <div className="w-full max-w-md space-y-3 rounded-xl border border-neutral-800 bg-neutral-900/90 p-6 shadow-2xl">
        <div className="flex items-center gap-3">
          <img src="/favicon.svg" alt="Komabox" className="h-8 w-8 shrink-0" />
          <div>
            <h1 className="text-base font-semibold text-neutral-100">Admin Dashboard Disabled</h1>
            <p className="text-xs text-neutral-400">Running in headless .env mode</p>
          </div>
        </div>
        <p className="text-xs leading-relaxed text-neutral-300">
          The Web Admin Dashboard and <code className="text-brand-300">/admin/api/*</code> are
          disabled because <code className="text-brand-300">KOMABOX_ADMIN_KEY</code> is blank.
          You can configure all settings directly in <code className="text-brand-300">.env</code>,
          or set <code className="text-brand-300">KOMABOX_ADMIN_KEY</code> and restart Komabox
          to enable the dashboard.
        </p>
      </div>
    </div>
  );
}

export function Layout() {
  const { overview, overviewUpdatedAt, overviewError, authRequired, adminDisabled, authRevision, openTokenModal } = useApp();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [buildInfo, setBuildInfo] = useState<{ version?: string; commit?: string } | null>(null);
  const location = useLocation();
  const isReaderRoute = location.pathname.startsWith("/admin/reader/");
  const isSeriesRoute = location.pathname.startsWith("/admin/series/");

  useEffect(() => {
    if (!mobileOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setMobileOpen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [mobileOpen]);

  useEffect(() => {
    let cancelled = false;
    void fetchHealthz().then((h) => {
      if (!cancelled && h) setBuildInfo({ version: h.version, commit: h.commit });
    });
    return () => {
      cancelled = true;
    };
  }, [authRevision]);

  useEffect(() => {
    if (!overview) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => {
      setNowMs(Date.now());
    }, 1000);
    return () => window.clearInterval(id);
  }, [overview, overviewUpdatedAt]);

  const liveUptimeSec = overview
    ? overview.uptimeSec + Math.max(0, Math.floor((nowMs - overviewUpdatedAt) / 1000))
    : 0;

  const sidebarContent = (
    <div className="flex h-full flex-col gap-5 p-4">
      <div className="flex items-center justify-between px-1">
        <Link
          to="/admin"
          onClick={() => setMobileOpen(false)}
          className="flex items-center gap-3 hover:opacity-90"
        >
          <img src="/favicon.svg" alt="Komabox" className="h-8 w-8 shrink-0" />
          <div>
            <h1 className="text-base font-bold tracking-tight text-neutral-100">Komabox</h1>
          </div>
        </Link>
        <button
          type="button"
          onClick={() => setMobileOpen(false)}
          className="rounded-lg p-1.5 text-neutral-400 hover:bg-neutral-800 hover:text-neutral-100 lg:hidden"
          aria-label="Close navigation"
        >
          <X className="h-4 w-4" />
        </button>
      </div>

      <nav className="flex flex-col gap-1">
        {navItems.map((item) => {
          const Icon = item.icon;
          return (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.end}
              onClick={() => setMobileOpen(false)}
              className={navLinkClass}
            >
              <Icon className="h-4 w-4 shrink-0" />
              <span>{item.label}</span>
            </NavLink>
          );
        })}
      </nav>

      <div className="mt-auto space-y-2.5">
        <NavLink
          to={settingsItem.to}
          onClick={() => setMobileOpen(false)}
          className={navLinkClass}
        >
          <settingsItem.icon className="h-4 w-4 shrink-0" />
          <span>{settingsItem.label}</span>
        </NavLink>
        <div className="space-y-2.5 border-t border-neutral-800 pt-3">
          {overview && (
            <div className="space-y-1 px-1 text-[11px] text-neutral-400">
              <div className="flex items-center justify-between">
                <span>Uptime</span>
                <span className="text-neutral-300">{fmtDuration(liveUptimeSec)}</span>
              </div>
              <div className="flex items-center justify-between">
                <span>Debrid</span>
                <span className="truncate pl-2 text-neutral-300">
                  {overview.debridProviders && overview.debridProviders.length > 0
                    ? overview.debridProviders.map((p) => fmtProviderName(p)).join(", ")
                    : fmtProviderName(overview.debridProvider) || "Disabled"}
                </span>
              </div>
              {buildInfo?.version && (
                <div className="flex items-center justify-between">
                  <span>Version</span>
                  <span
                    className="truncate pl-2 text-neutral-300"
                    title={buildInfo.commit ? `Commit ${buildInfo.commit}` : undefined}
                  >
                    {buildInfo.version === "dev" ? "dev" : `v${buildInfo.version}`}
                    {buildInfo.commit &&
                      buildInfo.commit !== "unknown" &&
                      ` · ${buildInfo.commit.slice(0, 7)}`}
                  </span>
                </div>
              )}
            </div>
          )}
          <div className="flex items-center justify-between gap-2 px-1">
            <span className="flex items-center gap-1.5 text-xs text-neutral-400">
              <span
                className={`h-2 w-2 rounded-full ${
                  authRequired
                    ? "bg-amber-400"
                    : overviewError
                      ? "bg-red-500"
                      : overview
                        ? "bg-emerald-500"
                        : "bg-amber-400"
                }`}
              />
              {authRequired
                ? "Auth required"
                : overviewError
                  ? "Disconnected"
                  : overview
                    ? "Connected"
                    : "Connecting..."}
            </span>
            <button
              type="button"
              onClick={openTokenModal}
              className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
            >
              <KeyRound className="h-3 w-3" />
              Token
            </button>
          </div>
        </div>
      </div>
    </div>
  );

  if (adminDisabled) {
    return <AdminDisabledScreen />;
  }

  if (overview && overview.setupCompleted === false && !isReaderRoute && !isSeriesRoute) {
    return <Navigate to="/admin/setup" replace />;
  }

  return (
    <div className="flex min-h-screen bg-neutral-950 text-neutral-100">
      {/* Desktop sidebar */}
      <aside className="hidden w-64 shrink-0 border-r border-neutral-800 bg-neutral-900/90 lg:block">
        <div className="sticky top-0 h-screen">{sidebarContent}</div>
      </aside>

      {/* Mobile drawer */}
      <div
        aria-hidden={!mobileOpen}
        inert={!mobileOpen}
        className={`fixed inset-0 z-40 flex lg:hidden ${
          mobileOpen ? "pointer-events-auto" : "pointer-events-none"
        }`}
      >
        <div
          className={`fixed inset-0 bg-black/60 transition-opacity duration-200 ease-out ${
            mobileOpen ? "opacity-100" : "opacity-0"
          }`}
          onClick={() => setMobileOpen(false)}
        />
        <aside
          className={`relative z-50 h-full w-64 overflow-y-auto border-r border-neutral-800 bg-neutral-900 transition-transform duration-200 ease-out ${
            mobileOpen ? "translate-x-0" : "-translate-x-full"
          }`}
        >
          {sidebarContent}
        </aside>
      </div>

      <div className="flex min-w-0 flex-1 flex-col">
        {!isReaderRoute && (
          <header className="flex items-center justify-between border-b border-neutral-800 bg-neutral-900/60 px-4 py-3 lg:hidden">
            <button
              type="button"
              onClick={() => setMobileOpen(true)}
              className="inline-flex items-center gap-2 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200"
            >
              <Menu className="h-4 w-4" />
              Menu
            </button>
            <Link to="/admin" className="text-sm font-semibold hover:text-white">
              Komabox
            </Link>
            <button
              type="button"
              onClick={openTokenModal}
              className="rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200"
            >
              Token
            </button>
          </header>
        )}

        <main className={`mx-auto w-full flex-1 ${isReaderRoute ? "max-w-7xl p-3 sm:p-5" : "max-w-6xl p-4 sm:p-6"}`}>
          <Outlet key={authRevision} />
        </main>
      </div>
    </div>
  );
}
