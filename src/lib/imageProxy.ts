import { apiUrl } from '../api/client';
import { safeUrl } from './format';

export function thumbUrl(src: string | null | undefined, width: number): string | null {
  const safe = safeUrl(src);
  if (!safe) return null;
  if (!Number.isFinite(width) || width <= 0) return safe;
  return apiUrl('/image', { url: safe, w: String(Math.round(width)) });
}
