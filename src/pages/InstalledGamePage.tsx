import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Link, useParams } from 'react-router-dom';
import {
  Check,
  ChevronRight,
  Copy,
  FolderOpen,
  Globe,
  HardDrive,
  Heart,
  Monitor,
  Play,
  Star,
} from 'lucide-react';
import type { ImageBundleRequest } from '../api/images';
import { Artwork, button, EmptyState, ErrorState, iconButton, LoadingState, Modal } from '../components/ui';
import { MarkdownContent } from '../components/MarkdownContent';
import { ScreenshotGallery } from '../components/ScreenshotGallery';
import { useImageBundle } from '../hooks/useImageBundle';
import { manifestToCatalogItem, manifestToGame, useInstalledGame } from '../hooks/useInstalledGames';
import { useProviders } from '../hooks/useProviders';
import {
  buildCoverAccentTheme,
  extractCoverAccent,
  extractCoverAccentFromDataUrl,
  peekCoverAccent,
  type RgbColor,
} from '../lib/dominantColor';
import { formatNumber, itemId, safeUrl } from '../lib/format';
import { thumbUrl } from '../lib/imageProxy';
import { parseMarkdown } from '../lib/markdown';
import { useLibrary } from '../store/useLibrary';
import type { InstalledGameManifest } from '../types/contracts';

