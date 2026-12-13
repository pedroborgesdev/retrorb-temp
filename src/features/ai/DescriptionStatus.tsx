import { LoaderCircle, Sparkles } from 'lucide-react';
import { Link } from 'react-router-dom';
import { useGameT } from '../../i18n/game';
import { useAIT, reasonKey } from './i18n';

export function DescriptionStatus({ processing, reason }: { processing?: boolean; reason?: string }) {
  const t = useAIT();
  if (!processing && !reason) return null;
  return <div role="status" className="mb-3 flex flex-wrap items-center gap-2 text-xs leading-5 text-muted">
    {processing && <LoaderCircle size={13} className="animate-spin text-accent" aria-hidden="true" />}
    <span>{t(processing ? 'processing' : reasonKey(reason))}</span>
    {!processing && <Link to="/settings?tab=ai" className="font-medium text-accent hover:underline">{t('configure')}</Link>}
  </div>;
}

export function AiDescriptionSkeleton({ model }: { model: string }) {
  const t = useGameT();
  const label = t('desc.generatingAi', { model });
  return (
    <div className="space-y-4 py-1" role="status" aria-live="polite" aria-label={label}>
      <div className="flex items-center gap-2 text-xs font-medium text-muted">
        <Sparkles size={13} className="text-accent" aria-hidden="true" />
        <span>{label}</span>
      </div>
      <div className="retro-skeleton-group space-y-4">
        <div className="space-y-2.5">
          <div className="h-3.5 w-32 rounded-full bg-hover" />
          <div className="h-2.5 w-full rounded-full bg-hover" />
          <div className="h-2.5 w-11/12 rounded-full bg-hover" />
          <div className="h-2.5 w-3/4 rounded-full bg-hover" />
        </div>
        <div className="space-y-2.5">
          <div className="h-3.5 w-28 rounded-full bg-hover" />
          <div className="h-2.5 w-5/6 rounded-full bg-hover" />
          <div className="h-2.5 w-2/3 rounded-full bg-hover" />
        </div>
      </div>
    </div>
  );
}
