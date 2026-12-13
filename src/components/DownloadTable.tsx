import { useEffect, useId, useMemo, useRef, useState, type CSSProperties } from 'react';
import { ArrowDownToLine, Check, Copy, FileArchive, LoaderCircle } from 'lucide-react';
import { useNavigate } from 'react-router-dom';
import { libraryApi } from '../api/library';
import { useProviders } from '../hooks/useProviders';
import { useGameT } from '../i18n/game';
import { useLibrary } from '../store/useLibrary';
import { useDownloads } from '../store/useDownloads';
import { isDownloadAvailable } from '../lib/format';
import type { CatalogItem, Download, Game, Source } from '../types/contracts';
import { button, iconButton, Modal } from './ui';
import type { ProviderStatusEntry } from './ProviderStatusBar';

export interface DownloadRow extends Download {
  gameUrl?: string | null;
  fileIndex?: number;
}

export function DownloadTable({
  files,
  item,
  game,
  live,
  onClose,
  highlightedFileIndex = null,
  loadingFiles = false,
  providers = [],
}: {
  files: DownloadRow[] | null;
  item: CatalogItem;
  game?: Game;
  live: boolean;
  onClose: () => void;
  highlightedFileIndex?: number | null;
  loadingFiles?: boolean;
  providers?: readonly ProviderStatusEntry[];
}) {
  const t = useGameT();
  const [pending, setPending] = useState<number | null>(null);
  const [copiedIndex, setCopiedIndex] = useState<number | null>(null);
  const copyTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const listId = useId();
  const { getLabel, getThemeTokens, getProvider } = useProviders();
  const notify = useLibrary((s) => s.setNotice);
  const hasCaptchaKey = useLibrary((s) => Boolean(s.preferences.captchaApiKey.trim()));
  const record = useDownloads((s) => s.record);
  const navigate = useNavigate();
  const count = files?.length || 0;
  const providerGroups = useMemo(() => {
    const groups = new Map<Source, { source: Source; label: string; files: Array<{ file: DownloadRow; originalIndex: number }> }>();
    for (const provider of providers) {
      groups.set(provider.provider, { source: provider.provider, label: provider.label, files: [] });
    }
    if (!groups.size) groups.set(item.source, { source: item.source, label: getLabel(item.source), files: [] });
    files?.forEach((file, originalIndex) => {
      const source = file.provider ?? item.source;
      const existing = groups.get(source);
      if (existing) {
        existing.files.push({ file, originalIndex });
        if (file.provider_label) existing.label = file.provider_label;
      } else {
        groups.set(source, {
          source,
          label: file.provider_label || getLabel(source),
          files: [{ file, originalIndex }],
        });
      }
    });
    return Array.from(groups.values());
  }, [files, getLabel, item.source, providers]);
  const [activeProvider, setActiveProvider] = useState<Source | null>(() => providerGroups[0]?.source ?? null);
  const activeGroup = providerGroups.find((group) => group.source === activeProvider) ?? providerGroups[0] ?? null;
  const activeStatus = providers.find((provider) => provider.provider === activeGroup?.source);
  const activeLoading = activeStatus ? activeStatus.state === 'loading' : loadingFiles;

  useEffect(() => () => clearTimeout(copyTimer.current), []);

  useEffect(() => {
    if (!providerGroups.length) {
      setActiveProvider(null);
      return;
    }
    if (!providerGroups.some((group) => group.source === activeProvider)) {
      setActiveProvider(providerGroups[0].source);
    }
  }, [activeProvider, providerGroups]);

  useEffect(() => {
    if (highlightedFileIndex === null) return;
    const highlighted = files?.[highlightedFileIndex];
    if (highlighted) setActiveProvider(highlighted.provider ?? item.source);
  }, [files, highlightedFileIndex, item.source]);

  async function copyCode(code: string, index: number) {
    try {
      await navigator.clipboard.writeText(code);
      clearTimeout(copyTimer.current);
      setCopiedIndex(index);
      notify(t('downloadTable.codeCopied'));
      copyTimer.current = setTimeout(() => setCopiedIndex(null), 2000);
    } catch {
      notify(t('downloadTable.codeFallbackNotice', { code }));
    }
  }

  async function start(file: DownloadRow, i: number) {
    setPending(i);
    try {
      const targetSource: Source = file.provider ?? item.source;
      const targetUrl = file.gameUrl ?? item.url;
      const targetFileIndex = file.fileIndex ?? i;
      if (!targetUrl) throw new Error(t('downloadTable.gameUrlUnavailable'));
      const targetFilename = file.filename || 'download.zip';
      const targetTitle = item.title ?? game?.name ?? t('downloadTable.untitledGame');
      const targetSize = file.size ?? item.size ?? null;

      const task = await libraryApi.startDownload({
        code: file.code ?? undefined,
        console: item.console,
        source: targetSource,
        source_label: file.provider_label ?? getLabel(targetSource),
        game_url: targetUrl,
        file_index: targetFileIndex,
        title: targetTitle,
        icon: item.icon,
        filename: targetFilename,
        size_label: targetSize,
        downloads: item.downloads,
        game,
      });
      record(task);
      navigate('/downloads');
    }
    catch (error) { notify(error instanceof Error ? error.message : t('downloadTable.startError')); }
    finally { setPending(null); }
  }

  return (
    <Modal title={t('downloadTable.modalTitle')} onClose={onClose} wide fixedHeight>
      <section id="game-files" className="retro-glass-subtle flex h-full min-h-0 min-w-0 flex-col overflow-hidden rounded-2xl border shadow-sm">
      <div className="flex shrink-0 items-center justify-between gap-2.5 border-b border-white/10 bg-black/25 px-4 py-3 sm:px-5 sm:py-3.5">
        <div className="flex items-center gap-2.5 text-xs text-muted sm:text-sm">
          <span aria-hidden="true" className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-accent text-on-accent shadow-sm">
            <FileArchive size={15} />
          </span>
          {t('downloadTable.selectProviderHint')}
        </div>
        <div className="flex flex-wrap items-center gap-2">
              <span className="retro-glass-subtle whitespace-nowrap rounded-full border px-2.5 py-0.5 font-mono text-[11px] font-medium tabular-nums text-muted sm:px-3 sm:py-1">
                {t(count === 1 ? 'downloadTable.fileCountOne' : 'downloadTable.fileCountOther', { count })}
              </span>
        </div>
      </div>

      {providerGroups.length > 0 && (
        <div
          role="tablist"
          aria-label={t('downloadTable.providersAria')}
          data-console-tabs
          className="flex shrink-0 gap-1 overflow-x-auto border-b border-white/10 bg-black/20 px-3 py-2 sm:px-4"
        >
          {providerGroups.map((group) => {
            const selected = activeGroup?.source === group.source;
            const tone = getThemeTokens(group.source);
            return (
              <button
                key={group.source}
                type="button"
                role="tab"
                data-console-tab
                aria-selected={selected}
                aria-controls={`${listId}-panel-${group.source}`}
                id={`${listId}-tab-${group.source}`}
                onClick={() => setActiveProvider(group.source)}
                className={`inline-flex shrink-0 items-center gap-2 whitespace-nowrap rounded-[10px] border px-3 py-1.5 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
                  selected
                    ? 'border-accent/50 bg-accent/15 text-ink shadow-sm'
                    : 'border-transparent text-muted hover:border-line hover:bg-hover hover:text-ink'
                }`}
              >
                <span aria-hidden="true" className={`size-1.5 rounded-full ${tone.dot}`} />
                {group.label}
                <span className="retro-glass-subtle rounded-md border px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-muted">
                  {group.files.length}
                </span>
              </button>
            );
          })}
        </div>
      )}

      <div role="tabpanel" id={`${listId}-panel-${activeGroup?.source}`} aria-labelledby={`${listId}-tab-${activeGroup?.source}`} className="flex min-h-0 flex-1 flex-col overflow-hidden">
      {activeLoading && !activeGroup?.files.length ? (
        <div role="status" aria-live="polite" aria-label={t('downloadTable.loadingAria')} className="retro-skeleton-group min-h-0 flex-1 divide-y divide-line/70 overflow-y-auto [scrollbar-gutter:stable]">
          {[0, 1, 2].map((idx) => (
            <div
              key={idx}
              className="grid gap-2.5 px-4 py-3.5 min-[700px]:grid-cols-[minmax(0,1fr)_88px_104px_164px] min-[700px]:items-center min-[700px]:gap-3 min-[700px]:px-5"
            >
              <div className="flex items-center gap-3">
                <div className="size-7 shrink-0 rounded-lg bg-hover" />
                <div className="min-w-0 flex-1 space-y-2">
                  <div className={`h-3 rounded-full bg-hover ${idx === 0 ? 'w-3/4' : idx === 1 ? 'w-2/3' : 'w-1/2'}`} />
                  <div className="h-2.5 w-20 rounded-full bg-hover min-[700px]:hidden" />
                </div>
              </div>
              <div className="hidden justify-center min-[700px]:flex">
                <div className="h-5 w-12 rounded-md bg-hover" />
              </div>
              <div className="hidden justify-end min-[700px]:flex">
                <div className="h-3.5 w-16 rounded-full bg-hover" />
              </div>
              <div className="flex justify-end">
                <div className="h-8 w-24 rounded-[10px] bg-hover sm:h-9" />
              </div>
            </div>
          ))}
        </div>
      ) : !activeGroup?.files.length ? (
        <div className="flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto px-5 py-8 text-center">
          <span aria-hidden="true" className="retro-glass-subtle mb-3 flex size-10 items-center justify-center rounded-xl border text-muted">
            <FileArchive size={18} />
          </span>
          <h3 className="font-display text-sm font-medium text-ink">{activeStatus?.state === 'error' ? t('downloadTable.loadErrorTitle') : t('downloadTable.emptyTitle')}</h3>
          <p className="mt-1.5 text-xs text-muted">{activeStatus?.state === 'error' ? activeStatus.errorMessage : t('downloadTable.emptyDesc')}</p>
          {activeStatus?.onRetry && <button type="button" className={`${button} mt-3`} onClick={activeStatus.onRetry}>{t('downloadTable.retry')}</button>}
        </div>
      ) : (
        <div role="table" className="flex min-h-0 flex-1 flex-col" aria-label={t('downloadTable.tableAria', { provider: activeGroup.label })}>
          <div role="row" className="hidden shrink-0 grid-cols-[minmax(0,1fr)_88px_104px_164px] items-center gap-3 overflow-y-hidden border-b border-white/10 bg-black/25 px-5 py-2.5 text-[11px] font-semibold text-muted [scrollbar-gutter:stable] min-[700px]:grid">
            <span role="columnheader">{t('downloadTable.colFile')}</span>
            <span role="columnheader" className="text-center">{t('downloadTable.colFormat')}</span>
            <span role="columnheader" className="text-right">{t('downloadTable.colSize')}</span>
            <span role="columnheader" className="text-right">{t('downloadTable.colDownload')}</span>
          </div>
          <div role="rowgroup" className="min-h-0 flex-1 divide-y divide-line/70 overflow-x-hidden overflow-y-auto overscroll-contain [scrollbar-gutter:stable]">
            {activeGroup.files.map(({ file, originalIndex }, visibleIndex) => {
              const isAvailable = isDownloadAvailable(file);
              const isHighlighted = highlightedFileIndex === originalIndex;
              const isRowResolving = !isAvailable && activeLoading;
              const rowSource: Source = file.provider ?? item.source;
              const formatLabel = file.type?.trim().replace(/^\./, '').toUpperCase() || null;
              return (
                <div
                  role="row"
                  key={`${rowSource}:${file.fileIndex ?? originalIndex}:${file.filename ?? 'file'}:${originalIndex}`}
                  style={{ '--stagger': visibleIndex } as CSSProperties}
                  className={`retro-file-enter grid gap-2.5 px-4 py-3 transition-colors duration-150 min-[700px]:grid-cols-[minmax(0,1fr)_88px_104px_164px] min-[700px]:items-center min-[700px]:gap-3 min-[700px]:px-5 min-[700px]:py-3.5 ${
                    isHighlighted ? 'bg-accent/10 ring-1 ring-inset ring-accent/40' : 'hover:bg-hover/60'
                  }`}
                >
                  <div role="cell" className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                    <span aria-hidden="true" className="retro-glass-subtle mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg border text-muted">
                      <FileArchive size={13} />
                    </span>
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span id={`${listId}-${originalIndex}`} className="break-all font-mono text-xs font-medium text-ink sm:text-[13px]">{file.filename || t('downloadTable.filenameUnavailable')}</span>
                        {isHighlighted && (
                          <span className="rounded-md border border-accent/40 bg-accent/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-accent">
                            {t('downloadTable.selected')}
                          </span>
                        )}
                      </div>
                      {file.availability_reason === 'cloudflare_challenge' && !isAvailable && !isRowResolving && (
                        <p id={`${listId}-${originalIndex}-reason`} className="mt-1.5 text-xs leading-5 text-muted">
                          {t('downloadTable.cfChallengePrefix')}{' '}
                          {file.can_resolve_challenge
                            ? hasCaptchaKey || getProvider?.(file.provider ?? item.source)?.captcha?.solver === 'flaresolverr'
                              ? t('downloadTable.cfChallengeFailed')
                              : t('downloadTable.cfChallengeConfigure')
                            : t('downloadTable.cfChallengeTryOther')}
                        </p>
                      )}
                      <div className="mt-1.5 flex flex-wrap gap-1.5 font-mono text-[10px] text-muted min-[700px]:hidden">
                        {formatLabel && (
                          <span className="retro-glass-subtle rounded border px-1.5 py-0.5 font-semibold uppercase text-ink">
                            {formatLabel}
                          </span>
                        )}
                        <span className="retro-glass-subtle rounded border px-1.5 py-0.5">{t('downloadTable.mobileSize', { size: file.size || '—' })}</span>
                      </div>
                    </div>
                  </div>
                  <div role="cell" className="hidden min-w-0 justify-center min-[700px]:flex">
                    {formatLabel ? (
                      <span
                        title={formatLabel}
                        className="retro-glass-subtle inline-flex max-w-full truncate rounded-md border px-2 py-0.5 font-mono text-[10px] font-semibold uppercase tracking-wide text-ink"
                      >
                        {formatLabel}
                      </span>
                    ) : (
                      <span className="font-mono text-xs text-muted">—</span>
                    )}
                  </div>
                  <span role="cell" title={file.size || undefined} className="hidden min-w-0 truncate text-right font-mono text-xs tabular-nums text-muted min-[700px]:block">{file.size || '—'}</span>
                  <div role="cell" className="flex items-center justify-end gap-1.5">
                    {file.code && (
                      <button
                        type="button"
                        onClick={() => void copyCode(file.code!, originalIndex)}
                        title={t('downloadTable.copyCodeTitle', { code: file.code })}
                        aria-label={t('downloadTable.copyCodeAria', { name: file.filename || originalIndex + 1 })}
                        className={`${iconButton} retro-field-in retro-glass-subtle size-8 border sm:size-9`}
                      >
                        {copiedIndex === originalIndex ? <Check size={14} className="text-accent" aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
                      </button>
                    )}
                    {isRowResolving ? (
                      <button
                        type="button"
                        aria-describedby={`${listId}-${originalIndex}`}
                        disabled
                        className={`${button} min-h-8 whitespace-nowrap rounded-[10px] sm:min-h-9`}
                        title={t('downloadTable.resolvingTitle')}
                      >
                        <LoaderCircle className="animate-spin text-accent" size={13} aria-hidden="true" />
                        {t('downloadTable.preparing')}
                      </button>
                    ) : (
                      <button
                        aria-describedby={`${listId}-${originalIndex}${file.availability_reason === 'cloudflare_challenge' && !isAvailable ? ` ${listId}-${originalIndex}-reason` : ''}`}
                        disabled={!live || !isAvailable || pending !== null}
                        onClick={() => void start(file, originalIndex)}
                        className={`${
                          isAvailable
                            ? 'retro-field-in inline-flex min-h-8 items-center justify-center gap-1.5 whitespace-nowrap rounded-[10px] bg-accent px-3 py-1.5 text-xs font-semibold text-on-accent shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] active:brightness-95 disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-9 sm:gap-2 sm:px-3.5 sm:py-2'
                            : `${button} min-h-8 whitespace-nowrap rounded-[10px] sm:min-h-9`
                        }`}
                        title={!live ? t('downloadTable.reloadLinkTitle') : !isAvailable ? t('downloadTable.linkUnavailableTitle') : t('downloadTable.downloadActionTitle')}
                      >
                        {pending === originalIndex ? <LoaderCircle className="animate-spin" size={13} /> : <ArrowDownToLine size={13} />}
                        {isAvailable ? t('downloadTable.download') : t('downloadTable.unavailable')}
                      </button>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
      </div>

      <p className="shrink-0 border-t border-white/10 bg-black/25 px-4 py-2.5 text-[11px] leading-5 text-muted sm:px-5 sm:text-xs">
        {t('downloadTable.footerBeforePath')}
        <strong className="font-mono font-medium text-ink">ROMS/Console/RO1-...</strong>
        {t('downloadTable.footerBetween')}
        <strong className="font-mono font-medium text-ink">retrorb.json</strong>
        {t('downloadTable.footerAfterManifest')}
        {!live && ` ${t('downloadTable.footerOfflineNote')}`}
      </p>
      </section>
    </Modal>
  );
}
