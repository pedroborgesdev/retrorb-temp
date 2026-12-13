import { AlertCircle, Gamepad2, LoaderCircle, X, type LucideIcon } from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { areAnimationsEnabled } from '../lib/animations';
import { safeUrl } from '../lib/format';
import { thumbUrl } from '../lib/imageProxy';
import { useCoreT } from '../i18n/core';
import { useTitlebarVisible } from './WindowChrome';

const buttonBase = 'inline-flex min-h-9 sm:min-h-10 items-center justify-center gap-1.5 sm:gap-2 rounded-[10px] border px-3 sm:px-4 py-1.5 sm:py-2 text-xs sm:text-[13px] font-medium transition-all duration-150 active:scale-[0.97] active:brightness-90 disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent';
export const button = `${buttonBase} retro-glass-interactive text-ink`;
export const primaryButton = `${buttonBase} border-transparent bg-accent text-on-accent hover:bg-accent/85`;
export const iconButton = 'inline-flex size-9 sm:size-10 shrink-0 items-center justify-center rounded-[10px] border border-transparent text-muted transition-all duration-150 hover:border-white/15 hover:bg-white/10 hover:text-ink active:scale-[0.95] active:bg-white/15 disabled:opacity-30 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent';
export const input = 'retro-glass-subtle min-h-9 sm:min-h-10 w-full rounded-[10px] border px-3 py-2 text-xs sm:text-sm text-ink transition-colors duration-150 placeholder:text-muted hover:border-muted/60 focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent disabled:opacity-40';

