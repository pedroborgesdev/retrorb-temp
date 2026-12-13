import type { ResourceOperationProgress } from '../../api/resources';
import { useCoreT } from '../../i18n/core';

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KiB', 'MiB', 'GiB'];
  let value = bytes / 1024;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit += 1; }
  return `${value.toFixed(1)} ${units[unit]}`;
}

export function ResourceProgress({ progress, title }: { progress: ResourceOperationProgress; title: string }) {
  const t = useCoreT();
  const stageKey = `resources.stage.${progress.stage}` as Parameters<typeof t>[0];
  const stage = t(stageKey);
  return <div className="mt-3 w-full" aria-live="polite">
    <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2 text-[10px] text-muted">
      <span>{title} · {stage}</span>
      <span>{progress.percent != null ? `${progress.percent}%` : progress.total_bytes ? `${formatBytes(progress.received_bytes ?? 0)} / ${formatBytes(progress.total_bytes)}` : progress.received_bytes ? formatBytes(progress.received_bytes) : ''}</span>
    </div>
    <div
      role="progressbar"
      aria-label={`${title}: ${stage}`}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={progress.percent}
      className="h-1.5 overflow-hidden rounded-full bg-inset sm:h-2"
    >
      <div
        className={`h-full rounded-full bg-accent transition-[width] duration-300 ease-out ${progress.percent == null ? 'w-[35%] animate-pulse' : ''}`}
        style={progress.percent == null ? undefined : { width: `${progress.percent}%` }}
      />
    </div>
  </div>;
}
