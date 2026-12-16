import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from 'react';
import { createPortal } from 'react-dom';
import { ArrowDownToLine, ArrowRight, ArrowUpRight, BookOpen, Compass, Gamepad2, Search } from 'lucide-react';
import { Link } from 'react-router-dom';
import definitiveWallpaperUrl from '../assets/wallpapers/definitive.png';
import { useLibrary } from '../store/useLibrary';
import { manifestToCatalogItem, useInstalledGames } from '../hooks/useInstalledGames';
import { button } from '../components/ui';
import { GameCollection } from '../components/GameCollection';
import { filterConsolesBySources, useConsoles } from '../hooks/useCatalog';
import { useProviders } from '../hooks/useProviders';
import { AppLogo } from '../components/AppLogo';
import { ColorPanel } from '../components/ColorPanel';
import { ConsoleShowcase } from '../components/ConsoleShowcase';
import { PageBackdrop } from '../components/PageBackdrop';
import { SectionHeader } from '../components/SectionHeader';
import { useCatalogT } from '../i18n/catalog';
import type { CatalogItem } from '../types/contracts';
import { version } from '../../package.json';
import { useCoreT } from '../i18n/core';
import { useTitlebarVisible } from '../components/WindowChrome';
import { areAnimationsEnabled } from '../lib/animations';

const shelfLink = 'inline-flex items-center gap-1 text-xs font-medium text-muted transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-accent';
let homeStartupCompleted = false;

function HomeStartup({ content, dataReady, imagesReady, onComplete }: { content: React.RefObject<HTMLDivElement | null>; dataReady: boolean; imagesReady: boolean; onComplete: () => void }) {
  const t = useCoreT();
  const titlebarVisible = useTitlebarVisible();
  const [exiting, setExiting] = useState(false);
  useEffect(() => {
    if (!dataReady || !imagesReady || !content.current) return;
    const root = content.current;
    let cancelled = false;
    let raf = 0;
    let fontsReady = false;
    let wallpaperReady = false;
    let exitTimer: ReturnType<typeof setTimeout> | undefined;
    let finishing = false;
    const wallpaper = new Image();
    const schedule = () => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => { raf = requestAnimationFrame(check); });
    };
    const check = () => {
      if (cancelled) return;
      const images = Array.from(root.querySelectorAll('img'));

      images.forEach((image) => { if (image.loading === 'lazy') image.loading = 'eager'; });
      if (!finishing && fontsReady && wallpaperReady && images.every((image) => image.complete)) {
        finishing = true;

        if (areAnimationsEnabled()) {
          setExiting(true);
          exitTimer = setTimeout(onComplete, 700);
        } else {
          onComplete();
        }
      }
    };
    const observer = new MutationObserver(schedule);
    observer.observe(root, { childList: true, subtree: true, attributes: true, attributeFilter: ['src', 'srcset'] });
    root.addEventListener('load', schedule, true);
    root.addEventListener('error', schedule, true);
    wallpaper.onload = wallpaper.onerror = () => { wallpaperReady = true; schedule(); };
    wallpaper.src = definitiveWallpaperUrl;
    if (wallpaper.complete) wallpaperReady = true;
    void (document.fonts?.ready ?? Promise.resolve()).then(() => { fontsReady = true; schedule(); }, () => { fontsReady = true; schedule(); });
    schedule();
    return () => {
      cancelled = true;
      if (exitTimer) clearTimeout(exitTimer);
      cancelAnimationFrame(raf);
      observer.disconnect();
      root.removeEventListener('load', schedule, true);
      root.removeEventListener('error', schedule, true);
      wallpaper.onload = wallpaper.onerror = null;
    };
  }, [content, dataReady, imagesReady, onComplete]);
  if (typeof document === 'undefined') return null;
  return createPortal(<div data-testid="startup-screen" role="status" aria-label={t('ui.loading')} onAnimationEnd={(event) => { if (exiting && event.target === event.currentTarget) onComplete(); }} className={`fixed inset-x-0 bottom-0 z-[200] flex items-center justify-center bg-[#101113] text-white ${titlebarVisible ? 'top-9' : 'top-0'} ${exiting ? 'retro-startup-exit' : ''}`}>
    <div className={`flex flex-col items-center ${exiting ? 'retro-startup-content-exit' : ''}`}>
    <AppLogo size={512} decorative className="size-36 drop-shadow-[0_8px_28px_rgba(0,0,0,0.4)] sm:size-44" />
    <span className="mt-5 font-display text-2xl font-semibold tracking-tight">Retrorb</span>
    <span className="mt-1 font-mono text-xs text-white/50">v{version}</span>
    <span aria-hidden="true" className="mt-7 size-5 animate-spin rounded-full border-2 border-white/20 border-t-brand-orange" />
    <span className="sr-only">{t('ui.loading')}</span>
    </div>
  </div>, document.body);
}

