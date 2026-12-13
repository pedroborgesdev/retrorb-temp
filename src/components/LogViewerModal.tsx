import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  Download,
  FolderOpen,
  RefreshCw,
  ScrollText,
  Trash2,
  X,
} from 'lucide-react';
import { desktopApi } from '../api/desktop';
import { logsApi, type LogEntry, type LogQueryParams } from '../api/logs';
import { useCoreT } from '../i18n/core';
import { formatBytes } from '../lib/format';
import { flushLogs, markLogsViewed } from '../lib/logger';
import { button, EmptyState, ErrorState, input, LoadingState, Modal } from './ui';

type LevelFilter = NonNullable<LogQueryParams['level']>;
type SourceFilter = NonNullable<LogQueryParams['source']>;

const SUMMARY_ATTR_KEYS = [
  'req_id',
  'status',
  'duration_ms',
  'duration_s',
  'provider',
  'code',
  'console',
  'core',
  'pid',
  'route',
  'tag',
  'error',
];

function formatTime(iso: string): string {
  const parsed = new Date(iso);
  if (Number.isNaN(parsed.getTime())) return iso;
  const hh = String(parsed.getHours()).padStart(2, '0');
  const mm = String(parsed.getMinutes()).padStart(2, '0');
  const ss = String(parsed.getSeconds()).padStart(2, '0');
  const ms = String(parsed.getMilliseconds()).padStart(3, '0');
  return `${hh}:${mm}:${ss}.${ms}`;
}

function sourceBadgeLabel(source: string, t: ReturnType<typeof useCoreT>): string {
  switch (source) {
    case 'http':
      return t('logs.sourceHttp');
    case 'emulation':
      return t('logs.sourceEmulation');
    case 'ui':
      return t('logs.sourceUi');
    case 'api':
    default:
      return t('logs.sourceApi');
  }
}

function summarizeAttrs(attrs?: Record<string, unknown>): Array<[string, string]> {
  if (!attrs) return [];
  const chips: Array<[string, string]> = [];
  for (const key of SUMMARY_ATTR_KEYS) {
    if (!(key in attrs)) continue;
    const raw = attrs[key];
    if (raw === undefined || raw === null || raw === '') continue;
    const text = typeof raw === 'string' ? raw : String(raw);
    chips.push([key, text.length > 48 ? `${text.slice(0, 47)}…` : text]);
    if (chips.length >= 5) break;
  }
  return chips;
}

