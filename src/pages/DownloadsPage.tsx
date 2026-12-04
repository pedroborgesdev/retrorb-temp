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

function bytes(value: number) {
  if (value < 1024) return `${value} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let amount = value / 1024;
  let unit = 0;
  while (amount >= 1024 && unit < units.length - 1) { amount /= 1024; unit += 1; }
  return `${amount.toLocaleString('pt-BR', { maximumFractionDigits: 1 })} ${units[unit]}`;
}

function formatSpeed(bps: number | null | undefined) {
  if (bps == null || !Number.isFinite(bps) || bps <= 0) return null;
  return `${bytes(bps)}/s`;
}

function statusLabel(task: DownloadTask) {
  if (task.status === 'queued') return 'Preparando';
  if (task.status === 'downloading') return 'Baixando';
  if (task.status === 'paused') return 'Pausado';
  if (task.status === 'scanning') return 'Verificando';
  if (task.status === 'completed') return 'Concluído';
  return 'Falhou';
}

export function DownloadsPage() {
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
      notify('Arquivo restaurado por sua conta e risco.');
      setRiskModalTarget(null);
    } catch (error) {
      notify(error instanceof Error ? error.message : 'Não foi possível restaurar o arquivo.');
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
      notify('Arquivo removido com segurança.');
      setRiskModalTarget(null);
    } catch (error) {
      notify(error instanceof Error ? error.message : 'Não foi possível remover o arquivo.');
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
      notify(error instanceof Error ? error.message : 'Não foi possível cancelar o download.');
    } finally {
      setCancelling(null);
    }
  }

  async function pauseTask(id: string) {
    setPausing(id);
    try {
      await pause(id);
    } catch (error) {
      notify(error instanceof Error ? error.message : 'Não foi possível pausar o download.');
    } finally {
      setPausing(null);
    }
  }

  async function resumeTask(id: string) {
    setRetrying(id);
    try {
      await resume(id);
    } catch (error) {
      notify(error instanceof Error ? error.message : 'Não foi possível retomar o download.');
    } finally {
      setRetrying(null);
    }
  }

  async function retryTask(id: string) {
    setRetrying(id);
    try {
      await retry(id);
    } catch (error) {
      notify(error instanceof Error ? error.message : 'Não foi possível retomar o download.');
    } finally {
      setRetrying(null);
    }
  }

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeading eyebrow="Progresso" title="Downloads" description="Acompanhe o progresso dos downloads em andamento." icon={ArrowDownToLine} palette="orange">
        {tasks.length > 0 && (
          <span className="inline-flex items-center gap-1.5 rounded-full border border-line bg-inset px-2.5 py-1 text-[10px] font-medium text-muted sm:px-3 sm:py-1.5 sm:text-[11px]">
            <span aria-hidden="true" className="size-1.5 rounded-full bg-brand-orange" />
            <strong className="font-mono font-semibold tabular-nums text-ink">{tasks.length}</strong>{' '}
            {tasks.length === 1 ? 'download' : 'downloads'}
          </span>
        )}
      </PageHeading>

      {!desktopApi.available && !tasks.length && (
        <div className="flex items-start gap-3 rounded-2xl border border-brand-orange/35 bg-surface px-3.5 py-2.5 shadow-sm sm:px-4 sm:py-3">
          <span aria-hidden="true" className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-brand-orange/15 text-brand-orange">
            <HardDriveDownload size={16} />
          </span>
          <div>
            <p className="text-xs font-semibold text-ink">Downloads gerenciados em ROMS/</p>
            <p className="mt-0.5 text-[11px] leading-4 text-muted sm:leading-5">
              Os jogos baixados são organizados em <code className="font-mono text-ink">ROMS/&lt;Console&gt;/&lt;RO1&gt;/</code> com o arquivo <code className="font-mono text-ink">retrorb.json</code> e aparecem automaticamente em Biblioteca.
            </p>
          </div>
        </div>
      )}

      {!tasks.length ? (
        <EmptyState
          icon={ArrowDownToLine}
          title="Nenhum download por aqui"
          description={
            'Escolha um arquivo na página de um jogo para iniciar o download em ROMS/.'
          }
        >
          <Link to="/explore" className={button}>Explorar jogos</Link>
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
            const liveSpeed = active ? formatSpeed(task.speedBytesPerSec) : null;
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
                    ? 'border-line bg-inset text-muted'
                    : failed
                      ? 'border-danger/30 bg-danger/15 text-danger'
                      : 'border-accent/30 bg-accent/15 text-accent';

            return (
              <article
                key={task.id}
                style={{ '--stagger': index } as CSSProperties}
                className="retro-rise relative overflow-hidden rounded-2xl border border-line bg-surface p-3.5 shadow-sm transition-shadow duration-200 hover:shadow-md sm:p-4"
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
                          <span className="inline-flex items-center gap-1 rounded-full border border-accent/30 bg-inset px-2 py-0.5 font-mono text-[10px] font-medium text-accent">
                            <Zap size={10} />
                            {activeConns} conexões
                          </span>
                        )}
                        {task.resumed && (active || failed) && (
                          <span className="inline-flex items-center rounded-full border border-line bg-inset px-2 py-0.5 text-[10px] font-medium text-muted">
                            Retomado
                          </span>
                        )}
                        {avScanning ? (
                          <span className="inline-flex items-center gap-1 rounded-full border border-accent/35 bg-accent/15 px-2.5 py-0.5 text-[10px] font-semibold text-accent">
                            <LoaderCircle size={11} className="animate-spin" />
                            Verificando segurança…
                          </span>
                        ) : avRisky ? (
                          <span className="inline-flex items-center gap-1 rounded-full border border-danger/35 bg-danger/15 px-2.5 py-0.5 text-[10px] font-semibold text-danger">
                            <ShieldAlert size={11} />
                            Risco detectado
                          </span>
                        ) : avClean ? (
                          <span className="inline-flex items-center gap-1 rounded-full border border-success/35 bg-success/15 px-2.5 py-0.5 text-[10px] font-semibold text-success">
                            <ShieldCheck size={11} />
                            Seguro
                          </span>
                        ) : avAccepted ? (
                          <span className="inline-flex items-center gap-1 rounded-full border border-brand-gold/40 bg-brand-gold/15 px-2.5 py-0.5 text-[10px] font-semibold text-brand-gold">
                            <Shield size={11} />
                            Risco aceito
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
                            {statusLabel(task)}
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
                            {bytes(task.receivedBytes)}
                            {task.totalBytes !== null && ` de ${bytes(task.totalBytes)}`}
                          </span>
                          <span className="flex items-center gap-2 tabular-nums">
                            {liveSpeed && <span className="text-ink">{liveSpeed}</span>}
                            <span>{percentage === null ? 'Tamanho desconhecido' : `${Math.round(percentage)}%`}</span>
                          </span>
                        </div>
                      </div>
                    )}

                    {avScanning && (
                      <div className="mt-2.5 flex items-center gap-2 rounded-xl border border-accent/30 bg-accent/10 px-3 py-2 text-xs text-accent">
                        <LoaderCircle size={13} className="shrink-0 animate-spin" />
                        <span>Download concluído. Verificando integridade e vírus localmente…</span>
                      </div>
                    )}

                    {avRisky && av && (
                      <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2.5 rounded-xl border border-danger/40 bg-danger/10 px-3 py-2.5">
                        <div className="min-w-0 flex-1 text-xs">
                          <p className="font-semibold text-danger">
                            Alerta de segurança{av.threat_name ? `: ${av.threat_name}` : ''}
                          </p>
                          <p className="mt-0.5 text-[11px] text-muted">
                            {av.status === 'quarantined'
                              ? 'Arquivo isolado em quarentena preventiva.'
                              : av.error || 'A verificação identificou possível risco ou foi inconclusiva.'}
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
                            Manter mesmo assim?
                          </button>
                        )}
                      </div>
                    )}

                    {task.error && <p role="alert" className="mt-2.5 text-xs text-danger">{task.error}</p>}
                    {task.destination && !avRisky && <p className="mt-2.5 break-all font-mono text-[10px] text-muted">Salvo em {task.destination}</p>}

                    <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[10px] text-muted">
                      <span>{getLabel(task.source)}{isDiscovered && !isAvailable(task.source) ? ' · fonte indisponível' : ''}</span>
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
                        className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-line bg-surface px-3.5 py-1.5 text-xs font-semibold text-ink shadow-xs transition-all duration-150 hover:border-muted/60 hover:bg-hover active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
                      >
                        {pausing === task.id ? <LoaderCircle size={13} className="animate-spin" /> : <Pause size={13} />}
                        Pausar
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
                        Retomar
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
                        Retomar
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={cancelling === task.id}
                      onClick={() => setConfirmCancel(task)}
                      className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/60 bg-danger px-3.5 py-1.5 text-xs font-semibold text-paper shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-danger sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
                    >
                      <Ban size={13} />
                      Cancelar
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
          title="Cancelar download?"
          onClose={() => {
            if (!cancelling) setConfirmCancel(null);
          }}
        >
          <p className="text-xs leading-6 text-muted sm:text-sm">
            Tem certeza de que deseja cancelar o download de{' '}
            <strong className="break-all font-semibold text-ink">“{confirmCancel.filename}”</strong>? O arquivo parcial salvo até o momento será removido.
          </p>
          <div className="mt-5 flex flex-wrap justify-end gap-2.5">
            <button
              type="button"
              className={button}
              disabled={cancelling === confirmCancel.id}
              onClick={() => setConfirmCancel(null)}
            >
              Manter download
            </button>
            <button
              type="button"
              disabled={cancelling === confirmCancel.id}
              onClick={() => void confirmCancelTask()}
              className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/60 bg-danger px-3.5 py-1.5 text-xs font-semibold text-paper shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-danger sm:min-h-10 sm:gap-2 sm:px-4 sm:py-2 sm:text-[13px]"
            >
              {cancelling === confirmCancel.id ? <LoaderCircle size={13} className="animate-spin" /> : <Ban size={13} />}
              Sim, cancelar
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
