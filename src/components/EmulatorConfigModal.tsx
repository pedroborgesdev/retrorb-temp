import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  Check,
  Cpu,
  ExternalLink,
  LoaderCircle,
  RotateCcw,
  ShieldAlert,
} from 'lucide-react';
import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  emulationApi,
  EmulationConflictError,
  type CoreVersionInfo,
  type SaveConflictDetails,
} from '../api/emulation';
import { INSTALLED_GAMES_QUERY_KEY } from '../hooks/useInstalledGames';
import { useLocale } from '../i18n';
import { emulationT, useEmulationT, type EmulationKey } from '../i18n/emulation';
import { useLibrary } from '../store/useLibrary';
import { RetroArchIcon } from './RetroArchIcon';
import { button, ErrorState, LoadingState, Modal, primaryButton } from './ui';

export type ConflictResolutionStrategy = 'restore_existing' | 'import_current' | 'cancel';

type TranslateFn = (key: EmulationKey, params?: Record<string, string | number>) => string;

export function getConflictStrategyOptions(t: TranslateFn): ReadonlyArray<{
  strategy: ConflictResolutionStrategy;
  label: string;
  description: string;
  isDefault?: boolean;
}> {
  return [
    {
      strategy: 'restore_existing',
      label: t('config.conflict.restore.label'),
      description: t('config.conflict.restore.description'),
      isDefault: true,
    },
    {
      strategy: 'import_current',
      label: t('config.conflict.import.label'),
      description: t('config.conflict.import.description'),
    },
    {
      strategy: 'cancel',
      label: t('config.conflict.cancel.label'),
      description: t('config.conflict.cancel.description'),
    },
  ];
}

export const CONFLICT_STRATEGY_OPTIONS = getConflictStrategyOptions(emulationT);

export function formatPlayTimeSeconds(totalSeconds?: number): string {
  const sec = Math.max(0, Math.floor(totalSeconds ?? 0));
  if (sec < 60) return `${sec}s`;
  const mins = Math.floor(sec / 60);
  const hours = Math.floor(mins / 60);
  if (hours === 0) return `${mins} min`;
  const remMins = mins % 60;
  return remMins > 0 ? `${hours}h ${remMins}min` : `${hours}h`;
}

