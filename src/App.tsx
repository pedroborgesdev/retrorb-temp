import { Component, lazy, type ErrorInfo, type ReactNode } from 'react';
import { HashRouter, Route, Routes } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { AppShell } from './components/AppShell';
import { tCore } from './i18n/core';
import { logError } from './lib/logger';
import { HomePage } from './pages/HomePage';

const ExplorePage = lazy(() => import('./pages/ExplorePage').then((m) => ({ default: m.ExplorePage })));
const ConsolesPage = lazy(() => import('./pages/ConsolesPage').then((m) => ({ default: m.ConsolesPage })));
const SourcesPage = lazy(() => import('./pages/SourcesPage').then((m) => ({ default: m.SourcesPage })));
const GamePage = lazy(() => import('./pages/GamePage').then((m) => ({ default: m.GamePage })));
const LibraryPage = lazy(() => import('./pages/LibraryPage').then((m) => ({ default: m.LibraryPage })));
const InstalledGamePage = lazy(() => import('./pages/InstalledGamePage').then((m) => ({ default: m.InstalledGamePage })));
const DownloadsPage = lazy(() => import('./pages/DownloadsPage').then((m) => ({ default: m.DownloadsPage })));
const RetroArchPage = lazy(() => import('./pages/RetroArchPage').then((m) => ({ default: m.RetroArchPage })));
const SettingsPage = lazy(() => import('./pages/SettingsPage').then((m) => ({ default: m.SettingsPage })));

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      gcTime: 2 * 60_000,
      refetchOnWindowFocus: false,
    },
  },
});
class ErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('Interface error', error, info.componentStack);
    logError('ui.error_boundary', error.message || 'Render error', {
      stack: error.stack,
      component_stack: info.componentStack,
    });
  }
  render() {
    if (this.state.failed) return <div className="flex h-dvh flex-col items-center justify-center gap-4 bg-canvas p-6 font-sans text-ink"><h1 className="font-display text-lg font-semibold tracking-tight">{tCore('errorBoundary.title')}</h1><p className="text-sm text-muted">{tCore('errorBoundary.description')}</p><button onClick={() => location.reload()} className="rounded-md bg-accent px-4 py-2 text-sm text-white">{tCore('errorBoundary.reload')}</button></div>;
    return this.props.children;
  }
}
export default function App() {
  return (
    <ErrorBoundary>
      <QueryClientProvider client={queryClient}>
        <HashRouter>
          <Routes>
            <Route element={<AppShell />}>
              <Route index element={<HomePage />} />
              <Route path="explore" element={<ExplorePage />} />
              <Route path="consoles" element={<ConsolesPage />} />
              <Route path="sources" element={<SourcesPage />} />
              <Route path="game" element={<GamePage />} />
              <Route path="library" element={<LibraryPage />} />
              <Route path="library/game/:code" element={<InstalledGamePage />} />
              <Route path="downloads" element={<DownloadsPage />} />
              <Route path="retroarch" element={<RetroArchPage />} />
              <Route path="settings" element={<SettingsPage />} />
              <Route path="*" element={<HomePage />} />
            </Route>
          </Routes>
        </HashRouter>
      </QueryClientProvider>
    </ErrorBoundary>
  );
}
