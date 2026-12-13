import { useEffect, useState } from 'react';
import { thumbUrl } from '../lib/imageProxy';

export const LAUNCHBOX_LOGO_URL = 'https://gamesdb.launchbox-app.com/Resources/Images/logo.png';

export function LaunchBoxLogo({
  size = 16,
  showLabel = true,
  className = 'text-ink',
  decorative = false,
}: {
  size?: number;
  showLabel?: boolean;
  className?: string;
  decorative?: boolean;
}) {
  const src = thumbUrl(LAUNCHBOX_LOGO_URL, 160);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    setFailed(false);
  }, [src]);

  const showImg = Boolean(src && !failed);
  const showWordmark = showLabel || !showImg;
  const fontSize = Math.max(11, Math.round(size * 0.78));

  return (
    <span
      title="LaunchBox"
      aria-hidden={decorative ? true : undefined}
      className={`inline-flex shrink-0 select-none items-center gap-1.5 font-display font-semibold tracking-tight ${className}`.trim()}
    >
      {showImg && (
        <img
          src={src!}
          alt={showWordmark || decorative ? '' : 'LaunchBox'}
          aria-hidden={showWordmark || decorative ? true : undefined}
          draggable={false}
          onError={() => setFailed(true)}
          style={{ height: size, width: 'auto' }}
          className="inline-block shrink-0 object-contain"
        />
      )}
      {showWordmark && (
        <span style={{ fontSize, lineHeight: 1 }} className="whitespace-nowrap">
          LaunchBox
        </span>
      )}
    </span>
  );
}
