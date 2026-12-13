import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
  type WheelEvent as ReactWheelEvent,
} from 'react';
import { ArrowRight, ArrowUpRight, ChevronLeft, ChevronRight, Gamepad2 } from 'lucide-react';
import { Link } from 'react-router-dom';
import { useImageBundle } from '../hooks/useImageBundle';
import { useLocale } from '../i18n';
import { useCatalogT } from '../i18n/catalog';
import { getCssZoomFactor } from '../lib/viewportScale';
import type { ConsoleEntry } from '../types/contracts';
import { Artwork, LoadingState } from './ui';

export type ConsoleBrandId = 'playstation' | 'nintendo' | 'sega' | 'xbox' | 'atari';

const BRAND_FILTERS: Array<{ id: ConsoleBrandId; label: string; pattern: RegExp }> = [
  { id: 'playstation', label: 'PlayStation', pattern: /playstation|\bps[1-5]?\b|psp|ps\s?vita/i },
  { id: 'nintendo', label: 'Nintendo', pattern: /nintendo|game\s?boy|famicom|\bwii\b|\bnes\b|\bsnes\b|gamecube|\bnds\b|\b3ds\b|\bgba\b/i },
  { id: 'sega', label: 'Sega', pattern: /sega|mega\s?drive|genesis|dreamcast|saturn|master\s?system|game\s?gear/i },
  { id: 'xbox', label: 'Xbox', pattern: /xbox/i },
  { id: 'atari', label: 'Atari', pattern: /atari/i },
];

const FEATURED_CONSOLE_NAMES = [
  'PlayStation 2',
  'Nintendo DS',
  'Game Boy Advance',
  'Super Nintendo Entertainment System',
  'PlayStation',
  'Nintendo 64',
  'PlayStation Portable',
  'Sega Genesis / Mega Drive',
  'Nintendo GameCube',
  'PlayStation 3',
  'Nintendo Wii',
  'Sega Dreamcast',
];

const AUTO_DRIFT_PX_PER_SEC = 24;
const STEP_DELTA_PX = 360;

export function matchesConsoleBrand(
  entry: Pick<ConsoleEntry, 'name' | 'correlative_names'>,
  brandId: ConsoleBrandId,
): boolean {
  const def = BRAND_FILTERS.find((item) => item.id === brandId);
  if (!def) return false;
  return def.pattern.test(entry.name) || entry.correlative_names.some((name) => def.pattern.test(name));
}

function compareConsoleEntries(a: ConsoleEntry, b: ConsoleEntry, locale: string): number {
  const rankA = FEATURED_CONSOLE_NAMES.indexOf(a.name);
  const rankB = FEATURED_CONSOLE_NAMES.indexOf(b.name);
  const normA = rankA < 0 ? FEATURED_CONSOLE_NAMES.length : rankA;
  const normB = rankB < 0 ? FEATURED_CONSOLE_NAMES.length : rankB;
  const hasImgA = Boolean(a.image?.trim());
  const hasImgB = Boolean(b.image?.trim());
  return normA - normB || Number(hasImgB) - Number(hasImgA) || a.name.localeCompare(b.name, locale);
}

