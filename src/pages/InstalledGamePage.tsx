import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { createPortal } from 'react-dom';
import { Link, useNavigate, useParams } from 'react-router-dom';
import {
  ChevronRight,
  FolderOpen,
  Globe,
  HardDrive,
  LoaderCircle,
  Monitor,
  MoreVertical,
  Play,
  RotateCw,
  Shield,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Square,
  Star,
  Trash2,
} from 'lucide-react';
import notFoundWallpaperUrl from '../assets/wallpapers/not-found.png';
import { useDescriptionAI } from '../features/ai/useDescriptionAI';
import { descriptionMetadata } from '../features/ai/contracts';
import { AiDescriptionSkeleton, DescriptionStatus } from '../features/ai/DescriptionStatus';
import { ApiError } from '../api/client';
import { desktopApi } from '../api/desktop';
import {
  emulationApi,
  MissingFirmwareError,
  subscribeEmulationEvents,
  type FirmwareRequirement,
  type GameEmulationStatus,
} from '../api/emulation';
import type { ImageBundleRequest } from '../api/images';
import { libraryApi } from '../api/library';
import { AntivirusRiskModal, isAntivirusRisky, isAntivirusScanning } from '../components/AntivirusRiskModal';
import { EmulatorConfigModal, formatPlayTimeSeconds } from '../components/EmulatorConfigModal';
import { LaunchProgressModal } from '../components/LaunchProgressModal';
import { Artwork, button, EmptyState, ErrorState, FadeImage, LoadingState, Modal } from '../components/ui';
import { PageBackdrop } from '../components/PageBackdrop';
import { INSTALLED_GAMES_QUERY_KEY } from '../hooks/useInstalledGames';
import { LaunchBoxLogo } from '../components/LaunchBoxBadge';
import { MarkdownContent } from '../components/MarkdownContent';
import { ScreenshotGallery } from '../components/ScreenshotGallery';
import { useImageBundle } from '../hooks/useImageBundle';
import { useInstalledGame } from '../hooks/useInstalledGames';
import { useProviders } from '../hooks/useProviders';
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
import { formatNumber, itemId, safeUrl } from '../lib/format';
import { thumbUrl } from '../lib/imageProxy';
import { getCssZoomFactor } from '../lib/viewportScale';
import { parseMarkdown } from '../lib/markdown';
import { renderGameWelcomeBannerPNG } from '../lib/welcomeBanner';
import { useLibrary } from '../store/useLibrary';
import { useLocale, type Locale } from '../i18n';
import { useGameT } from '../i18n/game';
import type { InstalledGameManifest } from '../types/contracts';

