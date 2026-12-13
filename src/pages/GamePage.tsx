import { useQueries, useQuery } from '@tanstack/react-query';
import { useEffect, useId, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { Link, useLocation, useSearchParams } from 'react-router-dom';
import { z } from 'zod';
import { ArrowDownToLine, BookOpen, Check, ChevronDown, ChevronRight, ChevronUp, Globe, HardDrive, LoaderCircle, Monitor, RotateCw, Sparkles, Star } from 'lucide-react';
import notFoundWallpaperUrl from '../assets/wallpapers/not-found.png';
import { useDescriptionAI } from '../features/ai/useDescriptionAI';
import { descriptionMetadata } from '../features/ai/contracts';
import { AiDescriptionSkeleton, DescriptionStatus } from '../features/ai/DescriptionStatus';
import { catalogApi, type GameStreamStage } from '../api/catalog';
import type { ImageBundleRequest } from '../api/images';
import { groupedVariantSchema, sourceSchema, searchResultSchema, type CatalogItem, type Game, type GameResponse, type GroupedVariant, type Source } from '../types/contracts';
import { useLibrary } from '../store/useLibrary';
import { useImageBundle } from '../hooks/useImageBundle';
import { useProviders } from '../hooks/useProviders';
import { formatNumber, itemId, safeUrl } from '../lib/format';
import { thumbUrl } from '../lib/imageProxy';
import {
  buildCoverAccentTheme,
  extractCoverAccent,
  extractCoverAccentFromDataUrl,
  parseAccentHex,
  peekCoverAccent,
  peekGameAccent,
  pickThemeCoverUrl,
  rememberGameAccent,
  rgbToHex,
  type RgbColor,
} from '../lib/dominantColor';
import { parseMarkdown } from '../lib/markdown';
import { Artwork, button, EmptyState, ErrorState, FadeImage, LoadingState } from '../components/ui';
import { PageBackdrop } from '../components/PageBackdrop';
import { LaunchBoxLogo } from '../components/LaunchBoxBadge';
import { MarkdownContent } from '../components/MarkdownContent';
import { ScreenshotGallery } from '../components/ScreenshotGallery';
import { DownloadTable, type DownloadRow } from '../components/DownloadTable';
import { ProviderStatusBar, type ProviderStatusEntry } from '../components/ProviderStatusBar';
import { useGameT } from '../i18n/game';

function GameMetadataPanel({
  game,
  source,
  consoleName,
  size,
  downloads,
  hideSource = false,
  fileCount,
  detailsLoading = false,
  filesLoading = false,
}: {
  game?: Game;
  source: Source;
  consoleName: string | null;
  size: string | null;
  downloads: number | null;
  hideSource?: boolean;
  fileCount?: number;
  detailsLoading?: boolean;
  filesLoading?: boolean;
}) {
  const t = useGameT();
  const { getLabel, getThemeTokens, isAvailable, isDiscovered } = useProviders();
  const tone = getThemeTokens(source);
  const sourceLabel = getLabel(source);
  const sourceUnavailable = isDiscovered && !isAvailable(source);
  const hasDownloads = downloads != null && Number.isFinite(downloads);
  const effectiveFileCount = fileCount ?? (game?.downloads?.length ?? 0);

  const rows: Array<{ label: string; value: ReactNode; animate?: boolean }> = [];
  if (consoleName) {
    rows.push({
      label: t('meta.console'),
      value: (
        <Link to={`/explore?console=${encodeURIComponent(consoleName)}`} className="font-medium text-ink transition-colors hover:text-accent">
          {consoleName}
        </Link>
      ),
    });
  }
  if (!hideSource) {
    rows.push({
      label: t('meta.source'),
      value: (
        <span className="inline-flex items-center gap-1.5 font-medium text-ink">
          <span aria-hidden="true" className={`size-1.5 shrink-0 rounded-full ${sourceUnavailable ? 'bg-muted' : tone.dot}`} />
          {sourceUnavailable ? t('meta.sourceUnavailable', { source: sourceLabel }) : sourceLabel}
        </span>
      ),
    });
  }
  if (game?.developer) rows.push({ label: t('meta.developer'), value: game.developer, animate: true });
  if (game?.publisher) rows.push({ label: t('meta.publisher'), value: game.publisher, animate: true });
  if (game?.release_date) rows.push({ label: t('meta.releaseDate'), value: game.release_date, animate: true });
  if (game?.genres?.length) rows.push({ label: t('meta.genres'), value: game.genres.join(', '), animate: true });
  if (game?.esrb) rows.push({ label: t('meta.rating'), value: game.esrb, animate: true });
  if (game?.max_players != null && game.max_players > 0) {
    rows.push({
      label: t('meta.players'),
      value: game.cooperative ? t('meta.playersCoop', { count: game.max_players }) : String(game.max_players),
      animate: true,
    });
  }
  if (game?.regions?.length) rows.push({ label: t('meta.regions'), value: game.regions.join(', '), animate: true });
  if (game?.metadata_source === 'launchbox' || (game?.launchbox_id != null && game.launchbox_id > 0)) {
    rows.push({
      label: t('meta.metadata'),
      value: (
        <span className="inline-flex items-center justify-end" title="LaunchBox">
          <LaunchBoxLogo size={16} />
        </span>
      ),
      animate: true,
    });
  }
  if (size) rows.push({ label: t('meta.size'), value: size });
  if (!hideSource && hasDownloads) rows.push({ label: t('meta.downloads'), value: formatNumber(downloads) });
  if (effectiveFileCount > 0) {
    rows.push({ label: t('meta.files'), value: String(effectiveFileCount), animate: true });
  } else if ((!detailsLoading || hideSource) && filesLoading) {
    rows.push({
      label: t('meta.files'),
      value: (
        <span className="inline-flex items-center gap-1.5 text-muted">
          <LoaderCircle size={11} className="animate-spin text-accent" aria-hidden="true" />
          {t('meta.searching')}
        </span>
      ),
    });
  }

  return (
    <aside
      className="retro-rise retro-glass min-w-0 overflow-hidden rounded-2xl border shadow-sm lg:sticky lg:top-4"
      style={{ '--stagger': 2 } as CSSProperties}
    >
      <div className="border-b border-white/10 bg-black/25 px-4 py-3">
        <h2 className="font-display text-sm font-semibold tracking-tight text-ink">{t('meta.heading')}</h2>
      </div>
      <SmoothHeight>
        {game?.stars_rate != null && (
          <div className="retro-field-in flex items-center justify-between gap-2 border-b border-line/70 bg-brand-gold/10 px-4 py-2.5">
            <span className="inline-flex items-center gap-1.5 font-mono text-sm font-semibold tabular-nums text-ink">
              <Star size={14} className="text-brand-gold" fill="currentColor" />
              {game.stars_rate}
            </span>
            {game.reviews_count != null && (
              <span className="text-xs tabular-nums text-muted">
                {t(game.reviews_count === 1 ? 'meta.reviewsOne' : 'meta.reviewsOther', {
                  count: formatNumber(game.reviews_count),
                })}
              </span>
            )}
          </div>
        )}
        <dl className="divide-y divide-line/60 px-4">
          {rows.map((row) => (
            <div
              key={row.label}
              className={`flex items-baseline justify-between gap-3 py-2.5 text-xs ${row.animate ? 'retro-field-in' : ''}`}
            >
              <dt className="shrink-0 text-muted">{row.label}</dt>
              <dd className="min-w-0 break-words text-right font-medium text-ink">{row.value}</dd>
            </div>
          ))}
          {detailsLoading && (
            <div aria-hidden="true" className="retro-skeleton-group divide-y divide-line/60">
              <div className="flex items-center justify-between gap-3 py-2.5">
                <span className="h-2.5 w-20 rounded-full bg-hover" />
                <span className="h-2.5 w-24 rounded-full bg-hover" />
              </div>
              <div className="flex items-center justify-between gap-3 py-2.5">
                <span className="h-2.5 w-16 rounded-full bg-hover" />
                <span className="h-2.5 w-16 rounded-full bg-hover" />
              </div>
            </div>
          )}
        </dl>
      </SmoothHeight>
    </aside>
  );
}

function SmoothHeight({ children }: { children: ReactNode }) {
  const outerRef = useRef<HTMLDivElement>(null);
  const innerRef = useRef<HTMLDivElement>(null);
  const prevHeightRef = useRef<number | null>(null);

  useEffect(() => {
    const outer = outerRef.current;
    const inner = innerRef.current;
    if (!outer || !inner) return;

    let timerId: number | undefined;

    const release = () => {
      outer.style.height = 'auto';
      outer.style.overflow = '';
    };

    const onTransitionEnd = (event: TransitionEvent) => {
      if (event.target === outer && event.propertyName === 'height') {
        if (timerId !== undefined) window.clearTimeout(timerId);
        release();
      }
    };

    outer.addEventListener('transitionend', onTransitionEnd);

    const observer = new ResizeObserver((entries) => {
      const next = Math.round(entries[0]?.contentRect.height ?? inner.getBoundingClientRect().height);
      const prev = prevHeightRef.current;
      if (prev === null) {
        prevHeightRef.current = next;
        return;
      }
      if (Math.abs(next - prev) < 1) return;

      if (timerId !== undefined) window.clearTimeout(timerId);
      outer.style.height = `${prev}px`;
      outer.style.overflow = 'hidden';
      void outer.offsetHeight;
      outer.style.height = `${next}px`;
      prevHeightRef.current = next;
      timerId = window.setTimeout(release, 360);
    });

    observer.observe(inner);

    return () => {
      observer.disconnect();
      outer.removeEventListener('transitionend', onTransitionEnd);
      if (timerId !== undefined) window.clearTimeout(timerId);
    };
  }, []);

  return (
    <div ref={outerRef} className="transition-[height] duration-300 ease-[cubic-bezier(0.16,1,0.3,1)]">
      <div ref={innerRef}>{children}</div>
    </div>
  );
}

function SourceDescriptionSkeleton({ grouped = false }: { grouped?: boolean }) {
  const t = useGameT();
  return (
    <div className="space-y-3 py-1" role="status" aria-live="polite" aria-label={t('desc.loadingAria')}>
      <div className="flex items-center gap-2 text-xs font-medium text-muted">
        <LoaderCircle size={13} className="animate-spin text-accent" aria-hidden="true" />
        <span>{grouped ? t('desc.loadingMetadata') : t('desc.loadingSource')}</span>
      </div>
      <div className="retro-skeleton-group space-y-2.5">
        <div className="h-2.5 w-full rounded-full bg-hover" />
        <div className="h-2.5 w-11/12 rounded-full bg-hover" />
        <div className="h-2.5 w-5/6 rounded-full bg-hover" />
        <div className="h-2.5 w-2/3 rounded-full bg-hover" />
      </div>
    </div>
  );
}

function ExpandableDescription({ markdown, animate = false }: { markdown: string; animate?: boolean }) {
  const t = useGameT();
  const [expanded, setExpanded] = useState(false);
  const [long, setLong] = useState(false);
  const paragraph = useRef<HTMLParagraphElement>(null);
  const container = useRef<HTMLDivElement>(null);
  const id = useId();
  const blocks = useMemo(() => parseMarkdown(markdown), [markdown]);
  const isSingleParagraph = blocks.length === 1 && blocks[0].type === 'paragraph';

  useEffect(() => {
    const target = isSingleParagraph ? paragraph.current : container.current;
    if (!target) return;
    const measure = () => {
      if (isSingleParagraph) {
        setLong(target.scrollHeight > parseFloat(getComputedStyle(target).lineHeight) * 8 + 1);
      } else {
        setLong(target.scrollHeight > 356);
      }
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(target);
    return () => observer.disconnect();
  }, [markdown, isSingleParagraph]);

  return (
    <div className={isSingleParagraph ? 'max-w-[72ch]' : 'w-full'}>
      <div
        ref={!isSingleParagraph ? container : undefined}
        id={!isSingleParagraph ? id : undefined}
        style={
          long && !expanded
            ? {
                maskImage: 'linear-gradient(to bottom, #000 0%, #000 calc(100% - 44px), transparent 100%)',
                WebkitMaskImage: 'linear-gradient(to bottom, #000 0%, #000 calc(100% - 44px), transparent 100%)',
              }
            : undefined
        }
        className={`relative ${!isSingleParagraph && !expanded ? 'max-h-[22rem] overflow-hidden' : ''}`}
      >
        <MarkdownContent
          blocks={blocks}
          paragraphRef={paragraph}
          paragraphId={isSingleParagraph ? id : undefined}
          clampSingleParagraph={isSingleParagraph && !expanded}
          animate={animate}
        />
      </div>
      {long && (
        <button
          type="button"
          aria-controls={id}
          aria-expanded={expanded}
          onClick={() => setExpanded((value) => !value)}
          className="mt-3 inline-flex items-center gap-1 text-xs font-medium text-accent hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:text-sm"
        >
          {expanded ? t('desc.showLess') : t('desc.showMore')}
          {expanded ? <ChevronUp size={14} aria-hidden="true" /> : <ChevronDown size={14} aria-hidden="true" />}
        </button>
      )}
    </div>
  );
}

export function GamePage() {
  const t = useGameT();
  const [params] = useSearchParams();
  const location = useLocation();
  const { sourceIds, getLabel, getThemeTokens, isAvailable, isDiscovered } = useProviders();
  const parsedSource = sourceSchema.safeParse(params.get('source'));
  const source = parsedSource.success ? parsedSource.data : (sourceIds[0] ?? 'romsfun');
  const sourceAvailable = !isDiscovered || isAvailable(source);
  const url = params.get('url') || '';
  const rawFile = params.get('file');
  const parsedFileIndex = rawFile !== null && /^\d+$/.test(rawFile) ? Number.parseInt(rawFile, 10) : null;
  const saved = useLibrary((s) => s.entries.find((e) => e.source === source && e.url === url));
  const theme = useLibrary((s) => s.preferences.theme);
  const stateItem = searchResultSchema.safeParse(location.state?.item);
  const stateVariants = z.array(groupedVariantSchema).safeParse(location.state?.groupedVariants);
  const stateCanonicalQuery = z.string().safeParse(location.state?.canonicalQuery);
  const stateLaunchBoxId = z.number().int().positive().nullable().optional().safeParse(location.state?.launchboxId);
  const stateOriginalIcon = z.string().nullable().optional().safeParse(location.state?.item?.originalIcon);
  const groupedVariants: GroupedVariant[] = stateVariants.success ? stateVariants.data : [];
  const isGroupedMode = groupedVariants.length > 0;
  const seed = stateItem.success ? stateItem.data : saved;
  const seedOriginalIcon = stateOriginalIcon.success ? (stateOriginalIcon.data ?? null) : null;
  const hintTitle = (stateCanonicalQuery.success ? stateCanonicalQuery.data : '') || seed?.title || null;
  const hintPlatform = seed?.console || null;
  const hintLaunchBoxId = stateLaunchBoxId.success ? (stateLaunchBoxId.data ?? null) : null;
  const lookupHint = useMemo(
    () => ({
      title: hintTitle,
      platform: hintPlatform,
      launchboxId: hintLaunchBoxId,
    }),
    [hintTitle, hintPlatform, hintLaunchBoxId],
  );
  const valid = parsedSource.success && Boolean(safeUrl(url));
  const queryKeyId = isGroupedMode
    ? `grouped:${hintLaunchBoxId ?? ''}:${hintPlatform ?? ''}:${hintTitle ?? url}`
    : `${source}:${url}`;
  const [streamState, setStreamState] = useState<{
    key: string;
    data: GameResponse | null;
    stage: 'idle' | GameStreamStage;
  }>({ key: queryKeyId, data: null, stage: 'idle' });
  const [filesOpen, setFilesOpen] = useState(false);

  const result = useQuery({
    queryKey: ['game', source, url, hintTitle, hintPlatform, hintLaunchBoxId],
    queryFn: ({ signal }) =>
      catalogApi.gameStream(
        source,
        url,
        (stage, payload) => {
          setStreamState({ key: queryKeyId, data: payload, stage });
        },
        signal,
        lookupHint,
      ),
    enabled: !isGroupedMode && valid && sourceAvailable,
    retry: false,
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
  });

  const launchboxGameQuery = useQuery({
    queryKey: ['launchbox-game', hintTitle, hintPlatform, hintLaunchBoxId],
    queryFn: ({ signal }) => catalogApi.launchboxGame(lookupHint, signal),
    enabled: isGroupedMode && Boolean(hintLaunchBoxId || hintTitle),
    retry: false,
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
  });

  const allGroupedVariants = useMemo(() => {
    if (!isGroupedMode) return [];
    const seen = new Set<string>();
    const list: Array<GroupedVariant & { url: string; available: boolean }> = [];
    for (const variant of groupedVariants) {
      if (!variant.url || !safeUrl(variant.url)) continue;
      const key = `${variant.provider}\0${variant.url}`;
      if (seen.has(key)) continue;
      seen.add(key);
      const available = !isDiscovered || isAvailable(variant.provider);
      list.push({ ...variant, url: variant.url, available });
    }
    return list;
  }, [isGroupedMode, groupedVariants, isDiscovered, isAvailable]);

  const availableGroupedVariants = useMemo(
    () => allGroupedVariants.filter((variant) => variant.available),
    [allGroupedVariants],
  );

  const variantQueries = useQueries({
    queries: (isGroupedMode ? availableGroupedVariants : []).map((variant) => ({
      queryKey: ['game', variant.provider, variant.url] as const,
      queryFn: ({ signal }: { signal: AbortSignal }) => catalogApi.game(variant.provider, variant.url, signal),
      enabled: isGroupedMode,
      retry: false,
      staleTime: 5 * 60_000,
      refetchOnWindowFocus: false,
    })),
  });
  const anyVariantFetching = variantQueries.some((q) => q.isFetching || q.isPending);
  const save = useLibrary((s) => s.save);
  const streamed = streamState.key === queryKeyId ? streamState.data : null;
  const streamedStage = streamState.key === queryKeyId ? streamState.stage : 'idle';
  const activeGame: Game | undefined = isGroupedMode
    ? (launchboxGameQuery.data?.game ?? saved?.game)
    : (result.data?.game || streamed?.game || saved?.game);
  const detailsReady = isGroupedMode
    ? (!launchboxGameQuery.isPending || Boolean(saved?.game))
    : Boolean(result.data || (streamed && streamedStage !== 'idle') || saved?.game || result.isError || !sourceAvailable);
  const downloadsReady = isGroupedMode
    ? !anyVariantFetching
    : Boolean(
        result.data || (streamed && streamedStage === 'done') || result.isError || !sourceAvailable || (saved?.game && !result.isFetching),
      );
  const hasLiveDownloadsList = isGroupedMode
    ? variantQueries.some((q) => Boolean(q.data?.game.downloads?.length))
    : Boolean(result.data?.game.downloads || streamed?.game.downloads);
  const loadingFiles = isGroupedMode
    ? anyVariantFetching
    : (!downloadsReady && !hasLiveDownloadsList && !saved?.game);
  const heroFallbackCoverUrl = safeUrl(activeGame?.icon) || safeUrl(seed?.icon);
  const themeCoverUrl = pickThemeCoverUrl(
    activeGame?.original_icon,
    seedOriginalIcon,
    saved?.game?.original_icon,
    ...groupedVariants.map((variant) => variant.icon),
    activeGame?.icon,
    seed?.icon,
    activeGame?.box_3d,
  );
  const [box3dFailedUrl, setBox3dFailedUrl] = useState<string | null>(null);
  const rawBox3dUrl = safeUrl(activeGame?.box_3d);
  const useBox3d = Boolean(rawBox3dUrl && box3dFailedUrl !== rawBox3dUrl);
  const bundleHeroCoverUrl = useBox3d ? rawBox3dUrl : heroFallbackCoverUrl;
  const bundleBgUrl = safeUrl(activeGame?.background);
  const bundleClearLogoUrl = safeUrl(activeGame?.clear_logo);
  const bundleRequests = useMemo<ImageBundleRequest[]>(() => {
    const list: ImageBundleRequest[] = [];
    if (bundleHeroCoverUrl) list.push({ url: bundleHeroCoverUrl, width: 720 });
    if (themeCoverUrl && !peekCoverAccent(themeCoverUrl).hit) {
      list.push({ url: themeCoverUrl, width: 64 });
    }
    if (bundleClearLogoUrl) list.push({ url: bundleClearLogoUrl, width: 720 });
    if (bundleBgUrl) list.push({ url: bundleBgUrl, width: 1280 });
    for (const shot of activeGame?.screenshots ?? []) {
      const safeShot = safeUrl(shot);
      if (safeShot) list.push({ url: safeShot, width: 720 });
    }
    return list;
  }, [bundleHeroCoverUrl, themeCoverUrl, bundleClearLogoUrl, bundleBgUrl, activeGame?.screenshots]);
  const imageBundle = useImageBundle(bundleRequests);

  const [coverAccent, setCoverAccent] = useState<{
    url: string | null;
    rgb: RgbColor | null;
  }>(() => {
    const cached = peekCoverAccent(themeCoverUrl);
    return { url: themeCoverUrl, rgb: cached.color };
  });

  const accentThumb = imageBundle.get(themeCoverUrl, 64);

  useEffect(() => {
    if (!themeCoverUrl) {
      setCoverAccent({ url: null, rgb: null });
      return;
    }

    const cached = peekCoverAccent(themeCoverUrl);
    if (cached.hit) {
      setCoverAccent({ url: themeCoverUrl, rgb: cached.color });
      return;
    }

    setCoverAccent({ url: themeCoverUrl, rgb: null });
    let cancelled = false;

    if (accentThumb.src) {
      void extractCoverAccentFromDataUrl(themeCoverUrl, accentThumb.src).then((rgb) => {
        if (!cancelled) {
          setCoverAccent({ url: themeCoverUrl, rgb });
        }
      });
      return () => {
        cancelled = true;
      };
    }

    if (accentThumb.pending) {
      return;
    }

    const controller = new AbortController();
    void extractCoverAccent(themeCoverUrl, controller.signal).then((rgb) => {
      if (!controller.signal.aborted && !cancelled) {
        setCoverAccent({ url: themeCoverUrl, rgb });
      }
    });
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [themeCoverUrl, accentThumb.src, accentThumb.pending]);

  const gameAccentTitle = (activeGame?.name || seed?.title || '').trim();
  const resolvedConsole = seed?.console || activeGame?.console || null;
  const gameAccentPlatform = resolvedConsole;
  const cachedCover = peekCoverAccent(themeCoverUrl);
  const gameAccentIdentity = useMemo(
    () =>
      isGroupedMode
        ? { title: gameAccentTitle, console: gameAccentPlatform }
        : { source, url, title: gameAccentTitle, console: gameAccentPlatform },
    [isGroupedMode, source, url, gameAccentTitle, gameAccentPlatform],
  );
  const cachedGameAccent = peekGameAccent(gameAccentIdentity);
  const savedGameAccentRgb = parseAccentHex(activeGame?.accent_color);
  const activeDominantRgb =
    (cachedCover.hit
      ? cachedCover.color
      : coverAccent.url === themeCoverUrl
        ? coverAccent.rgb
        : null) ??
    cachedGameAccent.color ??
    savedGameAccentRgb;

  useEffect(() => {
    if (!activeDominantRgb) return;
    rememberGameAccent(gameAccentIdentity, activeDominantRgb);
  }, [activeDominantRgb, gameAccentIdentity]);

  const coverTheme = useMemo(
    () => (activeDominantRgb ? buildCoverAccentTheme(activeDominantRgb, theme) : null),
    [activeDominantRgb, theme],
  );

  const bgEntry = imageBundle.get(bundleBgUrl, 1280);
  const globalBgUrl = bgEntry.src ?? (bgEntry.pending ? null : thumbUrl(bundleBgUrl, 1280));
  const [bgFailedUrl, setBgFailedUrl] = useState<string | null>(null);
  const bgFailed = Boolean(globalBgUrl && bgFailedUrl === globalBgUrl);

  const clearLogoEntry = imageBundle.get(bundleClearLogoUrl, 720);
  const clearLogoUrl = clearLogoEntry.src ?? (clearLogoEntry.pending ? null : thumbUrl(bundleClearLogoUrl, 720));
  const [clearLogoFailedUrl, setClearLogoFailedUrl] = useState<string | null>(null);
  const clearLogoFailed = Boolean(clearLogoUrl && clearLogoFailedUrl === clearLogoUrl);
  const hasClearLogo = Boolean(bundleClearLogoUrl && !clearLogoFailed);
  const scopedThemeStyle = coverTheme
    ? ({
        '--retro-accent': coverTheme.accent,
        '--retro-on-accent': coverTheme.onAccent,
        '--retro-orange': coverTheme.accent,
      } as CSSProperties)
    : undefined;

  useEffect(() => {
    if (parsedFileIndex === null || !activeGame?.downloads?.length) return;
    setFilesOpen(true);
  }, [parsedFileIndex, activeGame?.downloads?.length]);

  const aiTitle = (activeGame?.name || seed?.title || '').trim();
  const sourceDescription = activeGame?.description ?? null;
  const { aiQuery, activeModel, canRequestAi, descriptionMode, hasSwitchedMode, isGenerating,
    selectSourceMode, selectAiMode, regenerate, setAllowServerToken } = useDescriptionAI({
      identity: `${source}:${url}`, title: aiTitle, platform: resolvedConsole,
      sourceDescription, metadata: descriptionMetadata(activeGame),
      ready: Boolean(valid && detailsReady && !result.isError),
    });
  if (isGroupedMode) {
    if (allGroupedVariants.length === 0 && !seed) {
      return <EmptyState title={t('game.invalidTitle')} description={t('game.invalidDesc')}><Link to="/explore" className={button}>{t('game.backToExplore')}</Link></EmptyState>;
    }
    if (!activeGame && !seed) {
      return (
        <div style={scopedThemeStyle}>
          <LoadingState label={t('game.loadingLabel')} ariaLabel={t('game.loadingAria')} />
        </div>
      );
    }
  } else {
    if (!valid) return <EmptyState title={t('game.invalidTitle')} description={t('game.invalidDesc')}><Link to="/explore" className={button}>{t('game.backToExplore')}</Link></EmptyState>;
    if (!sourceAvailable && !activeGame && !seed) {
      return <EmptyState title={t('game.sourceUnavailableTitle')} description={t('game.sourceUnavailableDesc', { source: getLabel(source) })}><Link to="/explore" className={button}>{t('game.backToExplore')}</Link></EmptyState>;
    }
    if (!activeGame && !seed) {
      return result.error ? (
        <ErrorState message={result.error.message} retry={() => void result.refetch()} loading={result.isFetching} />
      ) : (
        <div style={scopedThemeStyle}>
          <LoadingState label={t('game.loadingLabel')} ariaLabel={t('game.loadingAria')} />
        </div>
      );
    }
  }

  const item: CatalogItem = {
    source,
    url,
    title: activeGame?.name || seed?.title || null,
    icon: activeGame?.icon || seed?.icon || null,
    console: resolvedConsole,
    size: seed?.size || null,
    downloads: seed?.downloads ?? null,
  };
  const heroCoverSrc = useBox3d ? rawBox3dUrl : item.icon;
  const heroBoxEntry = imageBundle.get(heroCoverSrc, 720);

  const availableVariantQueryMap = new Map<string, (typeof variantQueries)[number]>();
  if (isGroupedMode) {
    availableGroupedVariants.forEach((variant, idx) => {
      const q = variantQueries[idx];
      if (q) availableVariantQueryMap.set(`${variant.provider}\0${variant.url}`, q);
    });
  }

  const mergedDownloads: DownloadRow[] | null = (() => {
    const rows: DownloadRow[] = [];
    if (isGroupedMode) {
      allGroupedVariants.forEach((variant) => {
        const qData = availableVariantQueryMap.get(`${variant.provider}\0${variant.url}`)?.data;
        if (!qData?.game.downloads) return;
        const vLabel = qData.label || variant.provider_label || getLabel(variant.provider);
        qData.game.downloads.forEach((file, fIdx) => {
          rows.push({
            ...file,
            provider: file.provider ?? variant.provider,
            provider_label: file.provider_label ?? vLabel,
            gameUrl: variant.url,
            fileIndex: fIdx,
          });
        });
      });
      if (rows.length > 0) return rows;
      return anyVariantFetching ? null : [];
    }
    if (activeGame?.downloads) {
      activeGame.downloads.forEach((file, idx) => {
        rows.push({
          ...file,
          provider: file.provider ?? source,
          provider_label: file.provider_label ?? getLabel(file.provider ?? source),
          gameUrl: url,
          fileIndex: idx,
        });
      });
    }
    if (rows.length > 0) return rows;
    return activeGame?.downloads ? [] : null;
  })();

  const providerStatuses: ProviderStatusEntry[] = (() => {
    type Bucket = {
      provider: Source;
      label: string;
      loading: boolean;
      success: boolean;
      fileCount: number;
      errorMessage?: string;
      retries: Array<() => void>;
    };
    const buckets = new Map<Source, Bucket>();
    const ensure = (prov: Source, fallbackLabel?: string): Bucket => {
      let existing = buckets.get(prov);
      if (!existing) {
        existing = {
          provider: prov,
          label: fallbackLabel || getLabel(prov),
          loading: false,
          success: false,
          fileCount: 0,
          retries: [],
        };
        buckets.set(prov, existing);
      }
      return existing;
    };

    if (isGroupedMode) {
      allGroupedVariants.forEach((variant) => {
        const bucket = ensure(variant.provider, variant.provider_label || getLabel(variant.provider));
        if (!variant.available) {
          if (!bucket.errorMessage) bucket.errorMessage = t('game.sourceUnavailableError');
          return;
        }
        const q = availableVariantQueryMap.get(`${variant.provider}\0${variant.url}`);
        if (!q) return;
        if (q.isFetching || q.isPending) {
          bucket.loading = true;
        } else if (q.data) {
          bucket.success = true;
          bucket.label = q.data.label || bucket.label;
          bucket.fileCount += q.data.game.downloads?.length ?? 0;
        } else if (q.isError) {
          if (!bucket.errorMessage) bucket.errorMessage = q.error.message;
          bucket.retries.push(() => {
            void q.refetch();
          });
        }
      });
    } else {
      const primaryBucket = ensure(source, result.data?.label || streamed?.label || getLabel(source));
      if (!sourceAvailable) {
        primaryBucket.errorMessage = t('game.sourceUnavailableError');
      } else if (result.isFetching || (!downloadsReady && !result.isError)) {
        primaryBucket.loading = true;
      } else if (result.isError) {
        primaryBucket.errorMessage = result.error.message;
        primaryBucket.retries.push(() => {
          void result.refetch();
        });
      } else if (downloadsReady || saved?.game) {
        primaryBucket.success = true;
        primaryBucket.fileCount += activeGame?.downloads?.length ?? 0;
      } else {
        primaryBucket.loading = true;
      }
    }

    return Array.from(buckets.values()).map((bucket) => ({
      provider: bucket.provider,
      label: bucket.label,
      state: bucket.loading ? 'loading' : bucket.success ? 'success' : 'error',
      fileCount: bucket.fileCount,
      errorMessage: bucket.errorMessage,
      onRetry:
        bucket.retries.length > 0
          ? () => {
              bucket.retries.forEach((fn) => fn());
            }
          : undefined,
    }));
  })();
  const effectiveDownloadsCount = mergedDownloads?.length ?? activeGame?.downloads?.length ?? 0;
  const tone = getThemeTokens(source);
  const sourceLabel = getLabel(source);
  const effectiveSize = item.size || activeGame?.downloads?.find((file) => file.size)?.size || null;
  const hasDownloads = item.downloads != null && Number.isFinite(item.downloads);
  const subtitleParts = [activeGame?.publisher, activeGame?.release_date].filter(Boolean);
  const heroLume = coverTheme?.accent ?? (isGroupedMode ? 'var(--retro-accent)' : tone.lume);
  const hasGlobalBg = Boolean(globalBgUrl && !bgFailed);
  const bgStillPending = Boolean(bundleBgUrl && bgEntry.pending);
  const useFallbackBg = !hasGlobalBg && !bgStillPending && (detailsReady || bgFailed);
  const surfaceCardClass = 'retro-glass';
  const isLaunchBoxSource =
    isGroupedMode ||
    activeGame?.metadata_source === 'launchbox' ||
    (activeGame?.launchbox_id != null && activeGame.launchbox_id > 0);

  return (
    <div style={scopedThemeStyle} className="space-y-4 transition-colors duration-300 sm:space-y-5">
      {hasGlobalBg ? (
        <PageBackdrop
          src={globalBgUrl}
          logicalKey={bundleBgUrl || globalBgUrl}
          darkOpacity={0.3}
          lightOpacity={0.2}
          showScrim
          scrimClassName="bg-gradient-to-b from-transparent via-canvas/35 to-canvas/90"
          imgClassName="size-full object-cover object-center"
          onError={() => {
            if (globalBgUrl) setBgFailedUrl(globalBgUrl);
          }}
        />
      ) : useFallbackBg ? (
        <PageBackdrop src={notFoundWallpaperUrl} />
      ) : (
        <PageBackdrop src={null} />
      )}
      <nav aria-label={t('common.breadcrumbAria')} className="retro-glass-strong flex flex-wrap items-center gap-1.5 rounded-xl border px-3 py-2 text-xs text-muted">
        <Link to="/explore" className="transition-colors hover:text-ink">{t('game.breadcrumbExplore')}</Link>
        <ChevronRight size={12} className="shrink-0 text-muted/70" />
        {item.console && (
          <>
            <Link to={`/explore?console=${encodeURIComponent(item.console)}`} className="max-w-[180px] truncate transition-colors hover:text-ink">
              {item.console}
            </Link>
            <ChevronRight size={12} className="shrink-0 text-muted/70" />
          </>
        )}
        {!isGroupedMode && (
          <>
            <span className="inline-flex shrink-0 items-center gap-1.5">
              <span aria-hidden="true" className={`size-1.5 rounded-full ${!sourceAvailable ? 'bg-muted' : tone.dot}`} />
              {!sourceAvailable ? t('game.sourceUnavailableTag', { source: sourceLabel }) : sourceLabel}
            </span>
            <ChevronRight size={12} className="shrink-0 text-muted/70" />
          </>
        )}
        <span className="min-w-0 truncate font-medium text-ink">{item.title || t('game.detailsFallbackTitle')}</span>
      </nav>

      {!isGroupedMode && !sourceAvailable && (
        <p className="retro-glass-subtle rounded-xl border px-3.5 py-2.5 text-xs text-muted">
          {t('game.sourceUnavailableBanner')}
        </p>
      )}

      {!isGroupedMode && result.error && (
        <>
          <ErrorState message={result.error.message} retry={() => void result.refetch()} loading={result.isFetching} />
          {saved?.game && <p className="retro-glass-strong rounded-xl border px-3 py-2 text-xs text-muted">{t('game.savedFallbackNotice')}</p>}
        </>
      )}

      <section
        style={{ '--lume-color': heroLume } as CSSProperties}
        className={`retro-rise retro-lume-rim relative isolate overflow-hidden rounded-2xl border ${surfaceCardClass} p-4 shadow-sm sm:p-5 lg:p-6`}
      >
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-x-0 top-0 h-[2px] bg-brand-orange"
        />
        <div
          aria-hidden="true"
          className="retro-lume-wash pointer-events-none absolute inset-0 -z-10"
          style={{ '--lume-color': heroLume } as CSSProperties}
        />
        <div
          aria-hidden="true"
          className="retro-grain pointer-events-none absolute inset-0 -z-10"
        />

        <div
          className={
            hasClearLogo
              ? 'grid grid-cols-[116px_minmax(0,1fr)] gap-x-4 gap-y-3.5 sm:grid-cols-[192px_minmax(0,1fr)] sm:gap-x-6 sm:gap-y-0 lg:grid-cols-[220px_minmax(0,1fr)_minmax(220px,320px)] xl:grid-cols-[244px_minmax(0,1fr)_minmax(280px,420px)]'
              : 'grid grid-cols-[116px_minmax(0,1fr)] gap-x-4 gap-y-3.5 sm:grid-cols-[192px_minmax(0,1fr)] sm:gap-x-6 sm:gap-y-0 lg:grid-cols-[220px_minmax(0,1fr)] xl:grid-cols-[244px_minmax(0,1fr)]'
          }
        >
          <div className="row-span-1 self-start transition-transform duration-200 hover:scale-[1.03] sm:row-span-2 sm:self-center">
            <Artwork
              src={heroCoverSrc}
              resolvedSrc={heroBoxEntry.src}
              deferLoad={heroBoxEntry.pending}
              title={item.title || t('game.coverFallbackAlt')}
              thumbWidth={720}
              eager
              transparent
              transition="crossfade"
              onError={() => {
                if (useBox3d && rawBox3dUrl) setBox3dFailedUrl(rawBox3dUrl);
              }}
              className="mx-auto h-[144px] w-full sm:h-[236px] lg:h-[268px] xl:h-[288px]"
              imgClassName="drop-shadow-[0_12px_22px_rgba(0,0,0,0.45)]"
              fit="contain"
            />
          </div>

          <div className="min-w-0 self-center">
            <div className="flex flex-wrap items-center gap-1.5">
              {item.console ? (
                <Link
                  to={`/explore?console=${encodeURIComponent(item.console)}`}
                  className="retro-glass-subtle inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium text-muted transition-colors hover:border-accent/50 hover:text-ink"
                >
                  <Monitor size={11} className="shrink-0" />
                  {item.console}
                </Link>
              ) : (
                <span className="retro-glass-subtle inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium text-muted">
                  <Monitor size={11} className="shrink-0" />
                  {t('game.unknownConsole')}
                </span>
              )}
              {!isGroupedMode && (
                <span className="retro-glass-subtle inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium text-muted">
                  <span aria-hidden="true" className={`size-1.5 rounded-full ${!sourceAvailable ? 'bg-muted' : tone.dot}`} />
                  {!sourceAvailable ? t('game.sourceUnavailableTag', { source: sourceLabel }) : sourceLabel}
                </span>
              )}
            </div>

            <h1 className="mt-2 break-words font-display text-lg font-semibold leading-tight tracking-tight text-ink sm:text-2xl lg:text-[28px]">
              {item.title || t('game.untitled')}
            </h1>

            <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-muted">
              {subtitleParts.length > 0 && <span className="retro-field-in">{subtitleParts.join(' · ')}</span>}
              {activeGame?.stars_rate != null && (
                <span className="retro-field-in inline-flex items-center gap-1 rounded-full border border-brand-gold/30 bg-brand-gold/12 px-2 py-0.5 font-mono text-[11px] font-medium tabular-nums text-ink">
                  <Star size={11} className="text-brand-gold" fill="currentColor" />
                  {activeGame.stars_rate}
                  {activeGame.reviews_count != null && <span className="text-muted">({formatNumber(activeGame.reviews_count)})</span>}
                </span>
              )}
              {effectiveSize && (
                <span className="inline-flex items-center gap-1 font-mono">
                  <HardDrive size={12} className="shrink-0" />
                  {effectiveSize}
                </span>
              )}
              {!isGroupedMode && hasDownloads && (
                <span className="inline-flex items-center gap-1 font-mono tabular-nums">
                  <ArrowDownToLine size={12} className="shrink-0" />
                  {formatNumber(item.downloads)}
                </span>
              )}
              {Boolean(activeGame?.regions?.length) && (
                <span className="retro-field-in inline-flex items-center gap-1">
                  <Globe size={12} className="shrink-0" />
                  {activeGame?.regions?.join(', ')}
                </span>
              )}
              {!detailsReady && (
                <span aria-hidden="true" className="retro-skeleton-group inline-flex items-center gap-2">
                  <span className="h-3 w-24 rounded-full bg-hover" />
                  <span className="h-3 w-14 rounded-full bg-hover" />
                </span>
              )}
            </div>
          </div>

          <div className="col-span-2 flex flex-wrap items-center gap-2 border-t border-line/70 pt-3 sm:col-span-1 sm:col-start-2 sm:mt-4 sm:pt-3.5">
            <button
              type="button"
              aria-label={t('game.viewFiles')}
              onClick={() => setFilesOpen(true)}
              className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] bg-accent px-3.5 py-1.5 text-xs font-semibold text-on-accent shadow-md transition-all duration-150 hover:brightness-110 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
            >
              <ArrowDownToLine size={14} />
              {t('game.viewFiles')}
              {effectiveDownloadsCount > 0 ? (
                <span aria-hidden="true" className="retro-field-in rounded bg-black/15 px-1.5 py-0.2 font-mono text-[10px] tabular-nums">
                  {effectiveDownloadsCount}
                </span>
              ) : loadingFiles || anyVariantFetching ? (
                <LoaderCircle size={12} className="animate-spin opacity-80" aria-hidden="true" />
              ) : null}
            </button>
            <button className={`${button} rounded-[10px]`} onClick={() => save(item, activeGame)} disabled={saved?.inLibrary}>
              {saved?.inLibrary ? <Check size={14} className="retro-pop" /> : <BookOpen size={14} />}
              {saved?.inLibrary ? t('game.inLibrary') : t('game.addToLibrary')}
            </button>
          </div>

          {hasClearLogo && (
            <div className="hidden items-center justify-center pr-6 lg:col-start-3 lg:row-span-2 lg:row-start-1 lg:flex xl:pr-12">
              <FadeImage
                src={clearLogoFailed ? null : clearLogoUrl}
                logicalKey={bundleClearLogoUrl || clearLogoUrl}
                alt={item.title || t('game.clearLogoAlt')}
                targetOpacity={1}
                fadeInMs={450}
                fadeOutMs={300}
                eager
                onError={() => {
                  if (clearLogoUrl) setClearLogoFailedUrl(clearLogoUrl);
                }}
                className="flex h-full w-full items-center justify-center"
                imgClassName="max-h-[156px] max-w-full object-contain object-center drop-shadow-[0_6px_18px_rgba(0,0,0,0.45)] xl:max-h-[184px]"
              />
            </div>
          )}
        </div>
      </section>

      <div className="grid items-start gap-4 sm:gap-5 lg:grid-cols-[minmax(0,1fr)_280px] xl:grid-cols-[minmax(0,1fr)_304px]">
        <div className="min-w-0 space-y-4 sm:space-y-5">
          <SmoothHeight>
            <ScreenshotGallery
              key={itemId(item)}
              images={activeGame?.screenshots ?? null}
              resolveImage={(shotUrl) => imageBundle.get(shotUrl, 720)}
            />
          </SmoothHeight>
          <section
            className={`retro-rise grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-3 rounded-2xl border ${surfaceCardClass} p-4 shadow-sm sm:p-5`}
            style={{ '--stagger': 1 } as CSSProperties}
          >
            <h2 className="font-display text-sm font-semibold tracking-tight text-ink sm:text-base">{t('desc.heading')}</h2>
            {(
              <div
                role="group"
                aria-label={t('desc.originAria')}
                className="retro-glass-subtle relative inline-grid grid-cols-2 rounded-xl border p-0.5 text-[11px] font-medium"
              >
                <span
                  aria-hidden="true"
                  className={`pointer-events-none absolute inset-y-0.5 left-0.5 w-[calc(50%-2px)] rounded-[9px] bg-accent shadow-xs transition-transform duration-300 ease-[cubic-bezier(0.16,1,0.3,1)] ${
                    descriptionMode === 'ai' ? 'translate-x-full' : 'translate-x-0'
                  }`}
                />
                <button
                  type="button"
                  aria-pressed={descriptionMode === 'source'}
                  aria-label={isLaunchBoxSource ? t('desc.modeLaunchBox') : undefined}
                  title={isLaunchBoxSource ? t('desc.modeLaunchBox') : undefined}
                  onClick={selectSourceMode}
                  className={`relative z-10 inline-flex min-w-[88px] items-center justify-center rounded-[9px] px-2.5 py-1 transition-colors duration-200 ${
                    descriptionMode === 'source' ? 'text-on-accent' : 'text-muted hover:text-ink'
                  }`}
                >
                  {isLaunchBoxSource ? <LaunchBoxLogo size={13} className="text-current" decorative /> : t('desc.modeSource')}
                </button>
                <button
                  type="button"
                  aria-pressed={descriptionMode === 'ai'}
                  onClick={selectAiMode}
                  className={`relative z-10 inline-flex min-w-[88px] items-center justify-center gap-1 rounded-[9px] px-2.5 py-1 transition-colors duration-200 ${
                    descriptionMode === 'ai' ? 'text-on-accent' : 'text-muted hover:text-ink'
                  }`}
                >
                  <Sparkles
                    size={12}
                    aria-hidden="true"
                    className={`transition-transform duration-300 ${descriptionMode === 'ai' ? 'scale-110' : 'scale-100'}`}
                  />
                  {t('desc.modeAi')}
                </button>
              </div>
            )}
            <div className="col-span-full min-w-0">
              <SmoothHeight>
                {(descriptionMode === 'source' || (!isGenerating && (aiQuery.data?.available === false || aiQuery.isError))) ? (
                  !detailsReady ? (
                    <SourceDescriptionSkeleton key="source-loading" grouped={isGroupedMode} />
                  ) : (
                    <div key="source" className={`space-y-3 ${hasSwitchedMode ? 'retro-desc-from-left' : 'retro-field-in'}`}>
                      <DescriptionStatus processing={aiQuery.isFetching} reason={aiQuery.data?.available === false ? aiQuery.data.reason || 'generation_failed' : aiQuery.isError ? 'generation_failed' : undefined} />
                      <ExpandableDescription
                        key={`source:${itemId(item)}`}
                        markdown={activeGame?.description || (isGroupedMode ? t('installed.noDescription') : t('desc.sourceEmpty'))}
                      />
                      {!activeGame?.description && (
                        <div>
                          <button
                            type="button"
                            onClick={selectAiMode}
                            className={`${button} rounded-[10px]`}
                          >
                            <Sparkles size={13} className="text-accent" aria-hidden="true" />
                            {t('desc.generateAi')}
                          </button>
                        </div>
                      )}
                    </div>
                  )
                ) : (
                  <div key="ai" className={hasSwitchedMode ? 'retro-desc-from-right' : ''}>
                    {!canRequestAi ? (
                      <div className="retro-glass-subtle flex flex-col items-start gap-3 rounded-xl border border-dashed p-4">
                        <div className="flex items-start gap-2.5">
                          <Sparkles size={16} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
                          <div className="space-y-1 text-xs leading-5 text-muted">
                            <div className="font-medium text-ink">{t('desc.hfKeyMissingTitle')}</div>
                            <div>
                              {t('desc.hfKeyMissingBefore')}
                              <code className="retro-glass-subtle rounded border px-1 py-0.5 font-mono text-[11px] text-ink">{activeModel}</code>
                              {t('desc.hfKeyMissingAfter')}
                            </div>
                          </div>
                        </div>
                        <div className="flex flex-wrap items-center gap-2">
                          <Link
                            to="/settings?tab=ia"
                            className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] bg-accent px-3.5 py-1.5 text-xs font-semibold text-on-accent shadow-sm transition-all duration-150 hover:brightness-110"
                          >
                            {t('desc.configureAi')}
                          </Link>
                          <button
                            type="button"
                            className={button}
                            onClick={() => setAllowServerToken(true)}
                          >
                            {t('desc.tryServerKey')}
                          </button>
                        </div>
                      </div>
                    ) : !detailsReady || isGenerating ? (
                      <AiDescriptionSkeleton model={activeModel} />
                    ) : aiQuery.data && aiQuery.data.available ? (
                      <div key={`ai-ready:${aiQuery.dataUpdatedAt}`} className="space-y-3">
                        <ExpandableDescription
                          key={`ai:${itemId(item)}:${aiQuery.data.model}:${aiQuery.dataUpdatedAt}`}
                          markdown={aiQuery.data.description}
                          animate
                        />
                        <div
                          className="retro-ai-block flex flex-wrap items-center justify-between gap-2 border-t border-line/60 pt-2.5 text-[11px] text-muted"
                          style={{ '--ai-step': 6 } as CSSProperties}
                        >
                          <span>
                            {t('desc.generatedByBefore')}
                            <strong className="font-mono font-medium text-ink">{aiQuery.data.model}</strong>
                            {t('desc.generatedByAfter')}
                          </span>
                          <button
                            type="button"
                            disabled={aiQuery.isFetching}
                            onClick={() => {
                              regenerate();
                            }}
                            className="retro-glass-interactive inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-[11px] font-medium text-ink transition-colors disabled:opacity-40"
                          >
                            <RotateCw size={12} className={aiQuery.isFetching ? 'animate-spin' : ''} aria-hidden="true" />
                            {t('desc.regenerate')}
                          </button>
                        </div>
                      </div>
                    ) : null}
                  </div>
                )}
              </SmoothHeight>
            </div>
          </section>
        </div>
        <GameMetadataPanel
          game={activeGame}
          source={source}
          consoleName={item.console}
          size={effectiveSize}
          downloads={item.downloads}
          hideSource={isGroupedMode}
          fileCount={effectiveDownloadsCount}
          detailsLoading={!detailsReady}
          filesLoading={loadingFiles}
        />
      </div>

      <ProviderStatusBar entries={providerStatuses} />

      {filesOpen && (
        <DownloadTable
          files={mergedDownloads}
          item={item}
          game={
            activeGame
              ? {
                  ...activeGame,
                  ...(aiQuery.data?.available
                    ? { ai_description: aiQuery.data.description, ai_model: aiQuery.data.model }
                    : {}),
                  ...(activeDominantRgb ? { accent_color: rgbToHex(activeDominantRgb) } : {}),
                }
              : activeGame
          }
          live={isGroupedMode ? variantQueries.some((q) => Boolean(q.data)) : sourceAvailable && (Boolean(result.data || streamed) && !result.isError)}
          onClose={() => setFilesOpen(false)}
          highlightedFileIndex={parsedFileIndex}
          loadingFiles={loadingFiles && !mergedDownloads?.length}
          providers={providerStatuses}
        />
      )}
    </div>
  );
}
