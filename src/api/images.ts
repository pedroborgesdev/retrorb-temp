import { z } from 'zod';
import { postNdjsonStream, request } from './client';
import { safeUrl } from '../lib/format';
import type { InstalledGameManifest } from '../types/contracts';

export interface ImageBundleRequest {
  url: string;
  width: number;
}

export interface ImageBundleEntry {
  src: string | null;
  pending: boolean;
  failed: boolean;
}

export const launchboxMediaSchema = z.object({
  found: z.boolean(),
  launchbox_id: z.number().int().positive().nullable().optional(),
  icon: z.string().nullable().optional(),
  box_3d: z.string().nullable().optional(),
  clear_logo: z.string().nullable().optional(),
  banner: z.string().nullable().optional(),
  background: z.string().nullable().optional(),
  screenshots: z.array(z.string()).nullable().optional(),
});
export type LaunchBoxMedia = z.infer<typeof launchboxMediaSchema>;

interface ImageBatchResponseItem {
  id?: string;
  content_type?: string;
  data?: string;
  error?: string;
}

export const MAX_IMAGE_BUNDLE_ITEMS = 24;
export const HOVER_PREFETCH_DELAY_MS = 120;
export const HOVER_PREFETCH_MAX_SCREENSHOTS = 4;

const MAX_CACHE_ENTRIES = 240;
const MAX_MEDIA_CACHE_ENTRIES = 120;
const ALLOWED_MIME_RE = /^image\/(png|jpeg|jpg|webp|gif|avif)$/i;

const bundleCache = new Map<string, string>();
const inFlightKeys = new Map<string, Promise<string | null>>();
const launchboxMediaCache = new Map<string, LaunchBoxMedia>();
const launchboxMediaInFlight = new Map<string, Promise<LaunchBoxMedia | null>>();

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

function setLruEntry<K, V>(cache: Map<K, V>, maxEntries: number, key: K, value: V): void {
  if (cache.has(key)) {
    cache.delete(key);
  } else if (cache.size >= maxEntries) {
    const oldest = cache.keys().next().value;
    if (oldest !== undefined) cache.delete(oldest);
  }
  cache.set(key, value);
}

function setCachedDataUrl(key: string, dataUrl: string): void {
  setLruEntry(bundleCache, MAX_CACHE_ENTRIES, key, dataUrl);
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
  const resolvers = new Map<string, (value: string | null) => void>();
  const keyPromises = new Map<string, Promise<string | null>>();
  const attached: Array<Promise<void>> = [];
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
      if (!signal?.aborted) onResolved(key, cached);
      continue;
    }

    const existing = inFlightKeys.get(key);
    if (existing) {
      attached.push(
        existing.then((dataUrl) => {
          if (!signal?.aborted) onResolved(key, dataUrl);
        }),
      );
      continue;
    }

    let resolveKey!: (value: string | null) => void;
    const keyPromise = new Promise<string | null>((res) => {
      resolveKey = res;
    });
    inFlightKeys.set(key, keyPromise);
    keyPromises.set(key, keyPromise);
    resolvers.set(key, resolveKey);

    items.push({ id: key, url: safe, w: bucket });
    if (items.length >= MAX_IMAGE_BUNDLE_ITEMS) break;
  }

  const streamPromise = (async () => {
    if (items.length === 0) return;

    const remaining = new Set(items.map((item) => item.id));
    try {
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
            resolvers.get(id)?.(dataUrl);
            resolvers.delete(id);
            if (!signal?.aborted) onResolved(id, dataUrl);
            return;
          }
          resolvers.get(id)?.(null);
          resolvers.delete(id);
          if (!signal?.aborted) onResolved(id, null);
        },
        signal,
      );

      for (const leftoverKey of remaining) {
        resolvers.get(leftoverKey)?.(null);
        resolvers.delete(leftoverKey);
        if (!signal?.aborted) onResolved(leftoverKey, null);
      }
    } finally {
      for (const [id, resolveKey] of resolvers) {
        resolveKey(null);
        resolvers.delete(id);
      }
      for (const [id, promise] of keyPromises) {
        if (inFlightKeys.get(id) === promise) {
          inFlightKeys.delete(id);
        }
      }
    }
  })();

  await Promise.all([streamPromise, ...attached]);
}