function formatBytesLabel(sizeBytes: number, locale: Locale): string {
  if (!Number.isFinite(sizeBytes) || sizeBytes <= 0) return '—';
  if (sizeBytes < 1024) return `${sizeBytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let val = sizeBytes / 1024;
  let u = 0;
  while (val >= 1024 && u < units.length - 1) {
    val /= 1024;
    u += 1;
  }
  return `${val.toLocaleString(locale, { maximumFractionDigits: 1 })} ${units[u]}`;
}

export function InstalledGameView({ manifest }: { manifest: InstalledGameManifest }) {
  const t = useGameT();
  const locale = useLocale();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { getLabel, getThemeTokens } = useProviders();
  const theme = useLibrary((s) => s.preferences.theme);
  const notify = useLibrary((s) => s.setNotice);
  const removeSavedEntry = useLibrary((s) => s.remove);

  const [emulatorConfigOpen, setEmulatorConfigOpen] = useState(false);
  const [launchModalOpen, setLaunchModalOpen] = useState(false);
  const [launchError, setLaunchError] = useState<string | null>(null);
  const [launchMissingFW, setLaunchMissingFW] = useState<FirmwareRequirement[]>([]);
  const [launchStandaloneNote, setLaunchStandaloneNote] = useState<string | null>(null);
  const [riskModalOpen, setRiskModalOpen] = useState(false);
  const [riskBusy, setRiskBusy] = useState(false);
  const [actionsMenuOpen, setActionsMenuOpen] = useState(false);
  const [actionsMenuPos, setActionsMenuPos] = useState<{
    top?: number;
    bottom?: number;
    left: number;
    openAbove: boolean;
  } | null>(null);
  const [uninstallModalOpen, setUninstallModalOpen] = useState(false);
  const [deleteSavesWithGame, setDeleteSavesWithGame] = useState(false);
  const [uninstallBusy, setUninstallBusy] = useState(false);
  const [launchBusy, setLaunchBusy] = useState(false);
  const [stopBusy, setStopBusy] = useState(false);
  const [box3dFailedUrl, setBox3dFailedUrl] = useState<string | null>(null);
  const actionsButtonRef = useRef<HTMLButtonElement>(null);
  const actionsMenuRef = useRef<HTMLDivElement>(null);
  const launchModalAutoOpenedRef = useRef(false);

  const av = manifest.antivirus;
  const avScanning = isAntivirusScanning(av);
  const avRisky = isAntivirusRisky(av);
  const isBrowser = typeof window !== 'undefined';

  const statusQuery = useQuery({
    queryKey: ['game-emulation-status', manifest.code],
    queryFn: ({ signal }) => emulationApi.getGameStatus(manifest.code, signal),
    enabled: isBrowser,
    refetchInterval: (query) => {
      const st = query.state.data?.state;
      return st && st !== 'idle' && st !== 'failed' ? 1000 : false;
    },
  });

  const gameStatus = statusQuery.data ?? null;
  const emuState = gameStatus?.state ?? 'idle';
  const isPreparing =
    emuState === 'preparing' ||
    emuState === 'downloading' ||
    emuState === 'extracting' ||
    emuState === 'validating' ||
    emuState === 'launching';
  const isRunning = emuState === 'running';
  const isStopping = emuState === 'stopping' || stopBusy;

  useEffect(() => {
    setActionsMenuOpen(false);
    setUninstallModalOpen(false);
    setDeleteSavesWithGame(false);
    setEmulatorConfigOpen(false);
    setLaunchModalOpen(false);
    setLaunchError(null);
    setLaunchMissingFW([]);
    setLaunchStandaloneNote(null);
    setLaunchBusy(false);
    launchModalAutoOpenedRef.current = false;
    setStopBusy(false);
  }, [manifest.code]);

  useEffect(() => {
    if (!isBrowser) return;
    return subscribeEmulationEvents((evt) => {
      if (evt.game_code !== manifest.code || !evt.game_status) return;
      const next = evt.game_status;
      queryClient.setQueryData(['game-emulation-status', manifest.code], next);
      if (next.state === 'running') {
        setLaunchModalOpen(false);
        setLaunchBusy(false);
        launchModalAutoOpenedRef.current = false;
        void queryClient.invalidateQueries({ queryKey: ['installed-game', manifest.code] });
      } else if ((next.state === 'downloading' || next.state === 'extracting') && !launchModalAutoOpenedRef.current) {
        launchModalAutoOpenedRef.current = true;
        setLaunchModalOpen(true);
      } else if (next.state === 'failed') {
        setLaunchBusy(false);
        setLaunchError(next.error || t('installed.launchFailed'));
        setLaunchMissingFW(next.missing_firmware ?? []);
        setLaunchModalOpen(true);
      } else if (next.state === 'idle') {
        setLaunchBusy(false);
        launchModalAutoOpenedRef.current = false;
        setStopBusy(false);
        void queryClient.invalidateQueries({ queryKey: ['installed-game', manifest.code] });
        void queryClient.invalidateQueries({ queryKey: ['game-emulation-profiles', manifest.code] });
      }
    });
  }, [isBrowser, manifest.code, queryClient, t]);

  useEffect(() => {
    if (!actionsMenuOpen) return;
    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target as Node | null;
      if (target && (actionsMenuRef.current?.contains(target) || actionsButtonRef.current?.contains(target))) {
        return;
      }
      setActionsMenuOpen(false);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setActionsMenuOpen(false);
        actionsButtonRef.current?.focus();
      }
    };
    const handleViewportChange = () => setActionsMenuOpen(false);

    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    window.addEventListener('resize', handleViewportChange);
    window.addEventListener('scroll', handleViewportChange, true);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('resize', handleViewportChange);
      window.removeEventListener('scroll', handleViewportChange, true);
    };
  }, [actionsMenuOpen]);

  const toggleActionsMenu = () => {
    if (actionsMenuOpen) {
      setActionsMenuOpen(false);
      return;
    }
    const rect = actionsButtonRef.current?.getBoundingClientRect();
    if (rect) {
      const z = getCssZoomFactor();
      const viewW = window.innerWidth / z;
      const viewH = window.innerHeight / z;
      const top = rect.top / z;
      const bottom = rect.bottom / z;
      const rectLeft = rect.left / z;
      const menuWidth = 224;
      const margin = 8;
      const openAbove = viewH - bottom < 120 && top > 120;
      const left = Math.max(margin, Math.min(rectLeft, viewW - menuWidth - margin));
      setActionsMenuPos(
        openAbove
          ? { bottom: viewH - top + 6, left, openAbove: true }
          : { top: bottom + 6, left, openAbove: false },
      );
    }
    setActionsMenuOpen(true);
  };

  const handleOpenLocation = async () => {
    setActionsMenuOpen(false);
    try {
      if (desktopApi.canOpenLocalPath) {
        await desktopApi.openLocalPath(manifest.primary_file || manifest.install_dir);
      } else {
        await libraryApi.openInstalledFolder(manifest.code);
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : t('installed.openLocationError', { path: manifest.install_dir }));
    }
  };

  const handleLaunchGame = async () => {
    if (launchBusy) return;
    setLaunchBusy(true);
    launchModalAutoOpenedRef.current = false;
    setLaunchError(null);
    setLaunchMissingFW([]);
    setLaunchStandaloneNote(null);
    try {
      const banner = await renderGameWelcomeBannerPNG(manifest.title).catch(() => null);
      const next = await emulationApi.launchGame(
        manifest.code,
        banner
          ? { welcome_banner_png: banner.pngDataUrl, viewport_aspect: banner.viewportAspect }
          : undefined,
      );
      queryClient.setQueryData(['game-emulation-status', manifest.code], next);
      if (next.state === 'running') {
        setLaunchModalOpen(false);
        await invalidateInstalled();
      } else if (next.state === 'preparing' || next.state === 'downloading' || next.state === 'extracting') {
        launchModalAutoOpenedRef.current = true;
        setLaunchModalOpen(true);
      } else if (next.state === 'failed') {
        setLaunchError(next.error || t('installed.launchFailed'));
        setLaunchMissingFW(next.missing_firmware ?? []);
        setLaunchModalOpen(true);
      }
    } catch (err) {
      if (err instanceof MissingFirmwareError) {
        setLaunchMissingFW(err.missingFirmware);
        setLaunchError(err.message);
        if (err.gameStatus) {
          queryClient.setQueryData(['game-emulation-status', manifest.code], err.gameStatus);
        }
      } else if (err instanceof ApiError && err.message.toLowerCase().includes('standalone')) {
        setLaunchStandaloneNote(err.message);
        setLaunchError(err.message);
      } else {
        setLaunchError(err instanceof Error ? err.message : t('installed.startError'));
      }
      setLaunchModalOpen(true);
    } finally {
      setLaunchBusy(false);
    }
  };

  const handleStopGame = async () => {
    setStopBusy(true);
    try {
      const next = await emulationApi.stopGame(manifest.code, false);
      queryClient.setQueryData<GameEmulationStatus | undefined>(
        ['game-emulation-status', manifest.code],
        (prev) => (prev?.state === 'idle' && next.state === 'stopping' ? prev : next),
      );
      if (next.state === 'idle') {
        await invalidateInstalled();
      } else {
        void queryClient.invalidateQueries({ queryKey: ['game-emulation-status', manifest.code] });
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : t('installed.stopError'));
    } finally {
      setStopBusy(false);
    }
  };

  const handleUninstall = async () => {
    setUninstallBusy(true);
    try {
      await libraryApi.uninstallInstalled(manifest.code, { keepSaves: !deleteSavesWithGame });
      if (manifest.game_url) {
        removeSavedEntry(itemId({ source: manifest.source, url: manifest.game_url, title: manifest.title }));
      }
      queryClient.removeQueries({ queryKey: ['installed-game', manifest.code] });
      await queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY });
      setUninstallModalOpen(false);
      notify(
        deleteSavesWithGame
          ? t('installed.uninstalledWithSaves', { title: manifest.title })
          : t('installed.uninstalledKeepSaves', { title: manifest.title }),
      );
      navigate('/library');
    } catch (err) {
      notify(err instanceof Error ? err.message : t('installed.uninstallError'));
    } finally {
      setUninstallBusy(false);
    }
  };

  const invalidateInstalled = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY }),
      queryClient.invalidateQueries({ queryKey: ['installed-game', manifest.code] }),
    ]);
  };

  const handleKeepAnyway = async () => {
    setRiskBusy(true);
    try {
      await libraryApi.keepRiskyInstalled(manifest.code);
      await invalidateInstalled();
      setRiskModalOpen(false);
    } finally {
      setRiskBusy(false);
    }
  };

  const handleDiscard = async () => {
    setRiskBusy(true);
    try {
      await libraryApi.discardQuarantinedInstalled(manifest.code);
      await queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY });
      setRiskModalOpen(false);
      navigate('/library');
    } finally {
      setRiskBusy(false);
    }
  };

  const rawIconUrl = safeUrl(manifest.images.icon?.url);
  const rawBox3dUrl = safeUrl(manifest.images.box_3d?.url);
  const useBox3d = Boolean(rawBox3dUrl && box3dFailedUrl !== rawBox3dUrl);
  const heroCoverSrc = useBox3d ? rawBox3dUrl : rawIconUrl;
  const themeCoverUrl = pickThemeCoverUrl(
    manifest.images.original_icon?.url,
    manifest.images.icon?.url,
    manifest.images.box_3d?.url,
  );
  const bundleBgUrl = safeUrl(manifest.images.background?.url);
  const bundleClearLogoUrl = safeUrl(manifest.images.clear_logo?.url);
  const screenshotUrls = useMemo(
    () => (manifest.images.screenshots ?? []).map((s) => safeUrl(s.url)).filter((u): u is string => Boolean(u)),
    [manifest.images.screenshots],
  );

  const savedAccentRgb = parseAccentHex(manifest.metadata.accent_color);
  const cachedGameAccent = peekGameAccent({
    source: manifest.source,
    url: manifest.game_url,
    title: manifest.title,
    console: manifest.console,
  });
  const hasKnownGameAccent = Boolean(savedAccentRgb || cachedGameAccent.color);

  const bundleRequests = useMemo<ImageBundleRequest[]>(() => {
    const list: ImageBundleRequest[] = [];
    if (heroCoverSrc) list.push({ url: heroCoverSrc, width: 720 });
    if (themeCoverUrl && !hasKnownGameAccent && !peekCoverAccent(themeCoverUrl).hit) {
      list.push({ url: themeCoverUrl, width: 64 });
    }
    if (bundleClearLogoUrl) list.push({ url: bundleClearLogoUrl, width: 720 });
    if (bundleBgUrl) list.push({ url: bundleBgUrl, width: 1280 });
    for (const s of screenshotUrls) {
      list.push({ url: s, width: 720 });
    }
    return list;
  }, [heroCoverSrc, themeCoverUrl, hasKnownGameAccent, bundleClearLogoUrl, bundleBgUrl, screenshotUrls]);
  const imageBundle = useImageBundle(bundleRequests);

  const [coverAccent, setCoverAccent] = useState<{ url: string | null; rgb: RgbColor | null }>(() => {
    const cached = peekCoverAccent(themeCoverUrl);
    return { url: themeCoverUrl, rgb: cached.color };
  });
  const accentThumb = imageBundle.get(themeCoverUrl, 64);

  useEffect(() => {
    if (hasKnownGameAccent || !themeCoverUrl) {
      if (!themeCoverUrl) setCoverAccent({ url: null, rgb: null });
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
  }, [hasKnownGameAccent, themeCoverUrl, accentThumb.src, accentThumb.pending]);

  const cachedCover = peekCoverAccent(themeCoverUrl);
  const activeDominantRgb =
    savedAccentRgb ??
    cachedGameAccent.color ??
    (cachedCover.hit
      ? cachedCover.color
      : coverAccent.url === themeCoverUrl
        ? coverAccent.rgb
        : null);

  const savedAccentSentRef = useRef<string | null>(null);
  useEffect(() => {
    if (!activeDominantRgb) return;
    rememberGameAccent(
      {
        source: manifest.source,
        url: manifest.game_url,
        title: manifest.title,
        console: manifest.console,
      },
      activeDominantRgb,
    );
    if (savedAccentRgb) return;
    const hex = rgbToHex(activeDominantRgb);
    const persistKey = `${manifest.code}|${hex}`;
    if (savedAccentSentRef.current === persistKey) return;
    savedAccentSentRef.current = persistKey;
    void libraryApi
      .saveInstalledAccent(manifest.code, hex)
      .then((updated) => {
        queryClient.setQueryData(['installed-game', manifest.code], updated);
        queryClient.setQueryData<{ roms_dir: string; games: InstalledGameManifest[] }>(
          INSTALLED_GAMES_QUERY_KEY,
          (prev) =>
            prev
              ? { ...prev, games: prev.games.map((g) => (g.code === updated.code ? updated : g)) }
              : prev,
        );
      })
      .catch(() => {
        // Ignore transient write failures; localStorage cache keeps accent intact.
      });
  }, [
    activeDominantRgb,
    savedAccentRgb,
    manifest.code,
    manifest.source,
    manifest.game_url,
    manifest.title,
    manifest.console,
    queryClient,
  ]);

  const coverTheme = useMemo(
    () => (activeDominantRgb ? buildCoverAccentTheme(activeDominantRgb, theme) : null),
    [activeDominantRgb, theme],
  );

  const heroBoxEntry = imageBundle.get(heroCoverSrc, 720);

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

  const tone = getThemeTokens(manifest.source);
  const sourceLabel = manifest.source_label || getLabel(manifest.source);
  const heroLume = coverTheme?.accent ?? tone.lume;
  const hasGlobalBg = Boolean(globalBgUrl && !bgFailed);
  const bgStillPending = Boolean(bundleBgUrl && bgEntry.pending);
  const useFallbackBg = !hasGlobalBg && !bgStillPending;
  const surfaceCardClass = 'retro-glass';
  const meta = manifest.metadata;
  const effectiveSize = meta.size || manifest.files[0]?.size_label || formatBytesLabel(manifest.files[0]?.size_bytes ?? 0, locale);
  const subtitleParts = [meta.publisher, meta.release_date].filter(Boolean);
  const noDescriptionFallback = t('installed.noDescription');
  const descriptionBlocks = useMemo(
    () => parseMarkdown(meta.description || noDescriptionFallback),
    [meta.description, noDescriptionFallback],
  );

  const aiTitle = (meta.name || manifest.title || '').trim();
  const sourceDescription = meta.description ?? null;
  const { aiQuery, activeModel, canRequestAi, descriptionMode, hasSwitchedMode, isGenerating,
    selectSourceMode, selectAiMode, regenerate, setAllowServerToken } = useDescriptionAI({
      identity: manifest.code, title: aiTitle, platform: manifest.console,
      sourceDescription, metadata: descriptionMetadata(meta), ready: true,
      savedDescription: meta.ai_description, savedModel: meta.ai_model,
    });
  const activeAiData = aiQuery.data?.available ? aiQuery.data : null;
  const aiBlocks = useMemo(
    () => activeAiData ? parseMarkdown(activeAiData.description) : [],
    [activeAiData],
  );

  const infoRows: Array<{ label: string; value: ReactNode }> = [
    {
      label: t('meta.console'),
      value: (
        <Link to={`/explore?console=${encodeURIComponent(manifest.console)}`} className="font-medium text-ink transition-colors hover:text-accent">
          {manifest.console}
        </Link>
      ),
    },
    { label: t('meta.code'), value: <span className="font-mono text-[11px]">{manifest.code}</span> },
    {
      label: t('meta.source'),
      value: (
        <span className="inline-flex items-center gap-1.5 font-medium text-ink">
          <span aria-hidden="true" className={`size-1.5 shrink-0 rounded-full ${tone.dot}`} />
          {sourceLabel}
        </span>
      ),
    },
  ];
  if (meta.developer) infoRows.push({ label: t('meta.developer'), value: meta.developer });
  if (meta.publisher) infoRows.push({ label: t('meta.publisher'), value: meta.publisher });
  if (meta.release_date) infoRows.push({ label: t('meta.releaseDate'), value: meta.release_date });
  if (meta.genres?.length) infoRows.push({ label: t('meta.genres'), value: meta.genres.join(', ') });
  if (meta.esrb) infoRows.push({ label: t('meta.rating'), value: meta.esrb });
  if (meta.max_players != null && meta.max_players > 0) {
    infoRows.push({
      label: t('meta.players'),
      value: meta.cooperative ? t('meta.playersCoop', { count: meta.max_players }) : String(meta.max_players),
    });
  }
  if (meta.regions?.length) infoRows.push({ label: t('meta.regions'), value: meta.regions.join(', ') });
  const isLaunchBoxMeta = meta.metadata_source === 'launchbox' || (meta.launchbox_id != null && meta.launchbox_id > 0);
  if (isLaunchBoxMeta) {
    infoRows.push({
      label: t('meta.metadata'),
      value: (
        <span className="inline-flex items-center justify-end" title="LaunchBox">
          <LaunchBoxLogo size={16} />
        </span>
      ),
    });
  }
  if (effectiveSize) infoRows.push({ label: t('meta.size'), value: effectiveSize });
  if (gameStatus?.core_name || manifest.active_emulation_profile) {
    infoRows.push({
      label: t('meta.emulator'),
      value: (
        <span className="font-mono text-[11px]">
          {gameStatus?.core_name
            ? `${gameStatus.core_name} ${gameStatus.core_version || ''}`.trim()
            : manifest.active_emulation_profile}
        </span>
      ),
    });
  }
  if ((gameStatus?.total_play_time_seconds ?? 0) > 0) {
    infoRows.push({
      label: t('meta.playTime'),
      value: formatPlayTimeSeconds(gameStatus?.total_play_time_seconds),
    });
  }
  infoRows.push({ label: t('meta.localFiles'), value: String(manifest.files.length) });

  return (
    <div style={scopedThemeStyle} className="@container w-full min-w-0 space-y-4 transition-colors duration-300 @[640px]:space-y-5">
      {hasGlobalBg ? (
        <PageBackdrop
          src={globalBgUrl}
          logicalKey={bundleBgUrl || globalBgUrl}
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
        <Link to="/library" className="transition-colors hover:text-ink">{t('installed.breadcrumbLibrary')}</Link>
        <ChevronRight size={12} className="shrink-0 text-muted/70" />
        <Link to={`/explore?console=${encodeURIComponent(manifest.console)}`} className="max-w-[180px] truncate transition-colors hover:text-ink">
          {manifest.console}
        </Link>
        <ChevronRight size={12} className="shrink-0 text-muted/70" />
        <span className="min-w-0 truncate font-medium text-ink">{manifest.title}</span>
      </nav>

      <section
        style={{ '--lume-color': heroLume } as CSSProperties}
        className={`retro-rise retro-lume-rim relative isolate overflow-hidden rounded-2xl border ${surfaceCardClass} p-4 shadow-sm @[560px]:p-5 @[920px]:p-6`}
      >
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-x-0 top-0 h-[2px] bg-brand-orange"
        />
        <div aria-hidden="true" className="retro-lume-wash pointer-events-none absolute inset-0 -z-10" style={{ '--lume-color': heroLume } as CSSProperties} />
        <div aria-hidden="true" className="retro-grain pointer-events-none absolute inset-0 -z-10" />

        <div
          className={
            hasClearLogo
              ? 'grid grid-cols-[112px_minmax(0,1fr)] gap-x-4 gap-y-3.5 @[560px]:grid-cols-[176px_minmax(0,1fr)] @[560px]:gap-x-5 @[560px]:gap-y-0 @[680px]:grid-cols-[204px_minmax(0,1fr)] @[680px]:gap-x-6 @[920px]:grid-cols-[212px_minmax(280px,1fr)_minmax(180px,260px)] @[1120px]:grid-cols-[236px_minmax(320px,1fr)_minmax(240px,360px)]'
              : 'grid grid-cols-[112px_minmax(0,1fr)] gap-x-4 gap-y-3.5 @[560px]:grid-cols-[176px_minmax(0,1fr)] @[560px]:gap-x-5 @[560px]:gap-y-0 @[680px]:grid-cols-[204px_minmax(0,1fr)] @[680px]:gap-x-6 @[920px]:grid-cols-[212px_minmax(0,1fr)] @[1120px]:grid-cols-[236px_minmax(0,1fr)]'
          }
        >
          <div className="row-span-1 self-start transition-transform duration-200 hover:scale-[1.03] @[560px]:row-span-2 @[560px]:self-center">
            <Artwork
              src={heroCoverSrc}
              resolvedSrc={heroBoxEntry.src}
              deferLoad={heroBoxEntry.pending}
              title={manifest.title}
              thumbWidth={720}
              eager
              transparent
              transition="crossfade"
              onError={() => {
                if (useBox3d && rawBox3dUrl) setBox3dFailedUrl(rawBox3dUrl);
              }}
              className="mx-auto h-[140px] w-full @[560px]:h-[212px] @[680px]:h-[244px] @[920px]:h-[264px] @[1120px]:h-[284px]"
              imgClassName="drop-shadow-[0_12px_22px_rgba(0,0,0,0.45)]"
              fit="contain"
            />
          </div>

          <div className="min-w-0 self-center">
            <div className="flex flex-wrap items-center gap-1.5">
              <Link
                to={`/explore?console=${encodeURIComponent(manifest.console)}`}
                className="retro-glass-subtle inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-[11px] font-medium text-muted transition-colors hover:border-accent/50 hover:text-ink"
              >
                <Monitor size={11} className="shrink-0" />
                {manifest.console}
              </Link>
              {avScanning && (
                <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-accent/35 bg-accent/12 px-2.5 py-0.5 text-[11px] font-semibold text-accent">
                  <LoaderCircle size={11} className="shrink-0 animate-spin" />
                  {t('av.scanning')}
                </span>
              )}
              {avRisky && (
                <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-danger/45 bg-danger/15 px-2.5 py-0.5 text-[11px] font-semibold text-danger">
                  <ShieldAlert size={11} className="shrink-0" />
                  {t('av.riskDetected')}
                </span>
              )}
              {av?.status === 'clean' && (
                <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-success/40 bg-success/15 px-2.5 py-0.5 text-[11px] font-semibold text-success">
                  <ShieldCheck size={11} className="shrink-0" />
                  {t('av.safe')}
                </span>
              )}
              {av?.status === 'accepted_risk' && (
                <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-amber-500/40 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-semibold text-amber-400">
                  <Shield size={11} className="shrink-0" />
                  {t('av.riskAccepted')}
                </span>
              )}
              <span
                title={manifest.code}
                className="retro-glass-subtle inline-block max-w-[160px] truncate rounded-full border px-2.5 py-0.5 font-mono text-[10px] font-medium text-muted @[680px]:max-w-[220px]"
              >
                {manifest.code}
              </span>
            </div>

            <h1 className="mt-2 break-words font-display text-lg font-semibold leading-tight tracking-tight text-ink @[560px]:text-2xl @[920px]:text-[28px]">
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

          <div className="col-span-2 flex flex-col gap-3 border-t border-line/70 pt-3 @[560px]:col-span-1 @[560px]:col-start-2 @[560px]:mt-4 @[560px]:pt-3.5">
            {avRisky && (
              <div className="flex items-start gap-2.5 rounded-xl border border-danger/35 bg-danger/10 px-3 py-2 text-xs text-danger">
                <ShieldAlert size={15} className="mt-0.5 shrink-0" />
                <div className="min-w-0">
                  <p className="font-semibold">
                    {av?.status === 'quarantined' ? t('av.quarantinedTitle') : t('av.riskAlertTitle')}
                  </p>
                  <p className="text-[11px] opacity-90">
                    {av?.threat_name || av?.error || t('av.suspiciousFallback')}
                  </p>
                </div>
              </div>
            )}
            <div className="flex flex-wrap items-center gap-2">
              {avScanning ? (
                <button
                  type="button"
                  disabled
                  className="inline-flex min-h-9 cursor-not-allowed items-center justify-center gap-1.5 rounded-[10px] border border-accent/35 bg-accent/15 px-4 py-1.5 text-xs font-semibold text-accent opacity-85 sm:min-h-10 sm:gap-2 sm:px-5 sm:py-2 sm:text-[13px]"
                >
                  <LoaderCircle size={14} className="animate-spin" />
                  {t('av.scanning')}
                </button>
              ) : avRisky ? (
                <button
                  type="button"
                  onClick={() => setRiskModalOpen(true)}
                  className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/50 bg-danger px-4 py-1.5 text-xs font-semibold text-white shadow-md transition-all duration-150 hover:brightness-110 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-danger sm:min-h-10 sm:gap-2 sm:px-5 sm:py-2 sm:text-[13px]"
                >
                  <ShieldAlert size={14} />
                  {t('av.keepAnywayPrompt')}
                </button>
              ) : isRunning || isStopping ? (
                <div className="flex flex-wrap items-center gap-2">
                  <span className="inline-flex min-h-9 items-center gap-1.5 rounded-[10px] border border-success/40 bg-success/15 px-3.5 py-1.5 text-xs font-semibold text-success sm:min-h-10">
                    <span aria-hidden="true" className="size-2 rounded-full bg-success animate-pulse" />
                    {isStopping ? t('installed.stopping') : t('installed.running')}
                  </span>
                  <button
                    type="button"
                    disabled={isStopping}
                    onClick={() => void handleStopGame()}
                    className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/50 bg-danger px-4 py-1.5 text-xs font-semibold text-white shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:opacity-50 sm:min-h-10 sm:text-[13px]"
                  >
                    <Square size={12} fill="currentColor" aria-hidden="true" />
                    {t('installed.stop')}
                  </button>
                </div>
              ) : isPreparing ? (
                <button
                  type="button"
                  onClick={() => setLaunchModalOpen(true)}
                  className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-accent/35 bg-accent/15 px-4 py-1.5 text-xs font-semibold text-accent shadow-xs sm:min-h-10 sm:gap-2 sm:px-5 sm:py-2 sm:text-[13px]"
                >
                  <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                  {t('installed.preparingGame')}
                </button>
              ) : (
                <button
                  type="button"
                  disabled={launchBusy}
                  onClick={() => void handleLaunchGame()}
                  className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] bg-accent px-4 py-1.5 text-xs font-semibold text-on-accent shadow-md transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:cursor-wait disabled:opacity-80 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-5 sm:py-2 sm:text-[13px]"
                >
                  {launchBusy ? (
                    <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                  ) : (
                    <Play size={14} fill="currentColor" />
                  )}
                  {t('installed.play')}
                </button>
              )}
              <button
                ref={actionsButtonRef}
                type="button"
                aria-label={t('installed.moreOptions')}
                aria-haspopup="menu"
                aria-expanded={actionsMenuOpen}
                title={t('installed.moreOptions')}
                onClick={toggleActionsMenu}
                className={`retro-glass-interactive inline-flex size-9 items-center justify-center rounded-[10px] border text-muted transition-all duration-150 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:size-10 ${
                  actionsMenuOpen
                    ? 'border-accent text-ink ring-1 ring-accent'
                    : 'hover:border-muted/60 hover:text-ink'
                }`}
              >
                <MoreVertical size={16} aria-hidden="true" />
              </button>
            </div>
          </div>

          {hasClearLogo && (
            <div className="hidden items-center justify-center @[920px]:col-start-3 @[920px]:row-span-2 @[920px]:row-start-1 @[920px]:flex @[920px]:pr-4 @[1120px]:pr-10">
              <FadeImage
                src={clearLogoFailed ? null : clearLogoUrl}
                logicalKey={bundleClearLogoUrl || clearLogoUrl}
                alt={manifest.title}
                targetOpacity={1}
                fadeInMs={450}
                fadeOutMs={300}
                eager
                onError={() => {
                  if (clearLogoUrl) setClearLogoFailedUrl(clearLogoUrl);
                }}
                className="flex h-full w-full items-center justify-center"
                imgClassName="max-h-[144px] max-w-full object-contain object-center drop-shadow-[0_6px_18px_rgba(0,0,0,0.45)] @[1120px]:max-h-[180px]"
              />
            </div>
          )}
        </div>
      </section>

      <div className="grid items-start gap-4 @[640px]:gap-5 @[820px]:grid-cols-[minmax(0,1fr)_268px] @[1040px]:grid-cols-[minmax(0,1fr)_304px]">
        <div className="min-w-0 space-y-4 @[640px]:space-y-5">
          <ScreenshotGallery
            images={screenshotUrls}
            resolveImage={(shotUrl) => imageBundle.get(shotUrl, 720)}
          />
          <section className={`retro-rise grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-3 rounded-2xl border ${surfaceCardClass} p-4 shadow-sm sm:p-5`}>
            <h2 className="font-display text-sm font-semibold tracking-tight text-ink sm:text-base">{t('desc.heading')}</h2>
            {aiTitle && (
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
                  aria-label={isLaunchBoxMeta ? t('desc.modeLaunchBox') : undefined}
                  title={isLaunchBoxMeta ? t('desc.modeLaunchBox') : undefined}
                  onClick={selectSourceMode}
                  className={`relative z-10 inline-flex ${isLaunchBoxMeta ? 'min-w-[88px]' : 'min-w-[66px]'} items-center justify-center rounded-[9px] px-2.5 py-1 transition-colors duration-200 ${
                    descriptionMode === 'source' ? 'text-on-accent' : 'text-muted hover:text-ink'
                  }`}
                >
                  {isLaunchBoxMeta ? <LaunchBoxLogo size={13} className="text-current" decorative /> : t('desc.modeSource')}
                </button>
                <button
                  type="button"
                  aria-pressed={descriptionMode === 'ai'}
                  onClick={selectAiMode}
                  className={`relative z-10 inline-flex ${isLaunchBoxMeta ? 'min-w-[88px]' : 'min-w-[66px]'} items-center justify-center gap-1 rounded-[9px] px-2.5 py-1 transition-colors duration-200 ${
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
              {(descriptionMode === 'source' || (!isGenerating && (aiQuery.data?.available === false || aiQuery.isError))) ? (
                <div key="source" className={`space-y-3 ${hasSwitchedMode ? 'retro-desc-from-left' : ''}`}>
                  <DescriptionStatus processing={aiQuery.isFetching} reason={aiQuery.data?.available === false ? aiQuery.data.reason || 'generation_failed' : aiQuery.isError ? 'generation_failed' : undefined} />
                  <MarkdownContent blocks={descriptionBlocks} />
                  {!meta.description && aiTitle && (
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
                  ) : isGenerating ? (
                    <AiDescriptionSkeleton model={activeModel} />
                  ) : activeAiData ? (
                    <div key={`ai-ready:${aiQuery.dataUpdatedAt}`} className="space-y-3">
                      <MarkdownContent blocks={aiBlocks} />
                      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/60 pt-2.5 text-[11px] text-muted">
                        <span>
                          {t('desc.generatedByBefore')}
                          <strong className="font-mono font-medium text-ink">{activeAiData.model || activeModel}</strong>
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
            </div>
          </section>
        </div>

        <aside className="retro-rise retro-glass min-w-0 overflow-hidden rounded-2xl border shadow-sm @[820px]:sticky @[820px]:top-4">
          <div className="border-b border-white/10 bg-black/25 px-4 py-3">
            <h2 className="font-display text-sm font-semibold tracking-tight text-ink">{t('meta.heading')}</h2>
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

      {actionsMenuOpen &&
        actionsMenuPos &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            ref={actionsMenuRef}
            role="menu"
            aria-label={t('installed.menuAria')}
            style={{
              ...scopedThemeStyle,
              top: actionsMenuPos.top,
              bottom: actionsMenuPos.bottom,
              left: actionsMenuPos.left,
            }}
            className={`${actionsMenuPos.openAbove ? 'retro-menu-up' : 'retro-menu-down'} retro-glass-strong fixed z-50 w-56 rounded-[12px] border p-1 text-xs text-ink shadow-xl sm:text-[13px]`}
          >
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setActionsMenuOpen(false);
                setEmulatorConfigOpen(true);
              }}
              className="flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left font-medium text-ink transition-colors duration-100 hover:bg-hover"
            >
              <SlidersHorizontal size={15} className="shrink-0 text-muted" aria-hidden="true" />
              {t('installed.configureEmulator')}
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => void handleOpenLocation()}
              className="flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left font-medium text-ink transition-colors duration-100 hover:bg-hover"
            >
              <FolderOpen size={15} className="shrink-0 text-muted" aria-hidden="true" />
              {t('installed.openFileLocation')}
            </button>
            <div role="separator" className="my-1 border-t border-line/70" />
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setActionsMenuOpen(false);
                setUninstallModalOpen(true);
              }}
              className="flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left font-medium text-danger transition-colors duration-100 hover:bg-danger/12"
            >
              <Trash2 size={15} className="shrink-0" aria-hidden="true" />
              {t('installed.uninstall')}
            </button>
          </div>,
          document.getElementById('app-shell-root') ?? document.body,
        )}

      {launchModalOpen && (
        <LaunchProgressModal
          title={manifest.title}
          status={gameStatus}
          errorMessage={launchError}
          missingFirmware={launchMissingFW}
          standaloneNote={launchStandaloneNote}
          onClose={() => setLaunchModalOpen(false)}
          onOpenFolder={() => {
            setLaunchModalOpen(false);
            void handleOpenLocation();
          }}
          onRetry={() => void handleLaunchGame()}
        />
      )}
      {emulatorConfigOpen && (
        <EmulatorConfigModal
          code={manifest.code}
          title={manifest.title}
          isRunning={isRunning || isPreparing}
          onClose={() => setEmulatorConfigOpen(false)}
          onSwitched={() => void invalidateInstalled()}
        />
      )}
      {uninstallModalOpen && (
        <Modal
          title={t('installed.uninstallModalTitle', { title: manifest.title })}
          onClose={() => {
            if (!uninstallBusy) setUninstallModalOpen(false);
          }}
        >
          <div className="space-y-4">
            <p className="text-xs leading-5 text-muted">
              {t('installed.uninstallWarning')}
            </p>
            <label className="retro-glass-subtle flex cursor-pointer items-start gap-2.5 rounded-xl border p-3 text-xs">
              <input
                type="checkbox"
                checked={deleteSavesWithGame}
                onChange={(e) => setDeleteSavesWithGame(e.target.checked)}
                className="mt-0.5 accent-[var(--retro-danger)]"
              />
              <span className="leading-5 text-ink">
                {t('installed.deleteSavesLabel')}
                <span className="block text-[11px] text-muted">
                  {t('installed.deleteSavesHint')}
                </span>
              </span>
            </label>
            <div className="retro-glass-subtle rounded-xl border p-3">
              <div className="mb-1 flex items-center gap-1.5 text-[11px] font-medium text-muted">
                <FolderOpen size={13} className="shrink-0 text-accent" aria-hidden="true" />
                {t('installed.folderToRemove')}
              </div>
              <div className="break-all font-mono text-xs text-ink">{manifest.install_dir}</div>
            </div>
            <div className="flex flex-wrap justify-end gap-2">
              <button
                type="button"
                disabled={uninstallBusy}
                onClick={() => setUninstallModalOpen(false)}
                className={button}
              >
                {t('common.cancel')}
              </button>
              <button
                type="button"
                disabled={uninstallBusy}
                onClick={() => void handleUninstall()}
                className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/50 bg-danger px-4 py-1.5 text-xs font-semibold text-white shadow-sm transition hover:brightness-110 disabled:opacity-50 sm:min-h-10 sm:text-[13px]"
              >
                {uninstallBusy ? (
                  <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                ) : (
                  <Trash2 size={14} aria-hidden="true" />
                )}
                {t('installed.uninstall')}
              </button>
            </div>
          </div>
        </Modal>
      )}
      {riskModalOpen && av && (
        <AntivirusRiskModal
          title={manifest.title}
          filename={manifest.files[0]?.filename ?? manifest.primary_file}
          report={av}
          busy={riskBusy}
          onClose={() => {
            if (!riskBusy) setRiskModalOpen(false);
          }}
          onKeepAnyway={handleKeepAnyway}
          onDiscard={handleDiscard}
        />
      )}
    </div>
  );
}

export function InstalledGamePage() {
  const t = useGameT();
  const { code } = useParams<{ code: string }>();
  const query = useInstalledGame(code);

  if (!code) {
    return (
      <EmptyState title={t('installed.notFoundTitle')} description={t('installed.notFoundDesc')}>
        <Link to="/library" className={button}>{t('installed.backToLibrary')}</Link>
      </EmptyState>
    );
  }
  if (query.isPending) {
    return <LoadingState label={t('installed.loadingLabel')} ariaLabel={t('installed.loadingAria')} />;
  }
  if (query.isError || !query.data) {
    return (
      <ErrorState
        message={query.error instanceof Error ? query.error.message : t('installed.loadError')}
        retry={() => void query.refetch()}
        loading={query.isFetching}
      />
    );
  }

  return <InstalledGameView key={query.data.code} manifest={query.data} />;
}
