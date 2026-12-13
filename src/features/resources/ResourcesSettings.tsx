import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Download, LoaderCircle, Trash2 } from 'lucide-react';
import { resourcesApi, type ResourceOperationProgress } from '../../api/resources';
import { desktopApi } from '../../api/desktop';
import { button, Modal, primaryButton } from '../../components/ui';
import { useCoreT } from '../../i18n/core';
import { useGameT } from '../../i18n/game';
import { ResourceProgress } from './ResourceProgress';
import { invalidateLaunchboxQueries } from './invalidateLaunchbox';

const launchboxKey = ['resource', 'launchbox'] as const;
const flareKey = ['resource', 'flaresolverr'] as const;
const clamKey = ['resource', 'clamav'] as const;
const antivirusKey = ['resource', 'antivirus'] as const;
type ResourceId = 'launchbox' | 'clamav' | 'flaresolverr';

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KiB', 'MiB', 'GiB'];
  let value = bytes / 1024;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit += 1; }
  return `${value.toFixed(1)} ${units[unit]}`;
}

function ResourceCard({
  title, description, status, installLabel, progress, error, busy, blocked, removeDisabled, onInstall, onRemove, footer,
}: {
  title: string; description: string; status: string; installLabel: string; progress?: ResourceOperationProgress | null;
  error?: string | null; busy: boolean; blocked: boolean; removeDisabled: boolean; onInstall: () => void; onRemove: () => void; footer?: string;
}) {
  const t = useCoreT();
  return <section className="border-b border-line py-4 last:border-0">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div className="min-w-0 flex-1 basis-60">
        <div className="flex items-center gap-2"><h3 className="text-sm font-semibold text-ink">{title}</h3><span className="rounded-full border border-line px-2 py-0.5 text-[10px] text-muted">{status}</span></div>
        <p className="mt-1 max-w-2xl text-xs leading-5 text-muted">{description}</p>
        {footer && <p className="mt-1.5 text-[10px] leading-4 text-muted">{footer}</p>}
      </div>
      <div className="flex shrink-0 flex-wrap gap-2">
        <button type="button" className={primaryButton} disabled={busy || blocked} onClick={onInstall}>
          {busy ? <LoaderCircle size={13} className="animate-spin" /> : <Download size={13} />}{installLabel}
        </button>
        <button type="button" className={button} disabled={busy || blocked || removeDisabled} onClick={onRemove}>
          <Trash2 size={13} />{t('resources.remove')}
        </button>
      </div>
    </div>
    {progress && <ResourceProgress progress={progress} title={title} />}
    {error && <p role="alert" className="mt-2 text-xs text-danger">{error}</p>}
  </section>;
}

