import { AlertCircle, ArrowRight, CheckCircle2, Download, ExternalLink, LoaderCircle, RefreshCw } from 'lucide-react';
import { type AppUpdateState } from '../api/desktop';
import { useCoreT } from '../i18n/core';
import { button, Modal, primaryButton } from './ui';

export function hasPendingUpdate(state: AppUpdateState | null): boolean {
  return (
    state !== null &&
    (state.status === 'available' || state.status === 'downloading' || state.status === 'downloaded')
  );
}

export function shouldPromptUpdate(state: AppUpdateState | null, promptedVersion: string | null): boolean {
  return (
    state !== null &&
    (state.status === 'available' || state.status === 'downloaded') &&
    Boolean(state.availableVersion) &&
    state.availableVersion !== promptedVersion
  );
}

export function AppUpdateModal({
  state,
  canCheck,
  installBlockReason,
  onAccept,
  onInstall,
  onCheck,
  onOpenRelease,
  onClose,
}: {
  state: AppUpdateState | null;
  canCheck: boolean;
  installBlockReason: 'game_running' | 'downloads_active' | null;
  onAccept: () => void;
  onInstall: () => void;
  onCheck: () => void;
  onOpenRelease: (url: string) => void;
  onClose: () => void;
}) {
  const t = useCoreT();
  const status = state?.status ?? (canCheck ? 'idle' : 'unsupported');
  const currentVersion = state?.currentVersion ?? '0.1.1';
  const availableVersion = state?.availableVersion ?? '';
  const hasUpdate = hasPendingUpdate(state);
  const isDownloading = status === 'downloading';
  const isDownloaded = status === 'downloaded';
  const isChecking = status === 'checking';
  const isError = status === 'error';

  const statusMessage =
    !canCheck
      ? t('settings.updates.webUnavailable')
      : state?.unsupportedReason === 'dev_mode'
        ? t('settings.updates.statusDevMode')
        : isChecking
          ? t('settings.updates.statusChecking')
          : status === 'available' && state?.unsupportedReason === 'linux_non_appimage'
            ? t('settings.updates.statusLinuxPackage', { version: availableVersion })
            : status === 'available'
              ? t('updater.modalQuestion', { version: availableVersion })
              : isDownloading
                ? t('settings.updates.statusDownloading', {
                    version: availableVersion,
                    percent: state?.progressPercent ?? 0,
                  })
                : isDownloaded
                  ? t('updater.modalQuestionDownloaded', { version: availableVersion })
                  : status === 'not-available'
                    ? t('settings.updates.statusNotAvailable')
                    : isError
                      ? t('settings.updates.statusError', { error: state?.error ?? '' })
                      : t('settings.updates.statusIdle');

  return (
    <Modal title={hasUpdate ? t('updater.modalTitle') : t('updater.modalStatusTitle')} onClose={onClose}>
      <div className="space-y-4">
        <div
          className={`flex items-start gap-3 rounded-xl border p-3.5 ${
            isError
              ? 'border-danger/35 bg-danger/10'
              : hasUpdate
                ? 'border-accent/35 bg-accent/10'
                : 'retro-glass-subtle'
          }`}
        >
          <span
            aria-hidden="true"
            className={`mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-xl border ${
              isError
                ? 'border-danger/35 bg-danger/15 text-danger'
                : hasUpdate
                  ? 'border-accent/35 bg-accent/15 text-accent'
                  : 'border-line/70 bg-inset/80 text-accent'
            }`}
          >
            {isError ? (
              <AlertCircle size={17} />
            ) : isChecking || isDownloading ? (
              <LoaderCircle size={17} className="animate-spin" />
            ) : status === 'not-available' ? (
              <CheckCircle2 size={17} className="text-success" />
            ) : (
              <RefreshCw size={17} />
            )}
          </span>
          <div className="min-w-0 flex-1 space-y-1">
            <p className="font-display text-sm font-semibold text-ink">
              {hasUpdate && availableVersion ? `Retrorb v${availableVersion}` : `Retrorb v${currentVersion}`}
            </p>
            {hasUpdate && availableVersion && (
              <p className="inline-flex items-center gap-1.5 font-mono text-[11px] text-muted">
                <span>v{currentVersion}</span>
                <ArrowRight size={11} aria-hidden="true" className="text-accent" />
                <span className="font-semibold text-accent">v{availableVersion}</span>
              </p>
            )}
            <p className={`text-xs leading-5 ${isError ? 'break-words text-danger' : 'text-muted'}`}>
              {statusMessage}
            </p>
          </div>
        </div>

        {isDownloading && state && (
          <div className="space-y-1.5">
            <div className="h-2 w-full overflow-hidden rounded-full bg-inset">
              <div
                className="h-full rounded-full bg-accent transition-[width] duration-200"
                style={{ width: `${Math.max(4, state.progressPercent)}%` }}
              />
            </div>
            <p className="text-right font-mono text-[11px] tabular-nums text-muted">
              {state.progressPercent}%
            </p>
          </div>
        )}

        {installBlockReason && (
          <div className="rounded-xl border border-danger/35 bg-danger/10 px-3.5 py-2.5 text-xs text-danger">
            {installBlockReason === 'game_running'
              ? t('settings.updates.blockedGameRunning')
              : t('settings.updates.blockedDownloadsActive')}
          </div>
        )}

        {hasUpdate && state?.releaseNotes && (
          <div className="space-y-1.5">
            <h3 className="text-xs font-medium text-ink">{t('settings.updates.notesTitle')}</h3>
            <pre className="retro-glass-subtle max-h-40 overflow-y-auto whitespace-pre-wrap rounded-xl border p-3 font-sans text-[11px] leading-5 text-muted">
              {state.releaseNotes}
            </pre>
          </div>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
          {status === 'available' && state ? (
            <>
              <button type="button" className={button} onClick={onClose}>
                {t('updater.modalDecline')}
              </button>
              {state.canInstall ? (
                <button type="button" className={primaryButton} onClick={onAccept}>
                  <Download size={14} aria-hidden="true" />
                  <span>{t('updater.modalAccept')}</span>
                </button>
              ) : (
                <button
                  type="button"
                  className={primaryButton}
                  onClick={() => {
                    onOpenRelease(state.releaseUrl);
                    onClose();
                  }}
                >
                  <ExternalLink size={14} aria-hidden="true" />
                  <span>{t('settings.updates.openReleaseButton')}</span>
                </button>
              )}
            </>
          ) : isDownloading ? (
            <button type="button" className={button} onClick={onClose}>
              {t('updater.modalHide')}
            </button>
          ) : isDownloaded && state?.canInstall ? (
            <>
              <button type="button" className={button} onClick={onClose}>
                {t('updater.modalDecline')}
              </button>
              <button type="button" className={primaryButton} onClick={onInstall}>
                <RefreshCw size={14} aria-hidden="true" />
                <span>{t('settings.updates.installButton')}</span>
              </button>
            </>
          ) : (
            <>
              <button type="button" className={button} onClick={onClose}>
                {t('updater.modalClose')}
              </button>
              {canCheck && state?.unsupportedReason !== 'dev_mode' && (
                <button type="button" className={primaryButton} disabled={isChecking} onClick={onCheck}>
                  <RefreshCw size={13} aria-hidden="true" className={isChecking ? 'animate-spin' : ''} />
                  <span>{isChecking ? t('settings.updates.checkingButton') : t('settings.updates.checkButton')}</span>
                </button>
              )}
            </>
          )}
        </div>
      </div>
    </Modal>
  );
}