function ShowcaseCard({
  entry,
  resolvedImage,
  stagger,
  animationsEnabled,
  decorativeClone = false,
}: {
  entry: ConsoleEntry;
  resolvedImage: string | null;
  stagger: number;
  animationsEnabled: boolean;
  decorativeClone?: boolean;
}) {
  const t = useCatalogT();
  const image = entry.image?.trim();
  const route = `/explore?${new URLSearchParams({ console: entry.name })}`;

  return (
    <Link
      to={route}
      draggable={false}
      aria-label={decorativeClone ? undefined : entry.name}
      aria-hidden={decorativeClone || undefined}
      tabIndex={decorativeClone ? -1 : undefined}
      style={!decorativeClone && animationsEnabled ? ({ '--stagger': Math.min(stagger, 8) } as CSSProperties) : undefined}
      className={`${!decorativeClone && animationsEnabled ? 'retro-rise ' : ''}retro-sheen retro-glass-interactive group relative isolate flex h-[136px] w-[136px] shrink-0 snap-start flex-col overflow-hidden rounded-2xl border text-ink shadow-sm transition-all duration-200 ease-out hover:-translate-y-1 hover:border-accent/55 hover:shadow-lg active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:h-[168px] sm:w-[162px]`}
    >
      <span
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 z-10 h-[2px] bg-line/70 transition-colors duration-200 group-hover:bg-accent/70 group-focus-visible:bg-accent/70"
      />
      <div className="relative flex min-h-0 flex-1 items-center justify-center p-2.5 sm:p-4">
        {image ? (
          <Artwork
            src={image}
            resolvedSrc={resolvedImage}
            title={entry.name}
            fit="contain"
            transparent
            thumbWidth={360}
            className="size-full"
            imgClassName="transition-[opacity,transform] duration-200 ease-out group-hover:scale-108"
          />
        ) : (
          <span
            role={decorativeClone ? undefined : 'img'}
            aria-label={decorativeClone ? undefined : t('consoleCard.imageUnavailableAria', { name: entry.name })}
            className="relative"
          >
            <Gamepad2 aria-hidden size={40} strokeWidth={1.1} className="text-muted/55 transition-transform duration-200 group-hover:scale-108 sm:size-12" />
          </span>
        )}
      </div>
      <div className="flex min-h-10 items-center justify-between gap-2 border-t border-white/10 bg-black/25 px-2.5 py-1.5 sm:min-h-11 sm:px-3.5 sm:py-2">
        <h3 className="line-clamp-2 min-w-0 font-display text-[11px] font-semibold leading-3.5 tracking-tight text-ink sm:text-xs sm:leading-4">
          {entry.name}
        </h3>
        <ArrowUpRight
          aria-hidden
          size={13}
          className="shrink-0 text-muted transition-all duration-150 group-hover:-translate-y-0.5 group-hover:translate-x-0.5 group-hover:text-accent"
        />
      </div>
    </Link>
  );
}

