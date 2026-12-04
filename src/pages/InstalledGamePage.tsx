import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { createPortal } from 'react-dom';
import { Link, useNavigate, useParams } from 'react-router-dom';
import {
  Check,
  ChevronRight,
  Copy,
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
import { aiApi, DEFAULT_HF_MODEL } from '../api/ai';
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
import { Artwork, button, EmptyState, ErrorState, LoadingState, Modal } from '../components/ui';
import { INSTALLED_GAMES_QUERY_KEY } from '../hooks/useInstalledGames';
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
  pickOriginalCoverUrl,
  rememberGameAccent,
  rgbToHex,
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
  const [liveStatus, setLiveStatus] = useState<GameEmulationStatus | null>(null);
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
  const [stopBusy, setStopBusy] = useState(false);
  const [box3dFailedUrl, setBox3dFailedUrl] = useState<string | null>(null);
  const actionsButtonRef = useRef<HTMLButtonElement>(null);
  const actionsMenuRef = useRef<HTMLDivElement>(null);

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

  const gameStatus = liveStatus ?? statusQuery.data ?? null;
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
    setLiveStatus(null);
  }, [manifest.code]);

  useEffect(() => {
    if (!isBrowser) return;
    return subscribeEmulationEvents((evt) => {
      if (evt.game_code !== manifest.code || !evt.game_status) return;
      const next = evt.game_status;
      setLiveStatus(next);
      queryClient.setQueryData(['game-emulation-status', manifest.code], next);
      if (next.state === 'running') {
        setLaunchModalOpen(false);
        void queryClient.invalidateQueries({ queryKey: ['installed-game', manifest.code] });
      } else if (next.state === 'failed') {
        setLaunchError(next.error || 'Falha ao iniciar o emulador.');
        setLaunchMissingFW(next.missing_firmware ?? []);
        setLaunchModalOpen(true);
      } else if (next.state === 'idle') {
        setStopBusy(false);
        void queryClient.invalidateQueries({ queryKey: ['installed-game', manifest.code] });
        void queryClient.invalidateQueries({ queryKey: ['game-emulation-profiles', manifest.code] });
      }
    });
  }, [isBrowser, manifest.code, queryClient]);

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
      const menuWidth = 224;
      const margin = 8;
      const openAbove = window.innerHeight - rect.bottom < 120 && rect.top > 120;
      const left = Math.max(margin, Math.min(rect.left, window.innerWidth - menuWidth - margin));
      setActionsMenuPos(
        openAbove
          ? { bottom: window.innerHeight - rect.top + 6, left, openAbove: true }
          : { top: rect.bottom + 6, left, openAbove: false },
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
      notify(err instanceof Error ? err.message : `Não foi possível abrir: ${manifest.install_dir}`);
    }
  };

  const handleLaunchGame = async () => {
    setLaunchError(null);
    setLaunchMissingFW([]);
    setLaunchStandaloneNote(null);
    setLaunchModalOpen(true);
    try {
      const next = await emulationApi.launchGame(manifest.code);
      setLiveStatus(next);
      queryClient.setQueryData(['game-emulation-status', manifest.code], next);
      if (next.state === 'running') {
        setLaunchModalOpen(false);
        await invalidateInstalled();
      }
    } catch (err) {
      if (err instanceof MissingFirmwareError) {
        setLaunchMissingFW(err.missingFirmware);
        setLaunchError(err.message);
        if (err.gameStatus) setLiveStatus(err.gameStatus);
      } else if (err instanceof ApiError && err.message.toLowerCase().includes('standalone')) {
        setLaunchStandaloneNote(err.message);
        setLaunchError(err.message);
      } else {
        setLaunchError(err instanceof Error ? err.message : 'Não foi possível iniciar o jogo.');
      }
    }
  };

  const handleStopGame = async () => {
    setStopBusy(true);
    try {
      const next = await emulationApi.stopGame(manifest.code, false);
      setLiveStatus(next);
      queryClient.setQueryData(['game-emulation-status', manifest.code], next);
      if (next.state === 'idle') {
        await invalidateInstalled();
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Não foi possível encerrar o jogo.');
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
          ? `${manifest.title} e seus saves foram removidos.`
          : `${manifest.title} foi desinstalado (saves preservados).`,
      );
      navigate('/library');
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Não foi possível desinstalar o jogo.');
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
  const themeCoverUrl = pickOriginalCoverUrl(
    manifest.images.original_icon?.url,
    manifest.images.icon?.url,
    manifest.images.box_3d?.url,
  );
  const bundleBannerUrl = safeUrl(manifest.images.banner?.url);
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
    if (bundleBannerUrl) list.push({ url: bundleBannerUrl, width: 720 });
    if (bundleBgUrl) list.push({ url: bundleBgUrl, width: 1280 });
    for (const s of screenshotUrls) {
      list.push({ url: s, width: 720 });
    }
    return list;
  }, [heroCoverSrc, themeCoverUrl, hasKnownGameAccent, bundleClearLogoUrl, bundleBannerUrl, bundleBgUrl, screenshotUrls]);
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

  const hfApiKey = useLibrary((s) => s.preferences.hfApiKey);
  const hfModel = useLibrary((s) => s.preferences.hfModel);
  const activeModel = hfModel.trim() || DEFAULT_HF_MODEL;
  const hasHfKey = Boolean(hfApiKey.trim());
  const savedAiDescription = meta.ai_description?.trim() || null;
  const savedAiModel = meta.ai_model?.trim() || null;

  const [descriptionMode, setDescriptionMode] = useState<'source' | 'ai'>(() =>
    savedAiDescription || hasHfKey ? 'ai' : 'source',
  );
  const [hasSwitchedMode, setHasSwitchedMode] = useState(false);
  const [userPickedAi, setUserPickedAi] = useState(false);
  const [allowServerToken, setAllowServerToken] = useState(false);
  const forceAiRefreshRef = useRef(false);

  useEffect(() => {
    setDescriptionMode(savedAiDescription || hasHfKey ? 'ai' : 'source');
    setHasSwitchedMode(false);
    setUserPickedAi(false);
    setAllowServerToken(false);
  }, [manifest.code, savedAiDescription, hasHfKey]);

  const aiTitle = (meta.name || manifest.title || '').trim();
  const sourceDescription = meta.description ?? null;
  const canRequestAi = Boolean(savedAiDescription) || hasHfKey || allowServerToken;
  const aiQuery = useQuery({
    queryKey: ['installed-ai-description', manifest.code, activeModel, sourceDescription ?? ''],
    queryFn: async ({ signal }) => {
      const forceRefresh = forceAiRefreshRef.current;
      forceAiRefreshRef.current = false;
      const res = await aiApi.describeGame(
        {
          apiKey: hfApiKey,
          model: activeModel,
          title: aiTitle,
          console: manifest.console || null,
          sourceDescription,
          forceRefresh,
        },
        signal,
      );
      if (res.available) {
        void invalidateInstalled();
      }
      return res;
    },
    initialData: savedAiDescription
      ? { available: true as const, description: savedAiDescription, model: savedAiModel || activeModel }
      : undefined,
    enabled: Boolean(!savedAiDescription && aiTitle && (hasHfKey || (descriptionMode === 'ai' && allowServerToken))),
    staleTime: Infinity,
    retry: false,
    refetchOnWindowFocus: false,
  });

  useEffect(() => {
    if (descriptionMode === 'ai' && !savedAiDescription && !userPickedAi && aiQuery.isError) {
      setDescriptionMode('source');
    }
  }, [descriptionMode, savedAiDescription, userPickedAi, aiQuery.isError]);

  const activeAiData = aiQuery.data && aiQuery.data.available ? aiQuery.data : null;
  const aiBlocks = useMemo(
    () => (activeAiData ? parseMarkdown(activeAiData.description) : []),
    [activeAiData],
  );

  const selectSourceMode = () => {
    setHasSwitchedMode(true);
    setUserPickedAi(false);
    setDescriptionMode('source');
  };

  const selectAiMode = () => {
    setHasSwitchedMode(true);
    setUserPickedAi(true);
    setDescriptionMode('ai');
    if (aiQuery.isError && canRequestAi) {
      void aiQuery.refetch();
    }
  };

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
  if (gameStatus?.core_name || manifest.active_emulation_profile) {
    infoRows.push({
      label: 'Emulador',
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
      label: 'Tempo jogado',
      value: formatPlayTimeSeconds(gameStatus?.total_play_time_seconds),
    });
  }
  infoRows.push({ label: 'Arquivos locais', value: String(manifest.files.length) });

  return (
    <div style={scopedThemeStyle} className="@container w-full min-w-0 space-y-4 transition-colors duration-300 @[640px]:space-y-5">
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
        className={`retro-rise retro-lume-rim relative isolate overflow-hidden rounded-2xl border border-line ${surfaceCardClass} p-4 shadow-sm @[560px]:p-5 @[920px]:p-6`}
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
                className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-line bg-inset/80 px-2.5 py-0.5 text-[11px] font-medium text-muted transition-colors hover:border-accent/50 hover:text-ink"
              >
                <Monitor size={11} className="shrink-0" />
                {manifest.console}
              </Link>
              {avScanning && (
                <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-accent/35 bg-accent/12 px-2.5 py-0.5 text-[11px] font-semibold text-accent">
                  <LoaderCircle size={11} className="shrink-0 animate-spin" />
                  Verificando segurança…
                </span>
              )}
              {avRisky && (
                <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-danger/45 bg-danger/15 px-2.5 py-0.5 text-[11px] font-semibold text-danger">
                  <ShieldAlert size={11} className="shrink-0" />
                  Risco detectado
                </span>
              )}
              {av?.status === 'clean' && (
                <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-success/40 bg-success/15 px-2.5 py-0.5 text-[11px] font-semibold text-success">
                  <ShieldCheck size={11} className="shrink-0" />
                  Seguro
                </span>
              )}
              {av?.status === 'accepted_risk' && (
                <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border border-amber-500/40 bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-semibold text-amber-400">
                  <Shield size={11} className="shrink-0" />
                  Risco aceito
                </span>
              )}
              <span
                title={manifest.code}
                className="inline-block max-w-[160px] truncate rounded-full border border-line bg-inset/80 px-2.5 py-0.5 font-mono text-[10px] font-medium text-muted @[680px]:max-w-[220px]"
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
                    {av?.status === 'quarantined' ? 'Arquivo isolado em quarentena' : 'Possível risco de segurança detectado'}
                  </p>
                  <p className="text-[11px] opacity-90">
                    {av?.threat_name || av?.error || 'Análise local identificou comportamento suspeito.'}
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
                  Verificando segurança…
                </button>
              ) : avRisky ? (
                <button
                  type="button"
                  onClick={() => setRiskModalOpen(true)}
                  className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/50 bg-danger px-4 py-1.5 text-xs font-semibold text-white shadow-md transition-all duration-150 hover:brightness-110 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-danger sm:min-h-10 sm:gap-2 sm:px-5 sm:py-2 sm:text-[13px]"
                >
                  <ShieldAlert size={14} />
                  Manter mesmo assim?
                </button>
              ) : isRunning || isStopping ? (
                <div className="flex flex-wrap items-center gap-2">
                  <span className="inline-flex min-h-9 items-center gap-1.5 rounded-[10px] border border-success/40 bg-success/15 px-3.5 py-1.5 text-xs font-semibold text-success sm:min-h-10">
                    <span aria-hidden="true" className="size-2 rounded-full bg-success animate-pulse" />
                    {isStopping ? 'Encerrando…' : 'Em execução'}
                  </span>
                  <button
                    type="button"
                    disabled={isStopping}
                    onClick={() => void handleStopGame()}
                    className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/50 bg-danger px-4 py-1.5 text-xs font-semibold text-white shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:opacity-50 sm:min-h-10 sm:text-[13px]"
                  >
                    <Square size={12} fill="currentColor" aria-hidden="true" />
                    Encerrar
                  </button>
                </div>
              ) : isPreparing ? (
                <button
                  type="button"
                  onClick={() => setLaunchModalOpen(true)}
                  className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-accent/35 bg-accent/15 px-4 py-1.5 text-xs font-semibold text-accent shadow-xs sm:min-h-10 sm:gap-2 sm:px-5 sm:py-2 sm:text-[13px]"
                >
                  <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                  Preparando jogo…
                </button>
              ) : (
                <button
                  type="button"
                  onClick={() => void handleLaunchGame()}
                  className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] bg-accent px-4 py-1.5 text-xs font-semibold text-on-accent shadow-md transition-all duration-150 hover:brightness-110 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-5 sm:py-2 sm:text-[13px]"
                >
                  <Play size={14} fill="currentColor" />
                  Jogar
                </button>
              )}
              <button
                ref={actionsButtonRef}
                type="button"
                aria-label="Mais opções"
                aria-haspopup="menu"
                aria-expanded={actionsMenuOpen}
                title="Mais opções"
                onClick={toggleActionsMenu}
                className={`inline-flex size-9 items-center justify-center rounded-[10px] border bg-surface text-muted transition-all duration-150 active:scale-[0.97] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:size-10 ${
                  actionsMenuOpen
                    ? 'border-accent bg-hover text-ink ring-1 ring-accent'
                    : 'border-line hover:border-muted/60 hover:bg-hover hover:text-ink'
                }`}
              >
                <MoreVertical size={16} aria-hidden="true" />
              </button>
            </div>
          </div>

          {clearLogoUrl && !clearLogoFailed && (
            <div className="hidden items-center justify-center @[920px]:col-start-3 @[920px]:row-span-2 @[920px]:row-start-1 @[920px]:flex @[920px]:pr-4 @[1120px]:pr-10">
              <img
                ref={clearLogoImgRef}
                src={clearLogoUrl}
                alt={manifest.title}
                loading="eager"
                decoding="async"
                referrerPolicy="no-referrer"
                onLoad={() => setClearLogoState({ url: clearLogoUrl, loaded: true, failed: false })}
                onError={() => setClearLogoState({ url: clearLogoUrl, loaded: false, failed: true })}
                className={`max-h-[144px] max-w-full object-contain object-center drop-shadow-[0_6px_18px_rgba(0,0,0,0.45)] transition-opacity duration-300 @[1120px]:max-h-[180px] ${
                  clearLogoLoaded ? 'opacity-100' : 'opacity-0'
                }`}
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
          <section className={`retro-rise grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-3 rounded-2xl border border-line ${surfaceCardClass} p-4 shadow-sm sm:p-5`}>
            <h2 className="font-display text-sm font-semibold tracking-tight text-ink sm:text-base">Sobre este jogo</h2>
            {aiTitle && (
              <div
                role="group"
                aria-label="Origem da descrição"
                className="relative inline-grid grid-cols-2 rounded-xl border border-line bg-inset/80 p-0.5 text-[11px] font-medium"
              >
                <span
                  aria-hidden="true"
                  className={`pointer-events-none absolute inset-y-0.5 left-0.5 w-[calc(50%-2px)] rounded-[9px] transition-[transform,background-color,box-shadow] duration-300 ease-[cubic-bezier(0.16,1,0.3,1)] ${
                    descriptionMode === 'ai'
                      ? 'translate-x-full bg-accent shadow-xs'
                      : 'translate-x-0 bg-surface shadow-xs'
                  }`}
                />
                <button
                  type="button"
                  aria-pressed={descriptionMode === 'source'}
                  onClick={selectSourceMode}
                  className={`relative z-10 inline-flex min-w-[66px] items-center justify-center rounded-[9px] px-2.5 py-1 transition-colors duration-200 ${
                    descriptionMode === 'source' ? 'text-ink' : 'text-muted hover:text-ink'
                  }`}
                >
                  Fonte
                </button>
                <button
                  type="button"
                  aria-pressed={descriptionMode === 'ai'}
                  onClick={selectAiMode}
                  className={`relative z-10 inline-flex min-w-[66px] items-center justify-center gap-1 rounded-[9px] px-2.5 py-1 transition-colors duration-200 ${
                    descriptionMode === 'ai' ? 'text-on-accent' : 'text-muted hover:text-ink'
                  }`}
                >
                  <Sparkles
                    size={12}
                    aria-hidden="true"
                    className={`transition-transform duration-300 ${descriptionMode === 'ai' ? 'scale-110' : 'scale-100'}`}
                  />
                  IA
                </button>
              </div>
            )}
            <div className="col-span-full min-w-0">
              {descriptionMode === 'source' ? (
                <div key="source" className={`space-y-3 ${hasSwitchedMode ? 'retro-desc-from-left' : ''}`}>
                  <MarkdownContent blocks={descriptionBlocks} />
                  {!meta.description && aiTitle && (
                    <div>
                      <button
                        type="button"
                        onClick={selectAiMode}
                        className={`${button} rounded-[10px]`}
                      >
                        <Sparkles size={13} className="text-accent" aria-hidden="true" />
                        Gerar descrição com IA
                      </button>
                    </div>
                  )}
                </div>
              ) : (
                <div key="ai" className={hasSwitchedMode ? 'retro-desc-from-right' : ''}>
                  {!canRequestAi ? (
                    <div className="flex flex-col items-start gap-3 rounded-xl border border-dashed border-line bg-inset/50 p-4">
                      <div className="flex items-start gap-2.5">
                        <Sparkles size={16} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
                        <div className="space-y-1 text-xs leading-5 text-muted">
                          <div className="font-medium text-ink">Chave do Hugging Face não configurada</div>
                          <div>
                            Informe sua chave em Configurações → IA para gerar descrições com o modelo{' '}
                            <code className="rounded border border-line bg-surface px-1 py-0.5 font-mono text-[11px] text-ink">{activeModel}</code>.
                          </div>
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        <Link
                          to="/settings?tab=ia"
                          className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] bg-accent px-3.5 py-1.5 text-xs font-semibold text-on-accent shadow-sm transition-all duration-150 hover:brightness-110"
                        >
                          Configurar IA
                        </Link>
                        <button
                          type="button"
                          className={button}
                          onClick={() => setAllowServerToken(true)}
                        >
                          Tentar com chave do servidor
                        </button>
                      </div>
                    </div>
                  ) : aiQuery.isPending || aiQuery.isFetching ? (
                    <div className="flex items-center gap-2.5 py-4 text-xs text-muted">
                      <LoaderCircle size={15} className="animate-spin text-accent" aria-hidden="true" />
                      <span>Gerando descrição com <strong className="font-mono font-medium text-ink">{activeModel}</strong>…</span>
                    </div>
                  ) : aiQuery.error ? (
                    <div className="space-y-3">
                      <ErrorState
                        message={aiQuery.error instanceof Error ? aiQuery.error.message : 'Não foi possível gerar a descrição.'}
                        retry={() => void aiQuery.refetch()}
                        loading={aiQuery.isFetching}
                      />
                      <div>
                        <Link to="/settings?tab=ia" className="text-xs font-medium text-accent hover:underline">
                          Configurar IA
                        </Link>
                      </div>
                    </div>
                  ) : activeAiData ? (
                    <div key={`ai-ready:${aiQuery.dataUpdatedAt}`} className="space-y-3">
                      <MarkdownContent blocks={aiBlocks} />
                      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/60 pt-2.5 text-[11px] text-muted">
                        <span>
                          Gerado por <strong className="font-mono font-medium text-ink">{activeAiData.model || activeModel}</strong>
                        </span>
                        <button
                          type="button"
                          disabled={aiQuery.isFetching}
                          onClick={() => {
                            forceAiRefreshRef.current = true;
                            void aiQuery.refetch();
                          }}
                          className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-inset/80 px-2.5 py-1 text-[11px] font-medium text-ink transition-colors hover:bg-hover disabled:opacity-40"
                        >
                          <RotateCw size={12} className={aiQuery.isFetching ? 'animate-spin' : ''} aria-hidden="true" />
                          Regerar
                        </button>
                      </div>
                    </div>
                  ) : null}
                </div>
              )}
            </div>
          </section>
        </div>

        <aside className="retro-rise min-w-0 overflow-hidden rounded-2xl border border-line bg-surface shadow-sm @[820px]:sticky @[820px]:top-4">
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

      {actionsMenuOpen &&
        actionsMenuPos &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            ref={actionsMenuRef}
            role="menu"
            aria-label="Opções do jogo"
            style={{
              ...scopedThemeStyle,
              top: actionsMenuPos.top,
              bottom: actionsMenuPos.bottom,
              left: actionsMenuPos.left,
            }}
            className={`${actionsMenuPos.openAbove ? 'retro-menu-up' : 'retro-menu-down'} fixed z-50 w-56 rounded-[12px] border border-line bg-surface p-1 text-xs text-ink shadow-xl sm:text-[13px]`}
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
              Configurar emulador
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => void handleOpenLocation()}
              className="flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left font-medium text-ink transition-colors duration-100 hover:bg-hover"
            >
              <FolderOpen size={15} className="shrink-0 text-muted" aria-hidden="true" />
              Abrir local do arquivo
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
              Desinstalar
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
          title={`Desinstalar · ${manifest.title}`}
          onClose={() => {
            if (!uninstallBusy) setUninstallModalOpen(false);
          }}
        >
          <div className="space-y-4">
            <p className="text-xs leading-5 text-muted">
              Os arquivos baixados deste jogo serão removidos permanentemente do disco. Esta ação não pode ser desfeita.
            </p>
            <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-line bg-inset/50 p-3 text-xs">
              <input
                type="checkbox"
                checked={deleteSavesWithGame}
                onChange={(e) => setDeleteSavesWithGame(e.target.checked)}
                className="mt-0.5 accent-[var(--retro-danger)]"
              />
              <span className="leading-5 text-ink">
                Também apagar saves, save states e configurações do emulador deste jogo
                <span className="block text-[11px] text-muted">
                  Se desmarcado, seu progresso será preservado separadamente em emulators/retroarch/preserved-saves.
                </span>
              </span>
            </label>
            <div className="rounded-xl border border-line bg-inset/70 p-3">
              <div className="mb-1 flex items-center gap-1.5 text-[11px] font-medium text-muted">
                <FolderOpen size={13} className="shrink-0 text-accent" aria-hidden="true" />
                Pasta que será removida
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
                Cancelar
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
                Desinstalar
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

  return <InstalledGameView key={query.data.code} manifest={query.data} />;
}
