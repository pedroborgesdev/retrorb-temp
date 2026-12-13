import { useQuery } from '@tanstack/react-query';
import { HardDrive, Layers3, ShieldCheck, Sparkles, Wrench } from 'lucide-react';
import { Link, useSearchParams } from 'react-router-dom';
import { emulationApi } from '../api/emulation';
import { useEmulationT } from '../i18n/emulation';
import { RetroArchIcon } from './RetroArchIcon';

export type RetroArchSection = 'basic' | 'firmware' | 'cores' | 'runtime' | 'storage';

export function resolveRetroArchSection(raw: string | null): RetroArchSection {
  switch (raw) {
    case 'firmware':
    case 'cores':
    case 'runtime':
    case 'storage':
      return raw;
    case 'overview':
    case 'basic':
    default:
      return 'basic';
  }
}

function formatCompactBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '';
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(0)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GB`;
}

export function RetroArchSidebar() {
  const t = useEmulationT();
  const [searchParams] = useSearchParams();
  const activeSection = resolveRetroArchSection(searchParams.get('tab'));
  const isBrowser = typeof window !== 'undefined';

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

  const hasRuntime = Boolean(runtimesQuery.data?.current_version);
  const installedCoresCount = (coresQuery.data?.cores ?? []).filter((c) => c.installed).length;
  const missingBiosCount = (firmwareQuery.data?.items ?? []).filter(
    (f) => f.required && !f.auto_downloadable && !f.present && (f.dependent_games?.length ?? 0) > 0,
  ).length;
  const totalBytes = storageQuery.data?.total_bytes ?? 0;
  const storageLabel = formatCompactBytes(totalBytes);

  const basicItems: Array<{
    id: RetroArchSection;
    label: string;
    icon: typeof Sparkles;
    badge?: string | number;
    badgeTone?: 'danger' | 'neutral';
  }> = [
    { id: 'basic', label: t('section.basic'), icon: Sparkles },
    {
      id: 'firmware',
      label: t('section.firmware'),
      icon: ShieldCheck,
      badge: missingBiosCount > 0 ? missingBiosCount : undefined,
      badgeTone: 'danger',
    },
  ];

  const advancedItems: Array<{
    id: RetroArchSection;
    label: string;
    icon: typeof Layers3;
    badge?: string | number;
  }> = [
    {
      id: 'cores',
      label: t('section.cores'),
      icon: Layers3,
      badge: installedCoresCount > 0 ? installedCoresCount : undefined,
    },
    { id: 'runtime', label: t('section.runtime'), icon: Wrench },
    {
      id: 'storage',
      label: t('section.storage'),
      icon: HardDrive,
      badge: storageLabel || undefined,
    },
  ];

  const linkTo = (id: RetroArchSection) => (id === 'basic' ? '/retroarch' : `/retroarch?tab=${id}`);

  const renderNavItem = (
    item: { id: RetroArchSection; label: string; icon: typeof Layers3; badge?: string | number; badgeTone?: 'danger' | 'neutral' },
  ) => {
    const active = activeSection === item.id;
    const Icon = item.icon;
    return (
      <Link
        key={item.id}
        to={linkTo(item.id)}
        aria-current={active ? 'page' : undefined}
        className={`group relative flex h-10 items-center gap-2.5 rounded-xl border px-3 text-[13px] font-medium transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-accent ${
          active
            ? 'border-accent/30 bg-accent/12 text-accent shadow-xs'
            : 'border-transparent text-muted hover:bg-hover/70 hover:text-ink'
        }`}
      >
        {active && (
          <span aria-hidden="true" className="absolute bottom-2 left-0 top-2 w-[3px] rounded-r-full bg-accent" />
        )}
        <Icon size={16} className="shrink-0" aria-hidden="true" />
        <span className="min-w-0 flex-1 truncate">{item.label}</span>
        {item.badge != null && (
          <span
            className={`rounded-md px-1.5 py-0.5 font-mono text-[10px] font-semibold tabular-nums ${
              item.badgeTone === 'danger'
                ? 'bg-danger/15 text-danger'
                : 'retro-glass-subtle border text-muted'
            }`}
          >
            {item.badge}
          </span>
        )}
      </Link>
    );
  };

  return (
    <aside
      aria-label={t('sidebar.ariaLabel')}
      className="retro-glass-strong flex h-full w-[224px] lg:w-[244px] xl:w-[264px] 2xl:w-[292px] shrink-0 min-h-0 flex-col overflow-hidden border-r"
    >
      <div className="flex items-center justify-between gap-2 border-b border-line/80 px-4 py-3.5">
        <div className="flex items-center gap-2">
          <RetroArchIcon size={18} className="text-accent" aria-hidden="true" />
          <h2 className="font-display text-sm font-semibold tracking-tight text-ink">RetroArch</h2>
        </div>
        <span
          className={`rounded-md px-2 py-0.5 text-[11px] font-medium ${
            hasRuntime
              ? 'bg-success/15 text-success'
              : 'retro-glass-subtle border text-muted'
          }`}
        >
          {hasRuntime ? t('sidebar.ready') : t('sidebar.automatic')}
        </span>
      </div>

      <nav className="flex-1 space-y-5 overflow-y-auto px-3 py-4">
        <div className="space-y-1">
          <p className="px-3 pb-1 font-mono text-[10px] font-semibold uppercase tracking-[0.14em] text-muted/70">
            {t('sidebar.basicGroup')}
          </p>
          {basicItems.map(renderNavItem)}
        </div>

        <div className="space-y-1">
          <p className="px-3 pb-1 font-mono text-[10px] font-semibold uppercase tracking-[0.14em] text-muted/70">
            {t('sidebar.advancedGroup')}
          </p>
          {advancedItems.map(renderNavItem)}
        </div>
      </nav>
    </aside>
  );
}
