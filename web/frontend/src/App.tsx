import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { Layout } from "./components/Layout";
import { AppProvider } from "./context/AppContext";
import { BrowsePage } from "./pages/BrowsePage";
import { DownloadsPage } from "./pages/DownloadsPage";
import { ExplorerPage } from "./pages/ExplorerPage";
import { MappingsPage } from "./pages/MappingsPage";
import { ReaderPage } from "./pages/ReaderPage";
import { SeriesPage } from "./pages/SeriesPage";
import { SettingsPage } from "./pages/SettingsPage";
import { StoragePage } from "./pages/StoragePage";

export function App() {
  return (
    <BrowserRouter>
      <AppProvider>
        <Routes>
          <Route element={<Layout />}>
            <Route path="/" element={<Navigate to="/downloads" replace />} />
            <Route path="/downloads" element={<DownloadsPage />} />
            <Route path="/browse" element={<BrowsePage />} />
            <Route path="/series/:seriesId" element={<SeriesPage />} />
            <Route path="/reader/:releaseToken" element={<ReaderPage />} />
            <Route path="/explorer" element={<ExplorerPage />} />
            <Route path="/mappings" element={<MappingsPage />} />
            <Route path="/storage" element={<StoragePage />} />
            <Route path="/settings" element={<SettingsPage />} />
            <Route path="*" element={<Navigate to="/downloads" replace />} />
          </Route>
        </Routes>
      </AppProvider>
    </BrowserRouter>
  );
}
