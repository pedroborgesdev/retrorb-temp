import { Suspense, useContext, useEffect, useLayoutEffect, useRef, useState, type ComponentType, type RefObject } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link, NavLink, UNSAFE_LocationContext, useLocation, useNavigate, useOutlet, useSearchParams } from 'react-router-dom';
import { ArrowDownToLine, ArrowLeft, ArrowRight, ArrowUpRight, BookOpen, Check, Compass, Download, Gamepad2, Home, Layers3, PanelLeftClose, PanelLeftOpen, Maximize2, Minus, RefreshCw, ScrollText, Search, Settings2, X } from 'lucide-react';
import { desktopApi, type AppUpdateState } from '../api/desktop';
import { catalogApi, isRomCode } from '../api/catalog';
import { libraryApi } from '../api/library';
import { useLibrary } from '../store/useLibrary';
import { iconButton } from './ui';
import { AppLogo } from './AppLogo';
import { LogViewerModal } from './LogViewerModal';
import { themeVariables } from '../lib/colors';
import { syncAnimationsAttribute } from '../lib/animations';
import { getUnreadErrorCount, logInfo, markLogsViewed, sanitizeRouteSearch, subscribeUnreadErrors } from '../lib/logger';
import { syncDocumentLang } from '../i18n';
import { tCore, useCoreT } from '../i18n/core';
import { cancelSmoothScroll, smoothScrollToTop } from '../lib/scroll';
import { applyWebViewportScale } from '../lib/viewportScale';
import { ConsoleNavigation } from './ConsoleNavigation';
import { useDownloads } from '../store/useDownloads';
import { INSTALLED_GAMES_QUERY_KEY, manifestToGame, useInstalledGames } from '../hooks/useInstalledGames';
import { useProviders } from '../hooks/useProviders';
import { LibrarySidebar } from './LibrarySidebar';
import { PageBackdropHost } from './PageBackdrop';
import { RetroArchIcon } from './RetroArchIcon';
import { RetroArchSidebar } from './RetroArchSidebar';
import { ResourceSetup } from '../features/resources/ResourceSetup';
import { WindowChromeProvider, useTitlebarVisible } from './WindowChrome';
import {
  canAnimateLibrarySidebar,
  LIBRARY_SIDEBAR_ENTER_MS,
  LIBRARY_SIDEBAR_EXIT_MS,
  PAGE_EXIT_MS,
  resolveShellTransition,
  routeKeyFromLocation,
  secondarySidebarKind,
} from '../lib/routeTransition';

function TitleBar({ version }: { version?: string | null }) {
  const t = useCoreT();
  const titlebarVisible = useTitlebarVisible();
  if (!titlebarVisible) return null;
  return <div className="retro-glass-strong relative flex h-9 shrink-0 select-none items-center justify-between border-b text-muted">
    <div className={`flex h-full flex-1 items-center px-5 ${desktopApi.available ? '[-webkit-app-region:drag]' : ''}`}><AppLogo variant="retrorb" className="size-5" decorative /></div>
    <div className="pointer-events-none absolute inset-0 flex items-center justify-center gap-1.5">
      <span className="font-display text-[11px] font-semibold tracking-wide text-muted/90">Retrorb</span>
      {version ? <span className="font-mono text-[10px] text-muted/60">v{version}</span> : null}
    </div>
    {desktopApi.available ? <div className="flex h-full [-webkit-app-region:no-drag]">
      <button onClick={() => desktopApi.windowAction('minimize')} aria-label={t('titlebar.minimize')} className="px-4 transition-colors hover:bg-hover"><Minus size={13} /></button>
      <button onClick={() => desktopApi.windowAction('maximize')} aria-label={t('titlebar.maximize')} className="px-4 transition-colors hover:bg-hover"><Maximize2 size={11} /></button>
      <button onClick={() => desktopApi.windowAction('close')} aria-label={t('titlebar.close')} className="px-4 transition-colors hover:bg-brand-coral hover:text-brand-ink"><X size={14} /></button>
    </div> : <span className="px-5 font-mono text-[10px]">{t('titlebar.webEdition')}</span>}
  </div>;
}

const DISCORD_INVITE_URL = 'https://discord.gg/drfVX2UrDQ';

function DiscordIcon({ className = '' }: { className?: string }) {
  return (
    <svg viewBox="0 0 127.14 96.36" fill="currentColor" aria-hidden="true" className={className}>
      <path d="M107.7,8.07A105.15,105.15,0,0,0,81.47,0a72.06,72.06,0,0,0-3.36,6.83A97.68,97.68,0,0,0,49,6.83,72.37,72.37,0,0,0,45.64,0,105.89,105.89,0,0,0,19.39,8.09C2.79,32.65-1.71,56.6.54,80.21h0A105.73,105.73,0,0,0,32.71,96.36,77.7,77.7,0,0,0,39.6,85.25a68.42,68.42,0,0,1-10.85-5.18c.91-.66,1.8-1.34,2.66-2a75.57,75.57,0,0,0,64.32,0c.87.71,1.76,1.39,2.66,2a68.68,68.68,0,0,1-10.87,5.19,77,77,0,0,0,6.89,11.1A105.25,105.25,0,0,0,126.6,80.22h0C129.24,52.84,122.09,29.11,107.7,8.07ZM42.45,65.69C36.18,65.69,31,60,31,53s5-12.74,11.43-12.74S54,46,53.89,53,48.84,65.69,42.45,65.69Zm42.24,0C78.41,65.69,73.25,60,73.25,53s5-12.74,11.44-12.74S96.23,46,96.12,53,91.08,65.69,84.69,65.69Z" />
    </svg>
  );
}

