import { AlertCircle, Check, LoaderCircle, RotateCw } from 'lucide-react';
import { useProviders } from '../hooks/useProviders';
import { useCatalogT } from '../i18n/catalog';
import type { Source } from '../types/contracts';

export type ProviderFetchState = 'loading' | 'success' | 'error';

export interface ProviderStatusEntry {
  provider: Source;
  label: string;
  state: ProviderFetchState;
  fileCount: number;
  errorMessage?: string;
  onRetry?: () => void;
}

const STATE_CLASSES: Record<ProviderFetchState, string> = {
  loading: 'border-accent/35 bg-accent/10 text-ink',
  success: 'border-success/35 bg-success/10 text-ink',
  error: 'border-danger/35 bg-danger/10 text-ink',
};

export function ProviderStatusBar({ entries }: { entries: readonly ProviderStatusEntry[] }) {
  const t = useCatalogT();
  const { getThemeTokens } = useProviders();

  if (entries.length === 0) return null;

  return (
    <section
      aria-label={t('providerStatus.title')}
      className="retro-glass flex flex-wrap items-center justify-between gap-2.5 rounded-2xl border px-3.5 py-2.5 shadow-sm sm:px-4"
    >
      <span className="font-mono text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
        {t('providerStatus.title')}
      </span>
      <div className="flex flex-wrap items-center gap-2">
        {entries.map((entry) => {
          const tone = getThemeTokens(entry.provider);
          const retryLabel = t('providerStatus.retryAria', { label: entry.label });
          return (
            <div
              key={entry.provider}
              title={entry.state === 'error' ? entry.errorMessage : undefined}
              className={`retro-glass-subtle inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium ${STATE_CLASSES[entry.state]}`}
            >
              <span aria-hidden="true" className={`size-1.5 shrink-0 rounded-full ${tone.dot}`} />
              <span className="font-semibold text-ink">{entry.label}</span>
              <span aria-hidden="true" className="text-muted/60">·</span>
              {entry.state === 'loading' && (
                <>
                  <LoaderCircle size={11} className="shrink-0 animate-spin text-accent" aria-hidden="true" />
                  <span className="text-muted">{t('providerStatus.loading')}</span>
                </>
              )}
              {entry.state === 'success' && (
                <>
                  <Check size={11} className="shrink-0 text-success" aria-hidden="true" />
                  <span className="text-success">
                    {t('providerStatus.success')} · {entry.fileCount}
                  </span>
                </>
              )}
              {entry.state === 'error' && (
                <>
                  <AlertCircle size={11} className="shrink-0 text-danger" aria-hidden="true" />
                  <span className="text-danger">{t('providerStatus.error')}</span>
                  {entry.onRetry && (
                    <button
                      type="button"
                      onClick={entry.onRetry}
                      aria-label={retryLabel}
                      title={retryLabel}
                      className="ml-0.5 inline-flex size-4 items-center justify-center rounded-full text-danger transition-colors hover:bg-danger/20 active:scale-95"
                    >
                      <RotateCw size={10} aria-hidden="true" />
                    </button>
                  )}
                </>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
}
