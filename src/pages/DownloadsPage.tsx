import { useState, type CSSProperties } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import {
  ArrowDownToLine,
  Ban,
  CheckCircle2,
  CircleX,
  HardDriveDownload,
  LoaderCircle,
  Pause,
  Play,
  RotateCw,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Zap,
} from 'lucide-react';
import { Link } from 'react-router-dom';
import definitiveWallpaperUrl from '../assets/wallpapers/definitive.png';
import { useDownloads } from '../store/useDownloads';
import { useLibrary } from '../store/useLibrary';
import { useProviders } from '../hooks/useProviders';
import { INSTALLED_GAMES_QUERY_KEY, useInstalledGames } from '../hooks/useInstalledGames';
import { libraryApi } from '../api/library';
import type { AntivirusReport, DownloadTask, InstalledGameManifest } from '../types/contracts';
import { shortDate, gamePath } from '../lib/format';
import { Artwork, button, EmptyState, Modal } from '../components/ui';
import { AntivirusRiskModal, isAntivirusRisky, isAntivirusScanning } from '../components/AntivirusRiskModal';
import { desktopApi } from '../api/desktop';
import { PageHeading } from '../components/PageHeading';
import { PageBackdrop } from '../components/PageBackdrop';
import { useLocale, type Locale } from '../i18n';
import { useGameT, type GameMessageKey } from '../i18n/game';