export function LogViewerModal({ onClose }: { onClose: () => void }) {
  const t = useCoreT();
  const [level, setLevel] = useState<LevelFilter>('ALL');
  const [source, setSource] = useState<SourceFilter>('all');
  const [search, setSearch] = useState('');
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [loading, setLoading] = useState(true);
  const [clearing, setClearing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [expandedIds, setExpandedIds] = useState<Record<number, boolean>>({});
  const [entries, setEntries] = useState<LogEntry[]>([]);
  const [total, setTotal] = useState(0);
  const [counts, setCounts] = useState({ info: 0, error: 0 });
  const [logFile, setLogFile] = useState('');
  const [logsDir, setLogsDir] = useState('');
  const [fileSize, setFileSize] = useState(0);

  const loadLogs = useCallback(
    async (opts: { flushFirst?: boolean; silent?: boolean } = {}) => {
      if (!opts.silent) {
        setLoading(true);
      }
      setError(null);
      try {
        if (opts.flushFirst) {
          await flushLogs();
        }
        const res = await logsApi.list({ level, source, q: search, limit: 500 });
        setEntries(res.entries);
        setTotal(res.total);
        setCounts(res.counts);
        setLogFile(res.log_file);
        setLogsDir(res.logs_dir);
        setFileSize(res.file_size_bytes);
        markLogsViewed();
      } catch (err) {
        setError(err instanceof Error ? err.message : t('logs.loadError'));
      } finally {
        setLoading(false);
      }
    },
    [level, source, search, t],
  );

  useEffect(() => {
    void loadLogs({ flushFirst: true });
  }, [loadLogs]);

  useEffect(() => {
    if (!autoRefresh) return;
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      void loadLogs({ flushFirst: true, silent: true });
    }, 2000);
    return () => window.clearInterval(timer);
  }, [autoRefresh, loadLogs]);

  const toggleExpand = (id: number) => {
    setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const formattedPlainText = useMemo(
    () =>
      entries
        .map((entry) => {
          const cat = entry.category ? ` [${entry.category}]` : '';
          const attrs = entry.attrs ? ` ${JSON.stringify(entry.attrs)}` : '';
          return `${entry.ts} ${entry.level} [${entry.source}]${cat} ${entry.msg}${attrs}`;
        })
        .join('\n'),
    [entries],
  );

  const handleCopy = async () => {
    if (!formattedPlainText) return;
    try {
      await navigator.clipboard.writeText(formattedPlainText);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard may be blocked outside secure context.
    }
  };

  const handleExport = () => {
    if (!formattedPlainText) return;
    const blob = new Blob([formattedPlainText + '\n'], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `retrorb-logs-${new Date().toISOString().replace(/[:.]/g, '-')}.log`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };

  const handleClear = async () => {
    setClearing(true);
    try {
      await logsApi.clear();
      setExpandedIds({});
      await loadLogs({ flushFirst: false, silent: true });
    } catch (err) {
      setError(err instanceof Error ? err.message : t('logs.clearError'));
    } finally {
      setClearing(false);
    }
  };

  const handleOpenFolder = () => {
    const target = logsDir || logFile;
    if (!target || !desktopApi.canOpenLocalPath) return;
    void desktopApi.openLocalPath(target);
  };

  const filterPillClass = (active: boolean) =>
    `inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition-colors ${
      active
        ? 'retro-glass border-accent/40 bg-accent/15 text-accent'
        : 'retro-glass-interactive text-muted hover:text-ink'
    }`;

  return (
    <Modal title={t('logs.title')} wide fixedHeight onClose={onClose}>
      <div data-log-ignore="true" className="flex h-full min-h-0 flex-col gap-3">
        {/* Top metadata + actions bar */}
        <div className="retro-glass-subtle flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3 py-2 text-xs">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="retro-glass-subtle inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 font-mono text-[11px] text-ink">
              INFO: <strong className="tabular-nums">{counts.info}</strong>
            </span>
            <span
              className={`inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 font-mono text-[11px] ${
                counts.error > 0
                  ? 'border-danger/35 bg-danger/15 text-danger'
                  : 'retro-glass-subtle text-muted'
              }`}
            >
              ERROR: <strong className="tabular-nums">{counts.error}</strong>
            </span>
            {logFile && (
              <span
                title={logFile}
                className="hidden max-w-[300px] truncate font-mono text-[11px] text-muted lg:inline"
              >
                {t('logs.fileLabel')}: {logFile} ({formatBytes(fileSize)})
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              onClick={() => setAutoRefresh((v) => !v)}
              className={filterPillClass(autoRefresh)}
              title={t('logs.autoRefresh')}
            >
              <span
                aria-hidden="true"
                className={`size-1.5 rounded-full ${autoRefresh ? 'bg-accent animate-pulse' : 'bg-muted/50'}`}
              />
              {t('logs.autoRefresh')}
            </button>
            <button
              type="button"
              onClick={() => void loadLogs({ flushFirst: true })}
              className={`${button} min-h-8 px-2.5 py-1 text-xs`}
              title={t('logs.refresh')}
            >
              <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
              <span className="hidden sm:inline">{t('logs.refresh')}</span>
            </button>
            <button
              type="button"
              onClick={() => void handleCopy()}
              disabled={entries.length === 0}
              className={`${button} min-h-8 px-2.5 py-1 text-xs`}
              title={t('logs.copy')}
            >
              {copied ? <Check size={13} className="text-accent" /> : <Copy size={13} />}
              <span className="hidden sm:inline">{copied ? t('logs.copied') : t('logs.copy')}</span>
            </button>
            <button
              type="button"
              onClick={handleExport}
              disabled={entries.length === 0}
              className={`${button} min-h-8 px-2.5 py-1 text-xs`}
              title={t('logs.export')}
            >
              <Download size={13} />
              <span className="hidden sm:inline">{t('logs.export')}</span>
            </button>
            {desktopApi.canOpenLocalPath && (logsDir || logFile) && (
              <button
                type="button"
                onClick={handleOpenFolder}
                className={`${button} min-h-8 px-2.5 py-1 text-xs`}
                title={t('logs.openFolder')}
              >
                <FolderOpen size={13} />
                <span className="hidden sm:inline">{t('logs.openFolder')}</span>
              </button>
            )}
            <button
              type="button"
              onClick={() => void handleClear()}
              disabled={clearing}
              className={`${button} min-h-8 border-danger/30 px-2.5 py-1 text-xs text-danger hover:bg-danger/10`}
              title={t('logs.clear')}
            >
              <Trash2 size={13} />
              <span className="hidden sm:inline">{t('logs.clear')}</span>
            </button>
          </div>
        </div>

        {/* Filter bar */}
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex items-center gap-1">
            {(['ALL', 'INFO', 'ERROR'] as const).map((lvl) => (
              <button
                key={lvl}
                type="button"
                onClick={() => setLevel(lvl)}
                className={filterPillClass(level === lvl)}
              >
                {lvl === 'ALL' ? t('logs.filterAll') : lvl}
              </button>
            ))}
          </div>

          <div className="h-4 w-px bg-line" aria-hidden="true" />

          <div className="flex flex-wrap items-center gap-1">
            {(['all', 'http', 'api', 'emulation', 'ui'] as const).map((src) => (
              <button
                key={src}
                type="button"
                onClick={() => setSource(src)}
                className={filterPillClass(source === src)}
              >
                {src === 'all' ? t('logs.sourceAll') : sourceBadgeLabel(src, t)}
              </button>
            ))}
          </div>

          <div className="relative min-w-[180px] flex-1">
            <input
              type="text"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder={t('logs.searchPlaceholder')}
              aria-label={t('logs.searchPlaceholder')}
              className={`${input} min-h-8 h-8 pr-8 text-xs`}
            />
            {search && (
              <button
                type="button"
                aria-label={t('header.clearSearch')}
                onClick={() => setSearch('')}
                className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-0.5 text-muted hover:text-ink"
              >
                <X size={13} />
              </button>
            )}
          </div>
        </div>

        {/* Entries list */}
        <div className="retro-glass-subtle min-h-0 flex-1 overflow-y-auto rounded-xl border">
          {loading && entries.length === 0 ? (
            <LoadingState compact />
          ) : error ? (
            <div className="p-3">
              <ErrorState message={error} retry={() => void loadLogs({ flushFirst: true })} loading={loading} />
            </div>
          ) : entries.length === 0 ? (
            <div className="p-4">
              <EmptyState icon={ScrollText} title={t('logs.emptyTitle')} description={t('logs.emptyDescription')} />
            </div>
          ) : (
            <div className="divide-y divide-line/60 font-mono text-[11px]">
              {entries.map((entry) => {
                const isError = entry.level === 'ERROR';
                const hasAttrs = Boolean(entry.attrs && Object.keys(entry.attrs).length > 0);
                const isExpanded = Boolean(expandedIds[entry.id]);
                const summaryChips = summarizeAttrs(entry.attrs);
                return (
                  <div
                    key={entry.id}
                    className={`px-3 py-2 transition-colors ${isError ? 'bg-danger/[0.04]' : 'hover:bg-hover/40'}`}
                  >
                    <div className="flex items-start gap-2">
                      {hasAttrs ? (
                        <button
                          type="button"
                          onClick={() => toggleExpand(entry.id)}
                          aria-label={t('logs.details')}
                          className="mt-0.5 shrink-0 rounded p-0.5 text-muted hover:bg-hover hover:text-ink"
                        >
                          {isExpanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                        </button>
                      ) : (
                        <span className="w-4 shrink-0" />
                      )}

                      <span title={entry.ts} className="shrink-0 tabular-nums text-muted">
                        {formatTime(entry.ts)}
                      </span>

                      <span
                        className={`shrink-0 rounded border px-1.5 py-0.25 text-[10px] font-semibold ${
                          isError
                            ? 'border-danger/35 bg-danger/15 text-danger'
                            : 'retro-glass-subtle text-muted'
                        }`}
                      >
                        {entry.level}
                      </span>

                      <span className="retro-glass-subtle shrink-0 rounded border px-1.5 py-0.25 text-[10px] uppercase text-ink/80">
                        {sourceBadgeLabel(entry.source, t)}
                      </span>

                      {entry.category && (
                        <span className="shrink-0 rounded bg-hover px-1.5 py-0.25 text-[10px] text-muted">
                          {entry.category}
                        </span>
                      )}

                      <span className="min-w-0 flex-1 break-words font-sans text-xs text-ink">
                        {entry.msg}
                      </span>
                    </div>

                    {summaryChips.length > 0 && !isExpanded && (
                      <div className="mt-1 flex flex-wrap gap-1.5 pl-6">
                        {summaryChips.map(([k, v]) => (
                          <span
                            key={k}
                            className="retro-glass-subtle inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] text-muted"
                          >
                            <span className="text-ink/70">{k}=</span>
                            <span className={k === 'error' ? 'text-danger' : 'text-ink'}>{v}</span>
                          </span>
                        ))}
                      </div>
                    )}

                    {isExpanded && entry.attrs && (
                      <pre className="retro-glass-subtle mt-1.5 ml-6 overflow-x-auto rounded-lg border p-2 text-[11px] leading-relaxed text-ink">
                        {JSON.stringify(entry.attrs, null, 2)}
                      </pre>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </div>

        <div className="flex items-center justify-between text-[11px] text-muted">
          <span>{t('logs.entriesCount', { shown: entries.length, total })}</span>
          {logFile && <span className="truncate font-mono lg:hidden">{logFile}</span>}
        </div>
      </div>
    </Modal>
  );
}
