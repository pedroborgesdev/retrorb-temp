import type { CSSProperties } from 'react';
import retroarchIconUrl from '../assets/icons/retroarch.png';

export interface RetroArchIconProps {
  size?: number;
  className?: string;
  'aria-hidden'?: boolean | 'true' | 'false';
}

export function RetroArchIcon({
  size = 18,
  className = '',
  'aria-hidden': ariaHidden = true,
}: RetroArchIconProps) {
  const style: CSSProperties = {
    width: size,
    height: size,
    backgroundColor: 'currentColor',
    WebkitMaskImage: `url(${retroarchIconUrl})`,
    maskImage: `url(${retroarchIconUrl})`,
    WebkitMaskRepeat: 'no-repeat',
    maskRepeat: 'no-repeat',
    WebkitMaskPosition: 'center',
    maskPosition: 'center',
    WebkitMaskSize: 'contain',
    maskSize: 'contain',
  };

  return (
    <span
      aria-hidden={ariaHidden}
      className={`inline-block shrink-0 ${className}`.trim()}
      style={style}
    />
  );
}
