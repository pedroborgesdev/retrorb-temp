import { ChevronLeft, ChevronRight, LoaderCircle } from 'lucide-react';
import { buildPageTokens } from '../lib/pagination';
import { useCoreT } from '../i18n/core';

interface PaginationProps {
  label: string;
  page: number;
  totalLoadedPages: number;
  hasMore: boolean;
  isLoadingMore: boolean;
  totalItems: number;
  startIndex: number;
  endIndex: number;
  onPageChange: (nextPage: number) => void;
}

export function Pagination({
  label,
  page,
  totalLoadedPages,
  hasMore,
  isLoadingMore,
  totalItems,
  startIndex,
  endIndex,
  onPageChange,
}: PaginationProps) {
  const t = useCoreT();
  if (totalLoadedPages <= 1 && !hasMore && page <= 1) return null;

  const visibleTotal = Math.max(totalLoadedPages, page);
  const tokens = buildPageTokens(page, visibleTotal);
  const canGoPrev = page > 1;
  const canGoNext = page < totalLoadedPages || hasMore;

  return (
    <nav
      aria-label={label}
      className="retro-rise retro-glass flex flex-wrap items-center justify-between gap-2.5 rounded-2xl border px-3 py-2 sm:px-4 sm:py-2.5"
    >
      <div className="flex items-center gap-2 text-[11px] text-muted">
        {totalItems > 0 && endIndex > startIndex ? (
          <span className="tabular-nums">
            <strong className="font-mono font-semibold text-ink">{startIndex + 1}–{endIndex}</strong> {t('pagination.of')}{' '}
            <strong className="font-mono font-semibold text-ink">{totalItems}{hasMore ? '+' : ''}</strong>
          </span>
        ) : (
          <span>{t('pagination.pageLabel')} <span className="font-mono tabular-nums">{page}</span></span>
        )}
        <span
          aria-hidden={!isLoadingMore}
          className={`inline-flex items-center gap-1.5 text-accent transition-opacity duration-200 ${
            isLoadingMore ? 'opacity-100' : 'pointer-events-none opacity-0'
          }`}
        >
          <LoaderCircle size={12} className="animate-spin" aria-hidden="true" />
          <span className="hidden sm:inline">{t('pagination.preloading')}</span>
        </span>
      </div>

      <div className="flex flex-wrap items-center gap-1 sm:gap-1.5">
        <button
          type="button"
          aria-label={t('pagination.prevAria')}
          disabled={!canGoPrev}
          onClick={() => onPageChange(page - 1)}
          className="retro-glass-interactive inline-flex h-8 items-center gap-1 rounded-[10px] border px-2.5 text-xs font-medium text-ink transition-all duration-150 hover:border-muted/60 active:scale-95 disabled:cursor-not-allowed disabled:opacity-40 sm:h-9 sm:px-3"
        >
          <ChevronLeft size={14} aria-hidden="true" />
          <span className="hidden sm:inline">{t('pagination.prev')}</span>
        </button>

        <div className="flex items-center gap-1">
          {tokens.map((token, index) =>
            token === 'ellipsis' ? (
              <span key={`ellipsis-${index}`} className="retro-page-chip-in px-1 text-xs text-muted select-none">
                …
              </span>
            ) : (
              <button
                key={token}
                type="button"
                aria-label={t('pagination.pageAria', { page: token })}
                aria-current={token === page ? 'page' : undefined}
                onClick={() => onPageChange(token)}
                className={`retro-page-chip-in inline-flex h-8 min-w-8 items-center justify-center rounded-[10px] border px-2 font-mono text-xs font-medium tabular-nums transition-all duration-200 active:scale-95 sm:h-9 sm:min-w-9 ${
                  token === page
                    ? 'retro-glass border-accent/50 bg-accent/15 font-semibold text-accent shadow-xs'
                    : 'retro-glass-interactive text-muted hover:border-muted/60 hover:text-ink'
                }`}
              >
                {token}
              </button>
            ),
          )}
        </div>

        <button
          type="button"
          aria-label={t('pagination.nextAria')}
          disabled={!canGoNext}
          onClick={() => onPageChange(page + 1)}
          className="retro-glass-interactive inline-flex h-8 items-center gap-1 rounded-[10px] border px-2.5 text-xs font-medium text-ink transition-all duration-150 hover:border-muted/60 active:scale-95 disabled:cursor-not-allowed disabled:opacity-40 sm:h-9 sm:px-3"
        >
          <span className="hidden sm:inline">{t('pagination.next')}</span>
          <ChevronRight size={14} aria-hidden="true" />
        </button>
      </div>
    </nav>
  );
}
