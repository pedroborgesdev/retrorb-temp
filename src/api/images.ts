import { postNdjsonStream } from './client';
import { safeUrl } from '../lib/format';

export interface ImageBundleRequest {
  url: string;
  width: number;
}

export interface ImageBundleEntry {
  src: string | null;
  pending: boolean;
  failed: boolean;
}

interface ImageBatchResponseItem {
  id?: string;
  content_type?: string;
  data?: string;
  error?: string;
}

export const MAX_IMAGE_BUNDLE_ITEMS = 24;
const MAX_CACHE_ENTRIES = 160;
const ALLOWED_MIME_RE = /^image\/(png|jpeg|jpg|webp|gif|avif)$/i;

const bundleCache = new Map<string, string>();

/** Matches Go NormalizeThumbWidth cache bucket sizing. */
export function normalizeThumbBucket(width: number): number {
  if (!Number.isFinite(width) || width <= 0) return 0;
  if (width <= 80) return 64;
  if (width <= 200) return 160;
  if (width <= 420) return 360;
  if (width <= 800) return 720;
  return 1280;
}

export function imageBundleKey(url: string, width: number): string {
  return `${url}|w=${normalizeThumbBucket(width)}`;
}

function setCachedDataUrl(key: string, dataUrl: string): void {
  if (bundleCache.has(key)) {
    bundleCache.delete(key);
  } else if (bundleCache.size >= MAX_CACHE_ENTRIES) {
    const oldest = bundleCache.keys().next().value;
    if (oldest !== undefined) bundleCache.delete(oldest);
  }
  bundleCache.set(key, dataUrl);
}

export function peekBundledImage(url: string | null | undefined, width: number): string | null {
  const safe = safeUrl(url);
  if (!safe) return null;
  const key = imageBundleKey(safe, width);
  const hit = bundleCache.get(key);
  if (!hit) return null;
  // Refresh LRU order.
  bundleCache.delete(key);
  bundleCache.set(key, hit);
  return hit;
}

export async function streamImageBundle(
  requests: ImageBundleRequest[],
  onResolved: (key: string, dataUrl: string | null) => void,
  signal?: AbortSignal,
): Promise<void> {
  const items: Array<{ id: string; url: string; w: number }> = [];
  const seen = new Set<string>();

  for (const req of requests) {
    const safe = safeUrl(req.url);
    if (!safe) continue;
    const bucket = normalizeThumbBucket(req.width);
    const key = imageBundleKey(safe, bucket);
    if (seen.has(key)) continue;
    seen.add(key);

    const cached = peekBundledImage(safe, bucket);
    if (cached) {
      onResolved(key, cached);
      continue;
    }

    items.push({ id: key, url: safe, w: bucket });
    if (items.length >= MAX_IMAGE_BUNDLE_ITEMS) break;
  }

  if (items.length === 0) return;

  const remaining = new Set(items.map((item) => item.id));

  await postNdjsonStream<ImageBatchResponseItem>(
    '/images/batch',
    { items },
    (entry) => {
      const id = typeof entry.id === 'string' ? entry.id : '';
      if (!id || !remaining.has(id)) return;
      remaining.delete(id);

      const ct = typeof entry.content_type === 'string' ? entry.content_type.trim() : '';
      const b64 = typeof entry.data === 'string' ? entry.data.trim() : '';
      if (!entry.error && b64 && ALLOWED_MIME_RE.test(ct)) {
        const dataUrl = `data:${ct.toLowerCase()};base64,${b64}`;
        setCachedDataUrl(id, dataUrl);
        onResolved(id, dataUrl);
        return;
      }
      onResolved(id, null);
    },
    signal,
  );

  for (const leftoverKey of remaining) {
    onResolved(leftoverKey, null);
  }
}

export function clearImageBundleCacheForTests(): void {
  bundleCache.clear();
}