function scheduleFadeFrame(cb: () => void): () => void {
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

function useCrossfadeImageState(fadeOutMs: number) {
  const keySeqRef = useRef(0);
  const [displayed, setDisplayed] = useState<{ logicalKey: string; url: string; key: number; visible: boolean } | null>(null);
  const displayedRef = useRef<{ logicalKey: string; url: string; key: number; visible: boolean } | null>(null);
  const [exiting, setExiting] = useState<{ url: string; key: number; fading: boolean } | null>(null);

  const commitLoaded = useCallback((nextLogicalKey: string, nextUrl: string) => {
    if (!nextLogicalKey || !nextUrl) return;
    const prev = displayedRef.current;
    if (!prev) {
      const next = { logicalKey: nextLogicalKey, url: nextUrl, key: ++keySeqRef.current, visible: !areAnimationsEnabled() };
      displayedRef.current = next;
      setDisplayed(next);
      return;
    }
    if (prev.logicalKey === nextLogicalKey) {
      if (prev.url !== nextUrl) {
        const updated = { ...prev, url: nextUrl };
        displayedRef.current = updated;
        setDisplayed(updated);
      }
      return;
    }
    if (areAnimationsEnabled()) {
      setExiting({ url: prev.url, key: prev.key, fading: false });
    }
    const next = { logicalKey: nextLogicalKey, url: nextUrl, key: ++keySeqRef.current, visible: !areAnimationsEnabled() };
    displayedRef.current = next;
    setDisplayed(next);
  }, []);

  const clearDisplayed = useCallback(() => {
    const prev = displayedRef.current;
    if (!prev) return;
    displayedRef.current = null;
    setDisplayed(null);
    if (areAnimationsEnabled() && fadeOutMs > 0) {
      setExiting({ url: prev.url, key: prev.key, fading: false });
    }
  }, [fadeOutMs]);

  useEffect(() => {
    if (!displayed || displayed.visible) return;
    return scheduleFadeFrame(() => {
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
      : scheduleFadeFrame(() => {
          setExiting((curr) => (curr && curr.key === exiting.key ? { ...curr, fading: true } : curr));
        });
    const timeoutId = globalThis.setTimeout(() => {
      setExiting((curr) => (curr && curr.key === exiting.key ? null : curr));
    }, fadeOutMs + 80);
    return () => {
      cancelFrame();
      globalThis.clearTimeout(timeoutId);
    };
  }, [exiting?.key, exiting?.fading, fadeOutMs]);

  const clearExitingKey = useCallback((key: number) => {
    setExiting((curr) => (curr && curr.key === key ? null : curr));
  }, []);

  return { displayed, exiting, commitLoaded, clearDisplayed, clearExitingKey };
}

export function FadeImage({
  src,
  logicalKey,
  alt = '',
  className = '',
  imgClassName = '',
  targetOpacity = 1,
  fadeInMs = 450,
  fadeOutMs = 320,
  eager = false,
  onError,
}: {
  src: string | null | undefined;
  logicalKey?: string | null;
  alt?: string;
  className?: string;
  imgClassName?: string;
  targetOpacity?: number;
  fadeInMs?: number;
  fadeOutMs?: number;
  eager?: boolean;
  onError?: () => void;
}) {
  const imgRef = useRef<HTMLImageElement>(null);
  const { displayed, exiting, commitLoaded, clearDisplayed, clearExitingKey } = useCrossfadeImageState(fadeOutMs);
  const effectiveLogicalKey = logicalKey || src || '';

  useEffect(() => {
    if (!src) {
      clearDisplayed();
    }
  }, [src, clearDisplayed]);

  useEffect(() => {
    if (src && effectiveLogicalKey && imgRef.current?.complete && imgRef.current.naturalWidth > 0) {
      commitLoaded(effectiveLogicalKey, src);
    }
  }, [src, effectiveLogicalKey, commitLoaded]);

  const needsPreload =
    Boolean(src) &&
    (!displayed || effectiveLogicalKey !== displayed.logicalKey || src !== displayed.url);

  return (
    <div className={`relative ${className}`}>
      {exiting && (
        <img
          key={`exit-${exiting.key}`}
          src={exiting.url}
          alt=""
          aria-hidden="true"
          onTransitionEnd={(event) => {
            if (event.propertyName === 'opacity') clearExitingKey(exiting.key);
          }}
          style={{
            opacity: exiting.fading ? 0 : targetOpacity,
            transition: `opacity ${fadeOutMs}ms ease-out`,
          }}
          className={`pointer-events-none absolute inset-0 ${imgClassName}`}
        />
      )}
      {displayed && (
        <img
          key={`show-${displayed.key}`}
          src={displayed.url}
          alt={alt}
          style={{
            opacity: displayed.visible ? targetOpacity : 0,
            transition: `opacity ${fadeInMs}ms ease-out`,
          }}
          className={imgClassName}
        />
      )}
      {needsPreload && src && (
        <img
          ref={imgRef}
          key={`load-${src}`}
          src={src}
          alt={displayed ? '' : alt}
          aria-hidden={displayed ? 'true' : undefined}
          loading={eager ? 'eager' : 'lazy'}
          decoding="async"
          referrerPolicy="no-referrer"
          onLoad={() => commitLoaded(effectiveLogicalKey, src)}
          onError={onError}
          style={{ opacity: 0 }}
          className={displayed ? `pointer-events-none absolute inset-0 ${imgClassName}` : `pointer-events-none ${imgClassName}`}
        />
      )}
    </div>
  );
}

export function Artwork({
  src,
  resolvedSrc,
  deferLoad = false,
  title,
  className = '',
  imgClassName = '',
  fit = 'cover',
  thumbWidth = 360,
  eager = false,
  transparent = false,
  transition = 'fade',
  onError,
}: {
  src: string | null | undefined;
  resolvedSrc?: string | null;
  deferLoad?: boolean;
  title: string;
  className?: string;
  imgClassName?: string;
  fit?: 'cover' | 'contain';
  thumbWidth?: number;
  eager?: boolean;
  transparent?: boolean;
  transition?: 'fade' | 'reveal' | 'crossfade';
  onError?: () => void;
}) {
  const t = useCoreT();
  const directUrl = safeUrl(src);
  const proxiedUrl = thumbWidth > 0 ? thumbUrl(directUrl, thumbWidth) : directUrl;
  const [stage, setStage] = useState<'resolved' | 'proxy' | 'direct' | 'failed'>(() =>
    resolvedSrc ? 'resolved' : proxiedUrl ? 'proxy' : directUrl ? 'direct' : 'failed',
  );
  const [loaded, setLoaded] = useState(false);
  const [revealVisible, setRevealVisible] = useState(false);
  const imgRef = useRef<HTMLImageElement>(null);
  const { displayed, exiting, commitLoaded, clearDisplayed, clearExitingKey } = useCrossfadeImageState(320);

  const activeUrl =
    deferLoad && !resolvedSrc
      ? null
      : resolvedSrc && stage !== 'direct' && stage !== 'failed'
        ? resolvedSrc
        : stage === 'proxy'
          ? proxiedUrl
          : stage === 'direct'
            ? directUrl
            : null;

  const logicalSrc = directUrl || activeUrl || '';
  const fitClass = fit === 'contain' ? 'object-contain' : 'object-cover';

  const handleImgError = useCallback(() => {
    if (resolvedSrc && stage === 'resolved' && directUrl) {
      setStage('direct');
      setLoaded(false);
    } else if (stage === 'proxy' && directUrl && proxiedUrl !== directUrl) {
      setStage('direct');
      setLoaded(false);
    } else {
      setStage('failed');
      onError?.();
    }
  }, [resolvedSrc, stage, directUrl, proxiedUrl, onError]);

  useEffect(() => {
    setStage(resolvedSrc ? 'resolved' : proxiedUrl ? 'proxy' : directUrl ? 'direct' : 'failed');
    setLoaded(false);
  }, [src, resolvedSrc, proxiedUrl, directUrl]);

  useEffect(() => {
    if (transition !== 'crossfade') return;
    if (!directUrl || stage === 'failed') {
      clearDisplayed();
    }
  }, [transition, directUrl, stage, clearDisplayed]);

  useEffect(() => {
    if (!activeUrl) return;
    if (imgRef.current?.complete && imgRef.current.naturalWidth > 0) {
      if (transition === 'crossfade') {
        commitLoaded(logicalSrc, activeUrl);
      } else {
        setLoaded(true);
      }
    }
  }, [activeUrl, logicalSrc, transition, commitLoaded]);

  useEffect(() => {
    if (transition !== 'reveal') return;
    setRevealVisible(false);
  }, [transition, logicalSrc]);

  useEffect(() => {
    if (transition !== 'reveal' || !loaded) return;
    if (!areAnimationsEnabled()) {
      setRevealVisible(true);
      return;
    }
    return scheduleFadeFrame(() => setRevealVisible(true));
  }, [transition, loaded, logicalSrc]);

  if (transition === 'crossfade') {
    const canAttemptLoad = Boolean(activeUrl && stage !== 'failed' && (!deferLoad || resolvedSrc));
    const needsPreload =
      displayed !== null &&
      canAttemptLoad &&
      (logicalSrc !== displayed.logicalKey || activeUrl !== displayed.url);

    return (
      <div className={`relative flex items-center justify-center ${transparent ? 'bg-transparent' : 'overflow-hidden bg-hover'} ${className}`}>
        {exiting && (
          <img
            key={`exit-${exiting.key}`}
            src={exiting.url}
            alt=""
            aria-hidden="true"
            onTransitionEnd={(event) => {
              if (event.propertyName === 'opacity') clearExitingKey(exiting.key);
            }}
            style={{
              opacity: exiting.fading ? 0 : 1,
              transition: 'opacity 320ms ease-out',
            }}
            className={`pointer-events-none absolute inset-0 size-full ${fitClass} ${imgClassName}`}
          />
        )}
        {displayed ? (
          <>
            <img
              key={`show-${displayed.key}`}
              src={displayed.url}
              alt={title}
              style={{
                opacity: displayed.visible ? 1 : 0,
                transition: 'opacity 450ms ease-out',
              }}
              className={`size-full ${fitClass} ${imgClassName}`}
            />
            {needsPreload && activeUrl && (
              <img
                ref={imgRef}
                key={`load-${activeUrl}`}
                src={activeUrl}
                alt=""
                aria-hidden="true"
                loading={eager ? 'eager' : 'lazy'}
                decoding="async"
                referrerPolicy="no-referrer"
                onLoad={() => commitLoaded(logicalSrc, activeUrl)}
                onError={handleImgError}
                style={{ opacity: 0 }}
                className="pointer-events-none absolute inset-0 size-full"
              />
            )}
          </>
        ) : deferLoad && !resolvedSrc ? null : activeUrl && stage !== 'failed' ? (
          <img
            ref={imgRef}
            src={activeUrl}
            alt={title}
            loading={eager ? 'eager' : 'lazy'}
            decoding="async"
            referrerPolicy="no-referrer"
            onLoad={() => commitLoaded(logicalSrc, activeUrl)}
            onError={handleImgError}
            style={{ opacity: 0 }}
            className={`size-full ${fitClass} ${imgClassName}`}
          />
        ) : (
          <Gamepad2 className="size-9 text-muted/40" strokeWidth={1.25} aria-label={t('ui.imageUnavailable')} />
        )}
      </div>
    );
  }

  if (transition === 'reveal') {
    return (
      <div className={`relative flex items-center justify-center ${transparent ? 'bg-transparent' : 'overflow-hidden bg-hover'} ${className}`}>
        {deferLoad && !resolvedSrc ? null : activeUrl && stage !== 'failed' ? (
          <img
            ref={imgRef}
            key={logicalSrc}
            src={activeUrl}
            alt={title}
            loading={eager ? 'eager' : 'lazy'}
            decoding="async"
            referrerPolicy="no-referrer"
            onLoad={() => setLoaded(true)}
            onError={handleImgError}
            style={{
              opacity: revealVisible ? 1 : 0,
              transition: 'opacity 400ms ease-out',
            }}
            className={`size-full ${fitClass} ${imgClassName}`}
          />
        ) : (
          <Gamepad2 className="size-9 text-muted/40" strokeWidth={1.25} aria-label={t('ui.imageUnavailable')} />
        )}
      </div>
    );
  }

  return (
    <div className={`relative flex items-center justify-center ${transparent ? 'bg-transparent' : 'overflow-hidden bg-hover'} ${className}`}>
      {deferLoad && !resolvedSrc ? null : activeUrl && stage !== 'failed' ? (
        <img
          ref={imgRef}
          src={activeUrl}
          alt={title}
          loading={eager ? 'eager' : 'lazy'}
          decoding="async"
          referrerPolicy="no-referrer"
          onLoad={() => setLoaded(true)}
          onError={handleImgError}
          className={`size-full transition-opacity duration-200 ${loaded ? 'opacity-100' : 'opacity-0'} ${fitClass} ${imgClassName}`}
        />
      ) : (
        <Gamepad2 className="size-9 text-muted/40" strokeWidth={1.25} aria-label={t('ui.imageUnavailable')} />
      )}
    </div>
  );
}

export function EmptyState({ icon: Icon = Gamepad2, title, description, children }: { icon?: LucideIcon; title: string; description: string; children?: ReactNode }) {
  return <div className="retro-rise retro-lume-rim retro-glass relative isolate flex flex-col items-center overflow-hidden rounded-2xl border px-4 py-8 text-center shadow-lg sm:rounded-[20px] sm:px-6 sm:py-11">
    <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 h-[2px] bg-brand-orange" />
    <div aria-hidden="true" className="retro-lume-wash pointer-events-none absolute inset-0 -z-10" />
    <div aria-hidden="true" className="retro-grain pointer-events-none absolute inset-0 -z-10" />
    <div aria-hidden="true" className="retro-glass-subtle mb-3.5 rounded-2xl border p-3 text-accent shadow-sm sm:mb-4 sm:p-3.5"><Icon size={24} strokeWidth={1.5} /></div>
    <h2 className="font-display text-base font-medium tracking-tight text-ink sm:text-lg">{title}</h2><p className="mt-1.5 max-w-sm text-xs leading-5 text-muted sm:mt-2 sm:text-sm sm:leading-6">{description}</p>
    {children && <div className="mt-4 sm:mt-5">{children}</div>}
  </div>;
}

export function ErrorState({ message, retry, loading }: { message: string; retry: () => void; loading?: boolean }) {
  const t = useCoreT();
  return <div role="alert" className="retro-rise retro-glass flex flex-wrap items-center gap-3 rounded-2xl border border-danger/35 p-4 text-sm shadow-sm">
    <span aria-hidden="true" className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-danger/15 text-danger"><AlertCircle size={17} /></span><p className="min-w-0 flex-1 break-words text-muted">{message}</p>
    <button className={button} disabled={loading} onClick={retry}>{loading && <LoaderCircle size={13} className="animate-spin" />}{t('ui.retry')}</button>
  </div>;
}

export function LoadingState({ label, ariaLabel, compact = false }: { label?: string; ariaLabel?: string; compact?: boolean }) {
  const t = useCoreT();
  const resolvedLabel = label ?? t('ui.loading');
  return <div role="status" aria-label={ariaLabel ?? resolvedLabel} className={`retro-rise flex items-center justify-center text-xs text-muted ${compact ? 'py-6' : 'py-12'}`}>
    <div className="retro-glass-strong inline-flex items-center gap-3 rounded-xl border px-4 py-3">
      <LoaderCircle size={16} className="shrink-0 animate-spin text-accent" aria-hidden="true" />
      <span>{resolvedLabel}</span>
    </div>
  </div>;
}

export function Modal({ title, children, onClose, wide = false, fixedHeight = false }: { title: string; children: ReactNode; onClose: () => void; wide?: boolean; fixedHeight?: boolean }) {
  const t = useCoreT();
  const titlebarVisible = useTitlebarVisible();
  const dialog = useRef<HTMLDialogElement>(null);
  const restoreFocus = useRef(typeof document === 'undefined' ? null : document.activeElement as HTMLElement | null);
  const titleId = useId();
  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    return () => { element?.close(); if (restoreFocus.current?.isConnected) restoreFocus.current.focus(); };
  }, []);
  return <dialog ref={dialog} aria-labelledby={titleId} onCancel={onClose} onKeyDown={(event) => {
    if (event.key !== 'Tab') return;
    const controls = [...event.currentTarget.querySelectorAll<HTMLElement>('a[href],button,input,select,textarea,[tabindex="0"]')].filter(element => !element.matches(':disabled') && element.tabIndex >= 0 && element.getClientRects().length > 0);
    const first = controls[0];
    const last = controls.at(-1);
    if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
    else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
  }} onClick={(event) => { if (event.target === event.currentTarget) onClose(); }} className={`retro-modal retro-glass-strong fixed inset-0 m-auto w-[calc(100%-2rem)] ${titlebarVisible ? 'retro-modal-desktop top-9 max-h-[calc(100dvh-4.25rem)]' : 'max-h-[90dvh]'} ${fixedHeight ? 'h-[min(720px,90dvh)] overflow-hidden' : 'overflow-y-auto'} rounded-[18px] border p-0 text-ink shadow-xl backdrop:bg-black/80 ${wide ? 'max-w-5xl' : 'max-w-lg'}`}>
    <div className={fixedHeight ? 'flex h-full min-h-0 flex-col' : undefined}>
    <div aria-hidden="true" className="h-[2px] w-full shrink-0 bg-brand-orange" />
    <div className="flex shrink-0 items-center justify-between gap-3 border-b border-white/10 bg-black/20 px-5 py-3.5"><h2 id={titleId} className="font-display text-base font-medium tracking-tight">{title}</h2><button data-modal-close className={iconButton} aria-label={t('ui.close')} onClick={onClose}><X size={17} /></button></div>
    <div className={fixedHeight ? 'min-h-0 flex-1 overflow-hidden p-3 sm:p-5' : 'p-5'}>{children}</div>
    </div>
  </dialog>;
}
