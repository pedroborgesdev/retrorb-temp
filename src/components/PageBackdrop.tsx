import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import { areAnimationsEnabled } from '../lib/animations';
import { useLibrary } from '../store/useLibrary';

export const BACKDROP_RELEASE_GRACE_MS = 180;
const CROSSFADE_MS = 550;
const EXIT_ONLY_MS = 420;

const DEFAULT_MASK =
  'linear-gradient(to bottom, black 0%, rgba(0, 0, 0, 0.78) 25%, rgba(0, 0, 0, 0.35) 100%, transparent 100%)';
const DEFAULT_SCRIM_CLASS = 'bg-gradient-to-b from-transparent via-canvas/25 to-canvas';
const DEFAULT_IMG_CLASS =
  'size-full scale-[1] object-cover object-center brightness-[1] saturate-[1]';

export interface PageBackdropSpec {
  src: string;
  logicalKey: string;
  darkOpacity: number;
  lightOpacity: number;
  scrimClassName: string;
  showScrim: boolean;
  imgClassName: string;
  onError?: () => void;
}

let activeOwner: symbol | null = null;
let activeSpec: PageBackdropSpec | null = null;
let releaseTimer: ReturnType<typeof setTimeout> | null = null;
const listeners = new Set<() => void>();

function notifyListeners(): void {
  listeners.forEach((listener) => listener());
}

function clearReleaseTimer(): void {
  if (releaseTimer !== null) {
    clearTimeout(releaseTimer);
    releaseTimer = null;
  }
}

export function registerPageBackdrop(ownerId: symbol, spec: PageBackdropSpec | null): void {
  clearReleaseTimer();
  activeOwner = ownerId;
  activeSpec = spec;
  notifyListeners();
}

export function releasePageBackdrop(ownerId: symbol): void {
  if (activeOwner !== ownerId) return;
  clearReleaseTimer();
  releaseTimer = setTimeout(() => {
    releaseTimer = null;
    if (activeOwner !== ownerId) return;
    activeOwner = null;
    activeSpec = null;
    notifyListeners();
  }, BACKDROP_RELEASE_GRACE_MS);
}

export function getActivePageBackdrop(): PageBackdropSpec | null {
  return activeSpec;
}

export function resetPageBackdropStoreForTests(): void {
  clearReleaseTimer();
  activeOwner = null;
  activeSpec = null;
  listeners.clear();
}