function Sidebar({ libraryCount }: { libraryCount: number }) {
  const t = useCoreT();
  const [expanded, setExpanded] = useState(true);
  const { providers } = useProviders();
  const activeDownloads = useDownloads((s) => s.tasks.filter((t) => t.status === 'queued' || t.status === 'downloading' || t.status === 'scanning').length);
  const discoverLinks = [
    { to: '/', label: t('nav.home'), icon: Home, count: 0 },
    { to: '/explore', label: t('nav.explore'), icon: Compass, count: 0 },
    { to: '/consoles', label: t('nav.consoles'), icon: Gamepad2, count: 0 },
    { to: '/sources', label: t('nav.sources'), icon: Layers3, count: providers.length },
  ];
  const collectionLinks = [
    { to: '/library', label: t('nav.library'), icon: BookOpen, count: libraryCount },
    { to: '/downloads', label: t('nav.downloads'), icon: ArrowDownToLine, count: activeDownloads, pulse: true },
    { to: '/retroarch', label: t('nav.retroarch'), icon: RetroArchIcon, count: 0 },
  ];
  const labelClass = expanded ? 'hidden min-[1280px]:block' : 'hidden';
  const itemLayoutClass = expanded
    ? 'mx-auto w-10 justify-center gap-0 px-0 min-[1280px]:mx-0 min-[1280px]:w-full min-[1280px]:justify-start min-[1280px]:gap-3 min-[1280px]:px-3'
    : 'mx-auto w-10 justify-center gap-0 px-0';
  const renderLink = ({ to, label, icon: Icon, count, pulse }: { to: string; label: string; icon: ComponentType<{ size?: number; className?: string; 'aria-hidden'?: boolean | 'true' | 'false' }>; count: number; pulse?: boolean }) => (
    <NavLink
      key={to}
      to={to}
      end={to === '/'}
      aria-label={label}
      className={({ isActive }) => `group relative flex h-10 items-center overflow-hidden rounded-xl border text-[13px] font-medium transition-all duration-150 active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-accent ${itemLayoutClass} ${isActive ? 'border-accent/25 bg-accent/12 text-accent shadow-xs' : 'border-transparent text-muted hover:bg-hover hover:text-ink'}`}
    >
      {({ isActive }) => (
        <>
          {isActive && <span aria-hidden="true" className="absolute bottom-2 left-0 top-2 w-[3px] rounded-r-full bg-accent" />}
          <Icon size={18} className="shrink-0 transition-transform duration-150 group-hover:scale-110" />
          <span className={`min-w-0 flex-1 truncate ${labelClass}`}>{label}</span>
          {count > 0 && (
            <span className={`rounded-md border px-1.5 py-0.5 text-[10px] font-semibold tabular-nums text-ink ${pulse ? 'border-accent/40 bg-accent/20 text-accent' : 'border-accent/30 bg-accent/15'} ${labelClass}`}>
              {count}
            </span>
          )}
          {pulse && count > 0 && (
            <span aria-hidden="true" className={`pointer-events-none absolute right-1.5 top-1.5 size-1.5 rounded-full bg-accent animate-pulse ${expanded ? 'min-[1280px]:hidden' : ''}`} />
          )}
        </>
      )}
    </NavLink>
  );

  return <aside aria-label={t('nav.mainMenu')} className={`retro-glass-strong retro-no-scrollbar hidden md:flex w-[68px] shrink-0 flex-col overflow-x-hidden overflow-y-auto border-r transition-[width] duration-300 ease-out ${expanded ? 'min-[1280px]:w-[212px]' : ''}`}>
    <Link to="/" aria-label={t('nav.homeAria')} className="group flex h-16 shrink-0 items-center justify-center px-3 transition-transform duration-150 active:scale-[0.97] focus-visible:outline-2 focus-visible:-outline-offset-4 focus-visible:outline-accent">
      <AppLogo variant="retrorb" className={`size-9 transition-transform duration-200 group-hover:rotate-[-4deg] group-hover:scale-105 ${expanded ? 'min-[1280px]:hidden' : ''}`} decorative />
      {expanded && <AppLogo variant="retrorb-extended" className="hidden h-12 w-full transition-transform duration-200 group-hover:scale-[1.03] min-[1280px]:block" decorative />}
    </Link>
    <nav data-main-nav aria-label={t('nav.primaryNav')} className="flex-1 space-y-4 px-2.5 pt-1">
      <div className="space-y-1">
        <p className={`px-3 pb-0.5 font-mono text-[10px] font-semibold uppercase tracking-[0.14em] text-muted/70 ${labelClass}`}>{t('nav.section.discover')}</p>
        {discoverLinks.map(renderLink)}
      </div>
      <div className="space-y-1">
        <p className={`px-3 pb-0.5 font-mono text-[10px] font-semibold uppercase tracking-[0.14em] text-muted/70 ${labelClass}`}>{t('nav.section.collection')}</p>
        {collectionLinks.map(renderLink)}
      </div>
    </nav>
    <div className="mt-auto px-2.5 pb-3 pt-2">
      <a
        href={DISCORD_INVITE_URL}
        target="_blank"
        rel="noopener noreferrer"
        aria-label={t('nav.discordAria')}
        onClick={(event) => {
          event.preventDefault();
          void desktopApi.openExternal(DISCORD_INVITE_URL);
        }}
        className={`retro-glass-interactive group flex items-center overflow-hidden rounded-xl border shadow-sm transition-all duration-150 active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-accent ${expanded ? 'mx-auto size-10 justify-center p-0 min-[1280px]:mx-0 min-[1280px]:h-auto min-[1280px]:w-full min-[1280px]:justify-start min-[1280px]:gap-2.5 min-[1280px]:px-2.5 min-[1280px]:py-2.5' : 'mx-auto size-10 justify-center p-0'}`}
      >
        <span aria-hidden="true" className={`flex shrink-0 items-center justify-center text-muted transition-colors group-hover:text-ink ${expanded ? 'size-full min-[1280px]:size-8 min-[1280px]:rounded-lg min-[1280px]:border min-[1280px]:border-line/70 min-[1280px]:bg-inset/80 min-[1280px]:text-ink' : 'size-full'}`}>
          <DiscordIcon className={expanded ? 'size-5 min-[1280px]:size-4' : 'size-5'} />
        </span>
        <span className={`min-w-0 flex-1 ${labelClass}`}>
          <span className="block truncate text-xs font-semibold leading-tight text-ink">
            {t('nav.discordTitle')}
          </span>
          <span className="mt-0.5 block truncate text-[10px] leading-tight text-muted">
            {t('nav.discordDescription')}
          </span>
        </span>
        <ArrowUpRight aria-hidden="true" size={14} className={`shrink-0 text-muted transition-transform duration-150 group-hover:translate-x-0.5 group-hover:-translate-y-0.5 group-hover:text-ink ${labelClass}`} />
      </a>
    </div>
    <div className="shrink-0 space-y-1 border-t border-line/60 px-2.5 py-3">
      <button data-console-menu aria-label={expanded ? t('nav.collapseNav') : t('nav.expandNav')} aria-expanded={expanded} onClick={() => setExpanded(!expanded)} className={`group hidden h-10 items-center rounded-xl border border-transparent text-xs text-muted transition-all duration-150 hover:bg-hover hover:text-ink active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-accent min-[1280px]:flex ${itemLayoutClass}`}>{expanded ? <PanelLeftClose size={18} className="shrink-0 transition-transform duration-150 group-hover:scale-110" /> : <PanelLeftOpen size={18} className="shrink-0 transition-transform duration-150 group-hover:scale-110" />}<span className={labelClass}>{t('nav.collapseMenu')}</span></button>
      <NavLink to="/settings" aria-label={t('nav.settings')} className={({ isActive }) => `group relative flex h-10 items-center overflow-hidden rounded-xl border text-[13px] font-medium transition-all duration-150 active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-accent ${itemLayoutClass} ${isActive ? 'border-accent/25 bg-accent/12 text-accent shadow-xs' : 'border-transparent text-muted hover:bg-hover hover:text-ink'}`}>
        {({ isActive }) => (
          <>
            {isActive && <span aria-hidden="true" className="absolute bottom-2 left-0 top-2 w-[3px] rounded-r-full bg-accent" />}
            <Settings2 size={18} className="shrink-0 transition-transform duration-150 group-hover:rotate-45 group-hover:scale-110" />
            <span className={labelClass}>{t('nav.settings')}</span>
          </>
        )}
      </NavLink>
    </div>
  </aside>;
}

