// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useRef, useState, type FormEvent } from "react";
import { Link, NavLink, Outlet, useLocation, useNavigate } from "react-router-dom";
import { Check, Download, KeyRound, MoreVertical, Search, Shield, Smartphone } from "lucide-react";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { shouldShowIndexerSetupGate } from "../lib/readerIndexerGate";
import { usePwaInstall } from "../lib/usePwaInstall";
import { useWebReaderDownscale } from "../lib/useWebReaderPrefs";
import { GetKomaboxDialog } from "./GetKomaboxDialog";
import { ReaderIndexerSetupGate } from "./ReaderIndexerSetupGate";

const navLinkClass = ({ isActive }: { isActive: boolean }) =>
  `rounded-lg px-2 py-1.5 text-sm transition-colors sm:px-3 ${
    isActive
      ? "bg-brand-500/15 font-semibold text-white"
      : "text-neutral-400 hover:bg-neutral-800/70 hover:text-neutral-100"
  }`;

export function ReaderLayout() {
  const { accessToken, openTokenGate, clearToken, indexerConfigured, adminEnabled } =
    useReaderAuth();
  const [downscale, setDownscale] = useWebReaderDownscale();
  const navigate = useNavigate();
  const location = useLocation();
  const [query, setQuery] = useState("");
  const [menuOpen, setMenuOpen] = useState(false);
  const [getOpen, setGetOpen] = useState(false);
  const [getSection, setGetSection] = useState<"all" | "clients">("all");
  const menuRef = useRef<HTMLDivElement | null>(null);
  const install = usePwaInstall();

  useEffect(() => {
    if (!menuOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setMenuOpen(false);
    };
    document.addEventListener("mousedown", onMouseDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onMouseDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [menuOpen]);

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    const q = query.trim();
    navigate(q ? `/browse?q=${encodeURIComponent(q)}` : "/browse");
  };

  const showIndexerSetupGate = shouldShowIndexerSetupGate(location.pathname, indexerConfigured);

  return (
    <div className="flex min-h-screen flex-col bg-neutral-950 text-neutral-100">
      <header className="sticky top-0 z-30 border-b border-neutral-800/80 bg-neutral-950/95 backdrop-blur">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-2 gap-y-2 px-4 py-3 sm:gap-x-3">
          <Link to="/" className="flex shrink-0 items-center gap-2 hover:opacity-90">
            <img src="/favicon.svg" alt="Komabox" className="h-7 w-7" />
            <span className="text-sm font-bold tracking-tight text-neutral-100">Komabox</span>
          </Link>

          <nav className="ml-auto flex items-center gap-1 sm:ml-0">
            <NavLink to="/" end className={navLinkClass}>
              Home
            </NavLink>
            <NavLink to="/browse" className={navLinkClass}>
              Browse
            </NavLink>
          </nav>

          <form onSubmit={onSubmit} className="hidden sm:block sm:ml-auto sm:w-64">
            <div className="relative">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-neutral-500" />
              <input
                type="search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="Search manga…"
                aria-label="Search manga"
                className="h-9 w-full rounded-lg border border-neutral-700 bg-neutral-900 py-0 pl-9 pr-3 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
            </div>
          </form>

          {!install.installed && (
            <button
              type="button"
              onClick={() => {
                setGetSection("all");
                setGetOpen(true);
              }}
              aria-label="Get Komabox"
              title="Get Komabox"
              className="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-neutral-700 bg-neutral-800 p-0 text-neutral-200 hover:border-neutral-500"
            >
              <Download className="h-4 w-4" />
            </button>
          )}

          <div className="relative" ref={menuRef}>
            <button
              type="button"
              onClick={() => setMenuOpen((open) => !open)}
              aria-label="Menu"
              aria-expanded={menuOpen}
              className="inline-flex h-9 w-9 items-center justify-center rounded-lg border border-neutral-700 bg-neutral-800 p-0 text-neutral-200 hover:border-neutral-500"
            >
              <MoreVertical className="h-4 w-4" />
            </button>
            {menuOpen && (
              <div className="absolute right-0 z-40 mt-2 w-48 rounded-lg border border-neutral-700 bg-neutral-900 p-1 shadow-xl">
                <button
                  type="button"
                  onClick={() => setDownscale(!downscale)}
                  aria-pressed={downscale}
                  className="flex w-full items-center gap-2 rounded-md px-3 py-2 text-left text-xs text-neutral-200 hover:bg-neutral-800"
                >
                  <span
                    className={`flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded border ${
                      downscale
                        ? "border-brand-500 bg-brand-500/20 text-brand-200"
                        : "border-neutral-600 bg-neutral-900 text-transparent"
                    }`}
                  >
                    <Check className="h-3 w-3" />
                  </span>
                  Downscale images
                </button>
                {install.installed && (
                  <button
                    type="button"
                    onClick={() => {
                      setMenuOpen(false);
                      setGetSection("clients");
                      setGetOpen(true);
                    }}
                    className="flex w-full items-center gap-2 rounded-md px-3 py-2 text-left text-xs text-neutral-200 hover:bg-neutral-800"
                  >
                    <Smartphone className="h-3.5 w-3.5 shrink-0 text-neutral-400" />
                    Connect a client
                  </button>
                )}
                <Link
                  to="/admin"
                  onClick={() => setMenuOpen(false)}
                  className="flex items-center gap-2 rounded-md px-3 py-2 text-xs text-neutral-200 hover:bg-neutral-800"
                >
                  <Shield className="h-3.5 w-3.5 shrink-0 text-neutral-400" />
                  Admin Dashboard
                </Link>
                <button
                  type="button"
                  onClick={() => {
                    setMenuOpen(false);
                    openTokenGate();
                  }}
                  className="flex w-full items-center gap-2 rounded-md px-3 py-2 text-left text-xs text-neutral-200 hover:bg-neutral-800"
                >
                  <KeyRound className="h-3.5 w-3.5 shrink-0 text-neutral-400" />
                  Access Token
                </button>
                {accessToken && (
                  <button
                    type="button"
                    onClick={() => {
                      setMenuOpen(false);
                      clearToken();
                    }}
                    className="block w-full rounded-md px-3 py-2 text-left text-xs text-neutral-200 hover:bg-neutral-800"
                  >
                    Clear token
                  </button>
                )}
              </div>
            )}
          </div>
        </div>
      </header>

      <main className="mx-auto w-full max-w-6xl flex-1 px-4 py-6">
        {showIndexerSetupGate ? (
          <ReaderIndexerSetupGate adminEnabled={adminEnabled} />
        ) : (
          <Outlet />
        )}
      </main>

      <GetKomaboxDialog
        open={getOpen}
        onClose={() => setGetOpen(false)}
        initialSection={getSection}
        install={install}
      />
    </div>
  );
}
