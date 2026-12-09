// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useState } from "react";
import { NavLink, Outlet, useLocation } from "react-router-dom";
import {
  BookOpen,
  Cloud,
  Compass,
  Download,
  HardDrive,
  KeyRound,
  Link2,
  Menu,
  Search,
  Settings,
  Terminal,
  X,
} from "lucide-react";
import { useApp } from "../context/AppContext";
import { fmtDuration, fmtProviderName } from "../lib/format";

const navItems = [
  { to: "/admin/downloads", label: "Downloads & Queue", icon: Download },
  { to: "/admin/browse", label: "Browse & Search", icon: Compass },
  { to: "/admin/indexer", label: "Indexer Search", icon: Search },
  { to: "/admin/services", label: "Services", icon: Cloud },
  { to: "/admin/storage", label: "Storage & Cache", icon: HardDrive },
  { to: "/admin/mappings", label: "Catalog & Mappings", icon: Link2 },
  { to: "/admin/explorer", label: "API Explorer", icon: Terminal },
];

const settingsItem = { to: "/admin/settings", label: "Settings & Extensions", icon: Settings };

const navLinkClass = ({ isActive }: { isActive: boolean }) =>
  `flex items-center gap-2.5 rounded-lg border px-3 py-2 text-sm transition-colors ${
    isActive
      ? "border-indigo-500/40 bg-indigo-500/15 font-semibold text-white"
      : "border-transparent text-slate-400 hover:bg-slate-800/70 hover:text-slate-100"
  }`;

export function Layout() {
  const { overview, overviewUpdatedAt, overviewError, authRequired, openTokenModal } = useApp();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const location = useLocation();
  const isReaderRoute = location.pathname.startsWith("/admin/reader/");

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
        <div className="flex items-center gap-3">
          <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-indigo-600/20 text-indigo-400 ring-1 ring-indigo-500/40">
            <BookOpen className="h-4 w-4" />
          </span>
          <div>
            <h1 className="text-base font-bold tracking-tight text-slate-100">Komabox</h1>
          </div>
        </div>
        <button
          type="button"
          onClick={() => setMobileOpen(false)}
          className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-800 hover:text-slate-100 lg:hidden"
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
              onClick={() => setMobileOpen(false)}
              className={navLinkClass}
            >
              <Icon className="h-4 w-4 shrink-0" />
              <span>{item.label}</span>
            </NavLink>
          );
        })}
      </nav>

      <div className="mt-auto space-y-2.5 border-t border-slate-800 pt-3">
        <NavLink
          to={settingsItem.to}
          onClick={() => setMobileOpen(false)}
          className={navLinkClass}
        >
          <settingsItem.icon className="h-4 w-4 shrink-0" />
          <span>{settingsItem.label}</span>
        </NavLink>
        {overview && (
          <div className="space-y-1 px-1 text-[11px] text-slate-400">
            <div className="flex items-center justify-between">
              <span>Uptime</span>
              <span className="text-slate-300">{fmtDuration(liveUptimeSec)}</span>
            </div>
            <div className="flex items-center justify-between">
              <span>Debrid</span>
              <span className="truncate pl-2 text-slate-300">
                {overview.debridProviders && overview.debridProviders.length > 0
                  ? overview.debridProviders.map((p) => fmtProviderName(p)).join(", ")
                  : fmtProviderName(overview.debridProvider) || "Disabled"}
              </span>
            </div>
          </div>
        )}
        <div className="flex items-center justify-between gap-2 px-1">
          <span className="flex items-center gap-1.5 text-xs text-slate-400">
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
            className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
          >
            <KeyRound className="h-3 w-3" />
            Token
          </button>
        </div>
      </div>
    </div>
  );

  return (
    <div className="flex min-h-screen bg-slate-950 text-slate-100">
      {/* Desktop sidebar */}
      <aside className="hidden w-64 shrink-0 border-r border-slate-800 bg-slate-900/90 lg:block">
        <div className="sticky top-0 h-screen">{sidebarContent}</div>
      </aside>

      {/* Mobile drawer */}
      {mobileOpen && (
        <div className="fixed inset-0 z-40 flex lg:hidden">
          <div className="fixed inset-0 bg-black/60" onClick={() => setMobileOpen(false)} />
          <aside className="relative z-50 w-64 border-r border-slate-800 bg-slate-900">
            {sidebarContent}
          </aside>
        </div>
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        {!isReaderRoute && (
          <header className="flex items-center justify-between border-b border-slate-800 bg-slate-900/60 px-4 py-3 lg:hidden">
            <button
              type="button"
              onClick={() => setMobileOpen(true)}
              className="inline-flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1.5 text-xs text-slate-200"
            >
              <Menu className="h-4 w-4" />
              Menu
            </button>
            <span className="text-sm font-semibold">Komabox</span>
            <button
              type="button"
              onClick={openTokenModal}
              className="rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1.5 text-xs text-slate-200"
            >
              Token
            </button>
          </header>
        )}

        <main className={`mx-auto w-full flex-1 ${isReaderRoute ? "max-w-7xl p-3 sm:p-5" : "max-w-6xl p-4 sm:p-6"}`}>
          <Outlet />
        </main>
      </div>
    </div>
  );
}
