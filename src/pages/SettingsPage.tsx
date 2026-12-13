import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import {
  Check,
  Download,
  ExternalLink,
  Eye,
  EyeOff,
  FolderOpen,
  Info,
  KeyRound,
  Languages,
  Layers3,
  RefreshCw,
  Settings2,
  SlidersHorizontal,
  Sparkles,
  PackageOpen,
} from 'lucide-react';
import { Link, useSearchParams } from 'react-router-dom';
import { desktopApi, type AppUpdateState, type UpdateChannel } from '../api/desktop';
import { cacheApi, formatCacheBytes } from '../api/cache';
import definitiveWallpaperUrl from '../assets/wallpapers/definitive.png';
import { AISettings } from '../features/ai/AISettings';
import { ResourcesSettings } from '../features/resources/ResourcesSettings';
import { useLibrary, type Preferences } from '../store/useLibrary';
import { useProviders } from '../hooks/useProviders';
import { SourceMark } from '../components/SourceMark';
import { button, input, primaryButton } from '../components/ui';
import { Listbox } from '../components/Listbox';
import { PageHeading } from '../components/PageHeading';
import { PageBackdrop } from '../components/PageBackdrop';
import { LOCALE_OPTIONS, type Locale } from '../i18n';
import { useCoreT, type CoreMessageKey } from '../i18n/core';

function Setting({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line py-3.5 last:border-0 sm:py-4">
      <div className="min-w-0 flex-1 basis-56">
        <h3 className="text-xs font-medium text-ink">{title}</h3>
        <p className="mt-1 max-w-lg text-[11px] leading-4 text-muted sm:leading-5">{description}</p>
      </div>
      {children}
    </div>
  );
}

const OVERLAY_SCROLLBAR_INSET = 20;
const OVERLAY_SCROLLBAR_MIN_THUMB = 28;

/**
 * Draws a floating scrollbar thumb over a scroll viewport instead of a native
 * gutter scrollbar, so the bar lives inside the content area rather than on
 * the side of the card. The viewport should use the `retro-no-scrollbar` class
 * to hide the native scrollbar.
 */
function useOverlayScrollbar() {
  const viewportRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const [thumb, setThumb] = useState({ visible: false, top: 0, height: 0 });

  const measure = useCallback(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const { scrollTop, scrollHeight, clientHeight } = viewport;
    const trackHeight = clientHeight - OVERLAY_SCROLLBAR_INSET * 2;
    if (scrollHeight <= clientHeight + 1 || trackHeight <= 0) {
      setThumb((current) => (current.visible ? { visible: false, top: 0, height: 0 } : current));
      return;
    }
    const height = Math.min(
      trackHeight,
      Math.max(OVERLAY_SCROLLBAR_MIN_THUMB, (clientHeight / scrollHeight) * trackHeight),
    );
    const maxScroll = scrollHeight - clientHeight;
    const maxTop = trackHeight - height;
    const top = maxScroll > 0 ? Math.min(Math.max((scrollTop / maxScroll) * maxTop, 0), maxTop) : 0;
    setThumb({ visible: true, top, height });
  }, []);

  useEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    measure();
    viewport.addEventListener('scroll', measure, { passive: true });
    window.addEventListener('resize', measure);
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(measure);
      observer.observe(viewport);
      if (contentRef.current) observer.observe(contentRef.current);
    }
    return () => {
      viewport.removeEventListener('scroll', measure);
      window.removeEventListener('resize', measure);
      observer?.disconnect();
    };
  }, [measure]);

  return { viewportRef, contentRef, thumb };
}


const categories = [
  { id: 'general', labelKey: 'settings.cat.general', icon: SlidersHorizontal },
  { id: 'sources', labelKey: 'settings.cat.connections', icon: Layers3 },
  { id: 'resources', labelKey: 'settings.cat.resources', icon: PackageOpen },
  { id: 'ai', labelKey: 'settings.cat.ai', icon: Sparkles },
  { id: 'about', labelKey: 'settings.cat.application', icon: Info },
] as const satisfies ReadonlyArray<{ id: string; labelKey: CoreMessageKey; icon: typeof SlidersHorizontal }>;

type CategoryId = (typeof categories)[number]['id'];