function MobileBottomNav({ libraryCount }: { libraryCount: number }) {
  const t = useCoreT();
  const activeDownloads = useDownloads((s) => s.tasks.filter((t) => t.status === 'queued' || t.status === 'downloading' || t.status === 'scanning').length);
  const items = [
    { to: '/', label: t('nav.home'), icon: Home },
    { to: '/explore', label: t('nav.explore'), icon: Compass },
    { to: '/consoles', label: t('nav.consoles'), icon: Gamepad2 },
    { to: '/library', label: t('nav.library'), icon: BookOpen, badge: libraryCount },
    { to: '/downloads', label: t('nav.downloads'), icon: ArrowDownToLine, activeDot: activeDownloads > 0 },
  ];
  return (
    <div className="retro-glass-strong relative z-30 h-[54px] shrink-0 border-t pb-[env(safe-area-inset-bottom)] md:hidden">
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 h-[1.5px] bg-brand-orange opacity-55"
      />
      <nav aria-label={t('nav.mobileNav')} className="grid h-full grid-cols-5 items-center px-1">
        {items.map(({ to, label, icon: Icon, badge, activeDot }) => (
          <NavLink
            key={to}
            to={to}
            end={to === '/'}
            aria-label={label}
            className={({ isActive }) => `relative flex h-full flex-col items-center justify-center gap-1 rounded-lg px-1 transition-colors duration-150 active:scale-95 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent ${isActive ? 'text-accent' : 'text-muted hover:text-ink'}`}
          >
            {({ isActive }) => (
              <>
                {isActive && <span aria-hidden="true" className="absolute top-0 h-[2px] w-6 rounded-full bg-accent" />}
                <span className="relative">
                  <Icon size={17} strokeWidth={isActive ? 2.25 : 1.85} />
                  {badge != null && badge > 0 && (
                    <span aria-hidden="true" className="absolute -right-2.5 -top-1.5 flex h-3.5 min-w-3.5 items-center justify-center rounded-full bg-accent px-1 text-[9px] font-bold tabular-nums text-on-accent">
                      {badge > 99 ? '99+' : badge}
                    </span>
                  )}
                  {activeDot && (
                    <span aria-hidden="true" className="absolute -right-1 -top-1 size-2 rounded-full bg-accent animate-pulse" />
                  )}
                </span>
                <span className="truncate text-[10px] font-medium leading-none">{label}</span>
              </>
            )}
          </NavLink>
        ))}
      </nav>
    </div>
  );
}

