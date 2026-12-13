// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { BrowserRouter, Navigate, Route, Routes, useParams } from "react-router-dom";
import { Layout } from "./components/Layout";
import { AppProvider } from "./context/AppContext";
import { BrowsePage } from "./pages/BrowsePage";
import { DownloadsPage } from "./pages/DownloadsPage";
import { ExplorerPage } from "./pages/ExplorerPage";
import { HomePage } from "./pages/HomePage";
import { IndexerPage } from "./pages/IndexerPage";
import { LogsPage } from "./pages/LogsPage";
import { MappingsPage } from "./pages/MappingsPage";
import { MangaPage, MangaReleaseRedirectPage } from "./pages/MangaPage";
import { ReaderPage } from "./pages/ReaderPage";
import { SeriesPage } from "./pages/SeriesPage";
import { ServicesPage } from "./pages/ServicesPage";
import { SettingsPage } from "./pages/SettingsPage";
import { SetupPage } from "./pages/SetupPage";
import { StoragePage } from "./pages/StoragePage";

function ReaderRoute() {
  const { releaseToken = "" } = useParams<{ releaseToken: string }>();
  return <ReaderPage key={releaseToken} />;
}

function AdminRoutes() {
  return (
    <AppProvider>
      <Routes>
        <Route path="/admin/setup" element={<SetupPage />} />
        <Route path="/admin" element={<Layout />}>
          <Route index element={<HomePage />} />
          <Route path="downloads" element={<DownloadsPage />} />
          <Route path="browse" element={<BrowsePage />} />
          <Route path="indexer" element={<IndexerPage />} />
          <Route path="series/:seriesId" element={<SeriesPage />} />
          <Route path="reader/:releaseToken" element={<ReaderRoute />} />
          <Route path="explorer" element={<ExplorerPage />} />
          <Route path="logs" element={<LogsPage />} />
          <Route path="mappings" element={<MappingsPage />} />
          <Route path="storage" element={<StoragePage />} />
          <Route path="services" element={<ServicesPage />} />
          <Route path="settings" element={<SettingsPage />} />
          <Route path="*" element={<Navigate to="/admin" replace />} />
        </Route>
        <Route path="*" element={<Navigate to="/admin" replace />} />
      </Routes>
    </AppProvider>
  );
}

export function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/manga/release/:releaseToken" element={<MangaReleaseRedirectPage />} />
        <Route path="/manga/:seriesId" element={<MangaPage />} />
        <Route path="*" element={<AdminRoutes />} />
      </Routes>
    </BrowserRouter>
  );
}
