import { type CSSProperties } from 'react';
import { ArrowUpRight, Gamepad2 } from 'lucide-react';
import { Link } from 'react-router-dom';
import type { ConsoleEntry } from '../types/contracts';
import { useCatalogT } from '../i18n/catalog';
import { Artwork } from './ui';

export type ConsoleCardAccent = 'teal' | 'orange' | 'coral' | 'gold' | 'petrol';

export function ConsoleCard({
  console: entry,
  resolvedImage = null,
  shelf = false,
  accent: _accent,
  stagger,
}: {
  console: ConsoleEntry;
  resolvedImage?: string | null;
  shelf?: boolean;
  accent?: ConsoleCardAccent;
  stagger?: number;
}) {
  const t = useCatalogT();
  const image = entry.image?.trim();
  const route = `/explore?${new URLSearchParams({ console: entry.name })}`;

  return (
    <Link
      to={route}
      aria-label={entry.name}
      style={stagger !== undefined ? ({ '--stagger': stagger } as CSSProperties) : undefined}
      className={`${stagger !== undefined ? 'retro-rise ' : ''}${shelf ? '' : 'retro-cv-console '}retro-sheen retro-glass-interactive group relative isolate flex min-w-0 flex-col overflow-hidden rounded-2xl border text-ink transition-all duration-250 ease-out hover:border-muted/60 hover:shadow-xl active:scale-[0.98] hover:-translate-y-1.5 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-muted focus-visible:scale-[1.02] ${
        shelf
          ? 'h-[132px] min-w-[124px] flex-1 shrink-0 snap-start sm:h-[168px] sm:min-w-[154px]'
          : 'h-[138px] sm:h-[178px]'
      }`}
    >
      <span
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 z-10 h-[2px] bg-muted/40 transition-colors duration-200 group-hover:bg-muted/75 group-focus-visible:bg-muted/75"
      />
      <div className="relative flex min-h-0 flex-1 items-center justify-center p-2.5 sm:p-4">
        {image ? (
          <Artwork
            src={image}
            resolvedSrc={resolvedImage}
            title={entry.name}
            fit="contain"
            transparent
            thumbWidth={360}
            className="size-full"
            imgClassName="transition-[opacity,transform] duration-200 ease-out group-hover:scale-110"
          />
        ) : (
          <span role="img" aria-label={t('consoleCard.imageUnavailableAria', { name: entry.name })} className="relative">
            <Gamepad2 aria-hidden size={40} strokeWidth={1.1} className="text-muted/55 transition-transform duration-200 group-hover:scale-110 sm:size-12" />
          </span>
        )}
      </div>
      <div className="flex min-h-10 items-center justify-between gap-2 border-t border-white/10 bg-black/25 px-2.5 py-1.5 sm:min-h-11 sm:px-3.5 sm:py-2">
        <h2 className="line-clamp-2 min-w-0 font-display text-[11px] font-semibold leading-3.5 tracking-tight text-ink sm:text-xs sm:leading-4">{entry.name}</h2>
        <ArrowUpRight
          aria-hidden
          size={13}
          className="shrink-0 text-muted transition-all duration-150 group-hover:-translate-y-0.5 group-hover:translate-x-0.5 group-hover:text-ink"
        />
      </div>
    </Link>
  );
}
