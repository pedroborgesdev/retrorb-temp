import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  ArrowDownToLine,
  ArrowRight,
  Check,
  CheckCircle2,
  Cpu,
  HardDrive,
  Info,
  Layers3,
  LoaderCircle,
  RefreshCw,
  Search,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Upload,
  Wrench,
  X,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import definitiveWallpaperUrl from '../assets/wallpapers/definitive.png';
import {
  emulationApi,
  subscribeEmulationEvents,
  type CoreSummary,
  type EmulationEvent,
  type EmulationUpdatesResponse,
} from '../api/emulation';
import { Listbox } from '../components/Listbox';
import { RetroArchIcon } from '../components/RetroArchIcon';
import { PageBackdrop } from '../components/PageBackdrop';
import { resolveRetroArchSection, type RetroArchSection } from '../components/RetroArchSidebar';
import { button, EmptyState, ErrorState, input, LoadingState, Modal, primaryButton } from '../components/ui';
import { getLocale, useLocale } from '../i18n';
import { useEmulationT, type EmulationKey } from '../i18n/emulation';
import { useLibrary } from '../store/useLibrary';

export type RetroArchTab = RetroArchSection;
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
  return `${val.toLocaleString(getLocale(), { maximumFractionDigits: val >= 100 ? 0 : 1 })} ${units[u]}`;
}