function formatBytesLabel(sizeBytes: number): string {
  if (!Number.isFinite(sizeBytes) || sizeBytes <= 0) return '—';
  if (sizeBytes < 1024) return `${sizeBytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let val = sizeBytes / 1024;
  let u = 0;
  while (val >= 1024 && u < units.length - 1) {
    val /= 1024;
    u += 1;
  }
  return `${val.toLocaleString('pt-BR', { maximumFractionDigits: 1 })} ${units[u]}`;
}

function PlayPathModal({
  manifest,
  onClose,
}: {
  manifest: InstalledGameManifest;
  onClose: () => void;
}) {
  const notify = useLibrary((s) => s.setNotice);
  const [copiedPath, setCopiedPath] = useState(false);

  async function copyPath(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedPath(true);
      notify('Caminho do jogo copiado.');
      window.setTimeout(() => setCopiedPath(false), 2000);
    } catch {
      notify(value);
    }
  }

  return (
    <Modal title={`Jogar · ${manifest.title}`} onClose={onClose}>
      <div className="space-y-4">
        <div className="rounded-xl border border-line bg-inset/70 p-3.5">
          <div className="flex items-center gap-2 text-xs font-medium text-muted">
            <FolderOpen size={14} className="shrink-0 text-accent" />
            <span>Pasta do jogo ({manifest.code})</span>
          </div>
          <p className="mt-1.5 break-all font-mono text-xs text-ink">{manifest.install_dir}</p>
        </div>

        <div className="rounded-xl border border-line bg-inset/70 p-3.5">
          <div className="flex items-center justify-between gap-2 text-xs font-medium text-muted">
            <span>Arquivo baixado</span>
            <span className="font-mono text-[11px]">{manifest.files[0]?.size_label || formatBytesLabel(manifest.files[0]?.size_bytes ?? 0)}</span>
          </div>
          <p className="mt-1.5 break-all font-mono text-xs font-medium text-ink">{manifest.primary_file}</p>
        </div>

        <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
          <button
            type="button"
            className={button}
            onClick={() => void copyPath(manifest.primary_file)}
          >
            {copiedPath ? <Check size={14} className="text-accent" /> : <Copy size={14} />}
            {copiedPath ? 'Copiado' : 'Copiar caminho'}
          </button>
          <button
            type="button"
            onClick={onClose}
            className="inline-flex min-h-9 items-center justify-center rounded-[10px] bg-accent px-4 py-1.5 text-xs font-semibold text-on-accent shadow-sm transition hover:brightness-110 sm:min-h-10 sm:text-[13px]"
          >
            Fechar
          </button>
        </div>
      </div>
    </Modal>
  );
}

export function InstalledGameView({ manifest }: { manifest: InstalledGameManifest }) {
  const { getLabel, getThemeTokens } = useProviders();
  const theme = useLibrary((s) => s.preferences.theme);
  const toggleFavorite = useLibrary((s) => s.toggleFavorite);
  const item = useMemo(() => manifestToCatalogItem(manifest), [manifest]);
  const game = useMemo(() => manifestToGame(manifest), [manifest]);
  const entryKey = itemId(item);
  const isFavorite = useLibrary((s) => s.entries.some((e) => (e.id === entryKey || (item.url && e.url === item.url && e.source === item.source)) && e.favorite));

  const [playOpen, setPlayOpen] = useState(false);
  const [box3dFailedUrl, setBox3dFailedUrl] = useState<string | null>(null);

  const rawIconUrl = safeUrl(manifest.images.icon?.url);
  const rawBox3dUrl = safeUrl(manifest.images.box_3d?.url);
  const useBox3d = Boolean(rawBox3dUrl && box3dFailedUrl !== rawBox3dUrl);
  const heroCoverSrc = useBox3d ? rawBox3dUrl : rawIconUrl;
  const themeCoverUrl = rawIconUrl || rawBox3dUrl;
  const bundleBannerUrl = safeUrl(manifest.images.banner?.url);
  const bundleBgUrl = safeUrl(manifest.images.background?.url);
  const bundleClearLogoUrl = safeUrl(manifest.images.clear_logo?.url);
  const screenshotUrls = useMemo(
    () => (manifest.images.screenshots ?? []).map((s) => safeUrl(s.url)).filter((u): u is string => Boolean(u)),
    [manifest.images.screenshots],
  );

  const bundleRequests = useMemo<ImageBundleRequest[]>(() => {
    const list: ImageBundleRequest[] = [];
    if (heroCoverSrc) list.push({ url: heroCoverSrc, width: 720 });
    if (themeCoverUrl && !peekCoverAccent(themeCoverUrl).hit) {
      list.push({ url: themeCoverUrl, width: 64 });
    }
    if (bundleClearLogoUrl) list.push({ url: bundleClearLogoUrl, width: 720 });
    if (bundleBannerUrl) list.push({ url: bundleBannerUrl, width: 720 });
    if (bundleBgUrl) list.push({ url: bundleBgUrl, width: 1280 });
    for (const s of screenshotUrls) {
      list.push({ url: s, width: 720 });
    }
    return list;
  }, [heroCoverSrc, themeCoverUrl, bundleClearLogoUrl, bundleBannerUrl, bundleBgUrl, screenshotUrls]);
  const imageBundle = useImageBundle(bundleRequests);

  const [coverAccent, setCoverAccent] = useState<{ url: string | null; rgb: RgbColor | null }>(() => {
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
        if (!cancelled) setCoverAccent({ url: themeCoverUrl, rgb });
      });
      return () => { cancelled = true; };
    }
    if (accentThumb.pending) return;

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

  const cachedCover = peekCoverAccent(themeCoverUrl);
  const activeDominantRgb = cachedCover.hit
    ? cachedCover.color
    : coverAccent.url === themeCoverUrl
      ? coverAccent.rgb
      : null;
  const coverTheme = useMemo(
    () => (activeDominantRgb ? buildCoverAccentTheme(activeDominantRgb, theme) : null),
    [activeDominantRgb, theme],
  );

  const heroBoxEntry = imageBundle.get(heroCoverSrc, 720);
  const bannerEntry = imageBundle.get(bundleBannerUrl, 720);
  const heroBannerUrl = bannerEntry.src ?? (bannerEntry.pending ? null : thumbUrl(bundleBannerUrl, 720));
  const bannerImgRef = useRef<HTMLImageElement>(null);
  const [bannerState, setBannerState] = useState<{ url: string | null; loaded: boolean; failed: boolean }>({
    url: heroBannerUrl,
    loaded: false,
    failed: false,
  });
  const bannerLoaded = bannerState.url === heroBannerUrl && bannerState.loaded;
  const bannerFailed = bannerState.url === heroBannerUrl && bannerState.failed;
  useEffect(() => {
    if (heroBannerUrl && bannerImgRef.current?.complete && bannerImgRef.current.naturalWidth > 0) {
      setBannerState({ url: heroBannerUrl, loaded: true, failed: false });
    }
  }, [heroBannerUrl]);

  const bgEntry = imageBundle.get(bundleBgUrl, 1280);
  const globalBgUrl = bgEntry.src ?? (bgEntry.pending ? null : thumbUrl(bundleBgUrl, 1280));
  const bgImgRef = useRef<HTMLImageElement>(null);
  const [backdropHost, setBackdropHost] = useState<HTMLElement | null>(() =>
    typeof document !== 'undefined' ? document.getElementById('main-backdrop') : null,
  );
  const [bgState, setBgState] = useState<{ url: string | null; loaded: boolean; failed: boolean }>({
    url: globalBgUrl,
    loaded: false,
    failed: false,
  });
  const bgLoaded = bgState.url === globalBgUrl && bgState.loaded;
  const bgFailed = bgState.url === globalBgUrl && bgState.failed;
  useEffect(() => {
    setBackdropHost(document.getElementById('main-backdrop'));
  }, []);
  useEffect(() => {
    if (globalBgUrl && bgImgRef.current?.complete && bgImgRef.current.naturalWidth > 0) {
      setBgState({ url: globalBgUrl, loaded: true, failed: false });
    }
  }, [globalBgUrl, backdropHost]);

  const clearLogoEntry = imageBundle.get(bundleClearLogoUrl, 720);
  const clearLogoUrl = clearLogoEntry.src ?? (clearLogoEntry.pending ? null : thumbUrl(bundleClearLogoUrl, 720));
  const clearLogoImgRef = useRef<HTMLImageElement>(null);
  const [clearLogoState, setClearLogoState] = useState<{ url: string | null; loaded: boolean; failed: boolean }>({
    url: clearLogoUrl,
    loaded: false,
    failed: false,
  });
  const clearLogoLoaded = clearLogoState.url === clearLogoUrl && clearLogoState.loaded;
  const clearLogoFailed = clearLogoState.url === clearLogoUrl && clearLogoState.failed;
  const hasClearLogo = Boolean(bundleClearLogoUrl && !clearLogoFailed);
  useEffect(() => {
    if (clearLogoUrl && clearLogoImgRef.current?.complete && clearLogoImgRef.current.naturalWidth > 0) {
      setClearLogoState({ url: clearLogoUrl, loaded: true, failed: false });
    }
  }, [clearLogoUrl]);

  const scopedThemeStyle = coverTheme
    ? ({
        '--retro-accent': coverTheme.accent,
        '--retro-on-accent': coverTheme.onAccent,
        '--retro-orange': coverTheme.accent,
      } as CSSProperties)
    : undefined;

  const tone = getThemeTokens(manifest.source);
  const sourceLabel = manifest.source_label || getLabel(manifest.source);
  const heroLume = coverTheme?.accent ?? tone.lume;
  const hasGlobalBg = Boolean(globalBgUrl && !bgFailed);
  const surfaceCardClass = hasGlobalBg ? 'bg-surface/90 backdrop-blur-[2px]' : 'bg-surface';
  const meta = manifest.metadata;
  const effectiveSize = meta.size || manifest.files[0]?.size_label || formatBytesLabel(manifest.files[0]?.size_bytes ?? 0);
  const subtitleParts = [meta.publisher, meta.release_date].filter(Boolean);
  const descriptionBlocks = useMemo(
    () => parseMarkdown(meta.description || 'Nenhuma descrição disponível para este jogo.'),
    [meta.description],
  );

  const infoRows: Array<{ label: string; value: ReactNode }> = [
    {
      label: 'Console',
      value: (
        <Link to={`/explore?console=${encodeURIComponent(manifest.console)}`} className="font-medium text-ink transition-colors hover:text-accent">
          {manifest.console}
        </Link>
      ),
    },
    { label: 'Código', value: <span className="font-mono text-[11px]">{manifest.code}</span> },
    {
      label: 'Fonte',
      value: (
        <span className="inline-flex items-center gap-1.5 font-medium text-ink">
          <span aria-hidden="true" className={`size-1.5 shrink-0 rounded-full ${tone.dot}`} />
          {sourceLabel}
        </span>
      ),
    },
  ];
  if (meta.developer) infoRows.push({ label: 'Desenvolvedora', value: meta.developer });
  if (meta.publisher) infoRows.push({ label: 'Publicadora', value: meta.publisher });
  if (meta.release_date) infoRows.push({ label: 'Lançamento', value: meta.release_date });
  if (meta.genres?.length) infoRows.push({ label: 'Gêneros', value: meta.genres.join(', ') });
  if (meta.esrb) infoRows.push({ label: 'Classificação', value: meta.esrb });
  if (meta.max_players != null && meta.max_players > 0) {
    infoRows.push({ label: 'Jogadores', value: `${meta.max_players}${meta.cooperative ? ' (Cooperativo)' : ''}` });
  }
  if (meta.regions?.length) infoRows.push({ label: 'Regiões', value: meta.regions.join(', ') });
  if (effectiveSize) infoRows.push({ label: 'Tamanho', value: effectiveSize });
  infoRows.push({ label: 'Arquivos locais', value: String(manifest.files.length) });

  return (
    <div style={scopedThemeStyle} className="space-y-4 transition-colors duration-300 sm:space-y-5">
      {backdropHost &&
        globalBgUrl &&
        !bgFailed &&
        createPortal(
          <div
            className="relative h-[460px] w-full sm:h-[560px] lg:h-[640px]"
            style={{
              maskImage: 'linear-gradient(to bottom, black 0%, rgba(0, 0, 0, 0.7) 40%, rgba(0, 0, 0, 0.2) 75%, transparent 100%)',
              WebkitMaskImage: 'linear-gradient(to bottom, black 0%, rgba(0, 0, 0, 0.7) 40%, rgba(0, 0, 0, 0.2) 75%, transparent 100%)',
            }}
          >
            <img
              ref={bgImgRef}
              src={globalBgUrl}
              alt=""
              loading="eager"
              decoding="async"
              referrerPolicy="no-referrer"
              onLoad={() => setBgState({ url: globalBgUrl, loaded: true, failed: false })}
              onError={() => setBgState({ url: globalBgUrl, loaded: false, failed: true })}
              className={`size-full object-cover object-top transition-opacity duration-700 ${
                bgLoaded ? (theme === 'dark' ? 'opacity-30' : 'opacity-20') : 'opacity-0'
              }`}
            />
            <div className="absolute inset-0 bg-gradient-to-b from-transparent via-canvas/35 to-canvas" />
          </div>,
          backdropHost,
        )}

      <nav aria-label="Localização" className="flex flex-wrap items-center gap-1.5 text-xs text-muted">
        <Link to="/library" className="transition-colors hover:text-ink">Biblioteca</Link>
        <ChevronRight size={12} className="shrink-0 text-muted/70" />
        <Link to={`/explore?console=${encodeURIComponent(manifest.console)}`} className="max-w-[180px] truncate transition-colors hover:text-ink">
          {manifest.console}
        </Link>
        <ChevronRight size={12} className="shrink-0 text-muted/70" />
        <span className="min-w-0 truncate font-medium text-ink">{manifest.title}</span>
      </nav>

      <section
        style={{ '--lume-color': heroLume } as CSSProperties}
        className={`retro-rise retro-lume-rim relative isolate overflow-hidden rounded-2xl border border-line ${surfaceCardClass} p-4 shadow-sm sm:p-5 lg:p-6`}
      >
        {heroBannerUrl && !bannerFailed && (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 right-0 -z-20 w-[60%] overflow-hidden"
            style={{
              maskImage: 'linear-gradient(to right, transparent 0%, rgba(0, 0, 0, 0.35) 30%, rgba(0, 0, 0, 0.85) 70%, black 100%)',
              WebkitMaskImage: 'linear-gradient(to right, transparent 0%, rgba(0, 0, 0, 0.35) 30%, rgba(0, 0, 0, 0.85) 70%, black 100%)',
            }}
          >
            <img
              ref={bannerImgRef}
              src={heroBannerUrl}
              alt=""
              loading="eager"
              decoding="async"
              referrerPolicy="no-referrer"
              onLoad={() => setBannerState({ url: heroBannerUrl, loaded: true, failed: false })}
              onError={() => setBannerState({ url: heroBannerUrl, loaded: false, failed: true })}
              className={`size-full object-cover object-right transition-opacity duration-500 ${
                bannerLoaded ? (theme === 'dark' ? 'opacity-30' : 'opacity-25') : 'opacity-0'
              }`}
            />
            <div className="absolute inset-0 bg-gradient-to-t from-surface/70 via-transparent to-surface/25" />
          </div>
        )}
        <div
          aria-hidden="true"
          className="retro-spectrum pointer-events-none absolute inset-x-0 top-0 h-[2px]"
          style={{
            backgroundImage: coverTheme
              ? `linear-gradient(90deg, ${coverTheme.accent} 0%, ${coverTheme.secondary} 50%, ${coverTheme.accent} 100%)`
              : 'linear-gradient(90deg, var(--retro-orange) 0%, var(--retro-coral) 45%, var(--retro-gold) 75%, var(--retro-orange) 100%)',
          }}
        />
        <div aria-hidden="true" className="retro-lume-wash pointer-events-none absolute inset-0 -z-10" style={{ '--lume-color': heroLume } as CSSProperties} />
        <div aria-hidden="true" className="retro-grain pointer-events-none absolute inset-0 -z-10" />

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
              title={manifest.title}
              thumbWidth={720}
              eager
              transparent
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
              <Link
                to={`/explore?console=${encodeURIComponent(manifest.console)}`}
                className="inline-flex items-center gap-1.5 rounded-full border border-line bg-inset/80 px-2.5 py-0.5 text-[11px] font-medium text-muted transition-colors hover:border-accent/50 hover:text-ink"
              >
                <Monitor size={11} className="shrink-0" />
                {manifest.console}
              </Link>
              <span className="inline-flex items-center gap-1.5 rounded-full border border-success/40 bg-success/15 px-2.5 py-0.5 text-[11px] font-semibold text-success">
                <span aria-hidden="true" className="size-1.5 rounded-full bg-success" />
                Instalado
              </span>
              <span className="inline-flex items-center rounded-full border border-line bg-inset/80 px-2.5 py-0.5 font-mono text-[10px] font-medium text-muted">
                {manifest.code}
              </span>
            </div>

            <h1 className="mt-2 break-words font-display text-lg font-semibold leading-tight tracking-tight text-ink sm:text-2xl lg:text-[28px]">
              {manifest.title}
            </h1>

            <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-muted">
              {subtitleParts.length > 0 && <span>{subtitleParts.join(' · ')}</span>}
              {meta.stars_rate != null && (
                <span className="inline-flex items-center gap-1 rounded-full border border-brand-gold/30 bg-brand-gold/12 px-2 py-0.5 font-mono text-[11px] font-medium tabular-nums text-ink">
                  <Star size={11} className="text-brand-gold" fill="currentColor" />
                  {meta.stars_rate}
                  {meta.reviews_count != null && <span className="text-muted">({formatNumber(meta.reviews_count)})</span>}
                </span>
              )}
              {effectiveSize && (
                <span className="inline-flex items-center gap-1 font-mono">
                  <HardDrive size={12} className="shrink-0" />
                  {effectiveSize}
                </span>
              )}
              {Boolean(meta.regions?.length) && (
                <span className="inline-flex items-center gap-1">
                  <Globe size={12} className="shrink-0" />
                  {meta.regions?.join(', ')}
                </span>
              )}
            </div>
          </div>

          <div className="col-span-2 flex flex-wrap items-center gap-2 border-t border-line/70 pt-3 sm:col-span-1 sm:col-start-2 sm:mt-4 sm:pt-3.5">
            <button
              type="button"
              onClick={() => setPlayOpen(true)}
              className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] bg-accent px-4 py-1.5 text-xs font-semibold text-on-accent shadow-md transition-all duration-150 hover:brightness-110 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-5 sm:py-2 sm:text-[13px]"
            >
              <Play size={14} fill="currentColor" />
              Jogar
            </button>
            <button
              type="button"
              className={`${iconButton} border ${isFavorite ? 'border-brand-coral/50 bg-brand-coral/15 text-brand-coral hover:bg-brand-coral/25' : 'border-line bg-inset text-muted hover:border-brand-coral/40 hover:text-brand-coral'}`}
              aria-label={isFavorite ? 'Remover dos favoritos' : 'Adicionar aos favoritos'}
              aria-pressed={isFavorite}
              onClick={() => toggleFavorite(item, game)}
            >
              <Heart size={15} fill={isFavorite ? 'currentColor' : 'none'} className={isFavorite ? 'retro-pop' : ''} />
            </button>
          </div>

          {clearLogoUrl && !clearLogoFailed && (
            <div className="hidden items-center justify-center pr-6 lg:col-start-3 lg:row-span-2 lg:row-start-1 lg:flex xl:pr-12">
              <img
                ref={clearLogoImgRef}
                src={clearLogoUrl}
                alt={manifest.title}
                loading="eager"
                decoding="async"
                referrerPolicy="no-referrer"
                onLoad={() => setClearLogoState({ url: clearLogoUrl, loaded: true, failed: false })}
                onError={() => setClearLogoState({ url: clearLogoUrl, loaded: false, failed: true })}
                className={`max-h-[156px] max-w-full object-contain object-center drop-shadow-[0_6px_18px_rgba(0,0,0,0.45)] transition-opacity duration-300 xl:max-h-[184px] ${
                  clearLogoLoaded ? 'opacity-100' : 'opacity-0'
                }`}
              />
            </div>
          )}
        </div>
      </section>

      <div className="grid items-start gap-4 sm:gap-5 lg:grid-cols-[minmax(0,1fr)_280px] xl:grid-cols-[minmax(0,1fr)_304px]">
        <div className="min-w-0 space-y-4 sm:space-y-5">
          <ScreenshotGallery
            images={screenshotUrls}
            resolveImage={(shotUrl) => imageBundle.get(shotUrl, 720)}
          />
          <section className={`retro-rise rounded-2xl border border-line ${surfaceCardClass} p-4 shadow-sm sm:p-5`}>
            <h2 className="mb-3 font-display text-sm font-semibold tracking-tight text-ink sm:text-base">Sobre este jogo</h2>
            <MarkdownContent blocks={descriptionBlocks} />
          </section>
        </div>

        <aside className="retro-rise min-w-0 overflow-hidden rounded-2xl border border-line bg-surface shadow-sm lg:sticky lg:top-4">
          <div className="border-b border-line bg-inset/40 px-4 py-3">
            <h2 className="font-display text-sm font-semibold tracking-tight text-ink">Ficha técnica</h2>
          </div>
          <dl className="divide-y divide-line/60 px-4">
            {infoRows.map((row) => (
              <div key={row.label} className="flex items-baseline justify-between gap-3 py-2.5 text-xs">
                <dt className="shrink-0 text-muted">{row.label}</dt>
                <dd className="min-w-0 break-words text-right font-medium text-ink">{row.value}</dd>
              </div>
            ))}
          </dl>
        </aside>
      </div>

      {playOpen && <PlayPathModal manifest={manifest} onClose={() => setPlayOpen(false)} />}
    </div>
  );
}

export function InstalledGamePage() {
  const { code } = useParams<{ code: string }>();
  const query = useInstalledGame(code);

  if (!code) {
    return (
      <EmptyState title="Jogo não encontrado" description="Selecione um jogo instalado na sua biblioteca.">
        <Link to="/library" className={button}>Voltar para a biblioteca</Link>
      </EmptyState>
    );
  }
  if (query.isPending) {
    return <LoadingState label="Carregando detalhes do jogo instalado…" ariaLabel="Carregando jogo instalado" />;
  }
  if (query.isError || !query.data) {
    return (
      <ErrorState
        message={query.error instanceof Error ? query.error.message : 'Não foi possível carregar este jogo instalado.'}
        retry={() => void query.refetch()}
        loading={query.isFetching}
      />
    );
  }

  return <InstalledGameView manifest={query.data} />;
}
