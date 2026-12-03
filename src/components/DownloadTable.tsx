import { useEffect, useId, useMemo, useRef, useState, type CSSProperties } from 'react';
import { ArrowDownToLine, Check, Copy, FileArchive, LoaderCircle } from 'lucide-react';
import { useNavigate } from 'react-router-dom';
import { downloadsApi } from '../api/downloads';
import { desktopApi } from '../api/desktop';
import { libraryApi } from '../api/library';
import { useProviders } from '../hooks/useProviders';
import { useLibrary } from '../store/useLibrary';
import { setPendingInstallMetadata, useDownloads } from '../store/useDownloads';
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
  const [pending, setPending] = useState<number | null>(null);
  const [copiedIndex, setCopiedIndex] = useState<number | null>(null);
  const copyTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const listId = useId();
  const { getLabel, getThemeTokens } = useProviders();
  const notify = useLibrary((s) => s.setNotice);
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
      notify('Código da ROM copiado.');
      copyTimer.current = setTimeout(() => setCopiedIndex(null), 2000);
    } catch {
      notify(`Código da ROM: ${code}`);
    }
  }

  async function start(file: DownloadRow, i: number) {
    setPending(i);
    try {
      const targetSource: Source = file.provider ?? item.source;
      const targetUrl = file.gameUrl ?? item.url;
      const targetFileIndex = file.fileIndex ?? i;
      if (!targetUrl) throw new Error('A página deste jogo não está disponível.');
      const targetFilename = file.filename || 'download.zip';
      const targetTitle = item.title ?? game?.name ?? 'Jogo sem título';
      const targetSize = file.size ?? item.size ?? null;

      if (desktopApi.available) {
        const prep = await libraryApi.prepareInstall({
          source: targetSource,
          game_url: targetUrl,
          file_index: targetFileIndex,
          filename: targetFilename,
          console: item.console,
          code: file.code ?? null,
        });
        const result = await downloadsApi.start({
          source: targetSource,
          gameUrl: targetUrl,
          fileIndex: targetFileIndex,
          title: targetTitle,
          icon: item.icon,
          filename: prep.filename,
          size: targetSize,
          consoleName: prep.console,
          romCode: prep.code,
        });
        if (result.mode === 'desktop') {
          setPendingInstallMetadata(result.task.id, {
            code: prep.code,
            console: prep.console,
            source: targetSource,
            source_label: file.provider_label ?? getLabel(targetSource),
            game_url: targetUrl,
            file_index: targetFileIndex,
            title: targetTitle,
            icon: item.icon,
            filename: prep.filename,
            size_label: targetSize,
            downloads: item.downloads,
            game,
          });
          record(result.task);
          navigate('/downloads');
        }
      } else {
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
    }
    catch (error) { notify(error instanceof Error ? error.message : 'Não foi possível iniciar o download.'); }
    finally { setPending(null); }
  }

  return (
    <Modal title="Arquivos disponíveis" onClose={onClose} wide fixedHeight>
      <section id="game-files" className="flex h-full min-h-0 min-w-0 flex-col overflow-hidden rounded-2xl border border-line bg-surface shadow-sm">
      <div className="flex shrink-0 items-center justify-between gap-2.5 border-b border-line bg-inset/40 px-4 py-3 sm:px-5 sm:py-3.5">
        <div className="flex items-center gap-2.5 text-xs text-muted sm:text-sm">
          <span aria-hidden="true" className="flex size-8 shrink-0 items-center justify-center rounded-xl bg-accent text-on-accent shadow-sm">
            <FileArchive size={15} />
          </span>
          Selecione uma fonte para ver seus arquivos.
        </div>
        <div className="flex flex-wrap items-center gap-2">
              <span className="whitespace-nowrap rounded-full border border-line bg-surface px-2.5 py-0.5 font-mono text-[11px] font-medium tabular-nums text-muted sm:px-3 sm:py-1">
                {count} {count === 1 ? 'arquivo' : 'arquivos'}
              </span>
        </div>
      </div>

      {providerGroups.length > 0 && (
        <div
          role="tablist"
          aria-label="Provedores de download"
          data-console-tabs
          className="flex shrink-0 gap-1 overflow-x-auto border-b border-line bg-inset/25 px-3 py-2 sm:px-4"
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
                <span className="rounded-md bg-inset px-1.5 py-0.5 font-mono text-[10px] tabular-nums text-muted">
                  {group.files.length}
                </span>
              </button>
            );
          })}
        </div>
      )}

      <div role="tabpanel" id={`${listId}-panel-${activeGroup?.source}`} aria-labelledby={`${listId}-tab-${activeGroup?.source}`} className="flex min-h-0 flex-1 flex-col overflow-hidden">
      {activeLoading && !activeGroup?.files.length ? (
        <div role="status" aria-live="polite" aria-label="Buscando arquivos disponíveis" className="retro-skeleton-group min-h-0 flex-1 divide-y divide-line/70 overflow-y-auto [scrollbar-gutter:stable]">
          {[0, 1, 2].map((idx) => (
            <div
              key={idx}
              className="grid gap-2.5 px-4 py-3.5 min-[700px]:grid-cols-[minmax(0,1fr)_104px_184px] min-[700px]:items-center min-[700px]:gap-3 min-[700px]:px-5"
            >
              <div className="flex items-center gap-3">
                <div className="size-7 shrink-0 rounded-lg bg-hover" />
                <div className="min-w-0 flex-1 space-y-2">
                  <div className={`h-3 rounded-full bg-hover ${idx === 0 ? 'w-3/4' : idx === 1 ? 'w-2/3' : 'w-1/2'}`} />
                  <div className="h-2.5 w-20 rounded-full bg-hover min-[700px]:hidden" />
                </div>
              </div>
              <div className="hidden px-4 min-[700px]:block">
                <div className="h-3.5 w-16 rounded-full bg-hover" />
              </div>
              <div className="flex justify-end min-[700px]:px-4">
                <div className="h-8 w-24 rounded-[10px] bg-hover sm:h-9" />
              </div>
            </div>
          ))}
        </div>
      ) : !activeGroup?.files.length ? (
        <div className="flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto px-5 py-8 text-center">
          <span aria-hidden="true" className="mb-3 flex size-10 items-center justify-center rounded-xl border border-line bg-inset text-muted">
            <FileArchive size={18} />
          </span>
          <h3 className="font-display text-sm font-medium text-ink">{activeStatus?.state === 'error' ? 'Não foi possível carregar os arquivos' : 'Nenhum arquivo disponível'}</h3>
          <p className="mt-1.5 text-xs text-muted">{activeStatus?.state === 'error' ? activeStatus.errorMessage : 'Esta fonte não retornou links de download para este jogo.'}</p>
          {activeStatus?.onRetry && <button type="button" className={`${button} mt-3`} onClick={activeStatus.onRetry}>Tentar novamente</button>}
        </div>
      ) : (
        <div role="table" className="flex min-h-0 flex-1 flex-col" aria-label={`Arquivos disponíveis em ${activeGroup.label}`}>
          <div role="row" className="hidden shrink-0 grid-cols-[minmax(0,1fr)_104px_184px] border-b border-line/80 bg-inset/25 text-[11px] font-semibold text-muted min-[700px]:grid">
            <span role="columnheader" className="px-5 py-2.5">Arquivo</span>
            <span role="columnheader" className="px-4 py-2.5">Tamanho</span>
            <span role="columnheader" className="px-4 py-2.5 text-right">Download</span>
          </div>
          <div role="rowgroup" className="min-h-0 flex-1 divide-y divide-line/70 overflow-x-hidden overflow-y-auto overscroll-contain [scrollbar-gutter:stable]">
            {activeGroup.files.map(({ file, originalIndex }, visibleIndex) => {
              const isAvailable = isDownloadAvailable(file);
              const isHighlighted = highlightedFileIndex === originalIndex;
              const isRowResolving = !isAvailable && activeLoading;
              const rowSource: Source = file.provider ?? item.source;
              return (
                <div
                  role="row"
                  key={`${rowSource}:${file.fileIndex ?? originalIndex}:${file.filename ?? 'file'}:${originalIndex}`}
                  style={{ '--stagger': visibleIndex } as CSSProperties}
                  className={`retro-file-enter grid gap-2.5 px-4 py-3 transition-colors duration-150 min-[700px]:grid-cols-[minmax(0,1fr)_104px_184px] min-[700px]:items-center min-[700px]:gap-3 min-[700px]:px-5 min-[700px]:py-3.5 ${
                    isHighlighted ? 'bg-accent/10 ring-1 ring-inset ring-accent/40' : 'hover:bg-hover/60'
                  }`}
                >
                  <div role="cell" className="flex min-w-0 items-start gap-2.5 sm:gap-3">
                    <span aria-hidden="true" className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg border border-line bg-inset text-muted">
                      <FileArchive size={13} />
                    </span>
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span id={`${listId}-${originalIndex}`} className="break-all font-mono text-xs font-medium text-ink sm:text-[13px]">{file.filename || 'Nome indisponível'}</span>
                        {isHighlighted && (
                          <span className="rounded-md border border-accent/40 bg-accent/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-accent">
                            Selecionado
                          </span>
                        )}
                      </div>
                      <div className="mt-1.5 flex flex-wrap gap-1.5 font-mono text-[10px] text-muted min-[700px]:hidden">
                        <span className="rounded border border-line bg-inset px-1.5 py-0.5">Tamanho: {file.size || '—'}</span>
                      </div>
                    </div>
                  </div>
                  <span role="cell" className="hidden whitespace-nowrap px-4 font-mono text-xs tabular-nums text-muted min-[700px]:block">{file.size || '—'}</span>
                  <div role="cell" className="flex items-center justify-end gap-1.5 min-[700px]:px-4">
                    {file.code && (
                      <button
                        type="button"
                        onClick={() => void copyCode(file.code!, originalIndex)}
                        title={`Copiar código da ROM (${file.code})`}
                        aria-label={`Copiar código da ROM ${file.filename || originalIndex + 1}`}
                        className={`${iconButton} retro-field-in size-8 border border-line bg-inset sm:size-9`}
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
                        title="Resolvendo link de download…"
                      >
                        <LoaderCircle className="animate-spin text-accent" size={13} aria-hidden="true" />
                        Preparando…
                      </button>
                    ) : (
                      <button
                        aria-describedby={`${listId}-${originalIndex}`}
                        disabled={!live || !isAvailable || pending !== null}
                        onClick={() => void start(file, originalIndex)}
                        className={`${
                          isAvailable
                            ? 'retro-field-in inline-flex min-h-8 items-center justify-center gap-1.5 whitespace-nowrap rounded-[10px] bg-accent px-3 py-1.5 text-xs font-semibold text-on-accent shadow-sm transition-all duration-150 hover:brightness-110 active:scale-[0.97] active:brightness-95 disabled:cursor-not-allowed disabled:opacity-40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent sm:min-h-9 sm:gap-2 sm:px-3.5 sm:py-2'
                            : `${button} min-h-8 whitespace-nowrap rounded-[10px] sm:min-h-9`
                        }`}
                        title={!live ? 'Recarregue os detalhes para atualizar o link.' : !isAvailable ? 'Link indisponível' : 'Baixar pela aplicação'}
                      >
                        {pending === originalIndex ? <LoaderCircle className="animate-spin" size={13} /> : <ArrowDownToLine size={13} />}
                        {isAvailable ? 'Baixar' : 'Indisponível'}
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

      <p className="shrink-0 border-t border-line/70 bg-inset/25 px-4 py-2.5 text-[11px] leading-5 text-muted sm:px-5 sm:text-xs">
        O arquivo é salvo em <strong className="font-mono font-medium text-ink">ROMS/Console/RO1-...</strong> junto ao <strong className="font-mono font-medium text-ink">retrorb.json</strong> e aparece automaticamente em Biblioteca. {!live && 'Conecte-se à fonte para atualizar os links salvos.'}
      </p>
      </section>
    </Modal>
  );
}
