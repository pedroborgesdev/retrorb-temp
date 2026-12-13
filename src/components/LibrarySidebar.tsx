import { useEffect, useMemo, useRef, useState, type CSSProperties } from 'react';
import { ArrowDownAZ, ChevronDown, ChevronRight, FolderTree, LoaderCircle, Search, ShieldAlert, X } from 'lucide-react';
import { Link, useLocation } from 'react-router-dom';
import { prefetchManifestImages, scheduleHoverPrefetch } from '../api/images';
import { isAntivirusRisky, isAntivirusScanning } from './AntivirusRiskModal';
import { useInstalledGames } from '../hooks/useInstalledGames';
import {
  buildCoverAccentTheme,
  parseAccentHex,
  peekCoverAccent,
  peekGameAccent,
  pickThemeCoverUrl,
  prefetchCoverAccent,
} from '../lib/dominantColor';
import { useLibrary } from '../store/useLibrary';
import { getLocale, useLocale, type Locale } from '../i18n';
import { catalogT, useCatalogT } from '../i18n/catalog';
import type { InstalledGameManifest } from '../types/contracts';
import { Artwork, input } from './ui';
import { Listbox } from './Listbox';

export type LibraryOrderMode = 'alpha' | 'console';

export interface ConsoleGameGroup {
  consoleName: string;
  games: InstalledGameManifest[];
}

function compareTitles(a: InstalledGameManifest, b: InstalledGameManifest, locale: Locale = getLocale()): number {
  return (a.title || '').localeCompare(b.title || '', locale, { sensitivity: 'base' });
}

export function filterLibraryGames(
  games: readonly InstalledGameManifest[],
  query: string,
  consoleFilter: string,
): InstalledGameManifest[] {
  const q = query.trim().toLocaleLowerCase();
  return games.filter((g) => {
    if (consoleFilter && g.console !== consoleFilter) return false;
    if (q && !(g.title || '').toLocaleLowerCase().includes(q) && !g.console.toLocaleLowerCase().includes(q)) {
      return false;
    }
    return true;
  });
}

export function sortLibraryAlphabetical(
  games: readonly InstalledGameManifest[],
  locale: Locale = getLocale(),
): InstalledGameManifest[] {
  return [...games].sort((a, b) => compareTitles(a, b, locale));
}

export function groupLibraryByConsole(
  games: readonly InstalledGameManifest[],
  locale: Locale = getLocale(),
): ConsoleGameGroup[] {
  const buckets = new Map<string, InstalledGameManifest[]>();
  const otherLabel = catalogT('library.otherConsole', undefined, locale);
  for (const game of games) {
    const key = game.console || otherLabel;
    const list = buckets.get(key);
    if (list) list.push(game);
    else buckets.set(key, [game]);
  }
  return Array.from(buckets.entries())
    .sort(([left], [right]) => left.localeCompare(right, locale, { sensitivity: 'base' }))
    .map(([consoleName, list]) => ({
      consoleName,
      games: [...list].sort((a, b) => compareTitles(a, b, locale)),
    }));
}

