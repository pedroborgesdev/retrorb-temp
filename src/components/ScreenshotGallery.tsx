import { useCallback, useEffect, useRef, useState, type CSSProperties } from 'react';
import { ChevronLeft, ChevronRight, Expand } from 'lucide-react';
import { Artwork, button, iconButton, Modal } from './ui';
import { safeUrl } from '../lib/format';

export function ScreenshotGallery({
  images,
  resolveImage,
}: {
  images: string[] | null;
  resolveImage?: (url: string) => { src: string | null; pending: boolean; failed: boolean };
}) {
  const available = (images || []).filter((image) => safeUrl(image));
  const [active, setActive] = useState<number | null>(null);
  const trackRef = useRef<HTMLDivElement | null>(null);
  const [canScrollLeft, setCanScrollLeft] = useState(false);
  const [canScrollRight, setCanScrollRight] = useState(available.length > 1);

  const syncScrollState = useCallback(() => {
    const el = trackRef.current;
    if (!el) return;
    setCanScrollLeft(el.scrollLeft > 4);
    setCanScrollRight(el.scrollLeft + el.clientWidth < el.scrollWidth - 4);
  }, []);

  useEffect(() => {
    const el = trackRef.current;
    if (!el) return;
    syncScrollState();
    el.addEventListener('scroll', syncScrollState, { passive: true });
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(syncScrollState);
      observer.observe(el);
    }
    window.addEventListener('resize', syncScrollState);
    return () => {
      el.removeEventListener('scroll', syncScrollState);
      observer?.disconnect();
      window.removeEventListener('resize', syncScrollState);
    };
  }, [available.length, syncScrollState]);

  useEffect(() => {
    if (active === null) return;
    const handler = (event: KeyboardEvent) => {
      if (event.key === 'ArrowLeft') { event.preventDefault(); setActive((value) => ((value ?? 0) - 1 + available.length) % available.length); }
      if (event.key === 'ArrowRight') { event.preventDefault(); setActive((value) => ((value ?? 0) + 1) % available.length); }
    };
    window.addEventListener('keydown', handler); return () => window.removeEventListener('keydown', handler);
  }, [active, available.length]);

  if (!available.length) return null;

  const scrollByStep = (direction: -1 | 1) => {
    const el = trackRef.current;
    if (!el) return;
    const step = Math.max(240, Math.round(el.clientWidth * 0.78));
    el.scrollBy({ left: direction * step, behavior: 'smooth' });
  };

  return (
    <section className="retro-rise rounded-2xl border border-line bg-surface p-4 shadow-sm sm:p-5">
      <div className="mb-3 flex items-center justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <h2 className="font-display text-sm font-semibold tracking-tight text-ink sm:text-base">Capturas de tela</h2>
          <span className="rounded-full border border-line bg-inset/80 px-2.5 py-0.5 font-mono text-[11px] font-medium tabular-nums text-muted">
            {available.length} {available.length === 1 ? 'imagem' : 'imagens'}
          </span>
        </div>
        {available.length > 1 && (
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              aria-label="Capturas anteriores"
              onClick={() => scrollByStep(-1)}
              disabled={!canScrollLeft}
              className={`${iconButton} h-8 w-8 rounded-lg disabled:pointer-events-none disabled:opacity-40`}
            >
              <ChevronLeft size={16} />
            </button>
            <button
              type="button"
              aria-label="Próximas capturas"
              onClick={() => scrollByStep(1)}
              disabled={!canScrollRight}
              className={`${iconButton} h-8 w-8 rounded-lg disabled:pointer-events-none disabled:opacity-40`}
            >
              <ChevronRight size={16} />
            </button>
          </div>
        )}
      </div>
      <div className="relative">
        {available.length > 1 && canScrollLeft && (
          <button
            type="button"
            tabIndex={-1}
            aria-hidden="true"
            onClick={() => scrollByStep(-1)}
            className="hidden sm:flex absolute left-2 top-1/2 z-10 h-9 w-9 -translate-y-1/2 items-center justify-center rounded-full border border-line bg-surface/90 text-ink shadow-md backdrop-blur-sm transition hover:border-brand-orange/60 hover:bg-surface"
          >
            <ChevronLeft size={18} />
          </button>
        )}
        <div
          ref={trackRef}
          className="flex flex-nowrap snap-x snap-mandatory gap-3 overflow-x-auto scroll-smooth pb-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        >
          {available.map((url, i) => {
            const bundled = resolveImage?.(url);
            return (
              <button
                key={`${url}:${i}`}
                type="button"
                aria-label={`Ampliar imagem ${i + 1}`}
                onClick={() => setActive(i)}
                style={{ '--stagger': i } as CSSProperties}
                className={`retro-rise group relative shrink-0 snap-start overflow-hidden rounded-xl border border-line bg-inset/60 p-1 transition-all duration-200 ease-out active:scale-[0.98] hover:-translate-y-0.5 hover:border-brand-orange/60 hover:shadow-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
                  available.length === 1 ? 'w-full max-w-xl' : 'w-[80%] sm:w-[48%] lg:w-[32%]'
                }`}
              >
                <Artwork
                  src={url}
                  resolvedSrc={bundled?.src}
                  deferLoad={bundled?.pending}
                  title={`Screenshot ${i + 1}`}
                  thumbWidth={720}
                  className="aspect-video w-full rounded-lg bg-surface/60 transition-transform duration-200 ease-out group-hover:scale-[1.03]"
                  fit="contain"
                />
                <Expand size={18} className="absolute right-3 top-3 rounded-lg border border-line bg-surface/95 p-1 text-ink opacity-0 shadow transition-all duration-150 group-hover:scale-105 group-hover:opacity-100 group-focus-visible:opacity-100" />
              </button>
            );
          })}
        </div>
        {available.length > 1 && canScrollRight && (
          <button
            type="button"
            tabIndex={-1}
            aria-hidden="true"
            onClick={() => scrollByStep(1)}
            className="hidden sm:flex absolute right-2 top-1/2 z-10 h-9 w-9 -translate-y-1/2 items-center justify-center rounded-full border border-line bg-surface/90 text-ink shadow-md backdrop-blur-sm transition hover:border-brand-orange/60 hover:bg-surface"
          >
            <ChevronRight size={18} />
          </button>
        )}
      </div>
      {active !== null && (
        <Modal title={`Captura ${active + 1} de ${available.length}`} onClose={() => setActive(null)} wide>
          <div data-console-gallery>
            <Artwork src={available[active]} title={`Screenshot ${active + 1}`} thumbWidth={1280} eager className="h-[55dvh] max-h-[65dvh] min-h-40 w-full rounded-xl bg-inset/70" fit="contain" />
            <div className="mt-4 flex flex-wrap items-center justify-between gap-2">
              <button className={button} onClick={() => setActive((active - 1 + available.length) % available.length)} disabled={available.length < 2}>
                <ChevronLeft size={15} />Anterior
              </button>
              <span className="hidden font-mono text-[10px] text-muted sm:inline">← → navegar · Esc fechar</span>
              <button className={button} onClick={() => setActive((active + 1) % available.length)} disabled={available.length < 2}>
                Próxima<ChevronRight size={15} />
              </button>
            </div>
          </div>
        </Modal>
      )}
    </section>
  );
}