const localeOptionDescKey: Record<Locale, CoreMessageKey> = {
  'pt-BR': 'settings.language.option.pt-BR',
  en: 'settings.language.option.en',
  es: 'settings.language.option.es',
  de: 'settings.language.option.de',
};

function resolveInitialCategory(tabParam: string | null): CategoryId {
  const tab = tabParam?.toLowerCase();
  if (['sources', 'fontes', 'downloads', 'captchas'].includes(tab ?? '')) return 'sources';
  if (tab === 'ia' || tab === 'ai') return 'ai';
  if (tab === 'resources' || tab === 'recursos') return 'resources';
  if (['about', 'sobre', 'updates', 'atualizacoes', 'actualizaciones'].includes(tab ?? '')) return 'about';
  return 'general';
}

function SectionHeading({ children, id }: { children: ReactNode; id?: string }) {
  return <h2 id={id} className="mt-5 border-b border-line pb-2 text-sm font-semibold text-ink first:mt-0">{children}</h2>;
}

export function SettingsPage() {
  const t = useCoreT();
  const [params] = useSearchParams();
  const queryClient = useQueryClient();
  const { providers } = useProviders();
  const preferences = useLibrary((s) => s.preferences);
  const set = useLibrary((s) => s.setPreferences);
  const errors = useLibrary((s) => s.sourceErrors);
  const clearRecents = useLibrary((s) => s.clearRecents);
  const [category, setCategory] = useState<CategoryId>(() => resolveInitialCategory(params.get('tab')));
  const [showCaptchaKey, setShowCaptchaKey] = useState(false);
  const [updateState, setUpdateState] = useState<AppUpdateState | null>(null);
  const [installBlockReason, setInstallBlockReason] = useState<'game_running' | 'downloads_active' | null>(null);
  const recents = useLibrary((s) => s.recents);
  const setNotice = useLibrary((s) => s.setNotice);
  const settingsScroll = useOverlayScrollbar();

  useEffect(() => {
    setCategory(resolveInitialCategory(params.get('tab')));
  }, [params]);

  useEffect(() => {
    if (params.get('tab') === 'captchas' && category === 'sources') {
      document.getElementById('settings-captcha-key')?.scrollIntoView({ block: 'center' });
    }
  }, [category, params]);

  const appPathsQuery = useQuery({
    queryKey: ['desktop-app-paths'],
    queryFn: () => desktopApi.getAppPaths(),
    enabled: desktopApi.available,
    staleTime: Infinity,
    retry: false,
  });

  useEffect(() => {
    if (!desktopApi.canCheckUpdates) return;
    let active = true;
    void desktopApi.updaterGetState().then((st) => {
      if (active && st) setUpdateState(st);
    });
    const unsub = desktopApi.onUpdaterChanged((st) => {
      if (active) {
        setUpdateState(st);
        setInstallBlockReason(null);
      }
    });
    return () => {
      active = false;
      unsub();
    };
  }, []);

  const appPaths = appPathsQuery.data;
  const openLocalDir = (dirPath?: string | null) => {
    if (!dirPath) return;
    void desktopApi.openLocalPath(dirPath).catch((err) => {
      setNotice(err instanceof Error ? err.message : t('desktop.openLocalOnly'));
    });
  };
  const hasCaptchaKey = Boolean(preferences.captchaApiKey.trim());
  const updateCaptchaKey = (value: string) => {
    if (value === preferences.captchaApiKey) return;
    set({ captchaApiKey: value });
    void queryClient.invalidateQueries({ queryKey: ['game'] });
  };
  const cacheStatsQuery = useQuery({
    queryKey: ['cache-stats'],
    queryFn: ({ signal }) => cacheApi.stats(signal),
    enabled: category === 'general',
    staleTime: 10_000,
    retry: false,
  });
  const clearCacheMutation = useMutation({
    mutationFn: () => cacheApi.clear('all'),
    onSuccess: (next) => {
      queryClient.setQueryData(['cache-stats'], next);
      void queryClient.invalidateQueries({ queryKey: ['search-group'] });
      void queryClient.invalidateQueries({ queryKey: ['game'] });
    },
  });
  const cacheStats = cacheStatsQuery.data;
  const cacheDescription = cacheStats?.enabled
    ? t('settings.general.cacheStatsDesc', {
        size: formatCacheBytes(cacheStats.total_bytes),
        thumbs: cacheStats.thumb_entries,
        searches: cacheStats.search_entries,
        games: cacheStats.game_meta_entries,
        ai: cacheStats.ai_entries,
      })
    : t('settings.general.cacheDefaultDesc');

  const recentsDescription =
    recents.length === 1
      ? t('settings.general.recentsDescOne')
      : t('settings.general.recentsDescMany', { count: recents.length });

  const integrationsLabel =
    providers.length === 1
      ? t('settings.about.integrationOne')
      : t('settings.about.integrationMany', { count: providers.length });

  return (
    <div className="flex h-full min-h-0 flex-col gap-4 sm:gap-5">
      <PageBackdrop src={definitiveWallpaperUrl} />
      <PageHeading
        eyebrow={t('settings.eyebrow')}
        title={t('settings.title')}
        description={t('settings.description')}
        icon={Settings2}
        palette="coral"
      />
      <div className="grid min-h-0 min-w-0 flex-1 grid-rows-[auto_minmax(0,1fr)] gap-4 sm:gap-5 lg:grid-cols-[192px_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)]">
        <div
          data-console-tabs
          aria-label={t('settings.categoriesAria')}
          className="retro-glass flex gap-1 overflow-x-auto rounded-2xl border p-1.5 lg:flex-col lg:self-start"
        >
          {categories.map(({ id, labelKey, icon: Icon }) => {
            const active = category === id;
            const label = t(labelKey);
            return (
              <button
                data-console-tab
                key={id}
                aria-pressed={active}
                onClick={() => setCategory(id)}
                className={`flex shrink-0 items-center gap-2 rounded-xl border px-3 py-1.5 text-left text-xs font-medium transition-colors sm:px-3.5 sm:py-2 sm:text-sm ${
                  active
                    ? 'retro-glass-interactive border-accent/35 text-accent shadow-xs'
                    : 'border-transparent text-muted hover:bg-hover/60 hover:text-ink'
                }`}
              >
                <Icon size={14} aria-hidden="true" className="shrink-0" />
                <span>{label}</span>
              </button>
            );
          })}
        </div>
        <section
          className="retro-rise retro-glass relative flex min-w-0 flex-col overflow-hidden rounded-2xl border shadow-sm sm:rounded-[20px]"
          style={{ '--stagger': 1 } as CSSProperties}
        >
          <div
            ref={settingsScroll.viewportRef}
            className="retro-no-scrollbar min-h-0 flex-1 overflow-y-auto"
          >
            <div
              aria-hidden="true"
              className="pointer-events-none sticky top-0 inset-x-0 z-10 h-[2px] bg-brand-orange"
            />
            <div ref={settingsScroll.contentRef} className="overflow-x-hidden">
            <div key={category} className="retro-tab-enter px-4 py-4 sm:px-6 sm:py-5">
              {category === 'general' && (
                <>
                  <Setting
                    title={t('settings.appearance.themeTitle')}
                    description={t('settings.appearance.themeDesc')}
                  >
                    <Listbox<Preferences['theme']>
                      ariaLabel={t('settings.appearance.themeTitle')}
                      value={preferences.theme}
                      onChange={(theme) => set({ theme })}
                      options={[
                        { value: 'dark', label: t('settings.appearance.themeDark') },
                        { value: 'light', label: t('settings.appearance.themeLight') },
                      ]}
                    />
                  </Setting>
                </>
              )}

              {category === 'general' && (
                <>
                  <div className="border-b border-line py-4">
                    <div className="mb-3.5">
                      <h3 className="text-xs font-medium text-ink">{t('settings.language.title')}</h3>
                      <p className="mt-1 max-w-lg text-[11px] leading-4 text-muted sm:leading-5">
                        {t('settings.language.description')}
                      </p>
                    </div>
                    <div role="group" aria-label={t('settings.language.title')} className="grid gap-2.5 sm:grid-cols-2">
                      {LOCALE_OPTIONS.map((option) => {
                        const active = preferences.language === option.value;
                        return (
                          <button
                            key={option.value}
                            type="button"
                            data-locale={option.value}
                            aria-pressed={active}
                            onClick={() => set({ language: option.value })}
                            className={`group flex items-center justify-between gap-3 rounded-xl border px-3.5 py-3 text-left transition-all duration-150 active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
                              active
                                ? 'retro-glass border-accent/50 bg-accent/10 text-ink shadow-xs ring-1 ring-accent/25'
                                : 'retro-glass-interactive text-ink hover:border-muted/60'
                            }`}
                          >
                            <div className="flex min-w-0 items-center gap-3">
                              <span
                                className={`inline-flex h-8 min-w-11 shrink-0 items-center justify-center rounded-lg border px-1.5 font-mono text-[10px] font-semibold tracking-wider ${
                                  active
                                    ? 'border-accent/40 bg-accent text-on-accent'
                                    : 'retro-glass-subtle text-muted group-hover:text-ink'
                                }`}
                              >
                                {option.code}
                              </span>
                              <div className="min-w-0">
                                <p className="truncate text-xs font-semibold text-ink">{option.nativeName}</p>
                                <p className="truncate text-[11px] text-muted">{t(localeOptionDescKey[option.value])}</p>
                              </div>
                            </div>
                            <span
                              className={`flex size-6 shrink-0 items-center justify-center rounded-full border transition-colors ${
                                active
                                  ? 'border-accent bg-accent text-on-accent'
                                  : 'retro-glass-subtle text-transparent'
                              }`}
                              aria-hidden="true"
                            >
                              <Check size={13} strokeWidth={2.5} className={active ? 'retro-pop' : ''} />
                            </span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                  <Setting
                    title={t('settings.language.noteTitle')}
                    description={t('settings.language.noteDesc')}
                  >
                    <Languages size={17} className="text-muted" aria-hidden="true" />
                  </Setting>
                </>
              )}

              {category === 'general' && (
                <Setting
                  title={t('settings.performance.animationsTitle')}
                  description={t('settings.performance.animationsDesc')}
                >
                  <div className="flex items-center gap-3">
                    <span className="text-[11px] font-medium text-muted">
                      {preferences.animationsEnabled
                        ? t('settings.performance.enabled')
                        : t('settings.performance.disabled')}
                    </span>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={preferences.animationsEnabled}
                      aria-label={t('settings.performance.toggleAria')}
                      onClick={() => set({ animationsEnabled: !preferences.animationsEnabled })}
                      className={`flex h-5 w-9 items-center rounded-full p-0.5 transition-colors focus-visible:outline-2 focus-visible:outline-accent ${
                        preferences.animationsEnabled ? 'bg-accent' : 'bg-line'
                      }`}
                    >
                      <span
                        className={`size-4 rounded-full bg-white transition-transform ${
                          preferences.animationsEnabled ? 'translate-x-4' : ''
                        }`}
                      />
                    </button>
                  </div>
                </Setting>
              )}

              {category === 'general' && (
                <>
                  <SectionHeading>{t('settings.cat.general')}</SectionHeading>
                  <Setting
                    title={t('settings.general.autostartTitle')}
                    description={t('settings.general.autostartDesc')}
                  >
                    <span className="text-[10px] text-muted">{t('settings.general.unavailable')}</span>
                  </Setting>
                  <Setting title={t('settings.general.recentsTitle')} description={recentsDescription}>
                    <button className={button} disabled={!recents.length} onClick={clearRecents}>
                      {t('settings.general.clearHistory')}
                    </button>
                  </Setting>
                  <Setting title={t('settings.general.cacheTitle')} description={cacheDescription}>
                    <button
                      className={button}
                      disabled={
                        clearCacheMutation.isPending ||
                        (cacheStats?.enabled === true &&
                          cacheStats.thumb_entries === 0 &&
                          cacheStats.kv_entries === 0)
                      }
                      onClick={() => clearCacheMutation.mutate()}
                    >
                      {clearCacheMutation.isPending
                        ? t('settings.general.clearingCache')
                        : t('settings.general.clearCache')}
                    </button>
                  </Setting>
                </>
              )}

              {category === 'sources' && (
                <>
                  <SectionHeading>{t('settings.cat.sources')}</SectionHeading>
                  <Setting
                    title={t('settings.sources.manageTitle')}
                    description={t('settings.sources.manageDesc')}
                  >
                    <Link to="/sources" className={button}>
                      <Layers3 size={14} aria-hidden="true" />
                      <span>{t('settings.sources.manageButton')}</span>
                    </Link>
                  </Setting>
                  {desktopApi.available && appPaths?.pluginsDir && (
                    <Setting
                      title={t('settings.sources.pluginsFolderTitle')}
                      description={t('settings.sources.pluginsFolderDesc')}
                    >
                      <div className="flex flex-wrap items-center gap-2">
                        <code className="retro-glass-subtle max-w-xs truncate rounded-md border px-2 py-0.5 font-mono text-[10px] text-muted" title={appPaths.pluginsDir}>
                          {appPaths.pluginsDir}
                        </code>
                        {desktopApi.canOpenLocalPath && (
                          <button type="button" className={button} onClick={() => openLocalDir(appPaths.pluginsDir)}>
                            <FolderOpen size={13} aria-hidden="true" />
                            <span>{t('settings.openFolder')}</span>
                          </button>
                        )}
                      </div>
                    </Setting>
                  )}
                  {providers.length === 0 ? (
                    <div className="py-6 text-center text-xs text-muted">
                      <p>{t('settings.sources.empty')}</p>
                      <Link
                        to="/sources"
                        className="mt-2 inline-flex items-center gap-1.5 font-medium text-accent hover:underline"
                      >
                        <Layers3 size={13} aria-hidden="true" />
                        <span>{t('settings.sources.goToSources')}</span>
                      </Link>
                    </div>
                  ) : (
                    providers.map((provider) => {
                      const source = provider.id;
                      const missingCaptchaKey = provider.captcha?.required === true && provider.captcha.solver !== 'flaresolverr' && !hasCaptchaKey;
                      const enabled = preferences.enabledSources.includes(source);
                      const enabledInSearch = enabled && !missingCaptchaKey;
                      return (
                        <div key={source} className="border-b border-line last:border-0">
                          <Setting
                            title={provider.label}
                            description={
                              missingCaptchaKey
                                ? t('settings.sources.missingCaptchaDesc')
                                : enabled
                                  ? t('settings.sources.enabledDesc')
                                  : t('settings.sources.disabledDesc')
                            }
                          >
                            <div className="flex items-center gap-4">
                              <SourceMark source={source} />
                              <button
                                role="switch"
                                aria-checked={enabledInSearch}
                                aria-label={t('settings.sources.enableAria', { label: provider.label })}
                                disabled={missingCaptchaKey}
                                onClick={() =>
                                  set({
                                    enabledSources: enabled
                                      ? preferences.enabledSources.filter((s) => s !== source)
                                      : [...preferences.enabledSources, source],
                                  })
                                }
                                className={`flex h-5 w-9 items-center rounded-full p-0.5 transition-colors focus-visible:outline-2 focus-visible:outline-accent disabled:cursor-not-allowed disabled:opacity-40 ${
                                  enabledInSearch ? 'bg-accent' : 'bg-line'
                                }`}
                              >
                                <span
                                  className={`size-4 rounded-full bg-white transition-transform ${
                                    enabledInSearch ? 'translate-x-4' : ''
                                  }`}
                                />
                              </button>
                              {missingCaptchaKey ? (
                                <button
                                  className="text-[11px] font-medium text-danger hover:underline"
                                  onClick={() => document.getElementById('settings-captcha-key')?.focus()}
                                >
                                  {t('settings.sources.configureCaptcha')}
                                </button>
                              ) : (
                                <Link
                                  aria-label={t('settings.sources.exploreAria', { label: provider.label })}
                                  to={`/explore?${new URLSearchParams({
                                    q: params.get('q') || '',
                                    source,
                                    ...(params.get('console') ? { console: params.get('console')! } : {}),
                                  })}`}
                                  className="flex items-center gap-1.5 text-[11px] text-muted transition-colors hover:text-accent"
                                >
                                  <ExternalLink size={13} />
                                  {t('settings.sources.explore')}
                                </Link>
                              )}
                            </div>
                          </Setting>
                          {errors[source] && (
                            <p className="mb-4 flex items-start gap-2 text-[11px] leading-5 text-danger">
                              <Info size={13} className="mt-1 shrink-0" />
                              {errors[source]?.message}
                            </p>
                          )}
                        </div>
                      );
                    })
                  )}
                </>
              )}

              {category === 'sources' && (
                <>
                  <SectionHeading>{t('settings.cat.captchas')}</SectionHeading>
                  <div className="border-b border-line py-4 text-[11px] leading-5 text-muted">
                    {t('settings.captchas.intro')}
                  </div>
                  <Setting
                    title={t('settings.captchas.keyTitle')}
                    description={t('settings.captchas.keyDesc')}
                  >
                    <div className="flex w-full flex-col gap-2 sm:max-w-sm">
                      <div className="flex items-center gap-1.5">
                        <div className="relative flex-1">
                          <KeyRound
                            size={14}
                            aria-hidden="true"
                            className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted"
                          />
                          <input
                            id="settings-captcha-key"
                            aria-label={t('settings.captchas.keyTitle')}
                            type={showCaptchaKey ? 'text' : 'password'}
                            value={preferences.captchaApiKey}
                            onChange={(event) => updateCaptchaKey(event.target.value)}
                            placeholder={t('settings.captchas.keyPlaceholder')}
                            autoComplete="off"
                            spellCheck={false}
                            className={`${input} pl-9 pr-9 font-mono text-xs`}
                          />
                          <button
                            type="button"
                            aria-label={
                              showCaptchaKey
                                ? t('settings.captchas.hideKey')
                                : t('settings.captchas.showKey')
                            }
                            onClick={() => setShowCaptchaKey((visible) => !visible)}
                            className="absolute right-2 top-1/2 -translate-y-1/2 rounded-md p-1 text-muted transition-colors hover:bg-hover hover:text-ink"
                          >
                            {showCaptchaKey ? <EyeOff size={14} /> : <Eye size={14} />}
                          </button>
                        </div>
                        {hasCaptchaKey && (
                          <button type="button" className={button} onClick={() => updateCaptchaKey('')}>
                            {t('settings.captchas.clear')}
                          </button>
                        )}
                      </div>
                      <span
                        className={`inline-flex items-center gap-1.5 text-[11px] font-medium ${
                          hasCaptchaKey ? 'text-success' : 'text-muted'
                        }`}
                      >
                        <span
                          aria-hidden="true"
                          className={`size-1.5 rounded-full ${hasCaptchaKey ? 'bg-success' : 'bg-line'}`}
                        />
                        {hasCaptchaKey
                          ? t('settings.captchas.configured')
                          : t('settings.captchas.notConfigured')}
                      </span>
                    </div>
                  </Setting>
                </>
              )}

              {category === 'sources' && (
                <>
                  <SectionHeading>{t('settings.cat.downloads')}</SectionHeading>
                  <Setting
                    title={t('settings.downloads.folderTitle')}
                    description={
                      desktopApi.available
                        ? t('settings.downloads.folderDescDesktop')
                        : t('settings.downloads.folderDescWeb')
                    }
                  >
                    {desktopApi.available ? (
                      <div className="flex flex-wrap items-center gap-2">
                        <code className="retro-glass-subtle max-w-xs truncate rounded-md border px-2 py-0.5 font-mono text-[10px] text-muted" title={appPaths?.romsDir ?? 'retrorb/roms/'}>
                          {appPaths?.romsDir ?? 'retrorb/roms/'}
                        </code>
                        {desktopApi.canOpenLocalPath && appPaths?.romsDir && (
                          <button
                            type="button"
                            aria-label={t('settings.downloads.openFolderAria')}
                            className={button}
                            onClick={() => openLocalDir(appPaths.romsDir)}
                          >
                            <FolderOpen size={13} aria-hidden="true" />
                            <span>{t('settings.openFolder')}</span>
                          </button>
                        )}
                      </div>
                    ) : (
                      <span className="text-[10px] text-muted">{t('settings.downloads.folderManagedByBrowser')}</span>
                    )}
                  </Setting>
                  <Setting
                    title={t('settings.downloads.progressTitle')}
                    description={
                      desktopApi.available
                        ? t('settings.downloads.progressDescDesktop')
                        : t('settings.downloads.progressDescWeb')
                    }
                  >
                    <span className="text-[10px] text-muted">
                      {desktopApi.available
                        ? t('settings.downloads.progressDesktopBadge')
                        : t('settings.downloads.progressWebBadge')}
                    </span>
                  </Setting>
                </>
              )}

              {category === 'ai' && <AISettings />}

              {category === 'resources' && <ResourcesSettings />}

              {category === 'about' && (
                <>
                  <SectionHeading>{t('settings.cat.updates')}</SectionHeading>
                  {!desktopApi.available ? (
                    <Setting title={t('settings.updates.versionTitle')} description={t('settings.updates.webUnavailable')}>
                      <span className="text-xs text-muted">v0.1.0</span>
                    </Setting>
                  ) : (
                    <>
                      <Setting
                        title={`${t('settings.updates.versionTitle')} · v${updateState?.currentVersion ?? '0.1.0'}`}
                        description={
                          updateState?.unsupportedReason === 'dev_mode'
                            ? t('settings.updates.statusDevMode')
                            : updateState?.status === 'checking'
                              ? t('settings.updates.statusChecking')
                              : updateState?.status === 'available' && updateState.unsupportedReason === 'linux_non_appimage'
                                ? t('settings.updates.statusLinuxPackage', { version: updateState.availableVersion ?? '' })
                                : updateState?.status === 'available'
                                  ? t('settings.updates.statusAvailable', { version: updateState.availableVersion ?? '' })
                                  : updateState?.status === 'downloading'
                                    ? t('settings.updates.statusDownloading', {
                                        version: updateState.availableVersion ?? '',
                                        percent: updateState.progressPercent,
                                      })
                                    : updateState?.status === 'downloaded'
                                      ? t('settings.updates.statusDownloaded', { version: updateState.availableVersion ?? '' })
                                      : updateState?.status === 'not-available'
                                        ? t('settings.updates.statusNotAvailable')
                                        : updateState?.status === 'error'
                                          ? t('settings.updates.statusError', { error: updateState.error ?? '' })
                                          : t('settings.updates.statusIdle')
                        }
                      >
                        <div className="flex flex-wrap items-center gap-2">
                          {updateState?.status === 'available' && updateState.canInstall && (
                            <button
                              type="button"
                              className={primaryButton}
                              onClick={() => void desktopApi.updaterDownload().then((st) => st && setUpdateState(st))}
                            >
                              <Download size={13} aria-hidden="true" />
                              <span>{t('settings.updates.downloadButton')}</span>
                            </button>
                          )}
                          {updateState?.status === 'available' && !updateState.canInstall && updateState.releaseUrl && (
                            <button
                              type="button"
                              className={primaryButton}
                              onClick={() => void desktopApi.openExternal(updateState.releaseUrl)}
                            >
                              <ExternalLink size={13} aria-hidden="true" />
                              <span>{t('settings.updates.openReleaseButton')}</span>
                            </button>
                          )}
                          {updateState?.status === 'downloaded' && updateState.canInstall && (
                            <button
                              type="button"
                              className={primaryButton}
                              onClick={() => {
                                setInstallBlockReason(null);
                                void desktopApi.updaterInstall().then((res) => {
                                  if (!res.ok && (res.reason === 'game_running' || res.reason === 'downloads_active')) {
                                    setInstallBlockReason(res.reason);
                                  }
                                });
                              }}
                            >
                              <RefreshCw size={13} aria-hidden="true" />
                              <span>{t('settings.updates.installButton')}</span>
                            </button>
                          )}
                          {updateState?.unsupportedReason !== 'dev_mode' && (
                            <button
                              type="button"
                              className={button}
                              disabled={updateState?.status === 'checking' || updateState?.status === 'downloading'}
                              onClick={() => void desktopApi.updaterCheck().then((st) => st && setUpdateState(st))}
                            >
                              <RefreshCw
                                size={13}
                                aria-hidden="true"
                                className={updateState?.status === 'checking' ? 'animate-spin' : ''}
                              />
                              <span>
                                {updateState?.status === 'checking'
                                  ? t('settings.updates.checkingButton')
                                  : updateState?.status === 'downloading'
                                    ? t('settings.updates.downloadingButton', { percent: updateState.progressPercent })
                                    : t('settings.updates.checkButton')}
                              </span>
                            </button>
                          )}
                        </div>
                      </Setting>

                      {updateState?.status === 'downloading' && (
                        <div className="border-b border-line py-3">
                          <div className="h-1.5 w-full overflow-hidden rounded-full bg-inset">
                            <div
                              className="h-full rounded-full bg-accent transition-[width] duration-200"
                              style={{ width: `${Math.max(4, updateState.progressPercent)}%` }}
                            />
                          </div>
                        </div>
                      )}

                      {installBlockReason && (
                        <div className="my-3 rounded-xl border border-danger/35 bg-danger/10 px-3.5 py-2.5 text-xs text-danger">
                          {installBlockReason === 'game_running'
                            ? t('settings.updates.blockedGameRunning')
                            : t('settings.updates.blockedDownloadsActive')}
                        </div>
                      )}

                      <Setting
                        title={t('settings.updates.channelTitle')}
                        description={t('settings.updates.channelDesc')}
                      >
                        <Listbox<UpdateChannel>
                          ariaLabel={t('settings.updates.channelTitle')}
                          value={updateState?.channel ?? 'stable'}
                          onChange={(channel) => void desktopApi.updaterSetChannel(channel).then((st) => st && setUpdateState(st))}
                          options={[
                            { value: 'stable', label: t('settings.updates.channelStable') },
                            { value: 'beta', label: t('settings.updates.channelBeta') },
                          ]}
                        />
                      </Setting>

                      {updateState?.releaseNotes && (
                        <div className="py-3.5">
                          <h3 className="text-xs font-medium text-ink">{t('settings.updates.notesTitle')}</h3>
                          <pre className="retro-glass-subtle mt-2 max-h-48 overflow-y-auto whitespace-pre-wrap rounded-xl border p-3 font-sans text-[11px] leading-5 text-muted">
                            {updateState.releaseNotes}
                          </pre>
                        </div>
                      )}
                    </>
                  )}
                </>
              )}

              {category === 'about' && (
                <>
                  <SectionHeading>{t('settings.cat.about')}</SectionHeading>
                  <Setting title="Retrorb" description={t('settings.about.appDesc')}>
                    <span className="text-xs text-muted">v{updateState?.currentVersion ?? '0.1.0'}</span>
                  </Setting>
                  {desktopApi.available && appPaths?.dataDir && (
                    <Setting
                      title={t('settings.about.dataFolderTitle')}
                      description={t('settings.about.dataFolderDesc')}
                    >
                      <div className="flex flex-wrap items-center gap-2">
                        <code className="retro-glass-subtle max-w-xs truncate rounded-md border px-2 py-0.5 font-mono text-[10px] text-muted" title={appPaths.dataDir}>
                          {appPaths.dataDir}
                        </code>
                        {desktopApi.canOpenLocalPath && (
                          <button type="button" className={button} onClick={() => openLocalDir(appPaths.dataDir)}>
                            <FolderOpen size={13} aria-hidden="true" />
                            <span>{t('settings.openFolder')}</span>
                          </button>
                        )}
                      </div>
                    </Setting>
                  )}
                  {desktopApi.available && appPaths?.emulatorsDir && (
                    <Setting
                      title={t('settings.about.emulatorsFolderTitle')}
                      description={t('settings.about.emulatorsFolderDesc')}
                    >
                      <div className="flex flex-wrap items-center gap-2">
                        <code className="retro-glass-subtle max-w-xs truncate rounded-md border px-2 py-0.5 font-mono text-[10px] text-muted" title={appPaths.emulatorsDir}>
                          {appPaths.emulatorsDir}
                        </code>
                        {desktopApi.canOpenLocalPath && (
                          <button type="button" className={button} onClick={() => openLocalDir(appPaths.emulatorsDir)}>
                            <FolderOpen size={13} aria-hidden="true" />
                            <span>{t('settings.openFolder')}</span>
                          </button>
                        )}
                      </div>
                    </Setting>
                  )}
                  <Setting
                    title={t('settings.about.yourDataTitle')}
                    description={t('settings.about.yourDataDesc')}
                  >
                    <Info size={17} className="text-muted" />
                  </Setting>
                  <Setting
                    title={t('settings.about.sourcesTitle')}
                    description={t('settings.about.sourcesDesc')}
                  >
                    <span className="text-[10px] text-muted">{integrationsLabel}</span>
                  </Setting>
                </>
              )}
            </div>
            </div>
          </div>
          {settingsScroll.thumb.visible && (
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-y-5 right-1.5 z-20 w-1.5"
            >
              <div
                className="w-full rounded-full bg-brand-orange/80"
                style={{
                  height: `${settingsScroll.thumb.height}px`,
                  transform: `translateY(${settingsScroll.thumb.top}px)`,
                }}
              />
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
