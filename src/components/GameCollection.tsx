import { memo, useEffect, useRef, type CSSProperties, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { ArrowDownToLine, ArrowUpRight, LayoutGrid, List, Monitor, Star } from 'lucide-react';
import { Link } from 'react-router-dom';
import { prefetchLaunchBoxMedia, prefetchManifestImages, scheduleHoverPrefetch } from '../api/images';
import { INSTALLED_GAMES_QUERY_KEY } from '../hooks/useInstalledGames';
import { formatNumber, gamePath, itemId, safeUrl } from '../lib/format';
import { shouldAnimate } from '../lib/animations';
import { pickThemeCoverUrl, prefetchCoverAccent } from '../lib/dominantColor';
import { useFlipList } from '../hooks/useFlipList';
import { useProviders } from '../hooks/useProviders';
import type { CatalogItem, InstalledGamesResponse, Source } from '../types/contracts';
import { useLibrary } from '../store/useLibrary';
import { useCatalogT } from '../i18n/catalog';
import { Artwork, iconButton } from './ui';

export function ViewToggle() {
  const t = useCatalogT();
  const view = useLibrary((s) => s.preferences.view);
  const set = useLibrary((s) => s.setPreferences);
  return <div className="retro-glass flex gap-1 rounded-xl border p-0.5 sm:p-1" aria-label={t('viewToggle.aria')}>
    <button aria-label={t('viewToggle.gridAria')} aria-pressed={view === 'grid'} className={`${iconButton} size-7 rounded-lg sm:size-8 ${view === 'grid' ? 'bg-accent/15 text-accent' : ''}`} onClick={() => set({ view: 'grid' })}><LayoutGrid size={14} /></button>
    <button aria-label={t('viewToggle.listAria')} aria-pressed={view === 'list'} className={`${iconButton} size-7 rounded-lg sm:size-8 ${view === 'list' ? 'bg-accent/15 text-accent' : ''}`} onClick={() => set({ view: 'list' })}><List size={15} /></button>
  </div>;
}

const ProviderBadge = memo(function ProviderBadge({
  providers,
  primarySource,
  sourceLabel,
  sourceUnavailable,
  list,
  denseMobile,
}: {
  providers: readonly Source[];
  primarySource: Source;
  sourceLabel: string;
  sourceUnavailable: boolean;
  list: boolean;
  denseMobile: boolean;
}) {
  const t = useCatalogT();
  const { getLabel, getThemeTokens } = useProviders();
  const animationsEnabled = useLibrary((s) => s.preferences.animationsEnabled);
  const initialProvidersRef = useRef<Set<Source>>(new Set(providers));
  const hasMountedRef = useRef(false);
  const prevCountRef = useRef<number>(providers.length);
  const badgeRef = useRef<HTMLSpanElement>(null);

  useEffect(() => {
    hasMountedRef.current = true;
    const prev = prevCountRef.current;
    prevCountRef.current = providers.length;
    if (providers.length <= prev || !badgeRef.current || typeof badgeRef.current.animate !== 'function') {
      return;
    }
    if (!shouldAnimate(animationsEnabled)) return;

    badgeRef.current.animate(
      [
        { borderColor: 'var(--retro-muted)', boxShadow: '0 0 0 2px color-mix(in srgb, var(--retro-muted) 28%, transparent)' },
        { boxShadow: '0 0 0 0 transparent' },
      ],
      { duration: 520, easing: 'ease-out' },
    );
  }, [providers.length, animationsEnabled]);

  const animateCount = hasMountedRef.current && providers.length > 1;
  const isGroupedMulti = providers.length > 1;
  const displaySourceLabel = sourceUnavailable ? t('gameCard.sourceUnavailable', { source: sourceLabel }) : sourceLabel;
  const groupProvidersTitle = isGroupedMulti
    ? providers.map((provider) => getLabel(provider)).join(' · ')
    : displaySourceLabel;

  const dots = (
    <span aria-hidden="true" className="inline-flex shrink-0 items-center -space-x-0.5">
      {providers.slice(0, 4).map((provider) => {
        const isAddedAfterMount = !initialProvidersRef.current.has(provider);
        return (
          <span
            key={provider}
            className={`size-1.5 rounded-full ring-1 ring-surface ${isAddedAfterMount ? 'retro-dot-in ' : ''}${
              sourceUnavailable && provider === primarySource ? 'bg-muted' : getThemeTokens(provider).dot
            }`}
          />
        );
      })}
    </span>
  );

  if (list) {
    return (
      <p title={groupProvidersTitle} className="mb-0.5 inline-flex items-center gap-1.5 text-[10px] font-medium text-muted">
        {dots}
        {isGroupedMulti ? (
          <span className="inline-flex items-center gap-1.5">
            <span
              ref={badgeRef}
              data-provider-count={providers.length}
              className="retro-glass-subtle inline-flex items-center rounded border px-1.5 py-0 text-[9px] font-semibold tabular-nums text-ink"
            >
              <span key={providers.length} className={animateCount ? 'retro-count-tick inline-block text-ink' : 'inline-block'}>
                {providers.length}
              </span>
            </span>
            <span>{groupProvidersTitle}</span>
          </span>
        ) : (
          <span>{displaySourceLabel}</span>
        )}
      </p>
    );
  }

  return (
    <span
      ref={badgeRef}
      title={groupProvidersTitle}
      data-provider-count={providers.length}
      className={`retro-glass-strong absolute inline-flex items-center gap-1 truncate rounded-md border font-medium text-ink transition-colors duration-200 ${
        denseMobile
          ? 'bottom-1 left-1 max-w-[calc(100%-0.5rem)] px-1 py-0.5 text-[8px] sm:bottom-2 sm:left-2 sm:max-w-[calc(100%-1rem)] sm:px-2 sm:text-[9px]'
          : 'bottom-1.5 left-1.5 max-w-[calc(100%-0.75rem)] px-1.5 py-0.5 text-[9px] sm:bottom-2 sm:left-2 sm:px-2'
      }`}
    >
      {dots}
      {isGroupedMulti ? (
        <span className="inline-flex items-baseline gap-1 truncate">
          <span
            key={providers.length}
            className={animateCount ? 'retro-count-tick inline-block font-semibold tabular-nums text-ink' : 'inline-block tabular-nums'}
          >
            {providers.length}
          </span>
          <span className="truncate">{t('gameCard.providersPlural')}</span>
        </span>
      ) : (
        <span className="truncate">{displaySourceLabel}</span>
      )}
    </span>
  );
});

export const GameCard = memo(function GameCard({ item, list = false, denseMobile = false, disableContentVisibility = false, stagger }: { item: CatalogItem; list?: boolean; denseMobile?: boolean; disableContentVisibility?: boolean; stagger?: number }) {
  const t = useCatalogT();
  const queryClient = useQueryClient();
  const cancelPrefetchRef = useRef<(() => void) | null>(null);
  useEffect(() => () => {
    cancelPrefetchRef.current?.();
  }, []);

  const { getLabel, isAvailable, isDiscovered } = useProviders();
  const isInstalled = Boolean(item.installedCode);
  const valid = isInstalled || Boolean(safeUrl(item.url));
  const targetPath = isInstalled ? `/library/game/${encodeURIComponent(item.installedCode!)}` : gamePath(item);
  const title = item.title || t('gameCard.titleUnavailable');
  const sourceLabel = getLabel(item.source);
  const sourceUnavailable = isDiscovered && !isAvailable(item.source);
  const distinctGroupProviders = item.groupedVariants?.length
    ? Array.from(new Set(item.groupedVariants.map((variant) => variant.provider)))
    : [item.source];
  const hasDownloads = item.downloads != null && Number.isFinite(item.downloads);
  const hasStars = item.starsRate != null && Number.isFinite(item.starsRate);
  const linkState = item.groupedVariants?.length
    ? { item, groupedVariants: item.groupedVariants, canonicalQuery: item.canonicalQuery, launchboxId: item.launchboxId ?? undefined }
    : item.launchboxId
      ? { item, canonicalQuery: item.canonicalQuery, launchboxId: item.launchboxId }
      : { item };
  const content = <>
    <div className="relative shrink-0 overflow-hidden rounded-xl">
      <Artwork src={item.icon} title={title} fit="contain" thumbWidth={list ? 160 : 360} className={`${list ? 'h-16 w-12 rounded-xl bg-black/30 p-1 sm:h-20 sm:w-16' : denseMobile ? 'aspect-[4/5] w-full rounded-lg bg-black/30 p-1.5 sm:rounded-xl sm:p-3' : 'aspect-[5/6] w-full rounded-xl bg-black/30 p-2 sm:aspect-[4/5] sm:p-3'} transition-transform duration-200 ease-out group-hover:scale-[1.04]`} />
      {!list && (
        <ProviderBadge
          providers={distinctGroupProviders}
          primarySource={item.source}
          sourceLabel={sourceLabel}
          sourceUnavailable={sourceUnavailable}
          list={false}
          denseMobile={denseMobile}
        />
      )}
    </div>
    <div className={list ? 'min-w-0 flex-1 py-0.5 pr-8' : denseMobile ? 'flex min-w-0 flex-1 flex-col px-0.5 pb-0.5 pt-1.5 sm:px-1 sm:pb-1 sm:pt-3' : 'flex min-w-0 flex-1 flex-col px-0.5 pb-0.5 pt-2 sm:px-1 sm:pb-1 sm:pt-3'}>
      {list && (
        <div className="flex flex-wrap items-center gap-1.5">
          <ProviderBadge
            providers={distinctGroupProviders}
            primarySource={item.source}
            sourceLabel={sourceLabel}
            sourceUnavailable={sourceUnavailable}
            list
            denseMobile={denseMobile}
          />
        </div>
      )}
      <div className="flex items-start gap-1 sm:gap-2">
        <h3 className={`line-clamp-2 min-w-0 flex-1 font-display font-semibold tracking-tight text-ink ${denseMobile ? 'text-[11px] leading-3.5 sm:text-sm sm:leading-5' : 'text-xs leading-4 sm:text-sm sm:leading-5'}`}>{title}</h3>
        {!list && valid && <ArrowUpRight size={14} aria-hidden className={`mt-0.5 shrink-0 text-muted transition-all duration-150 group-hover:-translate-y-0.5 group-hover:translate-x-0.5 group-hover:text-ink ${denseMobile ? 'hidden sm:block' : ''}`} />}
      </div>
      <div className={`mt-1 flex items-center gap-1 text-muted sm:mt-2 sm:gap-1.5 ${denseMobile ? 'text-[9px] sm:text-[11px]' : 'text-[10px] sm:text-[11px]'}`}><Monitor size={11} className="shrink-0" /><span className="truncate">{item.console || t('gameCard.consoleUnknown')}</span></div>
      <div className={`mt-auto ${denseMobile ? 'pt-2 sm:pt-3.5' : 'pt-2.5 sm:pt-3.5'} ${list ? 'min-[900px]:hidden' : ''}`}><div className={`flex flex-wrap items-center justify-between gap-1 border-t border-line/80 font-mono text-muted ${denseMobile ? 'pt-1.5 text-[9px] sm:pt-2.5 sm:text-[11px]' : 'pt-2 text-[10px] sm:pt-2.5 sm:text-[11px]'}`}><span className="truncate">{item.size || t('gameCard.sizeUnknown')}</span><span className="flex items-center gap-2">{hasStars && <span title={t('gameCard.launchboxRatingTitle')} className="inline-flex items-center gap-0.5 tabular-nums text-ink"><Star size={10} className="text-brand-gold" fill="currentColor" />{item.starsRate}</span>}{hasDownloads && <span title={t('gameCard.downloadsTitle')} className="flex items-center gap-1 tabular-nums"><ArrowDownToLine size={10} />{formatNumber(item.downloads)}</span>}</span></div></div>
      {!valid && <span className="mt-1 block text-[10px] text-muted">{t('gameCard.detailsUnavailable')}</span>}
    </div>
    {list && <div className="mr-10 hidden items-center gap-6 font-mono text-xs text-muted min-[900px]:flex sm:mr-12">{hasStars && <span title={t('gameCard.launchboxRatingTitle')} className="flex items-center gap-1 tabular-nums text-ink"><Star size={12} className="text-brand-gold" fill="currentColor" />{item.starsRate}</span>}<span className="w-20 text-right">{item.size || '—'}</span><span title={hasDownloads ? t('gameCard.downloadsTitle') : undefined} aria-hidden={!hasDownloads || undefined} className="flex w-20 items-center justify-end gap-1.5 tabular-nums">{hasDownloads && <><ArrowDownToLine size={13} />{formatNumber(item.downloads)}</>}</span></div>}
  </>;
  const colorCoverUrl = pickThemeCoverUrl(
    item.originalIcon,
    ...(item.groupedVariants ?? []).map((variant) => variant.icon),
    item.icon,
  );
  const handlePrefetchStart = () => {
    prefetchCoverAccent(colorCoverUrl);
    cancelPrefetchRef.current?.();
    cancelPrefetchRef.current = scheduleHoverPrefetch(() => {
      cancelPrefetchRef.current = null;
      if (item.installedCode) {
        const installed = queryClient.getQueryData<InstalledGamesResponse>(INSTALLED_GAMES_QUERY_KEY);
        const manifest = installed?.games.find((g) => g.code === item.installedCode);
        if (manifest) {
          prefetchManifestImages(manifest);
          return;
        }
      }
      prefetchLaunchBoxMedia({
        launchboxId: item.launchboxId,
        title: item.canonicalQuery || item.title,
        platform: item.console,
      });
    });
  };
  const handlePrefetchCancel = () => {
    cancelPrefetchRef.current?.();
    cancelPrefetchRef.current = null;
  };
  return <article
    style={stagger !== undefined ? ({ '--stagger': stagger } as CSSProperties) : undefined}
    className={`${stagger !== undefined ? 'retro-rise ' : ''}${disableContentVisibility ? '' : 'retro-cv-game '}retro-sheen retro-glass-interactive group relative min-w-0 overflow-hidden rounded-2xl border transition-all duration-250 ease-out ${denseMobile ? 'p-1.5 sm:p-2.5' : 'p-2 sm:p-2.5'} hover:border-muted/60 hover:shadow-xl hover:-translate-y-1.5 focus-within:border-muted/70 focus-within:scale-[1.01] ${list ? '' : 'h-full'}`}
  >
    <span aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 z-10 h-[2px] bg-muted/40 transition-colors duration-200 group-hover:bg-muted/75" />
    {valid ? <Link to={targetPath} state={linkState} aria-label={isInstalled ? t('gameCard.viewInstalledAria', { title }) : t('gameCard.viewOnSourceAria', { title, source: sourceLabel })} onMouseEnter={handlePrefetchStart} onFocus={handlePrefetchStart} onMouseLeave={handlePrefetchCancel} onBlur={handlePrefetchCancel} className={`rounded-lg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-muted ${list ? 'flex items-center gap-3 sm:gap-4' : 'flex h-full flex-col'}`}>{content}</Link> : <div aria-disabled="true" className={list ? 'flex items-center gap-3 sm:gap-4' : 'flex h-full flex-col'}>{content}</div>}
  </article>;
});

export const GameCollection = memo(function GameCollection({
  items,
  layout = 'default',
  trailingCard,
  animateLayout = false,
  resetKey = '',
}: {
  items: CatalogItem[];
  layout?: 'default' | 'paginated';
  trailingCard?: ReactNode;
  animateLayout?: boolean;
  resetKey?: string;
}) {
  const view = useLibrary((s) => s.preferences.view);
  const containerRef = useRef<HTMLDivElement>(null);
  const staggerByKeyRef = useRef<Map<string, number>>(new Map());
  const lastResetKeyRef = useRef<string>(resetKey);

  if (animateLayout && lastResetKeyRef.current !== resetKey) {
    staggerByKeyRef.current.clear();
    lastResetKeyRef.current = resetKey;
  }

  const paginatedCols = 'grid grid-cols-3 gap-2 sm:gap-3 lg:grid-cols-5';
  const defaultCols = 'grid grid-cols-2 gap-2.5 sm:gap-3.5 min-[900px]:grid-cols-3 min-[1100px]:grid-cols-4 min-[1280px]:grid-cols-5 min-[1600px]:grid-cols-6';

  let batchEnterIdx = 0;
  const seenKeys = new Map<string, number>();
  const keyedItems = items.map((item, i) => {
    const baseKey = item.groupKey || itemId(item);
    const count = (seenKeys.get(baseKey) ?? 0) + 1;
    seenKeys.set(baseKey, count);
    const stableKey = count === 1 ? baseKey : `${baseKey}#${count}`;
    let stagger = i;
    if (animateLayout) {
      if (!staggerByKeyRef.current.has(stableKey)) {
        staggerByKeyRef.current.set(stableKey, batchEnterIdx);
        batchEnterIdx += 1;
      }
      stagger = staggerByKeyRef.current.get(stableKey) ?? i;
    }
    return { item, stableKey, stagger };
  });

  useFlipList(
    containerRef,
    keyedItems.map((entry) => entry.stableKey),
    { enabled: animateLayout, resetKey },
  );

  const denseMobile = layout === 'paginated' && view !== 'list';

  const gridClass = view === 'list' ? 'space-y-2' : layout === 'paginated' ? paginatedCols : defaultCols;

  return (
    <div ref={containerRef} className={animateLayout ? `relative ${gridClass}` : gridClass}>
      {keyedItems.map(({ item, stableKey, stagger }) =>
        animateLayout ? (
          <div key={stableKey} data-flip-key={stableKey} className={view === 'list' ? undefined : 'h-full'}>
            <GameCard item={item} list={view === 'list'} denseMobile={denseMobile} disableContentVisibility stagger={stagger} />
          </div>
        ) : (
          <GameCard key={stableKey} item={item} list={view === 'list'} denseMobile={denseMobile} stagger={stagger} />
        ),
      )}
      {trailingCard}
    </div>
  );
});