export function LibrarySidebar({ fullWidth = false }: { fullWidth?: boolean }) {
  const t = useCatalogT();
  const locale = useLocale();
  const location = useLocation();
  const theme = useLibrary((s) => s.preferences.theme);
  const { data, isPending } = useInstalledGames();
  const [query, setQuery] = useState('');
  const [consoleFilter, setConsoleFilter] = useState('');
  const [mode, setMode] = useState<LibraryOrderMode>('alpha');
  const [collapsedConsoles, setCollapsedConsoles] = useState<Record<string, boolean>>({});
  const cancelPrefetchRef = useRef<(() => void) | null>(null);

  useEffect(() => () => {
    cancelPrefetchRef.current?.();
  }, []);

  const games = data?.games ?? [];
  const consoles = useMemo(
    () => [...new Set(games.map((g) => g.console).filter(Boolean))].sort((a, b) => a.localeCompare(b, locale, { sensitivity: 'base' })),
    [games, locale],
  );

  const filtered = useMemo(
    () => filterLibraryGames(games, query, consoleFilter),
    [games, query, consoleFilter],
  );
  const alphaGames = useMemo(() => sortLibraryAlphabetical(filtered, locale), [filtered, locale]);
  const consoleGroups = useMemo(() => groupLibraryByConsole(filtered, locale), [filtered, locale]);

  const routeMatch = location.pathname.match(/^\/library\/game\/([^/?#]+)/);
  const routeCode = routeMatch ? decodeURIComponent(routeMatch[1]) : null;
  const activeCode = routeCode ?? (location.pathname === '/library' ? (games[0]?.code ?? null) : null);

  const toggleGroup = (consoleName: string) => {
    setCollapsedConsoles((prev) => ({ ...prev, [consoleName]: !prev[consoleName] }));
  };

  const renderGameRow = (game: InstalledGameManifest, showConsole: boolean) => {
    const isActive = activeCode === game.code;
    const iconUrl = game.images.icon?.url ?? game.images.box_3d?.url ?? null;
    const colorCoverUrl = pickThemeCoverUrl(game.images.original_icon?.url, game.images.icon?.url, game.images.box_3d?.url);
    const avScanning = isAntivirusScanning(game.antivirus);
    const avRisky = isAntivirusRisky(game.antivirus);
    const handleRowPrefetchStart = () => {
      prefetchCoverAccent(colorCoverUrl);
      cancelPrefetchRef.current?.();
      cancelPrefetchRef.current = scheduleHoverPrefetch(() => {
        cancelPrefetchRef.current = null;
        prefetchManifestImages(game);
      }, 100);
    };
    const handleRowPrefetchCancel = () => {
      cancelPrefetchRef.current?.();
      cancelPrefetchRef.current = null;
    };
    const activeAccentRgb = isActive
      ? parseAccentHex(game.metadata.accent_color) ??
        peekGameAccent({
          source: game.source,
          url: game.game_url,
          title: game.title,
          console: game.console,
        }).color ??
        peekCoverAccent(colorCoverUrl).color
      : null;
    const activeRowTheme = activeAccentRgb ? buildCoverAccentTheme(activeAccentRgb, theme) : null;
    const activeRowStyle = activeRowTheme
      ? ({ '--retro-accent': activeRowTheme.accent, '--retro-on-accent': activeRowTheme.onAccent } as CSSProperties)
      : undefined;
    return (
      <Link
        key={game.code}
        to={`/library/game/${encodeURIComponent(game.code)}`}
        aria-current={isActive ? 'page' : undefined}
        title={game.title}
        style={activeRowStyle}
        onMouseEnter={handleRowPrefetchStart}
        onFocus={handleRowPrefetchStart}
        onMouseLeave={handleRowPrefetchCancel}
        onBlur={handleRowPrefetchCancel}
        className={`group relative flex items-center gap-2.5 rounded-xl border px-2.5 py-2 transition-all duration-150 focus-visible:outline-2 focus-visible:outline-accent ${
          isActive
            ? 'border-accent/35 bg-accent/12 text-ink shadow-xs'
            : 'border-transparent text-ink/90 hover:border-line/70 hover:bg-hover/80'
        }`}
      >
        {isActive && (
          <span aria-hidden="true" className="absolute bottom-2 left-0 top-2 w-[3px] rounded-r-full bg-accent" />
        )}
        <Artwork
          src={iconUrl}
          title={game.title}
          thumbWidth={64}
          fit="contain"
          className="size-8 shrink-0 rounded-md bg-inset/80 p-0.5"
        />
        <div className="min-w-0 flex-1">
          <p className={`truncate text-xs font-medium ${isActive ? 'text-accent font-semibold' : 'text-ink'}`}>
            {game.title}
          </p>
          {showConsole && (
            <p className="truncate text-[10px] text-muted">{game.console}</p>
          )}
        </div>
        {avScanning ? (
          <LoaderCircle size={13} className="shrink-0 animate-spin text-accent" aria-label={t('library.sidebar.avScanningAria')} />
        ) : avRisky ? (
          <ShieldAlert size={13} className="shrink-0 text-danger" aria-label={t('library.sidebar.avRiskyAria')} />
        ) : null}
      </Link>
    );
  };

  const containerClass = fullWidth
    ? 'retro-glass flex w-full min-h-0 flex-col overflow-hidden rounded-2xl border shadow-sm'
    : 'retro-glass-strong hidden md:flex h-full w-[224px] lg:w-[244px] xl:w-[264px] 2xl:w-[292px] shrink-0 min-h-0 flex-col overflow-hidden border-r';

  return (
    <aside aria-label={t('library.sidebar.aria')} className={containerClass}>
      <div className="shrink-0 space-y-2.5 border-b border-line p-3">
        <div className="flex items-center justify-between gap-2">
          <h2 className="font-display text-sm font-semibold tracking-tight text-ink">{t('library.sidebar.title')}</h2>
          <span className="retro-glass-subtle rounded-full border px-2 py-0.5 font-mono text-[10px] font-medium tabular-nums text-muted">
            {games.length} {games.length === 1 ? t('library.sidebar.gameOne') : t('library.sidebar.gameMany')}
          </span>
        </div>

        <div className="relative">
          <Search size={13} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" />
          <input
            aria-label={t('library.sidebar.searchAria')}
            placeholder={t('library.sidebar.searchPlaceholder')}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            className={`${input} h-8 min-h-8 pl-8 pr-7 text-xs sm:h-8 sm:min-h-8 sm:text-xs`}
          />
          {query && (
            <button
              type="button"
              aria-label={t('library.sidebar.clearSearchAria')}
              onClick={() => setQuery('')}
              className="absolute right-1.5 top-1/2 -translate-y-1/2 rounded p-0.5 text-muted hover:bg-hover hover:text-ink"
            >
              <X size={12} />
            </button>
          )}
        </div>

        {consoles.length > 0 && (
          <Listbox
            ariaLabel={t('explore.filter.consoleAria')}
            value={consoleFilter}
            onChange={setConsoleFilter}
            className="w-full"
            options={[
              { value: '', label: t('explore.filter.allConsoles') },
              ...consoles.map((name) => ({ value: name, label: name })),
            ]}
          />
        )}

        <div
          role="group"
          aria-label={t('library.sidebar.organizeAria')}
          className="retro-glass-subtle grid grid-cols-2 gap-1 rounded-xl border p-0.5 text-[11px] font-medium"
        >
          <button
            type="button"
            aria-pressed={mode === 'alpha'}
            onClick={() => setMode('alpha')}
            className={`inline-flex items-center justify-center gap-1.5 rounded-[9px] px-2 py-1 transition-colors ${
              mode === 'alpha' ? 'retro-glass text-ink shadow-xs' : 'text-muted hover:text-ink'
            }`}
          >
            <ArrowDownAZ size={13} aria-hidden="true" />
            {t('library.sidebar.sortAlpha')}
          </button>
          <button
            type="button"
            aria-pressed={mode === 'console'}
            onClick={() => setMode('console')}
            className={`inline-flex items-center justify-center gap-1.5 rounded-[9px] px-2 py-1 transition-colors ${
              mode === 'console' ? 'retro-glass text-ink shadow-xs' : 'text-muted hover:text-ink'
            }`}
          >
            <FolderTree size={13} aria-hidden="true" />
            {t('library.sidebar.sortConsole')}
          </button>
        </div>
      </div>

      <nav
        aria-label={t('library.sidebar.listAria')}
        className="min-h-0 flex-1 space-y-1 overflow-y-auto p-2"
      >
        {isPending ? (
          <p className="px-2 py-6 text-center text-xs text-muted">{t('library.sidebar.loadingGames')}</p>
        ) : games.length === 0 ? (
          <p className="px-3 py-6 text-center text-xs leading-5 text-muted">
            {t('library.sidebar.empty')}
          </p>
        ) : filtered.length === 0 ? (
          <p className="px-3 py-6 text-center text-xs leading-5 text-muted">
            {t('library.sidebar.emptyFiltered')}
          </p>
        ) : mode === 'alpha' ? (
          alphaGames.map((game) => renderGameRow(game, true))
        ) : (
          <div className="space-y-1.5">
            {consoleGroups.map((group) => {
              const isCollapsed = Boolean(collapsedConsoles[group.consoleName]);
              return (
                <div key={group.consoleName} className="space-y-0.5">
                  <button
                    type="button"
                    aria-expanded={!isCollapsed}
                    onClick={() => toggleGroup(group.consoleName)}
                    className="flex w-full items-center gap-1.5 rounded-lg px-2 py-1 text-left text-[11px] font-semibold uppercase tracking-wider text-muted transition-colors hover:bg-hover/60 hover:text-ink"
                  >
                    {isCollapsed ? <ChevronRight size={12} className="shrink-0" /> : <ChevronDown size={12} className="shrink-0" />}
                    <span className="min-w-0 flex-1 truncate">{group.consoleName}</span>
                    <span className="font-mono text-[10px] font-medium tabular-nums text-muted/80">
                      {group.games.length}
                    </span>
                  </button>
                  {!isCollapsed && (
                    <div className="space-y-0.5 pl-1">
                      {group.games.map((game) => renderGameRow(game, false))}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </nav>
    </aside>
  );
}