function subscribePageBackdrop(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function scheduleDoubleFrame(cb: () => void): () => void {
  if (typeof window === 'undefined' || typeof window.requestAnimationFrame !== 'function') {
    return () => {};
  }
  let raf2 = 0;
  const raf1 = window.requestAnimationFrame(() => {
    raf2 = window.requestAnimationFrame(cb);
  });
  return () => {
    window.cancelAnimationFrame(raf1);
    if (raf2) window.cancelAnimationFrame(raf2);
  };
}

function targetOpacityFor(spec: PageBackdropSpec, theme: 'dark' | 'light'): number {
  return theme === 'dark' ? spec.darkOpacity : spec.lightOpacity;
}

export function PageBackdrop({
  src,
  logicalKey,
  darkOpacity = 0.9,
  lightOpacity = 0.6,
  scrimClassName = DEFAULT_SCRIM_CLASS,
  showScrim,
  imgClassName = DEFAULT_IMG_CLASS,
  onError,
}: {
  src: string | null | undefined;
  logicalKey?: string | null;
  darkOpacity?: number;
  lightOpacity?: number;
  scrimClassName?: string;
  showScrim?: boolean;
  imgClassName?: string;
  onError?: () => void;
}) {
  const ownerRef = useRef<symbol | null>(null);
  if (ownerRef.current === null) {
    ownerRef.current = Symbol('page-backdrop');
  }
  const onErrorRef = useRef(onError);
  onErrorRef.current = onError;

  const trimmedSrc = typeof src === 'string' && src.trim() ? src.trim() : null;
  const resolvedLogicalKey =
    typeof logicalKey === 'string' && logicalKey.trim()
      ? logicalKey.trim()
      : (trimmedSrc ?? '');
  const resolvedShowScrim = showScrim ?? Boolean(trimmedSrc);

  useLayoutEffect(() => {
    const owner = ownerRef.current!;
    if (!trimmedSrc) {
      registerPageBackdrop(owner, null);
      return;
    }
    registerPageBackdrop(owner, {
      src: trimmedSrc,
      logicalKey: resolvedLogicalKey,
      darkOpacity,
      lightOpacity,
      scrimClassName,
      showScrim: resolvedShowScrim,
      imgClassName,
      onError: () => onErrorRef.current?.(),
    });
  }, [trimmedSrc, resolvedLogicalKey, darkOpacity, lightOpacity, scrimClassName, resolvedShowScrim, imgClassName]);

  useEffect(() => {
    const owner = ownerRef.current!;
    return () => {
      releasePageBackdrop(owner);
    };
  }, []);

  return null;
}

interface BackdropLayerState {
  spec: PageBackdropSpec;
  key: number;
  visible: boolean;
}

interface ExitingBackdropState {
  spec: PageBackdropSpec;
  key: number;
  fading: boolean;
  durationMs: number;
}

export function PageBackdropHost() {
  const spec = useSyncExternalStore(
    subscribePageBackdrop,
    getActivePageBackdrop,
    () => null,
  );
  const theme = useLibrary((s) => s.preferences.theme);
  const animationsEnabled = useLibrary((s) => s.preferences.animationsEnabled);
  const animate = areAnimationsEnabled(animationsEnabled);

  const keySeqRef = useRef(0);
  const preloadImgRef = useRef<HTMLImageElement>(null);
  const displayedRef = useRef<BackdropLayerState | null>(null);

  const [displayed, setDisplayed] = useState<BackdropLayerState | null>(null);
  const [exiting, setExiting] = useState<ExitingBackdropState | null>(null);
  const [failedSrc, setFailedSrc] = useState<string | null>(null);

  useEffect(() => {
    setFailedSrc((prev) => (prev === spec?.src ? prev : null));
  }, [spec?.src]);

  const activeSpecUsable = spec && spec.src !== failedSrc ? spec : null;

  const commitLoaded = useCallback(
    (nextSpec: PageBackdropSpec) => {
      const prev = displayedRef.current;
      const shouldAnimate = areAnimationsEnabled(useLibrary.getState().preferences.animationsEnabled);

      if (prev && prev.spec.src === nextSpec.src) {
        const updated: BackdropLayerState = { ...prev, spec: nextSpec };
        displayedRef.current = updated;
        setDisplayed(updated);
        return;
      }

      if (prev && shouldAnimate) {
        setExiting({
          spec: prev.spec,
          key: prev.key,
          fading: false,
          durationMs: CROSSFADE_MS,
        });
      } else if (!shouldAnimate) {
        setExiting(null);
      }

      const next: BackdropLayerState = {
        spec: nextSpec,
        key: ++keySeqRef.current,
        visible: !shouldAnimate,
      };
      displayedRef.current = next;
      setDisplayed(next);
    },
    [],
  );

  // Sync visual property changes on the same active image, or start exit when cleared.
  useEffect(() => {
    const prev = displayedRef.current;
    if (!activeSpecUsable) {
      if (!prev) return;
      displayedRef.current = null;
      setDisplayed(null);
      if (animate) {
        setExiting({
          spec: prev.spec,
          key: prev.key,
          fading: false,
          durationMs: EXIT_ONLY_MS,
        });
      } else {
        setExiting(null);
      }
      return;
    }

    if (prev && prev.spec.src === activeSpecUsable.src) {
      if (
        prev.spec.logicalKey !== activeSpecUsable.logicalKey ||
        prev.spec.darkOpacity !== activeSpecUsable.darkOpacity ||
        prev.spec.lightOpacity !== activeSpecUsable.lightOpacity ||
        prev.spec.scrimClassName !== activeSpecUsable.scrimClassName ||
        prev.spec.showScrim !== activeSpecUsable.showScrim ||
        prev.spec.imgClassName !== activeSpecUsable.imgClassName
      ) {
        const updated = { ...prev, spec: activeSpecUsable };
        displayedRef.current = updated;
        setDisplayed(updated);
      }
    }
  }, [activeSpecUsable, animate]);

  // If animations are disabled mid-transition, snap layers immediately.
  useEffect(() => {
    if (animate) return;
    setExiting(null);
    const cur = displayedRef.current;
    if (cur && !cur.visible) {
      const next = { ...cur, visible: true };
      displayedRef.current = next;
      setDisplayed(next);
    }
  }, [animate]);

  const needsPreload = Boolean(
    activeSpecUsable &&
      (!displayed ||
        activeSpecUsable.src !== displayed.spec.src),
  );

  // Handle already-cached preload images cleanly without waiting for an extra onLoad event.
  useLayoutEffect(() => {
    if (!needsPreload || !activeSpecUsable) return;
    const img = preloadImgRef.current;
    if (img && img.complete && img.naturalWidth > 0) {
      commitLoaded(activeSpecUsable);
    }
  }, [needsPreload, activeSpecUsable, commitLoaded]);

  // Animate entering layer and simultaneously start fading out the exiting layer on the same frame.
  useEffect(() => {
    if (!displayed || displayed.visible) return;
    return scheduleDoubleFrame(() => {
      const cur = displayedRef.current;
      if (cur && cur.key === displayed.key && !cur.visible) {
        const next = { ...cur, visible: true };
        displayedRef.current = next;
        setDisplayed(next);
      }
    });
  }, [displayed?.key, displayed?.visible]);

  useEffect(() => {
    if (!exiting) return;
    const cancelFrame = exiting.fading
      ? () => {}
      : scheduleDoubleFrame(() => {
          setExiting((curr) => (curr && curr.key === exiting.key ? { ...curr, fading: true } : curr));
        });
    const timerId = globalThis.setTimeout(() => {
      setExiting((curr) => (curr && curr.key === exiting.key ? null : curr));
    }, exiting.durationMs + 80);
    return () => {
      cancelFrame();
      globalThis.clearTimeout(timerId);
    };
  }, [exiting?.key, exiting?.fading, exiting?.durationMs]);

  const clearExitingKey = useCallback((key: number) => {
    setExiting((curr) => (curr && curr.key === key ? null : curr));
  }, []);

  if (!displayed && !exiting && !needsPreload) {
    return null;
  }

  const scrimSource = activeSpecUsable ?? displayed?.spec ?? exiting?.spec ?? null;
  const scrimVisible = Boolean(
    (displayed && displayed.visible && displayed.spec.showScrim) ||
      (exiting && !exiting.fading && exiting.spec.showScrim),
  );

  return (
    <div
      className="relative size-full"
      style={{
        maskImage: DEFAULT_MASK,
        WebkitMaskImage: DEFAULT_MASK,
      }}
    >
      {exiting && (
        <img
          key={`backdrop-exit-${exiting.key}`}
          src={exiting.spec.src}
          alt=""
          aria-hidden="true"
          onTransitionEnd={(event) => {
            if (event.propertyName === 'opacity') clearExitingKey(exiting.key);
          }}
          style={{
            opacity: exiting.fading ? 0 : targetOpacityFor(exiting.spec, theme),
            transition: animate
              ? `opacity ${exiting.durationMs}ms ${
                  exiting.durationMs === CROSSFADE_MS
                    ? 'cubic-bezier(0.4, 0, 0.6, 1)'
                    : 'ease-out'
                }`
              : 'none',
          }}
          className={`pointer-events-none absolute inset-0 z-0 ${exiting.spec.imgClassName}`}
        />
      )}

      {displayed && (
        <img
          key={`backdrop-show-${displayed.key}`}
          src={displayed.spec.src}
          alt=""
          aria-hidden="true"
          style={{
            opacity: displayed.visible ? targetOpacityFor(displayed.spec, theme) : 0,
            transition: animate
              ? `opacity ${CROSSFADE_MS}ms cubic-bezier(0.22, 1, 0.36, 1)`
              : 'none',
          }}
          className={`pointer-events-none absolute inset-0 z-10 ${displayed.spec.imgClassName}`}
        />
      )}

      {scrimSource && (
        <div
          aria-hidden="true"
          style={{
            opacity: scrimVisible ? 1 : 0,
            transition: animate ? `opacity ${EXIT_ONLY_MS}ms ease-out` : 'none',
          }}
          className={`pointer-events-none absolute inset-0 z-20 ${scrimSource.scrimClassName}`}
        />
      )}

      {needsPreload && activeSpecUsable && (
        <img
          ref={preloadImgRef}
          key={`backdrop-preload-${activeSpecUsable.src}`}
          src={activeSpecUsable.src}
          alt=""
          aria-hidden="true"
          loading="eager"
          decoding="async"
          referrerPolicy="no-referrer"
          onLoad={() => {
            setFailedSrc((prev) => (prev === activeSpecUsable.src ? null : prev));
            commitLoaded(activeSpecUsable);
          }}
          onError={() => {
            setFailedSrc(activeSpecUsable.src);
            activeSpecUsable.onError?.();
          }}
          style={{ opacity: 0 }}
          className={`pointer-events-none absolute inset-0 z-0 ${activeSpecUsable.imgClassName}`}
        />
      )}
    </div>
  );
}
