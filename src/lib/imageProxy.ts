import { apiUrl } from '../api/client';
import { safeUrl } from './format';

/**
 * Resolves a safe remote image URL into a resized local-proxy thumbnail endpoint
 * (`GET /api/image?url=...&w=...`) when width > 0.
 */
export function thumbUrl(src: string | null | undefined, width: number): string | null {
  const safe = safeUrl(src);
  if (!safe) return null;
  if (!Number.isFinite(width) || width <= 0) return safe;
  return apiUrl('/image', { url: safe, w: String(Math.round(width)) });
}
