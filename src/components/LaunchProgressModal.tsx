import { AlertTriangle, CheckCircle2, FolderOpen, LoaderCircle, ShieldAlert } from 'lucide-react';
import { Link } from 'react-router-dom';
import type { FirmwareRequirement, GameEmulationStatus } from '../api/emulation';
import { button, Modal, primaryButton } from './ui';

export function LaunchProgressModal({
  title,
  status,
  errorMessage,
  missingFirmware,
  standaloneNote,
  onClose,
  onOpenFolder,
}: {
  title: string;
  status: GameEmulationStatus | null;
  errorMessage: string | null;
  missingFirmware: FirmwareRequirement[];
  standaloneNote: string | null;
  onClose: () => void;
  onOpenFolder: () => void;
}) {
  const steps = status?.steps ?? [];
  const pct = Math.min(100, Math.max(0, status?.progress_percent ?? 0));
  const failed = Boolean(errorMessage || status?.state === 'failed' || missingFirmware.length > 0 || standaloneNote);

  return (
    <Modal title="Preparando seu jogo" onClose={onClose}>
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
              <span>Progresso</span>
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
          <ul className="space-y-2 rounded-xl border border-line bg-inset/60 p-3 text-xs">
            {steps.map((step) => (
              <li key={step.id} className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2">
                  {step.status === 'done' ? (
                    <CheckCircle2 size={14} className="shrink-0 text-success" aria-hidden="true" />
                  ) : step.status === 'active' ? (
                    <LoaderCircle size={14} className="shrink-0 animate-spin text-accent" aria-hidden="true" />
                  ) : step.status === 'error' ? (
                    <AlertTriangle size={14} className="shrink-0 text-danger" aria-hidden="true" />
                  ) : (
                    <span aria-hidden="true" className="size-3.5 shrink-0 rounded-full border border-line" />
                  )}
                  <span className={step.status === 'pending' ? 'text-muted' : 'font-medium text-ink'}>
                    {step.label}
                  </span>
                </div>
                {step.status === 'active' && step.progress_percent != null && step.progress_percent > 0 && (
                  <span className="font-mono text-[11px] text-accent tabular-nums">{step.progress_percent}%</span>
                )}
              </li>
            ))}
          </ul>
        )}

        {missingFirmware.length > 0 && (
          <div role="alert" className="space-y-2.5 rounded-xl border border-danger/40 bg-danger/10 p-3.5 text-xs">
            <div className="flex items-start gap-2 text-danger">
              <ShieldAlert size={16} className="mt-0.5 shrink-0" aria-hidden="true" />
              <div className="space-y-1">
                <p className="font-semibold">BIOS obrigatória ausente</p>
                <p className="opacity-90">
                  Importe os arquivos necessários antes de iniciar este jogo:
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
                Abrir BIOS e Firmware
              </Link>
            </div>
          </div>
        )}

        {standaloneNote && (
          <div className="space-y-3 rounded-xl border border-line bg-inset/70 p-3.5 text-xs">
            <p className="font-semibold text-ink">Emulador standalone necessário</p>
            <p className="leading-5 text-muted">{standaloneNote}</p>
            <div className="flex flex-wrap justify-end gap-2">
              <button type="button" onClick={onOpenFolder} className={button}>
                <FolderOpen size={14} aria-hidden="true" />
                Abrir pasta do jogo
              </button>
            </div>
          </div>
        )}

        {errorMessage && missingFirmware.length === 0 && !standaloneNote && (
          <div role="alert" className="flex items-start gap-2 rounded-xl border border-danger/40 bg-danger/10 p-3 text-xs text-danger">
            <AlertTriangle size={15} className="mt-0.5 shrink-0" aria-hidden="true" />
            <span>{errorMessage}</span>
          </div>
        )}

        <div className="flex justify-between gap-2 pt-1">
          <span className="self-center text-[11px] text-muted">
            {failed ? 'Corrija o item acima e tente novamente.' : 'O jogo será iniciado automaticamente.'}
          </span>
          <button type="button" onClick={onClose} className={button}>
            Fechar
          </button>
        </div>
      </div>
    </Modal>
  );
}
