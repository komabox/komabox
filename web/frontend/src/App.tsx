// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { BrowserRouter, Navigate, Outlet, Route, Routes, useLocation } from "react-router-dom";
import { Layout } from "./components/Layout";
import { ReaderLayout } from "./components/ReaderLayout";
import { AppProvider } from "./context/AppContext";
import { ReaderAuthProvider, useReaderAuth } from "./context/ReaderAuthContext";
import { BrowsePage } from "./pages/BrowsePage";
import { DownloadsPage } from "./pages/DownloadsPage";
import { ExplorerPage } from "./pages/ExplorerPage";
import { HomePage } from "./pages/HomePage";
import { IndexerPage } from "./pages/IndexerPage";
import { LogsPage } from "./pages/LogsPage";
import { MangaReleaseRedirectPage } from "./pages/MangaReleaseRedirectPage";
import { LibraryPage } from "./pages/LibraryPage";
import { ReaderBrowsePage } from "./pages/ReaderBrowsePage";
import { ReaderHomePage } from "./pages/ReaderHomePage";
import { ReaderPage } from "./pages/ReaderPage";
import { ReaderPlayPage } from "./pages/ReaderPlayPage";
import { ReaderSeriesPage } from "./pages/ReaderSeriesPage";
import { SeriesPage } from "./pages/SeriesPage";
import { ServicesPage } from "./pages/ServicesPage";
import { SettingsPage } from "./pages/SettingsPage";
import { SetupPage } from "./pages/SetupPage";
import { StoragePage } from "./pages/StoragePage";

function ReaderAuthLayout() {
  return (
    <ReaderAuthProvider>
      <Outlet />
    </ReaderAuthProvider>
  );
}

function ReaderStandaloneLayout() {
  const { gateOpen } = useReaderAuth();
  if (gateOpen) return <div className="min-h-screen bg-neutral-950" />;
  return <Outlet />;
}

function MappingsRedirect() {
  const location = useLocation();
  return <Navigate to={`/admin/library${location.search}`} replace />;
}

export function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route
          path="/admin/setup"
          element={
            <AppProvider>
              <SetupPage />
            </AppProvider>
          }
        />
        <Route
          path="/admin"
          element={
            <AppProvider>
              <Layout />
            </AppProvider>
          }
        >
          <Route index element={<HomePage />} />
          <Route path="downloads" element={<DownloadsPage />} />
          <Route path="browse" element={<BrowsePage />} />
          <Route path="indexer" element={<IndexerPage />} />
          <Route path="series/:seriesId" element={<SeriesPage />} />
          <Route path="reader/:releaseToken" element={<ReaderPage />} />
          <Route path="explorer" element={<ExplorerPage />} />
          <Route path="logs" element={<LogsPage />} />
          <Route path="library" element={<LibraryPage />} />
          <Route path="mappings" element={<MappingsRedirect />} />
          <Route path="storage" element={<StoragePage />} />
          <Route path="services" element={<ServicesPage />} />
          <Route path="settings" element={<SettingsPage />} />
          <Route path="*" element={<Navigate to="/admin" replace />} />
        </Route>

        <Route element={<ReaderAuthLayout />}>
          <Route element={<ReaderLayout />}>
            <Route index element={<ReaderHomePage />} />
            <Route path="browse" element={<ReaderBrowsePage />} />
            <Route path="manga/:seriesId" element={<ReaderSeriesPage />} />
          </Route>
          <Route element={<ReaderStandaloneLayout />}>
            <Route path="read/:releaseToken" element={<ReaderPlayPage />} />
            <Route path="manga/release/:releaseToken" element={<MangaReleaseRedirectPage />} />
          </Route>
        </Route>

        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </BrowserRouter>
  );
}
