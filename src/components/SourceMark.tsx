import { useState } from 'react';
import { useProviders } from '../hooks/useProviders';
import type { Source } from '../types/contracts';

/** Provider names remain in adjacent text; images are decorative for screen readers. */
export function SourceMark({ source, large = false, sidebar = false }: {
  source: Source;
  large?: boolean;
  sidebar?: boolean;
}) {
  const { getLabel, getLogo } = useProviders();
  const [failedLogo, setFailedLogo] = useState<string>();
  const dimensions = sidebar ? 'h-6 w-6 px-0.5 md:w-20 md:px-1.5' : large ? 'h-12 w-32 px-1.5' : 'h-8 w-24 px-1.5';
  const logo = getLogo(source);
  const label = getLabel(source);
  return (
    <span className={`inline-flex shrink-0 items-center justify-center rounded-md bg-brand-surface py-1 ${dimensions}`}>
      {logo && logo !== failedLogo ? (
        <img src={logo} alt="" draggable={false} onError={() => setFailedLogo(logo)} className="max-h-full max-w-full object-contain" />
      ) : (
        <span aria-hidden="true" className="truncate font-display text-[11px] font-bold tracking-tight text-brand-ink">
          {sidebar ? label.slice(0, 2).toUpperCase() : label}
        </span>
      )}
    </span>
  );
}
