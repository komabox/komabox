// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { BrowserRouter, Navigate, Outlet, Route, Routes, useParams } from "react-router-dom";
import { Layout } from "./components/Layout";
import { ReaderLayout } from "./components/ReaderLayout";
import { AppProvider } from "./context/AppContext";
import { ReaderAuthProvider } from "./context/ReaderAuthContext";
import { BrowsePage } from "./pages/BrowsePage";
import { DownloadsPage } from "./pages/DownloadsPage";
import { ExplorerPage } from "./pages/ExplorerPage";
import { HomePage } from "./pages/HomePage";
import { IndexerPage } from "./pages/IndexerPage";
import { LogsPage } from "./pages/LogsPage";
import { MangaReleaseRedirectPage } from "./pages/MangaReleaseRedirectPage";
import { MappingsPage } from "./pages/MappingsPage";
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

function AdminReaderRoute() {
  const { releaseToken = "" } = useParams<{ releaseToken: string }>();
  return <ReaderPage key={releaseToken} />;
}

function ReaderRoute() {
  const { releaseToken = "" } = useParams<{ releaseToken: string }>();
  return <ReaderPlayPage key={releaseToken} />;
}

function ReaderAuthLayout() {
  return (
    <ReaderAuthProvider>
      <Outlet />
    </ReaderAuthProvider>
  );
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
          <Route path="reader/:releaseToken" element={<AdminReaderRoute />} />
          <Route path="explorer" element={<ExplorerPage />} />
          <Route path="logs" element={<LogsPage />} />
          <Route path="mappings" element={<MappingsPage />} />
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
          <Route path="read/:releaseToken" element={<ReaderRoute />} />
          <Route path="manga/release/:releaseToken" element={<MangaReleaseRedirectPage />} />
        </Route>

        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </BrowserRouter>
  );
}