function Header({ onOpenLogs, unreadErrors }: { onOpenLogs: () => void; unreadErrors: number }) {
  const t = useCoreT();
  const navigate = useNavigate();
  const location = useLocation();
  const [params] = useSearchParams();
  const urlQuery = params.get('q') || '';
  const [value, setValue] = useState(urlQuery);
  const field = useRef<HTMLInputElement>(null);
  const codeAbort = useRef<AbortController | undefined>(undefined);
  const selected = params.get('source');
  const addRecent = useLibrary((s) => s.addRecent);
  const notify = useLibrary((s) => s.setNotice);
  const activeDownloads = useDownloads((s) => s.tasks.filter((t) => t.status === 'queued' || t.status === 'downloading' || t.status === 'scanning').length);
  useEffect(() => { setValue(urlQuery); }, [urlQuery, location.pathname, location.search]);
  useEffect(() => () => { codeAbort.current?.abort(); }, []);
  useEffect(() => {
    const handler = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') { event.preventDefault(); field.current?.focus(); field.current?.select(); }
      if (event.altKey && event.key === 'ArrowLeft') { event.preventDefault(); navigate(-1); }
      if (event.altKey && event.key === 'ArrowRight') { event.preventDefault(); navigate(1); }
    };
    window.addEventListener('keydown', handler); return () => window.removeEventListener('keydown', handler);
  }, [navigate]);
  async function submit(query: string, replace: boolean) {
    const q = query.trim();
    if (isRomCode(q)) {
      codeAbort.current?.abort();
      const controller = new AbortController();
      codeAbort.current = controller;
      try {
        const ref = await catalogApi.resolveRomCode(q, controller.signal);
        if (controller.signal.aborted) return;
        navigate(`/game?source=${ref.source}&url=${encodeURIComponent(ref.game_url)}&file=${ref.file_index}`);
      } catch (error) {
        if (error instanceof Error && error.name === 'AbortError') return;
        notify(error instanceof Error ? error.message : tCore('header.invalidRomCode'));
      }
      return;
    }
    if (q) addRecent(q);
    navigate(`/explore?${new URLSearchParams({ ...(q ? { q } : {}), ...(selected ? { source: selected } : {}), ...(params.get('console') ? { console: params.get('console')! } : {}) })}`, { replace });
  }
  return <header className="retro-glass-strong relative z-10 flex h-12 shrink-0 items-center gap-1.5 border-b px-2.5 md:h-14 md:gap-3 md:px-5 lg:px-7">
    <div className="flex shrink-0 items-center gap-1"><button aria-label={t('header.back')} className={`${iconButton} size-8 sm:size-8 md:size-9`} onClick={() => navigate(-1)}><ArrowLeft size={16} /></button><span className="hidden items-center md:inline-flex"><button aria-label={t('header.forward')} className={`${iconButton} md:size-9`} onClick={() => navigate(1)}><ArrowRight size={16} /></button></span></div>
    <form role="search" className="relative mx-auto min-w-0 flex-1 md:max-w-[520px]" onSubmit={(event) => { event.preventDefault(); void submit(value, location.pathname === '/explore'); }}>
      <Search size={15} className="pointer-events-none absolute left-2.5 top-1/2 z-10 -translate-y-1/2 text-brand-orange md:left-3" />
      <input ref={field} aria-label={t('header.searchAria')} maxLength={200} value={value} onChange={(event) => setValue(event.target.value)} placeholder={t('header.searchPlaceholder')} className={`retro-glass-subtle h-8 w-full rounded-xl border pl-8 text-xs text-ink shadow-inner transition-colors duration-150 placeholder:text-muted focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent md:h-9 md:pl-9 md:text-[13px] ${value ? 'pr-16 md:pr-20' : 'pr-7 md:pr-14'}`} />
      {value ? (
        <div className="absolute right-1.5 top-1/2 flex -translate-y-1/2 items-center gap-0.5">
          <button type="button" aria-label={t('header.clearSearch')} onClick={() => { setValue(''); void submit('', true); }} className="rounded-md p-1 text-muted transition-colors hover:bg-hover hover:text-ink"><X size={13} /></button>
          <button type="submit" aria-label={t('header.submitSearch')} className="inline-flex items-center justify-center rounded-lg bg-accent px-2 py-1 text-[11px] font-semibold text-on-accent shadow-xs transition-all duration-150 hover:brightness-110 active:scale-95">
            <Search size={12} aria-hidden="true" />
          </button>
        </div>
      ) : (
        <kbd className="retro-glass-subtle pointer-events-none absolute right-2.5 top-1/2 hidden -translate-y-1/2 rounded border px-1.5 py-0.5 font-mono text-[9px] text-muted md:block">Ctrl K</kbd>
      )}
    </form>
    <div className="flex shrink-0 items-center gap-0.5 md:hidden">
      <NavLink to="/retroarch" aria-label={t('nav.retroarch')} className={({ isActive }) => `${iconButton} size-8 sm:size-8 ${isActive ? 'bg-accent/15 text-accent' : ''}`}>
        <RetroArchIcon size={16} />
      </NavLink>
      <NavLink to="/sources" aria-label={t('nav.sources')} className={({ isActive }) => `${iconButton} size-8 sm:size-8 ${isActive ? 'bg-accent/15 text-accent' : ''}`}>
        <Layers3 size={16} />
      </NavLink>
      <button
        type="button"
        onClick={onOpenLogs}
        aria-label={t('nav.logs')}
        data-log-label="Open logs viewer"
        className={`${iconButton} relative size-8 sm:size-8`}
      >
        <ScrollText size={16} />
        {unreadErrors > 0 && <span aria-hidden="true" className="absolute right-1.5 top-1.5 size-2 rounded-full bg-danger" />}
      </button>
      <NavLink to="/settings" aria-label={t('nav.settings')} className={({ isActive }) => `${iconButton} size-8 sm:size-8 ${isActive ? 'bg-accent/15 text-accent' : ''}`}>
        <Settings2 size={16} />
      </NavLink>
    </div>
    <div className="ml-auto hidden items-center gap-1.5 md:flex">
      <Link to="/downloads" aria-label={t('nav.downloads')} className={`${iconButton} relative md:size-9`}>
        <ArrowDownToLine size={17} />
        {activeDownloads > 0 && <span aria-hidden="true" className="absolute right-1.5 top-1.5 size-2 rounded-full bg-accent animate-pulse" />}
      </Link>
      <button
        type="button"
        onClick={onOpenLogs}
        aria-label={t('nav.logs')}
        data-log-label="Open logs viewer"
        className={`${iconButton} relative md:size-9`}
      >
        <ScrollText size={17} />
        {unreadErrors > 0 && <span aria-hidden="true" className="absolute right-1.5 top-1.5 size-2 rounded-full bg-danger" />}
      </button>
      <div className="mx-1 h-4 w-px bg-line" />
      <Link to="/settings" aria-label={t('nav.settings')} className={`${iconButton} md:size-9`}><Settings2 size={17} /></Link>
    </div>
  </header>;
}