export function formatShortDate(iso?: string): string {
  if (!iso) return '—';
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return iso;
  return parsed.toLocaleDateString(getLocale(), {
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
  const t = useEmulationT();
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
      notify(t('coreVersions.installedNotice', { name: core.display_name, label }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('coreVersions.installError'));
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
      notify(t('coreVersions.preferredNotice', { name: core.display_name }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('coreVersions.preferredError'));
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
      notify(t('coreVersions.removedNotice', { key: installKey, name: core.display_name }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('coreVersions.removeError'));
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
      notify(t('coreVersions.manualImportedNotice', { key: res.install_key }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('coreVersions.manualImportError'));
    } finally {
      setBusyKey(null);
    }
  }

  return (
    <Modal title={t('coreVersions.title', { name: core.display_name })} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-xs leading-5 text-muted">
          {t('coreVersions.description')}
        </p>

        {actionError && (
          <div role="alert" className="flex items-start gap-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-xs text-danger">
            <AlertTriangle size={14} className="mt-0.5 shrink-0" aria-hidden="true" />
            <span>{actionError}</span>
          </div>
        )}

        <div className="max-h-[340px] space-y-2 overflow-y-auto pr-1">
          {versionsQuery.isPending && allRows.length === 0 ? (
            <div className="flex items-center justify-center py-6 text-xs text-muted">
              <LoaderCircle size={15} className="mr-2 animate-spin text-accent" aria-hidden="true" />
              {t('coreVersions.loading')}
            </div>
          ) : allRows.length === 0 ? (
            <div className="retro-glass-subtle rounded-xl border border-dashed p-4 text-center text-xs text-muted">
              {t('coreVersions.empty')}
            </div>
          ) : (
            allRows.map((v, idx) => {
              const isPreferred = preferredKey === v.install_key || v.preferred;
              const isLatest = idx === 0 && v.available;
              return (
                <div
                  key={v.install_key}
                  className={`flex flex-wrap items-center justify-between gap-2 rounded-xl border p-3 text-xs ${
                    isPreferred ? 'retro-glass border-accent/40 bg-accent/8' : 'retro-glass-subtle'
                  }`}
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-mono font-semibold text-ink">{v.version}</span>
                      {v.build_id && v.build_id !== v.version && (
                        <span className="retro-glass-subtle rounded border px-1.5 py-0.5 font-mono text-[10px] text-muted">
                          #{v.build_id}
                        </span>
                      )}
                      {isLatest && (
                        <span className="rounded-full bg-accent/15 px-2 py-0.5 text-[10px] font-semibold text-accent">
                          {t('coreVersions.latestBadge')}
                        </span>
                      )}
                      {isPreferred && v.installed && (
                        <span className="inline-flex items-center gap-1 rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                          <Check size={10} aria-hidden="true" />
                          {t('coreVersions.preferredBadge')}
                        </span>
                      )}
                      {v.manual && (
                        <span className="retro-glass-subtle rounded-full border px-2 py-0.5 text-[10px] text-muted">
                          {t('coreVersions.manualBadge')}
                        </span>
                      )}
                    </div>
                    <p className="text-[11px] text-muted">
                      {v.installed
                        ? t(
                            v.linked_games === 1
                              ? 'coreVersions.installedOneGame'
                              : 'coreVersions.installedManyGames',
                            { count: v.linked_games, size: formatStorageBytes(v.size_bytes) },
                          )
                        : t('coreVersions.availableForInstall')}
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
                        {t('coreVersions.install')}
                      </button>
                    )}
                    {v.installed && !isPreferred && (
                      <button
                        type="button"
                        disabled={busyKey !== null}
                        onClick={() => void handleSetPreferred(v.install_key)}
                        className={button}
                      >
                        {t('coreVersions.setDefault')}
                      </button>
                    )}
                    {v.installed && v.available && (
                      <button
                        type="button"
                        disabled={busyKey !== null}
                        title={t('coreVersions.reinstallTitle')}
                        onClick={() => void handleInstall(v.version, v.build_id, v.install_key, v.version)}
                        className={button}
                      >
                        <RefreshCw size={12} aria-hidden="true" />
                        {t('coreVersions.reinstall')}
                      </button>
                    )}
                    {v.installed && (
                      <button
                        type="button"
                        disabled={busyKey !== null}
                        title={
                          v.linked_games > 0
                            ? t('coreVersions.protectedTitle', { count: v.linked_games })
                            : t('coreVersions.uninstallTitle')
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
            {t('coreVersions.preferredFooter')}{' '}
            <strong className="font-mono text-ink">{preferredKey || t('coreVersions.latestBadge')}</strong>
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
              {t('coreVersions.importManual')}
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
  const t = useEmulationT();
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
      notify(t(repair ? 'runtimeVersions.repairedNotice' : 'runtimeVersions.installedNotice', { version }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('runtimeVersions.installError'));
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
      notify(t('runtimeVersions.preferredNotice', { key: installKey }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('runtimeVersions.preferredError'));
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
      notify(t('runtimeVersions.removedNotice', { key: installKey }));
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('runtimeVersions.removeError'));
    } finally {
      setBusyKey(null);
    }
  }

  return (
    <Modal title={t('runtimeVersions.title')} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-xs leading-5 text-muted">
          {t('runtimeVersions.description')}
        </p>

        {actionError && (
          <div role="alert" className="flex items-start gap-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-xs text-danger">
            <AlertTriangle size={14} className="mt-0.5 shrink-0" aria-hidden="true" />
            <span>{actionError}</span>
          </div>
        )}

        <div className="max-h-[360px] space-y-2 overflow-y-auto pr-1">
          {rows.map((rt, idx) => {
            const isPref = preferredKey === rt.install_key || rt.preferred;
            return (
              <div
                key={rt.install_key}
                className={`flex flex-wrap items-center justify-between gap-2 rounded-xl border p-3 text-xs ${
                  isPref ? 'retro-glass border-accent/40 bg-accent/8' : 'retro-glass-subtle'
                }`}
              >
                <div className="min-w-0 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-mono font-semibold text-ink">RetroArch {rt.version}</span>
                    {idx === 0 && rt.available && (
                      <span className="rounded-full bg-accent/15 px-2 py-0.5 text-[10px] font-semibold text-accent">
                        {t('runtimeVersions.latestBadge')}
                      </span>
                    )}
                    {isPref && rt.installed && (
                      <span className="rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                        {t('runtimeVersions.defaultBadge')}
                      </span>
                    )}
                  </div>
                  <p className="text-[11px] text-muted">
                    {rt.installed
                      ? t('runtimeVersions.installedMeta', {
                          count: rt.linked_games,
                          size: formatStorageBytes(rt.size_bytes),
                        })
                      : t('runtimeVersions.availableMeta', { os: rt.os, arch: rt.arch })}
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
                      {t('runtimeVersions.install')}
                    </button>
                  )}
                  {rt.installed && !isPref && (
                    <button
                      type="button"
                      disabled={busyKey !== null}
                      onClick={() => void handleSetPreferred(rt.install_key)}
                      className={button}
                    >
                      {t('runtimeVersions.useDefault')}
                    </button>
                  )}
                  {rt.installed && rt.available && (
                    <button
                      type="button"
                      disabled={busyKey !== null}
                      onClick={() => void handleInstall(rt.version, rt.build_id, rt.install_key, true)}
                      className={button}
                      title={t('runtimeVersions.repairTitle')}
                    >
                      <Wrench size={13} aria-hidden="true" />
                    </button>
                  )}
                  {rt.installed && (
                    <button
                      type="button"
                      disabled={busyKey !== null}
                      onClick={() => void handleUninstall(rt.install_key)}
                      title={t('runtimeVersions.removeUnusedTitle')}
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

const SECTION_SUBTITLE_KEYS: Record<RetroArchTab, EmulationKey> = {
  basic: 'subtitle.basic',
  firmware: 'subtitle.firmware',
  cores: 'subtitle.cores',
  runtime: 'subtitle.runtime',
  storage: 'subtitle.storage',
};

export function RetroArchPage() {
  const t = useEmulationT();
  const locale = useLocale();
  const [searchParams, setSearchParams] = useSearchParams();
  const queryClient = useQueryClient();
  const notify = useLibrary((s) => s.setNotice);
  const firmwareInputRef = useRef<HTMLInputElement>(null);
  const pendingFirmwareTargetRef = useRef<string | undefined>(undefined);

  const [activeTab, setActiveTab] = useState<RetroArchTab>(() =>
    resolveRetroArchSection(searchParams.get('tab')),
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
    setActiveTab(resolveRetroArchSection(searchParams.get('tab')));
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
        void queryClient.invalidateQueries({ queryKey: ['emulation-bundles'] });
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
  const bundlesQuery = useQuery({
    queryKey: ['emulation-bundles'],
    queryFn: ({ signal }) => emulationApi.listSupportBundles(signal),
    enabled: isBrowser,
  });

  function selectTab(next: RetroArchTab) {
    setActiveTab(next);
    const nextParams = new URLSearchParams(searchParams);
    if (next === 'basic') {
      nextParams.delete('tab');
    } else {
      nextParams.set('tab', next);
    }
    setSearchParams(nextParams, { replace: true });
  }

  async function refreshAllEmulation() {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ['emulation-runtimes'] }),
      queryClient.invalidateQueries({ queryKey: ['emulation-cores'] }),
      queryClient.invalidateQueries({ queryKey: ['emulation-firmware'] }),
      queryClient.invalidateQueries({ queryKey: ['emulation-storage'] }),
      queryClient.invalidateQueries({ queryKey: ['emulation-bundles'] }),
    ]);
  }

  async function handleInstallBundle(bundleId: string, bundleName: string) {
    setBusyAction(`bundle:${bundleId}`);
    try {
      const res = await emulationApi.installSupportBundle(bundleId);
      await refreshAllEmulation();
      notify(t('page.bundleInstalledNotice', { name: res.name || bundleName }));
    } catch (err) {
      notify(err instanceof Error ? err.message : t('page.bundleInstallError', { name: bundleName }));
    } finally {
      setBusyAction(null);
    }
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
        notify(res.message || t('page.offlineCatalogNotice'));
      } else if (pendingCount === 0) {
        notify(t('page.allUpToDateNotice'));
      } else {
        notify(t('page.updatesAvailableNotice', { count: pendingCount }));
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : t('page.checkUpdatesError'));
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
      notify(res.message || t('page.batchUpdatedNotice'));
    } catch (err) {
      notify(err instanceof Error ? err.message : t('page.batchUpdateError'));
    } finally {
      setBusyAction(null);
    }
  }

  async function handleInstallRuntimeLatest(repair = false) {
    setBusyAction(repair ? 'repair-runtime' : 'install-runtime');
    try {
      const res = await emulationApi.installRuntime({ repair, set_preferred: true });
      await refreshAllEmulation();
      notify(t(repair ? 'runtimeVersions.repairedNotice' : 'runtimeVersions.installedNotice', { version: res.version }));
    } catch (err) {
      notify(err instanceof Error ? err.message : t('page.runtimeInstallError'));
    } finally {
      setBusyAction(null);
    }
  }

  async function handleQuickInstallCore(core: CoreSummary) {
    setBusyAction(`core:${core.id}`);
    try {
      const res = await emulationApi.installCore(core.id, { set_preferred: true });
      await refreshAllEmulation();
      notify(t('page.coreInstalledNotice', { name: core.display_name, version: res.version }));
    } catch (err) {
      notify(err instanceof Error ? err.message : t('page.coreInstallError', { name: core.display_name }));
    } finally {
      setBusyAction(null);
    }
  }

  function triggerFirmwareUpload(targetPath?: string) {
    pendingFirmwareTargetRef.current = targetPath;
    firmwareInputRef.current?.click();
  }

  async function handleFirmwareUpload(file: File, targetPath?: string) {
    setBusyAction('import-firmware');
    try {
      const res = await emulationApi.importFirmware(file, targetPath);
      await refreshAllEmulation();
      notify(t('page.firmwareImportedNotice', { filename: res.filename }));
    } catch (err) {
      notify(err instanceof Error ? err.message : t('page.firmwareImportError'));
    } finally {
      pendingFirmwareTargetRef.current = undefined;
      setBusyAction(null);
    }
  }

  async function handleDeleteFirmware(filename: string) {
    setBusyAction(`del-fw:${filename}`);
    try {
      await emulationApi.deleteFirmware(filename);
      await refreshAllEmulation();
      notify(t('page.firmwareRemovedNotice', { filename }));
    } catch (err) {
      notify(err instanceof Error ? err.message : t('page.firmwareRemoveError'));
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
    return Array.from(set).sort((a, b) => a.localeCompare(b, locale));
  }, [allCores, locale]);

  const filteredCores = useMemo(
    () => filterCoresCatalog(allCores, search, filterMode, consoleFilter),
    [allCores, search, filterMode, consoleFilter],
  );

  const firmwareItems = firmwareQuery.data?.items ?? [];
  const missingRequiredForLibrary = firmwareItems.filter(
    (f) => f.required && !f.auto_downloadable && !f.present && (f.dependent_games?.length ?? 0) > 0,
  ).length;
  const relevantFirmware = firmwareItems.filter(
    (f) => f.present || (f.dependent_games?.length ?? 0) > 0,
  );
  const otherPlatformFirmware = firmwareItems.filter(
    (f) => !f.present && (f.dependent_games?.length ?? 0) === 0,
  );
  const storage = storageQuery.data;
  const supportBundles = bundlesQuery.data?.bundles ?? [];
  const requiredBundles = supportBundles.filter((b) => b.required);
  const optionalBundles = supportBundles.filter((b) => !b.required);
  const installedCores = useMemo(() => allCores.filter((c) => c.installed), [allCores]);
  const missingRequiredBundles = requiredBundles.filter((b) => !b.installed);
  const hasPendingUpdates =
    Boolean(lastUpdateSummary?.runtime_update?.update_available) ||
    Boolean(runtime?.current_version && runtime.latest_available && runtime.current_version !== runtime.latest_available) ||
    outdatedCoresCount > 0;

  async function handleInstallMissingBundles() {
    if (missingRequiredBundles.length === 0) return;
    setBusyAction('install-missing-bundles');
    try {
      for (const b of missingRequiredBundles) {
        await emulationApi.installSupportBundle(b.id);
      }
      await refreshAllEmulation();
      notify(t('page.missingBundlesInstalledNotice'));
    } catch (err) {
      notify(err instanceof Error ? err.message : t('page.missingBundlesInstallError'));
    } finally {
      setBusyAction(null);
    }
  }

  const isLoadingInitial = isBrowser && runtimesQuery.isPending && coresQuery.isPending;

  return (
    <div className="space-y-5">
      <PageBackdrop src={definitiveWallpaperUrl} />
      <div className="retro-glass-strong flex flex-wrap items-center justify-between gap-3 rounded-2xl border px-3.5 py-3 sm:px-5 sm:py-4">
        <div className="flex items-center gap-3">
          <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border border-accent/25 bg-accent/10 text-accent">
            <RetroArchIcon size={22} aria-hidden="true" />
          </div>
          <div>
            <h1 className="font-display text-xl font-semibold tracking-tight text-ink sm:text-2xl">
              RetroArch
            </h1>
            <p className="text-xs text-muted">{t(SECTION_SUBTITLE_KEYS[activeTab])}</p>
          </div>
        </div>

        {(activeTab === 'cores' || activeTab === 'runtime') && (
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
              {t('page.checkUpdates')}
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
              {t('page.updateAll')}
              {outdatedCoresCount > 0 && (
                <span className="rounded-full bg-black/20 px-1.5 py-0.5 text-[10px] font-bold tabular-nums">
                  {outdatedCoresCount}
                </span>
              )}
            </button>
          </div>
        )}
      </div>

      {env && !env.supported && (
        <div role="alert" className="flex items-start gap-2.5 rounded-2xl border border-danger/40 bg-danger/10 p-4 text-xs text-danger">
          <AlertTriangle size={16} className="mt-0.5 shrink-0" aria-hidden="true" />
          <div className="space-y-1">
            <p className="font-semibold">{t('page.unsupportedOsTitle', { os: env.os, arch: env.arch })}</p>
            <p className="opacity-90">{env.unsupported_note || t('page.unsupportedOsFallback')}</p>
          </div>
        </div>
      )}

      {liveProgress && (
        <div className="retro-rise retro-glass flex items-center gap-3 rounded-2xl border border-accent/35 p-3.5 text-xs">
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
        <div className="retro-glass-subtle flex items-center gap-2 rounded-xl border px-3.5 py-2.5 text-xs text-muted">
          <Info size={14} className="shrink-0 text-accent" aria-hidden="true" />
          <span>{lastUpdateSummary.message}</span>
        </div>
      )}

      <div role="tablist" aria-label={t('sidebar.ariaLabel')} className="flex flex-wrap gap-1.5 border-b border-line pb-2.5 md:hidden">
        {[
          { id: 'basic' as const, label: t('section.basic'), icon: Sparkles },
          {
            id: 'firmware' as const,
            label: missingRequiredForLibrary > 0 ? `${t('section.firmware')} (${missingRequiredForLibrary})` : t('section.firmware'),
            icon: missingRequiredForLibrary > 0 ? ShieldAlert : ShieldCheck,
          },
          { id: 'cores' as const, label: t('section.cores'), icon: Layers3 },
          { id: 'runtime' as const, label: t('section.runtime'), icon: Cpu },
          { id: 'storage' as const, label: t('section.storage'), icon: HardDrive },
        ].map(({ id, label, icon: Icon }) => {
          const active = activeTab === id;
          return (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={active}
              onClick={() => selectTab(id)}
              className={`inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5 text-xs font-medium transition-colors ${
                active
                  ? 'retro-glass border-accent/40 bg-accent/15 text-accent'
                  : 'retro-glass-interactive text-muted hover:text-ink'
              }`}
            >
              <Icon size={13} aria-hidden="true" />
              {label}
            </button>
          );
        })}
      </div>

      {isLoadingInitial ? (
        <LoadingState label={t('page.loadingLabel')} ariaLabel={t('page.loadingAria')} />
      ) : runtimesQuery.isError && coresQuery.isError ? (
        <ErrorState
          message={t('page.loadError')}
          retry={() => void refreshAllEmulation()}
        />
      ) : activeTab === 'basic' ? (
        <div className="space-y-5">
          {(() => {
            if (missingRequiredForLibrary > 0) {
              return (
                <div className="retro-glass flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-danger/35 p-5 shadow-sm">
                  <div className="flex items-start gap-3">
                    <ShieldAlert size={20} className="mt-0.5 shrink-0 text-danger" aria-hidden="true" />
                    <div className="space-y-0.5">
                      <h2 className="font-display text-base font-semibold text-ink">{t('basic.missingBiosTitle')}</h2>
                      <p className="text-xs text-muted">
                        {t('basic.missingBiosCount', { count: missingRequiredForLibrary })}
                      </p>
                    </div>
                  </div>
                  <button type="button" onClick={() => selectTab('firmware')} className={primaryButton}>
                    {t('basic.openBios')}
                    <ArrowRight size={14} aria-hidden="true" />
                  </button>
                </div>
              );
            }

            if (missingRequiredBundles.length > 0 && runtime?.current_version) {
              return (
                <div className="retro-glass flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-accent/35 p-5 shadow-sm">
                  <div className="flex items-start gap-3">
                    <Sparkles size={20} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
                    <div className="space-y-0.5">
                      <h2 className="font-display text-base font-semibold text-ink">{t('basic.incompleteUiTitle')}</h2>
                      <p className="text-xs text-muted">{t('basic.incompleteUiDesc')}</p>
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={busyAction !== null || (env && !env.supported)}
                    onClick={() => void handleInstallMissingBundles()}
                    className={primaryButton}
                  >
                    {busyAction === 'install-missing-bundles' ? (
                      <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                    ) : (
                      <ArrowDownToLine size={14} aria-hidden="true" />
                    )}
                    {t('basic.installUi')}
                  </button>
                </div>
              );
            }

            if (!runtime?.current_version) {
              return (
                <div className="retro-glass flex flex-wrap items-center justify-between gap-4 rounded-2xl border p-5 shadow-xs">
                  <div className="flex items-start gap-3">
                    <Sparkles size={20} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
                    <div className="space-y-0.5">
                      <h2 className="font-display text-base font-semibold text-ink">{t('basic.autoInstallTitle')}</h2>
                      <p className="text-xs text-muted">
                        {t('basic.autoInstallDesc')}
                      </p>
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={busyAction !== null || (env && !env.supported)}
                    onClick={() => void handleInstallRuntimeLatest(false)}
                    className={button}
                  >
                    {busyAction === 'install-runtime' ? (
                      <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                    ) : (
                      <ArrowDownToLine size={14} aria-hidden="true" />
                    )}
                    {t('basic.installNow')}
                  </button>
                </div>
              );
            }

            if (hasPendingUpdates) {
              return (
                <div className="retro-glass flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-accent/35 p-5 shadow-sm">
                  <div className="flex items-start gap-3">
                    <RefreshCw size={20} className="mt-0.5 shrink-0 text-accent" aria-hidden="true" />
                    <div className="space-y-0.5">
                      <h2 className="font-display text-base font-semibold text-ink">{t('basic.updatesAvailableTitle')}</h2>
                      <p className="text-xs text-muted">{t('basic.updatesAvailableDesc')}</p>
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={busyAction !== null || (env && !env.supported)}
                    onClick={() => void handleInstallBatchUpdates()}
                    className={primaryButton}
                  >
                    {busyAction === 'install-updates' ? (
                      <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                    ) : (
                      <ArrowDownToLine size={14} aria-hidden="true" />
                    )}
                    {t('basic.update')}
                  </button>
                </div>
              );
            }

            return (
              <div className="retro-glass flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-success/35 p-5 shadow-sm">
                <div className="flex items-start gap-3">
                  <CheckCircle2 size={20} className="mt-0.5 shrink-0 text-success" aria-hidden="true" />
                  <div className="space-y-0.5">
                    <h2 className="font-display text-base font-semibold text-ink">{t('basic.allReadyTitle')}</h2>
                    <p className="text-xs text-muted">{t('basic.allReadyDesc')}</p>
                  </div>
                </div>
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
                  {t('page.checkUpdates')}
                </button>
              </div>
            );
          })()}

          <div className="grid gap-3 sm:grid-cols-3">
            <button
              type="button"
              onClick={() => selectTab('runtime')}
              className="retro-glass-interactive rounded-2xl border p-4 text-left transition-colors"
            >
              <p className="text-xs text-muted">RetroArch</p>
              <p className="mt-1 font-display text-lg font-semibold text-ink">
                {runtime?.current_version ? t('basic.statInstalled') : t('basic.statAutomatic')}
              </p>
            </button>
            <button
              type="button"
              onClick={() => selectTab('cores')}
              className="retro-glass-interactive rounded-2xl border p-4 text-left transition-colors"
            >
              <p className="text-xs text-muted">{t('basic.statEmulators')}</p>
              <p className="mt-1 font-display text-lg font-semibold tabular-nums text-ink">
                {installedCoresCount}
              </p>
            </button>
            <button
              type="button"
              onClick={() => selectTab('storage')}
              className="retro-glass-interactive rounded-2xl border p-4 text-left transition-colors"
            >
              <p className="text-xs text-muted">{t('basic.statStorage')}</p>
              <p className="mt-1 font-display text-lg font-semibold tabular-nums text-ink">
                {formatStorageBytes(storage?.total_bytes ?? 0)}
              </p>
            </button>
          </div>

          <section className="space-y-3">
            <div className="retro-glass-strong flex items-center justify-between gap-2 rounded-xl border px-3 py-2">
              <h2 className="font-display text-base font-semibold tracking-tight text-ink">
                {t('basic.yourEmulators')}
              </h2>
              <button
                type="button"
                onClick={() => selectTab('cores')}
                className="inline-flex items-center gap-1 text-xs font-medium text-accent hover:underline"
              >
                {t('basic.advancedOptions')}
                <ArrowRight size={13} aria-hidden="true" />
              </button>
            </div>

            {installedCores.length === 0 ? (
              <div className="retro-glass rounded-2xl border border-dashed p-6 text-center text-xs text-muted">
                {t('basic.noEmulatorsYet')}
              </div>
            ) : (
              <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                {installedCores.map((core) => (
                  <div
                    key={core.id}
                    className="retro-glass flex items-center justify-between gap-3 rounded-xl border p-3.5 shadow-xs"
                  >
                    <div className="min-w-0">
                      <p className="truncate text-sm font-medium text-ink">{core.display_name}</p>
                      <p className="truncate text-xs text-muted">
                        {core.platforms.slice(0, 2).join(', ')}
                        {core.platforms.length > 2 ? ` +${core.platforms.length - 2}` : ''}
                      </p>
                    </div>
                    {core.update_available ? (
                      <button
                        type="button"
                        disabled={busyAction !== null || !core.os_supported}
                        onClick={() => void handleQuickInstallCore(core)}
                        className={button}
                      >
                        {busyAction === `core:${core.id}` ? (
                          <LoaderCircle size={12} className="animate-spin" aria-hidden="true" />
                        ) : (
                          <ArrowDownToLine size={12} aria-hidden="true" />
                        )}
                        {t('basic.update')}
                      </button>
                    ) : (
                      <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-success/15 px-2.5 py-0.5 text-[11px] font-semibold text-success">
                        <CheckCircle2 size={11} aria-hidden="true" />
                        {t('basic.readyBadge')}
                      </span>
                    )}
                  </div>
                ))}
              </div>
            )}
          </section>
        </div>
      ) : activeTab === 'runtime' ? (
        <div className="space-y-5">
          <div className="retro-glass rounded-2xl border p-4 shadow-sm sm:p-5">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="font-display text-base font-semibold tracking-tight text-ink">
                    {t('runtime.title')}
                  </h2>
                  {env && (
                    <span className="retro-glass-subtle rounded-full border px-2.5 py-0.5 font-mono text-[11px] text-muted">
                      {env.os} / {env.arch}
                    </span>
                  )}
                  {runtime?.current_version ? (
                    <span className="inline-flex items-center gap-1 rounded-full border border-success/35 bg-success/15 px-2.5 py-0.5 text-[11px] font-semibold text-success">
                      <CheckCircle2 size={12} aria-hidden="true" />
                      {t('runtime.installedVersion', { version: runtime.current_version })}
                    </span>
                  ) : (
                    <span className="retro-glass-subtle rounded-full border px-2.5 py-0.5 text-[11px] text-muted">
                      {t('runtime.autoOnFirstGame')}
                    </span>
                  )}
                </div>
                <p className="text-xs text-muted">
                  {t('runtime.sharedSummary', { count: runtime?.installed_versions.length ?? 0 })}
                </p>
                <div className="flex flex-wrap gap-x-4 gap-y-1 pt-1 text-[11px] text-muted">
                  <span>{t('runtime.latestLabel')} <strong className="font-mono text-ink">{runtime?.latest_available || '—'}</strong></span>
                  <span>{t('runtime.storageLabel')} <strong className="font-mono text-ink">{formatStorageBytes(runtime?.disk_usage_bytes ?? 0)}</strong></span>
                  <span>{t('runtime.lastUpdatedLabel')} <strong className="text-ink">{formatShortDate(runtime?.last_updated_at)}</strong></span>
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
                  {runtime?.current_version ? t('runtime.installLatest') : t('runtime.installRetroArch')}
                </button>
                {runtime?.current_version && (
                  <button
                    type="button"
                    disabled={busyAction !== null || (env && !env.supported)}
                    onClick={() => void handleInstallRuntimeLatest(true)}
                    className={button}
                  >
                    <Wrench size={13} aria-hidden="true" />
                    {t('runtime.repair')}
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => setRuntimeModalOpen(true)}
                  className={button}
                >
                  <SlidersHorizontal size={13} aria-hidden="true" />
                  {t('runtime.manageVersions')}
                </button>
              </div>
            </div>
          </div>

          {supportBundles.length > 0 && (
            <div className="retro-glass space-y-3 rounded-2xl border p-4 shadow-sm sm:p-5">
              <div className="space-y-0.5">
                <h2 className="font-display text-base font-semibold tracking-tight text-ink">
                  {t('runtime.bundlesTitle')}
                </h2>
                <p className="text-xs text-muted">
                  {t('runtime.bundlesDesc')}
                </p>
              </div>

              <div className="grid gap-2 sm:grid-cols-3">
                {requiredBundles.map((b) => {
                  const busy = busyAction === `bundle:${b.id}`;
                  return (
                    <div
                      key={b.id}
                      className="retro-glass-subtle flex flex-col justify-between gap-2.5 rounded-xl border p-3 text-xs"
                    >
                      <div className="space-y-1">
                        <div className="flex flex-wrap items-center justify-between gap-1.5">
                          <span className="font-semibold text-ink">{b.name}</span>
                          {b.installed ? (
                            <span className="inline-flex items-center gap-1 rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                              <CheckCircle2 size={11} aria-hidden="true" />
                              {t('runtime.bundleInstalled')}
                            </span>
                          ) : (
                            <span className="rounded-full bg-danger/15 px-2 py-0.5 text-[10px] font-semibold text-danger">
                              {t('runtime.bundlePending', { size: b.approx_size_mb })}
                            </span>
                          )}
                        </div>
                        <p className="text-[11px] text-muted">{b.description}</p>
                      </div>
                      <div className="flex items-center justify-between gap-2 pt-1 text-[11px] text-muted">
                        <span className="font-mono">
                          {b.installed ? formatStorageBytes(b.size_bytes ?? 0) : b.filename}
                        </span>
                        <button
                          type="button"
                          disabled={busyAction !== null || (env && !env.supported)}
                          onClick={() => void handleInstallBundle(b.id, b.name)}
                          className={b.installed ? button : primaryButton}
                        >
                          {busy ? (
                            <LoaderCircle size={12} className="animate-spin" aria-hidden="true" />
                          ) : (
                            <ArrowDownToLine size={12} aria-hidden="true" />
                          )}
                          {b.installed ? t('runtime.bundleUpdate') : t('runtime.bundleInstall')}
                        </button>
                      </div>
                    </div>
                  );
                })}
              </div>

              {optionalBundles.length > 0 && (
                <details className="retro-glass-subtle rounded-xl border p-3 text-xs">
                  <summary className="cursor-pointer select-none font-medium text-ink">
                    {t('runtime.optionalBundlesSummary', { count: optionalBundles.length })}
                  </summary>
                  <div className="mt-3 grid gap-2 sm:grid-cols-2">
                    {optionalBundles.map((b) => {
                      const busy = busyAction === `bundle:${b.id}`;
                      return (
                        <div
                          key={b.id}
                          className="retro-glass-subtle flex flex-wrap items-center justify-between gap-3 rounded-xl border p-3"
                        >
                          <div className="min-w-0 flex-1 space-y-0.5">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-semibold text-ink">{b.name}</span>
                              <span className="retro-glass-subtle rounded-full border px-2 py-0.5 font-mono text-[10px] text-muted">
                                ~{b.approx_size_mb} MB
                              </span>
                              {b.installed && (
                                <span className="rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                                  {t('runtime.optionalBundleInstalled', { size: formatStorageBytes(b.size_bytes ?? 0) })}
                                </span>
                              )}
                            </div>
                            <p className="text-[11px] text-muted">{b.description}</p>
                          </div>
                          <button
                            type="button"
                            disabled={busyAction !== null || (env && !env.supported)}
                            onClick={() => void handleInstallBundle(b.id, b.name)}
                            className={button}
                          >
                            {busy ? (
                              <LoaderCircle size={12} className="animate-spin" aria-hidden="true" />
                            ) : (
                              <ArrowDownToLine size={12} aria-hidden="true" />
                            )}
                            {b.installed ? t('runtime.bundleReinstall') : t('runtime.bundleInstall')}
                          </button>
                        </div>
                      );
                    })}
                  </div>
                </details>
              )}
            </div>
          )}
        </div>
      ) : activeTab === 'cores' ? (
        <section className="space-y-3">
            <div className="retro-glass-strong flex flex-wrap items-center justify-between gap-3 rounded-xl border px-3 py-2">
              <div className="space-y-0.5">
                <h2 className="font-display text-base font-semibold tracking-tight text-ink">
                  {t('cores.title')}
                </h2>
                <p className="text-xs text-muted">
                  {t('cores.summary', { installed: installedCoresCount, total: allCores.length })}
                </p>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <div role="group" aria-label={t('cores.filterStatusAria')} className="retro-glass-subtle inline-flex rounded-xl border p-0.5 text-xs">
                  {(
                    [
                      ['all', t('cores.filterAll')],
                      ['installed', t('cores.filterInstalled')],
                      ['available', t('cores.filterAvailable')],
                    ] as const
                  ).map(([val, label]) => (
                    <button
                      key={val}
                      type="button"
                      aria-pressed={filterMode === val}
                      onClick={() => setFilterMode(val)}
                      className={`rounded-[9px] px-2.5 py-1 text-[11px] font-medium transition-colors ${
                        filterMode === val ? 'retro-glass text-ink shadow-xs' : 'text-muted hover:text-ink'
                      }`}
                    >
                      {label}
                    </button>
                  ))}
                </div>

                {availableConsoles.length > 0 && (
                  <Listbox
                    ariaLabel={t('cores.filterConsoleAria')}
                    value={consoleFilter}
                    onChange={setConsoleFilter}
                    className="w-52"
                    options={[
                      { value: '', label: t('cores.allConsoles') },
                      ...availableConsoles.map((c) => ({ value: c, label: c })),
                    ]}
                  />
                )}

                <div className="relative w-56">
                  <Search size={13} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted" aria-hidden="true" />
                  <input
                    aria-label={t('cores.searchAria')}
                    placeholder={t('cores.searchPlaceholder')}
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    className={`${input} h-9 min-h-9 pl-8 pr-7 text-xs sm:h-9 sm:min-h-9`}
                  />
                  {search && (
                    <button
                      type="button"
                      aria-label={t('cores.clearSearchAria')}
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
                title={t('cores.emptyTitle')}
                description={t('cores.emptyDesc')}
              />
            ) : (
              <div className="grid gap-3 md:grid-cols-2">
                {filteredCores.map((core) => (
                  <article
                    key={core.id}
                    className="retro-cv-core retro-glass flex flex-col justify-between gap-3 rounded-2xl border p-4 shadow-xs transition-colors hover:border-muted/50"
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
                              {t('cores.versionsInstalledBadge', { count: core.installed_count })}
                            </span>
                          ) : (
                            <span className="retro-glass-subtle rounded-full border px-2 py-0.5 text-[10px] text-muted">
                              {t('cores.notInstalledBadge')}
                            </span>
                          )}
                          {core.update_available && (
                            <span className="rounded-full bg-accent/15 px-2 py-0.5 text-[10px] font-semibold text-accent">
                              {t('cores.updateAvailableBadge')}
                            </span>
                          )}
                        </div>
                      </div>

                      <p className="text-xs leading-5 text-muted">{core.description}</p>

                      <div className="flex flex-wrap gap-1.5 text-[10px]">
                        {core.supports_saves !== false && (
                          <span className="retro-glass-subtle rounded-md border px-1.5 py-0.5 text-muted">{t('cores.savesTag')}</span>
                        )}
                        {core.supports_savestates && (
                          <span className="retro-glass-subtle rounded-md border px-1.5 py-0.5 text-muted">{t('cores.saveStatesTag')}</span>
                        )}
                        {core.requires_firmware && (
                          <span
                            className={`rounded-md border px-1.5 py-0.5 font-medium ${
                              core.firmware_missing
                                ? 'border-danger/35 bg-danger/10 text-danger'
                                : 'border-success/35 bg-success/10 text-success'
                            }`}
                          >
                            {core.firmware_missing ? t('cores.biosMissing') : t('cores.biosVerified')}
                          </span>
                        )}
                        {core.linked_games > 0 && (
                          <span className="retro-glass-subtle rounded-md border px-1.5 py-0.5 text-ink">
                            {t('cores.linkedGames', { count: core.linked_games })}
                          </span>
                        )}
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/70 pt-3">
                      <div className="flex flex-wrap gap-x-3 text-[11px] text-muted">
                        <span>
                          {t('cores.latestLabel')} <strong className="font-mono text-ink">{core.latest_version || '—'}</strong>
                        </span>
                        <span>
                          {t('cores.spaceLabel')} <strong className="font-mono text-ink">{formatStorageBytes(core.disk_usage_bytes)}</strong>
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
                            {core.installed ? t('cores.update') : t('cores.install')}
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => setManagingCore(core)}
                          className={button}
                        >
                          <SlidersHorizontal size={13} aria-hidden="true" />
                          {t('cores.manageVersions')}
                        </button>
                      </div>
                    </div>
                  </article>
                ))}
              </div>
            )}
          </section>
      ) : activeTab === 'firmware' ? (
        <section className="space-y-4">
          {missingRequiredForLibrary === 0 && (
            <div className="retro-glass flex items-start gap-2.5 rounded-2xl border border-success/35 p-4 text-xs text-success shadow-sm">
              <ShieldCheck size={16} className="mt-0.5 shrink-0" aria-hidden="true" />
              <div className="space-y-0.5">
                <p className="font-semibold">{t('firmware.allReadyTitle')}</p>
                <p className="text-ink/90">
                  {t('firmware.allReadyPrefix')}
                  <strong>{t('firmware.allReadyPlay')}</strong>
                  {t('firmware.allReadySuffix')}
                </p>
              </div>
            </div>
          )}

          <div className="retro-glass flex flex-wrap items-center justify-between gap-3 rounded-2xl border p-4 shadow-xs">
            <div className="space-y-1">
              <h2 className="font-display text-base font-semibold text-ink">{t('firmware.title')}</h2>
              <p className="text-xs text-muted">
                {t('firmware.description')}
              </p>
              {firmwareQuery.data?.firmware_dir && (
                <p className="font-mono text-[11px] text-muted">
                  {t('firmware.sharedFolder', { dir: firmwareQuery.data.firmware_dir })}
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
                  const target = pendingFirmwareTargetRef.current;
                  if (file) void handleFirmwareUpload(file, target);
                  e.currentTarget.value = '';
                }}
              />
              <button
                type="button"
                disabled={busyAction !== null}
                onClick={() => triggerFirmwareUpload(undefined)}
                className={primaryButton}
              >
                {busyAction === 'import-firmware' ? (
                  <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
                ) : (
                  <Upload size={14} aria-hidden="true" />
                )}
                {t('firmware.importButton')}
              </button>
            </div>
          </div>

          {relevantFirmware.length > 0 && (
            <div className="space-y-2">
              {relevantFirmware.map((item) => {
                const needsAttention = item.required && !item.auto_downloadable && !item.present && (item.dependent_games?.length ?? 0) > 0;
                return (
                  <div
                    key={item.id}
                    className={`retro-glass flex flex-wrap items-center justify-between gap-3 rounded-2xl border p-4 text-xs ${
                      needsAttention ? 'border-danger/40' : ''
                    }`}
                  >
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-mono text-sm font-semibold text-ink">{item.filename}</span>
                        {item.is_directory && (
                          <span className="retro-glass-subtle rounded-full border px-2 py-0.5 text-[10px] text-muted">
                            {t('firmware.folderBadge')}
                          </span>
                        )}
                        {item.auto_downloadable ? (
                          <span className="rounded-full bg-accent/15 px-2 py-0.5 text-[10px] font-semibold text-accent">
                            {t('firmware.automaticBadge')}
                          </span>
                        ) : item.required ? (
                          <span className="rounded-full bg-danger/15 px-2 py-0.5 text-[10px] font-semibold text-danger">
                            {t('firmware.requiredBadge')}
                          </span>
                        ) : (
                          <span className="retro-glass-subtle rounded-full border px-2 py-0.5 text-[10px] text-muted">
                            {t('firmware.optionalBadge')}
                          </span>
                        )}
                        {item.present ? (
                          <span className="inline-flex items-center gap-1 rounded-full bg-success/15 px-2 py-0.5 text-[10px] font-semibold text-success">
                            <ShieldCheck size={11} aria-hidden="true" />
                            {t('firmware.presentBadge', { size: formatStorageBytes(item.size_bytes ?? 0) })}
                          </span>
                        ) : (
                          <span className="retro-glass-subtle rounded-full border px-2 py-0.5 text-[10px] font-medium text-muted">
                            {t('firmware.missingBadge')}
                          </span>
                        )}
                      </div>
                      <p className="text-xs text-muted">{item.description}</p>
                      <div className="flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-muted">
                        {item.core_ids.length > 0 && (
                          <span>{t('firmware.coresLabel')} <strong className="font-mono text-ink">{item.core_ids.join(', ')}</strong></span>
                        )}
                        {item.dependent_games && item.dependent_games.length > 0 && (
                          <span>{t('firmware.installedGamesLabel')} <strong className="text-ink">{item.dependent_games.join(', ')}</strong></span>
                        )}
                        {item.actual_sha256 && (
                          <span className="font-mono">SHA-256: {item.actual_sha256.slice(0, 16)}…</span>
                        )}
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                      {!item.auto_downloadable && (!item.present || item.is_directory) && (
                        <button
                          type="button"
                          disabled={busyAction !== null}
                          onClick={() => triggerFirmwareUpload(item.filename)}
                          className={item.present ? button : primaryButton}
                        >
                          <Upload size={13} aria-hidden="true" />
                          {item.present ? t('firmware.add') : t('firmware.import')}
                        </button>
                      )}
                      {item.present && (
                        <button
                          type="button"
                          disabled={busyAction !== null}
                          onClick={() => void handleDeleteFirmware(item.filename)}
                          className="inline-flex min-h-9 items-center gap-1.5 rounded-[10px] border border-danger/35 bg-danger/10 px-3 py-1.5 text-xs font-medium text-danger hover:bg-danger/20"
                        >
                          <Trash2 size={13} aria-hidden="true" />
                          {t('firmware.remove')}
                        </button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}

          {otherPlatformFirmware.length > 0 && (
            <details className="retro-glass rounded-2xl border p-4 text-xs">
              <summary className="cursor-pointer select-none font-medium text-ink">
                {t('firmware.otherPlatformsSummary', { count: otherPlatformFirmware.length })}
              </summary>
              <div className="mt-3 space-y-2">
                {otherPlatformFirmware.map((item) => (
                  <div
                    key={item.id}
                    className="retro-glass-subtle flex flex-wrap items-center justify-between gap-3 rounded-xl border p-3"
                  >
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-mono text-xs font-semibold text-ink">{item.filename}</span>
                        {item.auto_downloadable && (
                          <span className="rounded-full bg-accent/15 px-2 py-0.5 text-[10px] font-semibold text-accent">
                            {t('firmware.automaticBadge')}
                          </span>
                        )}
                        <span className="retro-glass-subtle rounded-full border px-2 py-0.5 text-[10px] text-muted">
                          {item.required ? t('firmware.requiredWhenUsed') : t('firmware.optionalBadge')}
                        </span>
                      </div>
                      <p className="text-[11px] text-muted">{item.description}</p>
                      {item.platforms && item.platforms.length > 0 && (
                        <p className="text-[10px] text-muted">
                          {t('firmware.platformsLabel')} <strong className="text-ink">{item.platforms.join(', ')}</strong>
                        </p>
                      )}
                    </div>
                    {!item.auto_downloadable && (
                      <button
                        type="button"
                        disabled={busyAction !== null}
                        onClick={() => triggerFirmwareUpload(item.filename)}
                        className={button}
                      >
                        <Upload size={13} aria-hidden="true" />
                        {t('firmware.import')}
                      </button>
                    )}
                  </div>
                ))}
              </div>
            </details>
          )}
        </section>
      ) : (
        <section className="space-y-4">
          <div className="retro-glass rounded-2xl border p-5 shadow-xs space-y-4">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <div>
                <h2 className="font-display text-base font-semibold text-ink">{t('storage.title')}</h2>
                <p className="text-xs text-muted">
                  {t('storage.descriptionPrefix')}
                  <code className="retro-glass-subtle rounded border px-1.5 py-0.5 font-mono text-[11px] text-ink">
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
                {
                  label: t('storage.runtimesCard'),
                  bytes: storage?.runtimes_bytes ?? 0,
                  note: t('storage.runtimesCount', { count: storage?.runtime_count ?? 0 }),
                },
                {
                  label: t('storage.coresCard'),
                  bytes: storage?.cores_bytes ?? 0,
                  note: t('storage.coresCount', { count: storage?.core_version_count ?? 0 }),
                },
                {
                  label: t('storage.assetsCard'),
                  bytes: storage?.assets_config_bytes ?? 0,
                  note: 'core-info / autoconfig',
                },
                {
                  label: t('storage.firmwareCard'),
                  bytes: storage?.firmware_bytes ?? 0,
                  note: t('storage.firmwareCount', { count: storage?.firmware_count ?? 0 }),
                },
              ].map((card) => (
                <div key={card.label} className="retro-glass-subtle rounded-xl border p-3.5">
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