export function ResourcesSettings() {
  const t = useCoreT();
  const gameT = useGameT();
  const queryClient = useQueryClient();
  const launchbox = useQuery({ queryKey: launchboxKey, queryFn: ({ signal }) => resourcesApi.launchboxStatus(signal), enabled: desktopApi.available, retry: false });
  const flare = useQuery({ queryKey: flareKey, queryFn: ({ signal }) => resourcesApi.flareSolverrStatus(signal), enabled: desktopApi.available, retry: false });
  const clam = useQuery({ queryKey: clamKey, queryFn: ({ signal }) => resourcesApi.clamAVStatus(signal), enabled: desktopApi.available, retry: false });
  const antivirus = useQuery({ queryKey: antivirusKey, queryFn: ({ signal }) => resourcesApi.antivirusStatus(signal), enabled: desktopApi.available, retry: false });
  const [active, setActive] = useState<{ id: ResourceId; action: 'install' | 'remove' } | null>(null);
  const [progress, setProgress] = useState<{ id: ResourceId; value: ResourceOperationProgress } | null>(null);
  const [errors, setErrors] = useState<Partial<Record<ResourceId, string>>>({});
  const [removeTarget, setRemoveTarget] = useState<ResourceId | null>(null);
  const statusError = launchbox.error || flare.error || clam.error || antivirus.error;
  if (!desktopApi.available) return <p className="py-5 text-xs leading-5 text-muted">{t('resources.desktopOnly')}</p>;

  const run = async (id: ResourceId, operation: 'install' | 'remove') => {
    setActive({ id, action: operation });
    setProgress(null);
    setErrors((previous) => ({ ...previous, [id]: undefined }));
    const onProgress = (value: ResourceOperationProgress) => setProgress({ id, value });
    try {
      if (id === 'launchbox') await resourcesApi.refreshLaunchbox(true, onProgress);
      else if (id === 'flaresolverr' && operation === 'install') await resourcesApi.installFlareSolverr(onProgress);
      else if (id === 'flaresolverr') await resourcesApi.removeFlareSolverr();
      else if (operation === 'install') await resourcesApi.installClamAV(onProgress);
      else await resourcesApi.removeClamAV();
      if (id === 'launchbox') await invalidateLaunchboxQueries(queryClient);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: launchboxKey }),
        queryClient.invalidateQueries({ queryKey: flareKey }),
        queryClient.invalidateQueries({ queryKey: clamKey }),
        queryClient.invalidateQueries({ queryKey: antivirusKey }),
      ]);
    } catch (reason) {
      setErrors((previous) => ({ ...previous, [id]: reason instanceof Error ? reason.message : t('resources.operationFailed') }));
      await queryClient.invalidateQueries({ queryKey: ['resource'] });
    } finally {
      setActive(null);
      setProgress(null);
    }
  };
  const remove = (id: ResourceId) => setRemoveTarget(id);
  const busyFor = (id: ResourceId) => active?.id === id;
  const progressFor = (id: ResourceId) => progress?.id === id ? progress.value : null;
  const launchboxStatus = launchbox.isLoading ? t('resources.checking') : launchbox.data?.ready ? t('resources.installed') : t('resources.requiredMissing');
  const flareStatus = flare.isLoading ? t('resources.checking') : flare.data?.installed ? `${t('resources.installed')} · ${flare.data.version}` : t('resources.notInstalled');
  const clamStatus = clam.isLoading ? t('resources.checking') : clam.data?.active ? `${t('resources.installed')} · ClamAV ${clam.data.version}` : clam.data?.installed ? t('resources.installedInactive') : t('resources.notInstalled');
  const av = antivirus.data;
  const clamDescription = clam.data?.active ? `${t('resources.clamavActive')} · ${clam.data.database_version}` : t('resources.clamavDesc');
  return <div className="py-1">
    <div className="border-b border-line py-4">
      <h2 className="text-sm font-semibold text-ink">{t('resources.title')}</h2>
      <p className="mt-1 max-w-2xl text-xs leading-5 text-muted">{t('resources.description')}</p>
    </div>
    {statusError && <p role="alert" className="border-b border-line py-3 text-xs text-danger">{statusError instanceof Error ? statusError.message : t('resources.statusFailed')}</p>}
    <ResourceCard title="LaunchBox" status={launchboxStatus} description={t('resources.launchboxDesc')} footer={launchbox.data?.stats?.database_size_bytes ? formatBytes(launchbox.data.stats.database_size_bytes) : t('resources.launchboxSize')}
      installLabel={launchbox.data?.ready ? t('resources.updateRepair') : t('resources.installRequired')} busy={busyFor('launchbox')} blocked={active !== null && !busyFor('launchbox')} removeDisabled onInstall={() => void run('launchbox', 'install')} onRemove={() => remove('launchbox')} progress={progressFor('launchbox')} error={errors.launchbox} />
    <ResourceCard title="ClamAV" status={clamStatus} description={clamDescription} footer={clam.data?.active ? `${t('resources.scannerActive')} · ${clam.data.database_version}` : `${t('resources.platformAssets')} · ${av?.engine ?? t('resources.builtinScanner')}`}
      installLabel={clam.data?.installed ? t('resources.updateRepair') : t('resources.installLatest')} busy={busyFor('clamav')} blocked={active !== null && !busyFor('clamav')} removeDisabled={!clam.data?.installed} onInstall={() => void run('clamav', 'install')} onRemove={() => remove('clamav')} progress={progressFor('clamav')} error={errors.clamav} />
    <ResourceCard title="FlareSolverr" status={flareStatus} description={t('resources.flareDesc')} footer={t('resources.flareSizeWarning')}
      installLabel={flare.data?.installed ? t('resources.updateRepair') : t('resources.installLatest')} busy={busyFor('flaresolverr')} blocked={active !== null && !busyFor('flaresolverr')} removeDisabled={!flare.data?.installed} onInstall={() => void run('flaresolverr', 'install')} onRemove={() => remove('flaresolverr')} progress={progressFor('flaresolverr')} error={errors.flaresolverr} />
    {removeTarget && <Modal title={`${t('resources.remove')} ${removeTarget === 'clamav' ? 'ClamAV' : 'FlareSolverr'}?`} onClose={() => setRemoveTarget(null)}>
      <div className="space-y-4">
        <p className="text-xs leading-5 text-muted sm:text-[13px]">{t('resources.removeConfirm')}</p>
        <div className="flex flex-wrap justify-end gap-2">
          <button type="button" className={button} onClick={() => setRemoveTarget(null)}>{gameT('common.cancel')}</button>
          <button type="button" className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/60 bg-danger px-4 py-1.5 text-xs font-semibold text-paper shadow-sm transition hover:brightness-110 sm:min-h-10 sm:text-[13px]" onClick={() => { const id = removeTarget; setRemoveTarget(null); void run(id, 'remove'); }}><Trash2 size={13} />{t('resources.remove')}</button>
        </div>
      </div>
    </Modal>}
  </div>;
}