function AnimatedShellContent({
  mainRef,
  animationsEnabled,
  updateBanner,
}: {
  mainRef: RefObject<HTMLElement | null>;
  animationsEnabled: boolean;
  updateBanner: {
    state: AppUpdateState;
    onDownload: () => void;
    onInstall: () => void;
    onDismiss: () => void;
  } | null;
}) {
  const location = useLocation();
  const liveLocationContext = useContext(UNSAFE_LocationContext);
  const currentOutlet = useOutlet();
  const routeKey = routeKeyFromLocation(location.pathname, location.search);

  const [displayedKey, setDisplayedKey] = useState(routeKey);
  const [sidebarDismissedForKey, setSidebarDismissedForKey] = useState<string | null>(null);
  const [sidebarEntered, setSidebarEntered] = useState(
    () =>
      secondarySidebarKind(routeKey.split('?')[0]) === null ||
      typeof window === 'undefined' ||
      !canAnimateLibrarySidebar(animationsEnabled),
  );
  const settledRef = useRef({ outlet: currentOutlet, locationContext: liveLocationContext });
  const latestRouteKeyRef = useRef(routeKey);
  latestRouteKeyRef.current = routeKey;
  const prevExploreSearchRef = useRef(location.search);
  const contentRef = useRef<HTMLDivElement>(null);
  const [hasMainScrollbar, setHasMainScrollbar] = useState(false);
  const effectiveDisplayedKey = animationsEnabled ? displayedKey : routeKey;
  const isSettingsRoute = effectiveDisplayedKey.split('?')[0] === '/settings';

  const transition = resolveShellTransition({
    displayedKey: effectiveDisplayedKey,
    routeKey,
    sidebarDismissedForKey,
    sidebarEntered,
    canAnimateSidebar: canAnimateLibrarySidebar(animationsEnabled),
  });

  if (!transition.routeChanged) {
    settledRef.current = { outlet: currentOutlet, locationContext: liveLocationContext };
  }

  useEffect(() => {
    if (animationsEnabled) return;
    setDisplayedKey(routeKey);
    setSidebarEntered(true);
    setSidebarDismissedForKey(null);
  }, [animationsEnabled, routeKey]);

  useEffect(() => {
    if (!animationsEnabled || transition.phase !== 'sidebar-entering') return;
    const timer = setTimeout(() => {
      setSidebarEntered(true);
      const latestKey = latestRouteKeyRef.current;
      const latestKind = secondarySidebarKind(latestKey.split('?')[0]);
      if (latestKind !== null && latestKind === secondarySidebarKind(displayedKey.split('?')[0])) {
        setDisplayedKey(latestKey);
      }
    }, LIBRARY_SIDEBAR_ENTER_MS);
    return () => clearTimeout(timer);
  }, [animationsEnabled, transition.phase, displayedKey]);

  useEffect(() => {
    if (!animationsEnabled || transition.phase !== 'sidebar-exiting') return;
    const timer = setTimeout(() => setSidebarDismissedForKey(displayedKey), LIBRARY_SIDEBAR_EXIT_MS);
    return () => clearTimeout(timer);
  }, [animationsEnabled, transition.phase, displayedKey]);

  useEffect(() => {
    if (!animationsEnabled || transition.phase !== 'page-exiting') return;
    const delay = transition.showOutlet ? PAGE_EXIT_MS : 0;
    const timer = setTimeout(() => {
      const prevKind = secondarySidebarKind(displayedKey.split('?')[0]);
      const nextKind = secondarySidebarKind(routeKey.split('?')[0]);
      const enteringNewSidebar = nextKind !== null && nextKind !== prevKind;
      setDisplayedKey(routeKey);
      setSidebarDismissedForKey(null);
      if (enteringNewSidebar && canAnimateLibrarySidebar(animationsEnabled)) {
        setSidebarEntered(false);
      } else if (nextKind === null) {
        setSidebarEntered(true);
      }
    }, delay);
    return () => clearTimeout(timer);
  }, [animationsEnabled, transition.phase, transition.showOutlet, displayedKey, routeKey]);

  useEffect(() => {
    if (transition.phase === 'idle' && sidebarDismissedForKey !== null) {
      setSidebarDismissedForKey(null);
    }
  }, [transition.phase, sidebarDismissedForKey]);

  useLayoutEffect(() => {
    cancelSmoothScroll(mainRef.current);
    mainRef.current?.scrollTo(0, 0);
  }, [effectiveDisplayedKey, mainRef]);

  useEffect(() => {
    if (!transition.routeChanged && location.pathname === '/explore' && prevExploreSearchRef.current !== location.search) {
      prevExploreSearchRef.current = location.search;
      smoothScrollToTop(mainRef.current);
    } else if (!transition.routeChanged) {
      prevExploreSearchRef.current = location.search;
    }
  }, [transition.routeChanged, location.pathname, location.search, mainRef]);

  useEffect(() => {
    const main = mainRef.current;
    if (!main) return;
    const sync = () => {
      setHasMainScrollbar(main.scrollHeight > main.clientHeight + 1);
    };
    sync();
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(sync);
      observer.observe(main);
      if (contentRef.current) observer.observe(contentRef.current);
    }
    window.addEventListener('resize', sync);
    return () => {
      observer?.disconnect();
      window.removeEventListener('resize', sync);
    };
  }, [mainRef, effectiveDisplayedKey, Boolean(updateBanner)]);

  const renderedOutlet = transition.routeChanged ? settledRef.current.outlet : currentOutlet;
  const activeLocationContext = transition.routeChanged ? settledRef.current.locationContext : liveLocationContext;
  const sidebarLocationContext = transition.freezeSidebarLocation ? settledRef.current.locationContext : liveLocationContext;
  const displayedSidebarKind = secondarySidebarKind(effectiveDisplayedKey.split('?')[0]);
  const sidebarAnimClass = animationsEnabled
    ? transition.sidebarExiting
      ? 'retro-library-sidebar-exit'
      : 'retro-library-sidebar-enter'
    : '';
  const outletAnimClass = animationsEnabled
    ? transition.outletExiting
      ? 'retro-page-exit'
      : 'retro-page-enter'
    : '';

  return (
    <div className="relative z-10 flex min-h-0 flex-1">
      {transition.showSidebar && (
        <div
          key={displayedSidebarKind ?? 'none'}
          aria-hidden={transition.sidebarExiting || undefined}
          inert={transition.sidebarExiting || undefined}
          className={`retro-library-sidebar-slot hidden md:flex shrink-0 min-h-0 justify-end overflow-hidden ${sidebarAnimClass}`}
        >
          <UNSAFE_LocationContext.Provider value={sidebarLocationContext}>
            {displayedSidebarKind === 'retroarch' ? (
              <RetroArchSidebar />
            ) : (
              <LibrarySidebar />
            )}
          </UNSAFE_LocationContext.Provider>
        </div>
      )}
      <div className="relative isolate flex min-h-0 min-w-0 flex-1 overflow-hidden">
        {hasMainScrollbar && (
          <div
            aria-hidden="true"
            className="retro-glass pointer-events-none absolute bottom-0 right-0 top-0 z-[5] w-[10px] border-l"
          />
        )}
        <main
          id="main-content"
          tabIndex={-1}
          ref={mainRef}
          className="retro-main-scroll relative z-10 min-h-0 min-w-0 flex-1 overflow-y-auto px-3 py-3 focus:outline-none sm:p-5 lg:p-6 min-[1600px]:p-8"
        >
          <div
            ref={contentRef}
            className={
              isSettingsRoute
                ? 'mx-auto flex h-full min-h-0 w-full max-w-none flex-col'
                : 'mx-auto max-w-[1440px]'
            }
          >
            {updateBanner && (
              <div
                role="region"
                aria-label={tCore('settings.cat.updates')}
                className="retro-glass mb-4 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-accent/35 px-3.5 py-2 text-xs text-ink shadow-md"
              >
                <div className="flex min-w-0 items-center gap-2">
                  <RefreshCw size={14} className="shrink-0 text-accent" aria-hidden="true" />
                  <span className="truncate font-medium">
                    {updateBanner.state.status === 'downloaded'
                      ? tCore('updater.bannerDownloaded', { version: updateBanner.state.availableVersion ?? '' })
                      : tCore('updater.bannerAvailable', { version: updateBanner.state.availableVersion ?? '' })}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  {updateBanner.state.status === 'downloaded' && updateBanner.state.canInstall ? (
                    <button
                      type="button"
                      onClick={updateBanner.onInstall}
                      className="inline-flex items-center gap-1 rounded-lg bg-accent px-2.5 py-1 text-[11px] font-semibold text-on-accent transition-all hover:brightness-110"
                    >
                      <RefreshCw size={12} aria-hidden="true" />
                      <span>{tCore('updater.bannerRestart')}</span>
                    </button>
                  ) : updateBanner.state.canInstall ? (
                    <button
                      type="button"
                      onClick={updateBanner.onDownload}
                      className="inline-flex items-center gap-1 rounded-lg bg-accent px-2.5 py-1 text-[11px] font-semibold text-on-accent transition-all hover:brightness-110"
                    >
                      <Download size={12} aria-hidden="true" />
                      <span>{tCore('updater.bannerDownload')}</span>
                    </button>
                  ) : null}
                  <Link
                    to="/settings?tab=updates"
                    className="retro-glass-interactive rounded-lg border px-2.5 py-1 text-[11px] font-medium text-ink transition-colors hover:border-accent/40"
                  >
                    {tCore('updater.bannerDetails')}
                  </Link>
                  <button
                    type="button"
                    aria-label={tCore('updater.bannerDismiss')}
                    onClick={updateBanner.onDismiss}
                    className="rounded-md p-1 text-muted transition-colors hover:bg-hover hover:text-ink"
                  >
                    <X size={13} aria-hidden="true" />
                  </button>
                </div>
              </div>
            )}
            {transition.showOutlet && (
              <div
                key={effectiveDisplayedKey}
                className={`${outletAnimClass}${isSettingsRoute ? ' min-h-0 flex-1' : ''}`}
              >
                <UNSAFE_LocationContext.Provider value={activeLocationContext}>
                  <Suspense fallback={null}>{renderedOutlet}</Suspense>
                </UNSAFE_LocationContext.Provider>
              </div>
            )}
          </div>
        </main>
      </div>
    </div>
  );
}

