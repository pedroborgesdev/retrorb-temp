import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  ArrowDownToLine,
  Check,
  CheckCircle2,
  Cpu,
  HardDrive,
  Info,
  LoaderCircle,
  RefreshCw,
  Search,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Trash2,
  Upload,
  Wrench,
  X,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import {
  emulationApi,
  subscribeEmulationEvents,
  type CoreSummary,
  type EmulationEvent,
  type EmulationUpdatesResponse,
} from '../api/emulation';
import { Listbox } from '../components/Listbox';
import { PageHeading } from '../components/PageHeading';
import { button, EmptyState, ErrorState, input, LoadingState, Modal, primaryButton } from '../components/ui';
import { useLibrary } from '../store/useLibrary';

export type RetroArchTab = 'overview' | 'firmware' | 'storage';
export type CoreAvailabilityFilter = 'all' | 'installed' | 'available';

export function formatStorageBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let val = bytes / 1024;
  let u = 0;
  while (val >= 1024 && u < units.length - 1) {
    val /= 1024;
    u += 1;
  }
  return `${val.toLocaleString('pt-BR', { maximumFractionDigits: val >= 100 ? 0 : 1 })} ${units[u]}`;
}

export function formatShortDate(iso?: string): string {
  if (!iso) return '—';
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return iso;
  return parsed.toLocaleDateString('pt-BR', {
    day: '2-digit',
    month: 'short',
    year: 'numeric',
  });
}