export function HomePage() {
  const t = useCatalogT();
  const consoleCatalog = useConsoles();
  const { isOperational, isLoading: providersLoading } = useProviders();
  const entries = useLibrary((s) => s.entries);
  const recents = useLibrary((s) => s.recents);
  const enabledSources = useLibrary((s) => s.preferences.enabledSources);
  const knownSources = useLibrary((s) => s.preferences.knownSources);
  const animationsEnabled = useLibrary((s) => s.preferences.animationsEnabled);
  const { data: installedData, isPending: installedPending } = useInstalledGames();
  const contentRef = useRef<HTMLDivElement>(null);
  const [startup, setStartup] = useState(() => !homeStartupCompleted);
  const [showcaseReady, setShowcaseReady] = useState(false);
  const finishStartup = useCallback(() => { homeStartupCompleted = true; setStartup(false); }, []);
  const activeEnabledSourcesCount = enabledSources.filter((source) => isOperational(source)).length;
  const recentItems = useMemo(() => {
    const installedGames = installedData?.games ?? [];
    const seenSourceUrls = new Set<string>();
    const combined: Array<{ item: CatalogItem; sortAt: string }> = [];

    for (const manifest of installedGames) {
      if (manifest.game_url) {
        seenSourceUrls.add(`${manifest.source}\0${manifest.game_url}`);
      }
      combined.push({
        item: manifestToCatalogItem(manifest),
        sortAt: manifest.installed_at || manifest.updated_at || '',
      });
    }

    for (const entry of entries) {
      if (!entry.inLibrary) continue;
      if (entry.url && seenSourceUrls.has(`${entry.source}\0${entry.url}`)) continue;
      combined.push({ item: entry, sortAt: entry.addedAt });
    }

    combined.sort((a, b) => b.sortAt.localeCompare(a.sortAt));
    return combined.map((entry) => entry.item);
  }, [entries, installedData?.games]);
  const libraryCount = installedData?.games.length ?? recentItems.length;
  const consoles = filterConsolesBySources(
    consoleCatalog.data?.consoles,
    knownSources !== undefined ? enabledSources : null,
  );

  return (
    <div ref={contentRef} className="space-y-4 sm:space-y-6">
      {startup && <HomeStartup content={contentRef} dataReady={!consoleCatalog.isPending && !providersLoading && !installedPending} imagesReady={showcaseReady} onComplete={finishStartup} />}
      <PageBackdrop src={definitiveWallpaperUrl} />
      <header className="flex flex-wrap items-end justify-between gap-2.5 sm:gap-4">
        <div className="retro-glass-strong min-w-0 rounded-xl border px-3.5 py-2.5 sm:px-4 sm:py-3">
          <p className="mb-0.5 font-mono text-[9px] font-semibold uppercase tracking-[0.16em] text-accent sm:mb-1 sm:text-[10px]">{t('home.eyebrow')}</p>
          <h1 className="font-display text-lg font-semibold tracking-tight text-ink sm:text-2xl">{t('home.greeting')}</h1>
          <p className="mt-0.5 hidden text-xs text-ink/80 sm:block">{t('home.subtitle')}</p>
        </div>
        <div
          aria-label={t('home.statsAria')}
          className="retro-glass flex flex-wrap items-center gap-1.5 rounded-xl border px-2.5 py-1.5 text-[10px] text-muted shadow-sm sm:gap-2 sm:px-3 sm:py-2 sm:text-[11px]"
        >
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="size-1.5 rounded-full bg-accent sm:size-2" />
            <strong className="font-mono font-semibold tabular-nums text-ink">{consoles.length}</strong> {consoles.length === 1 ? t('home.stats.consoleSingular') : t('home.stats.consolePlural')}
          </span>
          <span aria-hidden="true" className="text-line">·</span>
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="size-1.5 rounded-full bg-brand-orange sm:size-2" />
            <strong className="font-mono font-semibold tabular-nums text-ink">{libraryCount}</strong> <span className="hidden sm:inline">{t('home.stats.inLibrary')}</span><span className="sm:hidden">{t('home.stats.saved')}</span>
          </span>
          <span aria-hidden="true" className="hidden text-line sm:inline">·</span>
          <span className="hidden items-center gap-1.5 sm:inline-flex">
            <span aria-hidden="true" className="size-2 rounded-full bg-brand-petrol" />
            <strong className="font-mono font-semibold tabular-nums text-ink">{activeEnabledSourcesCount}</strong> {activeEnabledSourcesCount === 1 ? t('home.stats.sourceSingular') : t('home.stats.sourcePlural')}
          </span>
        </div>
      </header>

      <ColorPanel className="min-h-0 sm:min-h-[180px]">
        <div className="flex min-h-0 items-center justify-between gap-5 sm:min-h-[144px] lg:gap-8">
          <div className="max-w-xl">
            <div className="mb-2 inline-flex items-center gap-2 rounded-full border border-white/10 bg-white/5 px-2.5 py-0.5 font-mono text-[9px] font-semibold uppercase tracking-[0.14em] text-paper/85 sm:mb-3 sm:px-3 sm:py-1 sm:text-[10px]">
              <span aria-hidden="true" className="flex items-center gap-1">
                <span className="size-1.5 rounded-full bg-brand-orange sm:size-2" />
                <span className="size-1.5 rounded-full bg-brand-coral sm:size-2" />
                <span className="size-1.5 rounded-full bg-brand-gold sm:size-2" />
              </span>
              {t('home.hero.badge')}
            </div>
            <h2 className="max-w-lg font-display text-lg font-semibold leading-tight tracking-tight text-paper sm:text-2xl lg:text-[30px]">
              {t('home.hero.title')}
            </h2>
            <p className="mt-1.5 max-w-md text-xs leading-5 text-paper/75 sm:mt-2.5 sm:text-sm sm:leading-6">
              {t('home.hero.description')}
            </p>
            <div className="mt-3.5 flex flex-wrap gap-2 sm:mt-5">
              <Link
                to="/explore"
                className="inline-flex min-h-9 items-center gap-1.5 rounded-[10px] bg-accent px-3 py-1.5 text-xs font-semibold text-on-accent shadow-md transition-all duration-150 hover:brightness-110 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2"
              >
                <Compass size={14} />{t('home.hero.exploreGames')}<ArrowRight size={14} />
              </Link>
              <Link
                to="/consoles"
                className="retro-glass-interactive inline-flex min-h-9 items-center gap-1.5 rounded-[10px] border px-3 py-1.5 text-xs font-semibold text-paper transition-all duration-150 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-paper sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2"
              >
                <Gamepad2 size={14} />{t('home.hero.exploreConsoles')}
              </Link>
              <Link
                to="/library"
                className="retro-glass-interactive hidden min-h-10 items-center gap-2 rounded-[10px] border px-4 py-2 text-xs font-semibold text-paper transition-all duration-150 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-paper sm:inline-flex"
              >
                <BookOpen size={14} />{t('home.hero.myLibrary')}
              </Link>
            </div>
          </div>

          <div
            aria-hidden="true"
            className="hidden shrink-0 items-center justify-center sm:flex lg:mr-4"
          >
            <div className="retro-float relative">
              <AppLogo
                variant="retrorb"
                size={512}
                decorative
                className="size-36 drop-shadow-[0_6px_12px_rgba(0,0,0,0.22)] md:size-44 lg:size-52 xl:size-56"
              />
            </div>
          </div>
        </div>
      </ColorPanel>

      <ConsoleShowcase
        consoles={consoles}
        isPending={consoleCatalog.isPending}
        animationsEnabled={animationsEnabled}
        onInitialImagesReady={startup ? setShowcaseReady : undefined}
      />

      {recents.length > 0 && (
        <section>
          <SectionHeader title={t('home.recents.title')} />
          <div className="flex flex-wrap gap-1.5 sm:gap-2">
            {recents.map((query) => (
              <Link key={query} to={`/explore?q=${encodeURIComponent(query)}`} className={`${button} min-h-8 px-2.5 py-1 text-xs`}>
                <Search size={12} className="text-muted" />
                {query}
                <ArrowUpRight size={12} className="text-muted" />
              </Link>
            ))}
          </div>
        </section>
      )}

      <section aria-label={t('home.quickAccess.aria')} className="grid grid-cols-2 gap-2 sm:gap-3">
        <Link
          to="/library"
          aria-label={t('home.quickAccess.openLibraryAria')}
          style={{ '--stagger': 2 } as CSSProperties}
          className="retro-rise retro-sheen retro-glass-interactive group flex flex-col items-center justify-center gap-1.5 overflow-hidden rounded-xl border p-2.5 text-center shadow-md transition-all duration-200 ease-out hover:border-accent/60 hover:shadow-lg active:scale-[0.98] hover:-translate-y-1 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:flex-row sm:gap-3.5 sm:p-3.5 sm:text-left"
        >
          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-accent text-on-accent shadow-sm transition-transform duration-200 group-hover:scale-105 sm:size-10">
            <BookOpen size={17} />
          </span>
          <span className="min-w-0 flex-1">
            <span className="flex items-center justify-center gap-1.5 text-xs font-medium sm:justify-start sm:text-sm">
              {t('home.quickAccess.libraryTitle')}
              <span className="rounded-md border border-accent/35 bg-accent/15 px-1.5 py-0.5 text-[10px] font-semibold tabular-nums text-ink">
                {libraryCount}
              </span>
            </span>
            <span className="mt-0.5 hidden text-xs text-muted sm:block">{t('home.quickAccess.libraryDescription')}</span>
          </span>
          <ArrowRight size={15} className="hidden text-muted transition-all duration-150 group-hover:translate-x-1 group-hover:text-accent sm:block" />
        </Link>

        <Link
          to="/downloads"
          aria-label={t('home.quickAccess.openDownloadsAria')}
          style={{ '--stagger': 3 } as CSSProperties}
          className="retro-rise retro-sheen retro-glass-interactive group flex flex-col items-center justify-center gap-1.5 overflow-hidden rounded-xl border p-2.5 text-center shadow-md transition-all duration-200 ease-out hover:border-brand-orange/60 hover:shadow-lg active:scale-[0.98] hover:-translate-y-1 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:flex-row sm:gap-3.5 sm:p-3.5 sm:text-left"
        >
          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-brand-orange text-brand-ink shadow-sm transition-transform duration-200 group-hover:scale-105 sm:size-10">
            <ArrowDownToLine size={17} />
          </span>
          <span className="min-w-0 flex-1">
            <span className="block text-xs font-medium sm:text-sm">{t('home.quickAccess.downloadsTitle')}</span>
            <span className="mt-0.5 hidden text-xs text-muted sm:block">{t('home.quickAccess.downloadsDescription')}</span>
          </span>
          <ArrowRight size={15} className="hidden text-muted transition-all duration-150 group-hover:translate-x-1 group-hover:text-brand-orange sm:block" />
        </Link>
      </section>

      {recentItems.length > 0 && (
        <section>
          <SectionHeader
            title={t('home.recentItems.title')}
            action={<Link to="/library" className={shelfLink}>{t('home.recentItems.viewLibrary')}<ArrowRight size={14} /></Link>}
          />
          <GameCollection items={recentItems.slice(0, 6)} />
        </section>
      )}

      <p className="retro-glass-strong w-fit rounded-xl border px-3 py-2 text-[10px] text-muted">
        {t('home.footer')}
      </p>
    </div>
  );
}