export function buildLaunchBoxImageRequests(
  media: {
    icon?: string | null;
    box_3d?: string | null;
    clear_logo?: string | null;
    banner?: string | null;
    background?: string | null;
    screenshots?: readonly (string | null | undefined)[] | null;
  },
  options?: { maxScreenshots?: number },
): ImageBundleRequest[] {
  const icon = safeUrl(media.icon);
  const box3d = safeUrl(media.box_3d);
  const heroCover = box3d ?? icon;
  const clearLogo = safeUrl(media.clear_logo);
  const banner = safeUrl(media.banner);
  const background = safeUrl(media.background);

  const list: ImageBundleRequest[] = [];
  if (heroCover) list.push({ url: heroCover, width: 720 });
  if (clearLogo) list.push({ url: clearLogo, width: 720 });
  if (banner) list.push({ url: banner, width: 720 });
  if (background) list.push({ url: background, width: 1280 });

  const limit = options?.maxScreenshots ?? Infinity;
  let addedShots = 0;
  for (const shot of media.screenshots ?? []) {
    if (addedShots >= limit) break;
    const safeShot = safeUrl(shot);
    if (!safeShot) continue;
    list.push({ url: safeShot, width: 720 });
    addedShots += 1;
  }
  return list;
}

export async function prefetchImageBundle(requests: ImageBundleRequest[]): Promise<void> {
  if (requests.length === 0) return;
  try {
    await streamImageBundle(requests, () => {});
  } catch {
    // Best-effort warmup; individual screens still recover normally on navigation.
  }
}

export function prefetchManifestImages(manifest: InstalledGameManifest): void {
  const requests = buildLaunchBoxImageRequests(
    {
      icon: manifest.images.icon?.url,
      box_3d: manifest.images.box_3d?.url,
      clear_logo: manifest.images.clear_logo?.url,
      banner: manifest.images.banner?.url,
      background: manifest.images.background?.url,
      screenshots: (manifest.images.screenshots ?? []).map((s) => s.url),
    },
    { maxScreenshots: HOVER_PREFETCH_MAX_SCREENSHOTS },
  );
  void prefetchImageBundle(requests);
}

function launchboxMediaHintKey(hint: {
  launchboxId?: number | null;
  title?: string | null;
  platform?: string | null;
}): string | null {
  const id = hint.launchboxId && hint.launchboxId > 0 ? String(hint.launchboxId) : '';
  const title = (hint.title ?? '').trim().toLowerCase();
  const platform = (hint.platform ?? '').trim().toLowerCase();
  if (!id && !title) return null;
  return `${id}|${title}|${platform}`;
}

function warmLaunchBoxMedia(media: LaunchBoxMedia | null | undefined): void {
  if (!media?.found) return;
  const requests = buildLaunchBoxImageRequests(media, {
    maxScreenshots: HOVER_PREFETCH_MAX_SCREENSHOTS,
  });
  void prefetchImageBundle(requests);
}

export function prefetchLaunchBoxMedia(hint: {
  launchboxId?: number | null;
  title?: string | null;
  platform?: string | null;
}): void {
  const cacheKey = launchboxMediaHintKey(hint);
  if (!cacheKey) return;

  const cached = launchboxMediaCache.get(cacheKey);
  if (cached) {
    setLruEntry(launchboxMediaCache, MAX_MEDIA_CACHE_ENTRIES, cacheKey, cached);
    warmLaunchBoxMedia(cached);
    return;
  }

  if (launchboxMediaInFlight.has(cacheKey)) return;

  const params: Record<string, string> = {};
  if (hint.launchboxId && hint.launchboxId > 0) params.launchbox_id = String(hint.launchboxId);
  if (hint.title?.trim()) params.title = hint.title.trim();
  if (hint.platform?.trim()) params.platform = hint.platform.trim();

  const pending = request('/metadata/launchbox/media', params, launchboxMediaSchema)
    .then((media) => {
      setLruEntry(launchboxMediaCache, MAX_MEDIA_CACHE_ENTRIES, cacheKey, media);
      warmLaunchBoxMedia(media);
      return media;
    })
    .catch(() => null)
    .finally(() => {
      if (launchboxMediaInFlight.get(cacheKey) === pending) {
        launchboxMediaInFlight.delete(cacheKey);
      }
    });

  launchboxMediaInFlight.set(cacheKey, pending);
}

export function scheduleHoverPrefetch(task: () => void, delayMs = HOVER_PREFETCH_DELAY_MS): () => void {
  if (typeof globalThis.setTimeout !== 'function') {
    task();
    return () => {};
  }
  const timer = globalThis.setTimeout(() => {
    task();
  }, delayMs);
  return () => {
    globalThis.clearTimeout(timer);
  };
}

export function clearImageBundleCacheForTests(): void {
  bundleCache.clear();
  inFlightKeys.clear();
  launchboxMediaCache.clear();
  launchboxMediaInFlight.clear();
}