export function ConsoleShowcase({
  consoles,
  isPending,
  animationsEnabled,
  onInitialImagesReady,
}: {
  consoles: ConsoleEntry[];
  isPending: boolean;
  animationsEnabled: boolean;
  onInitialImagesReady?: (ready: boolean) => void;
}) {
  const t = useCatalogT();
  const locale = useLocale();
  const [activeBrand, setActiveBrand] = useState<'featured' | ConsoleBrandId>('featured');
  const [canLoop, setCanLoop] = useState(false);
  const [canManualScroll, setCanManualScroll] = useState(false);

  const viewportRef = useRef<HTMLDivElement | null>(null);
  const trackRef = useRef<HTMLDivElement | null>(null);
  const firstSetRef = useRef<HTMLDivElement | null>(null);

  const loopWidthRef = useRef(0);
  const offsetRef = useRef(0);
  const velocityRef = useRef(0);
  const nudgeRef = useRef(0);
  const hoveredRef = useRef(false);
  const focusWithinRef = useRef(false);
  const draggingRef = useRef(false);
  const pointerStateRef = useRef<{
    active: boolean;
    pointerId: number;
    startX: number;
    lastX: number;
    moved: boolean;
  }>({ active: false, pointerId: -1, startX: 0, lastX: 0, moved: false });
  const suppressClickRef = useRef(false);

  const brandTabs = useMemo(() => {
    const present = BRAND_FILTERS.filter((def) =>
      consoles.some((entry) => matchesConsoleBrand(entry, def.id)),
    );
    return [
      { id: 'featured' as const, label: t('home.consolesSection.filterAll') },
      ...present.map((def) => ({ id: def.id, label: def.label })),
    ];
  }, [consoles, t]);

  useEffect(() => {
    if (activeBrand !== 'featured' && !brandTabs.some((tab) => tab.id === activeBrand)) {
      setActiveBrand('featured');
    }
  }, [activeBrand, brandTabs]);

  const visibleConsoles = useMemo(() => {
    if (!consoles.length) return [];
    const sorted = [...consoles].sort((a, b) => compareConsoleEntries(a, b, locale));
    if (activeBrand === 'featured') {
      return sorted.slice(0, 12);
    }
    return sorted.filter((entry) => matchesConsoleBrand(entry, activeBrand));
  }, [consoles, activeBrand, locale]);

  const bundleRequests = useMemo(
    () =>
      visibleConsoles
        .slice(0, 16)
        .flatMap((entry) => (entry.image?.trim() ? [{ url: entry.image.trim(), width: 360 }] : [])),
    [visibleConsoles],
  );
  const consoleLogoBundle = useImageBundle(bundleRequests);
  const initialImagesReady = !isPending && bundleRequests.every((item) => !consoleLogoBundle.get(item.url, item.width).pending);
  useEffect(() => {
    onInitialImagesReady?.(initialImagesReady);
  }, [initialImagesReady, onInitialImagesReady]);

  const measureOverflow = useCallback(() => {
    const viewport = viewportRef.current;
    const firstSet = firstSetRef.current;
    if (!viewport || !firstSet) {
      loopWidthRef.current = 0;
      setCanLoop(false);
      setCanManualScroll(false);
      return;
    }
    const viewportWidth = viewport.clientWidth;
    const setWidth = firstSet.offsetWidth;
    loopWidthRef.current = setWidth;
    const overflows = setWidth > viewportWidth + 12;
    setCanManualScroll(overflows);
    setCanLoop(animationsEnabled && visibleConsoles.length >= 4 && overflows);
  }, [animationsEnabled, visibleConsoles.length]);

  useLayoutEffect(() => {
    offsetRef.current = 0;
    velocityRef.current = 0;
    nudgeRef.current = 0;
    if (trackRef.current) {
      trackRef.current.style.transform = '';
    }
    if (viewportRef.current) {
      viewportRef.current.scrollLeft = 0;
    }
    measureOverflow();
  }, [activeBrand, visibleConsoles.length, measureOverflow]);

  useEffect(() => {
    const viewport = viewportRef.current;
    const firstSet = firstSetRef.current;
    if (!viewport || !firstSet || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => measureOverflow());
    observer.observe(viewport);
    observer.observe(firstSet);
    return () => observer.disconnect();
  }, [measureOverflow]);

  useEffect(() => {
    if (!canLoop || !animationsEnabled || typeof window === 'undefined') {
      if (trackRef.current) {
        trackRef.current.style.transform = '';
      }
      return;
    }

    let rafId = 0;
    let lastTs = performance.now();

    const finishGlobalPointer = () => {
      const state = pointerStateRef.current;
      if (!state.active && !draggingRef.current) return;
      const hadMove = state.moved;
      state.active = false;
      draggingRef.current = false;
      if (hadMove) {
        window.setTimeout(() => {
          suppressClickRef.current = false;
        }, 0);
      } else {
        suppressClickRef.current = false;
      }
    };

    const handleWindowBlur = () => {
      hoveredRef.current = false;
      focusWithinRef.current = false;
      finishGlobalPointer();
    };

    window.addEventListener('pointerup', finishGlobalPointer);
    window.addEventListener('pointercancel', finishGlobalPointer);
    window.addEventListener('blur', handleWindowBlur);

    const tick = (now: number) => {
      const dt = Math.min(0.05, Math.max(0, (now - lastTs) / 1000));
      lastTs = now;

      const loopWidth = loopWidthRef.current;
      const track = trackRef.current;
      if (loopWidth > 0 && track) {
        const paused = hoveredRef.current || focusWithinRef.current || draggingRef.current || document.hidden;
        const targetVelocity = paused ? 0 : AUTO_DRIFT_PX_PER_SEC;
        const rate = paused ? 9 : 12;
        velocityRef.current += (targetVelocity - velocityRef.current) * Math.min(1, dt * rate);
        offsetRef.current += velocityRef.current * dt;

        if (Math.abs(nudgeRef.current) > 0.25) {
          const step = nudgeRef.current * Math.min(1, dt * 11);
          offsetRef.current += step;
          nudgeRef.current -= step;
        } else if (nudgeRef.current !== 0) {
          offsetRef.current += nudgeRef.current;
          nudgeRef.current = 0;
        }

        offsetRef.current = ((offsetRef.current % loopWidth) + loopWidth) % loopWidth;
        track.style.transform = `translate3d(${-offsetRef.current.toFixed(2)}px, 0, 0)`;
      }

      rafId = window.requestAnimationFrame(tick);
    };

    rafId = window.requestAnimationFrame(tick);
    return () => {
      window.cancelAnimationFrame(rafId);
      window.removeEventListener('pointerup', finishGlobalPointer);
      window.removeEventListener('pointercancel', finishGlobalPointer);
      window.removeEventListener('blur', handleWindowBlur);
    };
  }, [canLoop, animationsEnabled]);

  const handleStep = (delta: number) => {
    if (canLoop) {
      nudgeRef.current += delta;
      return;
    }
    const viewport = viewportRef.current;
    if (!viewport) return;
    viewport.scrollBy({
      left: delta,
      behavior: animationsEnabled ? 'smooth' : 'auto',
    });
  };

  const handleWheel = (event: ReactWheelEvent<HTMLDivElement>) => {
    if (!canLoop) return;
    const isHorizontalIntent = Math.abs(event.deltaX) > Math.abs(event.deltaY) || event.shiftKey;
    if (!isHorizontalIntent) return;
    const delta = Math.abs(event.deltaX) > Math.abs(event.deltaY) ? event.deltaX : event.deltaY;
    if (!delta) return;
    event.preventDefault();
    nudgeRef.current += delta;
  };

  const handlePointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (!canLoop || event.button !== 0) return;
    focusWithinRef.current = false;
    pointerStateRef.current = {
      active: true,
      pointerId: event.pointerId,
      startX: event.clientX,
      lastX: event.clientX,
      moved: false,
    };
  };

  const handlePointerMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const state = pointerStateRef.current;
    if (!canLoop || !state.active || state.pointerId !== event.pointerId) return;
    const dx = (event.clientX - state.lastX) / getCssZoomFactor();
    state.lastX = event.clientX;
    if (!state.moved && Math.abs(event.clientX - state.startX) > 6) {
      state.moved = true;
      draggingRef.current = true;
      suppressClickRef.current = true;
    }
    if (state.moved) {
      const loopWidth = loopWidthRef.current;
      if (loopWidth > 0 && trackRef.current) {
        offsetRef.current = (((offsetRef.current - dx) % loopWidth) + loopWidth) % loopWidth;
        trackRef.current.style.transform = `translate3d(${-offsetRef.current.toFixed(2)}px, 0, 0)`;
      }
    }
  };

  const endPointerDrag = (event: ReactPointerEvent<HTMLDivElement>) => {
    const state = pointerStateRef.current;
    if (!state.active || state.pointerId !== event.pointerId) return;
    state.active = false;
    draggingRef.current = false;
    if (state.moved && typeof window !== 'undefined') {
      window.setTimeout(() => {
        suppressClickRef.current = false;
      }, 0);
    } else {
      suppressClickRef.current = false;
    }
  };

  const handleClickCapture = (event: ReactMouseEvent<HTMLDivElement>) => {
    if (suppressClickRef.current) {
      event.preventDefault();
      event.stopPropagation();
      suppressClickRef.current = false;
    }
  };

  const showControls = canLoop || canManualScroll;

  const renderCardList = (clone: boolean) => (
    <div
      ref={clone ? undefined : firstSetRef}
      aria-hidden={clone || undefined}
      className={`flex shrink-0 gap-2.5 py-1 sm:gap-3.5 ${canLoop ? 'pr-2.5 sm:pr-3.5' : ''}`}
    >
      {visibleConsoles.map((entry, index) => (
        <ShowcaseCard
          key={`${clone ? 'clone' : 'main'}-${activeBrand}-${entry.name}`}
          entry={entry}
          resolvedImage={consoleLogoBundle.get(entry.image, 360).src}
          stagger={index}
          animationsEnabled={animationsEnabled}
          decorativeClone={clone}
        />
      ))}
    </div>
  );

  return (
    <section
      aria-label={t('home.consolesSection.title')}
      className="space-y-2.5 sm:space-y-3.5"
    >
      <div className="space-y-2.5 sm:space-y-3">
        <div className="retro-glass-strong flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3 py-2 sm:gap-3">
          <div>
            <h2 className="font-display text-sm font-semibold tracking-tight text-ink sm:text-base">
              {t('home.consolesSection.title')}
            </h2>
            <p className="mt-0.5 text-[11px] text-ink/75 sm:text-xs">
              {t('home.consolesSection.description')}
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-1.5 sm:gap-2">
            {consoles.length > 0 && (
              <span className="retro-glass-subtle inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[10px] font-medium text-muted sm:px-3 sm:text-[11px]">
                <span aria-hidden="true" className="size-1.5 rounded-full bg-accent" />
                <strong className="font-mono font-semibold tabular-nums text-ink">{consoles.length}</strong>
                <span className="hidden sm:inline">
                  {consoles.length === 1
                    ? t('home.consolesSection.platformSingular')
                    : t('home.consolesSection.platformPlural')}
                </span>
              </span>
            )}

            {showControls && (
              <div className="hidden items-center gap-1 sm:flex">
                <button
                  type="button"
                  aria-label={t('home.consolesSection.prevAria')}
                  onClick={() => handleStep(-STEP_DELTA_PX)}
                  className="retro-glass-interactive inline-flex size-7 items-center justify-center rounded-lg border text-muted transition-colors hover:text-ink active:scale-95 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:size-8"
                >
                  <ChevronLeft size={14} />
                </button>
                <button
                  type="button"
                  aria-label={t('home.consolesSection.nextAria')}
                  onClick={() => handleStep(STEP_DELTA_PX)}
                  className="retro-glass-interactive inline-flex size-7 items-center justify-center rounded-lg border text-muted transition-colors hover:text-ink active:scale-95 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:size-8"
                >
                  <ChevronRight size={14} />
                </button>
              </div>
            )}

            <Link
              to="/consoles"
              className="retro-glass-interactive inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium text-muted transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-accent"
            >
              <span>{t('home.consolesSection.viewAll')}</span>
              <ArrowRight size={13} />
            </Link>
          </div>
        </div>

        {consoles.length > 0 && brandTabs.length > 1 && (
          <div
            role="group"
            aria-label={t('home.consolesSection.brandFilterAria')}
            className="retro-no-scrollbar flex items-center gap-1.5 overflow-x-auto pb-0.5"
          >
            {brandTabs.map((tab) => {
              const active = activeBrand === tab.id;
              return (
                <button
                  key={tab.id}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setActiveBrand(tab.id)}
                  className={`shrink-0 rounded-lg border px-2.5 py-1 text-[11px] font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
                    active
                      ? 'retro-glass border-accent/45 bg-accent/18 text-ink shadow-xs'
                      : 'retro-glass-interactive text-muted hover:text-ink'
                  }`}
                >
                  {tab.label}
                </button>
              );
            })}
          </div>
        )}
      </div>

      {consoles.length > 0 ? (
        <div
          key={activeBrand}
          ref={viewportRef}
          data-console-shelf
          role="group"
          aria-label={t('home.consolesSection.shelfLabel')}
          onDragStart={(event) => event.preventDefault()}
          onMouseEnter={() => {
            hoveredRef.current = true;
          }}
          onMouseLeave={(event) => {
            hoveredRef.current = false;
            if ((event.buttons & 1) === 0) {
              pointerStateRef.current.active = false;
              draggingRef.current = false;
            }
          }}
          onFocusCapture={(event) => {
            if (event.target instanceof HTMLElement && event.target.matches(':focus-visible')) {
              focusWithinRef.current = true;
            }
          }}
          onBlurCapture={(event) => {
            if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
              focusWithinRef.current = false;
            }
          }}
          onWheel={handleWheel}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={endPointerDrag}
          onPointerCancel={endPointerDrag}
          onClickCapture={handleClickCapture}
          className={`retro-no-scrollbar relative p-0.5 sm:p-1 ${
            canLoop
              ? 'cursor-grab overflow-hidden active:cursor-grabbing select-none'
              : 'overflow-x-auto snap-x snap-mandatory overscroll-x-contain'
          }`}
        >
          <div ref={trackRef} className="flex w-max items-stretch">
            {renderCardList(false)}
            {canLoop && renderCardList(true)}
          </div>
        </div>
      ) : isPending ? (
        <LoadingState compact label={t('home.consolesSection.loading')} />
      ) : (
        <Link
          to="/consoles"
          className="retro-glass-interactive flex items-center justify-between rounded-2xl border p-4 text-xs text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-accent sm:p-5 sm:text-sm"
        >
          <span>{t('home.consolesSection.fallback')}</span>
          <ArrowRight size={16} />
        </Link>
      )}
    </section>
  );
}