export function AppShell() {
  const t = useCoreT();
  useProviders();
  const queryClient = useQueryClient();
  const { data: installedData } = useInstalledGames();
  const saveToLibrary = useLibrary((s) => s.save);
  const preferences = useLibrary((s) => s.preferences);
  const notice = useLibrary((s) => s.notice);
  const setNotice = useLibrary((s) => s.setNotice);
  const main = useRef<HTMLElement>(null);
  const tasks = useDownloads((s) => s.tasks);
  const initializeDownloads = useDownloads((s) => s.initialize);
  const syncServerTasks = useDownloads((s) => s.syncServerTasks);
  const registeredTasksRef = useRef<Set<string>>(new Set());
  const [updateState, setUpdateState] = useState<AppUpdateState | null>(null);
  const [dismissedUpdateVersion, setDismissedUpdateVersion] = useState<string | null>(null);
  const [logsOpen, setLogsOpen] = useState(false);
  const [unreadErrors, setUnreadErrors] = useState(() => getUnreadErrorCount());
  const routeLocation = useLocation();
  const libraryCount = installedData?.games.length ?? 0;

  useEffect(() => {
    if (!desktopApi.canCheckUpdates) return;
    let active = true;
    void desktopApi.updaterGetState().then((st) => {
      if (active && st) setUpdateState(st);
    });
    const unsub = desktopApi.onUpdaterChanged((st) => {
      if (active) setUpdateState(st);
    });
    return () => {
      active = false;
      unsub();
    };
  }, []);

  useEffect(() => { if (!notice) return; const timer = setTimeout(() => setNotice(null), 5000); return () => clearTimeout(timer); }, [notice, setNotice]);
  useEffect(() => { const handler = () => setNotice(tCore('shell.storageUnavailable')); window.addEventListener('storage-unavailable', handler); return () => window.removeEventListener('storage-unavailable', handler); }, [setNotice]);
  useEffect(() => {
    let disposed = false;
    let unsubscribe: (() => void) | undefined;
    void initializeDownloads().then((stop) => { if (disposed) stop(); else unsubscribe = stop; });
    return () => { disposed = true; unsubscribe?.(); };
  }, [initializeDownloads]);

  useEffect(() => {
    if (!desktopApi.available) return;
    const completedDesktop = tasks.filter(
      (task) => task.platform === 'desktop' && task.status === 'completed' && !registeredTasksRef.current.has(task.id),
    );
    if (!completedDesktop.length) return;

    completedDesktop.forEach((task) => {
      registeredTasksRef.current.add(task.id);
      const payload = {
        code: task.romCode ?? undefined,
        console: task.consoleName ?? null,
        source: task.source,
        game_url: task.gameUrl,
        file_index: task.fileIndex,
        title: task.title,
        icon: task.icon,
        filename: task.filename,
        file_path: task.destination ?? undefined,
        size_bytes: task.receivedBytes,
        size_label: task.size,
      };

      void libraryApi
        .registerInstalled(payload)
        .then((manifest) => {
          saveToLibrary(
            {
              source: manifest.source,
              url: manifest.game_url ?? task.gameUrl,
              title: manifest.title,
              icon: manifest.images.icon?.url ?? task.icon,
              console: manifest.console,
              size: task.size,
              downloads: null,
              installedCode: manifest.code,
              installDir: manifest.install_dir,
            },
            manifestToGame(manifest),
          );
          void queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY });
          setNotice(tCore('shell.downloadScanningNotice', { title: manifest.title }));
        })
        .catch(() => {
          registeredTasksRef.current.delete(task.id);
        });
    });
  }, [tasks, queryClient, saveToLibrary, setNotice]);

  useEffect(() => {
    let cancelled = false;
    void libraryApi
      .listDownloads()
      .then((res) => {
        if (!cancelled) syncServerTasks(res.downloads);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [syncServerTasks]);

  useEffect(() => {
    const hasActiveServerTasks = tasks.some(
      (task) => task.platform === 'web' && (task.status === 'queued' || task.status === 'downloading' || task.status === 'scanning'),
    );
    if (!hasActiveServerTasks) return;

    let cancelled = false;
    const poll = async () => {
      try {
        const res = await libraryApi.listDownloads();
        if (cancelled) return;
        syncServerTasks(res.downloads);
        const stillScanning = res.downloads.some((t) => t.status === 'scanning');
        if (stillScanning) {
          void queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY });
        }
        const newlyDone = res.downloads.filter(
          (t) => t.status === 'completed' && !registeredTasksRef.current.has(t.id),
        );
        if (newlyDone.length > 0) {
          newlyDone.forEach((t) => registeredTasksRef.current.add(t.id));
          void queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY });
          const lastDone = newlyDone[newlyDone.length - 1];
          const avStatus = lastDone.antivirus?.status;
          if (avStatus === 'quarantined' || avStatus === 'infected' || avStatus === 'inconclusive' || avStatus === 'error') {
            setNotice(tCore('shell.downloadQuarantinedNotice', { title: lastDone.title }));
          } else {
            setNotice(tCore('shell.downloadVerifiedNotice', { title: lastDone.title }));
          }
        }
      } catch {
        // Ignore transient poll errors while streaming.
      }
    };

    const runPoll = () => {
      if (typeof document !== 'undefined' && document.hidden) return;
      void poll();
    };
    const onVisibilityChange = () => {
      if (typeof document !== 'undefined' && !document.hidden) {
        void poll();
      }
    };

    const timer = window.setInterval(runPoll, 600);
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange);
    }
    return () => {
      cancelled = true;
      window.clearInterval(timer);
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange);
      }
    };
  }, [tasks, syncServerTasks, queryClient, setNotice]);

  useLayoutEffect(() => {
    syncAnimationsAttribute(preferences.animationsEnabled);
  }, [preferences.animationsEnabled]);

  useLayoutEffect(() => {
    syncDocumentLang(preferences.language);
  }, [preferences.language]);

  useEffect(() => {
    if (desktopApi.available) {
      desktopApi.setScaleFactor(1);
      return;
    }
    return applyWebViewportScale(1);
  }, []);

  useEffect(() => subscribeUnreadErrors(setUnreadErrors), []);

  useEffect(() => {
    const search = sanitizeRouteSearch(routeLocation.search);
    logInfo('ui.navigation', `Route: ${routeLocation.pathname}`, {
      path: routeLocation.pathname,
      ...(search ? { search } : {}),
    });
  }, [routeLocation.pathname, routeLocation.search]);

  const showUpdateBanner =
    updateState !== null &&
    (updateState.status === 'available' || updateState.status === 'downloaded') &&
    updateState.availableVersion !== dismissedUpdateVersion;

  const updateBanner = showUpdateBanner && updateState
    ? {
        state: updateState,
        onDownload: () => {
          void desktopApi.updaterDownload().then((st) => st && setUpdateState(st));
        },
        onInstall: () => {
          void desktopApi.updaterInstall().then((res) => {
            if (!res.ok) {
              if (res.reason === 'game_running') {
                setNotice(tCore('settings.updates.blockedGameRunning'));
              } else if (res.reason === 'downloads_active') {
                setNotice(tCore('settings.updates.blockedDownloadsActive'));
              }
            }
          });
        },
        onDismiss: () => setDismissedUpdateVersion(updateState.availableVersion),
      }
    : null;

  return <WindowChromeProvider><div id="app-shell-root" data-animations={preferences.animationsEnabled ? 'on' : 'off'} style={{ ...themeVariables(preferences.theme, 'brand'), colorScheme: preferences.theme }} className="flex h-[calc(100dvh/var(--retro-web-zoom,1))] min-h-0 flex-col overflow-hidden bg-canvas font-sans text-sm text-ink antialiased selection:bg-accent/30 [&_button:focus-visible]:outline-2 [&_button:focus-visible]:outline-offset-2 [&_button:focus-visible]:outline-accent [&_[data-console-focused]]:outline-2 [&_[data-console-focused]]:outline-offset-2 [&_[data-console-focused]]:outline-accent">
    <a href="#main-content" onClick={(event) => { event.preventDefault(); main.current?.focus(); }} className="sr-only z-50 rounded-md bg-accent p-3 text-on-accent focus:not-sr-only focus:absolute">{t('shell.skipToContent')}</a>
    {desktopApi.available && <TitleBar version={updateState?.currentVersion} />}<div className="flex min-h-0 flex-1"><Sidebar libraryCount={libraryCount} /><div className="relative isolate flex min-w-0 flex-1 flex-col"><div id="main-backdrop" aria-hidden="true" className="pointer-events-none absolute inset-0 z-0 overflow-hidden"><PageBackdropHost /></div><Header onOpenLogs={() => { markLogsViewed(); setLogsOpen(true); }} unreadErrors={unreadErrors} /><AnimatedShellContent mainRef={main} animationsEnabled={preferences.animationsEnabled} updateBanner={updateBanner} /><MobileBottomNav libraryCount={libraryCount} /></div></div>
    <ConsoleNavigation />
    {logsOpen && <LogViewerModal onClose={() => setLogsOpen(false)} />}
    <ResourceSetup />
    {notice && <div role="status" className="retro-toast retro-glass-strong fixed bottom-[64px] left-3 right-3 z-50 flex items-center gap-3 overflow-hidden rounded-xl border p-3.5 text-xs shadow-lg md:bottom-4 md:left-auto md:right-4 md:max-w-md md:p-4"><span aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 h-[2px] bg-brand-orange" /><span className="retro-pop flex size-7 shrink-0 items-center justify-center rounded-lg bg-accent text-on-accent"><Check size={14} strokeWidth={2.5} /></span><p className="min-w-0 flex-1 break-words">{notice}</p><button aria-label={t('shell.closeNotice')} className={iconButton} onClick={() => setNotice(null)}><X size={14} /></button></div>}
  </div></WindowChromeProvider>;
}