export function EmulatorConfigModal({
  code,
  title,
  isRunning,
  onClose,
  onSwitched,
}: {
  code: string;
  title: string;
  isRunning: boolean;
  onClose: () => void;
  onSwitched: () => void;
}) {
  const t = useEmulationT();
  const locale = useLocale();
  const queryClient = useQueryClient();
  const notify = useLibrary((s) => s.setNotice);
  const conflictStrategyOptions = useMemo(() => getConflictStrategyOptions(t), [t]);

  const [selectedKey, setSelectedKey] = useState<string>('');
  const [switching, setSwitching] = useState(false);
  const [switchError, setSwitchError] = useState<string | null>(null);
  const [conflict, setConflict] = useState<SaveConflictDetails | null>(null);

  const profilesQuery = useQuery({
    queryKey: ['game-emulation-profiles', code],
    queryFn: ({ signal }) => emulationApi.getGameProfiles(code, signal),
    enabled: typeof window !== 'undefined',
  });

  const data = profilesQuery.data;

  const installedOptions = useMemo(() => {
    if (!data) return [] as Array<{ coreName: string; version: CoreVersionInfo }>;
    const list: Array<{ coreName: string; version: CoreVersionInfo }> = [];
    for (const core of data.compatible_cores) {
      for (const ver of core.versions ?? []) {
        if (ver.installed) {
          list.push({ coreName: core.display_name, version: ver });
        }
      }
    }
    return list;
  }, [data]);

  const activeProfile = data?.profiles.find((p) => p.active) ?? null;

  const optionId = (coreId: string, installKey: string) => `${coreId}::${installKey}`;
  const currentOptionId = activeProfile?.manifest.core.id
    ? optionId(
        activeProfile.manifest.core.id,
        activeProfile.manifest.core.buildId && activeProfile.manifest.core.buildId !== activeProfile.manifest.core.version
          ? `${activeProfile.manifest.core.version}-${activeProfile.manifest.core.buildId}`
          : activeProfile.manifest.core.version,
      )
    : '';

  const effectiveSelected = selectedKey || currentOptionId || (installedOptions[0] ? optionId(installedOptions[0].version.core_id, installedOptions[0].version.install_key) : '');

  const selectedEntry = installedOptions.find(
    ({ version }) => optionId(version.core_id, version.install_key) === effectiveSelected,
  ) ?? null;

  const findProfileForCoreVersion = (v: CoreVersionInfo) =>
    data?.profiles.find(
      (p) =>
        p.manifest.core.id === v.core_id &&
        ((p.manifest.core.sha256 && v.sha256 && p.manifest.core.sha256 === v.sha256) ||
          p.manifest.core.version === v.version),
    );

  async function executeSwitch(conflictStrategy?: ConflictResolutionStrategy) {
    if (!selectedEntry) return;
    if (conflictStrategy === 'cancel') {
      setConflict(null);
      return;
    }
    setSwitchError(null);
    setSwitching(true);
    try {
      const res = await emulationApi.switchGameProfile(code, {
        core_id: selectedEntry.version.core_id,
        core_version: selectedEntry.version.version,
        core_build_id: selectedEntry.version.build_id,
        core_install_key: selectedEntry.version.install_key,
        conflict_strategy: conflictStrategy,
      });
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['game-emulation-profiles', code] }),
        queryClient.invalidateQueries({ queryKey: ['game-emulation-status', code] }),
        queryClient.invalidateQueries({ queryKey: ['installed-game', code] }),
        queryClient.invalidateQueries({ queryKey: INSTALLED_GAMES_QUERY_KEY }),
      ]);
      setConflict(null);
      notify(
        res.copied_saves || res.copied_states
          ? t('config.switchedWithSaves', {
              title,
              core: selectedEntry.coreName,
              version: selectedEntry.version.version,
              count: res.copied_saves ?? 0,
            })
          : t('config.switched', {
              title,
              core: selectedEntry.coreName,
              version: selectedEntry.version.version,
            }),
      );
      onSwitched();
      onClose();
    } catch (err) {
      if (err instanceof EmulationConflictError) {
        setConflict(err.conflict);
      } else {
        setSwitchError(err instanceof Error ? err.message : t('config.switchError'));
      }
    } finally {
      setSwitching(false);
    }
  }

  return (
    <Modal title={t('config.title', { title })} onClose={onClose}>
      <div className="space-y-4">
        {profilesQuery.isPending ? (
          <LoadingState label={t('config.loadingLabel')} ariaLabel={t('config.loadingAria')} />
        ) : profilesQuery.isError || !data ? (
          <ErrorState
            message={t('config.loadError')}
            retry={() => void profilesQuery.refetch()}
          />
        ) : conflict ? (
          <div className="space-y-4">
            <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3.5 text-xs">
              <div className="flex items-start gap-2.5">
                <RotateCcw size={16} className="mt-0.5 shrink-0 text-amber-400" aria-hidden="true" />
                <div className="space-y-1">
                  <p className="font-semibold text-ink">{t('config.conflictTitle')}</p>
                  <p className="leading-5 text-muted">{conflict.message}</p>
                </div>
              </div>
            </div>

            <div className="space-y-2">
              {conflictStrategyOptions.map((opt) => (
                <button
                  key={opt.strategy}
                  type="button"
                  disabled={switching}
                  onClick={() => void executeSwitch(opt.strategy)}
                  className={`flex w-full items-start justify-between gap-3 rounded-xl border p-3 text-left text-xs transition-colors ${
                    opt.isDefault
                      ? 'retro-glass border-accent/45 bg-accent/10 hover:bg-accent/15'
                      : 'retro-glass-interactive'
                  }`}
                >
                  <div className="space-y-0.5">
                    <div className="flex items-center gap-2 font-semibold text-ink">
                      <span>{opt.label}</span>
                      {opt.isDefault && (
                        <span className="rounded-full bg-accent/20 px-2 py-0.5 text-[10px] font-semibold text-accent">
                          {t('config.defaultBadge')}
                        </span>
                      )}
                    </div>
                    <p className="text-[11px] text-muted">{opt.description}</p>
                  </div>
                </button>
              ))}
            </div>
          </div>
        ) : (
          <>
            {isRunning && (
              <div role="alert" className="flex items-start gap-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-xs text-danger">
                <AlertTriangle size={15} className="mt-0.5 shrink-0" aria-hidden="true" />
                <span>{t('config.runningWarning')}</span>
              </div>
            )}

            <div className="retro-glass-subtle grid gap-2 rounded-xl border p-3 text-xs sm:grid-cols-3">
              <div>
                <span className="text-[10px] uppercase tracking-wider text-muted">{t('config.currentCore')}</span>
                <p className="mt-0.5 font-semibold text-ink">
                  {activeProfile?.manifest.core.name || data.recommended_core_id || t('config.onDemand')}
                </p>
              </div>
              <div>
                <span className="text-[10px] uppercase tracking-wider text-muted">{t('config.versionRuntime')}</span>
                <p className="mt-0.5 font-mono text-ink">
                  {activeProfile
                    ? `${activeProfile.manifest.core.version} · RA ${activeProfile.manifest.runtime.version}`
                    : t('config.configuredOnPlay')}
                </p>
              </div>
              <div>
                <span className="text-[10px] uppercase tracking-wider text-muted">{t('config.lastPlayed')}</span>
                <p className="mt-0.5 text-ink">
                  {activeProfile?.manifest.lastPlayedAt
                    ? new Date(activeProfile.manifest.lastPlayedAt).toLocaleDateString(locale)
                    : t('config.neverPlayed')}
                </p>
              </div>
            </div>

            {!data.emulation_supported ? (
              <div className="retro-glass-subtle rounded-xl border p-3.5 text-xs text-muted">
                {data.engine_note || t('config.standaloneFallback')}
              </div>
            ) : installedOptions.length === 0 ? (
              <div className="retro-glass-subtle space-y-3 rounded-xl border border-dashed p-4 text-center text-xs">
                <Cpu size={20} className="mx-auto text-muted" aria-hidden="true" />
                <p className="text-muted">
                  {t('config.noLocalVersions', { cores: data.compatible_cores.map((c) => c.display_name).join(', ') })}
                </p>
                <p className="text-[11px] text-muted">
                  {t('config.autoInstallHint')}
                </p>
              </div>
            ) : (
              <div className="space-y-2">
                <p className="text-xs font-medium text-ink">{t('config.installedVersionsTitle')}</p>
                <div className="space-y-1.5 h-[240px] overflow-auto">
                  {installedOptions.map(({ coreName, version }) => {
                    const key = optionId(version.core_id, version.install_key);
                    const checked = effectiveSelected === key;
                    const existingProf = findProfileForCoreVersion(version);
                    return (
                      <label
                        key={key}
                        className={`flex cursor-pointer items-center justify-between gap-3 rounded-xl border p-3 text-xs transition-colors ${
                          checked ? 'retro-glass border-accent/50 bg-accent/10' : 'retro-glass-interactive'
                        }`}
                      >
                        <div className="flex min-w-0 items-center gap-2.5">
                          <input
                            type="radio"
                            name="emu-version"
                            checked={checked}
                            onChange={() => setSelectedKey(key)}
                            className="accent-[var(--retro-accent)]"
                          />
                          <div className="min-w-0">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="font-semibold text-ink">{coreName}</span>
                              <span className="font-mono text-[11px] text-accent">{version.version}</span>
                              {version.build_id && version.build_id !== version.version && (
                                <span className="retro-glass-subtle rounded border px-1.5 py-0.5 font-mono text-[10px] text-muted">
                                  #{version.build_id}
                                </span>
                              )}
                              {existingProf?.active && (
                                <span className="inline-flex items-center gap-0.5 rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                                  <Check size={10} aria-hidden="true" />
                                  {t('config.activeBadge')}
                                </span>
                              )}
                            </div>
                            <p className="mt-0.5 text-[11px] text-muted">
                              {existingProf?.has_own_saves
                                ? t('config.hasOwnSaves', {
                                    saves: existingProf.save_file_count,
                                    states: existingProf.save_state_count,
                                  })
                                : t('config.noOwnProfile')}
                            </p>
                          </div>
                        </div>
                      </label>
                    );
                  })}
                </div>
              </div>
            )}

            <div className="retro-glass-subtle flex items-start gap-2 rounded-xl border p-3 text-[11px] leading-4 text-muted">
              <ShieldAlert size={14} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
              <span>
                {t('config.isolationNotice')}
              </span>
            </div>

            {switchError && (
              <div role="alert" className="flex items-start gap-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-xs text-danger">
                <AlertTriangle size={14} className="mt-0.5 shrink-0" aria-hidden="true" />
                <span>{switchError}</span>
              </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
              <Link to="/retroarch" onClick={onClose} className={button}>
                <RetroArchIcon size={14} aria-hidden="true" />
                {t('config.manageInRetroArch')}
                <ExternalLink size={12} aria-hidden="true" />
              </Link>
              <div className="flex items-center gap-2">
                <button type="button" onClick={onClose} className={button}>
                  {t('config.cancel')}
                </button>
                {data.emulation_supported && installedOptions.length > 0 && (
                  <button
                    type="button"
                    disabled={switching || isRunning || !selectedEntry}
                    onClick={() => void executeSwitch()}
                    className={primaryButton}
                  >
                    {switching ? <LoaderCircle size={13} className="animate-spin" aria-hidden="true" /> : <Check size={13} aria-hidden="true" />}
                    {t('config.saveChange')}
                  </button>
                )}
              </div>
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}