function bytes(value: number, locale: Locale) {
  if (value < 1024) return `${value} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let amount = value / 1024;
  let unit = 0;
  while (amount >= 1024 && unit < units.length - 1) { amount /= 1024; unit += 1; }
  return `${amount.toLocaleString(locale, { maximumFractionDigits: 1 })} ${units[unit]}`;
}

function formatSpeed(bps: number | null | undefined, locale: Locale) {
  if (bps == null || !Number.isFinite(bps) || bps <= 0) return null;
  return `${bytes(bps, locale)}/s`;
}

function statusLabelKey(task: DownloadTask): GameMessageKey {
  if (task.status === 'queued') return 'downloads.statusQueued';
  if (task.status === 'downloading') return 'downloads.statusDownloading';
  if (task.status === 'paused') return 'downloads.statusPaused';
  if (task.status === 'scanning') return 'downloads.statusScanning';
  if (task.status === 'completed') return 'downloads.statusCompleted';
  return 'downloads.statusFailed';
}

export function DownloadsPage() {
  const t = useGameT();
  const locale = useLocale();
  const queryClient = useQueryClient();
  const tasks = useDownloads((state) => state.tasks);
  const { getLabel, isAvailable, isDiscovered } = useProviders();
  const { data: installedData } = useInstalledGames();
  const pause = useDownloads((state) => state.pause);
  const resume = useDownloads((state) => state.resume);
  const cancel = useDownloads((state) => state.cancel);
  const retry = useDownloads((state) => state.retry);
  const notify = useLibrary((state) => state.setNotice);
  const [confirmCancel, setConfirmCancel] = useState<DownloadTask | null>(null);
  const [cancelling, setCancelling] = useState<string | null>(null);
  const [pausing, setPausing] = useState<string | null>(null);
  const [retrying, setRetrying] = useState<string | null>(null);
  const [riskModalTarget, setRiskModalTarget] = useState<{
    code: string;
    title: string;
    filename: string;
    report: AntivirusReport;
  } | null>(null);
  const [riskBusy, setRiskBusy] = useState(false);

  const installedByCode = new Map<string, InstalledGameManifest>();
  for (const m of installedData?.games ?? []) {
    installedByCode.set(m.code, m);
  }

  async function handleKeepRisky() {
    if (!riskModalTarget) return;
    setRiskBusy(true);
    try {
      await libraryApi.keepRiskyInstalled(riskModalTarget.code);
      await queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY });
      await queryClient.invalidateQueries({ queryKey: ['installed-game', riskModalTarget.code] });
      notify(t('downloads.restoredRiskyNotice'));
      setRiskModalTarget(null);
    } catch (error) {
      notify(error instanceof Error ? error.message : t('downloads.restoreError'));
    } finally {
      setRiskBusy(false);
    }
  }

  async function handleDiscardRisky() {
    if (!riskModalTarget) return;
    setRiskBusy(true);
    try {
      await libraryApi.discardQuarantinedInstalled(riskModalTarget.code);
      await queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY });
      notify(t('downloads.discardedNotice'));
      setRiskModalTarget(null);
    } catch (error) {
      notify(error instanceof Error ? error.message : t('downloads.discardError'));
    } finally {
      setRiskBusy(false);
    }
  }

  async function confirmCancelTask() {
    if (!confirmCancel) return;
    const targetId = confirmCancel.id;
    setCancelling(targetId);
    try {
      await cancel(targetId);
      setConfirmCancel(null);
    } catch (error) {
      notify(error instanceof Error ? error.message : t('downloads.cancelError'));
    } finally {
      setCancelling(null);
    }
  }

  async function pauseTask(id: string) {
    setPausing(id);
    try {
      await pause(id);
    } catch (error) {
      notify(error instanceof Error ? error.message : t('downloads.pauseError'));
    } finally {
      setPausing(null);
    }
  }

  async function resumeTask(id: string) {
    setRetrying(id);
    try {
      await resume(id);
    } catch (error) {
      notify(error instanceof Error ? error.message : t('downloads.resumeError'));
    } finally {
      setRetrying(null);
    }
  }

  async function retryTask(id: string) {
    setRetrying(id);
    try {
      await retry(id);
    } catch (error) {
      notify(error instanceof Error ? error.message : t('downloads.resumeError'));
    } finally {
      setRetrying(null);
    }
  }

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageBackdrop src={definitiveWallpaperUrl} />
      <PageHeading eyebrow={t('downloads.eyebrow')} title={t('downloads.title')} description={t('downloads.description')} icon={ArrowDownToLine} palette="orange">
        {tasks.length > 0 && (
          <span className="retro-glass-subtle inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[10px] font-medium text-muted sm:px-3 sm:py-1.5 sm:text-[11px]">
            <span aria-hidden="true" className="size-1.5 rounded-full bg-brand-orange" />
            <strong className="font-mono font-semibold tabular-nums text-ink">{tasks.length}</strong>{' '}
            {t(tasks.length === 1 ? 'downloads.countOne' : 'downloads.countOther')}
          </span>
        )}
      </PageHeading>

      {!desktopApi.available && !tasks.length && (
        <div className="retro-glass flex items-start gap-3 rounded-2xl border border-brand-orange/35 px-3.5 py-2.5 shadow-sm sm:px-4 sm:py-3">
          <span aria-hidden="true" className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-brand-orange/15 text-brand-orange">
            <HardDriveDownload size={16} />
          </span>
          <div>
            <p className="text-xs font-semibold text-ink">{t('downloads.managedTitle')}</p>
            <p className="mt-0.5 text-[11px] leading-4 text-muted sm:leading-5">
              {t('downloads.managedBeforePath')}
              <code className="font-mono text-ink">ROMS/&lt;Console&gt;/&lt;RO1&gt;/</code>
              {t('downloads.managedBetween')}
              <code className="font-mono text-ink">retrorb.json</code>
              {t('downloads.managedAfterManifest')}
            </p>
          </div>
        </div>
      )}

      {!tasks.length ? (
        <EmptyState
          icon={ArrowDownToLine}
          title={t('downloads.emptyTitle')}
          description={t('downloads.emptyDesc')}
        >
          <Link to="/explore" className={button}>{t('downloads.exploreGames')}</Link>
        </EmptyState>
      ) : (
        <div className="space-y-2.5 sm:space-y-3">
          {tasks.map((task, index) => {
            const matchedManifest = task.romCode ? installedByCode.get(task.romCode) : undefined;
            const av = matchedManifest?.antivirus ?? task.antivirus ?? null;
            const avScanning = task.status === 'scanning' || isAntivirusScanning(av);
            const avRisky = isAntivirusRisky(av);
            const avClean = av?.status === 'clean';
            const avAccepted = av?.status === 'accepted_risk';
            const active = task.status === 'queued' || task.status === 'downloading';
            const paused = task.status === 'paused';
            const failed = task.status === 'failed';
            const showProgress = active || paused || failed;
            const percentage = task.totalBytes && task.totalBytes > 0 ? Math.min(100, (task.receivedBytes / task.totalBytes) * 100) : null;
            const progressWidth = percentage === null ? 0 : percentage;
            const liveSpeed = active ? formatSpeed(task.speedBytesPerSec, locale) : null;
            const activeConns = active && task.activeConnections && task.activeConnections > 0 ? task.activeConnections : null;
            const topBar = avRisky
              ? 'bg-danger'
              : avScanning
                ? 'bg-accent'
                : task.status === 'completed'
                  ? 'bg-success'
                  : paused
                    ? 'bg-muted/60'
                    : failed
                      ? 'bg-danger'
                      : 'bg-accent';
            const statusTone = avRisky
              ? 'border-danger/35 bg-danger/15 text-danger'
              : avScanning
                ? 'border-accent/35 bg-accent/15 text-accent'
                : task.status === 'completed'
                  ? 'border-success/30 bg-success/15 text-success'
                  : paused
                    ? 'retro-glass-subtle text-muted'
                    : failed
                      ? 'border-danger/30 bg-danger/15 text-danger'
                      : 'border-accent/30 bg-accent/15 text-accent';

            return (
              <article
                key={task.id}
                style={{ '--stagger': index } as CSSProperties}
                className="retro-rise retro-glass relative overflow-hidden rounded-2xl border p-3.5 shadow-sm transition-shadow duration-200 hover:shadow-md sm:p-4"
              >
                <span aria-hidden="true" className={`pointer-events-none absolute inset-x-0 top-0 h-[2px] ${topBar}`} />
                <div className="flex items-start gap-3 sm:gap-4">
                  <Artwork src={task.icon} title={task.title} className="h-14 w-11 shrink-0 rounded-xl bg-inset/70 sm:h-16 sm:w-12" fit="contain" />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-start justify-between gap-2 sm:gap-3">
                      <div className="min-w-0">
                        <h2 className="truncate font-display text-xs font-semibold tracking-tight sm:text-sm">
                          <Link
                            to={matchedManifest ? `/library/game/${encodeURIComponent(matchedManifest.code)}` : gamePath({ source: task.source, url: task.gameUrl })}
                            className="text-ink transition-colors hover:text-accent"
                          >
                            {task.title}
                          </Link>
                        </h2>
                        <p className="mt-0.5 break-all font-mono text-[11px] text-muted sm:text-xs">{task.filename}</p>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5">
                        {active && activeConns && activeConns > 1 && (
                          <span className="retro-glass-subtle inline-flex items-center gap-1 rounded-full border border-accent/30 px-2 py-0.5 font-mono text-[10px] font-medium text-accent">
                            <Zap size={10} />
                            {t('downloads.connections', { count: activeConns })}
                          </span>
                        )}
                        {task.resumed && (active || failed) && (
                          <span className="retro-glass-subtle inline-flex items-center rounded-full border px-2 py-0.5 text-[10px] font-medium text-muted">
                            {t('downloads.resumed')}
                          </span>
                        )}
                        {avScanning ? (
                          <span className="inline-flex items-center gap-1 rounded-full border border-accent/35 bg-accent/15 px-2.5 py-0.5 text-[10px] font-semibold text-accent">
                            <LoaderCircle size={11} className="animate-spin" />
                            {t('av.scanning')}
                          </span>
                        ) : avRisky ? (
                          <span className="inline-flex items-center gap-1 rounded-full border border-danger/35 bg-danger/15 px-2.5 py-0.5 text-[10px] font-semibold text-danger">
                            <ShieldAlert size={11} />
                            {t('av.riskDetected')}
                          </span>
                        ) : avClean ? (
                          <span className="inline-flex items-center gap-1 rounded-full border border-success/35 bg-success/15 px-2.5 py-0.5 text-[10px] font-semibold text-success">
                            <ShieldCheck size={11} />
                            {t('av.safe')}
                          </span>
                        ) : avAccepted ? (
                          <span className="inline-flex items-center gap-1 rounded-full border border-brand-gold/40 bg-brand-gold/15 px-2.5 py-0.5 text-[10px] font-semibold text-brand-gold">
                            <Shield size={11} />
                            {t('av.riskAccepted')}
                          </span>
                        ) : (
                          <span className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10px] font-semibold sm:gap-1.5 sm:px-2.5 sm:py-1 ${statusTone}`}>
                            {active ? (
                              <LoaderCircle size={11} className="animate-spin" />
                            ) : paused ? (
                              <Pause size={11} />
                            ) : task.status === 'completed' ? (
                              <CheckCircle2 size={11} />
                            ) : (
                              <CircleX size={11} />
                            )}
                            {t(statusLabelKey(task))}
                          </span>
                        )}
                      </div>
                    </div>

                    {showProgress && (
                      <div className="mt-3">
                        <div className="h-1.5 overflow-hidden rounded-full bg-inset sm:h-2">
                          <div
                            className={`h-full rounded-full transition-[width] duration-300 ease-out ${failed ? 'bg-danger' : paused ? 'bg-muted/70' : 'bg-accent'}`}
                            style={{ width: `${progressWidth}%` }}
                          />
                        </div>
                        <div className="mt-1.5 flex justify-between gap-3 font-mono text-[10px] text-muted">
                          <span>
                            {task.totalBytes !== null
                              ? t('downloads.progressOf', {
                                  received: bytes(task.receivedBytes, locale),
                                  total: bytes(task.totalBytes, locale),
                                })
                              : bytes(task.receivedBytes, locale)}
                          </span>
                          <span className="flex items-center gap-2 tabular-nums">
                            {liveSpeed && <span className="text-ink">{liveSpeed}</span>}
                            <span>{percentage === null ? t('downloads.unknownSize') : `${Math.round(percentage)}%`}</span>
                          </span>
                        </div>
                      </div>
                    )}

                    {avScanning && (
                      <div className="mt-2.5 flex items-center gap-2 rounded-xl border border-accent/30 bg-accent/10 px-3 py-2 text-xs text-accent">
                        <LoaderCircle size={13} className="shrink-0 animate-spin" />
                        <span>{t('downloads.avScanningBanner')}</span>
                      </div>
                    )}

                    {avRisky && av && (
                      <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2.5 rounded-xl border border-danger/40 bg-danger/10 px-3 py-2.5">
                        <div className="min-w-0 flex-1 text-xs">
                          <p className="font-semibold text-danger">
                            {av.threat_name
                              ? t('downloads.avAlertTitleWithThreat', { threat: av.threat_name })
                              : t('downloads.avAlertTitle')}
                          </p>
                          <p className="mt-0.5 text-[11px] text-muted">
                            {av.status === 'quarantined'
                              ? t('downloads.avQuarantinedDesc')
                              : av.error || t('downloads.avInconclusiveDesc')}
                          </p>
                        </div>
                        {task.romCode && (
                          <button
                            type="button"
                            onClick={() =>
                              setRiskModalTarget({
                                code: task.romCode!,
                                title: task.title,
                                filename: task.filename,
                                report: av,
                              })
                            }
                            className="inline-flex min-h-8 items-center gap-1.5 rounded-lg border border-danger/50 bg-danger px-3 py-1 text-xs font-semibold text-paper shadow-xs transition hover:brightness-110"
                          >
                            <ShieldAlert size={13} />
                            {t('av.keepAnywayPrompt')}
                          </button>
                        )}
                      </div>
                    )}

                    {task.error && <p role="alert" className="mt-2.5 text-xs text-danger">{task.error}</p>}
                    {task.destination && !avRisky && <p className="mt-2.5 break-all font-mono text-[10px] text-muted">{t('downloads.savedTo', { path: task.destination })}</p>}

                    <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-muted">
                      <span>
                        {isDiscovered && !isAvailable(task.source)
                          ? t('game.sourceUnavailableTag', { source: getLabel(task.source) })
                          : getLabel(task.source)}
                      </span>
                      <span>{shortDate(task.startedAt)}</span>
                      {task.size && <span className="font-mono">{task.size}</span>}
                    </div>
                  </div>
                </div>

                {(active || paused || failed) && (
                  <div className="mt-3 flex flex-wrap justify-end gap-2 border-t border-line pt-2.5">
                    {active && task.id.startsWith('srv-') && (
                      <button
                        type="button"
                        disabled={pausing === task.id || cancelling === task.id}
                        onClick={() => void pauseTask(task.id)}
                        className="retro-glass-interactive inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border px-3.5 py-1.5 text-xs font-semibold text-ink shadow-xs transition-all duration-150 hover:border-muted/60 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
                      >
                        {pausing === task.id ? <LoaderCircle size={13} className="animate-spin" /> : <Pause size={13} />}
                        {t('downloads.pause')}
                      </button>
                    )}
                    {paused && (
                      <button
                        type="button"
                        disabled={retrying === task.id || cancelling === task.id}
                        onClick={() => void resumeTask(task.id)}
                        className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] bg-accent px-3.5 py-1.5 text-xs font-semibold text-on-accent shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
                      >
                        {retrying === task.id ? <LoaderCircle size={13} className="animate-spin" /> : <Play size={13} fill="currentColor" />}
                        {t('downloads.resume')}
                      </button>
                    )}
                    {failed && (
                      <button
                        type="button"
                        disabled={retrying === task.id || cancelling === task.id}
                        onClick={() => void retryTask(task.id)}
                        className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] bg-accent px-3.5 py-1.5 text-xs font-semibold text-on-accent shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
                      >
                        {retrying === task.id ? <LoaderCircle size={13} className="animate-spin" /> : <RotateCw size={13} />}
                        {t('downloads.resume')}
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={cancelling === task.id}
                      onClick={() => setConfirmCancel(task)}
                      className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/60 bg-danger px-3.5 py-1.5 text-xs font-semibold text-paper shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-danger sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
                    >
                      <Ban size={13} />
                      {t('common.cancel')}
                    </button>
                  </div>
                )}
              </article>
            );
          })}
        </div>
      )}

      {confirmCancel && (
        <Modal
          title={t('downloads.cancelModalTitle')}
          onClose={() => {
            if (!cancelling) setConfirmCancel(null);
          }}
        >
          <p className="text-xs leading-6 text-muted sm:text-sm">
            {t('downloads.cancelModalBefore')}
            <strong className="break-all font-semibold text-ink">
              {t('downloads.cancelModalFilename', { filename: confirmCancel.filename })}
            </strong>
            {t('downloads.cancelModalAfter')}
          </p>
          <div className="mt-5 flex flex-wrap justify-end gap-2.5">
            <button
              type="button"
              className={button}
              disabled={cancelling === confirmCancel.id}
              onClick={() => setConfirmCancel(null)}
            >
              {t('downloads.keepDownload')}
            </button>
            <button
              type="button"
              disabled={cancelling === confirmCancel.id}
              onClick={() => void confirmCancelTask()}
              className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/60 bg-danger px-3.5 py-1.5 text-xs font-semibold text-paper shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-danger sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
            >
              {cancelling === confirmCancel.id ? <LoaderCircle size={13} className="animate-spin" /> : <Ban size={13} />}
              {t('downloads.confirmCancel')}
            </button>
          </div>
        </Modal>
      )}

      {riskModalTarget && (
        <AntivirusRiskModal
          title={riskModalTarget.title}
          filename={riskModalTarget.filename}
          report={riskModalTarget.report}
          busy={riskBusy}
          onClose={() => setRiskModalTarget(null)}
          onKeepAnyway={handleKeepRisky}
          onDiscard={handleDiscardRisky}
        />
      )}
    </div>
  );
}