export function filterCoresCatalog(
  cores: readonly CoreSummary[],
  search: string,
  filterMode: CoreAvailabilityFilter,
  consoleFilter: string,
): CoreSummary[] {
  const q = search.trim().toLocaleLowerCase();
  return cores.filter((core) => {
    if (filterMode === 'installed' && !core.installed) return false;
    if (filterMode === 'available' && core.installed) return false;
    if (consoleFilter && !core.platforms.includes(consoleFilter)) return false;
    if (q) {
      const hay = `${core.display_name} ${core.id} ${core.description} ${core.platforms.join(' ')}`.toLocaleLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });
}

function CoreVersionsModal({
  core,
  onClose,
  onMutated,
}: {
  core: CoreSummary;
  onClose: () => void;
  onMutated: () => void;
}) {
  const notify = useLibrary((s) => s.setNotice);
  const queryClient = useQueryClient();
  const manualInputRef = useRef<HTMLInputElement>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const versionsQuery = useQuery({
    queryKey: ['emulation-core-versions', core.id],
    queryFn: ({ signal }) => emulationApi.listCoreVersions(core.id, false, signal),
    enabled: typeof window !== 'undefined',
  });

  const installed = versionsQuery.data?.installed_versions ?? (core.versions ?? []).filter((v) => v.installed);
  const available = versionsQuery.data?.available_versions ?? (core.versions ?? []).filter((v) => v.available);
  const preferredKey = versionsQuery.data?.preferred_version_key ?? core.preferred_install_key ?? '';

  const allRows = useMemo(() => {
    const byKey = new Map<string, typeof installed[number]>();
    for (const v of installed) byKey.set(v.install_key, v);
    for (const v of available) {
      if (!byKey.has(v.install_key)) {
        byKey.set(v.install_key, v);
      }
    }
    return Array.from(byKey.values());
  }, [installed, available]);

  async function refreshAll() {
    await Promise.all([
      versionsQuery.refetch(),
      queryClient.invalidateQueries({ queryKey: ['emulation-cores'] }),
      queryClient.invalidateQueries({ queryKey: ['emulation-storage'] }),
    ]);
    onMutated();
  }

  async function handleInstall(version: string, buildId: string, installKey: string, label: string) {
    setActionError(null);
    setBusyKey(`install:${installKey}`);
    try {
      await emulationApi.installCore(core.id, {
        version,
        build_id: buildId,
        install_key: installKey,
        set_preferred: true,
      });
      await refreshAll();
      notify(`${core.display_name} (${label}) instalado preservando versões anteriores.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Não foi possível instalar esta versão do core.');
    } finally {
      setBusyKey(null);
    }
  }

  async function handleSetPreferred(installKey: string) {
    setActionError(null);
    setBusyKey(`pref:${installKey}`);
    try {
      await emulationApi.setPreferredCoreVersion(core.id, installKey);
      await refreshAll();
      notify(`Versão preferencial de ${core.display_name} atualizada para novos jogos.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Não foi possível definir a versão preferencial.');
    } finally {
      setBusyKey(null);
    }
  }

  async function handleUninstall(installKey: string) {
    setActionError(null);
    setBusyKey(`del:${installKey}`);
    try {
      await emulationApi.uninstallCoreVersion(core.id, installKey);
      await refreshAll();
      notify(`Versão ${installKey} de ${core.display_name} removida.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Esta versão não pode ser removida enquanto houver jogos vinculados.');
    } finally {
      setBusyKey(null);
    }
  }

  async function handleManualImport(file: File) {
    setActionError(null);
    setBusyKey('manual-import');
    try {
      const res = await emulationApi.importCoreBinary(core.id, file);
      await refreshAll();
      notify(`Core manual ${res.install_key} importado com sucesso.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Não foi possível importar o arquivo do core.');
    } finally {
      setBusyKey(null);
    }
  }

  return (
    <Modal title={`${core.display_name} · Gerenciamento de versões`} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-xs leading-5 text-muted">
          Atualizar um core instala uma nova versão sem substituir os binários anteriores. Jogos existentes permanecem vinculados à versão escolhida até você alterá-los manualmente.
        </p>

        {actionError && (
          <div role="alert" className="flex items-start gap-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-xs text-danger">
            <AlertTriangle size={14} className="mt-0.5 shrink-0" aria-hidden="true" />
            <span>{actionError}</span>
          </div>
        )}

        <div className="max-h-[340px] space-y-2 overflow-y-auto pr-1 [scrollbar-color:var(--retro-line)_transparent]">
          {versionsQuery.isPending && allRows.length === 0 ? (
            <div className="flex items-center justify-center py-6 text-xs text-muted">
              <LoaderCircle size={15} className="mr-2 animate-spin text-accent" aria-hidden="true" />
              Consultando versões disponíveis…
            </div>
          ) : allRows.length === 0 ? (
            <div className="rounded-xl border border-dashed border-line bg-inset/60 p-4 text-center text-xs text-muted">
              Nenhuma versão encontrada localmente ou no catálogo offline. Você pode importar um binário manualmente abaixo.
            </div>
          ) : (
            allRows.map((v, idx) => {
              const isPreferred = preferredKey === v.install_key || v.preferred;
              const isLatest = idx === 0 && v.available;
              return (
                <div
                  key={v.install_key}
                  className={`flex flex-wrap items-center justify-between gap-2 rounded-xl border p-3 text-xs ${
                    isPreferred ? 'border-accent/40 bg-accent/8' : 'border-line bg-inset/60'
                  }`}
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-mono font-semibold text-ink">{v.version}</span>
                      {v.build_id && v.build_id !== v.version && (
                        <span className="rounded bg-surface px-1.5 py-0.5 font-mono text-[10px] text-muted border border-line">
                          #{v.build_id}
                        </span>
                      )}
                      {isLatest && (
                        <span className="rounded-full bg-accent/15 px-2 py-0.5 text-[10px] font-semibold text-accent">
                          Mais recente
                        </span>
                      )}
                      {isPreferred && v.installed && (
                        <span className="inline-flex items-center gap-1 rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                          <Check size={10} aria-hidden="true" />
                          Preferencial
                        </span>
                      )}
                      {v.manual && (
                        <span className="rounded-full border border-line bg-surface px-2 py-0.5 text-[10px] text-muted">
                          Manual
                        </span>
                      )}
                    </div>
                    <p className="text-[11px] text-muted">
                      {v.installed
                        ? `Instalado · ${v.linked_games} ${v.linked_games === 1 ? 'jogo vinculado' : 'jogos vinculados'} · ${formatStorageBytes(v.size_bytes)}`
                        : 'Disponível para instalação'}
                    </p>
                    {v.sha256 && (
                      <p className="truncate font-mono text-[10px] text-muted/80" title={v.sha256}>
                        SHA-256: {v.sha256.slice(0, 16)}…
                      </p>
                    )}
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5">
                    {!v.installed && v.available && (
                      <button
                        type="button"
                        disabled={busyKey !== null}
                        onClick={() => void handleInstall(v.version, v.build_id, v.install_key, v.version)}
                        className={primaryButton}
                      >
                        {busyKey === `install:${v.install_key}` ? (
                          <LoaderCircle size={13} className="animate-spin" aria-hidden="true" />
                        ) : (
                          <ArrowDownToLine size={13} aria-hidden="true" />
                        )}
                        Instalar
                      </button>
                    )}
                    {v.installed && !isPreferred && (
                      <button
                        type="button"
                        disabled={busyKey !== null}
                        onClick={() => void handleSetPreferred(v.install_key)}
                        className={button}
                      >
                        Definir padrão
                      </button>
                    )}
                    {v.installed && v.available && (
                      <button
                        type="button"
                        disabled={busyKey !== null}
                        title="Reinstalar esta versão"
                        onClick={() => void handleInstall(v.version, v.build_id, v.install_key, v.version)}
                        className={button}
                      >
                        <RefreshCw size={12} aria-hidden="true" />
                        Reinstalar
                      </button>
                    )}
                    {v.installed && (
                      <button
                        type="button"
                        disabled={busyKey !== null}
                        title={
                          v.linked_games > 0
                            ? `Protegido: ${v.linked_games} jogo(s) dependem desta versão`
                            : 'Desinstalar versão'
                        }
                        onClick={() => void handleUninstall(v.install_key)}
                        className="inline-flex min-h-9 items-center justify-center gap-1 rounded-[10px] border border-danger/35 bg-danger/10 px-2.5 py-1.5 text-xs font-medium text-danger transition hover:bg-danger/20 disabled:opacity-40"
                      >
                        <Trash2 size={13} aria-hidden="true" />
                      </button>
                    )}
                  </div>
                </div>
              );
            })
          )}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3">
          <div className="text-[11px] text-muted">
            Versão preferencial para novos jogos:{' '}
            <strong className="font-mono text-ink">{preferredKey || 'Mais recente'}</strong>
          </div>
          <div className="flex items-center gap-2">
            <input
              ref={manualInputRef}
              type="file"
              className="hidden"
              accept=".so,.dll,.zip"
              onChange={(e) => {
                const file = e.target.files?.[0];
                if (file) void handleManualImport(file);
                e.currentTarget.value = '';
              }}
            />
            <button
              type="button"
              disabled={busyKey !== null}
              onClick={() => manualInputRef.current?.click()}
              className={button}
            >
              {busyKey === 'manual-import' ? (
                <LoaderCircle size={13} className="animate-spin" aria-hidden="true" />
              ) : (
                <Upload size={13} aria-hidden="true" />
              )}
              Importar binário manual
            </button>
          </div>
        </div>
      </div>
    </Modal>
  );
}

function RuntimeVersionsModal({
  onClose,
  onMutated,
}: {
  onClose: () => void;
  onMutated: () => void;
}) {
  const notify = useLibrary((s) => s.setNotice);
  const queryClient = useQueryClient();
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const runtimesQuery = useQuery({
    queryKey: ['emulation-runtimes'],
    queryFn: ({ signal }) => emulationApi.getRuntimes(signal),
    enabled: typeof window !== 'undefined',
  });

  const installed = runtimesQuery.data?.installed_versions ?? [];
  const available = runtimesQuery.data?.available_versions ?? [];
  const preferredKey = runtimesQuery.data?.preferred_version_key ?? '';

  const rows = useMemo(() => {
    const map = new Map<string, typeof installed[number]>();
    for (const rt of installed) map.set(rt.install_key, rt);
    for (const rt of available) {
      if (!map.has(rt.install_key)) map.set(rt.install_key, rt);
    }
    return Array.from(map.values());
  }, [installed, available]);

  async function refreshAll() {
    await Promise.all([
      runtimesQuery.refetch(),
      queryClient.invalidateQueries({ queryKey: ['emulation-storage'] }),
    ]);
    onMutated();
  }

  async function handleInstall(version: string, buildId: string, installKey: string, repair = false) {
    setActionError(null);
    setBusyKey(`${repair ? 'repair' : 'install'}:${installKey}`);
    try {
      await emulationApi.installRuntime({ version, build_id: buildId, install_key: installKey, repair, set_preferred: true });
      await refreshAll();
      notify(`RetroArch ${version} ${repair ? 'reparado' : 'instalado'} com sucesso.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Não foi possível instalar esta versão do RetroArch.');
    } finally {
      setBusyKey(null);
    }
  }

  async function handleSetPreferred(installKey: string) {
    setActionError(null);
    setBusyKey(`pref:${installKey}`);
    try {
      await emulationApi.setPreferredRuntime(installKey);
      await refreshAll();
      notify(`RetroArch ${installKey} definido como padrão.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Falha ao alterar a versão preferencial.');
    } finally {
      setBusyKey(null);
    }
  }

  async function handleUninstall(installKey: string) {
    setActionError(null);
    setBusyKey(`del:${installKey}`);
    try {
      await emulationApi.uninstallRuntime(installKey);
      await refreshAll();
      notify(`Runtime RetroArch ${installKey} removido.`);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Runtime em uso por perfis de jogos.');
    } finally {
      setBusyKey(null);
    }
  }

  return (
    <Modal title="RetroArch Runtime · Versões" onClose={onClose}>
      <div className="space-y-4">
        <p className="text-xs leading-5 text-muted">
          Versões instaladas permanecem preservadas para garantir que perfis antigos continuem reproduzíveis.
        </p>

        {actionError && (
          <div role="alert" className="flex items-start gap-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-xs text-danger">
            <AlertTriangle size={14} className="mt-0.5 shrink-0" aria-hidden="true" />
            <span>{actionError}</span>
          </div>
        )}

        <div className="max-h-[360px] space-y-2 overflow-y-auto pr-1 [scrollbar-color:var(--retro-line)_transparent]">
          {rows.map((rt, idx) => {
            const isPref = preferredKey === rt.install_key || rt.preferred;
            return (
              <div
                key={rt.install_key}
                className={`flex flex-wrap items-center justify-between gap-2 rounded-xl border p-3 text-xs ${
                  isPref ? 'border-accent/40 bg-accent/8' : 'border-line bg-inset/60'
                }`}
              >
                <div className="min-w-0 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-mono font-semibold text-ink">RetroArch {rt.version}</span>
                    {idx === 0 && rt.available && (
                      <span className="rounded-full bg-accent/15 px-2 py-0.5 text-[10px] font-semibold text-accent">
                        Mais recente
                      </span>
                    )}
                    {isPref && rt.installed && (
                      <span className="rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                        Padrão
                      </span>
                    )}
                  </div>
                  <p className="text-[11px] text-muted">
                    {rt.installed
                      ? `Instalado · ${rt.linked_games} jogo(s) vinculado(s) · ${formatStorageBytes(rt.size_bytes)}`
                      : `Disponível para ${rt.os}/${rt.arch}`}
                  </p>
                </div>

                <div className="flex items-center gap-1.5">
                  {!rt.installed && rt.available && (
                    <button
                      type="button"
                      disabled={busyKey !== null}
                      onClick={() => void handleInstall(rt.version, rt.build_id, rt.install_key)}
                      className={primaryButton}
                    >
                      {busyKey === `install:${rt.install_key}` ? (
                        <LoaderCircle size={13} className="animate-spin" aria-hidden="true" />
                      ) : (
                        <ArrowDownToLine size={13} aria-hidden="true" />
                      )}
                      Instalar
                    </button>
                  )}
                  {rt.installed && !isPref && (
                    <button
                      type="button"
                      disabled={busyKey !== null}
                      onClick={() => void handleSetPreferred(rt.install_key)}
                      className={button}
                    >
                      Usar padrão
                    </button>
                  )}
                  {rt.installed && rt.available && (
                    <button
                      type="button"
                      disabled={busyKey !== null}
                      onClick={() => void handleInstall(rt.version, rt.build_id, rt.install_key, true)}
                      className={button}
                      title="Reparar instalação"
                    >
                      <Wrench size={13} aria-hidden="true" />
                    </button>
                  )}
                  {rt.installed && (
                    <button
                      type="button"
                      disabled={busyKey !== null}
                      onClick={() => void handleUninstall(rt.install_key)}
                      title="Remover versão não utilizada"
                      className="inline-flex min-h-9 items-center justify-center rounded-[10px] border border-danger/35 bg-danger/10 px-2.5 py-1.5 text-danger hover:bg-danger/20 disabled:opacity-40"
                    >
                      <Trash2 size={13} aria-hidden="true" />
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </Modal>
  );
}

export function RetroArchPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const queryClient = useQueryClient();
  const notify = useLibrary((s) => s.setNotice);
  const firmwareInputRef = useRef<HTMLInputElement>(null);

  const initialTab = (searchParams.get('tab') as RetroArchTab | null) || 'overview';
  const [activeTab, setActiveTab] = useState<RetroArchTab>(
    initialTab === 'firmware' || initialTab === 'storage' ? initialTab : 'overview',
  );
  const [search, setSearch] = useState('');
  const [filterMode, setFilterMode] = useState<CoreAvailabilityFilter>('all');
  const [consoleFilter, setConsoleFilter] = useState('');
  const [runtimeModalOpen, setRuntimeModalOpen] = useState(false);
  const [managingCore, setManagingCore] = useState<CoreSummary | null>(null);
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [lastUpdateSummary, setLastUpdateSummary] = useState<EmulationUpdatesResponse | null>(null);
  const [liveProgress, setLiveProgress] = useState<EmulationEvent | null>(null);

  const isBrowser = typeof window !== 'undefined';

  useEffect(() => {
    const paramTab = searchParams.get('tab');
    if (paramTab === 'overview' || paramTab === 'firmware' || paramTab === 'storage') {
      setActiveTab(paramTab);
    }
  }, [searchParams]);

  useEffect(() => {
    if (!isBrowser) return;
    return subscribeEmulationEvents((evt) => {
      if (evt.type === 'install_progress' || evt.type === 'update_progress') {
        setLiveProgress(evt.state === 'done' ? null : evt);
        if (evt.state === 'done') {
          void queryClient.invalidateQueries({ queryKey: ['emulation-runtimes'] });
          void queryClient.invalidateQueries({ queryKey: ['emulation-cores'] });
          void queryClient.invalidateQueries({ queryKey: ['emulation-storage'] });
        }
      } else if (evt.type === 'storage_updated') {
        void queryClient.invalidateQueries({ queryKey: ['emulation-storage'] });
        void queryClient.invalidateQueries({ queryKey: ['emulation-firmware'] });
      }
    });
  }, [isBrowser, queryClient]);

  const runtimesQuery = useQuery({
    queryKey: ['emulation-runtimes'],
    queryFn: ({ signal }) => emulationApi.getRuntimes(signal),
    enabled: isBrowser,
  });
  const coresQuery = useQuery({
    queryKey: ['emulation-cores'],
    queryFn: ({ signal }) => emulationApi.listCores(false, signal),
    enabled: isBrowser,
  });
  const firmwareQuery = useQuery({
    queryKey: ['emulation-firmware'],
    queryFn: ({ signal }) => emulationApi.listFirmware(signal),
    enabled: isBrowser,
  });
  const storageQuery = useQuery({
    queryKey: ['emulation-storage'],
    queryFn: ({ signal }) => emulationApi.getStorage(signal),
    enabled: isBrowser,
  });

  function selectTab(next: RetroArchTab) {
    setActiveTab(next);
    if (next === 'overview') {
      searchParams.delete('tab');
    } else {
      searchParams.set('tab', next);
    }
    setSearchParams(searchParams, { replace: true });
  }

  async function refreshAllEmulation() {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ['emulation-runtimes'] }),
      queryClient.invalidateQueries({ queryKey: ['emulation-cores'] }),
      queryClient.invalidateQueries({ queryKey: ['emulation-firmware'] }),
      queryClient.invalidateQueries({ queryKey: ['emulation-storage'] }),
    ]);
  }

  async function handleCheckUpdates() {
    setBusyAction('check-updates');
    try {
      const res = await emulationApi.checkUpdates();
      setLastUpdateSummary(res);
      await refreshAllEmulation();
      const pendingCount =
        (res.runtime_update?.update_available ? 1 : 0) +
        res.core_updates.filter((c) => c.update_available).length;
      if (res.offline) {
        notify(res.message || 'Catálogo remoto inacessível; usando cache local.');
      } else if (pendingCount === 0) {
        notify('Todos os emuladores instalados já estão atualizados.');
      } else {
        notify(`${pendingCount} atualização(ões) disponível(is) nos servidores Libretro.`);
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Falha ao verificar atualizações.');
    } finally {
      setBusyAction(null);
    }
  }

  async function handleInstallBatchUpdates() {
    setBusyAction('install-updates');
    try {
      const res = await emulationApi.installUpdates({ include_runtime: true });
      setLastUpdateSummary(res);
      await refreshAllEmulation();
      notify(res.message || 'Emuladores instalados atualizados preservando versões anteriores.');
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Não foi possível atualizar os emuladores instalados.');
    } finally {
      setBusyAction(null);
    }
  }

  async function handleInstallRuntimeLatest(repair = false) {
    setBusyAction(repair ? 'repair-runtime' : 'install-runtime');
    try {
      const res = await emulationApi.installRuntime({ repair, set_preferred: true });
      await refreshAllEmulation();
      notify(`RetroArch ${res.version} ${repair ? 'reparado' : 'instalado'} com sucesso.`);
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Não foi possível instalar o RetroArch.');
    } finally {
      setBusyAction(null);
    }
  }

  async function handleQuickInstallCore(core: CoreSummary) {
    setBusyAction(`core:${core.id}`);
    try {
      const res = await emulationApi.installCore(core.id, { set_preferred: true });
      await refreshAllEmulation();
      notify(`${core.display_name} (${res.version}) instalado com sucesso.`);
    } catch (err) {
      notify(err instanceof Error ? err.message : `Não foi possível instalar ${core.display_name}.`);
    } finally {
      setBusyAction(null);
    }
  }

  async function handleFirmwareUpload(file: File) {
    setBusyAction('import-firmware');
    try {
      const res = await emulationApi.importFirmware(file);
      await refreshAllEmulation();
      notify(`Firmware ${res.filename} importado com sucesso.`);
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Não foi possível importar o arquivo de firmware.');
    } finally {
      setBusyAction(null);
    }
  }

  async function handleDeleteFirmware(filename: string) {
    setBusyAction(`del-fw:${filename}`);
    try {
      await emulationApi.deleteFirmware(filename);
      await refreshAllEmulation();
      notify(`Firmware ${filename} removido.`);
    } catch (err) {
      notify(err instanceof Error ? err.message : 'Não foi possível remover este firmware.');
    } finally {
      setBusyAction(null);
    }
  }

  const runtime = runtimesQuery.data;
  const env = runtime?.environment ?? coresQuery.data?.environment;
  const allCores = coresQuery.data?.cores ?? [];
  const installedCoresCount = allCores.filter((c) => c.installed).length;
  const outdatedCoresCount = allCores.filter((c) => c.installed && c.update_available).length;

  const availableConsoles = useMemo(() => {
    const set = new Set<string>();
    for (const c of allCores) {
      for (const p of c.platforms) set.add(p);
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b, 'pt-BR'));
  }, [allCores]);

  const filteredCores = useMemo(
    () => filterCoresCatalog(allCores, search, filterMode, consoleFilter),
    [allCores, search, filterMode, consoleFilter],
  );

  const firmwareItems = firmwareQuery.data?.items ?? [];
  const missingRequiredFW = firmwareItems.filter((f) => f.required && !f.present).length;
  const storage = storageQuery.data;

  const isLoadingInitial = isBrowser && runtimesQuery.isPending && coresQuery.isPending;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <PageHeading
          title="RetroArch"
          subtitle="Gerencie runtime, cores, versões anteriores, BIOS e armazenamento centralizado dos emuladores."
        />
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            disabled={busyAction !== null || (env && !env.supported)}
            onClick={() => void handleCheckUpdates()}
            className={button}
          >
            {busyAction === 'check-updates' ? (
              <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
            ) : (
              <RefreshCw size={14} aria-hidden="true" />
            )}
            Buscar atualizações
          </button>
          <button
            type="button"
            disabled={busyAction !== null || (installedCoresCount === 0 && !runtime?.current_version) || (env && !env.supported)}
            onClick={() => void handleInstallBatchUpdates()}
            className={primaryButton}
          >
            {busyAction === 'install-updates' ? (
              <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
            ) : (
              <ArrowDownToLine size={14} aria-hidden="true" />
            )}
            Atualizar emuladores instalados
            {outdatedCoresCount > 0 && (
              <span className="rounded-full bg-black/20 px-1.5 py-0.5 text-[10px] font-bold tabular-nums">
                {outdatedCoresCount}
              </span>
            )}
          </button>
        </div>
      </div>

      {env && !env.supported && (
        <div role="alert" className="flex items-start gap-2.5 rounded-2xl border border-danger/40 bg-danger/10 p-4 text-xs text-danger">
          <AlertTriangle size={16} className="mt-0.5 shrink-0" aria-hidden="true" />
          <div className="space-y-1">
            <p className="font-semibold">Sistema operacional ainda não suportado ({env.os}/{env.arch})</p>
            <p className="opacity-90">{env.unsupported_note || 'Atualmente o RetroArch automático está disponível apenas para Windows e Linux.'}</p>
          </div>
        </div>
      )}

      {liveProgress && (
        <div className="retro-rise flex items-center gap-3 rounded-2xl border border-accent/35 bg-accent/10 p-3.5 text-xs">
          <LoaderCircle size={16} className="shrink-0 animate-spin text-accent" aria-hidden="true" />
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex items-center justify-between gap-2">
              <span className="font-semibold text-ink">
                {liveProgress.component_id} ({liveProgress.install_key}) — {liveProgress.message || liveProgress.state}
              </span>
              {liveProgress.progress_percent != null && (
                <span className="font-mono text-[11px] font-semibold text-accent tabular-nums">
                  {liveProgress.progress_percent}%
                </span>
              )}
            </div>
            <div className="h-1.5 overflow-hidden rounded-full bg-inset">
              <div
                className="h-full rounded-full bg-accent transition-[width] duration-200"
                style={{ width: `${Math.min(100, Math.max(5, liveProgress.progress_percent ?? 15))}%` }}
              />
            </div>
          </div>
        </div>
      )}

      {lastUpdateSummary?.offline && (
        <div className="flex items-center gap-2 rounded-xl border border-line bg-inset/70 px-3.5 py-2.5 text-xs text-muted">
          <Info size={14} className="shrink-0 text-accent" aria-hidden="true" />
          <span>{lastUpdateSummary.message}</span>
        </div>
      )}

      <div role="tablist" aria-label="Seções do RetroArch" className="flex flex-wrap gap-1.5 border-b border-line pb-2.5">
        {[
          { id: 'overview' as const, label: 'Runtime e Cores', icon: Cpu },
          {
            id: 'firmware' as const,
            label: missingRequiredFW > 0 ? `BIOS e Firmware (${missingRequiredFW} ausente)` : 'BIOS e Firmware',
            icon: ShieldAlert,
          },
          {
            id: 'storage' as const,
            label: storage ? `Armazenamento (${formatStorageBytes(storage.total_bytes)})` : 'Armazenamento',
            icon: HardDrive,
          },
        ].map(({ id, label, icon: Icon }) => {
          const active = activeTab === id;
          return (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={active}
              onClick={() => selectTab(id)}
              className={`inline-flex items-center gap-2 rounded-xl border px-3.5 py-2 text-xs font-medium transition-colors ${
                active
                  ? 'border-accent/40 bg-accent/15 text-accent'
                  : 'border-transparent bg-surface text-muted hover:border-line hover:text-ink'
              }`}
            >
              <Icon size={14} aria-hidden="true" />
              {label}
            </button>
          );
        })}
      </div>

      {isLoadingInitial ? (
        <LoadingState label="Carregando ambiente RetroArch…" ariaLabel="Carregando RetroArch" />
      ) : runtimesQuery.isError && coresQuery.isError ? (
        <ErrorState
          message="Não foi possível carregar os dados do RetroArch."
          retry={() => void refreshAllEmulation()}
        />
      ) : activeTab === 'overview' ? (
        <div className="space-y-5">
          <section className="rounded-2xl border border-line bg-surface p-4 shadow-sm sm:p-5">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="font-display text-base font-semibold tracking-tight text-ink">
                    RetroArch Runtime
                  </h2>
                  {env && (
                    <span className="rounded-full border border-line bg-inset px-2.5 py-0.5 font-mono text-[11px] text-muted">
                      {env.os} / {env.arch}
                    </span>
                  )}
                  {runtime?.current_version ? (
                    <span className="inline-flex items-center gap-1 rounded-full border border-success/35 bg-success/15 px-2.5 py-0.5 text-[11px] font-semibold text-success">
                      <CheckCircle2 size={12} aria-hidden="true" />
                      Versão instalada: {runtime.current_version}
                    </span>
                  ) : (
                    <span className="rounded-full border border-line bg-inset px-2.5 py-0.5 text-[11px] text-muted">
                      Instalação automática sob demanda no primeiro jogo
                    </span>
                  )}
                </div>
                <p className="text-xs text-muted">
                  Runtime compartilhado globalmente entre todos os jogos ({runtime?.installed_versions.length ?? 0} versão(ões) instalada(s)).
                </p>
                <div className="flex flex-wrap gap-x-4 gap-y-1 pt-1 text-[11px] text-muted">
                  <span>Mais recente: <strong className="font-mono text-ink">{runtime?.latest_available || '—'}</strong></span>
                  <span>Espaço ocupado: <strong className="font-mono text-ink">{formatStorageBytes(runtime?.disk_usage_bytes ?? 0)}</strong></span>
                  <span>Última atualização: <strong className="text-ink">{formatShortDate(runtime?.last_updated_at)}</strong></span>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  disabled={busyAction !== null || (env && !env.supported)}
                  onClick={() => void handleInstallRuntimeLatest(false)}
                  className={runtime?.current_version ? button : primaryButton}
                >
                  {busyAction === 'install-runtime' ? (
                    <LoaderCircle size={13} className="animate-spin" aria-hidden="true" />
                  ) : (
                    <ArrowDownToLine size={13} aria-hidden="true" />
                  )}
                  {runtime?.current_version ? 'Instalar mais recente' : 'Instalar RetroArch'}
                </button>
                {runtime?.current_version && (
                  <button
                    type="button"
                    disabled={busyAction !== null || (env && !env.supported)}
                    onClick={() => void handleInstallRuntimeLatest(true)}
                    className={button}
                  >
                    <Wrench size={13} aria-hidden="true" />
                    Reparar
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => setRuntimeModalOpen(true)}
                  className={button}
                >
                  <SlidersHorizontal size={13} aria-hidden="true" />
                  Gerenciar versões
                </button>
              </div>
            </div>
          </section>

          <section className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="space-y-0.5">
                <h2 className="font-display text-base font-semibold tracking-tight text-ink">
                  Cores de emulação
                </h2>
                <p className="text-xs text-muted">
                  {installedCoresCount} instalado(s) · {allCores.length} catalogado(s) para compartilhamento entre jogos.
                </p>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <div role="group" aria-label="Filtrar status dos cores" className="inline-flex rounded-xl border border-line bg-inset/80 p-0.5 text-xs">
                  {(
                    [
                      ['all', 'Todos'],
                      ['installed', 'Instalados'],
                      ['available', 'Disponíveis'],
                    ] as const
                  ).map(([val, label]) => (
                    <button
                      key={val}
                      type="button"
                      aria-pressed={filterMode === val}
                      onClick={() => setFilterMode(val)}
                      className={`rounded-[9px] px-2.5 py-1 text-[11px] font-medium transition-colors ${
                        filterMode === val ? 'bg-surface text-ink shadow-xs' : 'text-muted hover:text-ink'
                      }`}
                    >
                      {label}
                    </button>
                  ))}
                </div>

                {availableConsoles.length > 0 && (
                  <Listbox
                    ariaLabel="Filtrar cores por console"
                    value={consoleFilter}
                    onChange={setConsoleFilter}
                    className="w-52"
                    options={[
                      { value: '', label: 'Todos os consoles' },
                      ...availableConsoles.map((c) => ({ value: c, label: c })),
                    ]}
                  />
                )}

                <div className="relative w-56">
                  <Search size={13} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" aria-hidden="true" />
                  <input
                    aria-label="Buscar emulador ou console"
                    placeholder="Buscar core..."
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    className={`${input} h-9 min-h-9 pl-8 pr-7 text-xs sm:h-9 sm:min-h-9`}
                  />
                  {search && (
                    <button
                      type="button"
                      aria-label="Limpar busca de cores"
                      onClick={() => setSearch('')}
                      className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-0.5 text-muted hover:bg-hover hover:text-ink"
                    >
                      <X size={12} />
                    </button>
                  )}
                </div>
              </div>
            </div>

            {filteredCores.length === 0 ? (
              <EmptyState
                icon={Cpu}
                title="Nenhum emulador encontrado"
                description="Ajuste o filtro ou a busca para visualizar outros cores disponíveis."
              />
            ) : (
              <div className="grid gap-3 md:grid-cols-2">
                {filteredCores.map((core) => (
                  <article
                    key={core.id}
                    className="flex flex-col justify-between gap-3 rounded-2xl border border-line bg-surface p-4 shadow-xs transition-colors hover:border-muted/50"
                  >
                    <div className="space-y-2">
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div>
                          <div className="flex flex-wrap items-center gap-2">
                            <h3 className="font-display text-sm font-semibold text-ink">{core.display_name}</h3>
                            <span className="font-mono text-[10px] text-muted">{core.id}</span>
                          </div>
                          <p className="mt-0.5 text-[11px] font-medium text-accent">
                            {core.platforms.join(' · ')}
                          </p>
                        </div>
                        <div className="flex flex-wrap items-center gap-1">
                          {core.installed ? (
                            <span className="rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                              {core.installed_count} versão(ões) instalada(s)
                            </span>
                          ) : (
                            <span className="rounded-full border border-line bg-inset px-2 py-0.5 text-[10px] text-muted">
                              Não instalado
                            </span>
                          )}
                          {core.update_available && (
                            <span className="rounded-full bg-accent/15 px-2 py-0.5 text-[10px] font-semibold text-accent">
                              Atualização disponível
                            </span>
                          )}
                        </div>
                      </div>

                      <p className="text-xs leading-5 text-muted">{core.description}</p>

                      <div className="flex flex-wrap gap-1.5 text-[10px]">
                        {core.supports_saves !== false && (
                          <span className="rounded-md border border-line bg-inset px-1.5 py-0.5 text-muted">Saves</span>
                        )}
                        {core.supports_savestates && (
                          <span className="rounded-md border border-line bg-inset px-1.5 py-0.5 text-muted">Save states</span>
                        )}
                        {core.requires_firmware && (
                          <span
                            className={`rounded-md border px-1.5 py-0.5 font-medium ${
                              core.firmware_missing
                                ? 'border-danger/35 bg-danger/10 text-danger'
                                : 'border-success/35 bg-success/10 text-success'
                            }`}
                          >
                            {core.firmware_missing ? 'BIOS obrigatória ausente' : 'BIOS verificada'}
                          </span>
                        )}
                        {core.linked_games > 0 && (
                          <span className="rounded-md border border-line bg-inset px-1.5 py-0.5 text-ink">
                            {core.linked_games} jogo(s) vinculado(s)
                          </span>
                        )}
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/70 pt-3">
                      <div className="flex flex-wrap gap-x-3 text-[11px] text-muted">
                        <span>
                          Última: <strong className="font-mono text-ink">{core.latest_version || '—'}</strong>
                        </span>
                        <span>
                          Espaço: <strong className="font-mono text-ink">{formatStorageBytes(core.disk_usage_bytes)}</strong>
                        </span>
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5">
                        {(!core.installed || core.update_available) && (
                          <button
                            type="button"
                            disabled={busyAction !== null || !core.os_supported}
                            onClick={() => void handleQuickInstallCore(core)}
                            className={core.installed ? button : primaryButton}
                          >
                            {busyAction === `core:${core.id}` ? (
                              <LoaderCircle size={13} className="animate-spin" aria-hidden="true" />
                            ) : (
                              <ArrowDownToLine size={13} aria-hidden="true" />
                            )}
                            {core.installed ? 'Atualizar' : 'Instalar'}
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => setManagingCore(core)}
                          className={button}
                        >
                          <SlidersHorizontal size={13} aria-hidden="true" />
                          Gerenciar versões
                        </button>
                      </div>
                    </div>
                  </article>
                ))}
              </div>
            )}
          </section>
        </div>
      ) : activeTab === 'firmware' ? (
        <section className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-line bg-surface p-4 shadow-xs">
            <div className="space-y-1">
              <h2 className="font-display text-base font-semibold text-ink">BIOS e Firmware</h2>
              <p className="text-xs text-muted">
                Importe seus próprios arquivos de BIOS exigidos por consoles como PlayStation, Sega CD, Neo Geo ou Famicom Disk System. Nenhum arquivo protegido é distribuído pelo Retrorb.
              </p>
              {firmwareQuery.data?.firmware_dir && (
                <p className="font-mono text-[11px] text-muted">
                  Pasta compartilhada: {firmwareQuery.data.firmware_dir}
                </p>
              )}
            </div>
            <div>
              <input
                ref={firmwareInputRef}
                type="file"
                className="hidden"
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  if (file) void handleFirmwareUpload(file);
                  e.currentTarget.value = '';
                }}
              />
              <button
                type="button"
                disabled={busyAction !== null}
                onClick={() => firmwareInputRef.current?.click()}
                className={primaryButton}
              >
                {busyAction === 'import-firmware' ? (
                  <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                ) : (
                  <Upload size={14} aria-hidden="true" />
                )}
                Importar BIOS / Firmware
              </button>
            </div>
          </div>

          <div className="space-y-2">
            {firmwareItems.map((item) => (
              <div
                key={item.id}
                className={`flex flex-wrap items-center justify-between gap-3 rounded-2xl border p-4 text-xs ${
                  item.present
                    ? 'border-line bg-surface'
                    : item.required
                      ? 'border-danger/40 bg-danger/5'
                      : 'border-line bg-surface/70'
                }`}
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-sm font-semibold text-ink">{item.filename}</span>
                    {item.required ? (
                      <span className="rounded-full bg-danger/15 px-2 py-0.5 text-[10px] font-semibold text-danger">
                        Obrigatória
                      </span>
                    ) : (
                      <span className="rounded-full border border-line bg-inset px-2 py-0.5 text-[10px] text-muted">
                        Opcional
                      </span>
                    )}
                    {item.present ? (
                      <span className="inline-flex items-center gap-1 rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                        <ShieldCheck size={11} aria-hidden="true" />
                        Presente ({formatStorageBytes(item.size_bytes ?? 0)})
                      </span>
                    ) : (
                      <span className="rounded-full bg-inset px-2 py-0.5 text-[10px] font-medium text-muted">
                        Ausente
                      </span>
                    )}
                  </div>
                  <p className="text-xs text-muted">{item.description}</p>
                  <div className="flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-muted">
                    {item.core_ids.length > 0 && (
                      <span>Cores: <strong className="font-mono text-ink">{item.core_ids.join(', ')}</strong></span>
                    )}
                    {item.dependent_games && item.dependent_games.length > 0 && (
                      <span>Jogos instalados: <strong className="text-ink">{item.dependent_games.join(', ')}</strong></span>
                    )}
                    {item.actual_sha256 && (
                      <span className="font-mono">SHA-256: {item.actual_sha256.slice(0, 16)}…</span>
                    )}
                  </div>
                </div>

                {item.present && (
                  <button
                    type="button"
                    disabled={busyAction !== null}
                    onClick={() => void handleDeleteFirmware(item.filename)}
                    className="inline-flex min-h-9 items-center gap-1.5 rounded-[10px] border border-danger/35 bg-danger/10 px-3 py-1.5 text-xs font-medium text-danger hover:bg-danger/20"
                  >
                    <Trash2 size={13} aria-hidden="true" />
                    Remover
                  </button>
                )}
              </div>
            ))}
          </div>
        </section>
      ) : (
        <section className="space-y-4">
          <div className="rounded-2xl border border-line bg-surface p-5 shadow-xs space-y-4">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <div>
                <h2 className="font-display text-base font-semibold text-ink">Armazenamento de emulação</h2>
                <p className="text-xs text-muted">
                  Todos os runtimes, cores, configurações globais e firmwares são compartilhados em{' '}
                  <code className="rounded border border-line bg-inset px-1.5 py-0.5 font-mono text-[11px] text-ink">
                    {storage?.emulators_dir || 'emulators/retroarch'}
                  </code>
                </p>
              </div>
              <span className="font-display text-xl font-bold tabular-nums text-ink">
                {formatStorageBytes(storage?.total_bytes ?? 0)}
              </span>
            </div>

            {storage && storage.total_bytes > 0 && (
              <div className="flex h-3 overflow-hidden rounded-full bg-inset">
                {[
                  { val: storage.runtimes_bytes, color: 'bg-accent' },
                  { val: storage.cores_bytes, color: 'bg-brand-teal' },
                  { val: storage.assets_config_bytes, color: 'bg-brand-gold' },
                  { val: storage.firmware_bytes, color: 'bg-brand-coral' },
                ].map((seg, i) => (
                  <div
                    key={i}
                    className={seg.color}
                    style={{ width: `${(seg.val / Math.max(storage.total_bytes, 1)) * 100}%` }}
                  />
                ))}
              </div>
            )}

            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              {[
                { label: 'RetroArch runtimes', bytes: storage?.runtimes_bytes ?? 0, note: `${storage?.runtime_count ?? 0} versão(ões)` },
                { label: 'Cores', bytes: storage?.cores_bytes ?? 0, note: `${storage?.core_version_count ?? 0} instalação(ões)` },
                { label: 'Assets e configurações', bytes: storage?.assets_config_bytes ?? 0, note: 'core-info / autoconfig' },
                { label: 'BIOS e firmware', bytes: storage?.firmware_bytes ?? 0, note: `${storage?.firmware_count ?? 0} arquivo(s)` },
              ].map((card) => (
                <div key={card.label} className="rounded-xl border border-line bg-inset/60 p-3.5">
                  <p className="text-xs font-medium text-muted">{card.label}</p>
                  <p className="mt-1 font-display text-lg font-semibold tabular-nums text-ink">
                    {formatStorageBytes(card.bytes)}
                  </p>
                  <p className="mt-0.5 text-[11px] text-muted">{card.note}</p>
                </div>
              ))}
            </div>
          </div>
        </section>
      )}

      {managingCore && (
        <CoreVersionsModal
          core={managingCore}
          onClose={() => setManagingCore(null)}
          onMutated={() => void refreshAllEmulation()}
        />
      )}
      {runtimeModalOpen && (
        <RuntimeVersionsModal
          onClose={() => setRuntimeModalOpen(false)}
          onMutated={() => void refreshAllEmulation()}
        />
      )}
    </div>
  );
}
