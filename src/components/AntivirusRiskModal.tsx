import { useState } from 'react';
import { LoaderCircle, ShieldAlert, Trash2 } from 'lucide-react';
import type { AntivirusReport } from '../types/contracts';
import { button, Modal } from './ui';

export function isAntivirusScanning(report?: AntivirusReport | null): boolean {
  return report?.status === 'pending' || report?.status === 'scanning';
}

export function isAntivirusRisky(report?: AntivirusReport | null): boolean {
  return (
    report?.status === 'quarantined' ||
    report?.status === 'infected' ||
    report?.status === 'inconclusive' ||
    report?.status === 'error'
  );
}

export function AntivirusRiskModal({
  title,
  filename,
  report,
  busy = false,
  onClose,
  onKeepAnyway,
  onDiscard,
}: {
  title: string;
  filename: string;
  report: AntivirusReport;
  busy?: boolean;
  onClose: () => void;
  onKeepAnyway: () => Promise<void> | void;
  onDiscard?: () => Promise<void> | void;
}) {
  const [accepted, setAccepted] = useState(false);

  return (
    <Modal title="Risco de segurança detectado" onClose={() => { if (!busy) onClose(); }}>
      <div className="space-y-4">
        <div className="flex items-start gap-3 rounded-xl border border-danger/40 bg-danger/10 p-3.5">
          <ShieldAlert size={18} className="mt-0.5 shrink-0 text-danger" />
          <div className="min-w-0 space-y-1 text-xs">
            <p className="font-semibold text-ink">{title}</p>
            <p className="break-all font-mono text-[11px] text-muted">{filename}</p>
            {report.threat_name && (
              <p className="font-mono text-[11px] font-semibold text-danger">
                Detecção: {report.threat_name}
              </p>
            )}
            {report.error && !report.threat_name && (
              <p className="text-[11px] text-danger">{report.error}</p>
            )}
            {report.sha256 && (
              <p className="break-all font-mono text-[10px] text-muted">
                SHA-256: {report.sha256}
              </p>
            )}
          </div>
        </div>

        <p className="text-xs leading-5 text-muted sm:text-[13px]">
          O módulo de antivírus local bloqueou este arquivo em quarentena por apresentar risco ou conteúdo suspeito. Ao optar por mantê-lo, você declara estar ciente dos riscos e assume <strong className="text-ink">total responsabilidade</strong> por manter e utilizar este arquivo no seu computador.
        </p>

        <label className="flex cursor-pointer items-start gap-2.5 rounded-xl border border-line bg-inset/70 p-3 text-xs text-ink">
          <input
            type="checkbox"
            checked={accepted}
            disabled={busy}
            onChange={(event) => setAccepted(event.target.checked)}
            className="mt-0.5 size-4 shrink-0 accent-[var(--retro-accent)]"
          />
          <span>
            Eu entendo os riscos e assumo total responsabilidade por manter este arquivo.
          </span>
        </label>

        <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
          {onDiscard && (
            <button
              type="button"
              disabled={busy}
              onClick={() => void onDiscard()}
              className="mr-auto inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/50 bg-danger/15 px-3 py-1.5 text-xs font-semibold text-danger transition hover:bg-danger/25 disabled:opacity-40 sm:min-h-10"
            >
              <Trash2 size={13} />
              Excluir arquivo
            </button>
          )}
          <button type="button" className={button} disabled={busy} onClick={onClose}>
            Cancelar
          </button>
          <button
            type="button"
            disabled={!accepted || busy}
            onClick={() => void onKeepAnyway()}
            className="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] border border-danger/60 bg-danger px-4 py-1.5 text-xs font-semibold text-paper shadow-sm transition hover:brightness-110 disabled:cursor-not-allowed disabled:opacity-40 sm:min-h-10 sm:text-[13px]"
          >
            {busy ? <LoaderCircle size={13} className="animate-spin" /> : <ShieldAlert size={13} />}
            Manter por minha conta e risco
          </button>
        </div>
      </div>
    </Modal>
  );
}
