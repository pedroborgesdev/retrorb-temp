import { AlertTriangle, CheckCircle2, FolderOpen, LoaderCircle, RotateCw, ShieldAlert } from 'lucide-react';
import { Link } from 'react-router-dom';
import type { FirmwareRequirement, GameEmulationStatus } from '../api/emulation';
import { useEmulationT } from '../i18n/emulation';
import { button, Modal, primaryButton } from './ui';

export function LaunchProgressModal({
  title,
  status,
  errorMessage,
  missingFirmware,
  standaloneNote,
  onClose,
  onOpenFolder,
  onRetry,
}: {
  title: string;
  status: GameEmulationStatus | null;
  errorMessage: string | null;
  missingFirmware: FirmwareRequirement[];
  standaloneNote: string | null;
  onClose: () => void;
  onOpenFolder: () => void;
  onRetry?: () => void;
}) {
  const t = useEmulationT();
  const steps = status?.steps ?? [];
  const pct = Math.min(100, Math.max(0, status?.progress_percent ?? 0));
  const failed = Boolean(errorMessage || status?.state === 'failed' || missingFirmware.length > 0 || standaloneNote);

  return (
    <Modal title={t('launch.title')} onClose={onClose}>
      <div className="space-y-4">
        <div className="space-y-1">
          <p className="text-sm font-semibold text-ink">{title}</p>
          {status?.current_step && !failed && (
            <p className="text-xs text-muted">{status.current_step}</p>
          )}
        </div>

        {!failed && (
          <div className="space-y-1.5">
            <div className="flex items-center justify-between text-[11px] font-medium text-muted">
              <span>{t('launch.progress')}</span>
              <span className="font-mono font-semibold text-accent tabular-nums">{pct}%</span>
            </div>
            <div className="h-2 overflow-hidden rounded-full bg-inset">
              <div
                className="h-full rounded-full bg-accent transition-[width] duration-200"
                style={{ width: `${Math.max(6, pct)}%` }}
              />
            </div>
          </div>
        )}

        {steps.length > 0 && (
          <ul className="retro-glass-subtle space-y-2 rounded-xl border p-3 text-xs">
            {steps.map((step) => {
              const showErrorIcon = step.status === 'error' || (failed && step.status === 'active');
              return (
                <li key={step.id} className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    {step.status === 'done' ? (
                      <CheckCircle2 size={14} className="shrink-0 text-success" aria-hidden="true" />
                    ) : showErrorIcon ? (
                      <AlertTriangle size={14} className="shrink-0 text-danger" aria-hidden="true" />
                    ) : step.status === 'active' ? (
                      <LoaderCircle size={14} className="shrink-0 animate-spin text-accent" aria-hidden="true" />
                    ) : (
                      <span aria-hidden="true" className="size-3.5 shrink-0 rounded-full border border-line" />
                    )}
                    <span className={step.status === 'pending' ? 'text-muted' : 'font-medium text-ink'}>
                      {step.label}
                    </span>
                  </div>
                  {step.status === 'active' && !failed && step.progress_percent != null && step.progress_percent > 0 && (
                    <span className="font-mono text-[11px] text-accent tabular-nums">{step.progress_percent}%</span>
                  )}
                </li>
              );
            })}
          </ul>
        )}

        {missingFirmware.length > 0 && (
          <div role="alert" className="space-y-2.5 rounded-xl border border-danger/40 bg-danger/10 p-3.5 text-xs">
            <div className="flex items-start gap-2 text-danger">
              <ShieldAlert size={16} className="mt-0.5 shrink-0" aria-hidden="true" />
              <div className="space-y-1">
                <p className="font-semibold">{t('launch.missingBiosTitle')}</p>
                <p className="opacity-90">
                  {t('launch.missingBiosHint')}
                </p>
                <ul className="list-disc pl-4 font-mono text-[11px]">
                  {missingFirmware.map((fw) => (
                    <li key={fw.filename}>{fw.filename}</li>
                  ))}
                </ul>
              </div>
            </div>
            <div className="flex flex-wrap justify-end gap-2">
              <Link to="/retroarch?tab=firmware" onClick={onClose} className={primaryButton}>
                {t('launch.openBiosFirmware')}
              </Link>
            </div>
          </div>
        )}

        {standaloneNote && (
          <div className="retro-glass-subtle space-y-3 rounded-xl border p-3.5 text-xs">
            <p className="font-semibold text-ink">{t('launch.standaloneTitle')}</p>
            <p className="leading-5 text-muted">{standaloneNote}</p>
            <div className="flex flex-wrap justify-end gap-2">
              <button type="button" onClick={onOpenFolder} className={button}>
                <FolderOpen size={14} aria-hidden="true" />
                {t('launch.openGameFolder')}
              </button>
            </div>
          </div>
        )}

        {errorMessage && missingFirmware.length === 0 && !standaloneNote && (
          <div role="alert" className="space-y-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-xs text-danger">
            <div className="flex items-start gap-2">
              <AlertTriangle size={15} className="mt-0.5 shrink-0" aria-hidden="true" />
              <span className="break-words">{errorMessage}</span>
            </div>
            {(status?.logs?.length ?? 0) > 0 && (
              <details className="rounded-lg border border-danger/25 bg-black/25 p-2 text-[11px] text-ink/90">
                <summary className="cursor-pointer select-none font-medium text-danger/90">
                  {t('launch.technicalDetails')}
                </summary>
                <pre className="mt-2 max-h-36 overflow-auto whitespace-pre-wrap break-all font-mono leading-4 text-muted">
                  {(status?.logs ?? []).slice(-15).join('\n')}
                </pre>
              </details>
            )}
          </div>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
          <span className="self-center text-[11px] text-muted">
            {failed ? t('launch.fixAndRetry') : t('launch.autoLaunchHint')}
          </span>
          <div className="flex items-center gap-2">
            {failed && missingFirmware.length === 0 && !standaloneNote && onRetry && (
              <button type="button" onClick={onRetry} className={primaryButton}>
                <RotateCw size={13} aria-hidden="true" />
                {t('launch.retry')}
              </button>
            )}
            <button type="button" onClick={onClose} className={button}>
              {t('launch.close')}
            </button>
          </div>
        </div>
      </div>
    </Modal>
  );
}
