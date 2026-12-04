import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  Check,
  Cpu,
  ExternalLink,
  HardDrive,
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
import { useLibrary } from '../store/useLibrary';
import { button, ErrorState, LoadingState, Modal, primaryButton } from './ui';

export type ConflictResolutionStrategy = 'restore_existing' | 'import_current' | 'cancel';

export const CONFLICT_STRATEGY_OPTIONS: ReadonlyArray<{
  strategy: ConflictResolutionStrategy;
  label: string;
  description: string;
  isDefault?: boolean;
}> = [
  {
    strategy: 'restore_existing',
    label: 'Restaurar progresso anterior',
    description: 'Utiliza os arquivos originais já salvos nesta versão.',
    isDefault: true,
  },
  {
    strategy: 'import_current',
    label: 'Importar progresso atual',
    description: 'Cria backup do destino e copia seus saves e save states atuais.',
  },
  {
    strategy: 'cancel',
    label: 'Cancelar',
    description: 'Mantém a versão ativa atual sem alterar arquivos.',
  },
];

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
  const queryClient = useQueryClient();
  const notify = useLibrary((s) => s.setNotice);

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
        `Emulador de ${title} alterado para ${selectedEntry.coreName} (${selectedEntry.version.version})${
          res.copied_saves || res.copied_states ? ` · ${res.copied_saves ?? 0} save(s) copiado(s)` : ''
        }.`,
      );
      onSwitched();
      onClose();
    } catch (err) {
      if (err instanceof EmulationConflictError) {
        setConflict(err.conflict);
      } else {
        setSwitchError(err instanceof Error ? err.message : 'Não foi possível alterar a versão do emulador.');
      }
    } finally {
      setSwitching(false);
    }
  }

  return (
    <Modal title={`Configurar emulador · ${title}`} onClose={onClose}>
      <div className="space-y-4">
        {profilesQuery.isPending ? (
          <LoadingState label="Carregando perfis de emulação…" ariaLabel="Carregando perfis" />
        ) : profilesQuery.isError || !data ? (
          <ErrorState
            message="Não foi possível carregar as versões compatíveis do emulador."
            retry={() => void profilesQuery.refetch()}
          />
        ) : conflict ? (
          <div className="space-y-4">
            <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3.5 text-xs">
              <div className="flex items-start gap-2.5">
                <RotateCcw size={16} className="mt-0.5 shrink-0 text-amber-400" aria-hidden="true" />
                <div className="space-y-1">
                  <p className="font-semibold text-ink">Esta versão já possui saves anteriores</p>
                  <p className="leading-5 text-muted">{conflict.message}</p>
                </div>
              </div>
            </div>

            <div className="space-y-2">
              {CONFLICT_STRATEGY_OPTIONS.map((opt) => (
                <button
                  key={opt.strategy}
                  type="button"
                  disabled={switching}
                  onClick={() => void executeSwitch(opt.strategy)}
                  className={`flex w-full items-start justify-between gap-3 rounded-xl border p-3 text-left text-xs transition-colors ${
                    opt.isDefault
                      ? 'border-accent/45 bg-accent/10 hover:bg-accent/15'
                      : 'border-line bg-inset/60 hover:bg-hover'
                  }`}
                >
                  <div className="space-y-0.5">
                    <div className="flex items-center gap-2 font-semibold text-ink">
                      <span>{opt.label}</span>
                      {opt.isDefault && (
                        <span className="rounded-full bg-accent/20 px-2 py-0.5 text-[10px] font-semibold text-accent">
                          Padrão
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
                <span>Encerre o jogo em execução antes de alterar o emulador ou migrar saves.</span>
              </div>
            )}

            <div className="grid gap-2 rounded-xl border border-line bg-inset/60 p-3 text-xs sm:grid-cols-3">
              <div>
                <span className="text-[10px] uppercase tracking-wider text-muted">Core atual</span>
                <p className="mt-0.5 font-semibold text-ink">
                  {activeProfile?.manifest.core.name || data.recommended_core_id || 'Sob demanda'}
                </p>
              </div>
              <div>
                <span className="text-[10px] uppercase tracking-wider text-muted">Versão / Runtime</span>
                <p className="mt-0.5 font-mono text-ink">
                  {activeProfile
                    ? `${activeProfile.manifest.core.version} · RA ${activeProfile.manifest.runtime.version}`
                    : 'Será configurado ao jogar'}
                </p>
              </div>
              <div>
                <span className="text-[10px] uppercase tracking-wider text-muted">Última execução</span>
                <p className="mt-0.5 text-ink">
                  {activeProfile?.manifest.lastPlayedAt
                    ? new Date(activeProfile.manifest.lastPlayedAt).toLocaleDateString('pt-BR')
                    : 'Nunca executado'}
                </p>
              </div>
            </div>

            {!data.emulation_supported ? (
              <div className="rounded-xl border border-line bg-inset/60 p-3.5 text-xs text-muted">
                {data.engine_note || 'Esta plataforma requer emulador standalone externo.'}
              </div>
            ) : installedOptions.length === 0 ? (
              <div className="space-y-3 rounded-xl border border-dashed border-line bg-inset/60 p-4 text-center text-xs">
                <Cpu size={20} className="mx-auto text-muted" aria-hidden="true" />
                <p className="text-muted">
                  Nenhuma versão instalada localmente para os cores compatíveis ({data.compatible_cores.map((c) => c.display_name).join(', ')}).
                </p>
                <p className="text-[11px] text-muted">
                  Ao clicar em Jogar o Retrorb instala automaticamente, ou gerencie versões na página RetroArch.
                </p>
              </div>
            ) : (
              <div className="space-y-2">
                <p className="text-xs font-medium text-ink">Versões compatíveis instaladas</p>
                <div className="max-h-[240px] space-y-1.5 overflow-y-auto pr-1 [scrollbar-color:var(--retro-line)_transparent]">
                  {installedOptions.map(({ coreName, version }) => {
                    const key = optionId(version.core_id, version.install_key);
                    const checked = effectiveSelected === key;
                    const existingProf = findProfileForCoreVersion(version);
                    return (
                      <label
                        key={key}
                        className={`flex cursor-pointer items-center justify-between gap-3 rounded-xl border p-3 text-xs transition-colors ${
                          checked ? 'border-accent/50 bg-accent/10' : 'border-line bg-surface hover:bg-hover/60'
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
                                <span className="rounded bg-inset px-1.5 py-0.5 font-mono text-[10px] text-muted">
                                  #{version.build_id}
                                </span>
                              )}
                              {existingProf?.active && (
                                <span className="inline-flex items-center gap-0.5 rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                                  <Check size={10} aria-hidden="true" />
                                  Ativa
                                </span>
                              )}
                            </div>
                            <p className="mt-0.5 text-[11px] text-muted">
                              {existingProf?.has_own_saves
                                ? `Possui saves próprios (${existingProf.save_file_count} save(s), ${existingProf.save_state_count} state(s))`
                                : 'Sem perfil próprio ainda (saves atuais serão copiados com segurança)'}
                            </p>
                          </div>
                        </div>
                      </label>
                    );
                  })}
                </div>
              </div>
            )}

            <div className="flex items-start gap-2 rounded-xl border border-line bg-inset/50 p-3 text-[11px] leading-4 text-muted">
              <ShieldAlert size={14} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
              <span>
                Os saves e save states são copiados para uma pasta isolada da versão escolhida, preservando integralmente o perfil anterior. O carregamento automático de save states permanece desativado após a troca.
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
                <HardDrive size={13} aria-hidden="true" />
                Gerenciar versões no RetroArch
                <ExternalLink size={12} aria-hidden="true" />
              </Link>
              <div className="flex items-center gap-2">
                <button type="button" onClick={onClose} className={button}>
                  Cancelar
                </button>
                {data.emulation_supported && installedOptions.length > 0 && (
                  <button
                    type="button"
                    disabled={switching || isRunning || !selectedEntry}
                    onClick={() => void executeSwitch()}
                    className={primaryButton}
                  >
                    {switching ? <LoaderCircle size={13} className="animate-spin" aria-hidden="true" /> : <Check size={13} aria-hidden="true" />}
                    Salvar alteração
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
